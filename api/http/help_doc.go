package httpapi

import (
	_ "embed"
	"fmt"
	"html"
	"net"
	"net/url"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"ssh-bridge-v5/api/help"
	"ssh-bridge-v5/service/device"
)

//go:embed help_global_template.md
var helpGlobalTemplate string

//go:embed help_channel_template.md
var helpChannelTemplate string

// helpChannelInfo 是运行时通道摘要，用于 Agent 手册的通道表与单通道预填命令。
type helpChannelInfo struct {
	Name        string
	Kind        string // serial / ssh
	Key         string // board / link
	Detail      string
	User        string
	State       string
	Term        string
	Buttons     []string
	ButtonsFull []device.Button
}

func snapSub(snap map[string]any, keys ...string) map[string]any {
	cur := snap
	for _, k := range keys {
		m, ok := cur[k].(map[string]any)
		if !ok {
			return nil
		}
		cur = m
	}
	return cur
}

func snapStr(m map[string]any, k, def string) string {
	if m == nil {
		return def
	}
	if v, ok := m[k]; ok && v != nil {
		s := strings.TrimSpace(fmt.Sprint(v))
		if s != "" && s != "<nil>" {
			return s
		}
	}
	return def
}

func snapInt(m map[string]any, k string, def int) int {
	if m == nil {
		return def
	}
	if v, ok := m[k]; ok && v != nil {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		case int64:
			return int(n)
		}
	}
	return def
}

func snapBool(m map[string]any, k string, def bool) bool {
	if m == nil {
		return def
	}
	if v, ok := m[k].(bool); ok {
		return v
	}
	return def
}

// helpRuntime 汇总生成手册所需的本机运行时信息。
func (s *Server) helpRuntime(base string) (channels []helpChannelInfo, snap map[string]any) {
	snap = map[string]any{}
	if s.opts.Store != nil {
		snap = s.opts.Store.Snapshot()
	}
	if s.opts.Bridge == nil {
		return nil, snap
	}
	names := s.opts.Bridge.Names()
	sort.Strings(names)
	for _, n := range names {
		ch, err := s.opts.Bridge.AnyChannel(n)
		if err != nil {
			continue
		}
		probe := ch.Probe()
		item := s.agentStateItem(ch)
		ci := helpChannelInfo{Name: n, Kind: "serial", Key: "board"}
		if fmt.Sprint(probe["channel_type"]) == "link" {
			ci.Kind = "ssh"
			ci.Key = "link"
		}
		ci.State = fmt.Sprint(probe["state"])
		ci.Term = fmt.Sprint(probe["terminal"])
		if arr, ok := item["buttons"].([]string); ok {
			ci.Buttons = arr
		}
		if entry, ok := s.lookupChannelEntry(n); ok {
			btns, _, _ := device.ExtractButtons(entry)
			ci.ButtonsFull = btns
			if len(ci.Buttons) == 0 {
				for _, bt := range btns {
					if bt.Enable {
						ci.Buttons = append(ci.Buttons, bt.ID)
					}
				}
			}
		}
		if ci.Kind == "ssh" {
			cfg := snapSub(snap, "ssh", n)
			host := snapStr(cfg, "target_host", snapStr(cfg, "host", "?"))
			port := snapStr(cfg, "target_port", snapStr(cfg, "port", "22"))
			ci.Detail = host + ":" + port
			ci.User = snapStr(cfg, "target_username", snapStr(cfg, "username", ""))
		} else {
			cfg := snapSub(snap, "boards", n)
			dev := snapStr(cfg, "serial_device", snapStr(cfg, "device", "?"))
			baud := snapStr(cfg, "baudrate", "")
			ci.Detail = dev
			if baud != "" {
				ci.Detail += "@" + baud
			}
			ci.User = snapStr(cfg, "target_username", "")
		}
		channels = append(channels, ci)
	}
	return channels, snap
}

func helpKeyFor(channels []helpChannelInfo, name string) string {
	for _, c := range channels {
		if c.Name == name {
			return c.Key
		}
	}
	return ""
}

func helpCurlCmd() string {
	if runtime.GOOS == "windows" {
		return "curl.exe"
	}
	return "curl"
}

func helpOSName() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "darwin":
		return "macOS"
	default:
		return runtime.GOOS
	}
}

type helpEnv struct {
	Base         string
	Curl         string
	OSName       string
	AgentIP      string
	BoardCIDR    string
	BoardIP      string
	BoardHostIP  string
	ServerIP     string
	BoardExample string
	HTTPPort     int
	InboundPort  int
	TFTPPort     int
	TFTPEnable   bool
	TFTPBind     string
	ShareRoot    string
	NFSEnable    bool
	NFSExport    string
	TokenReq     bool
	TCPEnable    bool
	TCPBase      int
	TCPTarget    int
	TCPCIDR      string
	TCPListenIP  string
}

