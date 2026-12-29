// ssh_bridge_manager 是 EADK SSH Bridge v5 的核心管理服务进程（设计文档 §12.1）。
//
// 单进程承载 HTTP/WebSocket 接口、全部通道（串口 / SSH Link）、入站 SSH 网关与外围服务；
// 默认工作目录为可执行文件所在目录（便携模式），所有数据相对工作目录，不写注册表与系统目录。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	httpapi "ssh-bridge-v5/api/http"
	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/inbound"
	"ssh-bridge-v5/core/version"
	"ssh-bridge-v5/peripheral"
	"ssh-bridge-v5/peripheral/tunnel"
	"ssh-bridge-v5/peripheral/update"
	"ssh-bridge-v5/service/device"
	"ssh-bridge-v5/service/events"
	webui "ssh-bridge-v5/web"
)

const (
	defaultHTTPPort       = 18081
	defaultInboundSSHPort = 2222
	shutdownTimeout       = 3 * time.Second
)

func main() {
	fs := flag.NewFlagSet("ssh_bridge_manager", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	workDir := fs.String("work-dir", "", "工作目录（默认：可执行文件所在目录）")
	port := fs.Int("port", 0, "HTTP 端口覆盖（0 = 使用配置 / 默认 18081）")
	host := fs.String("host", "0.0.0.0", "HTTP 监听地址")
	showVersion := fs.Bool("version", false, "打印版本信息后退出")
	_ = fs.Bool("console", false, "在 Windows 上保留控制台输出（兼容参数）")
	fs.Usage = func() { usage(fs) }
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		os.Exit(2)
	}
	if *showVersion {
		fmt.Printf("ssh_bridge_manager %s build=%s\n", version.Version, version.BuildUTCString())
		return
	}
	if err := serve(*workDir, *host, *port); err != nil {
		fmt.Fprintln(os.Stderr, "ssh_bridge_manager: fatal:", err)
		os.Exit(1)
	}
}

func usage(fs *flag.FlagSet) {
	fmt.Fprintf(fs.Output(), "%s %s — 统一串口 / SSH 通道管理服务\n\n用法: ssh_bridge_manager [选项]\n\n选项:\n", version.DisplayName, version.Version)
	fs.PrintDefaults()
}

