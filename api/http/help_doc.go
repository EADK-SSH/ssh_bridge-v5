package httpapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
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

// helpPlatformDisplay 把平台注入值规范化为帮助页展示名与 curl 可执行文件名。
func helpPlatformDisplay(osName string) (display, curlCmd string) {
	switch strings.ToLower(strings.TrimSpace(osName)) {
	case "windows", "win32":
		return "Windows", "curl.exe"
	case "darwin", "macos":
		return "macOS", "curl"
	case "linux":
		return "Linux", "curl"
	default:
		if d := strings.TrimSpace(osName); d != "" {
			return d, "curl"
		}
		return "Linux", "curl"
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
	osPlatform := s.opts.OSName
	if osPlatform == "" && s.opts.Store != nil {
		osPlatform = s.opts.Store.Env().OS
	}
	osDisplay, curlCmd := helpPlatformDisplay(osPlatform)
	env := helpEnv{
		Base:         base,
		Curl:         curlCmd,
		OSName:       osDisplay,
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
	body := func(extra ...any) string {
		kv := append([]any{key, c.Name}, extra...)
		return jqJSON(kv...)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "下面以 `%s`（`%s=%s`）为例；换板只改通道名与参数键（`board=`/`link=`）。\n\n", c.Name, key, c.Name)
	fmt.Fprintf(&b, "注：1. 看状态 / 终端态\n%s -s \"%s/status?%s=%s&view=agent\"\n\n%s -s \"%s/agent/probe?%s=%s\"\n\n", env.Curl, env.Base, key, c.Name, env.Curl, env.Base, key, c.Name)
	fmt.Fprintf(&b, "注：2. 取锁（同一 `X-Agent-Session`，结束必须解锁）\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", 3600000), env.Base)
	fmt.Fprintf(&b, "注：3. 清日志\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/clear\n\n", env.Curl, body(), env.Base)
	fmt.Fprintf(&b, "注：4. 发命令\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/command\n\n", env.Curl, body("command", "uname -a"), env.Base)
	fmt.Fprintf(&b, "注：5. 等待（静默 300ms；或改用 `/wait` 文本、sleep 2）\n%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/wait\n\n", env.Curl, body("mode", "idle", "idle_ms", 300, "min_bytes", 1, "timeout_ms", 30000), env.Base)
	fmt.Fprintf(&b, "注：6. 读日志（只读 clear 后新输出）\n%s -s \"%s/log?%s=%s\"\n\n", env.Curl, env.Base, key, c.Name)
	fmt.Fprintf(&b, "注：7. 解锁\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)
	fmt.Fprintf(&b, "只想一次拿输出：把第 3–6 步换成 `POST /agent/exec`：\n%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/agent/exec\n", env.Curl, body("command", "uname -a", "timeout", 60), env.Base)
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
	boardsCfg := snapSub(snap, "boards")
	sshCfg := snapSub(snap, "ssh")
	// 候选顺序：通道自己的目标账号优先，其次 default.login_credentials。
	if channel != "" {
		if cfg := snapSub(boardsCfg, channel); len(cfg) > 0 {
			addRow(fmt.Sprintf("通道 `%s`（boards）", channel), snapStr(cfg, "target_username", ""), snapStr(cfg, "target_password", ""))
		} else if cfg := snapSub(sshCfg, channel); len(cfg) > 0 {
			addRow(fmt.Sprintf("通道 `%s`（ssh）", channel), snapStr(cfg, "target_username", ""), snapStr(cfg, "target_password", ""))
		}
	}
	if arr, ok := def["login_credentials"].([]any); ok {
		for i, it := range arr {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			addRow(fmt.Sprintf("`default.login_credentials[%d]`", i), snapStr(m, "username", snapStr(m, "user", "")), snapStr(m, "password", snapStr(m, "pass", "")))
		}
	}
	if added == 0 {
		b.WriteString("| - | - | （未配置登录候选） |\n")
	}
	b.WriteString("\n注：密码为敏感信息，本页只显示是否已配置；提交账密（CLI `login`/`ensure` 或 `/send_keys` 输入）前必须得到用户明确确认，禁止把密码写进日志或公开分享。\n")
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

// buildHelpMarkdownOpts 生成指定通道（空字符串=全局）的 Markdown 手册。
// includeOps=false 供 `?noops=1` 精简嵌入（不附带公开操作总览大表）；独立页面默认 true。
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
	b.WriteString("| 状态 / 探测 / 日志 / 统计 / 事件 | + | `GET /status` `/agent/probe` `/agent/state` `/log` `/agent/log` `/channel/stats` `/events` |\n")
	b.WriteString("| 写通道 / 加锁 / 解锁 | + | `POST /lock` `/unlock` `/command` `/command_block` `/agent/exec` `/send_keys` `/write` |\n")
	b.WriteString("| 等待 / 期望序列 | + | `POST /wait` `/expect`（只读等待不取锁，`/expect` 会发送并过锁） |\n")
	b.WriteString("| 阻塞执行 `/agent/exec` | " + exec + " | `POST /agent/exec`（须在 shell） |\n")
	if c.Kind == "serial" {
		b.WriteString("| 串口控制 | + | `POST /serial/open` `/serial/close` `/serial/configure` `/serial/lines` `/serial/break` `/reconnect` `/channel/configure` `/resize`（仅确认在线） |\n")
		b.WriteString("| 串口协议发文件 | + | `POST /send_file`（`base64`/`hex` + `protocol`）、`GET /send_file/progress` |\n")
	} else {
		b.WriteString("| SSH-Link 控制 | + | `POST /channel/configure` `/link/configure` `/resize` `/reconnect` |\n")
		b.WriteString("| 文件 | + | `POST /tftp/upload` `/share/upload`、`GET /share/<通道>/…`；目标可达时 `scp` |\n")
	}
	b.WriteString("| 文件 / share / TFTP / NFS | + | 见本页「文件上板」 |\n")
	b.WriteString("| 按钮 | " + buttons + " | `POST /action`（只用上表 id） |\n")
	b.WriteString("| 重启 | " + reboot + " | 见未授权禁止动作规则 |\n")
	b.WriteString("| 进 U-Boot | " + uboot + " | 只能用启用按钮或轮询按键 |\n")
	return b.String()
}

func helpSupplementSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	b.WriteString("**按键 / 原始输入（单发与特殊键）**\n\n")
	b.WriteString("`/send_keys` 的 `keys` 是一整段序列：普通字符按字面发送；`<…>` 是命名键/组合键；字面 `<` 写成 `<<`。**限制**：`keys` 原文超过 256 字节先截断到 256 字节；token 总数超过 128 返回 400 `too many key tokens (max 128)`（普通 ASCII 每字符 1 token，单次最多约 128 个 ASCII 字符；中文先受 256 字节限制）；**超长字符串分段发送**，每段 ≤128 token 且原文 ≤256 字节。交互菜单/光标移动一律 `\"once\":true`，只有抢 U-Boot 才用 `duration`+`interval` 轮询。\n\n")
	b.WriteString("注：只发一次 Ctrl+C（打断当前前台命令）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\"<c-c>\",\"once\":true}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
	b.WriteString("注：方向键（一次发一整段：上/下/左/右；光标移动后读 /log 看回显）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\"<up><down><left><right>\",\"once\":true}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
	b.WriteString("注：特殊键与组合键（`<c-c>` 与 V4 写法的 `<ctrl+c>` 都接受；`<space>` `<enter>` `<tab>` `<esc>` `<bs>` `<home>` `<end>` `<del>` `<pgup>` `<pgdn>`）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\"<home><tab><c-a><esc><enter>\",\"once\":true}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
	b.WriteString("注：普通长字符串（字面输入，不按回车；单次 ASCII ≤128 字符，本例 80 字符；超长分多段发，最后单独发 `<enter>`）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\"echo hello_v5_0123456789_abcdefghijklmnopqrstuvwxyz_0123456789_abcdefghijklmnopqrstu\",\"once\":true}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
	if c.Kind == "serial" {
		if _, ok := helpButtonEnabled(c.ButtonsFull, "uboot", "u-boot", "bootloader"); !ok {
			b.WriteString("注：无 `enter_uboot` 按钮时，重启后轮询空格 + Ctrl+C 抢 U-Boot（先确认用户授权）\n")
			fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"keys\":\" <c-c>\",\"duration\":8,\"interval\":0.05}' %s/send_keys\n\n", env.Curl, c.Key, c.Name, env.Base)
		}
	}
	b.WriteString("注：写原始字节（不自动加回车；`data` 里写 `\\n` 换行，或 `hex`/`base64`，优先级 hex > base64 > data；带上 SID 时过锁）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"data\":\"hello\\n\"}' %s/write\n\n", env.Curl, c.Key, c.Name, env.Base)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '{\"%s\":\"%s\",\"hex\":\"1b5b41\"}' %s/write\n\n", env.Curl, c.Key, c.Name, env.Base)
	b.WriteString("注：完整按钮列表（含禁用项）\n")
	fmt.Fprintf(&b, "%s -s \"%s/actions?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	return b.String()
}

func helpCLISection(c helpChannelInfo, env helpEnv) string {
	// eadk_board.py 与 V5 HTTP 同名封装（串口通道与 SSH Link 均可用，脚本自动探测 board/link 键）。
	var b strings.Builder
	b.WriteString("注：下载完整板卡 CLI（零依赖 Python 3，V4 兼容；与 V5 HTTP 接口对应）\n")
	fmt.Fprintf(&b, "%s -s -OJ \"%s/share/tools/eadk_board.py\"\n\n", env.Curl, env.Base)
	b.WriteString("注：CLI 常用（`-B` 桥地址、`-b` 通道名；`--session` 或 `EADK_SESSION` 传 Agent SID；开启访问令牌时加 `--token` 或 `EADK_TOKEN`）\n")
	fmt.Fprintf(&b, "python eadk_board.py -B %s -b %s list\n\npython eadk_board.py -B %s -b %s status\n\npython eadk_board.py -B %s -b %s probe\n\npython eadk_board.py -B %s -b %s --session agent-1 agent_exec 'uname -a'\n\npython eadk_board.py -B %s -b %s -w 3 command_block 'printenv'\n\n", env.Base, c.Name, env.Base, c.Name, env.Base, c.Name, env.Base, c.Name, env.Base, c.Name)
	b.WriteString("注意：`login` / `ensure` 会按候选**提交账密**，执行前必须得到用户明确确认；只读探测请用 `probe`。CLI 的 `--session`/`EADK_SESSION` 会把值自动补成 `<CLI 所在主机名>-<值>`（除非值本身已以 `<主机名>-` 开头），例如 `--session agent-1` 实际发 `<主机名>-agent-1`；因此要复用 HTTP `/lock` 的锁时，HTTP 必须用同一个完整 SID（如 `X-Agent-Session: <主机名>-agent-1`），否则被 423；只读命令不需要 SID。`-w 3 command_block 'printenv'` 用于 U-Boot/非 shell 短阻塞；`EADK_SESSION=agent-1` 与 `--session agent-1` 等效。\n\n")
	b.WriteString("说明：CLI 覆盖 `list/scan/status/log/log_clear/mark/command/command_block/agent_exec/send_keys/write/timestamp/reconnect/serial/probe/health/state/login/ensure/soft-reboot/uboot/bootlog/action/put/ls/mkdir/md5/abspath/rm/download/discover/help-url/feedback`；**CLI 未封装 `/lock` `/unlock` `/wait` `/expect` `/resize`**，这些直接用本页 HTTP 命令。`send_keys '<up>'` / `'<c-c>'` 与 HTTP 的按键 token 相同；完整用法见 `/share/tools/eadk_board.md`。\n")
	return b.String()
}

func helpTypicalFlows(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	body := func(extra ...any) string {
		kv := append([]any{c.Key, c.Name}, extra...)
		return jqJSON(kv...)
	}
	b.WriteString("### A. 发命令看输出（同步取输出）\n\n")
	b.WriteString("注：取锁 → 清旧日志 → 执行并等输出 → 读日志 → 解锁\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", 3600000), env.Base)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/clear\n\n", env.Curl, body(), env.Base)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/agent/exec\n\n", env.Curl, body("command", "uname -a", "timeout", 60), env.Base)
	fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)

	b.WriteString("### B. 抓启动 log（重启）\n\n")
	if bt, ok := helpButtonEnabled(c.ButtonsFull, "reboot", "重启"); ok {
		fmt.Fprintf(&b, "只能用启用按钮 **`%s`**；先用 `/log/clear` 清旧日志，点按钮后读启动日志（`/action` 本身不过锁，仍建议持锁避免并发）：\n\n", bt.ID)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", 3600000), env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/clear\n\n", env.Curl, body(), env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\",\"id\":\"%s\"}' %s/action\n\n", env.Curl, c.Key, c.Name, bt.ID, env.Base)
		fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s&chars=16384\"\n\n", env.Curl, env.Base, c.Key, c.Name)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)
	} else if c.Kind == "serial" {
		b.WriteString("本通道没有启用的重启按钮：确认用户授权后，清日志 → `/command` 发系统 `reboot` → 读启动日志。没有按钮**禁止猜 id**。\n\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", 3600000), env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/clear\n\n", env.Curl, body(), env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/command\n\n", env.Curl, body("command", "reboot"), env.Base)
		fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s&chars=16384\"\n\n", env.Curl, env.Base, c.Key, c.Name)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)
	} else {
		b.WriteString("**SSH-Link 禁止对远端主机重启**；本通道无启用重启按钮，不要清日志后发 `reboot`。\n\n")
	}

	b.WriteString("### C. 进 U-Boot\n\n")
	if bt, ok := helpButtonEnabled(c.ButtonsFull, "uboot", "u-boot", "bootloader"); ok {
		fmt.Fprintf(&b, "只能用启用按钮 **`%s`**：\n\n", bt.ID)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\",\"id\":\"%s\"}' %s/action\n\n%s -s \"%s/log?%s=%s&chars=8192\"\n\n", env.Curl, c.Key, c.Name, bt.ID, env.Base, env.Curl, env.Base, c.Key, c.Name)
	} else if c.Kind == "serial" {
		b.WriteString("没有启用 `enter_uboot` 按钮时，重启并用 `/send_keys` 轮询空格/`<c-c>` 抢；轮询间隔与按键因板而异，**不要盲用交互菜单的持续轮询**。\n\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/lock\n\n", env.Curl, body("ttl_ms", 3600000), env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/send_keys\n\n%s -s \"%s/log?%s=%s&chars=8192\"\n\n", env.Curl, body("keys", " <c-c>", "duration", 8, "interval", 0.05), env.Base, env.Curl, env.Base, c.Key, c.Name)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/unlock\n\n", env.Curl, body(), env.Base)
	} else {
		b.WriteString("**SSH-Link 不是 U-Boot 通道**；不得对远端主机注入 U-Boot 按键。需要 U-Boot 时用该板的串口通道/独立设备。\n\n")
	}

	b.WriteString("### D. 等待与期望（`/wait`、`/expect`）\n\n")
	b.WriteString("`/wait` 只读、不取锁；`/expect` 会按步骤发送并过锁校验（channel 被别的 SID 持锁时返回 423，须先带同一 SID 取锁或等待解锁）。**`/expect` 每步严格先 wait 命中，才执行该步 send**（逐步入队、不预发、不回滚）；任一步 wait 超时返回 200 且 `ok:false,timed_out:true`，**不执行超时步 send，也不执行后续步骤**；409 只表示日志游标失效（`since`/`epoch`）。`/wait` mode=text 与 `/expect` text 步只扫描请求受理后新增的输出（顶层给 `since+epoch` 才从旧游标扫），已存在的旧提示符不会命中。\n\n")
	b.WriteString("注：等 shell 提示符（文本匹配，10 秒超时；等待新增输出）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/wait\n\n", env.Curl, body("mode", "text", "pattern", "# ", "timeout_ms", 10000), env.Base)
	b.WriteString("注：等输出静默 300ms（至少 1 字节）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/wait\n\n", env.Curl, body("mode", "idle", "idle_ms", 300, "min_bytes", 1, "timeout_ms", 30000), env.Base)
	b.WriteString("注：等终端进入 shell 状态\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/wait\n\n", env.Curl, body("mode", "state", "target", "shell", "timeout_ms", 10000), env.Base)
	b.WriteString("注：等待→发送两步（第 1 步等当前 shell 态→发送回车；第 2 步等发送后新出现的 `# ` 提示符；第 1 步 wait 命中前不会发送）\n")
	steps := []any{
		map[string]any{"wait": map[string]any{"mode": "state", "target": "shell", "timeout_ms": 5000}, "send": map[string]any{"text": "\r"}},
		map[string]any{"wait": map[string]any{"mode": "text", "pattern": "# ", "timeout_ms": 5000}},
	}
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/expect\n\n", env.Curl, jqJSON(c.Key, c.Name, "timeout_ms", 30000, "steps", steps), env.Base)
	return b.String()
}

func helpChannelLogSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	b.WriteString("注：查本通道状态（agent 精简视图）\n")
	fmt.Fprintf(&b, "%s -s \"%s/status?%s=%s&view=agent\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：探测终端态（`connected` / `state` / `key`；只读）\n")
	fmt.Fprintf(&b, "%s -s \"%s/agent/probe?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：终端态 + 日志字节 + 按钮摘要（只读）\n")
	fmt.Fprintf(&b, "%s -s \"%s/agent/state?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：通道健康快照（收发字节/队列水位/重连/错误计数/串口线态；只读）\n")
	fmt.Fprintf(&b, "%s -s \"%s/channel/stats?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：可用按钮（`view=agent` 只列启用项；不带 view 可看禁用项）\n")
	fmt.Fprintf(&b, "%s -s \"%s/actions?%s=%s&view=agent\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：读日志末尾 8192 字符（`chars` 与 `lines` 互斥）\n")
	fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s&chars=8192\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：读日志最近 200 行\n")
	fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s&lines=200\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：读日志全文（含旧内容；增量用响应头 `X-Log-Epoch`/`X-Log-Total` → `since=&epoch=` 成对带）\n")
	fmt.Fprintf(&b, "%s -s \"%s/log?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：设置 Agent 标记（返回 `previous_mark` / `mark`；只读此后新增输出）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '{\"%s\":\"%s\"}' %s/agent/mark\n\n", env.Curl, c.Key, c.Name, env.Base)
	b.WriteString("注：读标记之后的增量（不传 `all=1` 只返回自上次 mark 后的新内容前先看响应字段）\n")
	fmt.Fprintf(&b, "%s -s \"%s/agent/log?%s=%s&all=1\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：运行期开启磁盘日志（`enabled` 缺省 true；可重复调用，开启会回填整环）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/log/disk\n\n", env.Curl, jqJSON(c.Key, c.Name, "enabled", true), env.Base)
	b.WriteString("注：下载完整日志（默认去 ANSI；`raw=1` 原样）\n")
	fmt.Fprintf(&b, "%s -s -OJ \"%s/log/download?%s=%s\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	fmt.Fprintf(&b, "%s -s -OJ \"%s/log/download?%s=%s&raw=1\"\n\n", env.Curl, env.Base, c.Key, c.Name)
	b.WriteString("注：查询操作时间线（最近 20 条，仅本通道；`limit` 1–500；可选 `kind`/`actor`/`op`/`after_seq`）\n")
	fmt.Fprintf(&b, "%s -s \"%s/events?channel=%s&limit=20\"\n\n", env.Curl, env.Base, c.Name)
	return b.String()
}