func (s *Server) newHelpEnv(base string, snap map[string]any) helpEnv {
	webCfg := snapSub(snap, "web")
	agentNet := snapSub(snap, "agent_net")
	boardNet := snapSub(snap, "board_net")
	inboundCfg := snapSub(snap, "inbound_ssh")
	tftpCfg := snapSub(snap, "tftp")
	nfsCfg := snapSub(snap, "nfs")
	tcpCfg := snapSub(snap, "tcp_forward")

	base = strings.TrimRight(strings.TrimSpace(base), "/")
	agentIP := snapStr(agentNet, "host_ip", "")
	if agentIP == "" && s.opts.HostIPFn != nil {
		agentIP = s.opts.HostIPFn()
	}
	if agentIP == "" {
		agentIP = s.opts.HostIP
	}
	if agentIP == "" {
		agentIP = "127.0.0.1"
	}
	boardCIDR := snapStr(boardNet, "cidr", "(未配置)")
	boardIP := snapStr(boardNet, "host_ip", "")
	if boardIP == "" {
		boardIP = "(未配置)"
	}
	tftpBind := snapStr(tftpCfg, "bind_ip", "")
	serverIP := tftpBind
	if serverIP == "" || serverIP == "0.0.0.0" || serverIP == "::" {
		if boardIP != "(未配置)" {
			serverIP = boardIP
		} else {
			serverIP = agentIP
		}
	}
	boardHostIP := boardIP
	if boardHostIP == "(未配置)" {
		boardHostIP = serverIP
	}
	httpPort := snapInt(webCfg, "port", 0)
	if u, err := url.Parse(base); err == nil && u.Port() != "" {
		if n := snapInt(map[string]any{"p": u.Port()}, "p", 0); n > 0 {
			httpPort = n
		} else if v, e := net.LookupPort("tcp", u.Port()); e == nil {
			httpPort = v
		}
	}
	if httpPort == 0 {
		httpPort = 80
	}
	shareRoot := snapStr(tftpCfg, "root", "share")
	if shareRoot == "" {
		shareRoot = "share"
	}
	nfsExport := snapStr(nfsCfg, "export", "")
	if nfsExport == "" || nfsExport == "(未配置)" {
		if s.periph != nil {
			if st := s.periph.NFS().Status(); st != nil {
				if ex, ok := st["export"].(string); ok && strings.TrimSpace(ex) != "" {
					nfsExport = ex
				}
			}
		}
	}
	if nfsExport == "" {
		alias := snapStr(nfsCfg, "export_alias", "/share")
		nfsExport = fmt.Sprintf("%s:%s", serverIP, alias)
	}
	tcpCIDR := snapStr(tcpCfg, "board_cidr", "")
	if tcpCIDR == "" && boardCIDR != "(未配置)" {
		tcpCIDR = boardCIDR
	}
	if tcpCIDR == "" {
		tcpCIDR = "(未配置)"
	}
	env := helpEnv{
		Base:         base,
		Curl:         helpCurlCmd(),
		OSName:       helpOSName(),
		AgentIP:      agentIP,
		BoardCIDR:    boardCIDR,
		BoardIP:      boardIP,
		BoardHostIP:  boardHostIP,
		ServerIP:     serverIP,
		BoardExample: helpBoardExampleIP(boardCIDR),
		HTTPPort:     httpPort,
		InboundPort:  snapInt(inboundCfg, "port", s.opts.InboundSSHPort),
		TFTPPort:     snapInt(tftpCfg, "port", 69),
		TFTPEnable:   snapBool(tftpCfg, "enable", true),
		TFTPBind:     snapStr(tftpCfg, "bind_ip", "0.0.0.0"),
		ShareRoot:    shareRoot,
		NFSEnable:    snapBool(nfsCfg, "enable", false),
		NFSExport:    nfsExport,
		TokenReq:     snapBool(webCfg, "require_token", false),
		TCPBase:      snapInt(tcpCfg, "port_base", 39230),
		TCPTarget:    snapInt(tcpCfg, "target_port", 22),
		TCPCIDR:      tcpCIDR,
		TCPListenIP:  snapStr(tcpCfg, "listen_ip", "0.0.0.0"),
		TCPEnable:    snapBool(tcpCfg, "enable", false),
	}
	return env
}

func helpBoardExampleIP(cidr string) string {
	ip, ipnet, err := net.ParseCIDR(strings.TrimSpace(cidr))
	if err != nil || ip.To4() == nil {
		return "192.168.0.100"
	}
	base := ip.Mask(ipnet.Mask).To4()
	if base == nil {
		return "192.168.0.100"
	}
	out := make(net.IP, 4)
	copy(out, base)
	if out[3] <= 250 {
		out[3] += 100
	} else {
		out[3] = 100
	}
	if !ipnet.Contains(out) {
		copy(out, base)
		out[3] = 100
		if !ipnet.Contains(out) {
			out[3] = 1
		}
	}
	return out.String()
}

func helpBool(v bool) string {
	if v {
		return "启用"
	}
	return "未启用"
}

