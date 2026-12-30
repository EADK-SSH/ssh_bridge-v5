// Package schema 是配置的单一真源：所有配置字段只在此声明一次，
// 默认值、校验、/config/schema 导出与帮助全部由它派生（设计文档 §9、§3.2、附录 E.12）。
//
// 本包为无依赖叶子：不导入其他内部包，也不含平台分支；平台差异（如默认串口设备）
// 通过 Env 由调用方传入。
package schema

// Env 描述生成 schema 时所需的平台上下文。
type Env struct {
	OS                  string // "windows" / "linux"
	SerialDeviceDefault string // 默认串口设备路径
	WorkDir             string // 运行期工作目录（绝对路径），用于 path 字段边界校验
}

// Field 是一个配置字段的完整元数据（/config/schema 的 fields[] 元素）。
type Field struct {
	Path      string   `json:"path"`
	Type      string   `json:"type"` // str/secret/int/double/bool/path/json/enum
	Default   any      `json:"default"`
	Min       *float64 `json:"min"`       // 数值下限；非数值类型为 null
	Max       *float64 `json:"max"`       // 数值上限；非数值类型为 null
	Enum      []string `json:"enum"`      // 枚举取值；非枚举为 null
	Sensitive bool     `json:"sensitive"` // 敏感字段（密码/Token），错误与日志中不得打印值
	Restart   bool     `json:"restart"`   // 修改后需重启 Manager 才生效
	Label     string   `json:"label"`     // 中文标签
	Help      string   `json:"help"`      // 中文说明
}

// Group 是配置顶层分组（/config/schema 的 groups[] 元素）。
type Group struct {
	Group  string  `json:"group"`
	Label  string  `json:"label"`
	Fields []Field `json:"fields"`
}

// 字典分组的字段 path 使用 "*" 代表通道/继电器名，例如 boards.*.baudrate。
const (
	BoardsPrefix = "boards.*."
	SSHPrefix    = "ssh.*."
	RelaysPrefix = "relays.*."
)

func fnum(v float64) *float64 { return &v }

func fInt(path string, def, min, max int, restart, sensitive bool, label, help string) Field {
	return Field{Path: path, Type: "int", Default: def, Min: fnum(float64(min)), Max: fnum(float64(max)),
		Sensitive: sensitive, Restart: restart, Label: label, Help: help}
}

func fDouble(path string, def, min, max float64, restart, sensitive bool, label, help string) Field {
	return Field{Path: path, Type: "double", Default: def, Min: fnum(min), Max: fnum(max),
		Sensitive: sensitive, Restart: restart, Label: label, Help: help}
}

func fBool(path string, def, restart, sensitive bool, label, help string) Field {
	return Field{Path: path, Type: "bool", Default: def, Restart: restart, Sensitive: sensitive, Label: label, Help: help}
}

func fStr(path, def string, restart, sensitive bool, label, help string) Field {
	return Field{Path: path, Type: "str", Default: def, Restart: restart, Sensitive: sensitive, Label: label, Help: help}
}

func fSecret(path, def string, restart bool, label, help string) Field {
	return Field{Path: path, Type: "secret", Default: def, Restart: restart, Sensitive: true, Label: label, Help: help}
}

func fPath(path, def string, restart bool, label, help string) Field {
	return Field{Path: path, Type: "path", Default: def, Restart: restart, Label: label, Help: help}
}

func fJSON(path string, def any, restart, sensitive bool, label, help string) Field {
	return Field{Path: path, Type: "json", Default: def, Restart: restart, Sensitive: sensitive, Label: label, Help: help}
}

func fEnum(path, def string, enum []string, restart, sensitive bool, label, help string) Field {
	return Field{Path: path, Type: "enum", Default: def, Enum: enum, Restart: restart, Sensitive: sensitive, Label: label, Help: help}
}

// 枚举取值集合（多处复用）。
var (
	EnumParity      = []string{"none", "even", "odd", "mark", "space"}
	EnumStopBits    = []string{"1", "1.5", "2"}
	EnumFlowControl = []string{"none", "rtscts", "xonxoff"}
	EnumLineEnding  = []string{"lf", "cr", "crlf"}
	EnumEncoding    = []string{"utf-8", "gbk", "latin1"}
)

