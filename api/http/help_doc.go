package httpapi

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"ssh-bridge-v5/api/help"
)

// helpChannelInfo 是运行时通道摘要，用于 Agent 手册的通道表与单通道预填命令。
type helpChannelInfo struct {
	Name    string
	Kind    string // serial / ssh
	Key     string // board / link
	Detail  string
	User    string
	State   string
	Term    string
	Buttons []string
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
	boardsCfg := snapSub(snap, "boards")
	sshCfg := snapSub(snap, "ssh")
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
		if ci.Kind == "ssh" {
			cfg := snapSub(sshCfg, n)
			host := snapStr(cfg, "target_host", snapStr(cfg, "host", "?"))
			port := snapStr(cfg, "target_port", snapStr(cfg, "port", "22"))
			ci.Detail = host + ":" + port
			ci.User = snapStr(cfg, "target_username", snapStr(cfg, "username", ""))
		} else {
			cfg := snapSub(boardsCfg, n)
			dev := snapStr(cfg, "serial_device", "?")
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
	return "board"
}

func helpCurl(base, method, path, sid, body string) string {
	cmd := "curl -s"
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

// buildHelpMarkdown 生成完整的 Agent 控制手册（运行时感知，弱模型可照着复制 curl）。
func (s *Server) buildHelpMarkdown(ops []help.Operation, channel, base string) string {
	return s.buildHelpMarkdownOpts(ops, channel, base, true)
}

// buildHelpMarkdownOpts 的 includeOps=false 供 Web 手册页使用：页面下方已有可搜索操作表，
// 去掉正文末尾重复的「公开操作总览」大表，避免页面冗长。
func (s *Server) buildHelpMarkdownOpts(ops []help.Operation, channel, base string, includeOps bool) string {
	channels, snap := s.helpRuntime(base)
	webCfg := snapSub(snap, "web")
	agentNet := snapSub(snap, "agent_net")
	boardNet := snapSub(snap, "board_net")
	inboundCfg := snapSub(snap, "inbound_ssh")
	tftpCfg := snapSub(snap, "tftp")
	nfsCfg := snapSub(snap, "nfs")
	tokenReq := snapBool(webCfg, "require_token", false)
	agentIP := snapStr(agentNet, "host_ip", "")
	if agentIP == "" && s.opts.HostIPFn != nil {
		agentIP = s.opts.HostIPFn()
	}
	if agentIP == "" {
		agentIP = s.opts.HostIP
	}
	if agentIP == "" {
		agentIP = "-"
	}
	boardCIDR := snapStr(boardNet, "cidr", "(未配置)")
	boardIP := snapStr(boardNet, "host_ip", "(未配置)")
	inboundPort := snapInt(inboundCfg, "port", s.opts.InboundSSHPort)
	tftpEnable := snapBool(tftpCfg, "enable", true)
	tftpPort := snapInt(tftpCfg, "port", 69)
	shareRoot := snapStr(tftpCfg, "root", "share")
	tftpBind := snapStr(tftpCfg, "bind_ip", "0.0.0.0")
	nfsEnable := snapBool(nfsCfg, "enable", false)
	nfsExport := snapStr(nfsCfg, "export", "(未配置)")

	var b strings.Builder
	W := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	W("# SSH Bridge v5 — Agent 控制手册\n\n")
	W("> 本页由运行中的桥实时生成：通道名、IP、端口均取自当前配置；命令可直接复制给 curl / Shell / Python 使用。\n\n")
	W("## 先读（弱模型必遵）\n\n")
	W("1. 先看第 2 节「当前通道」；控某个通道时打开 `GET /agent-help/<通道名>`，该页所有命令都已填好真实通道名。\n")
	W("2. 寻址只有两种键：串口用 **`board=<通道名>`**，SSH Link 用 **`link=<通道名>`**；二选一，不能同时给，也不能猜。\n")
	W("3. 写通道前先 `POST /lock`（带 `X-Agent-Session`）；结束 `POST /unlock`。不改配置、不确认状态就不要连发命令。\n")
	W("4. 日常节奏：`POST /command`（202 异步入队）→ `POST /wait` 等文本/静默/状态 → `GET /log` 读结果；要一次带回输出用 `POST /agent/exec`（阻塞到匹配提示符/超时）。\n")
	W("5. 读日志用 `X-Log-Epoch` + `X-Log-Total` 绝对游标，增量用 `?since=&epoch=`；`POST /log/clear` 只软清默认视图（epoch+1），不清环字节。\n")
	W("6. 不要猜按钮 id：先 `GET /actions?%s` 或 `GET /agent/state?%s` 看 `buttons`。\n", "board=<名>", "board=<名>")
	W("7. 全部能力都走 HTTP/WebSocket，不依赖网页/桌面；网页终端是给人看的，Agent 不要用浏览器点击替代接口。\n")
	W("8. 可选 CLI：`GET /share/tools/eadk_board.py` 与 `/share/tools/eadk_board.md`；本手册所有操作也可用 curl 直接完成。\n\n")

	W("## 1. 接入点（运行时）\n\n")
	W("| 项 | 当前值 | 说明 |\n|---|---|---|\n")
	W("| Base URL | `%s` | 下文 curl 默认前缀；同机可直接 127.0.0.1 |\n", base)
	if tokenReq {
		W("| 鉴权 | **需要 Token** | 业务接口加 `-H 'Authorization: Bearer <token>'`；`/health`、`/version`、静态页免 Token |\n")
	} else {
		W("| 鉴权 | 当前无需 Token | `web.require_token=false` |\n")
	}
	W("| Agent 侧访问 IP | `%s` | `agent_net.host_ip`，Agent/板外访问 TFTP/Share/HTTP 用 |\n", agentIP)
	W("| 板网网段 | `%s` | `board_net.cidr` |\n", boardCIDR)
	W("| 桥在板网 IP | `%s` | `board_net.host_ip`；板/U-Boot 的 `serverip` 默认也是它 |\n", boardIP)
	W("| 共享入站 SSH 网关 | 端口 `%d` | `ssh -p %d <通道名>@<桥IP>`；独立于出站 SSH Link |\n", inboundPort, inboundPort)
	if tftpEnable {
		W("| TFTP / Share | 启用 · 端口 `%d` · 绑定 `%s` · 根 `%s` | 板侧 `serverip=%s`；Agent 用 `%s:%d` |\n", tftpPort, tftpBind, shareRoot, boardIP, agentIP, tftpPort)
	} else {
		W("| TFTP / Share | 未启用（配置 %d / `%s`） | 共享目录仍可通过 HTTP `/tftp/files`、`/share/<path>` 访问 |\n", tftpPort, shareRoot)
	}
	if nfsEnable {
		W("| NFS | 启用 · 导出 `%s` | 与 TFTP/Share 同根目录 `%s` |\n", nfsExport, shareRoot)
	} else {
		W("| NFS | 未启用 · 导出 `%s` | 与 TFTP/Share 同根目录 `%s` |\n", nfsExport, shareRoot)
	}
	W("\n**三者不要混淆**：`/inbound_ssh/*` 是别人连进桥；`/tcp_forward/*` 是桥替 Agent 连板卡网段；Tunnel 是桥映射到公网，风险最高，**不列入公开操作**，只能人工在网页/桌面确认后启停。\n\n")

	W("## 2. 当前通道（运行时）\n\n")
	W("| 通道名 | 类型 | 参数键 | 设备/目标 | 用户 | 终端状态 | 尺寸 | 按钮 | 单通道手册 |\n|---|---|---|---|---|---|---|---|---|\n")
	if len(channels) == 0 {
		W("| （当前无通道） | - | - | - | - | - | - | - | - |\n")
	}
	for _, c := range channels {
		btns := "-"
		if len(c.Buttons) > 0 {
			btns = strings.Join(c.Buttons, ", ")
		}
		user := c.User
		if user == "" {
			user = "-"
		}
		W("| %s | %s | **%s=** | `%s` | %s | %s | %s | %s | `/agent-help/%s` |\n",
			c.Name, c.Kind, c.Key, c.Detail, user, c.State, c.Term, btns, c.Name)
	}
	W("\n规则：`serial` 行只能用 `board=<名>`；`ssh` 行只能用 `link=<名>`。单通道手册里的 curl 已自动使用正确键。\n\n")

	// 当前通道上下文（单通道手册核心）
	if channel != "" {
		key := helpKeyFor(channels, channel)
		addrBody := func(extra ...string) string {
			kv := append([]string{key, channel}, extra...)
			return jqJSON(kv...)
		}
		W("## 3. 当前通道上下文：`%s`（%s=）\n\n", channel, key)
		W("```sh\n")
		W("# 1) 只读探测与状态\n")
		W("%s\n", helpCurl(base, "GET", "/agent/probe?"+key+"="+escQuery(channel), "", ""))
		W("%s\n", helpCurl(base, "GET", "/status?"+key+"="+escQuery(channel)+"&view=agent", "", ""))
		W("%s\n", helpCurl(base, "GET", "/actions?"+key+"="+escQuery(channel), "", ""))
		W("# 2) 读日志 / 设标记\n")
		W("%s\n", helpCurl(base, "GET", "/log?"+key+"="+escQuery(channel)+"&chars=4096", "", ""))
		W("%s\n", helpCurl(base, "POST", "/agent/mark", "", addrBody()))
		W("%s\n", helpCurl(base, "GET", "/agent/log?"+key+"="+escQuery(channel)+"&all=1", "", ""))
		W("# 3) 取锁（同 SID 续租；默认 TTL 60000ms）\n")
		W("%s\n", helpCurl(base, "POST", "/lock", "agent-1", fmt.Sprintf(`{%q:%q,"ttl_ms":60000}`, key, channel)))
		W("# 4) 下发命令（异步 202）→ 等静默 → 读日志\n")
		W("%s\n", helpCurl(base, "POST", "/command", "agent-1", addrBody("command", "uname -a")))
		waitBody := fmt.Sprintf(`{%q:%q,"mode":"text","pattern":"# ","timeout_ms":10000}`, key, channel)
		W("%s\n", helpCurl(base, "POST", "/wait", "", waitBody))
		W("%s\n", helpCurl(base, "GET", "/log?"+key+"="+escQuery(channel)+"&chars=4096", "", ""))
		W("# 5) 一次带回输出（推荐，持锁时用）\n")
		W("%s\n", helpCurl(base, "POST", "/agent/exec", "agent-1", fmt.Sprintf(`{%q:%q,"command":"uname -a","timeout":20}`, key, channel)))
		W("# 6) 释锁\n")
		W("%s\n", helpCurl(base, "POST", "/unlock", "agent-1", addrBody("session_id", "agent-1")))
		W("```\n\n")
		W("按键示例：`POST /send_keys` body `%s`；带锁写接口需同一 `X-Agent-Session`。\n\n", addrBody("keys", "<enter>"))
	}

	secNo := 3
	if channel != "" {
		secNo = 4
	}
	W("## %d. 终端通道 HTTP 操作速查\n\n", secNo)
	W("所有写接口的 body 都带 `board=<名>` 或 `link=<名>`（下表以 `board=<名>` 示意，SSH Link 换 `link=<名>`）。\n\n")
	W("| 用途 | 方法与路径 | 关键请求字段 | 说明 |\n|---|---|---|---|\n")
	W("| 状态总览 | `GET /status?view=agent` | - | 精简字段；乱序/定位通道先看这里 |\n")
	W("| Agent 视图 | `GET /agent/state` | `?board=` 可单查 | 探测状态 + 按钮摘要 + log_bytes |\n")
	W("| 只读探测 | `GET /agent/probe` | `board` 或 `link` | `connected` / `state`(shell/login/password/uboot/unknown/disconnected) / `terminal` |\n")
	W("| 读日志 | `GET /log` | `board`, `chars` 或 `lines`, `full=1`, `since`+`epoch` | 响应头 `X-Log-Epoch`/`X-Log-Total`；增量必须成对带 since+epoch |\n")
	W("| 软清日志 | `POST /log/clear` | `board` | epoch+1，不清环字节/磁盘/mark |\n")
	W("| 读标记窗口 | `GET /agent/log` | `board`, `all=1` | 读取 `[mark, total)`；未设 mark 返回空 |\n")
	W("| 设标记 | `POST /agent/mark` | `board` | 标记当前 total，返回 previous_mark/mark |\n")
	W("| 取/续锁 | `POST /lock` | `board`, `ttl_ms` + 头 `X-Agent-Session` | 同 SID 续租；其他 SID 的受锁写入口 423 |\n")
	W("| 释锁 | `POST /unlock` | `board`, `session_id` | 必须同一 SID |\n")
	W("| 异步命令 | `POST /command` | `board`, `command` | 202 入队；自动按行尾规则处理，不要手加 `\\r` |\n")
	W("| 阻塞命令 | `POST /command_block` | `board`, `command`, `timeout`(秒) | 入队并等 timeout 窗口返回日志增量 |\n")
	W("| 精确执行 | `POST /agent/exec` | `board`, `command`, `timeout`(秒, 默认60, 1–600) | 持 exec 互斥 + 标记截取输出；过 Agent 锁 |\n")
	W("| 原始写入 | `POST /write` | `board`, `data` / `base64` / `hex` | 不追加行尾；无 SID 永不被锁拦（人类通道） |\n")
	W("| 按键 | `POST /send_keys` | `board`, `keys`（如 `<enter>`/`<c-c>`/`<up>`，≤128 token） | `once` 或 `duration`+`interval` 循环 |\n")
	W("| 等待 | `POST /wait` | `mode=text`+`pattern`；`mode=idle`+`idle_ms`/`min_bytes`；`mode=state`+`target`；`timeout_ms` | 超时仍 200 且 `timed_out:true`；不取锁 |\n")
	W("| 期望序列 | `POST /expect` | `steps:[{send:{text|keys}, wait:{mode,pattern|target|idle_ms,timeout_ms}}]`, 1–16 步 | 上一步超时则不执行后续发送；超时返回 409 细节 |\n")
	W("| 通道健康 | `GET /channel/stats` | `board` | 收发字节/队列水位/重连/线态/错误计数 |\n")
	W("| 事件时间线 | `GET /events` | 分页/过滤参数 | 2048 条内存环 |\n")
	W("| 实时双向流 | `GET /ws/log` | `board`, `since`, `epoch`；上行帧为原始通道字节 | WebSocket；给实时终端/人用 |\n")
	W("| 串口重配 | `POST /serial/configure` | `board`, 串口参数, `persist?` | 运行期生效，不清环不增 epoch |\n")
	W("| 控制线 | `POST /serial/lines` | `board`, `dtr`/`rts` 三态 | 只改给出的线 |\n")
	W("| BREAK | `POST /serial/break` | `board` | Windows 约 200ms；Linux tcsendbreak |\n")
	W("| 重连 | `POST /reconnect` | `board` | 重置退避并重开/重连 |\n")
	W("| 通道配置 | `POST /channel/configure` | `board`, `timestamp`/`encoding`/`discoverable` 等 | 持久化字段见操作表描述 |\n")
	W("| SSH Link 配置 | `POST /link/configure` | `link`, host/port/user/pass 等 | 空 `target_password` 不改 |\n\n")

	W("### 常用等待/应答示例（把 `board` 换成你的键值）\n\n")
	W("```sh\n")
	W("# 等提示符出现\n")
	W("%s\n", helpCurl(base, "POST", "/wait", "", `{"board":"<名>","mode":"text","pattern":"# ","timeout_ms":10000}`))
	W("# 等输出静默 300ms\n")
	W("%s\n", helpCurl(base, "POST", "/wait", "", `{"board":"<名>","mode":"idle","idle_ms":300,"min_bytes":1,"timeout_ms":30000}`))
	W("# 等探测状态变为 shell\n")
	W("%s\n", helpCurl(base, "POST", "/wait", "", `{"board":"<名>","mode":"state","target":"shell","timeout_ms":10000}`))
	W("# 两步应答：发回车等提示符 → 发 uname -a 等提示符\n")
	W("%s\n", helpCurl(base, "POST", "/expect", "", `{"board":"<名>","steps":[{"send":{"text":"\r"},"wait":{"mode":"text","pattern":"# ","timeout_ms":5000}},{"send":{"text":"uname -a\r"},"wait":{"mode":"text","pattern":"# ","timeout_ms":10000}}]}`))
	W("```\n\n")
	W("注意：JSON 里的回车在 `-d '...'` 单引号中写作 `\\r` 会被 Go 解析为真实 CR；在 PowerShell 中请用双引号包裹 JSON 并转义内部双引号，或使用 `--data-binary @file.json`。\n\n")

	W("## %d. 按钮动作 / 继电器\n\n", secNo+1)
	W("- 列出通道按钮：`GET /actions?board=<名>`（`?view=agent` 仅 id/label/enable）；执行：`POST /action` body `{\"board\":\"<名>\",\"id\":\"<按钮id>\"}`。\n")
	W("- `/action` **不检查 enable、不过 Agent 锁、永不 409/423**；按钮后端可为 commands（逐行发到通道/host）、relay（驱动继电器）、script（内嵌 Lua/DSL）。\n")
	W("- 继电器列表：`GET /relays`；直接测试（不写盘）：`POST /relays` body `{\"op\":\"test\",\"name\":\"<继电器名>\",\"channel\":1,\"mode\":\"pulse|on|off|hold_on|hold_off\",\"hold_seconds\":1.0}`。\n")
	W("- 管理：`POST /relays` `op=add|set|delete|enable`；`POST /boards` `op=set_buttons` 覆盖同 id 按钮。\n\n")

	W("## %d. 传文件与共享目录（TFTP / Share / NFS 同根）\n\n", secNo+2)
	W("| 场景 | 做法 |\n|---|---|\n")
	W("| 板上取小文件（≤10KB，串口） | `base64 -w0` 编码后用两条命令：`echo '<B64>' | base64 -d > 文件` |\n")
	W("| 板上取大文件（Linux 已联网） | U-Boot 或 Linux 用 TFTP 拉 `share/<板名>/`，缺失再找 `share/common/`；或 NFS 挂载同一根目录 |\n")
	W("| Agent 上传到共享根 | 小文件：`POST /share/upload`（multipart）；大文件：`POST /tftp/upload?path=&offset=&md5=` 分片，或 `edk/eadk_board.py` |\n")
	W("| 浏览/管理共享根 | `GET /tftp/files?path=`、`GET /share/abspath?path=`、`POST /tftp/mkdir|rename|delete`、`GET /tftp/md5?path=`、`GET /tftp/download?path=` 或 `GET /share/<相对路径>` |\n")
	W("| 串口发文件 | `POST /send_file` 支持 xmodem/ymodem/kermit/srec/zmodem/raw；进度 `GET /send_file/progress` |\n\n")
	W("共享根当前为 `%s`（TFTP root）；上传后板端路径即 `%s/<相对路径>`。\n\n", shareRoot, shareRoot)

	W("## %d. 常见工作流\n\n", secNo+3)
	W("1. **发现与定位**：`GET /status?view=agent` → `GET /agent/state` → `GET /agent/probe?board=<名>`。\n")
	W("2. **取证**：`POST /agent/mark` → `GET /log?...` / `GET /agent/log?...&all=1`；需要文件用 `GET /log/download?board=<名>`（默认清洗 ANSI/C0，`raw=1` 原样）。\n")
	W("3. **交互执行**：`POST /lock` → `POST /agent/exec`（或 `/command` + `/wait`）→ `POST /unlock`。\n")
	W("4. **实时观察**：`GET /ws/log?board=<名>&since=<total>&epoch=<epoch>` WebSocket；上行帧写入通道。\n")
	W("5. **进 shell 后登录**：不要用 `/command` 盲发账号密码；先 `/agent/probe` 看状态，用 `login` 脚本/按钮或已有凭据，仅用户要求持久化时才 `/channel/configure`。\n")
	W("6. **配置修改**：`GET /config/full` → 修改 → `POST /config/full`（原子写盘并校验）；快捷项 `GET/POST /config/basic`；改盘后 `POST /reload`。\n\n")

	W("## %d. 设计陷阱提醒\n\n", secNo+4)
	W("- 423 响应的 `session_id` 是持有者 SID，`expires_in_ms` 是剩余租约；不要用空 SID 重试，也不要用别人的 SID 伪装。\n")
	W("- `/send_keys` token 上限 128；`/command` 会自动处理行尾，不要重复追加 `\\r`。\n")
	W("- `/wait` 的 `mode=text` 必填 `pattern`（不是 `text`）；`since`/`epoch` 仅 text 模式可用且必须成对。\n")
	W("- `/agent/exec` 在持锁时执行；`/write` 不带 SID 是人类通道，永不被 Agent 锁拦截。\n")
	W("- `/log/download` 默认清洗 ANSI/C0；字节保真用 `raw=1`；磁盘日志运行期开关是 `POST /log/disk`。\n")
	W("- 串口线上 DTR/RTS 可能复位/进 Maskrom，发 `/serial/lines` 或按钮前先确认接线语义（无源触点由外部接线决定）。\n")
	W("- 不要调用 Tunnel 启停；重启不会自动恢复，需人工网页/桌面确认。\n\n")

	if includeOps {
		W("## %d. 公开操作总览（%d 条，机器可读同源 `/operations`、`/api/help`）\n\n", secNo+5, len(ops))
		W("| # | 操作 | 方法 | 路径 | 说明 |\n|---|---|---|---|---|\n")
		for i, o := range ops {
			W("| %d | %s | %s | `%s` | %s |\n", i+1, o.Name, o.Method, o.Path, strings.ReplaceAll(o.Description, "|", "\\|"))
		}
		W("\n---\n机械可读：`GET /api/help`（含参数示例）· `GET /operations` · 本文 Markdown：`GET /agent-help?format=md` · 独立 HTML：`GET /agent-help?format=html`。\n")
	} else {
		W("---\n机械可读：`GET /api/help`（含参数示例）· `GET /operations` · 本文 Markdown：`GET /agent-help?format=md` · 独立 HTML：`GET /agent-help?format=html`。\n")
	}
	return b.String()
}

// mapOrdered 生成保持字段顺序的 JSON 对象文本（避免 map 随机顺序影响可读性）。
func mapOrdered(kv ...string) string {
	return jqJSON(kv...)
}

var (
	reBold    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	reCode    = regexp.MustCompile("`([^`]+)`")
	reLink    = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	reNumItem = regexp.MustCompile(`^\d+\.\s+`)
)

// markdownToHTML 是面向本手册子集的轻量 Markdown 渲染器（标题、表格、列表、代码块、段落、行内 code/bold/link）。
func markdownToHTML(md string) string {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var b strings.Builder
	inCode, inUL, inOL, inTable := false, false, false, false
	closeLists := func() {
		if inUL {
			b.WriteString("</ul>")
			inUL = false
		}
		if inOL {
			b.WriteString("</ol>")
			inOL = false
		}
		if inTable {
			b.WriteString("</tbody></table>")
			inTable = false
		}
	}
	inline := func(s string) string {
		esc := html.EscapeString(s)
		esc = reCode.ReplaceAllString(esc, "<code>$1</code>")
		esc = reBold.ReplaceAllString(esc, "<strong>$1</strong>")
		esc = reLink.ReplaceAllString(esc, `<a href="$2">$1</a>`)
		return esc
	}
	isTableSep := func(s string) bool {
		s = strings.TrimSpace(s)
		if !strings.HasPrefix(s, "|") || !strings.HasSuffix(s, "|") {
			return false
		}
		for _, r := range strings.Trim(s, "|") {
			if r != '-' && r != ':' && r != ' ' && r != '|' {
				return false
			}
		}
		return true
	}
	splitRow := func(s string) []string {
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
				parts = append(parts, inline(strings.TrimSpace(cur.String())))
				cur.Reset()
				continue
			}
			cur.WriteRune(r)
		}
		parts = append(parts, inline(strings.TrimSpace(cur.String())))
		return parts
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
			b.WriteString("\n")
			continue
		}
		if trim == "" {
			closeLists()
			continue
		}
		if trim == "---" {
			closeLists()
			b.WriteString("<hr>")
			continue
		}
		if strings.HasPrefix(trim, "|") && i+1 < len(lines) && isTableSep(lines[i+1]) {
			closeLists()
			head := splitRow(trim)
			b.WriteString("<table><thead><tr>")
			for _, h := range head {
				b.WriteString("<th>" + h + "</th>")
			}
			b.WriteString("</tr></thead><tbody>")
			inTable = true
			i++ // 跳过分隔行
			continue
		}
		if inTable && strings.HasPrefix(trim, "|") {
			cells := splitRow(trim)
			b.WriteString("<tr>")
			for _, c := range cells {
				b.WriteString("<td>" + c + "</td>")
			}
			b.WriteString("</tr>")
			continue
		}
		if inTable {
			b.WriteString("</tbody></table>")
			inTable = false
		}
		if strings.HasPrefix(trim, ">") {
			closeLists()
			b.WriteString("<blockquote>" + inline(strings.TrimSpace(strings.TrimPrefix(trim, ">"))) + "</blockquote>")
			continue
		}
		if strings.HasPrefix(trim, "### ") {
			closeLists()
			b.WriteString("<h3>" + inline(trim[4:]) + "</h3>")
			continue
		}
		if strings.HasPrefix(trim, "## ") {
			closeLists()
			b.WriteString("<h2>" + inline(trim[3:]) + "</h2>")
			continue
		}
		if strings.HasPrefix(trim, "# ") {
			closeLists()
			b.WriteString("<h1>" + inline(trim[2:]) + "</h1>")
			continue
		}
		if strings.HasPrefix(trim, "- ") {
			if inOL {
				b.WriteString("</ol>")
				inOL = false
			}
			if !inUL {
				b.WriteString("<ul>")
				inUL = true
			}
			b.WriteString("<li>" + inline(trim[2:]) + "</li>")
			continue
		}
		if reNumItem.MatchString(trim) {
			if inUL {
				b.WriteString("</ul>")
				inUL = false
			}
			if !inOL {
				b.WriteString("<ol>")
				inOL = true
			}
			b.WriteString("<li>" + inline(reNumItem.ReplaceAllString(trim, "")) + "</li>")
			continue
		}
		closeLists()
		b.WriteString("<p>" + inline(trim) + "</p>")
	}
	closeLists()
	if inCode {
		b.WriteString("</code></pre>\n")
	}
	return b.String()
}

