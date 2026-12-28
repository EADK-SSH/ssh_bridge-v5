// eadk-tunnel：ssh-bridge-v5 的隧道客户端进程（基于 github.com/fatedier/frp 子模块）。
// 管理器以 `-c <runtime.json>` 启动本进程并轮询 GET /tunnel/health。
// 本进程使用 frp client 库登录 frps，并注册 TCP 代理映射本机 HTTP 管理端口与入站 SSH 端口。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fatedier/frp/client"
	clientproxy "github.com/fatedier/frp/client/proxy"
	frpconfig "github.com/fatedier/frp/pkg/config"
	"github.com/fatedier/frp/pkg/config/source"
	v1 "github.com/fatedier/frp/pkg/config/v1"
	"github.com/fatedier/frp/pkg/config/v1/validation"
	"github.com/fatedier/frp/pkg/policy/security"
	"github.com/fatedier/frp/pkg/util/log"
)

type config struct {
	ServerAddr        string `json:"server_addr"`
	ServerPort        int    `json:"server_port"`
	Token             string `json:"token"`
	DashboardUser     string `json:"dashboard_user"`
	DashboardPassword string `json:"dashboard_password"`
	DashboardPort     int    `json:"dashboard_port"`
	LocalHost         string `json:"local_host"`
	LocalPort         int    `json:"local_port"`
	HTTPBind          string `json:"http_bind"`
	HTTPPort          int    `json:"http_port"`
	RemotePort        int    `json:"remote_port"`
	ProxyName         string `json:"proxy_name"`
	MapHTTP           bool   `json:"map_http"`
	MapInboundSSH     bool   `json:"map_inbound_ssh"`
	InboundSSHLocal   int    `json:"inbound_ssh_local_port"`
	InboundSSHRemote  int    `json:"inbound_ssh_remote_port"`
	BasePath          string `json:"base_path"`
}

type proxyTarget struct {
	role             string // "http" / "ssh"
	name             string
	localHost        string
	localPort        int
	remotePort       int
	running          bool
	failed           bool
	errMsg           string
	remotePortActual int
}

type state struct {
	mu          sync.RWMutex
	cfg         config
	frpOK       bool
	remote      string
	rport       int
	lastErr     string
	inErr       string
	started     time.Time
	httpTarget  *proxyTarget
	sshTarget   *proxyTarget
	serviceErr  string
	serviceDone bool
}

func (s *state) health() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	inbound := s.cfg.InboundSSHRemote
	if s.sshTarget != nil && s.sshTarget.remotePortActual > 0 {
		inbound = s.sshTarget.remotePortActual
	}
	errText := s.lastErr
	if errText == "" && s.serviceErr != "" {
		errText = s.serviceErr
	}
	return map[string]any{
		"ok":                      true,
		"frp_ok":                  s.frpOK,
		"remote_addr":             s.remote,
		"remote_port":             s.rport,
		"local":                   fmt.Sprintf("%s:%d", s.cfg.LocalHost, s.cfg.LocalPort),
		"error":                   errText,
		"inbound_ssh_remote_port": inbound,
		"inbound_ssh_error":       s.inErr,
		"uptime_ms":               time.Since(s.started).Milliseconds(),
	}
}

func (s *state) setServiceError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serviceDone = true
	s.frpOK = false
	if err != nil {
		s.serviceErr = "frp client: " + err.Error()
	}
}

func sanitizeName(in string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(in)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 40 {
		out = out[:40]
	}
	if out == "" {
		out = "ssh-bridge-v5"
	}
	return out
}

func defaultProxyBase(cfg config) string {
	if strings.TrimSpace(cfg.ProxyName) != "" {
		return sanitizeName(cfg.ProxyName)
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "client"
	}
	return "sbv5-" + sanitizeName(host)
}

func parsePortFromRemoteAddr(addr string) int {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return 0
	}
	if _, portStr, err := net.SplitHostPort(addr); err == nil {
		if p, err := strconv.Atoi(portStr); err == nil && p > 0 && p <= 65535 {
			return p
		}
	}
	// 兼容只有 ":12345" 或 "12345" 的情况。
	s := strings.TrimPrefix(addr, ":")
	if p, err := strconv.Atoi(s); err == nil && p > 0 && p <= 65535 {
		return p
	}
	return 0
}