// serve 启动 HTTP 服务并阻塞到收到退出信号。
func serve(workDir, host string, port int) error {
	wd, err := resolveWorkDir(workDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(wd, 0o755); err != nil {
		return fmt.Errorf("创建工作目录失败: %w", err)
	}
	// 配置仓：读取/校验工作目录下 config.json（缺失用默认，损坏回退 .bak 或内置默认）
	plat := platformDefaults()
	store, err := schema.NewStore(wd, schema.Env{OS: plat.OS, SerialDeviceDefault: plat.SerialDeviceDefault})
	if err != nil {
		return fmt.Errorf("初始化配置失败: %w", err)
	}
	if note := store.Note(); note != "" {
		fmt.Printf("[manager] 配置诊断: %s\n", note)
	}
	if port == 0 {
		port = store.HTTPPort()
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口超出范围 1-65535: %d", port)
	}
	hostIPFn := func() string {
		if ip := store.AgentNetHostIP(); ip != "" && net.ParseIP(ip) != nil {
			return ip
		}
		return resolveHostIP()
	}
	hostIP := hostIPFn()
	inboundEnable, inboundPort := store.InboundSSH()
	// 通道注册表：按配置快照建/开串口通道（平台串口实现经 build 标签注入）。
	mgr := bridge.NewManager(bridge.Options{Provider: serialProvider(), OS: plat.OS, WorkDir: wd})
	mgr.ApplyConfig(store.Snapshot())
	defer mgr.Close()
	evRing := events.New(nil)
	devSvc := device.New(device.Options{
		Bridge:         mgr,
		Provider:       serialProvider(),
		OSName:         plat.OS,
		ConfigSnapshot: store.Snapshot,
		SaveConfig: func(snap map[string]any) error {
			_, fe, err := store.ReplaceFull(snap)
			if fe != nil {
				return errors.New(fe.Message)
			}
			return err
		},
		ReloadBridge: func(snap map[string]any) { mgr.ApplyConfig(snap) },
	})
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", addr, err)
	}
	exeDir := ""
	if exe, e := os.Executable(); e == nil {
		exeDir = filepath.Dir(exe)
	}
	if version.Expired(time.Now()) {
		fmt.Printf("[manager] 警告：当前版本 %s 已过期（构建 %s，过期 %s），业务 API 已停用；静态页面与 /system/update 升级入口继续可用。\n",
			version.Version, version.BuildUTCString(), version.ExpireUTCString())
	}
	httpPortForPeripheral := port
	if httpPortForPeripheral == 0 {
		httpPortForPeripheral = store.HTTPPort()
	}
	periphOpts := peripheral.Options{
		WorkDir:    wd,
		ExeDir:     exeDir,
		HostIP:     hostIPFn,
		HTTPPort:   func() int { return httpPortForPeripheral },
		Version:    version.Version,
		OSName:     plat.OS,
		Snapshot:   store.Snapshot,
		InboundSSH: store.InboundSSH,
		ExtractButtons: func(entry map[string]any) []peripheral.ButtonBrief {
			btns, _, _ := device.ExtractButtons(entry)
			out := make([]peripheral.ButtonBrief, 0, len(btns))
			for _, b := range btns {
				out = append(out, peripheral.ButtonBrief{ID: b.ID, Label: b.Label, Enable: b.Enable})
			}
			return out
		},
	}
	periph := peripheral.New(periphOpts)
	periph.Apply()
	defer periph.Close()
	portFn := func() int { return port }
	tunnelMgr := tunnel.New(tunnel.Options{WorkDir: wd, ExeDir: exeDir, OSName: plat.OS, Snapshot: store.Snapshot, InboundSSH: store.InboundSSH, HTTPPort: portFn})
	defer tunnelMgr.Close()
	exitCh := make(chan struct{}, 1)
	requestExit := func() {
		select {
		case exitCh <- struct{}{}:
		default:
		}
	}
	updaterSvc := update.New(update.Options{WorkDir: wd, ExeDir: exeDir, RequestExit: requestExit})
	updaterSvc.Init()
	srv := httpapi.New(httpapi.Options{
		ListenAddr:     ln.Addr().String(),
		HTTPPort:       port,
		InboundSSHPort: inboundPort,
		HostIP:         hostIP,
		HostIPFn:       hostIPFn,
		OSName:         plat.OS,
		BridgeCount:    mgr.Count,
		Store:          store,
		Bridge:         mgr,
		Events:         evRing,
		Device:         devSvc,
		Peripheral:     periph,
		Tunnel:         tunnelMgr,
		Updater:        updaterSvc,
		WebFS:          webui.Static(),
		ShellHTML:      webui.ShellHTML,
	})
	var inSrv *inbound.Server
	if inboundEnable {
		inSrv = inbound.New(inbound.Options{
			ListenAddr: net.JoinHostPort("0.0.0.0", strconv.Itoa(inboundPort)),
			Auth:       store.InboundSSHAuth,
			Channel:    mgr.SerialChannel,
			OnEvent: func(e inbound.Event) {
				s := e.Remote
				evRing.Add(events.Event{Kind: "session", Op: e.Op, Channel: events.StrPtr(e.Channel), Actor: events.Actor{Type: "human", Remote: &s}, OK: true, Detail: e.Detail})
			},
			Logf: func(format string, args ...any) { fmt.Printf(format+"\n", args...) },
		})
		if err := inSrv.Start(); err != nil {
			fmt.Printf("[manager] 入站 SSH 监听 0.0.0.0:%d 失败: %v（HTTP 服务继续运行）\n", inboundPort, err)
			inSrv = nil
		} else {
			fmt.Printf("[manager] 入站 SSH 共享网关已启动: %s\n", inSrv.Addr())
		}
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	fmt.Printf("[manager] %s %s 已启动: http://%s:%d (work-dir=%s, host-ip=%s, pid=%d)\n",
		version.DisplayName, version.Version, host, port, wd, hostIP, os.Getpid())

	sigc := make(chan os.Signal, 2)
	signal.Notify(sigc, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errc:
		if inSrv != nil {
			_ = inSrv.Close()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case sig := <-sigc:
		fmt.Printf("[manager] 收到信号 %v，正在退出…\n", sig)
		if inSrv != nil {
			_ = inSrv.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
		return nil
	case <-exitCh:
		fmt.Printf("[manager] 自升级已交接，旧进程退出…\n")
		if inSrv != nil {
			_ = inSrv.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = srv.Shutdown(ctx)
		return nil
	}
}

// resolveWorkDir 解析工作目录：显式参数优先，否则为可执行文件所在目录。
func resolveWorkDir(arg string) (string, error) {
	if arg != "" {
		return filepath.Abs(arg)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("无法定位可执行文件: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe), nil
}

// resolveHostIP 返回本机对外 IPv4：首个处于 up 状态的非回环 IPv4；没有则回退 127.0.0.1。
// （S-1 起会按 agent_net 配置的解析顺序替换，见设计文档 §11.9。）
func resolveHostIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLoopback() {
				return v4.String()
			}
		}
	}
	return "127.0.0.1"
}