// 默认值常量（供 schema 与默认配置共用，避免两处手写漂移）。
const (
	DefaultHTTPPort          = 18081
	DefaultInboundSSHPort    = 2222
	DefaultAgentPort         = 18096
	DefaultBufferSize        = 1048576
	MinBufferSize            = 65536
	MaxBufferSize            = 1073741824
	DefaultBaudrate          = 115200
	DefaultTFTPPort          = 69
	DefaultSharePort         = 18082
	DefaultShareRoot         = "share"
	DefaultNFSAlias          = "/share"
	DefaultDiscoveryPort     = 18071
	DefaultTCPForwardBase    = 22000
	DefaultTCPForwardTgt     = 22
	DefaultTunnelServer      = "sshbridge.online"
	DefaultTunnelSrvPort     = 7321
	DefaultTunnelDashPort    = 7322
	DefaultTunnelHTTPPort    = 18087
	DefaultTunnelLocalHost   = "127.0.0.1"
	DefaultTunnelUser        = "admin"
	DefaultSSHPort           = 22
	DefaultSSHTerm           = "xterm"
	DefaultSSHWidth          = 80
	DefaultSSHHeight         = 24
	DefaultSSHTimeout        = 15.0
	DefaultSSHKeepalive      = 30
	DefaultRelayBaudrate     = 9600
	DefaultRelayChannels     = 1
	DefaultRelayPostDelay    = 100
	DefaultBoardCompatPort   = 2201
	MaxChannels              = 64
	DefaultAgentPauseSeconds = 10
	MinAgentPauseSeconds     = 1
	MaxAgentPauseSeconds     = 3600
)

