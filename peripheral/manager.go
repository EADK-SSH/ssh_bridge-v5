// Package peripheral 协调 Share/TFTP、NFS、TCP 转发、局域网发现等外围服务。
package peripheral

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"ssh-bridge-v5/peripheral/discovery"
	"ssh-bridge-v5/peripheral/nfs"
	"ssh-bridge-v5/peripheral/share"
	"ssh-bridge-v5/peripheral/tcp_forward"
	"ssh-bridge-v5/peripheral/tftp"
)

// ButtonBrief 是外围发现/扫描需要的最小按钮摘要（由装配层从 service/device 提取后注入）。
type ButtonBrief struct {
	ID     string
	Label  string
	Enable bool
}

// Options 构造外围服务管理器。
//
// peripheral 不直接依赖 api/schema 或 service/device：配置快照、入站端口、
// 平台标识、版本和按钮提取均由装配层以回调/字符串注入（§3.9）。
type Options struct {
	Snapshot       func() map[string]any
	InboundSSH     func() (bool, int)
	ExtractButtons func(entry map[string]any) []ButtonBrief
	OSName         string
	Version        string
	WorkDir        string
	ExeDir         string
	HostIP         func() string
	HTTPPort       func() int
}

// Manager 持有全部外围服务实例。
type Manager struct {
	opts Options

	mu      sync.RWMutex
	fs      *share.FS
	rootErr string

	tftp *tftp.Server
	tcp  *tcpforward.Server
	nfs  *nfs.Manager
	disc *discovery.Server
}