func helpReplace(tpl string, tokens map[string]string) string {
	keys := make([]string, 0, len(tokens))
	for k := range tokens {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		pairs = append(pairs, k, tokens[k])
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

func helpAccessTable(env helpEnv) string {
	var b strings.Builder
	size := func() string {
		return ""
	}
	_ = size
	fmt.Fprintf(&b, "| 项 | 当前值 | 说明 |\n|------|----------|------|\n")
	fmt.Fprintf(&b, "| Base URL | `%s` | 下文 %s 默认前缀；同机可用 `http://127.0.0.1:%d` |\n", env.Base, env.Curl, env.HTTPPort)
	if env.TokenReq {
		fmt.Fprintf(&b, "| 鉴权 | **需要 Token** | 业务接口加 `-H \"Authorization: Bearer <token>\"`；`/health`、`/version`、静态页免 Token |\n")
	} else {
		fmt.Fprintf(&b, "| 鉴权 | 当前无需 Token | `web.require_token=false` |\n")
	}
	fmt.Fprintf(&b, "| Agent 侧访问 IP | `%s` | `agent_net.host_ip` / 本机出口 IP；Agent 访问 HTTP、Share、TFTP、NFS 用 |\n", env.AgentIP)
	fmt.Fprintf(&b, "| 板网网段（CIDR） | `%s` | `board_net.cidr` |\n", env.BoardCIDR)
	fmt.Fprintf(&b, "| 桥在板网 IP | `%s` | `board_net.host_ip`；板/U-Boot 的 `serverip` 默认也是它 |\n", env.BoardIP)
	fmt.Fprintf(&b, "| 板示例 IP | `%s` | 由板网 CIDR 推导的示例，真实板 IP 以现场为准 |\n", env.BoardExample)
	fmt.Fprintf(&b, "| TFTP serverip | `%s` | `tftp.bind_ip` 为空或 `0.0.0.0` 时取桥在板网 IP |\n", env.ServerIP)
	fmt.Fprintf(&b, "| TFTP | %s · 端口 `%d` · 绑定 `%s` · 根 `%s` | 板侧 `serverip=%s`；Agent 用 `%s:%d` |\n", helpBool(env.TFTPEnable), env.TFTPPort, env.TFTPBind, env.ShareRoot, env.ServerIP, env.AgentIP, env.TFTPPort)
	fmt.Fprintf(&b, "| NFS | %s · 导出 `%s` | 与 TFTP/Share 同根目录 `%s` |\n", helpBool(env.NFSEnable), env.NFSExport, env.ShareRoot)
	fmt.Fprintf(&b, "| HTTP share | `http://%s:%d/share/` | 与 TFTP/NFS 同一目录树；也支持 `/tftp/files` 列表 |\n", env.AgentIP, env.HTTPPort)
	fmt.Fprintf(&b, "| 共享入站 SSH 网关 | 端口 `%d` | `ssh -p %d <通道名>@<桥 IP>`；独立于出站 SSH Link |\n", env.InboundPort, env.InboundPort)
	fmt.Fprintf(&b, "| TCP 转发 | %s · `port_base=%d` · `target_port=%d` · 网段 `%s` | 映射公式见 §4.3 |\n", helpBool(env.TCPEnable), env.TCPBase, env.TCPTarget, env.TCPCIDR)
	return b.String()
}

func helpChannelTable(channels []helpChannelInfo) string {
	var b strings.Builder
	b.WriteString("| 通道名 | 类型 | **参数键** | 设备/目标 | 用户 | 终端状态 | 按钮（启用） | **单通道手册** |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|\n")
	if len(channels) == 0 {
		b.WriteString("| （当前无通道） | - | - | - | - | - | - | 先在网页配置中心添加通道 |\n")
		return b.String()
	}
	for _, c := range channels {
		btns := "无（−）"
		if len(c.Buttons) > 0 {
			btns = strings.Join(c.Buttons, ", ")
		}
		user := c.User
		if user == "" {
			user = "-"
		}
		fmt.Fprintf(&b, "| `%s` | %s | **%s=** | `%s` | %s | %s | %s | `GET /agent-help/%s` |\n",
			c.Name, c.Kind, c.Key, c.Detail, user, c.State, btns, c.Name)
	}
	return b.String()
}

func helpCurrentContext(channels []helpChannelInfo, env helpEnv) string {
	if len(channels) == 0 {
		return "当前没有已配置通道；先在配置中心添加通道，再按对应板名拉取单通道手册。\n"
	}
	c := channels[0]
	key := c.Key
	body := func(extra ...string) string {
		kv := append([]string{key, c.Name}, extra...)
		return jqJSON(kv...)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "下面以 `%s`（`%s=%s`）为例；换板只改通道名与参数键（`board=`/`link=`）。\n\n", c.Name, key, c.Name)
	fmt.Fprintf(&b, "注：1. 看状态 / 终端态\n%s -s \"%s/status?%s=%s&view=agent\"\n\n%s -s \"%s/agent/probe?%s=%s\"\n\n", env.Curl, env.Base, key, c.Name, env.Curl, env.Base, key, c.Name)
	fmt.Fprintf(&b, "注：2. 取锁（同一 `X-Agent-Session`，结束必须解锁）\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", "3600000"), env.Base)
	fmt.Fprintf(&b, "注：3. 清日志\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/clear\n\n", env.Curl, body(), env.Base)
	fmt.Fprintf(&b, "注：4. 发命令\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/command\n\n", env.Curl, body("command", "uname -a"), env.Base)
	fmt.Fprintf(&b, "注：5. 等待（静默 300ms；或改用 `/wait` 文本、sleep 2）\n%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/wait\n\n", env.Curl, body("mode", "idle", "idle_ms", "300", "min_bytes", "1", "timeout_ms", "30000"), env.Base)
	fmt.Fprintf(&b, "注：6. 读日志（只读 clear 后新输出）\n%s -s \"%s/log?%s=%s\"\n\n", env.Curl, env.Base, key, c.Name)
	fmt.Fprintf(&b, "注：7. 解锁\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)
	fmt.Fprintf(&b, "只想一次拿输出：把第 3–6 步换成 `POST /agent/exec`：\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/agent/exec\n", env.Curl, body("command", "uname -a", "timeout", "60"), env.Base)
	return b.String()
}

func helpTCPForwardSection(env helpEnv) string {
	var b strings.Builder
	fmt.Fprintf(&b, "当前：%s，`port_base=%d`，`target_port=%d`，`board_cidr=%s`，`listen_ip=%s`。\n\n", helpBool(env.TCPEnable), env.TCPBase, env.TCPTarget, env.TCPCIDR, env.TCPListenIP)
	b.WriteString("| 板 IP（示例） | 板端口 | 桥外网 IP 监听端口 |\n|---|---|---|\n")
	parts := strings.Split(env.BoardExample, ".")
	if len(parts) == 4 {
		var last int
		fmt.Sscanf(parts[3], "%d", &last)
		fmt.Fprintf(&b, "| `%s` | `%d` | `%d`（%d+%d） |\n\n", env.BoardExample, env.TCPTarget, env.TCPBase+last, env.TCPBase, last)
	}
	fmt.Fprintf(&b, "注：查配置 / 状态 / 查某板映射\n%s -s %s/tcp_forward/config\n\n%s -s %s/tcp_forward/status\n\n%s -s \"%s/tcp_forward/map?ip=%s\"\n\n", env.Curl, env.Base, env.Curl, env.Base, env.Curl, env.Base, env.BoardExample)
	cidrArg := env.TCPCIDR
	if cidrArg == "" || strings.HasPrefix(cidrArg, "(") {
		cidrArg = "192.168.0.0/24"
	}
	fmt.Fprintf(&b, "注：开启主规则（按现场网段与端口改）\n%s -s -X POST -H \"Content-Type: application/json\" -d '{\"enable\":true,\"board_cidr\":\"%s\",\"port_base\":%d,\"target_port\":%d,\"listen_ip\":\"%s\"}' %s/tcp_forward/config\n\n", env.Curl, cidrArg, env.TCPBase, env.TCPTarget, env.TCPListenIP, env.Base)
	fmt.Fprintf(&b, "注：经桥连板 sshd（端口 = port_base + 板 IP 末字节）\nssh -p <映射端口> root@<桥外网IP>\n")
	return b.String()
}

func helpLoginCandidates(snap map[string]any, channel string) string {
	var b strings.Builder
	b.WriteString("| 来源 | 用户名 | 密码 |\n|---|---|---|\n")
	added := 0
	addRow := func(src, user, pass string) {
		if strings.TrimSpace(user) == "" {
			return
		}
		pw := "（未配置）"
		if strings.TrimSpace(pass) != "" {
			pw = "（已配置，本页不回显）"
		}
		fmt.Fprintf(&b, "| %s | `%s` | %s |\n", src, strings.ReplaceAll(user, "|", "\\|"), pw)
		added++
	}
	def := snapSub(snap, "default")
	if arr, ok := def["login_credentials"].([]any); ok {
		for i, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			addRow(fmt.Sprintf("`default.login_credentials[%d]`", i), snapStr(m, "username", snapStr(m, "user", "")), snapStr(m, "password", snapStr(m, "pass", "")))
		}
	}
	boardsCfg := snapSub(snap, "boards")
	sshCfg := snapSub(snap, "ssh")
	for _, sec := range []struct {
		name string
		cfg  map[string]any
	}{{"boards", boardsCfg}, {"ssh", sshCfg}} {
		if channel != "" {
			cfg := snapSub(sec.cfg, channel)
			addRow(fmt.Sprintf("通道 `%s`（%s）", channel, sec.name), snapStr(cfg, "target_username", ""), snapStr(cfg, "target_password", ""))
			break
		}
	}
	if added == 0 {
		b.WriteString("| - | - | （未配置登录候选） |\n")
	}
	b.WriteString("\n注：密码为敏感信息，本页只显示是否已配置；登录动作须用户确认，禁止把密码写进日志或公开分享。\n")
	return b.String()
}

func helpOpsSection(ops []help.Operation, includeOps bool, base string) string {
	var b strings.Builder
	if includeOps {
		fmt.Fprintf(&b, "## 10. 公开操作总览（%d 条）\n\n", len(ops))
		b.WriteString("机器可读同源：`GET /operations`、`GET /api/help`（含参数示例）；下表只列名称/方法/路径/说明。\n\n")
		b.WriteString("| # | 操作 | 方法 | 路径 | 说明 |\n|---|---|---|---|---|\n")
		for i, o := range ops {
			desc := strings.ReplaceAll(o.Description, "|", "\\|")
			desc = strings.ReplaceAll(desc, "\n", " ")
			fmt.Fprintf(&b, "| %d | %s | %s | `%s` | %s |\n", i+1, o.Name, o.Method, o.Path, desc)
		}
	}
	b.WriteString("\n---\n机械可读：`GET /api/help`（含参数示例）· `GET /operations` · 本文 Markdown：`GET /agent-help?format=md` · 独立 HTML：`GET /agent-help?format=html`。\n")
	return b.String()
}

// buildHelpMarkdown 生成完整的 Agent 控制手册（运行时感知，弱模型可照着复制 curl）。
func (s *Server) buildHelpMarkdown(ops []help.Operation, channel, base string) string {
	return s.buildHelpMarkdownOpts(ops, channel, base, true)
}

// buildHelpMarkdownOpts 的 includeOps=false 供 Web 手册页使用：页面下方已有可搜索操作表，
// 去掉正文末尾重复的「公开操作总览」大表，避免页面冗长。
func (s *Server) buildHelpMarkdownOpts(ops []help.Operation, channel, base string, includeOps bool) string {
	channels, snap := s.helpRuntime(base)
	if channel != "" && helpKeyFor(channels, channel) != "" {
		return s.buildChannelMarkdown(ops, channels, snap, channel, base, includeOps)
	}
	env := s.newHelpEnv(base, snap)
	tokens := map[string]string{
		"{{BASE}}":                env.Base,
		"{{CURL}}":                env.Curl,
		"{{OS_NAME}}":             env.OSName,
		"{{AGENT_IP}}":            env.AgentIP,
		"{{BOARD_CIDR}}":          env.BoardCIDR,
		"{{BOARD_IP}}":            env.BoardIP,
		"{{BOARD_HOST_IP}}":       env.BoardHostIP,
		"{{SERVERIP}}":            env.ServerIP,
		"{{BOARD_EXAMPLE_IP}}":    env.BoardExample,
		"{{HTTP_PORT}}":           fmt.Sprintf("%d", env.HTTPPort),
		"{{INBOUND_PORT}}":        fmt.Sprintf("%d", env.InboundPort),
		"{{TFTP_PORT}}":           fmt.Sprintf("%d", env.TFTPPort),
		"{{SHARE_ROOT}}":          env.ShareRoot,
		"{{NFS_EXPORT}}":          env.NFSExport,
		"{{ACCESS_TABLE}}":        helpAccessTable(env),
		"{{CHANNEL_TABLE}}":       helpChannelTable(channels),
		"{{EXAMPLE_CHANNEL}}":     "",
		"{{EXAMPLE_KEY}}":         "",
		"{{CURRENT_CONTEXT}}":     helpCurrentContext(channels, env),
		"{{TCP_FORWARD_SECTION}}": helpTCPForwardSection(env),
		"{{NFS_STATUS_LINE}}":     fmt.Sprintf("%s，导出 `%s`", helpBool(env.NFSEnable), env.NFSExport),
		"{{TFTP_STATUS_LINE}}":    fmt.Sprintf("%s，端口 `%d`，根 `%s`，serverip `%s`", helpBool(env.TFTPEnable), env.TFTPPort, env.ShareRoot, env.ServerIP),
		"{{LOGIN_CANDIDATES}}":    helpLoginCandidates(snap, ""),
		"{{OPS_SECTION}}":         helpOpsSection(ops, includeOps, env.Base),
	}
	if len(channels) > 0 {
		tokens["{{EXAMPLE_CHANNEL}}"] = channels[0].Name
		tokens["{{EXAMPLE_KEY}}"] = channels[0].Key
	}
	return helpReplace(helpGlobalTemplate, tokens)
}

func findChannel(channels []helpChannelInfo, name string) (helpChannelInfo, bool) {
	for _, c := range channels {
		if c.Name == name {
			return c, true
		}
	}
	return helpChannelInfo{}, false
}

func buttonHas(btn device.Button, words ...string) bool {
	txt := strings.ToLower(btn.ID + " " + btn.Label)
	for _, w := range words {
		if strings.Contains(txt, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

func helpButtonEnabled(btns []device.Button, words ...string) (device.Button, bool) {
	for _, bt := range btns {
		if bt.Enable && buttonHas(bt, words...) {
			return bt, true
		}
	}
	return device.Button{}, false
}

func helpButtonAny(btns []device.Button, words ...string) (device.Button, bool) {
	for _, bt := range btns {
		if buttonHas(bt, words...) {
			return bt, true
		}
	}
	return device.Button{}, false
}

func helpButtonTable(btns []device.Button) string {
	if len(btns) == 0 {
		return "本通道**没有按钮**：能力表全部是 `−`；**禁止猜** `power_on`/`power_off`/`reboot`/`enter_uboot` 等 id。\n"
	}
	var b strings.Builder
	b.WriteString("| id | 名称 | 启用 | 后端 | 能否用 |\n|---|---|---|---|---|\n")
	for _, bt := range btns {
		en := "否"
		use := "− 禁用，禁止用"
		if bt.Enable {
			en = "是"
			use = "+ 可用"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | %s |\n", bt.ID, bt.Label, en, bt.Backend, use)
	}
	return b.String()
}

func helpChannelButtonsSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	if len(c.ButtonsFull) == 0 {
		b.WriteString("本通道**没有按钮**（能力表全部 `−`）；**禁止猜** `power_on` / `power_off` / `reboot` / `enter_uboot`。\n\n")
		if c.Kind == "serial" {
			b.WriteString("需要软重启时，确认用户授权后用 `/command` 发系统重启命令（如 `reboot`）；能进 U-Boot 时用 `/send_keys` 轮询空格/`<c-c>`。\n")
		} else {
			b.WriteString("SSH-Link **禁止对远端主机重启**；如确需重启，必须由用户在目标主机侧执行或另行明确授权。\n")
		}
		return b.String()
	}
	b.WriteString(helpButtonTable(c.ButtonsFull))
	b.WriteString("\n注：查按钮（agent 精简视图）\n")
	fmt.Fprintf(&b, "%s -s \"%s/actions?%s=%s&view=agent\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	usable := 0
	for _, bt := range c.ButtonsFull {
		if !bt.Enable {
			continue
		}
		usable++
		b.WriteString("注：执行 `" + bt.ID + "`（" + bt.Label + "）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\",\"id\":\"%s\"}' %s/action\n\n", env.Curl, c.Key, c.Name, bt.ID, env.Base)
	}
	if usable == 0 {
		b.WriteString("本通道按钮均被禁用（`−`）：**禁止执行**，先由用户在网页 `/board-actions` 启用或修正。\n")
	}
	if c.Kind == "serial" {
		if _, ok := helpButtonEnabled(c.ButtonsFull, "reboot", "重启"); !ok {
			b.WriteString("重启：没有启用的重启按钮；确认用户授权后可 `/command` 发系统 `reboot`（或按系统用 `reboot -f`）。\n")
		}
	} else {
		b.WriteString("**SSH-Link 禁止对远端主机重启**；不要因为没有按钮就向远端发 `reboot`。\n")
	}
	b.WriteString("\n注意：V5 `/action` **不检查 enable、不过 Agent 锁**；只执行用户已授权的按钮，执行前先核对上表 `+`。\n")
	return b.String()
}

func helpCapabilityTable(c helpChannelInfo) string {
	reboot := "−"
	uboot := "−"
	buttons := "−"
	if len(c.Buttons) > 0 {
		buttons = "+ " + strings.Join(c.Buttons, ", ")
	}
	if bt, ok := helpButtonEnabled(c.ButtonsFull, "reboot", "重启"); ok {
		reboot = "+ `" + bt.ID + "`"
	} else if c.Kind == "serial" {
		reboot = "+ 仅用户授权后 `/command` 软重启"
	}
	if bt, ok := helpButtonEnabled(c.ButtonsFull, "uboot", "u-boot", "bootloader"); ok {
		uboot = "+ `" + bt.ID + "`"
	} else if c.Kind == "serial" {
		uboot = "+ `/send_keys` 抢（无按钮）"
	}
	exec := "+（`shell` 时）"
	if c.State == "uboot" {
		exec = "−（当前 uboot，先退出或改按键）"
	}
	var b strings.Builder
	b.WriteString("| 能力 | 本通道 | 入口 |\n|---|---|---|\n")
	b.WriteString("| 状态 / 探测 / 日志 | + | `GET /status` `/agent/probe` `/log` |\n")
	b.WriteString("| 写通道 / 加锁 / 解锁 | + | `POST /lock` `/unlock` `/command` `/send_keys` `/write` |\n")
	b.WriteString("| 阻塞执行 `/agent/exec` | " + exec + " | `POST /agent/exec`（须在 shell） |\n")
	b.WriteString("| 按钮 | " + buttons + " | `POST /action`（只用上表 id） |\n")
	b.WriteString("| 重启 | " + reboot + " | 见未授权禁止动作规则 |\n")
	b.WriteString("| 进 U-Boot | " + uboot + " | 只能用启用按钮或轮询按键 |\n")
	return b.String()
}

func helpSupplementSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	b.WriteString("注：只发一次 Ctrl+C（打断当前前台命令）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\"<c-c>\",\"once\":true}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
	if c.Kind == "serial" {
		if _, ok := helpButtonEnabled(c.ButtonsFull, "uboot", "u-boot", "bootloader"); !ok {
			b.WriteString("注：无 `enter_uboot` 按钮时，重启后轮询空格 + Ctrl+C 抢 U-Boot（先确认用户授权）\n")
			fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\" <c-c>\",\"duration\":8,\"interval\":0.05}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
		}
	}
	b.WriteString("注：完整按钮列表（含禁用项）\n")
	fmt.Fprintf(&b, "%s -s \"%s/actions?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：终端态 + 日志字节数\n")
	fmt.Fprintf(&b, "%s -s \"%s/agent/state?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：读增量日志（先用 `/agent/mark` 标记，再执行动作，最后读标记之后）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\"}' %s/agent/mark\n\n%s -s \"%s/agent/log?%s=%s&all=1\"\n\n", env.Curl, c.Key, c.Name, env.Base, env.Curl, env.Base, c.Key, c.Name)
	if c.Kind == "ssh" {
		b.WriteString("注：SSH-Link 改目标（密码不传/留空=不改；不要在此页写明文密码）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"link\":\"%s\",\"target_host\":\"%s\",\"target_port\":22,\"target_username\":\"root\"}' %s/link/configure\n\n", env.Curl, c.Name, strings.Split(c.Detail, ":")[0], env.Base)
	}
	return b.String()
}

func helpCLISection(c helpChannelInfo, env helpEnv) string {
	if c.Kind != "serial" {
		return "V5 的 `eadk_board.py` 仅支持串口 `--board`；本通道是 SSH Link，请直接用下方 curl（`link=`）。\n"
	}
	var b strings.Builder
	b.WriteString("注：下载 CLI（零依赖 Python 3）\n")
	fmt.Fprintf(&b, "%s -s -OJ \"%s/share/tools/eadk_board.py\"\n\n", env.Curl, env.Base)
	b.WriteString("注：CLI 常用（零依赖 Python 3；`--session` 传 Agent SID）\n")
	fmt.Fprintf(&b, "python eadk_board.py --url %s --board %s status\n\npython eadk_board.py --url %s --board %s probe\n\npython eadk_board.py --url %s --board %s log --chars 8192\n\n", env.Base, c.Name, env.Base, c.Name, env.Base, c.Name)
	b.WriteString("说明：V5 CLI 覆盖 `status`/`ports`/`log`/`write`/`command`/`probe`/`lock`/`unlock`；阻塞取输出、单发按键、按钮与 `ensure` 类登录流程请用下方 HTTP（能力以 `/operations` 为准）。\n")
	return b.String()
}

func helpTypicalFlows(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	body := func(extra ...string) string {
		kv := append([]string{c.Key, c.Name}, extra...)
		return jqJSON(kv...)
	}
	b.WriteString("### A. 发命令看输出（同步取输出）\n\n")
	b.WriteString("注：取锁 → 清旧日志 → 执行并等输出 → 读日志 → 解锁\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", "3600000"), env.Base)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/clear\n\n", env.Curl, body(), env.Base)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/agent/exec\n\n", env.Curl, body("command", "uname -a", "timeout", "60"), env.Base)
	fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)

	b.WriteString("### B. 抓启动 log（重启）\n\n")
	if bt, ok := helpButtonEnabled(c.ButtonsFull, "reboot", "重启"); ok {
		fmt.Fprintf(&b, "只能用启用按钮 **`%s`**；先用 `/log/clear` 清旧日志，点按钮后读启动日志：\n\n", bt.ID)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\"}' %s/log/clear\n\n", env.Curl, c.Key, c.Name, env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\",\"id\":\"%s\"}' %s/action\n\n", env.Curl, c.Key, c.Name, bt.ID, env.Base)
		fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s&chars=16384\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	} else if c.Kind == "serial" {
		b.WriteString("本通道没有启用的重启按钮：确认用户授权后，清日志 → `/command` 发系统 `reboot` → 读启动日志。没有按钮**禁止猜 id**。\n\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\"}' %s/log/clear\n\n", env.Curl, c.Key, c.Name, env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/command\n\n", env.Curl, body("command", "reboot"), env.Base)
	} else {
		b.WriteString("**SSH-Link 禁止对远端主机重启**；本通道无启用重启按钮，不要清日志后发 `reboot`。\n\n")
	}

	b.WriteString("### C. 进 U-Boot\n\n")
	if bt, ok := helpButtonEnabled(c.ButtonsFull, "uboot", "u-boot", "bootloader"); ok {
		fmt.Fprintf(&b, "只能用启用按钮 **`%s`**：\n\n", bt.ID)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\",\"id\":\"%s\"}' %s/action\n\n%s -s \"%s/log?%s=%s&chars=8192\"\n\n", env.Curl, c.Key, c.Name, bt.ID, env.Base, env.Curl, env.Base, c.Key, c.Name)
	} else if c.Kind == "serial" {
		b.WriteString("没有启用 `enter_uboot` 按钮时，重启并用 `/send_keys` 轮询空格/`<c-c>` 抢；轮询间隔与按键因板而异，**不要盲用交互菜单的持续轮询**。\n\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/send_keys\n\n%s -s \"%s/log?%s=%s&chars=8192\"\n\n", env.Curl, body("keys", " <c-c>", "duration", "8", "interval", "0.05"), env.Base, env.Curl, env.Base, c.Key, c.Name)
	} else {
		b.WriteString("**SSH-Link 不是 U-Boot 通道**；不得对远端主机注入 U-Boot 按键。需要 U-Boot 时用该板的串口通道/独立设备。\n\n")
	}
	return b.String()
}

func helpChannelFilesSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	b.WriteString("注：上传镜像/文件到本板 share 目录（裸 body；同名覆盖）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/octet-stream\" --data-binary \"@./Image\" \"%s/tftp/upload?path=%s/Image\"\n\n", env.Curl, env.Base, c.Name)
	fmt.Fprintf(&b, "%s -s \"%s/tftp/files?path=%s\"\n\n", env.Curl, env.Base, c.Name)
	b.WriteString("注：或 multipart 上传（表单字段 `dir`，不要写成 `?dir=`）\n")
	fmt.Fprintf(&b, "%s -s -X POST -F \"dir=%s\" -F \"file=@./Image\" \"%s/share/upload\"\n\n", env.Curl, c.Name, env.Base)
	b.WriteString("注：下载 share 文件 / 查绝对路径\n")
	fmt.Fprintf(&b, "%s -s -OJ \"%s/share/%s/Image\"\n\n%s -s \"%s/tftp/abspath?path=%s/Image\"\n\n", env.Curl, env.Base, c.Name, env.Curl, env.Base, c.Name)
	b.WriteString("注：板端 wget（板 IP 可达桥板网 IP 时；端口/路径按现场）\n")
	fmt.Fprintf(&b, "wget http://%s:%d/share/%s/Image -O /tmp/Image\n\n", env.BoardHostIP, env.HTTPPort, c.Name)
	b.WriteString("注：NFS 挂载（同根目录；Agent 拷进去板端立刻可见）\n")
	fmt.Fprintf(&b, "mount -t nfs -o nolock,vers=3,tcp %s:/share /mnt\n\n", env.BoardHostIP)
	if c.Kind == "ssh" {
		fmt.Fprintf(&b, "注：SSH-Link 目标主机可直接 scp（目标 IP 取自本页 §0）\nscp ./Image root@%s:/tmp/Image\n\n", strings.Split(c.Detail, ":")[0])
	}
	b.WriteString("说明：大文件优先 NFS/HTTP 或 `scp`；串口小文件（≤10KB）可用 `base64 -w0` 取回、再 `echo '<B64>' | base64 -d > 文件` 两条命令；串口协议传输用 `POST /send_file`，进度 `GET /send_file/progress`。\n")
	return b.String()
}