func helpSerialCurrentBaud(c helpChannelInfo) string {
	if i := strings.LastIndex(c.Detail, "@"); i >= 0 && i+1 < len(c.Detail) {
		s := strings.TrimSpace(c.Detail[i+1:])
		if _, err := strconv.Atoi(s); err == nil {
			return s
		}
	}
	return "115200"
}

func helpSSHHostPort(c helpChannelInfo) (string, string) {
	host, port := strings.TrimSpace(c.Detail), "22"
	if h, p, err := net.SplitHostPort(c.Detail); err == nil {
		if strings.TrimSpace(h) != "" {
			host = h
		}
		if strings.TrimSpace(p) != "" {
			port = p
		}
	} else if i := strings.LastIndex(c.Detail, ":"); i > 0 {
		host = strings.TrimSpace(c.Detail[:i])
		if p := strings.TrimSpace(c.Detail[i+1:]); p != "" {
			port = p
		}
	}
	if host == "" || host == "?" {
		host = "<目标IP>"
	}
	return host, port
}

func helpChannelControlSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	b.WriteString("注：通道运行期项（`timestamp`/`encoding`/`discoverable`；`persist=true` 才写回 config，`discoverable` 仅运行期）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/channel/configure\n\n", env.Curl, jqJSON(c.Key, c.Name, "timestamp", false, "encoding", "utf-8", "discoverable", false, "persist", false), env.Base)
	if c.Kind == "serial" {
		baud := helpSerialCurrentBaud(c)
		b.WriteString("注：串口重配（只改给出的字段；`baudrate` 当前值见下，常用 9600/115200/921600/1500000/3000000 等按设备支持填；`persist=true` 写回 config）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/serial/configure\n\n", env.Curl, jqJSON("board", c.Name, "baudrate", jsonNumber(baud), "persist", false), env.Base)
		b.WriteString("注：串口打开（`disconnected` 时尝试；通常 want_open 自动重开）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/serial/open\n\n", env.Curl, jqJSON(c.Key, c.Name), env.Base)
		b.WriteString("注：串口关闭（会停止读写，确认后使用；用完可 `/serial/open` 重开）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/serial/close\n\n", env.Curl, jqJSON(c.Key, c.Name), env.Base)
		b.WriteString("注：控制线 DTR/RTS（只改给出的线；可能复位板卡/进 Maskrom，先确认接线与用户授权）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/serial/lines\n\n", env.Curl, jqJSON("board", c.Name, "dtr", false), env.Base)
		b.WriteString("注：发送 BREAK（Windows 约 200ms；Linux tcsendbreak）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/serial/break\n\n", env.Curl, jqJSON(c.Key, c.Name), env.Base)
		b.WriteString("注：串口无远程 PTY 窗口概念：`POST /resize` 只确认在线而不改板端网格；需要板端换行对齐时在 shell 里执行 `stty`\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/resize\n\n", env.Curl, jqJSON("board", c.Name, "cols", 80, "rows", 24), env.Base)
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/command_block\n\n", env.Curl, jqJSON("board", c.Name, "command", "stty cols 80 rows 24", "timeout", 3), env.Base)
		b.WriteString("注：强制重连串口（重开设备；不影响远端登录态日志环）\n")
		fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/reconnect\n\n", env.Curl, jqJSON("board", c.Name), env.Base)
		return b.String()
	}
	host, port := helpSSHHostPort(c)
	user := c.User
	if user == "" {
		user = "root"
	}
	b.WriteString("注：同步本机窗口大小到远端 PTY（SSH Link 发 `window-change`；`cols`/`rows` 按实际窗口填，时间戳开启时服务端自动扣前缀列）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/resize\n\n", env.Curl, jqJSON("link", c.Name, "cols", 120, "rows", 36), env.Base)
	b.WriteString("注：SSH Link 运行期项（另支持 `term` / `width` / `height` / `connect_timeout` / `keepalive`；`persist=true` 只写回 timestamp/encoding/target_username/target_password，其余为运行期）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/channel/configure\n\n", env.Curl, jqJSON("link", c.Name, "timestamp", false, "encoding", "utf-8", "term", "xterm", "persist", false), env.Base)
	b.WriteString("注：改 SSH 目标（`target_password` 不传或留空=不改密；改目标/凭据会重建 Link，日志环清空）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/link/configure\n\n", env.Curl, jqJSON("link", c.Name, "target_host", host, "target_port", jsonNumber(port), "target_username", user), env.Base)
	b.WriteString("注：强制重连 SSH Link（重新拨号建 PTY；不会重启远端主机）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/reconnect\n\n", env.Curl, jqJSON("link", c.Name), env.Base)
	return b.String()
}