// All 按固定顺序返回全部分组与字段（/config/schema 的唯一来源）。
// 每次调用返回全新切片，调用方可安全修改。
func All(env Env) []Group {
	serialDev := env.SerialDeviceDefault
	if serialDev == "" {
		serialDev = "COM5"
	}
	return []Group{
		groupDefault(serialDev),
		{
			Group: "web", Label: "Web 页面",
			Fields: []Field{
				fBool("web.enable", true, false, false, "启用 Web 页面", "关闭时仅停用页面与静态资源，HTTP API 与 /ws/log 仍服务"),
				fBool("web.require_token", false, false, false, "要求访问令牌", "开启后除 /health、/version 与页面静态资源外均需 Bearer Token"),
				fSecret("web.token", "", false, "访问令牌", "开启「要求访问令牌」时必须非空（去首尾空白后）"),
				fInt("web.port", DefaultHTTPPort, 1, 65535, true, false, "Web 端口", "与 default.http_port 同步"),
			},
		},
		{
			Group: "agent", Label: "Agent 接入",
			Fields: []Field{
				fBool("agent.enable", true, false, false, "启用 Agent 接入", "保留扩展能力与凭据展示；当前版本不另起独立监听端口"),
				fInt("agent.port", DefaultAgentPort, 1, 65535, false, false, "Agent 保留端口", "仅保留不监听，默认 18096"),
				fSecret("agent.token", "", false, "Agent 凭据", "保留凭据，供展示与后续扩展"),
				fInt("agent.pause_seconds", DefaultAgentPauseSeconds, MinAgentPauseSeconds, MaxAgentPauseSeconds, false, false, "暂停 Agent 倒计时（秒）", "点击会话顶栏「暂停 Agent」后拦截 Agent 写请求，倒计时结束自动恢复；再次点击重新计时（1–3600，默认 10）"),
			},
		},
		{
			Group: "inbound_ssh", Label: "共享入站 SSH",
			Fields: []Field{
				fBool("inbound_ssh.enable", true, false, false, "启用入站 SSH 网关", "单端口共享全部通道，用户名=通道名"),
				fInt("inbound_ssh.port", DefaultInboundSSHPort, 1, 65535, true, false, "入站 SSH 端口", "修改后需重启 Manager 生效"),
			},
		},
		{
			Group: "tftp", Label: "TFTP 文件服务",
			Fields: []Field{
				fBool("tftp.enable", false, false, false, "启用 TFTP", "UDP 69 端口 TFTP 服务"),
				fInt("tftp.port", DefaultTFTPPort, 1, 65535, true, false, "TFTP 端口", "端口范围 1–65535，0 非法"),
				fPath("tftp.root", DefaultShareRoot, true, "TFTP 根目录", "相对工作目录或绝对路径，必须在工作目录内且不含 .."),
				fStr("tftp.bind_ip", "", true, false, "TFTP 绑定 IP", "空表示全部地址，或回退板网 IP"),
				fBool("tftp.create_board_dirs", true, false, false, "自动创建板卡目录", "上传到未指定板卡目录时自动创建"),
				fBool("tftp.allow_write", true, false, false, "允许写入", "关闭时只读"),
			},
		},
		{
			Group: "nfs", Label: "NFS 文件服务",
			Fields: []Field{
				fBool("nfs.enable", false, false, false, "启用 NFS", "内置 NFSv3 服务"),
				fPath("nfs.root", DefaultShareRoot, true, "NFS 根目录", "相对工作目录或绝对路径，必须在工作目录内且不含 .."),
				fStr("nfs.export_alias", DefaultNFSAlias, true, false, "NFS 导出别名", "以 / 开头，不含空格与 .."),
				fInt("nfs.uid", 0, 0, 2147483647, true, false, "NFS UID", "Windows 忽略"),
				fInt("nfs.gid", 0, 0, 2147483647, true, false, "NFS GID", "Windows 忽略"),
			},
		},
		{
			Group: "board_net", Label: "板卡网段",
			Fields: []Field{
				fStr("board_net.cidr", "", false, false, "板卡网段 CIDR", "/24 或更小的 IPv4 网段，如 192.168.0.0/24"),
				fStr("board_net.host_ip", "", false, false, "板卡网段本机 IP", "IPv4，空自动"),
			},
		},
		{
			Group: "agent_net", Label: "Agent 网段",
			Fields: []Field{
				fStr("agent_net.cidr", "", false, false, "Agent 网段 CIDR", "/24 或更小的 IPv4 网段，如 192.168.1.0/24"),
				fStr("agent_net.host_ip", "", false, false, "Agent 网段本机 IP", "IPv4，空自动；/health.host_ip 优先取它"),
			},
		},
		{
			Group: "tcp_forward", Label: "板网 TCP 转发",
			Fields: []Field{
				fBool("tcp_forward.enable", false, false, false, "启用 TCP 转发", "启用时必须至少配置一个网段"),
				fStr("tcp_forward.listen_ip", "0.0.0.0", false, false, "转发监听 IP", "空串保留，等同 0.0.0.0"),
				fInt("tcp_forward.port_base", DefaultTCPForwardBase, 1, 65280, true, false, "转发基端口", "每条规则占 256 个端口（port_base..port_base+255）"),
				fInt("tcp_forward.target_port", DefaultTCPForwardTgt, 1, 65535, false, false, "转发目标端口", "板端目标端口，默认 22"),
				fJSON("tcp_forward.rules", []any{}, false, false, "扩展转发规则", "最多 8 条规则（有主规则时 rules ≤7），可覆盖 cidr/target_port/port_base/listen_ip"),
				fStr("tcp_forward.board_cidr", "", false, false, "主规则板卡网段", "空则使用 board_net.cidr"),
			},
		},
		{
			Group: "tunnel", Label: "Tunnel 内网穿透",
			Fields: []Field{
				fBool("tunnel.enable", false, false, false, "启用 Tunnel", "仅保存配置，绝不自动启动，需手动 /tunnel/start"),
				fStr("tunnel.server_addr", DefaultTunnelServer, false, false, "服务端地址", "Tunnel 服务端主机"),
				fInt("tunnel.server_port", DefaultTunnelSrvPort, 1, 65535, false, false, "服务端端口", "Tunnel 服务端端口"),
				fSecret("tunnel.token", "", false, "Tunnel 令牌", "服务端认证令牌"),
				fInt("tunnel.dashboard_port", DefaultTunnelDashPort, 1, 65535, false, false, "面板端口", "服务端面板端口"),
				fStr("tunnel.dashboard_user", DefaultTunnelUser, false, false, "面板用户名", "服务端面板用户名"),
				fSecret("tunnel.dashboard_password", "", false, "面板密码", "服务端面板密码"),
				fStr("tunnel.local_host", DefaultTunnelLocalHost, false, false, "本地监听地址", "本地转发目标地址"),
				fInt("tunnel.local_port", 0, 0, 65535, false, false, "本地端口", "0 表示自动使用 HTTP 端口"),
				fInt("tunnel.http_port", DefaultTunnelHTTPPort, 0, 65535, false, false, "本地 HTTP 映射端口", "0 表示使用默认 18087"),
				fInt("tunnel.remote_port", 0, 0, 65535, false, false, "远端 HTTP 端口", "0 表示自动"),
				fBool("tunnel.map_http", true, false, false, "映射 HTTP", "map_http 与 map_inbound_ssh 至少一个为真"),
				fBool("tunnel.map_inbound_ssh", false, false, false, "映射入站 SSH", "公网端口 28000–28999 自动分配"),
				fInt("tunnel.inbound_ssh_remote_port", 0, 0, 65535, false, false, "入站 SSH 远端端口", "0 自动分配；手动指定必须落在 28000–28999"),
				fStr("tunnel.proxy_name", "", false, false, "代理名称", "服务端代理标识，可空"),
				fStr("tunnel.exe_path", "", false, false, "Tunnel 客户端路径", "空表示使用内置实现"),
			},
		},
		{
			Group: "share", Label: "共享目录",
			Fields: []Field{
				fBool("share.enable", true, false, false, "启用共享目录", "HTTP 文件浏览与下载服务"),
				fInt("share.port", DefaultSharePort, 1, 65535, true, false, "共享服务端口", "独立文件浏览端口"),
				fPath("share.root", DefaultShareRoot, true, "共享根目录", "相对工作目录或绝对路径，必须在工作目录内且不含 .."),
			},
		},
		{
			Group: "discovery", Label: "设备发现",
			Fields: []Field{
				fBool("discovery.enable", true, false, false, "启用设备发现", "UDP 发现广播"),
				fInt("discovery.port", DefaultDiscoveryPort, 1, 65535, true, false, "发现端口", "另一族协议固定 UDP 38472"),
			},
		},
		groupRelays(),
		groupBoards(serialDev),
		groupSSH(),
	}
}