func helpChannelLoginWriteback(c helpChannelInfo, env helpEnv, snap map[string]any) string {
	var b strings.Builder
	b.WriteString("仅当用户明确要求持久化登录账号时才写回；**不要**把密码写进日志、手册或聊天记录。\n\n")
	b.WriteString("| 通道类型 | 写回接口 | 说明 |\n|---|---|---|\n")
	b.WriteString("| SSH Link | `POST /link/configure` | 传 `link` + `target_username` + `target_password`；不传 password 不改密 |\n")
	b.WriteString("| 串口 | `POST /boards` `op=add,type=board` | 合并现有条目并写回 `target_username`/`target_password` |\n\n")
	if c.Kind == "ssh" {
		b.WriteString("注：写回本通道凭据（把占位符替换为真实值；密码含引号时改用 JSON 文件 `--data-binary @cred.json`）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"link\":\"%s\",\"target_username\":\"root\",\"target_password\":\"<YOUR_PASSWORD>\"}' %s/link/configure\n\n", env.Curl, c.Name, env.Base)
	} else {
		b.WriteString("注：写回本通道凭据（把占位符替换为真实值；密码含引号时改用 JSON 文件 `--data-binary @cred.json`）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"op\":\"add\",\"type\":\"board\",\"name\":\"%s\",\"target_username\":\"root\",\"target_password\":\"<YOUR_PASSWORD>\"}' %s/boards\n\n", env.Curl, c.Name, env.Base)
	}
	b.WriteString(helpLoginCandidates(snap, c.Name))
	return b.String()
}

