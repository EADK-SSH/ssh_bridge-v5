// eadk-tunnel：ssh-bridge-v5 的独立隧道客户端进程。
// 管理器以 `-c <runtime.json>` 启动本进程并轮询 GET /tunnel/health。
// 本文件实现配置加载与本机健康/状态 HTTP 服务；实际公网转发需要隧道服务端配合。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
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

type state struct {
	mu      sync.RWMutex
	cfg     config
	frpOK   bool
	remote  string
	rport   int
	lastErr string
	inErr   string
	started time.Time
}

func (s *state) health() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := map[string]any{
		"ok":                      true,
		"frp_ok":                  s.frpOK,
		"remote_addr":             s.remote,
		"remote_port":             s.rport,
		"local":                   fmt.Sprintf("%s:%d", s.cfg.LocalHost, s.cfg.LocalPort),
		"error":                   s.lastErr,
		"inbound_ssh_remote_port": s.cfg.InboundSSHRemote,
		"inbound_ssh_error":       s.inErr,
		"uptime_ms":               time.Since(s.started).Milliseconds(),
	}
	return m
}

func (s *state) probe() {
	addr := net.JoinHostPort(s.cfg.ServerAddr, fmt.Sprint(s.cfg.ServerPort))
	// 探测服务端 TCP 可达性；真正的 FRP 会话握手与代理注册在服务端协议确定后进行。
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, err := d.Dial("tcp", addr)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.frpOK = false
		s.lastErr = "connect tunnel server failed: " + err.Error()
		return
	}
	_ = conn.Close()
	// 仅 TCP 可达不代表隧道建立成功：保持 frp_ok=false 并给出明确原因，绝不伪装成功。
	s.frpOK = false
	s.lastErr = "tunnel server handshake is not available in this build"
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
		cfg.HTTPPort = 18087
	}
	if cfg.BasePath == "" {
		cfg.BasePath = "/tunnel"
	}
	st := &state{cfg: cfg, started: time.Now()}
	go st.probe()

	mux := http.NewServeMux()
	healthPath := strings.TrimRight(cfg.BasePath, "/") + "/health"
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
	fmt.Fprintf(os.Stderr, "eadk-tunnel listening %s health=%s\n", srv.Addr, healthPath)
	go func() { _ = srv.Serve(ln) }()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
