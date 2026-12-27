// Package tcpforward 实现板网 TCP 端口映射转发（listen_ip:(port_base+N) → 板 a.b.c.N:target_port）。
package tcpforward

import (
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RuleConfig 是额外规则配置。
type RuleConfig struct {
	CIDR       string
	PortBase   int
	TargetPort int
	ListenIP   string
	Enable     *bool
}

// Config 是 TCP 转发配置（已解析默认值）。
type Config struct {
	Enable      bool
	ListenIP    string
	PortBase    int
	TargetPort  int
	BoardCIDR   string
	BoardHost   string
	AgentPolicy string
	Rules       []RuleConfig
}

type rule struct {
	cfg        RuleConfig
	cidr       string
	netIP      net.IP
	ipnet      *net.IPNet
	portBase   int
	targetPort int
	listenIP   string
	enabled    bool
	ports      []int // 256 个端口号
	listening  int
}

type listenerEntry struct {
	ln      net.Listener
	ruleIdx int
	port    int
}

// Server 是 TCP 转发服务。
type Server struct {
	mu        sync.Mutex
	cfg       Config
	rules     []rule
	listeners []listenerEntry
	running   bool
	gen       uint64
	lastErr   string
	active    atomic.Int64
	connMu    sync.Mutex
	conns     map[net.Conn]struct{}
}

// New 创建服务。
func New() *Server { return &Server{conns: map[net.Conn]struct{}{}} }

func normalizeCIDR(s string) (net.IP, *net.IPNet, error) {
	ip, ipnet, err := net.ParseCIDR(strings.TrimSpace(s))
	if err != nil || ip.To4() == nil {
		return nil, nil, errors.New("invalid cidr")
	}
	ones, bits := ipnet.Mask.Size()
	if bits != 32 || ones < 24 || ones > 32 {
		return nil, nil, errors.New("cidr must be /24 or smaller")
	}
	if !ip.Equal(ipnet.IP) {
		return nil, nil, errors.New("cidr host bits must be zero")
	}
	return ip.To4(), ipnet, nil
}

// Apply 校验并应用配置：先关闭旧监听（不断既有连接），再重建全部监听。
func (s *Server) Apply(cfg Config) error {
	if cfg.ListenIP == "" {
		cfg.ListenIP = "0.0.0.0"
	}
	if cfg.PortBase == 0 {
		cfg.PortBase = 22000
	}
	if cfg.TargetPort == 0 {
		cfg.TargetPort = 22
	}
	built := make([]rule, 0, 1+len(cfg.Rules))
	if cfg.BoardCIDR != "" {
		ip, ipnet, err := normalizeCIDR(cfg.BoardCIDR)
		if err != nil {
			return err
		}
		if cfg.PortBase < 1 || cfg.PortBase > 65280 {
			return errors.New("port_base must be 1-65280")
		}
		if cfg.TargetPort < 1 || cfg.TargetPort > 65535 {
			return errors.New("target_port must be 1-65535")
		}
		if err := validateListenIP(cfg.ListenIP); err != nil {
			return err
		}
		r := rule{cfg: RuleConfig{CIDR: cfg.BoardCIDR}, cidr: cfg.BoardCIDR, netIP: ip, ipnet: ipnet, portBase: cfg.PortBase, targetPort: cfg.TargetPort, listenIP: cfg.ListenIP, enabled: true}
		r.fillPorts()
		built = append(built, r)
	}
	mainCIDR := cfg.BoardCIDR
	for i, rc := range cfg.Rules {
		cidr := rc.CIDR
		if cidr == "" {
			cidr = mainCIDR
		}
		if cidr == "" {
			return fmt.Errorf("rules[%d].cidr required", i)
		}
		ip, ipnet, err := normalizeCIDR(cidr)
		if err != nil {
			return fmt.Errorf("rules[%d].cidr: %v", i, err)
		}
		r := rule{cfg: rc, cidr: cidr, netIP: ip, ipnet: ipnet, portBase: rc.PortBase, targetPort: rc.TargetPort, listenIP: rc.ListenIP, enabled: true}
		if r.portBase == 0 {
			r.portBase = cfg.PortBase
		}
		if r.targetPort == 0 {
			r.targetPort = cfg.TargetPort
		}
		if r.listenIP == "" {
			r.listenIP = cfg.ListenIP
		}
		if rc.Enable != nil {
			r.enabled = *rc.Enable
		}
		if r.portBase < 1 || r.portBase > 65280 {
			return fmt.Errorf("rules[%d].port_base must be 1-65280", i)
		}
		if r.targetPort < 1 || r.targetPort > 65535 {
			return fmt.Errorf("rules[%d].target_port must be 1-65535", i)
		}
		if err := validateListenIP(r.listenIP); err != nil {
			return fmt.Errorf("rules[%d].listen_ip: %v", i, err)
		}
		r.fillPorts()
		built = append(built, r)
	}
	if len(built) > 8 {
		return errors.New("too many rules (max 8)")
	}
	if cfg.Enable && len(built) == 0 {
		return errors.New("enable requires at least one cidr")
	}

	// 停掉旧监听（不中断既有连接）
	s.mu.Lock()
	s.gen++
	old := s.listeners
	s.listeners = nil
	s.rules = built
	s.cfg = cfg
	s.running = false
	s.lastErr = ""
	s.mu.Unlock()
	for _, le := range old {
		_ = le.ln.Close()
	}
	if !cfg.Enable {
		return nil
	}

	var newListeners []listenerEntry
	var errs []string
	for ri := range built {
		if !built[ri].enabled {
			continue
		}
		for _, port := range built[ri].ports {
			addr := net.JoinHostPort(built[ri].listenIP, strconv.Itoa(port))
			ln, err := net.Listen("tcp", addr)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", addr, err))
				continue
			}
			built[ri].listening++
			newListeners = append(newListeners, listenerEntry{ln: ln, ruleIdx: ri, port: port})
		}
	}
	s.mu.Lock()
	myGen := s.gen
	s.listeners = newListeners
	s.rules = built
	s.running = true
	if len(errs) > 0 {
		s.lastErr = strings.Join(errs, "; ")
	}
	s.mu.Unlock()
	for _, le := range newListeners {
		go s.acceptLoop(le, myGen)
	}
	return nil
}