func (s *Server) buildChannelMarkdown(ops []help.Operation, channels []helpChannelInfo, snap map[string]any, channel, base string, includeOps bool) string {
	c, ok := findChannel(channels, channel)
	if !ok {
		return s.buildHelpMarkdownOpts(ops, "", base, includeOps)
	}
	env := s.newHelpEnv(base, snap)
	kindDesc := "串口中继"
	if c.Kind == "ssh" {
		kindDesc = "出站 SSH 中继（目标主机 PTY）"
	}
	user := c.User
	if user == "" {
		user = "（未配置）"
	}
	btnSummary := "无（−）"
	if len(c.Buttons) > 0 {
		btnSummary = strings.Join(c.Buttons, ", ")
	} else if len(c.ButtonsFull) > 0 {
		btnSummary = "全部禁用（−）"
	}
	deviceText := c.Detail
	if deviceText == "" {
		deviceText = "-"
	}
	tokens := map[string]string{
		"{{BASE}}":               env.Base,
		"{{CURL}}":               env.Curl,
		"{{CHANNEL}}":            c.Name,
		"{{KEY}}":                c.Key,
		"{{KIND}}":               c.Kind,
		"{{KIND_DESC}}":          kindDesc,
		"{{DEVICE}}":             deviceText,
		"{{USER}}":               user,
		"{{BUTTONS_SUMMARY}}":    btnSummary,
		"{{STATE}}":              c.State,
		"{{CLI_SECTION}}":        helpCLISection(c, env),
		"{{BUTTON_ACTIONS}}":     helpChannelButtonsSection(c, env),
		"{{CAPABILITY_TABLE}}":   helpCapabilityTable(c),
		"{{SUPPLEMENT_SECTION}}": helpSupplementSection(c, env),
		"{{TYPICAL_FLOWS}}":      helpTypicalFlows(c, env),
		"{{FILE_SECTION}}":       helpChannelFilesSection(c, env),
		"{{LOGIN_WRITEBACK}}":    helpChannelLoginWriteback(c, env, snap),
		"{{HTTP_PORT}}":          fmt.Sprintf("%d", env.HTTPPort),
		"{{BOARD_HOST_IP}}":      env.BoardHostIP,
		"{{BOARD_IP}}":           env.BoardIP,
		"{{BOARD_EXAMPLE_IP}}":   env.BoardExample,
		"{{AGENT_IP}}":           env.AgentIP,
		"{{SERVERIP}}":           env.ServerIP,
		"{{OS_NAME}}":            env.OSName,
		"{{SHARE_ROOT}}":         env.ShareRoot,
	}
	md := helpReplace(helpChannelTemplate, tokens)
	if includeOps {
		md += "\n" + strings.Replace(helpOpsSection(ops, true, env.Base), "## 10. 公开操作总览", "## 6. 公开操作总览", 1)
	} else {
		md += "\n---\n机械可读：`GET /api/help`（含参数示例）· `GET /operations` · 全局手册：`GET /agent-help`。\n"
	}
	return md
}