// jsonNumber 把数字字符串按 JSON number 输出（端口/波特率等字段必须为 number，不能加引号）。
func jsonNumber(s string) any {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return s
	}
	return n
}

func helpChannelFilesSection(c helpChannelInfo, env helpEnv) string {
	var b strings.Builder
	b.WriteString("### 上传到 share（板端可用 wget / NFS / TFTP 取）\n\n")
	b.WriteString("注意：上传、`/tftp/mkdir`、`/tftp/rename`、`/tftp/delete` 都要求 `tftp.allow_write=true`，否则 403 `{\"error\":\"write not allowed\"}`（先 `GET /tftp/config` 查看，必要时 `POST /tftp/config` 传 `{\"allow_write\":true}` 只改该字段）。`GET /tftp/files?path=本板通道名` 目录不存在会返回 404，先 `/tftp/mkdir` 建目录或开启 `create_board_dirs`。\n\n")
	b.WriteString("注：裸 body 上传镜像/文件到本板 share 目录（同名覆盖；大文件推荐用 NFS/HTTP 分片）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/octet-stream\" --data-binary \"@./Image\" \"%s/tftp/upload?path=%s/Image\"\n\n", env.Curl, env.Base, c.Name)
	b.WriteString("注：multipart 上传（表单字段 `dir`，不是 `?dir=`；可多个文件字段）\n")
	fmt.Fprintf(&b, "%s -s -X POST -F \"dir=%s\" -F \"file=@./Image\" -F \"dtb=@./board.dtb\" \"%s/share/upload\"\n\n", env.Curl, c.Name, env.Base)
	b.WriteString("注：列目录 / 建目录 / 查绝对路径 / 校验 md5 / 重命名 / 删除（`path` 都是相对 share 根）\n")
	fmt.Fprintf(&b, "%s -s \"%s/tftp/files?path=%s\"\n\n", env.Curl, env.Base, c.Name)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/tftp/mkdir\n\n", env.Curl, jqJSON("path", c.Name), env.Base)
	fmt.Fprintf(&b, "%s -s \"%s/tftp/abspath?path=%s/Image\"\n\n", env.Curl, env.Base, c.Name)
	fmt.Fprintf(&b, "%s -s \"%s/tftp/md5?path=%s/Image\"\n\n", env.Curl, env.Base, c.Name)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/tftp/rename\n\n", env.Curl, jqJSON("from", c.Name+"/Image", "to", c.Name+"/Image.new"), env.Base)
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -d '%s' %s/tftp/delete\n\n", env.Curl, jqJSON("path", c.Name+"/old.bin"), env.Base)
	b.WriteString("注：下载 share 文件到本机（`-OJ` 保留文件名）\n")
	fmt.Fprintf(&b, "%s -s -OJ \"%s/share/%s/Image\"\n\n", env.Curl, env.Base, c.Name)
	b.WriteString("注：CLI 上传/列/校验/取绝对路径/删除（自动按本通道名寻址；走 HTTP + share，不占串口）\n")
	fmt.Fprintf(&b, "python eadk_board.py -B %s -b %s put ./Image %s/Image\n\npython eadk_board.py -B %s -b %s ls %s\n\npython eadk_board.py -B %s -b %s md5 %s/Image\n\npython eadk_board.py -B %s -b %s rm %s/Image\n\n", env.Base, c.Name, c.Name, env.Base, c.Name, c.Name, env.Base, c.Name, c.Name, env.Base, c.Name, c.Name)

	b.WriteString("### 板端取文件\n\n")
	b.WriteString("注：板端 wget（板 IP 能到桥的板网 IP 时；端口/路径按现场）\n")
	fmt.Fprintf(&b, "wget http://%s:%d/share/%s/Image -O /tmp/Image\n\n", env.BoardHostIP, env.HTTPPort, c.Name)
	b.WriteString("注：板端 NFS 挂载（NFS 导出整棵 share 根；Agent 上传后板端立刻可见）\n")
	fmt.Fprintf(&b, "mount -t nfs -o nolock,vers=3,tcp %s /mnt\n\n", env.NFSExport)
	b.WriteString("注：U-Boot TFTP 取本板目录文件（地址/文件名按该板 U-Boot 与文件清单改；先确认 `GET /tftp/status` running=true）\n")
	b.WriteString("```text\n")
	fmt.Fprintf(&b, "setenv serverip %s\nsetenv ipaddr %s\n", env.ServerIP, env.BoardExample)
	fmt.Fprintf(&b, "tftp ${kernel_addr_r} %s/Image\ntftp ${fdt_addr_r} %s/board.dtb\n", c.Name, c.Name)
	b.WriteString("# U-Boot 里文件也可用 common/ 兜底（如 common/rootfs.cpio.gz）\n```\n\n")

	if c.Kind == "ssh" {
		host, port := helpSSHHostPort(c)
		user := c.User
		if user == "" {
			user = "root"
		}
		b.WriteString("注：SSH-Link 目标可达时直接 scp（端口不是 22 时加 `-P 端口`）\n")
		if port == "22" {
			fmt.Fprintf(&b, "scp ./Image %s@%s:/tmp/Image\n\n", user, host)
		} else {
			fmt.Fprintf(&b, "scp -P %s ./Image %s@%s:/tmp/Image\n\n", port, user, host)
		}
		b.WriteString("说明：SSH-Link 也可直接 `POST /command_block`/`/agent/exec` 下发 `wget`/`curl` 拉 share 文件；`/send_file` 是串口协议传输，不用于 SSH shell。\n")
		return b.String()
	}

	b.WriteString("### 串口协议发文件（`/send_file`，仅串口）\n\n")
	b.WriteString("**JSON 必须带 `base64` 或 `hex` 文件内容，不存在本地 `path` 字段**（`hex` 优先于 `base64`）。`protocol` 可取 `xmodem`（默认）/`ymodem`/`kermit`/`srec`/`zmodem`/`raw`；`zmodem` 必填 `filename`；`timeout_ms` 默认 300000（夹在 5000–1800000）。请求阻塞到完成，失败/超时返回 504；发前须先取锁并在同一 SID 下请求。\n\n")
	b.WriteString("注：准备 base64（Linux/macOS；Windows PowerShell 用 `[Convert]::ToBase64String([IO.File]::ReadAllBytes('payload.bin'))`）\n")
	b.WriteString("```sh\nbase64 -w0 ./payload.bin > payload.b64\n# 把 payload.b64 整段贴进下面 JSON 的 <BASE64>（不要换行）\n```\n\n")
	b.WriteString("注：串口协议发送（板端先进入对应接收状态，如 `loady`/`rx`；先取锁）\n")
	fmt.Fprintf(&b, "%s -s -X POST -H \"Content-Type: application/json\" -H \"X-Agent-Session: agent-1\" -d '%s' %s/send_file\n\n", env.Curl, jqJSON("board", c.Name, "base64", "<BASE64>", "filename", "payload.bin", "protocol", "ymodem", "timeout_ms", 300000), env.Base)
	b.WriteString("注：查发送进度（只读）\n")
	fmt.Fprintf(&b, "%s -s %s/send_file/progress\n\n", env.Curl, env.Base)
	b.WriteString("说明：大文件优先 NFS/HTTP；串口小文件（≤10KB）也可板端 `base64 -w0 /etc/os-release` 取回后分两条命令写入：\n```sh\necho '<B64>' | base64 -d > /tmp/os-release\n```\n")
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
	termText := c.Term
	if termText == "" || termText == "<nil>" {
		termText = "-"
	}
	tokens := map[string]string{
		"{{BASE}}":                    env.Base,
		"{{CURL}}":                    env.Curl,
		"{{CHANNEL}}":                 c.Name,
		"{{KEY}}":                     c.Key,
		"{{KIND}}":                    c.Kind,
		"{{KIND_DESC}}":               kindDesc,
		"{{DEVICE}}":                  deviceText,
		"{{USER}}":                    user,
		"{{TERM}}":                    termText,
		"{{BUTTONS_SUMMARY}}":         btnSummary,
		"{{STATE}}":                   c.State,
		"{{CLI_SECTION}}":             helpCLISection(c, env),
		"{{BUTTON_ACTIONS}}":          helpChannelButtonsSection(c, env),
		"{{CAPABILITY_TABLE}}":        helpCapabilityTable(c),
		"{{SUPPLEMENT_SECTION}}":      helpSupplementSection(c, env),
		"{{LOG_SECTION}}":             helpChannelLogSection(c, env),
		"{{CHANNEL_CONTROL_SECTION}}": helpChannelControlSection(c, env),
		"{{TYPICAL_FLOWS}}":           helpTypicalFlows(c, env),
		"{{FILE_SECTION}}":            helpChannelFilesSection(c, env),
		"{{LOGIN_WRITEBACK}}":         helpChannelLoginWriteback(c, env, snap),
		"{{HTTP_PORT}}":               fmt.Sprintf("%d", env.HTTPPort),
		"{{BOARD_HOST_IP}}":           env.BoardHostIP,
		"{{BOARD_IP}}":                env.BoardIP,
		"{{BOARD_EXAMPLE_IP}}":        env.BoardExample,
		"{{AGENT_IP}}":                env.AgentIP,
		"{{SERVERIP}}":                env.ServerIP,
		"{{OS_NAME}}":                 env.OSName,
		"{{SHARE_ROOT}}":              env.ShareRoot,
	}
	md := helpReplace(helpChannelTemplate, tokens)
	if includeOps {
		md += "\n" + strings.Replace(helpOpsSection(ops, true, env.Base), "## 10. 公开操作总览", "## 7. 公开操作总览", 1)
	} else {
		md += "\n---\n机械可读：`GET /api/help`（含参数示例）· `GET /operations` · 全局手册：`GET /agent-help`。\n"
	}
	return md
}

// jqJSON 生成保持字段顺序的 JSON 对象文本（数字/布尔保持原生类型，字符串走 JSON 转义）。
// 注意：生成给 Agent 复制的 curl 里 ttl_ms/timeout/duration/interval 等必须是 number，
// 不能加引号，否则服务端严格类型校验会返回 400 invalid ...。
func jqJSON(kv ...any) string {
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteString(",")
		}
		key := fmt.Sprint(kv[i])
		b.WriteString(strconv.Quote(key))
		b.WriteString(":")
		switch v := kv[i+1].(type) {
		case string:
			b.WriteString(strconv.Quote(v))
		case bool:
			if v {
				b.WriteString("true")
			} else {
				b.WriteString("false")
			}
		case int:
			b.WriteString(strconv.Itoa(v))
		case int64:
			b.WriteString(strconv.FormatInt(v, 10))
		case float64:
			b.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				b.WriteString("null")
			} else {
				b.Write(raw)
			}
		}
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

func escQuery(s string) string { return url.PathEscape(s) }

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