func validateListenIP(s string) error {
	if s == "" || s == "0.0.0.0" {
		return nil
	}
	if ip := net.ParseIP(s); ip == nil || ip.To4() == nil {
		return errors.New("invalid listen_ip")
	}
	return nil
}

func (r *rule) fillPorts() {
	r.ports = make([]int, 256)
	for i := 0; i < 256; i++ {
		r.ports[i] = r.portBase + i
	}
}

func (s *Server) acceptLoop(le listenerEntry, gen uint64) {
	for {
		c, err := le.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.gen != gen {
			s.mu.Unlock()
			_ = c.Close()
			return
		}
		var r rule
		ok := le.ruleIdx >= 0 && le.ruleIdx < len(s.rules)
		if ok {
			r = s.rules[le.ruleIdx]
		}
		s.mu.Unlock()
		if !ok {
			_ = c.Close()
			continue
		}
		go s.handleConn(c, r, le.port)
	}
}

func (s *Server) handleConn(client net.Conn, r rule, listenPort int) {
	n := listenPort - r.portBase
	if n < 1 || n > 254 {
		_ = client.Close()
		return
	}
	ip4 := r.netIP.To4()
	if ip4 == nil {
		_ = client.Close()
		return
	}
	targetIP := net.IPv4(ip4[0], ip4[1], ip4[2], byte(n))
	target := net.JoinHostPort(targetIP.String(), strconv.Itoa(r.targetPort))
	up, err := net.DialTimeout("tcp", target, 800*time.Millisecond)
	if err != nil {
		_ = client.Close()
		return
	}
	s.active.Add(1)
	s.trackConn(client, true)
	s.trackConn(up, true)
	defer func() {
		s.active.Add(-1)
		s.trackConn(client, false)
		s.trackConn(up, false)
		_ = client.Close()
		_ = up.Close()
	}()
	done := make(chan struct{}, 2)
	go func() {
		buf := make([]byte, 8192)
		_, _ = io.CopyBuffer(up, client, buf)
		done <- struct{}{}
	}()
	go func() {
		buf := make([]byte, 8192)
		_, _ = io.CopyBuffer(client, up, buf)
		done <- struct{}{}
	}()
	<-done
	_ = client.Close()
	_ = up.Close()
	<-done
}