// mapOrdered 生成保持字段顺序的 JSON 对象文本（避免 map 随机顺序影响可读性）。
func mapOrdered(kv ...string) string {
	return jqJSON(kv...)
}

func helpCurl(base, method, path, sid, body string) string {
	cmd := helpCurlCmd() + " -s"
	if method != "GET" {
		cmd += " -X " + method
	}
	cmd += " " + base + path
	if body != "" {
		cmd += " -H 'Content-Type: application/json'"
		if sid != "" {
			cmd += " -H 'X-Agent-Session: " + sid + "'"
		}
		cmd += " -d '" + body + "'"
	} else if sid != "" {
		cmd += " -H 'X-Agent-Session: " + sid + "'"
	}
	return cmd
}

func jqJSON(kv ...string) string {
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(fmt.Sprintf("%q:%q", kv[i], kv[i+1]))
	}
	b.WriteString("}")
	return b.String()
}

var reNumItem = regexp.MustCompile(`^\d+\.\s+`)

func helpInline(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '`' {
			if j := strings.IndexByte(s[i+1:], '`'); j >= 0 {
				b.WriteString("<code>")
				b.WriteString(html.EscapeString(s[i+1 : i+1+j]))
				b.WriteString("</code>")
				i = i + 1 + j + 1
				continue
			}
		}
		if s[i] == '*' && i+1 < len(s) && s[i+1] == '*' {
			if j := strings.Index(s[i+2:], "**"); j >= 0 {
				b.WriteString("<strong>")
				b.WriteString(helpInline(s[i+2 : i+2+j]))
				b.WriteString("</strong>")
				i = i + 2 + j + 2
				continue
			}
		}
		if s[i] == '[' {
			if end := strings.Index(s[i+1:], "]("); end >= 0 {
				labelEnd := i + 1 + end
				if closeParen := strings.IndexByte(s[labelEnd+2:], ')'); closeParen >= 0 {
					urlStr := s[labelEnd+2 : labelEnd+2+closeParen]
					if strings.HasPrefix(urlStr, "http://") || strings.HasPrefix(urlStr, "https://") || strings.HasPrefix(urlStr, "/") || strings.HasPrefix(urlStr, "#") {
						b.WriteString(`<a href="` + html.EscapeString(urlStr) + `">` + helpInline(s[i+1:labelEnd]) + `</a>`)
						i = labelEnd + 2 + closeParen + 1
						continue
					}
				}
			}
		}
		if strings.HasPrefix(s[i:], "http://") || strings.HasPrefix(s[i:], "https://") || strings.HasPrefix(s[i:], "/agent-help/") || strings.HasPrefix(s[i:], "/help/") {
			j := i
			for j < len(s) {
				c := s[j]
				if c <= ' ' || c == '<' || c == '>' || c == '"' || c == '\'' || c == '|' || c == '`' || c == ')' || c == ']' {
					break
				}
				j++
			}
			raw := s[i:j]
			for len(raw) > 0 && strings.ContainsRune(".,;:!?", rune(raw[len(raw)-1])) {
				raw = raw[:len(raw)-1]
				j--
			}
			// URL 中含 <板名> 一类占位符时不自动链接，避免出现半截蓝链
			if j < len(s) && s[j] == '<' {
				b.WriteString(html.EscapeString(raw))
				i = j
				continue
			}
			esc := html.EscapeString(raw)
			b.WriteString(`<a href="` + esc + `">` + esc + `</a>`)
			i = j
			continue
		}
		r := s[i]
		if r < 0x80 {
			b.WriteString(html.EscapeString(s[i : i+1]))
			i++
		} else {
			// 保留完整 UTF-8 字符
			j := i + 1
			for j < len(s) && (s[j]&0xC0) == 0x80 {
				j++
			}
			b.WriteString(html.EscapeString(s[i:j]))
			i = j
		}
	}
	return b.String()
}

