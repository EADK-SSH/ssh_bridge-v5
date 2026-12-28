// Package tunnel 管理公网映射子进程（eadk-tunnel）：仅手动启动、Manager 重启不自动恢复。
package tunnel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

)

// Options 构造 Tunnel 管理器。
//
// Tunnel 属于 peripheral 层，不直接依赖 api/schema；配置快照与入站端口由装配层注入回调。
type Options struct {
	Snapshot    func() map[string]any
	InboundSSH  func() (bool, int)
	WorkDir     string
	ExeDir      string
	OSName      string
	HTTPPort    func() int
	StartWait   time.Duration
}

// Manager 管理单个隧道子进程与运行状态。
type Manager struct {
	opts Options

	mu        sync.Mutex
	cmd       *exec.Cmd
	done      chan struct{}
	running   bool
	frpOK     bool
	url       string
	inbound   string
	remoteP   int
	inboundP  int
	lastErr   string
	log       tailBuffer
	runtime   string
	stopping  bool
	healthURL string
}

type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.max == 0 {
		t.max = 8192
	}
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

func (t *tailBuffer) Reset() {
	t.mu.Lock()
	t.buf = nil
	t.mu.Unlock()
}

// New 创建 Tunnel 管理器。
func New(opts Options) *Manager {
	if opts.WorkDir == "" {
		opts.WorkDir = "."
	}
	if opts.StartWait <= 0 {
		opts.StartWait = 6 * time.Second
	}
	return &Manager{opts: opts}
}

func mapOf(m map[string]any, k string) map[string]any {
	if v, ok := m[k].(map[string]any); ok {
		return v
	}
	return map[string]any{}
}

func strOf(m map[string]any, k, def string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return def
}

func boolOf(m map[string]any, k string, def bool) bool {
	if v, ok := m[k].(bool); ok {
		return v
	}
	return def
}

func intOf(m map[string]any, k string, def int) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	}
	return def
}

// Config 返回 tunnel 段配置副本（含敏感字段原文；页面/调用方自行遮蔽）。
func (m *Manager) Config() map[string]any {
	out := map[string]any{}
	if m.opts.Snapshot == nil {
		return out
	}
	sec := mapOf(m.opts.Snapshot(), "tunnel")
	b, _ := json.Marshal(sec)
	_ = json.Unmarshal(b, &out)
	return out
}

// Status 返回 /tunnel/status 快照。
func (m *Manager) Status() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *Manager) statusLocked() map[string]any {
	url, inbound := "", ""
	if m.running && m.frpOK {
		url = m.url
		inbound = m.inbound
	}
	return map[string]any{
		"ok":                      true,
		"running":                 m.running,
		"frp_ok":                  m.frpOK,
		"url":                     url,
		"inbound_ssh_url":         inbound,
		"remote_port":             m.remoteP,
		"inbound_ssh_remote_port": m.inboundP,
		"log":                     m.log.String(),
		"error":                   m.lastErr,
	}
}

func (m *Manager) workDir() string {
	return filepath.Join(m.opts.WorkDir, "work")
}

func (m *Manager) runtimePath() string {
	return filepath.Join(m.workDir(), "tunnel_runtime.json")
}

// logTail 追加一行带时间的运行日志（不含任何 token/dashboard 密码）。
func (m *Manager) logTail(s string) {
	fmt.Fprintf(&m.log, "%s %s\n", time.Now().Format("15:04:05"), s)
}

func (m *Manager) httpPort() int {
	if m.opts.HTTPPort != nil {
		if p := m.opts.HTTPPort(); p > 0 {
			return p
		}
	}
	return 18081
}

func (m *Manager) exePath(tcfg map[string]any) (string, error) {
	if p := strings.TrimSpace(strOf(tcfg, "exe_path", "")); p != "" {
		if !filepath.IsAbs(p) {
			if a, err := filepath.Abs(p); err == nil {
				p = a
			}
		}
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			return "", fmt.Errorf("tunnel executable not found: %s", p)
		}
		return p, nil
	}
	name := "eadk-tunnel"
	if strings.HasPrefix(strings.ToLower(m.opts.OSName), "windows") {
		name += ".exe"
	}
	dirs := []string{}
	if m.opts.ExeDir != "" {
		dirs = append(dirs, m.opts.ExeDir)
	}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, d := range dirs {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("tunnel executable not found: %s", name)
}

func portListening(port int) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	// 任一绑定成功即说明未被监听
	if ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port)); err == nil {
		ln.Close()
		if ln2, err2 := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err2 == nil {
			ln2.Close()
			return false
		}
		return true
	}
	return true
}