// New 创建外围服务管理器。
func New(opts Options) *Manager {
	if opts.WorkDir == "" {
		opts.WorkDir = "."
	}
	return &Manager{
		opts: opts,
		tftp: tftp.New(),
		tcp:  tcpforward.New(),
		nfs:  nfs.New(opts.WorkDir, opts.ExeDir),
		disc: discovery.New(),
	}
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

func boardNames(snap map[string]any) []string {
	set := map[string]bool{}
	for _, sec := range []string{"boards", "ssh"} {
		for name := range mapOf(snap, sec) {
			set[name] = true
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Apply 从 Store 快照重新应用全部外围服务配置。
func (m *Manager) Apply() {
	if m.opts.Snapshot == nil {
		return
	}
	snap := m.opts.Snapshot()
	def := mapOf(snap, "default")
	tftpSec := mapOf(snap, "tftp")
	shareSec := mapOf(snap, "share")
	nfsSec := mapOf(snap, "nfs")
	tcpSec := mapOf(snap, "tcp_forward")
	bn := mapOf(snap, "board_net")
	discSec := mapOf(snap, "discovery")

	// 共享根：默认同为 share；任一被显式改到非默认值时以 share.root 优先
	root := strOf(tftpSec, "root", "share")
	if sr := strOf(shareSec, "root", "share"); sr != "" && sr != "share" {
		root = sr
	}
	if root == "" {
		root = "share"
	}
	boards := boardNames(snap)
	fs, err := share.New(m.opts.WorkDir, root, boolOf(tftpSec, "allow_write", true), boolOf(tftpSec, "create_board_dirs", true), boards)
	m.mu.Lock()
	oldFS := m.fs
	m.fs = fs
	if err != nil {
		m.rootErr = err.Error()
	} else {
		m.rootErr = ""
		// V4 兼容：首次启动只在缺失时补齐预置 tools/skills，绝不覆盖用户已有文件。
		share.SeedBundle(fs.AbsRoot())
	}
	m.mu.Unlock()
	_ = oldFS

	// TFTP
	tcfg := tftp.Config{
		Enable:          boolOf(tftpSec, "enable", false),
		Port:            intOf(tftpSec, "port", 69),
		BindIP:          strOf(tftpSec, "bind_ip", ""),
		Root:            root,
		AllowWrite:      boolOf(tftpSec, "allow_write", true),
		CreateBoardDirs: boolOf(tftpSec, "create_board_dirs", true),
	}
	if tcfg.BindIP == "" {
		tcfg.BindIP = strOf(bn, "host_ip", "")
	}
	_ = m.tftp.Apply(fs, tcfg)

	// TCP 转发
	mainCIDR := strOf(tcpSec, "board_cidr", "")
	if mainCIDR == "" {
		mainCIDR = strOf(bn, "cidr", "")
	}
	hostip := m.HostIP()
	tcpCfg := tcpforward.Config{
		Enable:      boolOf(tcpSec, "enable", false),
		ListenIP:    strOf(tcpSec, "listen_ip", "0.0.0.0"),
		PortBase:    intOf(tcpSec, "port_base", 22000),
		TargetPort:  intOf(tcpSec, "target_port", 22),
		BoardCIDR:   mainCIDR,
		BoardHost:   strOf(bn, "host_ip", ""),
		AgentPolicy: fmt.Sprintf("优先使用系统 ~/.ssh/config 的 ProxyJump/LocalForward；无系统能力时使用本机 TCP 转发：ssh -p <listen_port> root@127.0.0.1（本机对外 IP %s）", hostip),
	}
	if rawRules, ok := tcpSec["rules"].([]any); ok {
		for _, rv := range rawRules {
			rm, ok := rv.(map[string]any)
			if !ok {
				continue
			}
			rc := tcpforward.RuleConfig{
				CIDR:       strOf(rm, "cidr", ""),
				PortBase:   intOf(rm, "port_base", 0),
				TargetPort: intOf(rm, "target_port", 0),
				ListenIP:   strOf(rm, "listen_ip", ""),
			}
			if ev, ok := rm["enable"].(bool); ok {
				evCopy := ev
				rc.Enable = &evCopy
			}
			tcpCfg.Rules = append(tcpCfg.Rules, rc)
		}
	}
	_ = m.tcp.Apply(tcpCfg)

	// NFS
	nfsCfg := nfs.Config{
		Enable:      boolOf(nfsSec, "enable", false),
		Root:        strOf(nfsSec, "root", "share"),
		ExportAlias: strOf(nfsSec, "export_alias", "/share"),
		UID:         intOf(nfsSec, "uid", 0),
		GID:         intOf(nfsSec, "gid", 0),
	}
	m.nfs.Apply(nfsCfg, hostip)

	// 局域网发现
	dport := intOf(discSec, "port", 18071)
	denable := boolOf(discSec, "enable", true)
	m.disc.Apply(denable, dport, func(proto string) map[string]any {
		return m.discoveryPayload(proto)
	})
	_ = def
}

// httpPort 返回实际对外 HTTP 端口（运行时 --port 覆盖优先于配置）。
func (m *Manager) httpPort() int {
	if m.opts.HTTPPort != nil {
		if p := m.opts.HTTPPort(); p > 0 {
			return p
		}
	}
	return 18081
}

// HostIP 返回对外 IP。
func (m *Manager) HostIP() string {
	if m.opts.HostIP != nil {
		if ip := m.opts.HostIP(); ip != "" {
			return ip
		}
	}
	return "127.0.0.1"
}

// discoveryPayload 组装发现应答（只包含 discoverable=true 的通道摘要）。
func (m *Manager) discoveryPayload(proto string) map[string]any {
	if m.opts.Snapshot == nil {
		return nil
	}
	snap := m.opts.Snapshot()
	def := mapOf(snap, "default")
	alias := strOf(def, "alias", "")
	if alias == "" {
		if hn, err := os.Hostname(); err == nil {
			alias = hn
		} else {
			alias = m.HostIP()
		}
	}
	boards := []map[string]any{}
	for _, sec := range []string{"boards", "ssh"} {
		for name, raw := range mapOf(snap, sec) {
			ent, _ := raw.(map[string]any)
			if !boolOf(ent, "discoverable", true) {
				continue
			}
			bs := []map[string]any{}
			var btns []ButtonBrief
			if m.opts.ExtractButtons != nil {
				btns = m.opts.ExtractButtons(ent)
			}
			for _, b := range btns {
				if len(bs) >= 64 {
					break
				}
				bs = append(bs, map[string]any{"id": b.ID, "label": b.Label, "enable": b.Enable})
			}
			boards = append(boards, map[string]any{"name": name, "type": sec, "buttons": bs})
		}
	}
	inboundPort := 0
	if m.opts.InboundSSH != nil {
		_, inboundPort = m.opts.InboundSSH()
	}
	return map[string]any{
		"alias":              alias,
		"http_port":          m.httpPort(),
		"version":            m.opts.Version,
		"platform":           m.opts.OSName,
		"boards":             boards,
		"inbound_ssh_port":   inboundPort,
		"inbound_ssh_shared": true,
		"host_ip":            m.HostIP(),
	}
}

// FS 返回当前共享文件服务。
func (m *Manager) FS() *share.FS {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.fs
}

// RootError 返回共享根初始化错误。
func (m *Manager) RootError() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rootErr
}

// TFTP / TCP / NFS / Discovery 访问器。
func (m *Manager) TFTP() *tftp.Server           { return m.tftp }
func (m *Manager) TCP() *tcpforward.Server      { return m.tcp }
func (m *Manager) NFS() *nfs.Manager            { return m.nfs }
func (m *Manager) Discovery() *discovery.Server { return m.disc }

// DiscoveredSummary 返回发现服务状态和本机 IP 信息。
func (m *Manager) LocalIPs() []map[string]any {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []map[string]any{}
	}
	out := []map[string]any{}
	for _, ifc := range ifaces {
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil {
				continue
			}
			out = append(out, map[string]any{
				"ip":          ip4.String(),
				"interface":   ifc.Name,
				"is_loopback": ifc.Flags&net.FlagLoopback != 0,
				"is_up":       ifc.Flags&net.FlagUp != 0,
			})
		}
	}
	return out
}

// Scan 组装 /agent/scan 响应：本机 IP、候选板卡、登录候选、通道按钮摘要与能力摘要。
func (m *Manager) Scan() map[string]any {
	snap := map[string]any{}
	if m.opts.Snapshot != nil {
		snap = m.opts.Snapshot()
	}
	def := mapOf(snap, "default")
	loginCands := []map[string]any{}
	if arr, ok := def["login_credentials"].([]any); ok {
		for _, it := range arr {
			if mm, ok := it.(map[string]any); ok {
				loginCands = append(loginCands, map[string]any{
					"username": strOf(mm, "username", ""),
					"password": strOf(mm, "password", ""),
				})
			}
		}
	}
	local := []map[string]any{}
	discover := []map[string]any{}
	for _, sec := range []string{"boards", "ssh"} {
		for name, raw := range mapOf(snap, sec) {
			ent, _ := raw.(map[string]any)
			bs := []map[string]any{}
			var extBtns []ButtonBrief
			if m.opts.ExtractButtons != nil {
				extBtns = m.opts.ExtractButtons(ent)
			}
			for _, b := range extBtns {
				if len(bs) >= 64 {
					break
				}
				bs = append(bs, map[string]any{"id": b.ID, "label": b.Label, "enable": b.Enable})
			}
			chLogin := []map[string]any{}
			if u := strOf(ent, "target_username", ""); u != "" {
				chLogin = append(chLogin, map[string]any{"username": u, "password": strOf(ent, "target_password", "")})
			}
			if arr, ok := ent["login_credentials"].([]any); ok {
				for _, it := range arr {
					if mm, ok := it.(map[string]any); ok {
						chLogin = append(chLogin, map[string]any{"username": strOf(mm, "username", ""), "password": strOf(mm, "password", "")})
					}
				}
			}
			item := map[string]any{
				"name":              name,
				"type":              sec,
				"discoverable":      boolOf(ent, "discoverable", true),
				"buttons":           bs,
				"login_credentials": chLogin,
				"capabilities":      map[string]any{"serial": sec == "boards", "ssh_link": sec == "ssh", "actions": len(bs) > 0},
			}
			local = append(local, item)
			if item["discoverable"].(bool) {
				discover = append(discover, map[string]any{"name": name, "type": sec, "host_ip": m.HostIP(), "http_port": m.httpPort(), "source": "local"})
			}
		}
	}
	sort.Slice(local, func(i, j int) bool { return local[i]["name"].(string) < local[j]["name"].(string) })
	alias := strOf(def, "alias", "")
	if alias == "" {
		if hn, err := os.Hostname(); err == nil {
			alias = hn
		}
	}
	ips := m.LocalIPs()
	ipList := make([]string, 0, len(ips))
	for _, it := range ips {
		ipList = append(ipList, it["ip"].(string))
	}
	return map[string]any{
		"host_ip":           m.HostIP(),
		"alias":             alias,
		"http_port":         m.httpPort(),
		"local_ips":         ipList,
		"interfaces":        ips,
		"channels":          local,
		"candidates":        discover,
		"login_candidates":  loginCands,
		"login_credentials": loginCands, // V4 兼容字段（eadk_board.py ensure/login 读取）
		"discovery":         m.disc.Status(),
		"capabilities": map[string]any{
			"share": true, "tftp": true, "nfs": true, "tcp_forward": true,
			"discovery": true, "actions": true, "inbound_ssh": true, "serial": true,
		},
	}
}

// Close 停止全部外围服务。
func (m *Manager) Close() {
	m.tftp.Close()
	m.tcp.Close()
	m.nfs.Close()
	m.disc.Close()
}

// EnsureRootDir 供初始化使用。
func EnsureRootDir(workDir, root string) string {
	if filepath.IsAbs(root) {
		return root
	}
	return filepath.Join(workDir, strings.TrimSpace(root))
}