func helpIsTableSep(s string) bool {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "|") || !strings.HasSuffix(s, "|") {
		return false
	}
	hasDash := false
	for _, r := range strings.Trim(s, "|") {
		if r == '-' {
			hasDash = true
			continue
		}
		if r != ':' && r != ' ' && r != '|' {
			return false
		}
	}
	return hasDash
}

func helpSplitRow(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "|")
	s = strings.TrimSuffix(s, "|")
	var parts []string
	var cur strings.Builder
	inCode := false
	escaped := false
	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
			cur.WriteRune(r)
			escaped = true
			continue
		}
		if r == '`' {
			inCode = !inCode
			cur.WriteRune(r)
			continue
		}
		if r == '|' && !inCode {
			parts = append(parts, helpInline(strings.TrimSpace(cur.String())))
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	parts = append(parts, helpInline(strings.TrimSpace(cur.String())))
	return parts
}

// markdownToHTML 复刻 V4 手册渲染：标题、表格、列表、代码块、`注：` 蓝色提示条、
// 段落、行内 code/bold/link 与 URL 自动链接。
func markdownToHTML(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var b strings.Builder
	inCode, inUL, inOL, inTable := false, false, false, false
	closeLists := func() {
		if inUL {
			b.WriteString("</ul>\n")
			inUL = false
		}
		if inOL {
			b.WriteString("</ol>\n")
			inOL = false
		}
		if inTable {
			b.WriteString("</tbody></table>\n")
			inTable = false
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") {
			if !inCode {
				closeLists()
				b.WriteString("<pre><code>")
				inCode = true
			} else {
				b.WriteString("</code></pre>\n")
				inCode = false
			}
			continue
		}
		if inCode {
			b.WriteString(html.EscapeString(line))
			b.WriteByte('\n')
			continue
		}
		if trim == "" {
			closeLists()
			continue
		}
		if trim == "---" {
			closeLists()
			b.WriteString("<hr>\n")
			continue
		}
		if strings.HasPrefix(trim, "|") && i+1 < len(lines) && helpIsTableSep(lines[i+1]) {
			closeLists()
			head := helpSplitRow(trim)
			b.WriteString("<table><thead><tr>")
			for _, h := range head {
				b.WriteString("<th>" + h + "</th>")
			}
			b.WriteString("</tr></thead><tbody>\n")
			inTable = true
			i++
			continue
		}
		if inTable && strings.HasPrefix(trim, "|") {
			cells := helpSplitRow(trim)
			b.WriteString("<tr>")
			for _, c := range cells {
				b.WriteString("<td>" + c + "</td>")
			}
			b.WriteString("</tr>\n")
			continue
		}
		if inTable {
			b.WriteString("</tbody></table>\n")
			inTable = false
		}
		if strings.HasPrefix(trim, "#### ") {
			closeLists()
			b.WriteString("<h4>" + helpInline(trim[5:]) + "</h4>\n")
			continue
		}
		if strings.HasPrefix(trim, "### ") {
			closeLists()
			b.WriteString("<h3>" + helpInline(trim[4:]) + "</h3>\n")
			continue
		}
		if strings.HasPrefix(trim, "## ") {
			closeLists()
			b.WriteString("<h2>" + helpInline(trim[3:]) + "</h2>\n")
			continue
		}
		if strings.HasPrefix(trim, "# ") {
			closeLists()
			b.WriteString("<h1>" + helpInline(trim[2:]) + "</h1>\n")
			continue
		}
		if strings.HasPrefix(trim, ">") {
			closeLists()
			b.WriteString("<blockquote>" + helpInline(strings.TrimSpace(strings.TrimPrefix(trim, ">"))) + "</blockquote>\n")
			continue
		}
		if strings.HasPrefix(trim, "注：") || strings.HasPrefix(trim, "注:") {
			closeLists()
			rest := strings.TrimPrefix(strings.TrimPrefix(trim, "注："), "注:")
			b.WriteString("<p class=\"note\"><strong>注：</strong>" + helpInline(strings.TrimSpace(rest)) + "</p>\n")
			continue
		}
		if strings.HasPrefix(trim, "- ") {
			if inOL {
				b.WriteString("</ol>\n")
				inOL = false
			}
			if !inUL {
				b.WriteString("<ul>\n")
				inUL = true
			}
			b.WriteString("<li>" + helpInline(trim[2:]) + "</li>\n")
			continue
		}
		if reNumItem.MatchString(trim) {
			if inUL {
				b.WriteString("</ul>\n")
				inUL = false
			}
			if !inOL {
				b.WriteString("<ol>\n")
				inOL = true
			}
			b.WriteString("<li>" + helpInline(reNumItem.ReplaceAllString(trim, "")) + "</li>\n")
			continue
		}
		closeLists()
		b.WriteString("<p>" + helpInline(trim) + "</p>\n")
	}
	closeLists()
	if inCode {
		b.WriteString("</code></pre>\n")
	}
	return b.String()
}