func buildProxyConfigs(cfg config, targets []*proxyTarget) []v1.ProxyConfigurer {
	out := make([]v1.ProxyConfigurer, 0, len(targets))
	for _, t := range targets {
		pc := &v1.TCPProxyConfig{
			ProxyBaseConfig: v1.ProxyBaseConfig{
				Name: t.name,
				Type: string(v1.ProxyTypeTCP),
				ProxyBackend: v1.ProxyBackend{
					LocalIP:   t.localHost,
					LocalPort: t.localPort,
				},
			},
			RemotePort: t.remotePort,
		}
		out = append(out, pc)
	}
	return out
}

func buildCommonConfig(cfg config) *v1.ClientCommonConfig {
	loginFailExit := true
	common := &v1.ClientCommonConfig{
		ServerAddr:    cfg.ServerAddr,
		ServerPort:    cfg.ServerPort,
		LoginFailExit: &loginFailExit,
		Auth: v1.AuthClientConfig{
			Method: "token",
			Token:  cfg.Token,
		},
		Log: v1.LogConfig{
			To:                "console",
			Level:             "info",
			DisablePrintColor: true,
		},
	}
	if cfg.DashboardPort > 0 && cfg.DashboardPassword != "" {
		common.WebServer = v1.WebServerConfig{
			Addr:     "127.0.0.1",
			Port:     cfg.DashboardPort,
			User:     cfg.DashboardUser,
			Password: cfg.DashboardPassword,
		}
	}
	return common
}

func runService(ctx context.Context, st *state, common *v1.ClientCommonConfig, proxies []v1.ProxyConfigurer) error {
	configSource := source.NewConfigSource()
	if err := configSource.ReplaceAll(proxies, nil); err != nil {
		return fmt.Errorf("set config source: %w", err)
	}
	aggregator := source.NewAggregator(configSource)
	svc, err := client.NewService(client.ServiceOptions{
		Common:                 common,
		ConfigSourceAggregator: aggregator,
		UnsafeFeatures:         security.NewUnsafeFeatures(nil),
	})
	if err != nil {
		return err
	}
	go func() {
		err := svc.Run(ctx)
		select {
		case <-ctx.Done():
			st.setServiceError(nil)
		default:
			if err == nil {
				err = errors.New("service stopped")
			}
			st.setServiceError(err)
		}
	}()

	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			svc.Close()
			return nil
		case <-ticker.C:
			refreshStatus(st, svc)
		}
	}
}

func refreshStatus(st *state, svc *client.Service) {
	st.mu.Lock()
	defer st.mu.Unlock()
	exp := svc.StatusExporter()
	targets := []*proxyTarget{}
	if st.httpTarget != nil {
		targets = append(targets, st.httpTarget)
	}
	if st.sshTarget != nil {
		targets = append(targets, st.sshTarget)
	}
	for _, t := range targets {
		ws, ok := exp.GetProxyStatus(t.name)
		if !ok {
			continue
		}
		switch ws.Phase {
		case clientproxy.ProxyPhaseRunning:
			t.running = true
			t.failed = false
			t.errMsg = ""
			if p := parsePortFromRemoteAddr(ws.RemoteAddr); p > 0 {
				t.remotePortActual = p
			}
		case clientproxy.ProxyPhaseStartErr:
			t.running = false
			if !t.failed {
				t.failed = true
				t.errMsg = strings.TrimSpace(ws.Err)
				if t.errMsg == "" {
					t.errMsg = "proxy start failed"
				}
			}
		case clientproxy.ProxyPhaseClosed, clientproxy.ProxyPhaseCheckFailed:
			t.running = false
			if ws.Err != "" && !t.failed {
				t.failed = true
				t.errMsg = ws.Err
			}
		}
	}

	primary := st.httpTarget
	if primary == nil {
		primary = st.sshTarget
	}
	if primary != nil && primary.failed {
		st.frpOK = false
		st.lastErr = "frp proxy " + primary.name + " failed: " + primary.errMsg
		return
	}
	if st.sshTarget != nil && st.sshTarget != primary && st.sshTarget.failed {
		st.inErr = "frp proxy " + st.sshTarget.name + " failed: " + st.sshTarget.errMsg
	} else if st.sshTarget != nil {
		st.inErr = ""
	}
	ready := true
	for _, t := range targets {
		if t == primary {
			if !t.running {
				ready = false
			}
			continue
		}
		// 次要目标（入站 SSH）失败不阻塞主映射就绪，但需等待其成功或明确失败再上报就绪。
		if !t.running && !t.failed {
			ready = false
		}
	}
	if !ready {
		st.frpOK = false
		return
	}
	st.frpOK = true
	st.lastErr = ""
	if primary != nil {
		p := primary.remotePortActual
		if p == 0 {
			p = primary.remotePort
		}
		st.rport = p
		// 返回空 remote_addr，让 Tunnel Manager 用配置的 server_addr 作为对外主机名，
		// 避免 frps 返回的 ":port" 被当成主机名拼接。
		st.remote = ""
	}
}

