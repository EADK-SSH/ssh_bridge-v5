// Package discovery 实现局域网发现 UDP 应答（EADK1 与 SSHBM1 两族端口）。
package discovery

import (
	"encoding/json"
	"net"
	"sync"
)

const (
	ProtoEADK      = "EADK1"
	ProtoSSHBM     = "SSHBM1"
	FixedSSHBMPort = 38472
)

// Server 监听 UDP 发现请求并返回当前实例摘要。
type Server struct {
	mu      sync.Mutex
	enabled bool
	port    int
	payload func(proto string) map[string]any
	conns   []*net.UDPConn
	gen     uint64
	err     string
}

// New 创建发现服务。
func New() *Server { return &Server{} }

// Apply 应用配置：启用则监听 discovery.port 与 38472。
func (s *Server) Apply(enabled bool, port int, payload func(proto string) map[string]any) {
	s.mu.Lock()
	s.gen++
	gen := s.gen
	old := s.conns
	s.conns = nil
	s.enabled = enabled
	s.port = port
	s.payload = payload
	s.err = ""
	s.mu.Unlock()
	for _, c := range old {
		_ = c.Close()
	}
	if !enabled {
		return
	}
	if port <= 0 || port > 65535 {
		s.setErr("invalid discovery port")
		return
	}
	targets := []struct {
		port  int
		proto string
	}{{port, ProtoEADK}, {FixedSSHBMPort, ProtoSSHBM}}
	var conns []*net.UDPConn
	var errs []string
	for _, t := range targets {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: t.port})
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		conns = append(conns, conn)
		go s.loop(conn, t.proto, gen)
	}
	s.mu.Lock()
	if s.gen == gen {
		s.conns = conns
		if len(errs) > 0 {
			s.err = errs[0]
		}
	}
	s.mu.Unlock()
}

func (s *Server) setErr(msg string) {
	s.mu.Lock()
	s.err = msg
	s.mu.Unlock()
}

func (s *Server) loop(conn *net.UDPConn, proto string, gen uint64) {
	buf := make([]byte, 4096)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		s.mu.Lock()
		cur := s.gen == gen
		fn := s.payload
		s.mu.Unlock()
		if !cur || fn == nil {
			continue
		}
		resp := fn(proto)
		if resp == nil {
			continue
		}
		resp["proto"] = proto
		b, err := json.Marshal(resp)
		if err != nil {
			continue
		}
		_, _ = conn.WriteToUDP(append(b, '\n'), addr)
		_ = n
	}
}

// Status 返回发现服务状态。
func (s *Server) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]any{
		"enable":       s.enabled,
		"running":      len(s.conns) > 0,
		"port":         s.port,
		"sshbm_port":   FixedSSHBMPort,
		"listen_count": len(s.conns),
		"error":        s.err,
	}
}

// Close 关闭全部监听。
func (s *Server) Close() { s.Apply(false, 0, nil) }