func escQuery(s string) string { return url.QueryEscape(s) }

const helpPageCSS = `html,body{overflow-x:hidden;max-width:100%}
body{font:15px/1.55 system-ui,-apple-system,'Segoe UI','Microsoft YaHei',sans-serif;max-width:920px;margin:24px auto;padding:0 16px 48px;color:#1a1a1a;background:#fafafa;overflow-wrap:anywhere;word-break:break-word}
h1{font-size:1.75rem;line-height:1.3;margin:.2em 0 .6em;border-bottom:1px solid #e5e5e5;padding-bottom:.35em}
h2{font-size:1.25rem;line-height:1.4;margin:1.6em 0 .5em;padding-top:.2em}
h3{font-size:1.05rem;line-height:1.45;margin:1.2em 0 .4em}
h4{font-size:.98rem;margin:1em 0 .35em}
p{margin:.55em 0}
ul,ol{margin:.45em 0;padding-left:1.5em}
li{margin:.3em 0}
table{display:block;overflow-x:auto;max-width:100%;width:100%;border-collapse:collapse;margin:12px 0;font-size:14px;background:#fff}
th,td{border:1px solid #ddd;padding:7px 10px;text-align:left;vertical-align:top;overflow-wrap:anywhere;word-break:break-word}
th{background:#f0f0f0}
tr:nth-child(even) td{background:#fcfcfc}
pre{background:#1e1e1e;color:#e8e8e8;padding:12px 14px;max-width:100%;overflow-x:auto;white-space:pre-wrap;word-break:break-word;overflow-wrap:anywhere;border-radius:8px;font:13px/1.45 ui-monospace,Consolas,'SFMono-Regular',monospace}
code{font-family:ui-monospace,Consolas,'SFMono-Regular',monospace;font-size:.92em;background:#f0f2f5;padding:1px 4px;border-radius:3px}
pre code{background:none;padding:0;color:inherit;font-size:inherit}
a{color:#0b57d0;text-decoration:none;word-break:break-all}
a:hover{text-decoration:underline}
hr{border:0;border-top:1px solid #e5e5e5;margin:18px 0}
.meta{color:#666;font-size:13px;margin:0 0 1.2em}
.note{color:#333;background:#f5f7fa;border-left:3px solid #4a90d9;padding:6px 10px;margin:10px 0 4px;font-size:13px}
blockquote{margin:10px 0;padding:7px 11px;color:#333;background:#f5f7fa;border-left:3px solid #4a90d9}
.wrap{background:#fff;border:1px solid #e8e8e8;border-radius:10px;padding:20px 22px;max-width:100%;overflow-wrap:anywhere}
@media (max-width:640px){body{margin:12px auto;padding:0 10px 32px}.wrap{padding:15px 14px}h1{font-size:1.45rem}table{font-size:13px}th,td{padding:5px 7px}}`

func (s *Server) buildHelpBodyHTML(ops []help.Operation, channel, base string) string {
	return s.buildHelpBodyHTMLOpts(ops, channel, base, true)
}

func (s *Server) buildHelpBodyHTMLOpts(ops []help.Operation, channel, base string, includeOps bool) string {
	return markdownToHTML(s.buildHelpMarkdownOpts(ops, channel, base, includeOps))
}

func (s *Server) buildHelpHTML(ops []help.Operation, channel, base string) string {
	title := "SSH Bridge v5 — Agent 控制手册（HTTP）"
	if channel != "" {
		title = "板卡 " + channel + " 控制方法"
	}
	meta := `/agent-help · Markdown 用 ?format=md · JSON 表 /api/help`
	if channel != "" {
		meta = "/agent-help/" + escQuery(channel) + " · Markdown 用 ?format=md · JSON 表 /api/help"
	}
	return "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>" +
		html.EscapeString(title) +
		"</title><style>" + helpPageCSS + "</style></head><body><div class=\"wrap\"><p class=\"meta\">" +
		html.EscapeString(meta) + "</p>" +
		s.buildHelpBodyHTML(ops, channel, base) + "</div></body></html>"
}