func (s *Server) trackConn(c net.Conn, add bool) {
	s.connMu.Lock()
	if add {
		s.conns[c] = struct{}{}
	} else {
		delete(s.conns, c)
	}
	s.connMu.Unlock()
}

// Close 关闭全部监听与现有连接（进程退出清理用）。
func (s *Server) Close() {
	s.mu.Lock()
	s.gen++
	old := s.listeners
	s.listeners = nil
	s.running = false
	s.mu.Unlock()
	for _, le := range old {
		_ = le.ln.Close()
	}
	s.connMu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.connMu.Unlock()
}

// Lookup 查询板 IP 映射。
func (s *Server) Lookup(ipStr string) (listenPort int, target string, err error) {
	ip := net.ParseIP(strings.TrimSpace(ipStr)).To4()
	if ip == nil {
		return 0, "", errors.New("invalid ip")
	}
	s.mu.Lock()
	rules := append([]rule(nil), s.rules...)
	s.mu.Unlock()
	for _, r := range rules {
		if r.ipnet == nil || !r.ipnet.Contains(ip) {
			continue
		}
		n := int(ip[3])
		if n == 0 || n == 255 {
			return 0, "", errors.New("ip is network/broadcast address")
		}
		return r.portBase + n, net.JoinHostPort(ip.String(), strconv.Itoa(r.targetPort)), nil
	}
	return 0, "", errors.New("ip not in any forwarding cidr")
}

// Status 返回 /tcp_forward/status 字段。
func (s *Server) Status() map[string]any {
	s.mu.Lock()
	cfg := s.cfg
	rules := append([]rule(nil), s.rules...)
	running := s.running
	listenCount := len(s.listeners)
	lastErr := s.lastErr
	s.mu.Unlock()
	outs := make([]map[string]any, 0, len(rules))
	enabledRules := 0
	for _, r := range rules {
		if r.enabled {
			enabledRules++
		}
		ports := r.ports
		if ports == nil {
			ports = []int{}
		}
		outs = append(outs, map[string]any{
			"cidr":         r.cidr,
			"port_base":    r.portBase,
			"port_end":     r.portBase + 255,
			"target_port":  r.targetPort,
			"listen_ip":    r.listenIP,
			"host_ip":      cfg.BoardHost,
			"enable":       r.enabled,
			"listening":    r.enabled && r.listening > 0,
			"listen_count": r.listening,
			"ports":        ports,
		})
	}
	return map[string]any{
		"enable":             cfg.Enable,
		"running":            running,
		"listen_count":       listenCount,
		"active_conns":       s.active.Load(),
		"listen_ip":          cfg.ListenIP,
		"port_base":          cfg.PortBase,
		"target_port":        cfg.TargetPort,
		"board_cidr":         cfg.BoardCIDR,
		"board_host_ip":      cfg.BoardHost,
		"rules":              outs,
		"rule_count":         len(rules),
		"enabled_rule_count": enabledRules,
		"listen_capacity":    enabledRules * 256,
		"agent_policy":       cfg.AgentPolicy,
		"error":              lastErr,
	}
}
