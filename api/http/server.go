// Package httpapi 实现对外唯一的 HTTP 接口面（设计文档 §4）。
// Agent、Web、桌面端与任何外部模块都只通过这一层访问后端。
package httpapi

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"ssh-bridge-v5/api/help"
	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/lock"
	"ssh-bridge-v5/core/version"
	"ssh-bridge-v5/peripheral"
	"ssh-bridge-v5/peripheral/tunnel"
	"ssh-bridge-v5/peripheral/update"
	"ssh-bridge-v5/peripheral/xfer"
	"ssh-bridge-v5/service/device"
	"ssh-bridge-v5/service/events"
)

// Options 是 HTTP 服务启动参数。后续里程碑陆续追加依赖（通道注册表、配置、
// 帮助生成等），只增不改。
type Options struct {
	// ListenAddr 监听地址，例如 "0.0.0.0:18081"。
	ListenAddr string
	// HTTPPort 对外报告的 HTTP 端口（/health.http_port、/status.http_port）。
	HTTPPort int
	// InboundSSHPort 共享入站 SSH 网关端口（/health.inbound_ssh_port）；Options.Store 存在时以配置为准。
	InboundSSHPort int
	// HostIP 对外报告的本机 IP（/health.host_ip）。
	HostIP string
	// HostIPFn 可选：每次 /health 时动态计算本机 IP（优先 agent_net.host_ip，否则自动探测）；为 nil 时用 HostIP。
	HostIPFn func() string
	// OSName 是帮助文档展示与 curl 命令选择使用的平台标识（"windows"/"linux"）。
	// 由装配层注入平台值，共享 HTTP 层禁止 import runtime 自行探测；留空时回退 Store.Env().OS。
	OSName string
	// BridgeCount 返回当前通道数量（串口 + SSH Link）。
	BridgeCount func() int
	// Store 是配置仓（S-1 起提供 /config/*、/reload、/status 等依赖配置的接口）。
	// 为 nil 时这些接口返回 501 not implemented（仅 S-0 单元测试场景）。
	Store *schema.Store
	// Bridge 是通道注册表（S-2 起提供 /status 通道状态、/serial/*、/write、/command 等）。
	// 为 nil 时通道类接口返回 501 not implemented。
	Bridge *bridge.Manager
	// Now 时钟（测试可注入）。
	Now func() time.Time
	// Locks 是 Agent 租约锁表（S-4）；nil 时 New 自动创建。
	Locks *lock.Manager
	// Events 是 2048 条内存事件时间线（S-4）；nil 时 New 自动创建。
	Events *events.Ring
	// Device 是设备控制面服务（S-7 起提供 /actions、/action、/relays）；nil 时按 Store/Bridge 自动创建（无串口 provider）。
	Device *device.Service
	// Peripheral 是外围服务管理器（S-8 起提供 /tftp/*、/share/*、/nfs/*、/tcp_forward/*、发现与 /agent/scan）；nil 时自动创建但不主动 Apply。
	Peripheral *peripheral.Manager
	// SendFile 是串口发文件管理器（S-9）；nil 时自动创建。
	SendFile *xfer.Manager
	// Tunnel 是 Tunnel 子进程管理器（S-9）；nil 时按 Store/WorkDir 自动创建。
	Tunnel *tunnel.Manager
	// Updater 是自升级服务（S-9）；nil 时自动创建（不产生文件副作用，需主程序显式 Init）。
	Updater *update.Service
	// WebFS 是 Web 静态资源文件系统（由装配层注入，api/http 不反向依赖 web 包）。
	WebFS fs.FS
	// ShellHTML 返回页面壳 HTML（__TITLE__/__PAGE__ 占位符由 API 层替换）。
	ShellHTML func() string
}

// Server 持有 HTTP 服务器与路由表。
type Server struct {
	opts Options
	rt   *Router
	srv  *http.Server

	opsMu sync.RWMutex
	ops   []help.Operation

	locks        *lock.Manager
	events       *events.Ring
	waitCount    atomic.Int64
	expectCount  atomic.Int64
	execSeq      atomic.Uint32
	observerStop chan struct{}
	observerOnce sync.Once
	stateMu      sync.Mutex
	lastStates   map[string]string
	pauseMu      sync.Mutex
	pauses       map[string]agentPauseEntry
	device       *device.Service
	periph       *peripheral.Manager
	sendfile     *xfer.Manager
	tunnel       *tunnel.Manager
	updater      *update.Service
}