func groupDefault(serialDev string) Group {
	return Group{
		Group: "default", Label: "基础服务",
		Fields: []Field{
			fStr("default.alias", "", false, false, "主机别名", "用于发现、页面与展示"),
			fInt("default.http_port", DefaultHTTPPort, 1, 65535, true, false, "HTTP 服务端口", "修改后需重启 Manager 生效"),
			fPath("default.work_dir", "./", false, "工作目录", "相对路径基准，默认 ./"),
			fPath("default.log_dir", "logs", false, "日志根目录", "空视为 work_dir/logs"),
			fInt("default.buffer_size", DefaultBufferSize, MinBufferSize, MaxBufferSize, false, false, "每通道日志环大小", "字节，65536–1GiB，非 2 的幂自动向上取整"),
			fBool("default.log_enabled", true, false, false, "默认开启磁盘日志", "通道未显式指定时继承"),
			fStr("default.username", "root", false, false, "默认用户名", "登录候选默认用户名；共享入站 SSH 用户名固定为通道名"),
			fSecret("default.password", "", false, "默认密码", "入站 SSH 全局密码：通道未设独立密码时继承；都为空则免密"),
			fJSON("default.login_credentials", []any{}, false, false, "登录账号候选表", "每项 {username, password}，靠前优先"),
			fBool("default.auto_discover_serial", false, false, false, "自动发现新串口", "热插拔新串口时提示新增通道"),
			fBool("default.auto_follow_active", false, false, false, "自动跟随活跃通道", "空闲时自动跟随有输出的通道"),
			// 旧平铺串口参数：作为新通道缺省继承（§9.4.1）
			fBool("default.discoverable", true, false, false, "默认可发现", "旧平铺串口参数，通道未显式指定时继承"),
			fStr("default.serial_device", serialDev, false, false, "默认串口设备", "旧平铺串口参数，新建通道缺省设备"),
			fInt("default.baudrate", DefaultBaudrate, 50, 10000000, false, false, "默认波特率", "旧平铺串口参数"),
			fInt("default.databits", 8, 5, 8, false, false, "默认数据位", "旧平铺串口参数"),
			fEnum("default.parity", "none", EnumParity, false, false, "默认校验位", "旧平铺串口参数"),
			fEnum("default.stopbits", "1", EnumStopBits, false, false, "默认停止位", "旧平铺串口参数"),
			fEnum("default.flowcontrol", "none", EnumFlowControl, false, false, "默认流控", "旧平铺串口参数"),
			fBool("default.dtr", true, false, false, "默认 DTR", "旧平铺串口参数"),
			fBool("default.rts", true, false, false, "默认 RTS", "旧平铺串口参数"),
			fEnum("default.line_ending", "lf", EnumLineEnding, false, false, "默认行尾", "旧平铺串口参数"),
			fEnum("default.encoding", "utf-8", EnumEncoding, false, false, "默认编码", "旧平铺串口参数，仅显示解码"),
			fBool("default.auto_open", true, false, false, "默认自动打开", "旧平铺串口参数"),
			fBool("default.timestamp", false, false, false, "默认时间戳", "旧平铺串口参数"),
			fDouble("default.connect_timeout", DefaultSSHTimeout, 0.1, 3600, false, false, "默认连接超时", "旧平铺串口参数，秒"),
			fInt("default.keepalive", DefaultSSHKeepalive, 0, 86400, false, false, "默认心跳", "旧平铺串口参数，秒，0 为关闭"),
		},
	}
}

