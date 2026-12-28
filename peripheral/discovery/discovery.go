// Package discovery 实现局域网发现 UDP 应答（EADK1 与 SSHBM1 两族端口）。
package discovery

import (
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
)

const (
	ProtoEADK      = "EADK1"
	ProtoSSHBM     = "SSHBM1"
	FixedSSHBMPort = 38472
)

// envPortOverride 读取测试专用端口覆盖（仅用于测试版本与旧正式发行版同机共存）。
// 非法或空值忽略并回退默认端口。
func envPortOverride(name string) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > 65535 {
		return 0
	}
	return n
}

// Server 监听 UDP 发现请求并返回当前实例摘要。
type Server struct {
	mu        sync.Mutex
	enabled   bool
	port      int
	sshbmPort int
	payload   func(proto string) map[string]any
	conns     []*net.UDPConn
	gen       uint64
	err       string
}

// New 创建发现服务。
func New() *Server { return &Server{sshbmPort: FixedSSHBMPort} }

// Apply 应用配置：启用则监听 discovery.port 与 38472。
// 测试端口隔离：EADK_DISCOVERY_PORT / EADK_DISCOVERY_SSHBM_PORT 可覆盖两族监听端口（仅测试用）。
func (s *Server) Apply(enabled bool, port int, payload func(proto string) map[string]any) {
	effectivePort := port
	if p := envPortOverride("EADK_DISCOVERY_PORT"); p > 0 {
		effectivePort = p
	}
	sshbmPort := FixedSSHBMPort
	if p := envPortOverride("EADK_DISCOVERY_SSHBM_PORT"); p > 0 {
		sshbmPort = p
	}
	s.mu.Lock()
	s.gen++
	gen := s.gen
	old := s.conns
	s.conns = nil
	s.enabled = enabled
	s.port = effectivePort
	s.sshbmPort = sshbmPort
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
		s.setLoopErr(gen, "invalid discovery port")
		return
	}
	targets := []struct {
		port  int
		proto string
	}{{effectivePort, ProtoEADK}, {sshbmPort, ProtoSSHBM}}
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

// setLoopErr 只在仍属当前配置代次时记录监听/运行错误，避免 Apply 关闭旧连接产生误报。
func (s *Server) setLoopErr(gen uint64, msg string) {
	s.mu.Lock()
	if s.gen == gen {
		s.err = msg
	}
	s.mu.Unlock()
}

func (s *Server) loop(conn *net.UDPConn, proto string, gen uint64) {
	buf := make([]byte, 4096)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			s.setLoopErr(gen, "udp read: "+err.Error())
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
			s.setLoopErr(gen, "response encode: "+err.Error())
			continue
		}
		if _, err := conn.WriteToUDP(append(b, '\n'), addr); err != nil {
			s.setLoopErr(gen, "udp write: "+err.Error())
		}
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
		"sshbm_port":   s.sshbmPort,
		"listen_count": len(s.conns),
		"error":        s.err,
	}
}

// Close 关闭全部监听。
func (s *Server) Close() { s.Apply(false, 0, nil) }