func escQuery(s string) string { return url.QueryEscape(s) }

func (s *Server) buildHelpBodyHTML(ops []help.Operation, channel, base string) string {
	return s.buildHelpBodyHTMLOpts(ops, channel, base, true)
}

func (s *Server) buildHelpBodyHTMLOpts(ops []help.Operation, channel, base string, includeOps bool) string {
	return markdownToHTML(s.buildHelpMarkdownOpts(ops, channel, base, includeOps))
}

func (s *Server) buildHelpHTML(ops []help.Operation, channel, base string) string {
	return "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>SSH Bridge v5 Agent 手册</title>" +
		"<style>body{font:14px/1.6 system-ui,'Microsoft YaHei',sans-serif;max-width:1180px;margin:24px auto;padding:0 16px;color:#17243a;background:#f6f8fb}" +
		"h1{font-size:24px;margin:0 0 12px}h2{font-size:18px;margin:24px 0 8px;border-bottom:1px solid #dbe3ee;padding-bottom:4px}h3{font-size:15px;margin:16px 0 6px}" +
		"blockquote{margin:8px 0;padding:8px 12px;background:#eef4ff;border-left:3px solid #4a7bd0;border-radius:4px;color:#334}" +
		"pre,code{font-family:Consolas,'SFMono-Regular',monospace}code{background:#eef1f6;padding:1px 4px;border-radius:3px;font-size:12.5px}" +
		"pre{background:#0b1724;color:#d6f1ff;padding:10px 12px;border-radius:6px;overflow:auto;max-height:520px}pre code{background:transparent;padding:0;color:inherit}" +
		"table{border-collapse:collapse;width:100%;margin:8px 0}@media(max-width:760px){table{display:block;overflow-x:auto;-webkit-overflow-scrolling:touch}}th,td{border:1px solid #d4deea;padding:4px 7px;text-align:left;font-size:12.5px;vertical-align:top;background:#fff}" +
		"th{background:#eef3f9}td code{white-space:nowrap}li{margin:3px 0}a{color:#1f5fbf}hr{border:0;border-top:1px solid #dbe3ee;margin:18px 0}</style></head><body>" +
		s.buildHelpBodyHTML(ops, channel, base) + "</body></html>"
}