// New 创建 HTTP 服务并注册全部已实现路由。
func New(opts Options) *Server {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.BridgeCount == nil {
		opts.BridgeCount = func() int { return 0 }
	}
	s := &Server{opts: opts, rt: NewRouter()}
	if opts.Locks == nil {
		opts.Locks = lock.New(nil)
	}
	if opts.Events == nil {
		opts.Events = events.New(nil)
	}
	s.opts = opts
	s.locks = opts.Locks
	s.events = opts.Events
	if opts.Device == nil {
		osName := ""
		devOpts := device.Options{Bridge: opts.Bridge}
		if opts.Store != nil {
			st := opts.Store
			osName = st.Env().OS
			devOpts.ConfigSnapshot = st.Snapshot
			devOpts.SaveConfig = func(snap map[string]any) error {
				_, fe, err := st.ReplaceFull(snap)
				if fe != nil {
					return errors.New(fe.Message)
				}
				return err
			}
			if opts.Bridge != nil {
				br := opts.Bridge
				devOpts.ReloadBridge = func(snap map[string]any) { br.ApplyConfig(snap) }
			}
		}
		devOpts.OSName = osName
		opts.Device = device.New(devOpts)
	}
	s.device = opts.Device
	if opts.Peripheral == nil {
		workDir := "."
		if opts.Store != nil {
			workDir, _ = opts.Store.ResolvedDirs()
		}
		exeDir := ""
		if exe, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(exe)
		}
		hostFn := opts.HostIPFn
		if hostFn == nil && opts.HostIP != "" {
			staticIP := opts.HostIP
			hostFn = func() string { return staticIP }
		}
		pOpts := peripheral.Options{
			WorkDir: workDir,
			ExeDir:  exeDir,
			HostIP:  hostFn,
			Version: version.Version,
			HTTPPort: func() int {
				if opts.HTTPPort > 0 {
					return opts.HTTPPort
				}
				if opts.Store != nil {
					return opts.Store.HTTPPort()
				}
				return 18081
			},
		}
		if opts.Store != nil {
			st := opts.Store
			pOpts.Snapshot = st.Snapshot
			pOpts.InboundSSH = st.InboundSSH
			pOpts.OSName = st.Env().OS
		}
		pOpts.ExtractButtons = func(entry map[string]any) []peripheral.ButtonBrief {
			btns, _, _ := device.ExtractButtons(entry)
			out := make([]peripheral.ButtonBrief, 0, len(btns))
			for _, b := range btns {
				out = append(out, peripheral.ButtonBrief{ID: b.ID, Label: b.Label, Enable: b.Enable})
			}
			return out
		}
		opts.Peripheral = peripheral.New(pOpts)
	}
	s.periph = opts.Peripheral
	wd := "."
	if opts.Store != nil {
		wd, _ = opts.Store.ResolvedDirs()
	}
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	portFn := func() int {
		if opts.HTTPPort > 0 {
			return opts.HTTPPort
		}
		if opts.Store != nil {
			if p := opts.Store.HTTPPort(); p > 0 {
				return p
			}
		}
		return 18081
	}
	if opts.SendFile == nil {
		opts.SendFile = xfer.NewManager()
	}
	if opts.Tunnel == nil {
		tOpts := tunnel.Options{WorkDir: wd, ExeDir: exeDir, HTTPPort: portFn}
		if opts.Store != nil {
			st := opts.Store
			tOpts.Snapshot = st.Snapshot
			tOpts.InboundSSH = st.InboundSSH
			tOpts.OSName = st.Env().OS
		}
		opts.Tunnel = tunnel.New(tOpts)
	}
	if opts.Updater == nil {
		opts.Updater = update.New(update.Options{WorkDir: wd, ExeDir: exeDir})
	}
	s.sendfile = opts.SendFile
	s.tunnel = opts.Tunnel
	s.updater = opts.Updater
	s.lastStates = map[string]string{}
	s.pauses = map[string]agentPauseEntry{}
	s.registerRoutes()
	s.startObserver()
	s.srv = &http.Server{
		Addr:              opts.ListenAddr,
		Handler:           s.authMiddleware(s.latencyMiddleware(s.eventMiddleware(s.rt))),
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

// op 注册一条路由并登记为公开操作（/operations 与 /api/help 的同源数据）。
// method 可写 "GET"、"POST" 或 "GET/POST"（后者登记两条路由）。
func (s *Server) op(name, method, path, description, auth, example string, h Handler) {
	parts := splitMethods(method)
	for _, m := range parts {
		s.rt.Handle(m, path, h)
	}
	s.opsMu.Lock()
	s.ops = append(s.ops, help.Operation{
		Name:        name,
		Method:      method,
		Path:        path,
		Description: description,
		Auth:        auth,
		Example:     example,
	})
	s.opsMu.Unlock()
}

func splitMethods(method string) []string {
	switch method {
	case "GET/POST":
		return []string{http.MethodGet, http.MethodPost}
	case "GET":
		return []string{http.MethodGet}
	case "POST":
		return []string{http.MethodPost}
	}
	return []string{method}
}

// Operations 返回已登记公开操作的副本。
func (s *Server) Operations() []help.Operation {
	s.opsMu.RLock()
	defer s.opsMu.RUnlock()
	out := make([]help.Operation, len(s.ops))
	copy(out, s.ops)
	return out
}

func (s *Server) registerRoutes() {
	// 公开操作（auth 说明：require_token=true 时除 health/version 外均需 Bearer Token）
	s.op("status", "GET", "/status", "通道与运行状态总览；?board=/?link= 单通道；?view=agent 精简视图",
		"bearer", "", s.handleStatus)
	s.op("operations", "GET", "/operations", "机器可读公开操作表（对象包裹数组）",
		"bearer", "", s.handleOperations)
	s.op("config_full", "GET/POST", "/config/full", "读取/写入整份配置；POST 支持完整对象或 {raw:...}，校验通过后原子写盘",
		"bearer", "", s.handleConfigFull)
	s.op("config_basic", "GET/POST", "/config/basic", "常用配置快捷视图；POST 只修改请求中出现的字段",
		"bearer", "", s.handleConfigBasic)
	s.op("reload", "POST", "/reload", "重读磁盘 config.json 并热应用（需重启项通过 reload_hint 提示）",
		"bearer", "", s.handleReload)
	s.op("api_help", "GET", "/api/help", "机器可读帮助与可复制 curl 示例（与 /operations 同源）",
		"bearer", "", s.handleAPIHelp)
	s.op("health", "GET", "/health", "健康检查与版本信息（与 /version 同构）",
		"none", "", s.handleHealth)

	// S-2 通道核心与串口控制（设计文档 §4.4.4、§4.2）
	s.op("serial_ports", "GET", "/serial/ports", "枚举本机串口（裸数组 [{device, path}]；?status=1 附带 state=free/busy/unknown 与占用通道 channel）",
		"bearer", "", s.handleSerialPorts)
	s.op("serial_open", "POST", "/serial/open", "置 want_open=1 并打开串口（已开幂等），返回通道状态",
		"bearer", "", s.handleSerialOpen)
	s.op("serial_close", "POST", "/serial/close", "置 want_open=0 并关闭串口（已关幂等），返回通道状态",
		"bearer", "", s.handleSerialClose)
	s.op("serial_break", "POST", "/serial/break", "发送 BREAK（Windows 固定约 200ms；Linux tcsendbreak；ms 字段忽略）",
		"bearer", "", s.handleSerialBreak)
	s.op("serial_configure", "POST", "/serial/configure", "运行期重配串口参数（不清环不增 epoch；persist 写回已应用值）",
		"bearer", "", s.handleSerialConfigure)
	s.op("serial_lines", "POST", "/serial/lines", "控制 DTR/RTS 输出线（只改请求中给出的线）",
		"bearer", "", s.handleSerialLines)
	s.op("channel_configure", "POST", "/channel/configure", "通道运行期项原地更新（timestamp/encoding/discoverable）",
		"bearer", "", s.handleChannelConfigure)
	s.op("reconnect", "POST", "/reconnect", "重连通道（串口按 want_open 重开，重置退避）",
		"bearer", "", s.handleReconnect)
	s.op("write", "POST", "/write", "原始字节直写（优先级 hex > base64 > data，不追加行尾），成功 202 queued",
		"bearer", "", s.handleWrite)
	s.op("command", "POST", "/command", "按行尾规则（或 raw 控制字符归一）追加后入队，成功 202",
		"bearer", "", s.handleCommand)
	s.op("command_block", "POST", "/command_block", "入队命令并等待 timeout 窗口，返回窗口内日志增量",
		"bearer", "", s.handleCommandBlock)
	s.op("channel_stats", "GET", "/channel/stats", "通道只读健康快照（收发字节/队列水位/重连/串口线态与错误计数）",
		"bearer", "", s.handleChannelStats)

	// S-3 日志完整面（设计文档 §2.4、§2.6、§2.8、§4.4.2）
	s.op("log", "GET", "/log", "读取通道日志（默认视图/full=1/lines/chars/增量 since+epoch）；tags=1 返回 JSON（base64 字节 + 输入来源标签），附 X-Log-* 头",
		"bearer", "", s.handleLog)
	s.op("clear_log", "POST", "/log/clear", "软清通道日志默认视图（epoch+1，不清环字节/磁盘/mark）",
		"bearer", "", s.handleLogClear)
	s.op("log_download", "GET", "/log/download", "下载通道日志（默认清洗 ANSI/C0；raw=1 原文；view=1 默认视图；chars=N 尾部字节）",
		"bearer", "", s.handleLogDownload)
	s.op("agent_log", "GET", "/agent/log", "Agent 读取标记窗口 [mark,total)（all=1 必填；未设标记返回空）",
		"bearer", "", s.handleAgentLog)
	s.op("agent_mark", "POST", "/agent/mark", "设置 Agent 日志标记为当前 total，返回 previous_mark/mark",
		"bearer", "", s.handleAgentMark)
	s.op("log_disk", "POST", "/log/disk", "运行期开关通道磁盘日志（enabled 缺省 true；开启回填整环）",
		"bearer", "", s.handleLogDisk)
	s.op("log_named", "POST", "/log/named", "AI 命名日志：action=start 用 name/description 开启独立文件，finish 追加 result 结束，archive 归档完成日志",
		"bearer", "", s.handleLogNamed)
	s.op("ws_log", "GET", "/ws/log", "WebSocket 实时日志流（?board=&since=&epoch=；上行 TEXT/BINARY 帧写入通道；tags=1 时先发 input_tag TEXT 再发 BINARY）",
		"bearer", "", s.handleWSLog)

	// S-4 M3 锁 / 探测 / 等待 / 序列 / 时间线 / 通道增删改
	s.op("lock", "POST", "/lock", "获取或续租通道 Agent 锁（同 SID 续租刷新，TTL 默认 60000ms）",
		"bearer", "", s.handleLock)
	s.op("unlock", "POST", "/unlock", "释放通道 Agent 锁（缺 session_id 400；非持有者 423）",
		"bearer", "", s.handleUnlock)
	s.op("agent_probe", "GET", "/agent/probe", "只读探测通道终端状态（shell/login/password/uboot/unknown/disconnected）",
		"bearer", "", s.handleAgentProbe)
	s.op("agent_state", "GET", "/agent/state", "Agent 视图：全部通道或单通道探测 + 按钮摘要 + log_bytes",
		"bearer", "", s.handleAgentState)
	s.op("agent_pause", "POST", "/agent/pause", "人类暂停 Agent 工作：按通道开始/重置倒计时，期间 Agent 写请求返回 423 agent_paused（不进入 cmdq）",
		"bearer", "", s.handleAgentPause)
	s.op("agent_exec", "POST", "/agent/exec", "持 exec_mutex 执行命令并以标记精确截取输出",
		"bearer", "", s.handleAgentExec)
	s.op("send_keys", "POST", "/send_keys", "按 §6.2 键表发送按键序列（once 或 duration/interval 循环）",
		"bearer", "", s.handleSendKeys)
	s.op("wait", "POST", "/wait", "只读等待日志文本/状态/静默（不取锁、不写事件、并发上限 64）",
		"bearer", "", s.handleWait)
	s.op("expect", "POST", "/expect", "有界等待-应答序列（1–16 步，超时不发，并发上限 32）",
		"bearer", "", s.handleExpect)
	s.op("events", "GET", "/events", "查询内存操作时间线（2048 条环，分页/过滤/truncated）",
		"bearer", "", s.handleEvents)
	s.op("boards", "GET/POST", "/boards", "列出或单查通道配置；POST op=add/delete/enable/set_buttons（兼容 set_actions/set_relay_actions）增删改并热应用",
		"bearer", "", s.handleBoards)

	// S-7 M6 设备控制面：按钮、继电器与脚本
	s.op("actions", "GET", "/actions", "列出通道按钮（默认完整视图；?view=agent 仅 id/label/enable）",
		"bearer", "", s.handleActions)
	s.op("action", "POST", "/action", "执行按钮（commands/relay/script；串口通道用 board，SSH Link 用 link；不过 Agent 锁、不检查 enable、永不 409/423）",
		"bearer", "", s.handleAction)
	s.op("relays", "GET/POST", "/relays", "列出继电器；POST op=add/delete/enable/set 管理配置，op=test 对已保存继电器直接输出 ON/OFF/脉冲（不写盘）",
		"bearer", "", s.handleRelays)
	s.op("relay_actions", "GET", "/relay-actions", "列出通道的继电器按钮（兼容视图）",
		"bearer", "", s.handleRelayActions)
	s.noteOp(help.Operation{Name: "relay_page", Method: "GET", Path: "/relay", Description: "继电器管理页面（HTML）", Auth: "bearer"})
	s.noteOp(help.Operation{Name: "board_actions_page", Method: "GET", Path: "/board-actions", Description: "按钮配置页面（HTML）", Auth: "bearer"})

	// S-5 M4 终端与 Web UI：界面偏好、终端尺寸、反馈、帮助与静态页面
	s.op("resize", "POST", "/resize", "终端尺寸变更（SSH 通道下发窗口尺寸；串口仅确认在线，不写字节）",
		"bearer", "", s.handleResize)
	s.op("ui_settings", "GET/POST", "/ui_settings", "读取/保存 Web UI 偏好（154 主题/语言/导航/密度/宏，原子写 ui_settings.json）",
		"bearer", "", s.handleUISettings)
	s.op("feedback", "POST", "/feedback", "提交问题反馈到飞书 webhook（不落本地），text ≤1800 字节",
		"bearer", "", s.handleFeedback)
	s.op("agent_help", "GET", "/agent-help", "Agent 手册（默认 Markdown；format=html 或 Accept text/html 返回 HTML）",
		"bearer", "", s.handleAgentHelp)
	s.op("docs", "GET", "/docs", "Agent 文档入口（/agent-help 兼容别名）",
		"bearer", "", s.handleAgentHelp)
	s.op("help_compat", "GET", "/help", "帮助入口（/agent-help 兼容别名）",
		"bearer", "", s.handleAgentHelp)
	s.noteOp(help.Operation{Name: "channel_help", Method: "GET", Path: "/agent-help/<name>", Description: "单通道上下文手册（也支持 /help/<name>、/docs/<name> 与静态帮助文件）", Auth: "bearer"})

	// S-8 M7 文件与网络服务：Share/TFTP、NFS、TCP 转发、发现与扫描
	s.op("agent_scan", "GET", "/agent/scan", "全网段扫描：本机 IP、候选板卡、登录候选、通道按钮与能力摘要", "bearer", "", s.handleAgentScan)
	s.op("tftp_status", "GET", "/tftp/status", "TFTP 服务状态（监听/根目录/blksize 上限/最近传输）", "bearer", "", s.handleTFTPStatus)
	s.op("tftp_ips", "GET", "/tftp/ips", "本机各网卡 IPv4 地址（板网/Agent 网段候选）", "bearer", "", s.handleTFTPIPs)
	s.op("tftp_config", "GET/POST", "/tftp/config", "读取/更新 TFTP 与共享根配置并热应用", "bearer", "", s.handleTFTPConfig)
	s.op("tftp_files", "GET", "/tftp/files", "列出共享根目录（?path= 相对路径）", "bearer", "", s.handleTFTPFiles)
	s.op("tftp_abspath", "GET", "/tftp/abspath", "解析共享根内相对路径为绝对路径（拒绝越界）", "bearer", "", s.handleTFTPAbspath)
	s.op("tftp_mkdir", "POST", "/tftp/mkdir", "在共享根内新建目录", "bearer", "", s.handleTFTPMkdir)
	s.op("tftp_upload", "POST", "/tftp/upload", "裸 body 分片上传（?path=&offset=&md5=），带单文件上限与 MD5 规则", "bearer", "", s.handleTFTPUpload)
	s.op("tftp_download", "GET", "/tftp/download", "二进制安全下载共享根内文件", "bearer", "", s.handleTFTPDownload)
	s.op("tftp_md5", "GET", "/tftp/md5", "查询共享根内文件 MD5 与大小", "bearer", "", s.handleTFTPMD5)
	s.op("tftp_delete", "POST", "/tftp/delete", "删除共享根内文件或空目录", "bearer", "", s.handleTFTPDelete)
	s.op("tftp_rename", "POST", "/tftp/rename", "重命名共享根内文件/目录", "bearer", "", s.handleTFTPRename)
	s.noteOp(help.Operation{Name: "tftp_page", Method: "GET", Path: "/tftp", Description: "TFTP / Share 管理页面（HTML）", Auth: "bearer"})
	s.noteOp(help.Operation{Name: "share_page", Method: "GET", Path: "/share", Description: "Share 浏览页面（HTML）", Auth: "bearer"})
	s.op("share_upload", "POST", "/share/upload", "multipart/form-data 流式上传文件到共享根目录", "bearer", "", s.handleShareUpload)
	s.op("nfs_status", "GET", "/nfs/status", "NFS 导出状态（运行/导出地址/客户端/错误）", "bearer", "", s.handleNFSStatus)
	s.op("nfs_config", "GET/POST", "/nfs/config", "读取/更新 NFS 配置并热应用", "bearer", "", s.handleNFSConfig)
	s.op("tcp_forward_status", "GET", "/tcp_forward/status", "TCP 转发状态（规则/监听数/活动连接/错误）", "bearer", "", s.handleTCPStatus)
	s.op("tcp_forward_config", "GET/POST", "/tcp_forward/config", "读取/更新 TCP 转发配置（支持嵌套或扁平网段字段）并热应用", "bearer", "", s.handleTCPConfig)
	s.op("tcp_forward_map", "GET", "/tcp_forward/map", "查询板 IP 到本机映射端口（?ip=）", "bearer", "", s.handleTCPMap)
	s.noteOp(help.Operation{Name: "tcp_forward_page", Method: "GET", Path: "/tcp-forward", Description: "TCP 转发页面（HTML）", Auth: "bearer"})
	s.noteOp(help.Operation{Name: "nfs_page", Method: "GET", Path: "/nfs", Description: "NFS 页面（HTML）", Auth: "bearer"})
	s.op("cli_wrap_doc", "GET", "/share/tools/eadk_board.md", "板卡 CLI 说明文档（可 curl -OJ 下载）", "bearer", "", s.handleCLIWrapDoc)
	s.op("cli_wrap_py", "GET", "/share/tools/eadk_board.py", "板卡 CLI 脚本本体（可 curl -OJ 下载）", "bearer", "", s.handleCLIWrapPy)
	s.noteOp(help.Operation{Name: "share_file", Method: "GET", Path: "/share/<path>", Description: "共享目录静态文件/下载直取", Auth: "bearer"})
	// 旧别名与动态共享路径
	s.rt.Handle(http.MethodGet, "/tcp-forward/status", s.handleTCPStatus)
	s.rt.Handle(http.MethodGet, "/tcp-forward/config", s.handleTCPConfig)
	s.rt.Handle(http.MethodPost, "/tcp-forward/config", s.handleTCPConfig)
	s.rt.Handle(http.MethodGet, "/tcp-forward/map", s.handleTCPMap)
	// 延迟埋点接口（仅 EADK_LAT=1 时有样本；不列入公开操作）
	s.rt.Handle(http.MethodGet, "/lat", s.handleLat)
	s.rt.Handle(http.MethodGet, "/lat/reset", s.handleLatReset)
	// 兼容别名：/share/abspath 与 /tftp/abspath 同源，/tftp/upload_multi 与 /share/upload 同源
	s.rt.Handle(http.MethodGet, "/share/abspath", s.handleTFTPAbspath)
	s.rt.Handle(http.MethodPost, "/tftp/upload_multi", s.handleShareUpload)
	s.rt.HandlePrefix("/share/", s.handleShareFile)

	// S-9 M8：串口发文件、Tunnel、自升级与过期策略
	s.op("send_file", "POST", "/send_file", "串口发文件（xmodem/ymodem/kermit/srec/zmodem/raw，阻塞到完成，过锁）", "bearer", "", s.handleSendFile)
	s.op("send_file_progress", "GET", "/send_file/progress", "全局最近一次发文件进度（state 0闲置/1运行/2完成/3错误）", "bearer", "", s.handleSendFileProgress)
	s.rt.Handle(http.MethodPost, "/xmodem", s.handleSendFile)
	s.rt.Handle(http.MethodGet, "/xmodem/progress", s.handleSendFileProgress)
	s.op("link_configure", "POST", "/link/configure", "更新 SSH Link 配置并写盘（空 target_password 不改）", "bearer", "", s.handleLinkConfigure)
	s.op("system_update", "POST", "/system/update", "启动自升级（force/channel 可选；过期状态仍可用）", "bearer", "", s.handleSystemUpdateStart)
	s.op("system_update_status", "GET", "/system/update/status", "自升级状态（phase/percent/message/log/version/latest）", "bearer", "", s.handleSystemUpdateStatus)
	// Tunnel 不在 /operations 公开给 Agent，帮助不列其调用操作
	s.rt.Handle(http.MethodGet, "/tunnel/config", s.handleTunnelConfig)
	s.rt.Handle(http.MethodPost, "/tunnel/config", s.handleTunnelConfig)
	s.rt.Handle(http.MethodGet, "/tunnel/status", s.handleTunnelStatus)
	s.rt.Handle(http.MethodPost, "/tunnel/start", s.handleTunnelStart)
	s.rt.Handle(http.MethodPost, "/tunnel/stop", s.handleTunnelStop)

	s.registerWebRoutes()

	// 非公开操作路由
	s.rt.Handle(http.MethodGet, "/version", s.handleHealth)
	s.rt.Handle(http.MethodGet, "/config/schema", s.handleConfigSchema)
}

func (s *Server) noteOp(o help.Operation) {
	s.opsMu.Lock()
	s.ops = append(s.ops, o)
	s.opsMu.Unlock()
}

// Handler 返回根 http.Handler（测试可直接用 httptest）。
func (s *Server) Handler() http.Handler {
	return s.authMiddleware(s.latencyMiddleware(s.eventMiddleware(s.rt)))
}

// Routes 返回已注册路由。
func (s *Server) Routes() []RouteInfo { return s.rt.Routes() }

// Serve 在已建立的监听器上提供服务（阻塞）。
func (s *Server) Serve(ln net.Listener) error { return s.srv.Serve(ln) }

// ListenAndServe 监听并服务（阻塞）。
func (s *Server) ListenAndServe() error { return s.srv.ListenAndServe() }

// Shutdown 优雅关闭。
func (s *Server) Shutdown(ctx context.Context) error {
	s.observerOnce.Do(func() { close(s.observerStop) })
	return s.srv.Shutdown(ctx)
}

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

func (s *Server) effectiveHostIP() string {
	if s.opts.HostIPFn != nil {
		return s.opts.HostIPFn()
	}
	return s.opts.HostIP
}

func (s *Server) healthInfo() HealthInfo {
	expired := version.Expired(s.opts.Now())
	inboundPort := s.opts.InboundSSHPort
	if s.opts.Store != nil {
		_, inboundPort = s.opts.Store.InboundSSH()
	}
	hostIP := s.effectiveHostIP()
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
		InboundSSHPort:   inboundPort,
		HostIP:           hostIP,
		BridgeCount:      s.opts.BridgeCount(),
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.healthInfo())
}