func groupRelays() Group {
	return Group{
		Group: "relays", Label: "继电器",
		Fields: []Field{
			fBool(RelaysPrefix+"enable", true, false, false, "启用继电器", "继电器是否启用"),
			fStr(RelaysPrefix+"port", "", false, false, "串口名", "通用串口名/路径（Windows 如 COM3，自动补 \\\\.\\ 前缀）"),
			fStr(RelaysPrefix+"windows_port", "", false, false, "Windows 串口名", "兼容 v4 的 Windows 专用字段，非空时优先于通用串口名"),
			fStr(RelaysPrefix+"linux_port", "", false, false, "Linux 串口路径", "Linux 专用，空则回退 port"),
			fInt(RelaysPrefix+"relay_channels", DefaultRelayChannels, 1, 16, false, false, "继电器通道数", "1–16"),
			fInt(RelaysPrefix+"baudrate", DefaultRelayBaudrate, 50, 10000000, false, false, "继电器波特率", "50–10,000,000"),
			fBool(RelaysPrefix+"io_inverted", false, false, false, "IO 反相", "控制电平反相"),
			fInt(RelaysPrefix+"post_write_delay_ms", DefaultRelayPostDelay, 0, 60000, false, false, "写入后延时", "毫秒，0–60000"),
			fBool(RelaysPrefix+"polarity_inverted", false, false, false, "极性反相", "兼容同义字段"),
		},
	}
}

func groupBoards(serialDev string) Group {
	return Group{
		Group: "boards", Label: "串口通道",
		Fields: []Field{
			fStr(BoardsPrefix+"name", "", false, false, "通道名", "跨 boards 与 ssh 全局唯一，作为字典键"),
			fBool(BoardsPrefix+"enable", true, false, false, "启用通道", "禁用时关闭而不删除配置"),
			fBool(BoardsPrefix+"discoverable", true, false, false, "可发现", "参与发现与展示"),
			fStr(BoardsPrefix+"serial_device", serialDev, false, false, "串口设备", "Windows COMx；Linux /dev/ttyUSBx"),
			fInt(BoardsPrefix+"baudrate", DefaultBaudrate, 50, 10000000, false, false, "波特率", "50–10,000,000"),
			fInt(BoardsPrefix+"databits", 8, 5, 8, false, false, "数据位", "5–8"),
			fEnum(BoardsPrefix+"parity", "none", EnumParity, false, false, "校验位", "none/even/odd/mark/space"),
			fEnum(BoardsPrefix+"stopbits", "1", EnumStopBits, false, false, "停止位", "1/1.5/2"),
			fEnum(BoardsPrefix+"flowcontrol", "none", EnumFlowControl, false, false, "流控", "none/rtscts/xonxoff"),
			fBool(BoardsPrefix+"dtr", true, false, false, "DTR", "打开时初始 DTR 状态"),
			fBool(BoardsPrefix+"rts", true, false, false, "RTS", "打开时初始 RTS 状态"),
			fEnum(BoardsPrefix+"line_ending", "lf", EnumLineEnding, false, false, "行尾", "仅影响 /command 类文本命令"),
			fEnum(BoardsPrefix+"encoding", "utf-8", EnumEncoding, false, false, "编码", "仅显示解码，不影响写入"),
			fBool(BoardsPrefix+"auto_open", true, false, false, "自动打开", "启动时自动打开串口"),
			fStr(BoardsPrefix+"username", "root", false, false, "兼容用户名", "target_username 为空时作为板端登录候选；共享入站 SSH 用户名固定为通道名"),
			fSecret(BoardsPrefix+"password", "", false, "入站密码", "该通道独立入站 SSH 密码；留空继承 default.password，默认也为空则免密"),
			fStr(BoardsPrefix+"target_username", "", false, false, "板端用户名", "板端登录账号（login 脚本与探测成功写回）"),
			fSecret(BoardsPrefix+"target_password", "", false, "板端密码", "板端登录密码"),
			fInt(BoardsPrefix+"buffer_size", DefaultBufferSize, MinBufferSize, MaxBufferSize, false, false, "日志环大小", "继承 default.buffer_size；65536–1GiB，向上取 2 的幂"),
			fBool(BoardsPrefix+"log_enabled", true, false, false, "磁盘日志", "继承 default.log_enabled"),
			fPath(BoardsPrefix+"log_dir", "logs", false, "日志目录", "继承 default.log_dir"),
			fBool(BoardsPrefix+"timestamp", false, false, false, "时间戳", "行首插入 13 列 [HH:MM:SS.d] "),
			fJSON(BoardsPrefix+"buttons", []any{}, false, false, "按钮", "统一按钮模型数组"),
			fJSON(BoardsPrefix+"actions", []any{}, false, false, "旧版动作", "兼容字段，原样保留"),
			fJSON(BoardsPrefix+"relay_actions", []any{}, false, false, "旧版继电器动作", "兼容字段，原样保留"),
			fInt(BoardsPrefix+"port", DefaultBoardCompatPort, 1, 65535, false, false, "兼容端口", "历史兼容字段，保留写回，不参与新逻辑"),
		},
	}
}

