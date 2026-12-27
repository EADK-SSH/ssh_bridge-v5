// Package httpapi 实现对外唯一的 HTTP 接口面（设计文档 §4）。
// Agent、Web、桌面端与任何外部模块都只通过这一层访问后端。
package httpapi

import (
	"context"
	"net"
	"net/http"
	"time"

	"ssh-bridge-v5/core/version"
)

// Options 是 HTTP 服务启动参数。后续里程碑陆续追加依赖（通道注册表、配置、
// 帮助生成等），只增不改。
type Options struct {
	// ListenAddr 监听地址，例如 "0.0.0.0:18081"。
	ListenAddr string
	// HTTPPort 对外报告的 HTTP 端口（/health.http_port）。
	HTTPPort int
	// InboundSSHPort 共享入站 SSH 网关端口（/health.inbound_ssh_port）。
	InboundSSHPort int
	// HostIP 对外报告的本机 IP（/health.host_ip）。
	HostIP string
	// BridgeCount 返回当前通道数量（串口 + SSH Link）。
	BridgeCount func() int
	// Now 时钟（测试可注入）。
	Now func() time.Time
}

// Server 持有 HTTP 服务器与路由表。
type Server struct {
	opts Options
	rt   *Router
	srv  *http.Server
}

// New 创建 HTTP 服务并注册 S-0 骨架路由（/health、/version）。
func New(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.BridgeCount == nil {
		opts.BridgeCount = func() int { return 0 }
	}
	s := &Server{opts: opts, rt: NewRouter()}
	s.registerRoutes()
	s.srv = &http.Server{
		Addr:              opts.ListenAddr,
		Handler:           s.rt,
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

func (s *Server) registerRoutes() {
	s.rt.Handle(http.MethodGet, "/health", s.handleHealth)
	s.rt.Handle(http.MethodGet, "/version", s.handleHealth)
}

// Handler 返回根 http.Handler（测试可直接用 httptest）。
func (s *Server) Handler() http.Handler { return s.rt }

// Routes 返回已注册路由。
func (s *Server) Routes() []RouteInfo { return s.rt.Routes() }

// Serve 在已建立的监听器上提供服务（阻塞）。
func (s *Server) Serve(ln net.Listener) error { return s.srv.Serve(ln) }

// ListenAndServe 监听并服务（阻塞）。
func (s *Server) ListenAndServe() error { return s.srv.ListenAndServe() }

// Shutdown 优雅关闭。
func (s *Server) Shutdown(ctx context.Context) error { return s.srv.Shutdown(ctx) }

// HealthInfo 是 /health 与 /version 的同构响应体（设计文档 §4.2 #65）。
type HealthInfo struct {
	OK               bool   `json:"ok"`
	Tool             string `json:"tool"`
	Product          string `json:"product"`
	APIEnabled       bool   `json:"api_enabled"`
	Expired          bool   `json:"expired"`
	DisplayName      string `json:"display_name"`
	Version          string `json:"version"`
	BuildUTC         string `json:"build_utc"`
	ExpireUTC        string `json:"expire_utc"`
	ExpireDays       int    `json:"expire_days"`
	Releases         string `json:"releases"`
	Contact          string `json:"contact"`
	HTTPPort         int    `json:"http_port"`
	InboundSSHShared bool   `json:"inbound_ssh_shared"`
	InboundSSHPort   int    `json:"inbound_ssh_port"`
	HostIP           string `json:"host_ip"`
	BridgeCount      int    `json:"bridge_count"`
}

func (s *Server) healthInfo() HealthInfo {
	expired := version.Expired(s.opts.Now())
	return HealthInfo{
		OK:               true,
		Tool:             "ssh-bridge",
		Product:          version.Product,
		APIEnabled:       !expired,
		Expired:          expired,
		DisplayName:      version.DisplayName,
		Version:          version.Version,
		BuildUTC:         version.BuildUTCString(),
		ExpireUTC:        version.ExpireUTCString(),
		ExpireDays:       version.ExpireDays,
		Releases:         version.Releases,
		Contact:          version.Contact,
		HTTPPort:         s.opts.HTTPPort,
		InboundSSHShared: true,
		InboundSSHPort:   s.opts.InboundSSHPort,
		HostIP:           s.opts.HostIP,
		BridgeCount:      s.opts.BridgeCount(),
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.healthInfo())
}