// reservedPorts 返回本机已占用的 TCP 端口判定函数：已监听端口或 TCP 转发规则使用段。
func (m *Manager) reservedPorts() func(int) bool {
	used := map[int]bool{}
	// TCP 转发端口段
	if m.opts.Snapshot != nil {
		snap := m.opts.Snapshot()
		tcpSec := mapOf(snap, "tcp_forward")
		base := intOf(tcpSec, "port_base", 22000)
		for p := base; p <= base+255 && p <= 65535; p++ {
			used[p] = true
		}
		if rules, ok := tcpSec["rules"].([]any); ok {
			for _, rv := range rules {
				rm, ok := rv.(map[string]any)
				if !ok {
					continue
				}
				rb := intOf(rm, "port_base", 0)
				if rb == 0 {
					rb = base
				}
				for p := rb; p <= rb+255 && p <= 65535; p++ {
					used[p] = true
				}
			}
		}
	}
	return func(p int) bool {
		if used[p] {
			return true
		}
		return portListening(p)
	}
}

// allocateInbound 从 28000–28999 顺序选第一个未占用端口。
func (m *Manager) allocateInbound() int {
	isUsed := m.reservedPorts()
	for p := 28000; p <= 28999; p++ {
		if isUsed(p) {
			continue
		}
		// 再实际占一下确认可用
		if ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p)); err == nil {
			ln.Close()
			return p
		}
	}
	return 0
}

type runtimeConfig struct {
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
	Version           string `json:"version"`
}

func (m *Manager) effectiveConfig() (runtimeConfig, int, error) {
	if m.opts.Snapshot == nil {
		return runtimeConfig{}, 0, errors.New("config store unavailable")
	}
	tcfg := mapOf(m.opts.Snapshot(), "tunnel")
	rc := runtimeConfig{
		ServerAddr:        strOf(tcfg, "server_addr", "sshbridge.online"),
		ServerPort:        intOf(tcfg, "server_port", 7321),
		Token:             strOf(tcfg, "token", ""),
		DashboardUser:     strOf(tcfg, "dashboard_user", "admin"),
		DashboardPassword: strOf(tcfg, "dashboard_password", ""),
		DashboardPort:     intOf(tcfg, "dashboard_port", 7322),
		LocalHost:         strOf(tcfg, "local_host", "127.0.0.1"),
		LocalPort:         intOf(tcfg, "local_port", 0),
		HTTPBind:          "127.0.0.1",
		HTTPPort:          intOf(tcfg, "http_port", 0),
		RemotePort:        intOf(tcfg, "remote_port", 0),
		ProxyName:         strOf(tcfg, "proxy_name", ""),
		MapHTTP:           boolOf(tcfg, "map_http", true),
		MapInboundSSH:     boolOf(tcfg, "map_inbound_ssh", false),
		InboundSSHRemote:  intOf(tcfg, "inbound_ssh_remote_port", 0),
	}
	if rc.LocalPort == 0 {
		rc.LocalPort = m.httpPort()
	}
	if rc.HTTPPort == 0 {
		rc.HTTPPort = 18087
	}
	if rc.LocalHost == "" {
		rc.LocalHost = "127.0.0.1"
	}
	rc.InboundSSHLocal = 2222
	if m.opts.InboundSSH != nil {
		if _, port := m.opts.InboundSSH(); port > 0 {
			rc.InboundSSHLocal = port
		}
	}
	if rc.MapInboundSSH && rc.InboundSSHRemote == 0 {
		p := m.allocateInbound()
		if p == 0 {
			return rc, 0, errors.New("no available tunnel ssh port")
		}
		rc.InboundSSHRemote = p
	}
	return rc, rc.HTTPPort, nil
}

type healthResp struct {
	FrpOK            bool   `json:"frp_ok"`
	RemoteAddr       string `json:"remote_addr"`
	RemotePort       int    `json:"remote_port"`
	InboundSSHRemote int    `json:"inbound_ssh_remote_port"`
	Error            string `json:"error"`
	InboundSSHError  string `json:"inbound_ssh_error"`
}

func (m *Manager) Stop() map[string]any {
	m.mu.Lock()
	cmd := m.cmd
	done := m.done
	m.stopping = true
	m.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		killProcessTree(cmd)
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	m.mu.Lock()
	m.cmd = nil
	m.done = nil
	m.running = false
	m.frpOK = false
	m.url = ""
	m.inbound = ""
	m.remoteP = 0
	m.inboundP = 0
	m.lastErr = ""
	m.stopping = false
	if m.runtime != "" {
		_ = os.Remove(m.runtime)
		m.runtime = ""
	}
	st := m.statusLocked()
	m.mu.Unlock()
	return st
}

