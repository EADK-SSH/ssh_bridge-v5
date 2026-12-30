/* SSH Bridge v5 配置中心（v5.8 模块化布局）
 * 功能模块分组导航 + 13 个功能选项卡；字段按逻辑分区卡片呈现；能用选择不用输入框；
 * 原始 JSON 默认遮罩敏感值；空态给出解释与新增入口；主题样式只使用 CSS 变量。
 */
(function () {
  "use strict";
  var SB = window.SB, S = SB.state, t = SB.t, el = SB.el;
  var clone = function (v) { return JSON.parse(JSON.stringify(v)); };
  var SECRET_MASK = "••••••••";
  var cfgTimers = [];
  var lastConfigTab = "overview";
  var lastInstance = { boards: "", ssh: "", relays: "" };

  function clearCfgTimers() {
    cfgTimers.forEach(function (id) { clearTimeout(id); clearInterval(id); });
    cfgTimers = [];
  }
  function addCfgTimer(id) { cfgTimers.push(id); return id; }
  function L(zh, en) { return S.ui.lang === "en" ? en : zh; }
  function pageHead(title, rightKids) {
    var r = el("div", { class: "page-head" }, [el("h1", { text: title }), el("span", { class: "spacer" })]);
    (rightKids || []).forEach(function (k) { r.appendChild(k); });
    return r;
  }
  function refreshBtn(fn) { return el("button", { class: "btn", text: t("refresh"), onclick: fn }); }
  function notice(text, kind) { return el("div", { class: "notice " + (kind || ""), text: text }); }
  function getVal(obj, path) { return SB.getPath(obj, path); }

  var DEFAULT_SECRET_PATTERNS = [
    "default.password", "web.token", "agent.token", "tunnel.token", "tunnel.dashboard_password",
    "boards.*.password", "boards.*.target_password", "ssh.*.target_password", "ssh.*.password"
  ];
  function secretPatternsFor(schema) {
    var out = DEFAULT_SECRET_PATTERNS.slice();
    if (schema && schema.groups) {
      schema.groups.forEach(function (g) {
        (g.fields || []).forEach(function (f) {
          if (f.sensitive && f.path && out.indexOf(f.path) < 0) out.push(f.path);
        });
      });
    }
    return out;
  }

  // ---------- 选项卡定义 ----------
  var CONFIG_TABS = [
    { id: "overview", labelKey: "cfg_tab_overview", desc: { zh: "服务运行状态、启停与关键目录", en: "Service status, quick enable/disable and key directories" } },
    { id: "default", labelKey: "cfg_tab_default", desc: { zh: "主机、目录、日志与串口默认参数", en: "Host, directories, logs and serial defaults" }, groups: ["default"] },
    { id: "boards", labelKey: "cfg_tab_boards", desc: { zh: "管理串口通道的设备、串口参数与登录凭据", en: "Manage serial device, port settings and credentials for each channel" }, groups: ["boards"], inst: "boards" },
    { id: "ssh", labelKey: "cfg_tab_ssh", desc: { zh: "管理 SSH Link 的目标地址、终端与日志设置", en: "Manage target, terminal and logging settings for each SSH Link" }, groups: ["ssh"], inst: "ssh" },
    { id: "relays", labelKey: "cfg_tab_relays", desc: { zh: "管理串口继电器板的端口、通道数与电平设置", en: "Manage serial relay port, channel count and polarity" }, groups: ["relays"], inst: "relays" },
    { id: "network", labelKey: "cfg_tab_network", desc: { zh: "配置板卡网段、Agent 网段、设备发现与 TCP 转发", en: "Configure board/agent networks, discovery and TCP forwarding" }, groups: ["board_net", "agent_net", "discovery", "tcp_forward"] },
    { id: "files", labelKey: "cfg_tab_files", desc: { zh: "TFTP、NFS 与 HTTP 共享目录服务配置", en: "Configure TFTP, NFS and HTTP shared folder services" }, groups: ["tftp", "nfs", "share"] },
    { id: "access", labelKey: "cfg_tab_access", desc: { zh: "Web 页面、Agent 接入与共享入站 SSH 设置", en: "Configure web page, Agent access and shared inbound SSH" }, groups: ["web", "agent", "inbound_ssh"] },
    { id: "tunnel", labelKey: "cfg_tab_tunnel", desc: { zh: "FRP Tunnel 服务端、映射与客户端设置", en: "Configure FRP tunnel server, mappings and client" }, groups: ["tunnel"] },
    { id: "ui", labelKey: "cfg_tab_ui", desc: { zh: "主题、语言、页面导航方式与快捷宏设置", en: "Theme, language, navigation behavior and quick macros" } },
    { id: "raw", labelKey: "cfg_tab_raw", desc: { zh: "完整 JSON 配置高级编辑；敏感值默认隐藏", en: "Advanced full JSON editor; secrets are hidden by default" } },
    { id: "feedback", labelKey: "cfg_tab_feedback", desc: { zh: "提交问题、建议或功能反馈", en: "Send a problem report, suggestion or feature request" } },
    { id: "update", labelKey: "cfg_tab_update", desc: { zh: "检查并安装新版本；升级不清除已保存配置", en: "Check for and install updates; saved config is preserved" } }
  ];
  // 功能模块分组：顶部导航按“系统与维护 / 通道管理 / 网络与服务”归类，13 个功能仍各占一个选项卡
  var CONFIG_GROUPS = [
    { id: "system", zh: "系统与维护", en: "System & maintenance", tabs: ["overview", "default", "ui", "raw", "feedback", "update"] },
    { id: "channels", zh: "通道管理", en: "Channels", tabs: ["boards", "ssh", "relays"] },
    { id: "services", zh: "网络与服务", en: "Network & services", tabs: ["network", "files", "access", "tunnel"] }
  ];
  function configTabLabel(tab) {
    var k = tab.labelKey, s = t(k);
    return (s && s !== k) ? s : tab.id;
  }
  function tabShortLabel(tab) {
    if (tab.id === "access") return "Web";
    if (tab.id === "raw") return "JSON";
    return configTabLabel(tab);
  }
  function tabDesc(tab) { return S.ui.lang === "en" ? tab.desc.en : tab.desc.zh; }

  // ---------- 字段分区规划 ----------
  function sec(zh, en, dzh, den, items, opts) {
    return { zh: zh, en: en, dzh: dzh, den: den, items: items, cols: opts && opts.cols };
  }
  var SECTION_PLANS = {
    default: [
      sec("基本信息与默认账号", "Basics & default account", "主机名称、HTTP 端口与默认登录账号", "Host name, HTTP port and default login account",
        ["alias", "http_port", "username", "password", "login_credentials"]),
      sec("默认串口参数", "Serial defaults", "新建串口通道时继承；单个通道可单独覆盖", "Inherited by new serial channels; each channel can override",
        ["serial_device", "baudrate", "databits", "parity", "stopbits", "flowcontrol", "dtr", "rts", "line_ending", "encoding", "auto_open"]),
      sec("目录、日志与行为", "Storage, logs & behavior", "工作目录、日志设置、设备发现与默认超时/心跳", "Working directory, logs, discovery and default timeouts",
        ["work_dir", "log_dir", "buffer_size", "log_enabled", "discoverable", "timestamp", "auto_discover_serial", "auto_follow_active", "connect_timeout", "keepalive"])
    ],
    boards: [
      sec("基本信息与账号", "Identity & accounts", "通道名称、启用状态与登录凭据", "Channel name, state and credentials",
        ["name", "enable", "discoverable", "username", "password", "target_username", "target_password"]),
      sec("串口与终端", "Serial & terminal", "串口设备、通信参数、行尾与自动打开", "Serial device, framing, line ending and auto-open",
        ["serial_device", "baudrate", "databits", "parity", "stopbits", "flowcontrol", "dtr", "rts", "line_ending", "encoding", "auto_open"]),
      sec("日志与旧版兼容", "Logs & legacy compatibility", "日志设置与兼容旧版本的按钮/动作字段；通常无需修改", "Log settings and legacy buttons/actions; usually no changes needed",
        ["timestamp", "buffer_size", "log_enabled", "log_dir", "port", "buttons", "actions", "relay_actions"])
    ],
    ssh: [
      sec("连接与登录", "Connection & login", "目标地址、出站凭据、独立入站密码与启用状态", "Target address, outbound credentials, per-link inbound password and state",
        ["name", "enable", "discoverable", "target_host", "target_port", "target_username", "target_password", "password"]),
      sec("终端、日志与兼容", "Terminal, logs & compatibility", "终端尺寸、超时/心跳、日志、快捷按钮与旧版兼容端口", "Terminal size, timeouts, logs, quick buttons and legacy port",
        ["term", "width", "height", "connect_timeout", "keepalive", "buffer_size", "log_enabled", "log_dir", "timestamp", "buttons", "inbound_port"])
    ],
    relays: [
      sec("继电器参数", "Relay settings", "串口设备、通道数、波特率与电平反相", "Serial device, channel count, baudrate and polarity",
        ["enable", "port", "windows_port", "linux_port", "relay_channels", "baudrate", "io_inverted", "post_write_delay_ms", "polarity_inverted"])
    ],
    network: [
      sec("板卡网段", "Board network", "板卡网卡所在网段与本机 IP", "Network containing boards and this host's IP",
        ["board_net.cidr", "board_net.host_ip"]),
      sec("Agent 网段", "Agent network", "Agent 设备所在网段与本机 IP", "Network containing Agent devices and host IP",
        ["agent_net.cidr", "agent_net.host_ip"]),
      sec("设备发现", "Device discovery", "局域网 UDP 设备发现广播", "LAN UDP discovery broadcast",
        ["discovery.enable", "discovery.port"]),
      sec("板网 TCP 转发", "Board TCP forwarding", "将本机端口转发到板卡；启用时至少配置一个网段", "Forward local ports to boards; configure at least one network when enabled",
        ["tcp_forward.enable", "tcp_forward.listen_ip", "tcp_forward.port_base", "tcp_forward.target_port", "tcp_forward.board_cidr", "tcp_forward.rules"])
    ],
    files: [
      sec("TFTP 文件服务", "TFTP file service", "UDP 文件传输、根目录与写入权限", "UDP file transfer, root directory and write permission",
        ["tftp.enable", "tftp.port", "tftp.root", "tftp.bind_ip", "tftp.allow_write", "tftp.create_board_dirs"]),
      sec("NFS 文件服务", "NFS file service", "内置 NFSv3 导出目录与属性", "Built-in NFSv3 export and attributes",
        ["nfs.enable", "nfs.root", "nfs.export_alias", "nfs.uid", "nfs.gid"]),
      sec("共享目录（HTTP）", "Shared folder (HTTP)", "浏览器文件浏览、下载与上传", "Browser file browsing, download and upload",
        ["share.enable", "share.port", "share.root"])
    ],
    access: [
      sec("Web 页面", "Web page", "页面访问、令牌保护与监听端口", "Page access, token protection and port",
        ["web.enable", "web.require_token", "web.token", "web.port"]),
      sec("Agent 接入", "Agent access", "保留给 Agent 的凭据、端口与「暂停 Agent」倒计时", "Credentials, port and Pause Agent countdown",
        ["agent.enable", "agent.port", "agent.token", "agent.pause_seconds"]),
      sec("共享入站 SSH 网关", "Shared inbound SSH", "单端口进入全部通道，用户名为通道名", "One port for all channels; username is the channel name",
        ["inbound_ssh.enable", "inbound_ssh.port"])
    ],
    tunnel: [
      sec("连接与认证", "Connection & authentication", "Tunnel 服务端地址、端口与令牌", "Tunnel server address, port and token",
        ["enable", "server_addr", "server_port", "token", "proxy_name"]),
      sec("管理面板", "Dashboard", "服务端管理面板端口与登录凭据", "Server dashboard port and credentials",
        ["dashboard_port", "dashboard_user", "dashboard_password"]),
      sec("本地与 HTTP 映射", "Local & HTTP mapping", "本地目标、HTTP 映射端口与远端端口", "Local target, HTTP mapping and remote port",
        ["local_host", "local_port", "http_port", "remote_port", "map_http"]),
      sec("入站 SSH 映射与客户端", "Inbound SSH & client", "入站 SSH 映射、远端端口与客户端路径", "Inbound SSH mapping, remote port and client path",
        ["map_inbound_ssh", "inbound_ssh_remote_port", "exe_path"])
    ]
  };

  // ---------- 字段文案（中文/英文/占位提示） ----------
  function F(zh, en, ph) { return { zh: zh, en: en, ph: ph || "" }; }
  var FIELD_META = {
    "default.alias": F("页面与发现中显示的主机名，可留空", "Host name shown in pages and discovery; optional", "例如：lab-pc"),
    "default.http_port": F("Web/HTTP 监听端口，修改后需重启", "Port for web and HTTP API; restart required", "18081"),
    "default.work_dir": F("相对路径的基准目录，留空用程序目录", "Base directory for relative paths; defaults to program directory", "./"),
    "default.log_dir": F("日志目录，留空用「工作目录/logs」", "Log directory; empty uses work_dir/logs", "logs"),
    "default.buffer_size": F("内存中每通道保留的最近日志量", "Recent log size kept per channel in memory", "1048576"),
    "default.log_enabled": F("默认把通道输出写入磁盘日志", "Write output to disk logs by default unless a channel overrides", ""),
    "default.username": F("登录探测的默认用户名；共享入站 SSH 的用户名固定填通道名", "Default username for login probing; shared inbound SSH username is always the channel name", "root"),
    "default.password": F("共享入站 SSH 全局密码；通道未设独立密码时继承，留空且通道也未设则免密", "Global password for shared inbound SSH; inherited when a channel has no own password; empty everywhere means passwordless", ""),
    "default.login_credentials": F("登录账号候选 JSON 数组，每项含 username 与 password，按顺序尝试", "Login candidates (JSON array) with username and password, tried in order", "[{\"username\":\"root\",\"password\":\"\"}]"),
    "default.auto_discover_serial": F("发现新串口时提示新增通道", "Prompt to add a channel when a new serial port appears", ""),
    "default.auto_follow_active": F("空闲时跟随有新输出的通道", "Switch to a channel with new output while idle", ""),
    "default.discoverable": F("默认参与设备发现与页面展示", "Channels are discoverable and shown by default unless overridden", ""),
    "default.serial_device": F("新建串口通道的默认设备", "Default device for new serial channels", ""),
    "default.baudrate": F("新建串口通道的默认波特率", "Default baudrate for new serial channels", ""),
    "default.databits": F("新建串口通道的默认数据位", "Default data bits for new serial channels", ""),
    "default.parity": F("新建串口通道的默认校验位", "Default parity for new serial channels", ""),
    "default.stopbits": F("新建串口通道的默认停止位", "Default stop bits for new serial channels", ""),
    "default.flowcontrol": F("新建串口通道的默认流控方式", "Default flow control for new serial channels", ""),
    "default.dtr": F("打开时默认拉高 DTR", "Raise DTR when opening a serial port", ""),
    "default.rts": F("打开时默认拉高 RTS", "Raise RTS when opening a serial port", ""),
    "default.line_ending": F("发送文本时默认追加的行尾", "Default line ending appended to text commands", ""),
    "default.encoding": F("日志与终端的字符编码", "Character encoding for logs and terminal display; raw writes are unchanged", ""),
    "default.auto_open": F("启动时自动打开通道", "Open the channel automatically on startup", ""),
    "default.timestamp": F("日志每行前显示时间戳", "Prefix log lines with a timestamp", ""),
    "default.connect_timeout": F("默认连接/打开超时（秒）", "Default connect/open timeout in seconds", "15"),
    "default.keepalive": F("心跳间隔（秒），0 关闭", "Default keepalive interval in seconds; 0 disables", "30"),

    "web.enable": F("启用 Web 页面与静态资源；HTTP API 仍可用", "Enable web pages and static assets; HTTP API stays active", ""),
    "web.require_token": F("除健康、版本与静态页外均需访问令牌", "Require a token for everything except health, version and static pages", ""),
    "web.token": F("访问令牌；开启「要求访问令牌」时必须填写", "Access token; required when token protection is on", ""),
    "web.port": F("Web 访问端口，与基础配置的 HTTP 端口同步；修改需重启", "Web port, kept in sync with basic HTTP port; restart required", "18081"),

    "agent.enable": F("启用 Agent 接入配置；当前版本不另起独立监听端口", "Enable Agent access config; no separate listener in this version", ""),
    "agent.port": F("为 Agent 预留的端口（仅保留，不监听）", "Reserved Agent port (not listening)", "18096"),
    "agent.token": F("Agent 凭据，保留供后续扩展", "Agent token reserved for future use", ""),
    "agent.pause_seconds": F("点击会话顶栏「暂停 Agent」后，Agent 写请求被拦截并在倒计时结束后自动恢复；再次点击重新计时（1–3600 秒，默认 10）", "After clicking Pause Agent in the session bar, agent write requests are blocked until the countdown ends; click again to restart (1–3600 s, default 10)", "10"),

    "inbound_ssh.enable": F("启用共享入站 SSH：一个端口进入全部通道，用户名填通道名", "Enable shared inbound SSH: one port for all channels; username is the channel name", ""),
    "inbound_ssh.port": F("共享入站 SSH 端口；修改需重启", "Shared inbound SSH port; restart required", "2222"),

    "tftp.enable": F("启用 TFTP 文件服务（UDP）", "Enable TFTP file service (UDP)", ""),
    "tftp.port": F("TFTP 监听端口，默认 69", "TFTP listen port, default 69", "69"),
    "tftp.root": F("TFTP 共享根目录，必须在工作目录内", "TFTP root directory, must be inside the working directory", "share"),
    "tftp.bind_ip": F("监听地址；留空表示全部地址或回退板卡网段 IP", "Bind address; empty means all addresses or the board-network IP", ""),
    "tftp.create_board_dirs": F("上传文件到未指定板卡目录时自动创建目录", "Create board directories automatically when uploading without one", ""),
    "tftp.allow_write": F("允许通过 TFTP 上传与写入；关闭后只读", "Allow uploads and writes over TFTP; read-only when off", ""),

    "nfs.enable": F("启用内置 NFSv3 文件服务", "Enable built-in NFSv3 file service", ""),
    "nfs.root": F("NFS 导出的根目录", "NFS export root directory", "share"),
    "nfs.export_alias": F("NFS 导出别名，以 / 开头，不含空格与 ..", "NFS export alias; starts with / and has no spaces or ..", "/share"),
    "nfs.uid": F("导出文件的默认 UID；Windows 上忽略", "Default UID for exported files; ignored on Windows", "0"),
    "nfs.gid": F("导出文件的默认 GID；Windows 上忽略", "Default GID for exported files; ignored on Windows", "0"),

    "board_net.cidr": F("板卡所在网段（如 192.168.0.0/24）；留空表示暂不配置", "Board network CIDR (e.g. 192.168.0.0/24); empty disables board network features", ""),
    "board_net.host_ip": F("本机在板卡网段的 IP；留空自动选择", "This host's IP on the board network; empty auto-selects", ""),
    "agent_net.cidr": F("Agent 设备所在网段；用于探测与状态展示", "Network containing Agent devices; used for probing and status", ""),
    "agent_net.host_ip": F("本机在 Agent 网段的 IP；留空自动选择（健康检查返回的 host_ip 取自此处）", "This host's IP on the Agent network; empty auto-selects (used in health host_ip)", ""),
    "discovery.enable": F("启用局域网 UDP 设备发现广播", "Enable LAN UDP device discovery broadcast", ""),
    "discovery.port": F("发现广播端口（UDP），默认 18071", "Discovery broadcast port (UDP), default 18071", "18071"),
    "tcp_forward.enable": F("启用板网 TCP 端口转发；至少配置一个网段", "Enable board-network TCP forwarding; at least one network is required", ""),
    "tcp_forward.listen_ip": F("本机监听地址；0.0.0.0 表示全部网卡", "Local listen address; 0.0.0.0 means all interfaces", ""),
    "tcp_forward.port_base": F("每条转发规则占用 256 个端口的起始端口", "Start port; each rule uses 256 consecutive ports", "22000"),
    "tcp_forward.target_port": F("转发到板卡的目标端口，默认 SSH 22", "Target port on the board, default SSH 22", "22"),
    "tcp_forward.rules": F("额外转发规则（JSON 数组，最多 8 条）；可覆盖网段、目标端口、基端口与监听地址", "Extra rules (JSON array, max 8) overriding CIDR, target port, base port and listen IP", "[]"),
    "tcp_forward.board_cidr": F("主转发规则的板卡网段；留空沿用「板卡网段」", "Board CIDR for the main rule; empty uses Board network", ""),

    "tunnel.enable": F("仅保存配置，不自动启动", "Saves config only; start it manually", ""),
    "tunnel.server_addr": F("Tunnel 服务端地址（IP 或域名）", "Tunnel server address (IP or domain)", "sshbridge.online"),
    "tunnel.server_port": F("Tunnel 服务端端口", "Tunnel server port", "7321"),
    "tunnel.token": F("Tunnel 服务端认证令牌", "Tunnel server authentication token", ""),
    "tunnel.dashboard_port": F("服务端管理面板端口", "Server dashboard port", "7322"),
    "tunnel.dashboard_user": F("管理面板用户名", "Dashboard username", "admin"),
    "tunnel.dashboard_password": F("管理面板密码", "Dashboard password", ""),
    "tunnel.local_host": F("本地监听地址，默认 127.0.0.1", "Local listen address, default 127.0.0.1", "127.0.0.1"),
    "tunnel.local_port": F("本地转发目标端口；0 表示自动使用 HTTP 端口", "Local target port; 0 uses the HTTP port automatically", "0"),
    "tunnel.http_port": F("本地 HTTP 映射端口；0 表示默认 18087", "Local HTTP mapping port; 0 uses default 18087", "18087"),
    "tunnel.remote_port": F("服务端映射的 HTTP 端口；0 表示自动分配", "Remote HTTP port on the server; 0 means automatic", "0"),
    "tunnel.map_http": F("通过 Tunnel 暴露 Web 页面（HTTP）", "Expose the web page over the tunnel (HTTP)", ""),
    "tunnel.map_inbound_ssh": F("通过 Tunnel 暴露共享入站 SSH", "Expose shared inbound SSH over the tunnel", ""),
    "tunnel.inbound_ssh_remote_port": F("入站 SSH 远端端口；0 自动分配，手动指定需在 28000–28999 内", "Remote port for inbound SSH; 0 is automatic, manual values must be 28000–28999", "0"),
    "tunnel.proxy_name": F("服务端代理名称；可留空", "Proxy name on the server; optional", ""),
    "tunnel.exe_path": F("自定义 Tunnel 客户端路径；留空使用内置实现", "Custom tunnel client path; empty uses built-in implementation", ""),

    "share.enable": F("启用浏览器共享目录服务", "Enable the browser shared-folder service", ""),
    "share.port": F("共享目录页面端口，默认 18082", "Shared-folder page port, default 18082", "18082"),
    "share.root": F("共享文件根目录", "Shared folder root directory", "share"),

    "relays.enable": F("是否启用该继电器", "Enable this relay", ""),
    "relays.port": F("通用串口名/路径（Windows 如 COM3）", "Generic serial port/path (Windows e.g. COM3)", ""),
    "relays.windows_port": F("Windows 串口名（兼容 v4，非空时优先）", "Windows serial port (v4 compatibility, takes precedence when set)", ""),
    "relays.linux_port": F("Linux 串口路径；留空回退上一项", "Linux serial path; empty falls back to the port name", ""),
    "relays.relay_channels": F("继电器板通道数量（1–16）", "Number of relay channels (1–16)", "1"),
    "relays.baudrate": F("继电器板波特率，常见 9600", "Relay board baudrate, usually 9600", "9600"),
    "relays.io_inverted": F("反转控制电平（低电平触发时开启）", "Invert control level (enable for active-low relays)", ""),
    "relays.post_write_delay_ms": F("写入后等待毫秒数（0–60000）", "Delay after writing a relay command in ms (0–60000)", "100"),
    "relays.polarity_inverted": F("兼容项；通常与「IO 反相」一致", "Legacy polarity inversion; usually matches IO inverted", ""),

    "boards.name": F("与串口/SSH 名称间必须唯一", "Channel name; unique across serial and SSH channels", ""),
    "boards.enable": F("停用后关闭通道，配置保留", "Close the channel when disabled without deleting config", ""),
    "boards.discoverable": F("在发现与页面列表中显示", "Show in discovery and page lists", ""),
    "boards.serial_device": F("本机串口，可选检测端口或手输", "Local serial device; choose a detected port or enter manually", ""),
    "boards.baudrate": F("与板端终端一致的速率", "Baudrate matching the board serial console", ""),
    "boards.databits": F("数据位，通常为 8", "Data bits, usually 8", ""),
    "boards.parity": F("校验位，通常为无校验", "Parity, usually none", ""),
    "boards.stopbits": F("停止位，通常为 1", "Stop bits, usually 1", ""),
    "boards.flowcontrol": F("流控，通常关闭", "Hardware/software flow control, usually none", ""),
    "boards.dtr": F("打开时拉高 DTR（可复位/唤醒）", "Raise DTR on open; some boards use it for reset or wake", ""),
    "boards.rts": F("打开时拉高 RTS", "Raise RTS on open", ""),
    "boards.line_ending": F("发送文本时追加的行尾符", "Line ending appended to text commands", ""),
    "boards.encoding": F("日志与终端的字符编码", "Text encoding for logs and terminal display", ""),
    "boards.auto_open": F("启动时自动打开该串口", "Open this serial port automatically on startup", ""),
    "boards.username": F("仅在板端用户名为空时作为登录候选；共享入站 SSH 用户名固定为通道名", "Used as login candidate only when target_username is empty; shared inbound SSH username is the channel name", ""),
    "boards.password": F("该板独享的入站 SSH 密码；留空继承默认密码，默认也为空则免密", "Per-board inbound SSH password; empty inherits the default password, and both empty means passwordless", ""),
    "boards.target_username": F("自动登录/探测时的板端用户名", "Board-side username used for auto login and probing", ""),
    "boards.target_password": F("自动登录/探测时的板端密码", "Board-side password used for auto login and probing", ""),
    "boards.buffer_size": F("内存中保留的最近日志量", "Recent log size kept for this channel in memory", "1048576"),
    "boards.log_enabled": F("把输出写入磁盘日志", "Write this channel's output to disk logs", ""),
    "boards.log_dir": F("留空继承基础配置", "Log directory for this channel; inherits basic config", "logs"),
    "boards.timestamp": F("日志每行前加时间戳", "Prefix log lines with a timestamp", ""),
    "boards.buttons": F("页面自定义快捷按钮 JSON", "Custom quick buttons on the channel page (JSON array)", "[]"),
    "boards.actions": F("仅兼容保留，通常不改", "Legacy action configuration kept for compatibility", "[]"),
    "boards.relay_actions": F("仅兼容保留，通常不改", "Legacy relay action configuration kept for compatibility", "[]"),
    "boards.port": F("旧版兼容端口，不使用", "Legacy compatibility port, unused by current logic", "2201"),

    "ssh.name": F("与串口/SSH 名称间必须唯一", "Link name; unique across serial and SSH channels", ""),
    "ssh.enable": F("停用后断开，配置保留", "Disconnect and disable this SSH Link without deleting config", ""),
    "ssh.discoverable": F("在发现与页面列表中显示", "Show in discovery and page lists", ""),
    "ssh.target_host": F("远端 SSH 地址（IP/域名）", "Remote SSH server address (IP or domain)", "172.16.22.8"),
    "ssh.target_port": F("远端 SSH 端口，通常 22", "Remote SSH port, usually 22", "22"),
    "ssh.target_username": F("远端登录用户名", "Remote login username", "root"),
    "ssh.target_password": F("登录远端 SSH 的密码；不影响入站 SSH 认证", "Password for outbound SSH login; does not affect inbound SSH authentication", ""),
    "ssh.password": F("该 Link 通道独享的入站 SSH 密码；留空继承默认密码，默认也为空则免密", "Per-link inbound SSH password; empty inherits the default password, and both empty means passwordless", ""),
    "ssh.term": F("TERM 环境变量，通常 xterm", "Remote terminal type (TERM), usually xterm", "xterm"),
    "ssh.width": F("终端列数（20–500）", "Remote PTY columns (20–500), default 80", "80"),
    "ssh.height": F("终端行数（5–300）", "Remote PTY rows (5–300), default 24", "24"),
    "ssh.connect_timeout": F("建立连接超时（秒）", "SSH connect timeout in seconds", "15"),
    "ssh.keepalive": F("心跳间隔（秒），0 关闭", "Keepalive interval in seconds; 0 disables", "30"),
    "ssh.buttons": F("会话页快捷按钮 JSON", "Custom quick buttons on the session page (JSON array)", "[]"),
    "ssh.buffer_size": F("内存中保留的最近日志量", "Recent log size kept for this session in memory", "1048576"),
    "ssh.log_enabled": F("把输出写入磁盘日志", "Write this session's output to disk logs", ""),
    "ssh.log_dir": F("留空继承基础配置", "Log directory for this Link; inherits basic config", "logs"),
    "ssh.timestamp": F("日志每行前加时间戳", "Prefix log lines with a timestamp", ""),
    "ssh.inbound_port": F("兼容字段，保持 0 即可", "Compatibility field for shared inbound SSH; keep 0", "0")
  };

  var LABEL_OVERRIDES = {
    "default.alias": { zh: "主机别名", en: "Host alias" },
    "default.http_port": { zh: "HTTP 服务端口", en: "HTTP service port" },
    "default.buffer_size": { zh: "日志环大小", en: "Log ring size" },
    "default.username": { zh: "默认用户名", en: "Default username" },
    "default.password": { zh: "默认密码", en: "Default password" },
    "default.login_credentials": { zh: "登录账号候选表", en: "Login candidates" },
    "default.discoverable": { zh: "默认可发现", en: "Default discoverable" },
    "default.serial_device": { zh: "默认串口设备", en: "Default serial device" },
    "default.baudrate": { zh: "默认波特率", en: "Default baudrate" },
    "default.databits": { zh: "默认数据位", en: "Default data bits" },
    "default.parity": { zh: "默认校验位", en: "Default parity" },
    "default.stopbits": { zh: "默认停止位", en: "Default stop bits" },
    "default.flowcontrol": { zh: "默认流控", en: "Default flow control" },
    "default.dtr": { zh: "默认 DTR", en: "Default DTR" },
    "default.rts": { zh: "默认 RTS", en: "Default RTS" },
    "default.line_ending": { zh: "默认行尾", en: "Default line ending" },
    "default.encoding": { zh: "默认编码", en: "Default encoding" },
    "default.auto_open": { zh: "默认自动打开", en: "Default auto-open" },
    "default.timestamp": { zh: "默认时间戳", en: "Default timestamp" },
    "default.connect_timeout": { zh: "默认连接超时", en: "Default connect timeout" },
    "default.keepalive": { zh: "默认心跳", en: "Default keepalive" },
    "web.port": { zh: "Web 端口", en: "Web port" },
    "agent.port": { zh: "Agent 保留端口", en: "Agent reserved port" },
    "agent.pause_seconds": { zh: "暂停 Agent 倒计时（秒）", en: "Pause Agent countdown (seconds)" },
    "relays.port": { zh: "通用串口名（Windows 如 COM3）", en: "Generic serial port (Windows e.g. COM3)" },
    "relays.windows_port": { zh: "Windows 串口名（兼容 v4）", en: "Windows serial port (v4 compatibility)" },
    "relays.linux_port": { zh: "Linux 串口路径", en: "Linux serial path" },
    "relays.relay_channels": { zh: "继电器通道数", en: "Relay channels" },
    "relays.baudrate": { zh: "波特率", en: "Baudrate" },
    "relays.post_write_delay_ms": { zh: "写入后延时（毫秒）", en: "Post-write delay (ms)" },
    "tcp_forward.rules": { zh: "扩展转发规则（JSON）", en: "Extra forwarding rules (JSON)" },
    "tcp_forward.board_cidr": { zh: "主规则板卡网段", en: "Main rule board network" },
    "tunnel.dashboard_port": { zh: "面板端口", en: "Dashboard port" },
    "tunnel.dashboard_user": { zh: "面板用户名", en: "Dashboard user" },
    "tunnel.dashboard_password": { zh: "面板密码", en: "Dashboard password" },
    "tunnel.map_http": { zh: "映射 HTTP 页面", en: "Map HTTP page" },
    "tunnel.map_inbound_ssh": { zh: "映射入站 SSH", en: "Map inbound SSH" },
    "boards.name": { zh: "通道名称", en: "Channel name" },
    "boards.discoverable": { zh: "可发现", en: "Discoverable" },
    "boards.serial_device": { zh: "串口设备", en: "Serial device" },
    "boards.buffer_size": { zh: "日志环大小", en: "Log ring size" },
    "boards.username": { zh: "兼容用户名", en: "Compat username" },
    "boards.password": { zh: "入站密码", en: "Inbound password" },
    "boards.target_username": { zh: "板端用户名", en: "Board username" },
    "boards.target_password": { zh: "板端密码", en: "Board password" },
    "boards.buttons": { zh: "快捷按钮（JSON）", en: "Quick buttons (JSON)" },
    "boards.actions": { zh: "旧版动作（JSON）", en: "Legacy actions (JSON)" },
    "boards.relay_actions": { zh: "旧版继电器动作（JSON）", en: "Legacy relay actions (JSON)" },
    "boards.port": { zh: "兼容端口", en: "Compat port" },
    "ssh.name": { zh: "Link 名称", en: "Link name" },
    "ssh.target_password": { zh: "目标密码", en: "Target password" },
    "ssh.password": { zh: "入站密码", en: "Inbound password" },
    "ssh.width": { zh: "终端列数", en: "Terminal columns" },
    "ssh.height": { zh: "终端行数", en: "Terminal rows" },
    "ssh.buttons": { zh: "快捷按钮（JSON）", en: "Quick buttons (JSON)" },
    "ssh.inbound_port": { zh: "入站兼容端口", en: "Inbound compat port" }
  };

  var SCHEMA_FIELD_EN = {
    alias: "Host alias", http_port: "HTTP port", work_dir: "Work dir", log_dir: "Log root",
    buffer_size: "Log ring size", log_enabled: "Disk log", username: "Username", password: "Password",
    login_credentials: "Login candidates", auto_discover_serial: "Auto-discover serial", auto_follow_active: "Auto-follow active",
    discoverable: "Discoverable", serial_device: "Serial device", baudrate: "Baudrate", databits: "Data bits",
    parity: "Parity", stopbits: "Stop bits", flowcontrol: "Flow control", dtr: "DTR", rts: "RTS",
    line_ending: "Line ending", encoding: "Encoding", auto_open: "Auto open", timestamp: "Timestamp",
    connect_timeout: "Connect timeout", keepalive: "Keepalive", enable: "Enable", require_token: "Require token",
    token: "Token", port: "Port", root: "Root", bind_ip: "Bind IP", create_board_dirs: "Create board dirs",
    allow_write: "Allow write", export_alias: "Export alias", uid: "UID", gid: "GID", cidr: "CIDR",
    host_ip: "Host IP", listen_ip: "Listen IP", port_base: "Port base", target_port: "Target port",
    rules: "Rules", board_cidr: "Board CIDR", server_addr: "Server address", server_port: "Server port",
    dashboard_port: "Dashboard port", dashboard_user: "Dashboard user", dashboard_password: "Dashboard password",
    local_host: "Local host", local_port: "Local port", remote_port: "Remote HTTP port", map_http: "Map HTTP",
    map_inbound_ssh: "Map inbound SSH", inbound_ssh_remote_port: "Inbound SSH remote port", proxy_name: "Proxy name",
    exe_path: "Tunnel client path", relay_channels: "Relay channels", io_inverted: "IO inverted",
    post_write_delay_ms: "Post-write delay", polarity_inverted: "Polarity inverted", name: "Name",
    target_host: "Target host", target_username: "Target username", target_password: "Target password", password: "Inbound password",
    term: "Terminal type", width: "PTY width", height: "PTY height", buttons: "Buttons", actions: "Legacy actions",
    relay_actions: "Legacy relay actions", inbound_port: "Inbound compat port", linux_port: "Linux serial path",
    windows_port: "Windows serial port", pause_seconds: "Pause Agent countdown"
  };
  function fieldLabel(g, suffix, f) {
    var key = g + "." + suffix, ov = LABEL_OVERRIDES[key];
    if (ov) return S.ui.lang === "en" ? ov.en : ov.zh;
    if (S.ui.lang !== "en") return f.label || suffix;
    var base = SCHEMA_FIELD_EN[suffix] || suffix;
    if (g === "default" && suffix !== "alias" && suffix !== "http_port" && suffix !== "work_dir" && suffix !== "log_dir" && suffix !== "log_enabled" && suffix !== "login_credentials" && suffix !== "auto_discover_serial" && suffix !== "auto_follow_active") return "Default " + base.toLowerCase();
    return base;
  }
  function fieldHelp(g, suffix, f) {
    var m = FIELD_META[g + "." + suffix];
    if (m) return S.ui.lang === "en" ? m.en : m.zh;
    if (S.ui.lang === "en") {
      var bits = [];
      if (f.default !== undefined && f.default !== null && f.default !== "") bits.push("default " + (typeof f.default === "string" ? f.default : JSON.stringify(f.default)));
      if (f.min != null || f.max != null) bits.push("range " + (f.min != null ? f.min : "") + "–" + (f.max != null ? f.max : ""));
      return bits.join(" · ");
    }
    return f.help || "";
  }
  function fieldPlaceholder(g, suffix) {
    var m = FIELD_META[g + "." + suffix];
    return m ? (m.ph || "") : "";
  }
  function fieldSuffixOf(g, f) {
    var p = f.path || "";
    if (p.indexOf(g.group + ".*.") === 0) return p.slice(g.group.length + 3);
    if (p.indexOf(g.group + ".") === 0) return p.slice(g.group.length + 1);
    return p;
  }
  function schemaGroupOfData(schema, id) {
    var list = (schema && schema.groups) || [];
    for (var i = 0; i < list.length; i++) if (list[i].group === id) return list[i];
    return { group: id, label: id, fields: [] };
  }

  // ---------- 控件构造 ----------
  function makeSwitch(checked) {
    var inp = el("input", { type: "checkbox" });
    inp.checked = !!checked;
    var lab = el("label", { class: "cfg-switch" }, [inp, el("span", { class: "cfg-switch-track", "aria-hidden": "true" })]);
    return { label: lab, input: inp };
  }
  function ipInterfaces(ipData) {
    var arr = (ipData && Array.isArray(ipData.interfaces)) ? ipData.interfaces.filter(function (x) { return x && x.ip && !x.is_loopback; }) : [];
    var up = arr.filter(function (x) { return x.is_up !== false; });
    var list = up.length ? up : arr;
    var seen = {};
    return list.filter(function (x) {
      var ip = String(x.ip);
      if (seen[ip]) return false;
      seen[ip] = true;
      return true;
    });
  }
  function cidrFromIp(ip) {
    var m = /^(\d{1,3}\.\d{1,3}\.\d{1,3})\.\d{1,3}$/.exec(String(ip || ""));
    return m ? m[1] + ".0/24" : "";
  }
  function ifaceLabel(it) {
    var ip = String(it.ip || "");
    return it.interface ? (ip + " · " + it.interface) : ip;
  }
  function makeIpCombo(cur, actualPath, ipData) {
    var curStr = cur == null ? "" : String(cur);
    var isListen = /\.listen_ip$/.test(actualPath);
    var isBind = /\.bind_ip$/.test(actualPath);
    var isLocal = /\.local_host$/.test(actualPath);
    var blankLabel = isListen ? t("cfg_all_addresses_zero")
      : (isBind ? t("cfg_all_addresses")
        : (/\.agent_net\.host_ip$/.test(actualPath) ? t("cfg_auto_select_agent") : t("cfg_auto_select")));
    var blankVal = (isListen && curStr === "0.0.0.0") ? "0.0.0.0" : "";
    var opts = isLocal ? [
      { value: "127.0.0.1", label: "127.0.0.1 · " + L("仅本机", "Loopback only") },
      { value: "0.0.0.0", label: "0.0.0.0 · " + L("所有网卡", "All interfaces") }
    ] : [{ value: blankVal, label: blankLabel }];
    ipInterfaces(ipData).forEach(function (it) {
      if (!opts.some(function (o) { return o.value === String(it.ip); })) opts.push({ value: String(it.ip), label: ifaceLabel(it) });
    });
    if (curStr && !opts.some(function (o) { return o.value === curStr; })) opts.push({ value: curStr, label: curStr + " · " + t("current_value_tag") });
    var pick = curStr || (isLocal ? "127.0.0.1" : "");
    return SB.comboSelect(pick, opts, { customLabel: t("cfg_manual_input"), placeholder: isLocal ? "127.0.0.1" : (isBind || isListen ? "0.0.0.0" : "192.168.0.10") });
  }
  function makeCidrCombo(cur, actualPath, ipData) {
    var curStr = cur == null ? "" : String(cur);
    var blankLabel = /\.board_cidr$/.test(actualPath) ? t("cfg_blank_cidr_fallback") : t("cfg_blank_cidr");
    var opts = [{ value: "", label: blankLabel }];
    var seen = {};
    ipInterfaces(ipData).forEach(function (it) {
      var c = cidrFromIp(it.ip);
      if (!c || seen[c]) return;
      seen[c] = true;
      opts.push({ value: c, label: c + " · " + ifaceLabel(it) });
    });
    if (curStr && !opts.some(function (o) { return o.value === curStr; })) opts.push({ value: curStr, label: curStr + " · " + t("current_value_tag") });
    return SB.comboSelect(curStr, opts, { customLabel: t("cfg_manual_cidr"), placeholder: "192.168.0.0/24" });
  }
  function makeSizeCombo(cur) {
    var presets = [65536, 262144, 1048576, 4194304, 16777216, 67108864];
    var labels = ["64 KiB", "256 KiB", "1 MiB", "4 MiB", "16 MiB", "64 MiB"];
    var opts = presets.map(function (v, i) { return { value: String(v), label: labels[i] + " (" + v + ")" }; });
    return SB.comboSelect(cur == null ? "1048576" : String(cur), opts, {
      numeric: true, min: 65536, max: 1073741824, step: 1,
      customLabel: L("自定义大小（字节）", "Custom size (bytes)"), placeholder: "1048576"
    });
  }
  function makeTermCombo(cur) {
    var opts = ["xterm", "xterm-256color", "screen", "vt100", "dumb"].map(function (v) { return { value: v, label: v }; });
    return SB.comboSelect(cur == null ? "xterm" : String(cur), opts, {
      customLabel: L("自定义终端类型", "Custom terminal type"), placeholder: "xterm"
    });
  }
  var controlSeq = 0;
  function makeFieldControl(f, actualPath, cur, metaPh) {
    var typ = String(f.type || "str").toLowerCase();
    var dv = cur !== undefined ? cur : f.default;
    var ctx = { kind: "str", inp: null, orig: cur, sensitive: !!f.sensitive, def: dv, complex: false };
    var control = null;
    var suffix = String(actualPath || "").split(".").pop();
    if (f._readonly) {
      ctx.kind = "ro";
      control = el("div", { class: "code-preview", text: String(dv != null ? dv : "—") });
    } else if (typ === "bool" || typ === "boolean") {
      ctx.kind = "bool";
      var sw = makeSwitch(!!dv);
      ctx.inp = sw.input;
      control = sw.label;
    } else if (Array.isArray(f.enum) && f.enum.length) {
      control = SB.select(dv != null ? String(dv) : (f.enum[0] != null ? String(f.enum[0]) : ""), f.enum.map(function (v) {
        return { value: String(v), label: SB.enumLabel(suffix, String(v)) };
      }));
      ctx.inp = control;
    } else if (suffix === "baudrate") {
      ctx.kind = "num";
      control = SB.baudSelect(dv != null ? dv : 115200);
      ctx.inp = control;
    } else if (suffix === "databits") {
      ctx.kind = "num";
      control = SB.intSelect(dv != null ? dv : 8, 5, 8, function (n) { return t("bits_n", { n: n }); });
      ctx.inp = control;
    } else if (suffix === "relay_channels") {
      ctx.kind = "num";
      control = SB.intSelect(dv != null ? dv : 1, 1, 16);
      ctx.inp = control;
    } else if (suffix === "buffer_size" && typ === "int") {
      ctx.kind = "num";
      control = makeSizeCombo(dv);
      ctx.inp = control;
    } else if (/(^|\.)(cidr|board_cidr)$/.test(actualPath) && typ === "str") {
      control = makeCidrCombo(dv, actualPath, ipDataGlobal);
      ctx.inp = control;
    } else if (/(^|\.)(host_ip|bind_ip|listen_ip|local_host)$/.test(actualPath) && typ === "str") {
      control = makeIpCombo(dv, actualPath, ipDataGlobal);
      ctx.inp = control;
    } else if (/\.serial_device$/.test(actualPath) || /^relays\.[^.]+\.(port|linux_port|windows_port)$/.test(actualPath)) {
      control = SB.serialPortSelect(dv != null ? String(dv) : "", {
        optional: /^relays\./.test(actualPath),
        blankLabel: /(^|\.)(linux_port|windows_port)$/.test(actualPath) ? t("port_fallback") : t("port_optional")
      });
      ctx.inp = control;
    } else if (suffix === "term" && typ === "str") {
      control = makeTermCombo(dv);
      ctx.inp = control;
    } else if (typ === "int" || typ === "integer" || typ === "number" || typ === "float" || typ === "double") {
      ctx.kind = "num";
      var attrs = {};
      if (f.min != null) attrs.min = String(f.min);
      if (f.max != null) attrs.max = String(f.max);
      control = SB.input(dv != null ? dv : "", {
        type: "number",
        step: (typ === "float" || typ === "double") ? "any" : "1",
        placeholder: metaPh || "",
        attrs: attrs
      });
      ctx.inp = control;
    } else if (typ === "str" || typ === "string" || typ === "path" || typ === "secret" || typ === "password") {
      ctx.inp = SB.input(dv != null ? String(dv) : "", {
        type: ctx.sensitive ? "password" : "text",
        placeholder: ctx.sensitive ? t("cfg_secret_empty") : (metaPh || "")
      });
      if (ctx.sensitive) {
        var inner = ctx.inp;
        var eye = el("button", {
          class: "btn small", type: "button", text: t("show"),
          onclick: function () {
            var show = inner.type === "password";
            inner.type = show ? "text" : "password";
            eye.textContent = show ? t("hide") : t("show");
          }
        });
        control = el("div", { class: "inline-control" }, [inner, eye]);
      } else control = ctx.inp;
    } else {
      ctx.kind = "json";
      ctx.complex = true;
      var txt = (dv === undefined || dv === null) ? "" : JSON.stringify(dv, null, 2);
      ctx.inp = SB.textarea(txt, { rows: txt && txt.length > 90 ? 3 : 2, class: "mono json-field", attrs: { placeholder: metaPh || "[]" } });
      control = ctx.inp;
    }
    return { control: control, ctx: ctx };
  }
  var ipDataGlobal = null;

  function makeFieldElement(f, made, label, help, actualPath) {
    if (made.ctx.kind === "bool") {
      if (made.ctx.inp) made.ctx.inp.setAttribute("aria-label", label);
      var lwrap = el("div", { class: "cfg-label-row" }, [el("span", { class: "cfg-label", text: label })]);
      if (f.restart) lwrap.appendChild(el("span", { class: "cfg-tag warn", text: t("cfg_restart_need"), title: t("cfg_field_restart_tip") }));
      var left = el("div", { class: "cfg-bool-text" }, [lwrap, help ? el("div", { class: "field-help", text: help }) : null]);
      return el("div", { class: "field cfg-field cfg-bool", "data-field": actualPath }, [left, made.control, el("div", { class: "field-err" })]);
    }
    var ctrl = made.control;
    var inp = (ctrl && ctrl.matches && ctrl.matches("input,select,textarea")) ? ctrl
      : (ctrl && ctrl.querySelector ? ctrl.querySelector("input:not([type=checkbox]),select,textarea") : null);
    if (inp && !inp.id) inp.id = "cfg-f-" + (++controlSeq);
    var labEl = el("label", { class: "cfg-label", text: label });
    if (inp && inp.id) labEl.setAttribute("for", inp.id);
    var labRow = el("div", { class: "cfg-label-row" }, [labEl]);
    if (f.restart) labRow.appendChild(el("span", { class: "cfg-tag warn", text: t("cfg_restart_need"), title: t("cfg_field_restart_tip") }));
    var wrap = el("div", { class: "field cfg-field", "data-field": actualPath }, [
      labRow, ctrl, help ? el("div", { class: "field-help", text: help }) : null, el("div", { class: "field-err" })
    ]);
    if (made.ctx.complex) wrap.classList.add("wide");
    return wrap;
  }

  function readInputValue(it) {
    if (it.kind === "bool") return it.inp.checked;
    if (it.kind === "num") {
      var raw = SB.controlValue(it.inp);
      if (raw === "") return { skip: true };
      var n = Number(raw);
      if (isNaN(n)) return { error: t("invalid_number") || "invalid number" };
      return n;
    }
    if (it.kind === "json") {
      var rawJ = String(SB.controlValue(it.inp) || "").trim();
      if (rawJ === "") return it.def !== undefined ? clone(it.def) : null;
      try { return JSON.parse(rawJ); } catch (e) { return { error: t("json_syntax_error", { err: e.message }) }; }
    }
    return SB.controlValue(it.inp);
  }
  function markFieldError(container, fieldEl, msg) {
    if (fieldEl) {
      fieldEl.classList.add("has-error");
      var err = fieldEl.querySelector(".field-err");
      if (err) err.textContent = msg;
      var inp = fieldEl.querySelector("input,select,textarea");
      if (inp) { try { inp.focus(); } catch (e) {} }
      if (fieldEl.scrollIntoView) { try { fieldEl.scrollIntoView({ block: "center" }); } catch (e2) {} }
    }
    var top = container && container.querySelector(".form-msg");
    if (top) { top.textContent = msg; top.style.display = "block"; }
  }

  // ---------- 页面渲染 ----------
  function setTools(tab, nodes) {
    SB.clear(tab._tools);
    (nodes || []).forEach(function (n) { if (n) tab._tools.appendChild(n); });
  }
  function setFooter(tab, nodes) {
    SB.clear(tab._footer);
    if (!nodes || !nodes.length) { tab._footer.classList.add("hidden"); return; }
    tab._footer.classList.remove("hidden");
    nodes.forEach(function (n) { if (n) tab._footer.appendChild(n); });
  }
  function renderConfig(root, initialTab) {
    clearCfgTimers();
    if (SB.Pages && SB.Pages.clearPageTimers) { try { SB.Pages.clearPageTimers(); } catch (e) {} }
    SB.clear(root);
    var tabsById = {};
    CONFIG_TABS.forEach(function (tab) { tabsById[tab.id] = tab; });
    var tabs = [];
    CONFIG_GROUPS.forEach(function (group) {
      group.tabs.forEach(function (id) { if (tabsById[id] && tabs.indexOf(id) < 0) tabs.push(id); });
    });
    // 兜底：后续新增但尚未加入分组的功能仍显示在“其他模块”，避免入口丢失
    var ungrouped = CONFIG_TABS.filter(function (tab) { return tabs.indexOf(tab.id) < 0; });
    if (ungrouped.length) {
      var otherGroup = null;
      for (var gi = 0; gi < CONFIG_GROUPS.length; gi++) if (CONFIG_GROUPS[gi].id === "other") otherGroup = CONFIG_GROUPS[gi];
      if (!otherGroup) { otherGroup = { id: "other", zh: "其他模块", en: "Other", tabs: [] }; CONFIG_GROUPS.push(otherGroup); }
      ungrouped.forEach(function (tab) {
        if (otherGroup.tabs.indexOf(tab.id) < 0) otherGroup.tabs.push(tab.id);
        if (tabs.indexOf(tab.id) < 0) tabs.push(tab.id);
      });
    }
    var activeTab = (initialTab && tabs.indexOf(initialTab) >= 0) ? initialTab : (tabs.indexOf(lastConfigTab) >= 0 ? lastConfigTab : "overview");
    var pageHeadEl = el("div", { class: "page-head cfg-page-head" }, [
      el("div", { class: "cfg-page-heading" }, [
        el("h1", { text: t("nav_config") }),
        el("span", { class: "cfg-page-sub", text: L("按功能模块分类配置 · 修改后点击底部保存", "Configure by functional module · Save changes at the bottom") })
      ]),
      el("span", { class: "spacer" }),
      refreshBtn(function () { renderConfig(root, activeTab); })
    ]);
    root.appendChild(pageHeadEl);
    var schema = null, baseSnap = null, schemaErr = null;
    var tabBar = el("div", { class: "cfg-tabbar", role: "tablist", "aria-label": t("nav_config") });
    var panes = el("div", { class: "config-panes" });
    root.appendChild(el("div", { class: "config-shell" }, [tabBar, panes]));
    var tabBtns = {}, paneEls = {}, inits = {};

    CONFIG_GROUPS.forEach(function (group) {
      var items = el("div", { class: "cfg-nav-items" });
      group.tabs.forEach(function (id) {
        var tab = tabsById[id];
        if (!tab) return;
        var btn = el("button", {
          class: "cfg-tab-btn", type: "button", role: "tab", id: "cfg-tab-" + tab.id,
          "aria-controls": "cfg-pane-" + tab.id, "aria-selected": "false", "aria-label": configTabLabel(tab), title: tabDesc(tab)
        }, [el("span", { class: "cfg-tab-label", text: tabShortLabel(tab) })]);
        btn.addEventListener("click", function () { showTab(tab.id); });
        items.appendChild(btn); tabBtns[tab.id] = btn;
      });
      if (!items.childNodes.length) return;
      tabBar.appendChild(el("div", { class: "cfg-nav-group", "data-group": group.id }, [
        el("span", { class: "cfg-nav-group-label", text: S.ui.lang === "en" ? group.en : group.zh }),
        items
      ]));
    });

    CONFIG_TABS.forEach(function (tab) {
      var pane = el("div", { class: "config-pane hidden", role: "tabpanel", id: "cfg-pane-" + tab.id, "aria-labelledby": "cfg-tab-" + tab.id, "data-tab": tab.id });
      panes.appendChild(pane); paneEls[tab.id] = pane;
      var card = el("div", { class: "card config-card cfg-card" });
      var head = el("div", { class: "cfg-card-head" }, [
        el("div", { class: "cfg-title-wrap" }, [
          el("h2", { text: configTabLabel(tab) }),
          el("span", { class: "cfg-desc", text: tabDesc(tab) })
        ]),
        el("div", { class: "cfg-head-tools" })
      ]);
      var body = el("div", { class: "config-body cfg-body" });
      var footer = el("div", { class: "cfg-actions hidden" });
      card.appendChild(head); card.appendChild(body); card.appendChild(footer);
      pane.appendChild(card);
      tab._head = head; tab._tools = head.querySelector(".cfg-head-tools"); tab._body = body; tab._footer = footer; tab._card = card;
    });
    function scrollTabIntoView(id) {
      var btn = tabBtns[id];
      if (!btn || tabBar.scrollWidth <= tabBar.clientWidth + 1) return;
      var groupEl = btn.closest ? btn.closest(".cfg-nav-group") : null;
      var target = groupEl && groupEl.offsetWidth <= tabBar.clientWidth ? groupEl : btn;
      var tr = tabBar.getBoundingClientRect(), rr = target.getBoundingClientRect();
      if (rr.left < tr.left + 4 || rr.right > tr.right - 4) {
        tabBar.scrollLeft += (rr.left - tr.left) - (target === groupEl ? 4 : 18);
      }
    }
    function showTab(id) {
      activeTab = id; lastConfigTab = id;
      CONFIG_TABS.forEach(function (tab) {
        var on = tab.id === id;
        tabBtns[tab.id].classList.toggle("active", on);
        tabBtns[tab.id].setAttribute("aria-selected", on ? "true" : "false");
        tabBtns[tab.id].tabIndex = on ? 0 : -1;
        paneEls[tab.id].classList.toggle("hidden", !on);
      });
      scrollTabIntoView(id);
      if (inits[id]) { var fn = inits[id]; delete inits[id]; fn(); }
    }
    tabBar.addEventListener("keydown", function (ev) {
      if (ev.key !== "ArrowLeft" && ev.key !== "ArrowRight" && ev.key !== "Home" && ev.key !== "End") return;
      var i = tabs.indexOf(activeTab), n = tabs.length, ni = i;
      if (ev.key === "ArrowRight") ni = (i + 1) % n;
      else if (ev.key === "ArrowLeft") ni = (i - 1 + n) % n;
      else if (ev.key === "Home") ni = 0;
      else if (ev.key === "End") ni = n - 1;
      showTab(tabs[ni]); tabBtns[tabs[ni]].focus(); ev.preventDefault();
    });
    function tabById(id) {
      for (var i = 0; i < CONFIG_TABS.length; i++) if (CONFIG_TABS[i].id === id) return CONFIG_TABS[i];
      return CONFIG_TABS[0];
    }

    // ---------- 自定义选项卡 ----------
    function initOverview() {
      var tab = tabById("overview");
      clearCfgTimers(); setTools(tab, []); setFooter(tab, []);
      SB.clear(tab._body);
      loadOverview(tab, root);
    }
    function initUI() {
      var tab = tabById("ui");
      clearCfgTimers(); setTools(tab, []);
      renderUICard(tab, root);
    }
    function initRaw() {
      var tab = tabById("raw");
      clearCfgTimers(); setTools(tab, []);
      renderRawCard(tab, root);
    }
    function initFeedback() {
      var tab = tabById("feedback");
      clearCfgTimers(); setTools(tab, []);
      renderFeedbackCard(tab, root);
    }
    function initUpdate() {
      var tab = tabById("update");
      clearCfgTimers(); setTools(tab, []);
      renderUpdateCard(tab, root);
    }
    inits.overview = initOverview;
    inits.ui = initUI;
    inits.raw = initRaw;
    inits.feedback = initFeedback;
    inits.update = initUpdate;

    // ---------- Schema 面板 ----------
    function findFieldInGroup(g, suffix) {
      var fs = g.fields || [];
      for (var i = 0; i < fs.length; i++) if (fieldSuffixOf(g, fs[i]) === suffix) return fs[i];
      return null;
    }
    function parsePlanItem(tab, item) {
      if (item && typeof item === "object") return item;
      if (tab.groups.length === 1) return { g: tab.groups[0], f: item };
      var i = String(item).indexOf(".");
      return { g: String(item).slice(0, i), f: String(item).slice(i + 1) };
    }
    function createRelayModal(root) {
      var inp = SB.input("", { placeholder: "relay1" });
      var box = el("div", {}, [
        SB.field(t("cfg_relay_name"), inp, { name: "name", help: t("cfg_relay_name_help") }),
        SB.formMsg()
      ]);
      SB.openModal({
        title: t("cfg_add_relay"), body: box, okText: t("save"),
        onOk: function () {
          SB.clearFormErrors(box);
          var name = inp.value.trim();
          if (!name) { SB.setFormError(box, { data: { error: t("name_required"), field: "name" } }); return false; }
          if (!/^[A-Za-z0-9_-]{1,48}$/.test(name)) { SB.setFormError(box, { data: { error: t("cfg_relay_invalid_name"), field: "name" } }); return false; }
          var out = clone(baseSnap || {});
          if (!out.relays || typeof out.relays !== "object" || Array.isArray(out.relays)) out.relays = {};
          if (out.relays[name]) { SB.setFormError(box, { data: { error: L("实例名称已存在", "An instance with this name already exists"), field: "name" } }); return false; }
          out.relays[name] = { enable: true };
          return SB.api("/config/full", { method: "POST", body: out }).then(function (r) {
            if (r.status === 200) {
              SB.toast(t("cfg_relay_created"));
              lastInstance.relays = name;
              renderConfig(root, "relays");
            } else { SB.setFormError(box, r); return true; }
          });
        }
      });
    }
    function buildSchemaPane(tab) {
      var groups = (tab.groups || []).map(function (id) { return schemaGroupOfData(schema, id); });
      var body = tab._body;
      var paneCtx = { inputs: [] };
      var currentInst = "";

      function renderEmpty() {
        setTools(tab, []);
        setFooter(tab, []);
        SB.clear(body);
        var title, desc, buttons = [];
        if (tab.inst === "boards") {
          title = t("cfg_empty_boards_title"); desc = t("cfg_empty_boards_desc");
          buttons.push(el("button", { class: "btn primary", text: t("cfg_add_board"), onclick: function () {
            if (SB.Dash && SB.Dash.openAddChannelModal) SB.Dash.openAddChannelModal({ type: "board" });
            else location.href = "/";
          } }));
          buttons.push(el("button", { class: "btn", text: t("cfg_scan_serial"), onclick: function () {
            if (SB.Dash && SB.Dash.openScanSerial) SB.Dash.openScanSerial();
          } }));
        } else if (tab.inst === "ssh") {
          title = t("cfg_empty_ssh_title"); desc = t("cfg_empty_ssh_desc");
          buttons.push(el("button", { class: "btn primary", text: t("cfg_add_ssh"), onclick: function () {
            if (SB.Dash && SB.Dash.openAddChannelModal) SB.Dash.openAddChannelModal({ type: "ssh" });
            else location.href = "/";
          } }));
        } else if (tab.inst === "relays") {
          title = t("cfg_empty_relays_title"); desc = t("cfg_empty_relays_desc");
          buttons.push(el("button", { class: "btn primary", text: t("cfg_add_relay"), onclick: function () { createRelayModal(root); } }));
        }
        var box = el("div", { class: "cfg-empty" }, [
          el("h3", { text: title }),
          el("p", { text: desc }),
          buttons.length ? el("div", { class: "cfg-empty-actions" }, buttons) : null
        ]);
        body.appendChild(box);
      }

      function buildSection(secDefObj, inst, drawn) {
        var title = S.ui.lang === "en" ? secDefObj.en : secDefObj.zh;
        var desc = S.ui.lang === "en" ? secDefObj.den : secDefObj.dzh;
        var gridKids = [];
        secDefObj.items.forEach(function (rawItem) {
          var it = parsePlanItem(tab, rawItem);
          var g = schemaGroupOfData(schema, it.g);
          var f = findFieldInGroup(g, it.f);
          if (!f) return;
          var key = it.g + "|" + it.f;
          if (drawn[key]) return;
          drawn[key] = true;
          var actualPath = inst ? (it.g + "." + inst + "." + it.f) : (it.g + "." + it.f);
          var cur = getVal(baseSnap, actualPath);
          if (inst && it.f === "name") cur = inst;
          var ff = (inst && it.f === "name") ? Object.assign({}, f, { _readonly: true }) : f;
          var metaPh = fieldPlaceholder(it.g, it.f);
          var made = makeFieldControl(ff, actualPath, cur, metaPh);
          var label = fieldLabel(it.g, it.f, f) + (made.ctx.kind === "ro" ? " " + L("（只读）", "(read-only)") : "");
          var help = fieldHelp(it.g, it.f, f);
          var fieldEl = makeFieldElement(ff, made, label, help, actualPath);
          gridKids.push(fieldEl);
          if (made.ctx.kind !== "ro") paneCtx.inputs.push(Object.assign({ path: actualPath, fieldEl: fieldEl }, made.ctx));
        });
        if (!gridKids.length) return;
        var gridClass = "cfg-grid" + (secDefObj.cols === 2 ? " cols-2" : "");
        body.appendChild(el("section", { class: "cfg-section" }, [
          el("div", { class: "cfg-section-head" }, [
            el("h3", { text: title }),
            desc ? el("span", { class: "cfg-section-desc", text: desc }) : null
          ]),
          el("div", { class: gridClass }, gridKids)
        ]));
      }

      function renderBody(inst) {
        currentInst = inst || "";
        SB.clear(body); paneCtx.inputs = [];
        var drawn = {};
        var plans = SECTION_PLANS[tab.id] || [];
        plans.forEach(function (sd) { buildSection(sd, tab.inst ? currentInst : null, drawn); });
        // 兜底：schema 中新增但尚未分区的字段，确保一个都不少
        var remaining = [];
        groups.forEach(function (g) {
          (g.fields || []).forEach(function (f) {
            var suf = fieldSuffixOf(g, f);
            var key = g.group + "|" + suf;
            if (!drawn[key]) { drawn[key] = true; remaining.push(parsePlanItem(tab, tab.groups.length === 1 ? suf : (g.group + "." + suf))); }
          });
        });
        if (remaining.length) buildSection(sec("其他配置", "Other settings", "未归类的配置项", "Additional settings", remaining), tab.inst ? currentInst : null, drawn);

        var msg = SB.formMsg();
        body.appendChild(msg);
        var dirty = el("span", { class: "cfg-dirty", text: t("cfg_dirty") });
        var markDirty = function () { dirty.style.display = "inline-flex"; };
        body.addEventListener("input", markDirty);
        body.addEventListener("change", markDirty);
        var saveBtn = el("button", { class: "btn primary", text: t("save_schema"), onclick: function () {
          return SB.exclusive(this, function () {
            SB.clearFormErrors(body);
            msg.style.display = "none";
            var out = clone(baseSnap), changed = 0;
            for (var i = 0; i < paneCtx.inputs.length; i++) {
              var it = paneCtx.inputs[i];
              var val = readInputValue(it);
              if (val && typeof val === "object" && !Array.isArray(val) && Object.prototype.hasOwnProperty.call(val, "error")) {
                markFieldError(body, it.fieldEl, val.error);
                return;
              }
              if (val && typeof val === "object" && !Array.isArray(val) && val.skip) continue;
              if (it.sensitive && it.orig !== undefined && val === String(it.orig)) continue;
              var origCmp = it.orig === undefined ? it.def : it.orig;
              if (JSON.stringify(val) !== JSON.stringify(origCmp)) { SB.setPath(out, it.path, val); changed++; }
            }
            if (!changed) { SB.toast(t("no_changes")); return; }
            return SB.api("/config/full", { method: "POST", body: out }).then(function (rr) {
              if (rr.status === 200) {
                var hint = rr.data && rr.data.reload_hint ? " · " + rr.data.reload_hint : "";
                SB.toast(t("config_saved") + hint);
                if (tab.inst) lastInstance[tab.inst] = currentInst;
                renderConfig(root, tab.id);
              } else SB.setFormError(body, rr);
            });
          });
        } });
        setFooter(tab, [
          saveBtn,
          el("button", { class: "btn", text: t("cfg_discard"), onclick: function () { renderConfig(root, tab.id); } }),
          dirty
        ]);
      }

      if (tab.inst) {
        var coll = (baseSnap && baseSnap[tab.inst] && typeof baseSnap[tab.inst] === "object" && !Array.isArray(baseSnap[tab.inst])) ? baseSnap[tab.inst] : {};
        var names = Object.keys(coll).sort();
        if (!names.length) { renderEmpty(); return; }
        var chosen = lastInstance[tab.inst];
        if (!chosen || names.indexOf(chosen) < 0) chosen = names[0];
        lastInstance[tab.inst] = chosen;
        var sel = SB.select(chosen, names.map(function (n) { return { value: n, label: n }; }));
        sel.setAttribute("aria-label", t("instance") || "实例");
        sel.addEventListener("change", function () {
          lastInstance[tab.inst] = sel.value;
          renderBody(sel.value);
        });
        var tools = [el("span", { class: "tool-label", text: t("instance") || "实例" }), sel];
        if (tab.inst === "boards") {
          tools.push(el("button", { class: "btn small", text: t("cfg_add_board"), onclick: function () {
            if (SB.Dash && SB.Dash.openAddChannelModal) SB.Dash.openAddChannelModal({ type: "board" });
          } }));
        } else if (tab.inst === "ssh") {
          tools.push(el("button", { class: "btn small", text: t("cfg_add_ssh"), onclick: function () {
            if (SB.Dash && SB.Dash.openAddChannelModal) SB.Dash.openAddChannelModal({ type: "ssh" });
          } }));
        } else if (tab.inst === "relays") {
          tools.push(el("button", { class: "btn small", text: t("cfg_add_relay"), onclick: function () { createRelayModal(root); } }));
          tools.push(el("button", { class: "btn small danger", text: t("cfg_delete_instance"), onclick: function () {
            var curName = sel.value;
            SB.modalConfirm(t("confirm_title"), t("cfg_delete_relay_confirm", { name: curName }), function () {
              var out = clone(baseSnap || {});
              if (out.relays && out.relays[curName]) delete out.relays[curName];
              return SB.api("/config/full", { method: "POST", body: out }).then(function (r) {
                if (r.status === 200) {
                  SB.toast(t("config_saved"));
                  lastInstance.relays = "";
                  renderConfig(root, "relays");
                } else SB.toast(SB.jerr(r));
              });
            }, { danger: true, okText: t("delete") });
          } }));
        }
        setTools(tab, tools);
        renderBody(chosen);
      } else {
        setTools(tab, []);
        renderBody(null);
      }
    }

    // 加载 schema + full + 网卡 IP 候选
    Promise.all([SB.api("/config/schema"), SB.api("/config/full"), SB.api("/tftp/ips")]).then(function (ars) {
      var rs = ars[0], rf = ars[1], ri = ars[2];
      if (rs.status !== 200 || !rs.data || !rs.data.groups) schemaErr = t("request_failed") + ": " + SB.jerr(rs);
      else if (rf.status !== 200 || !rf.data) schemaErr = t("request_failed") + ": " + SB.jerr(rf);
      if (!schemaErr) { schema = rs.data; baseSnap = clone(rf.data); S.schema = schema; }
      ipDataGlobal = (ri && ri.status === 200 && ri.data) ? ri.data : null;
      CONFIG_TABS.forEach(function (tab) {
        if (!tab.groups) return;
        if (schemaErr) {
          SB.clear(tab._body); setFooter(tab, []);
          tab._body.appendChild(notice(schemaErr, "error"));
          tab._body.appendChild(el("div", { class: "row" }, [el("button", { class: "btn small", text: t("retry"), onclick: function () { renderConfig(root, tab.id); } })]));
          return;
        }
        buildSchemaPane(tab);
      });
    });
    showTab(activeTab);
  }

  // ---------- 服务总览 ----------
  function serviceSetEnable(key, enable) {
    var map = { tftp: "/tftp/config", nfs: "/nfs/config", tcp: "/tcp_forward/config", tunnel: "/tunnel/config" };
    return SB.api(map[key], { method: "POST", body: { enable: !!enable } });
  }
  function loadOverview(tab, root) {
    var box = el("div", { class: "ov-wrap" }, [el("div", { class: "muted", text: t("loading") })]);
    tab._body.appendChild(box);
    var busyBatch = false;
    function load() {
      Promise.all([
        SB.api("/health"), SB.api("/tftp/status"), SB.api("/nfs/status"), SB.api("/tcp_forward/status"),
        SB.api("/tunnel/status"), SB.api("/tunnel/config"), SB.api("/config/basic")
      ]).then(function (ars) {
        SB.clear(box);
        var h = (ars[0].status === 200 && ars[0].data) ? ars[0].data : null;
        var heroMain = [];
        if (h) {
          heroMain.push(el("span", { class: "ov-product", text: h.product || "ssh-bridge" }));
          heroMain.push(SB.badge(t("version") + " " + (h.version || "-"), "info"));
          if (h.expired) heroMain.push(SB.badge(t("expired"), "warn"));
          heroMain.push(h.ok === false ? SB.badge(t("error"), "err") : SB.badge(t("cfg_overview_health_ok"), "ok"));
        } else heroMain.push(el("span", { class: "ov-product", text: "ssh-bridge" }));
        box.appendChild(el("div", { class: "ov-hero" }, [
          el("div", { class: "ov-hero-main" }, heroMain),
          el("div", { class: "ov-batch" }, [
            el("button", { class: "btn small", text: t("batch_enable"), disabled: busyBatch, onclick: function () { batch(true); } }),
            el("button", { class: "btn small danger", text: t("batch_disable"), disabled: busyBatch, onclick: function () { batch(false); } }),
            el("button", { class: "btn small", text: t("refresh"), onclick: load })
          ])
        ]));
        box.appendChild(el("div", { class: "ov-note", text: t("cfg_overview_batch_note") }));

        var defs = [
          { key: "tftp", name: "TFTP", path: "/tftp", r: ars[1], detail: function (d) { return t("port") + " " + (d.port || 69) + " · " + t("root") + " " + (d.root || "-"); } },
          { key: "nfs", name: "NFS", path: "/nfs", r: ars[2], detail: function (d) { return L("导出目录 ", "Export ") + (d.export || d.export_alias || "-"); } },
          { key: "tcp", name: "TCP", path: "/tcp-forward", r: ars[3], detail: function (d) { return t("enabled_rules") + " " + (d.enabled_rule_count || 0) + "/" + (d.rule_count || 0) + " · " + t("listen_count") + " " + (d.listen_count || 0); } },
          { key: "tunnel", name: "Tunnel", path: "/tunnel", r: ars[4], detail: function (d) { return "frp " + (d.frp_ok ? "OK" : "-") + " · " + (d.url || "-"); } }
        ];
        var cards = el("div", { class: "ov-services" });
        defs.forEach(function (df) {
          var d = (df.r.status === 200 && df.r.data) ? df.r.data : {};
          var running = !!d.running;
          var enableVal = d.enable !== undefined ? !!d.enable : running;
          if (df.key === "tunnel" && ars[5] && ars[5].status === 200 && ars[5].data) enableVal = !!ars[5].data.enable;
          var badgeText = running ? t("running") : (enableVal ? L("已启用 · 未运行", "Enabled · not running") : t("stopped"));
          var badgeKind = running ? "ok" : (enableVal ? "warn" : "");
          var toggle = el("button", {
            class: "btn small" + (enableVal ? "" : " primary"), text: enableVal ? t("cfg_overview_toggle_off") : t("cfg_overview_toggle_on"),
            onclick: function () {
              var want = !enableVal;
              var go = function () {
                serviceSetEnable(df.key, want).then(function (rr) {
                  if (rr.status === 200) { SB.toast(t("saved")); load(); } else SB.toast(SB.jerr(rr));
                });
              };
              if (!want && (running || enableVal)) SB.modalConfirm(t("confirm_title"), t("confirm_stop_service", { name: df.name }), go, { danger: true });
              else go();
            }
          });
          cards.appendChild(el("div", { class: "ov-card", "data-service": df.key }, [
            el("div", { class: "ov-card-head" }, [
              el("span", { class: "ov-dot " + (running ? "ok" : (enableVal ? "warn" : "")) }),
              el("span", { class: "ov-card-name", text: df.name }),
              SB.badge(badgeText, badgeKind)
            ]),
            el("div", { class: "ov-card-meta", text: df.detail(d) }),
            d.error ? el("div", { class: "ov-card-err", text: d.error }) : null,
            el("div", { class: "ov-card-actions" }, [
              el("a", { class: "btn small", href: df.path, text: t("cfg_manage_page") }),
              el("span", { class: "spacer" }),
              toggle
            ])
          ]));
        });
        box.appendChild(cards);

        var b = (ars[6].status === 200 && ars[6].data) ? ars[6].data : null;
        if (b) {
          box.appendChild(el("div", { class: "ov-info" }, [
            el("div", { class: "ov-info-title", text: t("cfg_overview_info_title") }),
            el("div", { class: "ov-info-grid" }, [
              el("div", { class: "ov-info-item" }, [el("div", { class: "ov-info-label", text: t("config_path") }), el("code", { text: b.config_path || "-" })]),
              el("div", { class: "ov-info-item" }, [el("div", { class: "ov-info-label", text: t("work_dir") }), el("code", { text: b.work_dir || b.work_dir_cfg || "-" })]),
              el("div", { class: "ov-info-item" }, [el("div", { class: "ov-info-label", text: t("log_dir") }), el("code", { text: b.log_dir || b.log_dir_cfg || "-" })])
            ])
          ]));
        }
      });
    }
    function batch(enable) {
      if (busyBatch) return;
      var go = function () {
        busyBatch = true;
        var keys = ["tftp", "nfs", "tcp", "tunnel"], failed = [];
        var chain = Promise.resolve();
        keys.forEach(function (k) {
          chain = chain.then(function () {
            return serviceSetEnable(k, enable).then(function (rr) { if (rr.status !== 200) failed.push(k + ": " + SB.jerr(rr)); });
          });
        });
        chain.then(function () {
          busyBatch = false;
          if (failed.length) SB.toast(t("batch_partial") + " " + failed.join("; "), 5000); else SB.toast(t("saved"));
          SB.clear(box); box.appendChild(el("div", { class: "muted", text: t("loading") })); load();
        });
      };
      if (!enable) SB.modalConfirm(t("confirm_title"), t("confirm_batch_disable"), go, { danger: true });
      else go();
    }
    load();
  }

  // ---------- 界面偏好 ----------
  function uiField(label, control, help, extra) {
    var wrap = el("div", { class: "field cfg-field" }, [
      el("div", { class: "cfg-label-row" }, [el("label", { class: "cfg-label", text: label })]),
      control,
      help ? el("div", { class: "field-help", text: help }) : null,
      extra || null,
      el("div", { class: "field-err" })
    ]);
    return wrap;
  }
  function renderUICard(tab, root) {
    var body = tab._body;
    SB.clear(body); setFooter(tab, []);
    var themeOpts = (S.themes || []).map(function (x) { return { value: x, label: (S.themeNames && S.themeNames[x]) || x }; });
    if (!themeOpts.length) themeOpts.push({ value: S.ui.theme || "aurora", label: S.ui.theme || "aurora" });
    var themeSel = SB.select(S.ui.theme, themeOpts);
    themeSel.setAttribute("aria-label", t("theme"));
    var langSel = SB.select(S.ui.lang === "en" ? "en" : "zh-CN", [{ value: "zh-CN", label: "中文" }, { value: "en", label: "English" }]);
    langSel.setAttribute("aria-label", t("language"));
    var densitySeg = SB.segmented([{ value: "comfortable", label: t("comfortable") }, { value: "compact", label: t("compact") }], S.ui.density || "comfortable", { ariaLabel: t("density") });
    var navSeg = SB.segmented([
      { value: "same", label: t("nav_same") }, { value: "blank", label: t("nav_blank") }, { value: "browser", label: t("nav_browser") }
    ], S.ui.nav_open || "same", { ariaLabel: t("nav_open") });
    var idleSec = parseInt(S.ui.auto_bottom_idle_seconds, 10);
    if (!isFinite(idleSec) || idleSec < 0 || idleSec > 3600) idleSec = 60;
    var idleOpts = [
      { value: "0", label: t("auto_bottom_idle_off") },
      { value: "15", label: t("auto_bottom_idle_15s") },
      { value: "30", label: t("auto_bottom_idle_30s") },
      { value: "60", label: t("auto_bottom_idle_1m") },
      { value: "120", label: t("auto_bottom_idle_2m") },
      { value: "300", label: t("auto_bottom_idle_5m") }
    ];
    if ([0, 15, 30, 60, 120, 300].indexOf(idleSec) < 0) idleOpts.push({ value: String(idleSec), label: idleSec + " " + L("秒", "s") });
    var idleSel = SB.select(String(idleSec), idleOpts);
    idleSel.setAttribute("aria-label", t("auto_bottom_idle_seconds"));
    var hlSeg = SB.segmented([
      { value: "on", label: t("cfg_hl_on") }, { value: "off", label: t("cfg_hl_off") }
    ], S.ui.log_highlight !== false ? "on" : "off", { ariaLabel: t("log_highlight") });
    var macroTa = SB.textarea(JSON.stringify(S.ui.macros || [], null, 2), { rows: 4, class: "mono", attrs: { placeholder: "[]" } });
    macroTa.setAttribute("aria-label", t("macros"));

    var sec1 = el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("外观与语言", "Appearance & language") }),
        el("span", { class: "cfg-section-desc", text: L("主题只切换独立 CSS；不改配置与数据", "Theme switch only swaps an independent CSS file; config and data stay unchanged") })
      ]),
      el("div", { class: "cfg-grid cols-3" }, [
        uiField(t("theme"), themeSel, L("保存后立即切换", "Applied immediately after saving")),
        uiField(t("language"), langSel, L("保存后立即生效，仅影响本浏览器", "Applied immediately after saving; this browser only")),
        uiField(t("density"), densitySeg, L("控制界面间距与信息密度", "Controls spacing and information density"))
      ])
    ]);
    var sec2 = el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("页面导航", "Page navigation") }),
        el("span", { class: "cfg-section-desc", text: L("子页面默认在哪里打开", "Where sub-pages open by default") })
      ]),
      el("div", { class: "cfg-grid cols-2" }, [
        uiField(t("nav_open"), navSeg, L("影响菜单、通道菜单与快捷键入口", "Applies to menus, channel menus and shortcuts")),
        uiField(t("auto_bottom_idle_seconds"), idleSel, L("自动置底解锁后，若这段时间内没有拖动滚动条、滚轮或操作会话窗口，自动回到底部并恢复跟随；0 关闭", "When auto-bottom is unlocked, return to bottom and resume following after this much time without scrollbar, wheel or session-window interaction; 0 disables"))
      ])
    ]);
    var secTerm = el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("终端显示", "Terminal display") }),
        el("span", { class: "cfg-section-desc", text: L("仅影响本网页终端显示，不改原始日志", "Web terminal display only; raw log stays unchanged") })
      ]),
      el("div", { class: "cfg-grid cols-2" }, [
        uiField(t("log_highlight"), hlSeg, t("log_highlight_help"))
      ])
    ]);
    var exampleText = "[{\"name\":\"查看版本\",\"text\":\"uname -a\\n\"}]";
    var exampleBox = el("div", { class: "cfg-example", text: t("cfg_macros_example") });
    var sec3 = el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("快捷宏", "Quick macros") }),
        el("span", { class: "cfg-section-desc", text: t("cfg_macros_help_new") })
      ]),
      el("div", { class: "cfg-grid cols-2" }, [
        (function () {
          var f = uiField(t("macros"), macroTa, "", el("div", { class: "row wrap", style: { gap: "6px", marginTop: "4px", alignItems: "center" } }, [
            el("button", { class: "btn small", type: "button", text: t("cfg_fill_example"), onclick: function () {
              macroTa.value = JSON.stringify([{ name: L("查看版本", "Show kernel"), text: "uname -a\n" }], null, 2);
              try { macroTa.focus(); } catch (e) {}
            } }),
            exampleBox
          ]));
          f.classList.add("wide");
          return f;
        })()
      ])
    ]);
    body.appendChild(sec1); body.appendChild(sec2); body.appendChild(secTerm); body.appendChild(sec3);
    var msg = SB.formMsg();
    body.appendChild(msg);
    var saveBtn = el("button", { class: "btn primary", text: t("save_ui"), onclick: function () {
      return SB.exclusive(this, function () {
        SB.clearFormErrors(body);
        var macros;
        try { macros = JSON.parse(macroTa.value || "[]"); } catch (e) { msg.textContent = t("macros_invalid_json"); msg.style.display = "block"; try { macroTa.focus(); } catch (e2) {} return; }
        if (!Array.isArray(macros)) { msg.textContent = t("macros_invalid_json"); msg.style.display = "block"; try { macroTa.focus(); } catch (e3) {} return; }
        var origTheme = S.ui.theme || "aurora";
        var origLang = S.ui.lang === "en" ? "en" : "zh-CN";
        var origNav = S.ui.nav_open || "same";
        var origDensity = S.ui.density || "comfortable";
        var origIdle = parseInt(S.ui.auto_bottom_idle_seconds, 10);
        if (!isFinite(origIdle)) origIdle = 60;
        var nextIdle = parseInt(idleSel.value, 10);
        if (!isFinite(nextIdle)) nextIdle = 60;
        var origMacros = JSON.stringify(S.ui.macros || []);
        var origHighlight = S.ui.log_highlight !== false;
        var nextHighlight = hlSeg.getValue() !== "off";
        var next = { theme: themeSel.value, lang: langSel.value, nav_open: navSeg.getValue(), density: densitySeg.getValue(), auto_bottom_idle_seconds: nextIdle, log_highlight: nextHighlight, macros: macros };
        if (next.theme === origTheme && next.lang === origLang && next.nav_open === origNav && next.density === origDensity && nextIdle === origIdle && nextHighlight === origHighlight && JSON.stringify(macros) === origMacros) {
          SB.toast(t("no_changes")); return;
        }
        return SB.api("/ui_settings", { method: "POST", body: next }).then(function (r) {
          if (r.status !== 200) { SB.setFormError(body, r); return; }
          S.ui = Object.assign(S.ui, r.data || {});
          SB.applyUI();
          SB.toast(t("saved"));
          lastConfigTab = "ui";
          if (document.body.dataset.page === "config") SB.App.renderPage();
        });
      });
    } });
    setFooter(tab, [saveBtn, el("button", { class: "btn", text: t("cfg_discard"), onclick: function () { renderConfig(root, "ui"); } })]);
  }

  // ---------- 反馈 ----------
  function renderFeedbackCard(tab, root) {
    var body = tab._body;
    SB.clear(body); setFooter(tab, []);
    var kindSeg = SB.segmented([
      { value: "消息", label: t("feedback_kind_msg") }, { value: "建议", label: t("feedback_kind_advice") },
      { value: "问题", label: t("feedback_kind_bug") }, { value: "功能", label: t("feedback_kind_feature") }
    ], "消息", { ariaLabel: t("feedback_kind") });
    var contact = SB.input("", { placeholder: L("邮箱 / 微信（可选）", "Email / WeChat (optional)"), attrs: { "aria-label": t("feedback_contact") } });
    var ta = SB.textarea("", { rows: 6, attrs: { "aria-label": t("feedback_text"), placeholder: L("请描述遇到的现象、操作步骤和预期结果…", "Describe what happened, steps to reproduce and expected result…") } });
    var msg = SB.formMsg();
    var counter = el("span", { class: "cfg-counter", text: t("cfg_feedback_bytes", { n: 0 }) });
    function byteLen() { try { return new TextEncoder().encode(ta.value).length; } catch (e) { return ta.value.length; } }
    function updateCounter() {
      var n = byteLen();
      counter.textContent = t("cfg_feedback_bytes", { n: n });
      counter.classList.toggle("error", n > 1800);
      if (textWrap && n > 0 && n <= 1800) {
        textWrap.classList.remove("has-error");
        var errEl0 = textWrap.querySelector(".field-err"); if (errEl0) errEl0.textContent = "";
      }
    }
    ta.addEventListener("input", updateCounter);
    updateCounter();
    var kindField = el("div", { class: "field cfg-field" }, [
      el("div", { class: "cfg-label-row" }, [el("span", { class: "cfg-label", text: t("feedback_kind") })]),
      kindSeg, el("div", { class: "field-err" })
    ]);
    var contactField = el("div", { class: "field cfg-field" }, [
      el("div", { class: "cfg-label-row" }, [el("label", { class: "cfg-label", text: t("feedback_contact") })]),
      contact, el("div", { class: "field-err" })
    ]);
    var textWrap = el("div", { class: "field cfg-field" }, [
      el("div", { class: "cfg-label-row" }, [
        el("label", { class: "cfg-label", text: t("feedback_text") }),
        el("span", { class: "cfg-req-star", text: "*", title: t("feedback_required") }),
        counter
      ]),
      ta, el("div", { class: "field-err" })
    ]);
    textWrap.classList.add("wide");
    textWrap.style.gridColumn = "1 / -1";
    var info = el("div", { class: "cfg-example", text: t("cfg_feedback_desc") });
    body.appendChild(info);
    body.appendChild(el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("反馈内容", "Feedback details") }),
        el("span", { class: "cfg-section-desc", text: L("请选择类型并尽量写清现象与复现步骤", "Choose a type and describe the issue and steps clearly") })
      ]),
      el("div", { class: "cfg-grid cols-2" }, [kindField, contactField, textWrap])
    ]));
    body.appendChild(msg);
    var submit = el("button", { class: "btn primary", text: t("submit_feedback"), onclick: function () {
      return SB.exclusive(this, function () {
        SB.clearFormErrors(body);
        var text = ta.value.trim();
        var showErr = function (m) {
          textWrap.classList.add("has-error");
          var err = textWrap.querySelector(".field-err"); if (err) err.textContent = m;
          try { ta.focus(); } catch (e) {}
        };
        if (!text) { showErr(t("feedback_required")); return Promise.resolve(); }
        if (byteLen() > 1800) { showErr(t("feedback_too_long")); return Promise.resolve(); }
        return SB.api("/feedback", { method: "POST", body: { text: text, kind: kindSeg.getValue(), contact: contact.value } }).then(function (r) {
          if (r.status === 200) {
            SB.toast(t("success"));
            ta.value = ""; contact.value = ""; updateCounter();
            textWrap.classList.remove("has-error");
            var errEl = textWrap.querySelector(".field-err"); if (errEl) errEl.textContent = "";
          } else SB.setFormError(body, r);
        });
      });
    } });
    setFooter(tab, [submit, el("span", { class: "muted small", text: L("提交后会发送到开发者反馈接口", "Sent to the developer feedback endpoint") })]);
  }

  // ---------- 系统升级 ----------
  function renderUpdateCard(tab, root) {
    var body = tab._body;
    SB.clear(body); setFooter(tab, []);
    var chInp = SB.input("", { placeholder: L("留空使用默认发布源", "Empty for default release source"), attrs: { "aria-label": t("update_channel") } });
    var forceSw = makeSwitch(false);
    var phaseLabels = {
      idle: t("cfg_update_phase_idle"), checking: t("cfg_update_phase_checking"), downloading: t("cfg_update_phase_downloading"),
      verifying: t("cfg_update_phase_verifying"), installing: t("cfg_update_phase_installing"),
      done: t("cfg_update_phase_done"), latest: t("cfg_update_phase_latest"), error: t("cfg_update_phase_error")
    };
    var verCur = el("code", { class: "upd-version", text: "-" });
    var verLatest = el("code", { class: "upd-version", text: "-" });
    var phaseBadge = SB.badge("-", "info");
    var phaseRaw = el("span", { class: "muted small", text: "" });
    var pctText = el("span", { class: "upd-pct", text: "0%" });
    var bar = el("div", { class: "upd-progress" }, [el("div")]);
    var msgLine = el("div", { class: "upd-notes", text: "" });
    var errLine = el("div", { class: "upd-error", text: "" });
    var notesBox = el("div", { class: "upd-notes", text: "" });
    var logPre = el("pre", { class: "upd-log", style: { display: "none" } });
    var timer = null, busy = false;
    var checkBtn, forceBtn;
    function stopTimer() { if (timer) { clearInterval(timer); timer = null; } }
    function ensureTimer() { if (!timer) timer = addCfgTimer(setInterval(function () { refresh(); }, 900)); }
    function terminalPhase(p) { return ["done", "error", "latest", "idle"].indexOf(p) >= 0; }
    function renderStatus(d) {
      if (!d) return;
      var p = String(d.phase || "idle");
      phaseBadge.textContent = phaseLabels[p] || p;
      phaseBadge.className = "badge " + (p === "done" || p === "latest" ? "ok" : (p === "error" ? "err" : "info"));
      phaseRaw.textContent = phaseLabels[p] ? "" : p;
      var pct = Math.max(0, Math.min(100, Number(d.percent) || 0));
      pctText.textContent = pct + "%";
      bar.firstChild.style.width = pct + "%";
      verCur.textContent = d.version || "-";
      verLatest.textContent = d.latest || L("（尚未检查）", "(not checked yet)");
      msgLine.textContent = d.message || "";
      errLine.textContent = d.error ? (t("error") + ": " + d.error) : "";
      notesBox.textContent = d.notes ? (t("update_notes") + ": " + d.notes) : "";
      if (d.log) { logPre.style.display = "block"; logPre.textContent = d.log; } else { logPre.style.display = "none"; logPre.textContent = ""; }
      if (terminalPhase(p)) { stopTimer(); busy = false; if (checkBtn) { checkBtn.disabled = false; forceBtn.disabled = false; } }
    }
    var refresh = function () {
      return SB.api("/system/update/status").then(function (r) {
        if (r.status === 200 && r.data) {
          renderStatus(r.data);
          if (!terminalPhase(r.data.phase)) ensureTimer();
        }
      }, function () {});
    };
    function start(force) {
      if (busy) return;
      var go = function () {
        busy = true; checkBtn.disabled = true; forceBtn.disabled = true;
        SB.api("/system/update", { method: "POST", body: { force: force, channel: chInp.value.trim() } }).then(function (r) {
          if (r.status !== 200) {
            msgLine.textContent = SB.jerr(r); busy = false; checkBtn.disabled = false; forceBtn.disabled = false; return;
          }
          renderStatus(r.data);
          if (!terminalPhase(r.data.phase)) ensureTimer();
        }, function (e) {
          msgLine.textContent = String(e && e.message || e); busy = false; checkBtn.disabled = false; forceBtn.disabled = false;
        });
      };
      SB.modalConfirm(t("confirm_title"), force ? t("confirm_force_update") : t("confirm_start_update"), go, { danger: true, okText: force ? t("force_update") : t("check_update") });
    }

    var secStatus = el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("升级状态", "Update status") }),
        el("span", { class: "cfg-section-desc", text: L("当前版本、线上版本与升级进度", "Current version, latest version and progress") })
      ]),
      el("div", { class: "upd-grid" }, [
        el("div", { class: "upd-item" }, [el("div", { class: "upd-label", text: t("update_current_version") }), verCur]),
        el("div", { class: "upd-item" }, [el("div", { class: "upd-label", text: t("update_latest_version") }), verLatest])
      ]),
      el("div", { class: "upd-status-line", style: { marginTop: "8px" } }, [
        el("span", { class: "upd-label", text: L("当前阶段", "Phase") }), phaseBadge, phaseRaw,
        el("span", { class: "spacer" }), pctText
      ]),
      bar,
      msgLine, errLine, notesBox, logPre
    ]);
    var secOps = el("section", { class: "cfg-section" }, [
      el("div", { class: "cfg-section-head" }, [
        el("h3", { text: L("升级操作", "Update actions") }),
        el("span", { class: "cfg-section-desc", text: L("升级前请确认更新通道与是否强制重新安装", "Confirm channel and force option before updating") })
      ]),
      el("div", { class: "cfg-grid cols-2" }, [
        uiField(t("update_channel"), chInp, t("cfg_update_channel_help")),
        (function () {
          var lab = el("div", { class: "cfg-bool-text" }, [
            el("div", { class: "cfg-label-row" }, [el("span", { class: "cfg-label", text: t("update_force") })]),
            el("div", { class: "field-help", text: t("cfg_update_force_help") })
          ]);
          return el("div", { class: "field cfg-field cfg-bool" }, [lab, forceSw.label, el("div", { class: "field-err" })]);
        })()
      ])
    ]);
    body.appendChild(secStatus); body.appendChild(secOps);
    checkBtn = el("button", { class: "btn primary", text: t("check_update"), onclick: function () { start(false); } });
    forceBtn = el("button", { class: "btn danger", text: t("force_update"), onclick: function () { start(true); } });
    setFooter(tab, [checkBtn, forceBtn, el("button", { class: "btn", text: t("cfg_update_refresh"), onclick: function () { refresh(); } })]);
    refresh();
  }

  // ---------- 原始 JSON（默认隐藏敏感值） ----------
  function walkPattern(rootObj, pattern, cb) {
    var segs = String(pattern).split(".");
    function rec(node, i, keys) {
      if (!node || typeof node !== "object" || i >= segs.length) return;
      var seg = segs[i], last = i === segs.length - 1;
      if (seg === "*") {
        Object.keys(node).forEach(function (k) {
          if (last) cb(node, k, keys.concat(k));
          else rec(node[k], i + 1, keys.concat(k));
        });
      } else {
        if (!Object.prototype.hasOwnProperty.call(node, seg)) return;
        if (last) cb(node, seg, keys.concat(seg));
        else rec(node[seg], i + 1, keys.concat(seg));
      }
    }
    rec(rootObj, 0, []);
  }
  function getByKeys(rootObj, keys) {
    var n = rootObj;
    for (var i = 0; i < keys.length; i++) {
      if (!n || typeof n !== "object" || !Object.prototype.hasOwnProperty.call(n, keys[i])) return undefined;
      n = n[keys[i]];
    }
    return n;
  }
  function maskSecrets(obj, patterns) {
    var out = clone(obj);
    patterns.forEach(function (pat) {
      walkPattern(out, pat, function (parent, key) {
        if (typeof parent[key] === "string" && parent[key] !== "") parent[key] = SECRET_MASK;
      });
    });
    return out;
  }
  function restoreSecrets(obj, source, patterns) {
    patterns.forEach(function (pat) {
      walkPattern(obj, pat, function (parent, key, keys) {
        if (parent[key] !== SECRET_MASK) return;
        var orig = getByKeys(source || {}, keys);
        parent[key] = (typeof orig === "string") ? orig : "";
      });
    });
    return obj;
  }
  function renderRawCard(tab, root) {
    var body = tab._body;
    SB.clear(body); setFooter(tab, []);
    var patterns = secretPatternsFor(S.schema);
    var rawReal = null;
    var info = el("div", { class: "cfg-raw-info", text: t("cfg_raw_info") });
    var status = el("div", { class: "cfg-raw-status", text: "" });
    var showCb = SB.checkbox(false, t("cfg_raw_show_secret"));
    var showInput = showCb.querySelector("input");
    var fmtBtn = el("button", { class: "btn small", type: "button", text: t("cfg_raw_format"), onclick: function () {
      var obj;
      try { obj = JSON.parse(ta.value); } catch (e) { showErr(t("json_syntax_error", { err: e.message })); return; }
      ta.value = JSON.stringify(obj, null, 2);
      hideErr();
    } });
    var tools = el("div", { class: "cfg-raw-tools" }, [showCb, fmtBtn]);
    body.appendChild(el("div", { class: "cfg-raw-head" }, [info, tools]));
    var ta = SB.textarea("", { rows: 18, class: "mono config-raw-ta", attrs: { spellcheck: "false", placeholder: "{\n  ...\n}" } });
    ta.setAttribute("aria-label", t("raw_config"));
    var msg = SB.formMsg();
    body.appendChild(status);
    body.appendChild(ta);
    body.appendChild(msg);
    function showErr(m) { msg.textContent = m; msg.style.display = "block"; }
    function hideErr() { msg.textContent = ""; msg.style.display = "none"; }
    function updateStatus() {
      status.textContent = showInput.checked ? t("cfg_raw_visible") : t("cfg_raw_masked");
      status.classList.toggle("warn", !!showInput.checked);
    }
    function applyView() {
      if (!rawReal) return;
      if (showInput.checked) ta.value = JSON.stringify(rawReal, null, 2);
      else ta.value = JSON.stringify(maskSecrets(rawReal, patterns), null, 2);
      updateStatus();
    }
    function loadFresh() {
      hideErr();
      rawReal = null;
      SB.api("/config/full").then(function (rf) {
        if (rf.status === 200 && rf.data) {
          rawReal = clone(rf.data);
          applyView();
        } else { showErr(t("request_failed") + ": " + SB.jerr(rf)); }
      });
    }
    showInput.addEventListener("change", function () {
      var parsed;
      try { parsed = JSON.parse(ta.value); } catch (e) {
        showInput.checked = !showInput.checked;
        showErr(t("json_syntax_error", { err: e.message }));
        return;
      }
      if (showInput.checked) {
        rawReal = restoreSecrets(parsed, rawReal || {}, patterns);
      } else {
        rawReal = parsed;
      }
      hideErr(); applyView();
    });
    loadFresh();
    var saveBtn = el("button", { class: "btn primary", text: t("save_full"), onclick: function () {
      return SB.exclusive(this, function () {
        hideErr();
        var obj;
        try { obj = JSON.parse(ta.value); } catch (e) { showErr(t("json_syntax_error", { err: e.message })); try { ta.focus(); } catch (e2) {} return; }
        if (!obj || typeof obj !== "object" || Array.isArray(obj)) { showErr(L("配置必须是 JSON 对象（不能是数组或空值）", "Config must be a JSON object (not an array or null)")); return; }
        var out = restoreSecrets(obj, rawReal || {}, patterns);
        return SB.api("/config/full", { method: "POST", body: out }).then(function (rr) {
          if (rr.status === 200) {
            var hint = rr.data && rr.data.reload_hint ? " · " + rr.data.reload_hint : "";
            SB.toast(t("config_saved") + hint);
            lastConfigTab = "raw";
            renderConfig(root, "raw");
          } else showErr(SB.jerr(rr));
        }, function (e) { showErr(String(e && e.message || e)); });
      });
    } });
    var reloadBtn = el("button", { class: "btn", text: t("load_full"), onclick: function () { loadFresh(); } });
    setFooter(tab, [saveBtn, reloadBtn, el("span", { class: "muted small", text: t("cfg_raw_save_hint") })]);
  }

  // 覆盖 pages_config.js 中旧版 renderConfig，保留其它页面与上传器
  SB.Pages = SB.Pages || {};
  SB.Pages.renderConfig = renderConfig;
})();