func main() {
	var cfgPath string
	flag.StringVar(&cfgPath, "c", "", "runtime config json")
	flag.StringVar(&cfgPath, "config", "", "runtime config json")
	flag.Parse()
	if strings.TrimSpace(cfgPath) == "" {
		fmt.Fprintln(os.Stderr, "usage: eadk-tunnel -c <runtime.json>")
		os.Exit(2)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load config failed:", err)
		os.Exit(1)
	}
	var cfg config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		fmt.Fprintln(os.Stderr, "invalid config:", err)
		os.Exit(1)
	}
	if cfg.HTTPBind == "" {
		cfg.HTTPBind = "127.0.0.1"
	}
	if cfg.HTTPPort == 0 {
		if v := strings.TrimSpace(os.Getenv("SSH_BRIDGE_TUNNEL_HTTP_PORT")); v != "" {
			if p, err := strconv.Atoi(v); err == nil && p > 0 && p <= 65535 {
				cfg.HTTPPort = p
			}
		}
	}
	if cfg.HTTPPort == 0 {
		cfg.HTTPPort = 18087
	}
	if cfg.BasePath == "" {
		cfg.BasePath = "/tunnel"
	}
	if cfg.LocalHost == "" {
		cfg.LocalHost = "127.0.0.1"
	}

	st := &state{cfg: cfg, started: time.Now()}
	healthPath := strings.TrimRight(cfg.BasePath, "/") + "/health"
	mux := http.NewServeMux()
	mux.HandleFunc(healthPath, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(st.health())
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == healthPath {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(st.health())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"not found"}`))
	})
	srv := &http.Server{Addr: net.JoinHostPort(cfg.HTTPBind, fmt.Sprint(cfg.HTTPPort)), Handler: mux}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen failed:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "eadk-tunnel listening %s health=%s frp=embedded\n", srv.Addr, healthPath)
	go func() { _ = srv.Serve(ln) }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fail := func(msg string) {
		st.mu.Lock()
		st.frpOK = false
		st.lastErr = msg
		st.mu.Unlock()
		fmt.Fprintln(os.Stderr, "eadk-tunnel:", msg)
	}
	// 校验基础配置。
	if strings.TrimSpace(cfg.ServerAddr) == "" || cfg.ServerPort <= 0 || cfg.ServerPort > 65535 {
		fail("invalid tunnel server address")
	} else if !cfg.MapHTTP && !cfg.MapInboundSSH {
		fail("no tunnel mapping enabled")
	} else if cfg.MapHTTP && (cfg.LocalPort <= 0 || cfg.LocalPort > 65535) {
		fail("invalid local http port")
	} else if cfg.MapInboundSSH && (cfg.InboundSSHLocal <= 0 || cfg.InboundSSHLocal > 65535) {
		fail("invalid inbound ssh local port")
	} else {
		base := defaultProxyBase(cfg)
		var targets []*proxyTarget
		if cfg.MapHTTP {
			st.httpTarget = &proxyTarget{
				role: "http", name: base, localHost: cfg.LocalHost, localPort: cfg.LocalPort,
				remotePort: cfg.RemotePort,
			}
			targets = append(targets, st.httpTarget)
		}
		if cfg.MapInboundSSH {
			name := base
			if cfg.MapHTTP {
				name = base + "-ssh"
			}
			sshLocal := cfg.InboundSSHLocal
			if sshLocal <= 0 {
				sshLocal = 2222
			}
			st.sshTarget = &proxyTarget{
				role: "ssh", name: name, localHost: "127.0.0.1", localPort: sshLocal,
				remotePort: cfg.InboundSSHRemote,
			}
			targets = append(targets, st.sshTarget)
		}
		log.InitLogger("console", "info", 3, true)
		common := buildCommonConfig(cfg)
		unsafe := security.NewUnsafeFeatures(nil)
		proxies := buildProxyConfigs(cfg, targets)
		if err := common.Complete(); err != nil {
			fail("frp config invalid: " + err.Error())
		} else {
			proxies, _ = frpconfig.FilterClientConfigurers(common, proxies, nil)
			proxies = frpconfig.CompleteProxyConfigurers(proxies)
			if _, err := validation.ValidateAllClientConfig(common, proxies, nil, unsafe); err != nil {
				fail("frp config invalid: " + err.Error())
			} else if err := runService(ctx, st, common, proxies); err != nil {
				fail("frp start failed: " + err.Error())
			}
		}
	}

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}