func groupSSH() Group {
	return Group{
		Group: "ssh", Label: "SSH Link",
		Fields: []Field{
			fStr(SSHPrefix+"name", "", false, false, "Link 名", "跨 boards 与 ssh 全局唯一，作为字典键"),
			fBool(SSHPrefix+"enable", true, false, false, "启用 Link", "禁用时关闭而不删除配置"),
			fBool(SSHPrefix+"discoverable", true, false, false, "可发现", "参与发现与展示"),
			fStr(SSHPrefix+"target_host", "", false, false, "目标主机", "兼容别名 host，target_host 优先并同步"),
			fInt(SSHPrefix+"target_port", DefaultSSHPort, 1, 65535, false, false, "目标端口", "兼容别名 port/remote_port/ssh_port"),
			fStr(SSHPrefix+"target_username", "root", false, false, "目标用户名", "出站 SSH 登录用户名（兼容别名 username）"),
			fSecret(SSHPrefix+"target_password", "", false, "目标密码", "出站 SSH 登录密码；与入站密码相互独立"),
			fSecret(SSHPrefix+"password", "", false, "入站密码", "该 Link 通道独立入站 SSH 密码；留空继承 default.password，默认也为空则免密"),
			fStr(SSHPrefix+"term", DefaultSSHTerm, false, false, "终端类型", "远端 PTY 终端类型环境值"),
			fInt(SSHPrefix+"width", DefaultSSHWidth, 20, 500, false, false, "PTY 宽", "20–500"),
			fInt(SSHPrefix+"height", DefaultSSHHeight, 5, 300, false, false, "PTY 高", "5–300"),
			fDouble(SSHPrefix+"connect_timeout", DefaultSSHTimeout, 0.1, 3600, false, false, "连接超时", "秒，0.1–3600"),
			fInt(SSHPrefix+"keepalive", DefaultSSHKeepalive, 0, 86400, false, false, "心跳", "秒，0 关闭，0–86400"),
			fJSON(SSHPrefix+"buttons", []any{}, false, false, "按钮", "统一按钮模型数组"),
			fInt(SSHPrefix+"buffer_size", DefaultBufferSize, MinBufferSize, MaxBufferSize, false, false, "日志环大小", "继承 default.buffer_size；65536–1GiB，向上取 2 的幂"),
			fBool(SSHPrefix+"log_enabled", true, false, false, "磁盘日志", "继承 default.log_enabled"),
			fPath(SSHPrefix+"log_dir", "logs", false, "日志目录", "继承 default.log_dir"),
			fBool(SSHPrefix+"timestamp", false, false, false, "时间戳", "行首插入 13 列 [HH:MM:SS.d] "),
			fInt(SSHPrefix+"inbound_port", 0, 0, 65535, false, false, "入站兼容端口", "兼容字段，共享入站网关下保持 0"),
		},
	}
}