// Start 手动启动隧道子进程并等待健康检查 frp_ok=true 或超时。
func (m *Manager) Start() (map[string]any, error) {
	m.mu.Lock()
	if m.running && m.cmd != nil {
		st := m.statusLocked()
		m.mu.Unlock()
		return st, nil
	}
	m.mu.Unlock()

	rc, healthPort, err := m.effectiveConfig()
	if err != nil {
		return m.failStart(err)
	}
	tcfg := m.Config()
	exe, err := m.exePath(tcfg)
	if err != nil {
		return m.failStart(err)
	}
	if err := os.MkdirAll(m.workDir(), 0755); err != nil {
		return m.failStart(err)
	}
	rpath := m.runtimePath()
	b, _ := json.MarshalIndent(rc, "", "  ")
	if err := os.WriteFile(rpath, b, 0600); err != nil {
		return m.failStart(err)
	}
	_ = os.Chmod(rpath, 0600)
	cmd := exec.Command(exe, "-c", rpath)
	cmd.Dir = filepath.Dir(exe)
	logw := &m.log
	cmd.Stdout = logw
	cmd.Stderr = logw
	cmd.Env = append(os.Environ(), fmt.Sprintf("SSH_BRIDGE_TUNNEL_HTTP_PORT=%d", healthPort))
	configureCmd(cmd)
	m.mu.Lock()
	m.log.Reset()
	m.runtime = rpath
	m.lastErr = ""
	m.stopping = false
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		_ = os.Remove(rpath)
		return m.failStart(fmt.Errorf("start tunnel failed: %v", err))
	}
	done := make(chan struct{})
	m.cmd = cmd
	m.done = done
	m.running = true
	m.frpOK = false
	m.url = ""
	m.inbound = ""
	m.remoteP = 0
	m.inboundP = 0
	m.logTail("tunnel process started pid=" + fmt.Sprint(cmd.Process.Pid))
	m.mu.Unlock()

	go func() {
		werr := cmd.Wait()
		close(done)
		m.mu.Lock()
		if m.cmd == cmd {
			wasStopping := m.stopping
			m.cmd = nil
			m.done = nil
			m.running = false
			m.frpOK = false
			m.url = ""
			m.inbound = ""
			if !wasStopping {
				m.lastErr = "tunnel process exited"
				if werr != nil {
					m.lastErr = "tunnel process exited: " + werr.Error()
				}
				m.logTail(m.lastErr)
			}
			m.stopping = false
		}
		m.mu.Unlock()
	}()

	healthURL := fmt.Sprintf("http://127.0.0.1:%d/tunnel/health", healthPort)
	client := &http.Client{Timeout: 800 * time.Millisecond}
	deadline := time.Now().Add(m.opts.StartWait)
	var lastHealthErr string
	for {
		select {
		case <-done:
			m.mu.Lock()
			msg := m.lastErr
			if msg == "" {
				msg = "tunnel process exited"
			}
			st := m.statusLocked()
			m.mu.Unlock()
			return st, errors.New(msg)
		default:
		}
		resp, herr := client.Get(healthURL)
		if herr == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			var h healthResp
			_ = json.Unmarshal(body, &h)
			if h.FrpOK {
				m.mu.Lock()
				if m.running && m.cmd == cmd {
					m.frpOK = true
					host := h.RemoteAddr
					if host == "" {
						host = rc.ServerAddr
					}
					rp := h.RemotePort
					if rp == 0 {
						rp = rc.RemotePort
					}
					m.remoteP = rp
					if rc.MapHTTP {
						m.url = fmt.Sprintf("http://%s:%d", host, rp)
					}
					ip := h.InboundSSHRemote
					if ip == 0 {
						ip = rc.InboundSSHRemote
					}
					m.inboundP = ip
					if rc.MapInboundSSH && ip > 0 {
						m.inbound = fmt.Sprintf("ssh://%s:%d", host, ip)
					}
					m.lastErr = ""
					m.logTail("tunnel ready")
					st := m.statusLocked()
					m.mu.Unlock()
					return st, nil
				}
				m.mu.Unlock()
			}
			if h.Error != "" || h.InboundSSHError != "" {
				if h.Error != "" {
					lastHealthErr = h.Error
				} else {
					lastHealthErr = h.InboundSSHError
				}
				if h.Error != "" {
					break // 明确失败，不再等到超时
				}
			}
		} else {
			lastHealthErr = herr.Error()
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// 超时/失败：停止子进程
	killProcessTree(cmd)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	m.mu.Lock()
	m.cmd = nil
	m.done = nil
	m.running = false
	m.frpOK = false
	m.url = ""
	m.inbound = ""
	m.remoteP = 0
	m.inboundP = 0
	if lastHealthErr == "" {
		lastHealthErr = "tunnel start timeout"
	}
	m.lastErr = lastHealthErr
	m.logTail("start failed: " + lastHealthErr)
	_ = os.Remove(rpath)
	m.runtime = ""
	st := m.statusLocked()
	m.mu.Unlock()
	return st, errors.New(lastHealthErr)
}

func (m *Manager) failStart(err error) (map[string]any, error) {
	m.mu.Lock()
	m.running = false
	m.frpOK = false
	m.url = ""
	m.inbound = ""
	m.remoteP = 0
	m.inboundP = 0
	m.lastErr = err.Error()
	m.logTail("start failed: " + err.Error())
	st := m.statusLocked()
	m.mu.Unlock()
	return st, err
}

// Close 停止子进程并清理运行配置（进程退出时不残留）。
func (m *Manager) Close() {
	m.Stop()
}

// tailForTest 返回子进程日志（供单测）。
func (m *Manager) Log() string { return m.log.String() }

var _ = bytes.Contains
