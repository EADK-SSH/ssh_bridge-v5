/*
 * config_schema.h — 由 api/schema 生成的桌面端配置 schema（单一真源：api/schema）。
 * 生成命令：go run ./tools/genschema
 * 请勿手工修改字段表；修改配置定义请改 api/schema 后重新生成。
 */
#ifndef SSH_BRIDGE_CONFIG_SCHEMA_H
#define SSH_BRIDGE_CONFIG_SCHEMA_H

#include <stddef.h>

#define CFG_DEF_HTTP_PORT           18081
#define CFG_DEF_BUFFER_SIZE         1048576
#define CFG_DEF_INBOUND_PORT        2222
#define CFG_DEF_TFTP_PORT           69
#define CFG_DEF_NFS_EXPORT_ALIAS    "/share"
#define CFG_DEF_BOARD_PORT          2201
#define CFG_DEF_BAUDRATE            115200
#define CFG_DEF_DATABITS            8
#define CFG_DEF_PARITY              "none"
#define CFG_DEF_FLOWCONTROL         "none"
#define CFG_DEF_LINE_ENDING         "lf"
#define CFG_DEF_ENCODING            "utf-8"
#define CFG_DEF_CONNECT_TIMEOUT     15.0
#define CFG_DEF_KEEPALIVE           30
#define CFG_DEF_TERM                "xterm"
#define CFG_DEF_SSH_WIDTH           80
#define CFG_DEF_SSH_HEIGHT          24
#define CFG_DEF_TUNNEL_SERVER       "sshbridge.online"
#define CFG_DEF_TUNNEL_SERVER_PORT  7321
#define CFG_DEF_TUNNEL_HTTP_PORT    18087
#define CFG_DEF_TUNNEL_DASH_PORT    7322
#define CFG_TCP_FWD_MAX_RULES       8

#define CFG_PORT_MIN                1
#define CFG_PORT_MAX                65535
#define CFG_PORT_OR_ZERO_MIN        0
#define CFG_BUFFER_MIN              65536
#define CFG_BUFFER_MAX              1073741824
#define CFG_BAUD_MIN                50
#define CFG_BAUD_MAX                10000000
#define CFG_TIMEOUT_MIN             0.1
#define CFG_TIMEOUT_MAX             3600.0
#define CFG_KEEPALIVE_MIN           0
#define CFG_KEEPALIVE_MAX           86400

#define CFG_SCHEMA_STR_(x) #x
#define CFG_SCHEMA_STR(x) CFG_SCHEMA_STR_(x)

enum CfgFieldType {
    CFG_T_STR = 0,
    CFG_T_SECRET,
    CFG_T_PATH,
    CFG_T_INT,
    CFG_T_DBL,
    CFG_T_BOOL,
    CFG_T_ENUM,
    CFG_T_JSON,
    CFG_T_CREDS
};

enum CfgUiKind {
    CFG_UI_EDIT = 0,
    CFG_UI_PASS,
    CFG_UI_COMBO,
    CFG_UI_COMBO_EDIT,
    CFG_UI_CHECK,
    CFG_UI_MULTI,
    CFG_UI_JSON
};

enum CfgFieldFlags {
    CFG_F_NONE       = 0u,
    CFG_F_LEGACY     = 1u << 0,
    CFG_F_RUNTIME    = 1u << 1,
    CFG_F_IPV4       = 1u << 2,
    CFG_F_CIDR24     = 1u << 3,
    CFG_F_JSON_ARRAY = 1u << 4,
    CFG_F_MIRROR_WEB = 1u << 5,
    CFG_F_NFS_ALIAS  = 1u << 6
};

enum CfgGroupKind {
    CFG_GK_OBJECT = 0,
    CFG_GK_NAMED_MAP = 1,
    CFG_GK_ROOT_ARRAY = 2
};

/* 保留旧分组常量名以兼容桌面端既有 UI 代码；v5 的 schema 分组见 CFG_SCHEMA_GROUPS。 */
enum CfgGroupId {
    CFG_G_EADK = 0,
    CFG_G_DEFAULT_BASE,
    CFG_G_DEFAULT_TPL,
    CFG_G_WEB,
    CFG_G_AGENT,
    CFG_G_INBOUND,
    CFG_G_TFTP,
    CFG_G_NFS,
    CFG_G_BOARD_NET,
    CFG_G_AGENT_NET,
    CFG_G_TCP_FORWARD,
    CFG_G_TUNNEL,
    CFG_G_SHARE,
    CFG_G_DISCOVERY,
    CFG_G_RELAY_ITEM,
    CFG_G_BOARD_ITEM,
    CFG_G_SSH_ITEM,
    CFG_G_POWERSHELL,
    CFG_G_TELNET,
    CFG_G_RELAY_DEVICES
};

#define CFG_OPT_BAUD        "9600|19200|38400|57600|115200|230400|460800|921600|1000000|1500000|2000000|3000000"
#define CFG_OPT_BUFFER      "65536|262144|524288|1048576|2097152|4194304|8388608|16777216"
#define CFG_OPT_DATABITS    "5|6|7|8"
#define CFG_OPT_PARITY      "none|even|odd|mark|space"
#define CFG_OPT_STOPBITS    "1|1.5|2"
#define CFG_OPT_STOPBITS10  "10|15|20"
#define CFG_OPT_FLOW        "none|rtscts|xonxoff"
#define CFG_OPT_LINEENDING  "lf|cr|crlf"
#define CFG_OPT_ENCODING    "utf-8|gbk|latin1"
#define CFG_OPT_TERM        "xterm|vt100|vt102|vt220|ansi|linux"
#define CFG_OPT_CHANNELS    "1|2|3|4|5|6|7|8|9|10|11|12|13|14|15|16"

#define CFG_SCHEMA_GROUPS(X) \
    X(CFG_G_DEFAULT_BASE, "default", CFG_GK_OBJECT, "default", "默认与运行") \
    X(CFG_G_DEFAULT_TPL, "default", CFG_GK_OBJECT, "default_tpl", "默认通道模板") \
    X(CFG_G_WEB, "web", CFG_GK_OBJECT, "web", "Web 页面") \
    X(CFG_G_AGENT, "agent", CFG_GK_OBJECT, "agent", "Agent 接入") \
    X(CFG_G_INBOUND, "inbound_ssh", CFG_GK_OBJECT, "inbound_ssh", "共享入站 SSH") \
    X(CFG_G_TFTP, "tftp", CFG_GK_OBJECT, "tftp", "TFTP 文件服务") \
    X(CFG_G_NFS, "nfs", CFG_GK_OBJECT, "nfs", "NFS 文件服务") \
    X(CFG_G_BOARD_NET, "board_net", CFG_GK_OBJECT, "board_net", "板卡网段") \
    X(CFG_G_AGENT_NET, "agent_net", CFG_GK_OBJECT, "agent_net", "Agent 网段") \
    X(CFG_G_TCP_FORWARD, "tcp_forward", CFG_GK_OBJECT, "tcp_forward", "板网 TCP 转发") \
    X(CFG_G_TUNNEL, "tunnel", CFG_GK_OBJECT, "tunnel", "Tunnel 内网穿透") \
    X(CFG_G_SHARE, "share", CFG_GK_OBJECT, "share", "共享目录") \
    X(CFG_G_DISCOVERY, "discovery", CFG_GK_OBJECT, "discovery", "设备发现") \
    X(CFG_G_RELAY_ITEM, "relays", CFG_GK_NAMED_MAP, "relay", "继电器") \
    X(CFG_G_BOARD_ITEM, "boards", CFG_GK_NAMED_MAP, "board", "串口通道") \
    X(CFG_G_SSH_ITEM, "ssh", CFG_GK_NAMED_MAP, "ssh", "SSH Link") \

#define CFG_SCHEMA_FIELDS(X) \
    /* ===== default ===== */ \
    X(CFG_G_DEFAULT_BASE, "alias", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "主机别名", "用于发现、页面与展示") \
    X(CFG_G_DEFAULT_BASE, "http_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_MIRROR_WEB, "18081", 1, 65535, NULL, "HTTP 服务端口", "修改后需重启 Manager 生效") \
    X(CFG_G_DEFAULT_BASE, "work_dir", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "./", 0, 0, NULL, "工作目录", "相对路径基准，默认 ./") \
    X(CFG_G_DEFAULT_BASE, "log_dir", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "logs", 0, 0, NULL, "日志根目录", "空视为 work_dir/logs") \
    X(CFG_G_DEFAULT_BASE, "buffer_size", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "1048576", 65536, 1073741824, NULL, "每通道日志环大小", "字节，65536–1GiB，非 2 的幂自动向上取整") \
    X(CFG_G_DEFAULT_BASE, "log_enabled", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "默认开启磁盘日志", "通道未显式指定时继承") \
    X(CFG_G_DEFAULT_BASE, "username", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "root", 0, 0, NULL, "默认用户名", "默认登录候选与入站 SSH 密码链") \
    X(CFG_G_DEFAULT_BASE, "password", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "默认密码", "入站 SSH 密码链：通道密码 → default.password → 空则免密") \
    X(CFG_G_DEFAULT_BASE, "login_credentials", CFG_T_CREDS, CFG_UI_MULTI, CFG_F_NONE, "[]", 0, 0, NULL, "登录账号候选表", "每项 {username, password}，靠前优先") \
    X(CFG_G_DEFAULT_BASE, "auto_discover_serial", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "自动发现新串口", "热插拔新串口时提示新增通道") \
    X(CFG_G_DEFAULT_BASE, "auto_follow_active", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "自动跟随活跃通道", "空闲时自动跟随有输出的通道") \
    /* ===== default ===== */ \
    X(CFG_G_DEFAULT_TPL, "discoverable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "默认可发现", "旧平铺串口参数，通道未显式指定时继承") \
    X(CFG_G_DEFAULT_TPL, "serial_device", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "COM5", 0, 0, NULL, "默认串口设备", "旧平铺串口参数，新建通道缺省设备") \
    X(CFG_G_DEFAULT_TPL, "baudrate", CFG_T_INT, CFG_UI_COMBO_EDIT, CFG_F_NONE, "115200", 50, 10000000, "9600|19200|38400|57600|115200|230400|460800|921600|1000000|1500000|2000000|3000000", "默认波特率", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "databits", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "8", 5, 8, "5|6|7|8", "默认数据位", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "parity", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "none", 0, 0, "none|even|odd|mark|space", "默认校验位", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "stopbits", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "1", 0, 0, "1|1.5|2", "默认停止位", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "flowcontrol", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "none", 0, 0, "none|rtscts|xonxoff", "默认流控", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "dtr", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "默认 DTR", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "rts", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "默认 RTS", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "line_ending", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "lf", 0, 0, "lf|cr|crlf", "默认行尾", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "encoding", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "utf-8", 0, 0, "utf-8|gbk|latin1", "默认编码", "旧平铺串口参数，仅显示解码") \
    X(CFG_G_DEFAULT_TPL, "auto_open", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "默认自动打开", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "timestamp", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "默认时间戳", "旧平铺串口参数") \
    X(CFG_G_DEFAULT_TPL, "connect_timeout", CFG_T_DBL, CFG_UI_EDIT, CFG_F_NONE, "15", 0.1, 3600, NULL, "默认连接超时", "旧平铺串口参数，秒") \
    X(CFG_G_DEFAULT_TPL, "keepalive", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "30", 0, 86400, NULL, "默认心跳", "旧平铺串口参数，秒，0 为关闭") \
    /* ===== web ===== */ \
    X(CFG_G_WEB, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用 Web 页面", "关闭时仅停用页面与静态资源，HTTP API 与 /ws/log 仍服务") \
    X(CFG_G_WEB, "require_token", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "要求访问令牌", "开启后除 /health、/version 与页面静态资源外均需 Bearer Token") \
    X(CFG_G_WEB, "token", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "访问令牌", "开启「要求访问令牌」时必须非空（去首尾空白后）") \
    X(CFG_G_WEB, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "18081", 1, 65535, NULL, "Web 端口", "与 default.http_port 同步") \
    /* ===== agent ===== */ \
    X(CFG_G_AGENT, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用 Agent 接入", "保留扩展能力与凭据展示；当前版本不另起独立监听端口") \
    X(CFG_G_AGENT, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "18096", 1, 65535, NULL, "Agent 保留端口", "仅保留不监听，默认 18096") \
    X(CFG_G_AGENT, "token", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "Agent 凭据", "保留凭据，供展示与后续扩展") \
    /* ===== inbound_ssh ===== */ \
    X(CFG_G_INBOUND, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用入站 SSH 网关", "单端口共享全部通道，用户名=通道名") \
    X(CFG_G_INBOUND, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "2222", 1, 65535, NULL, "入站 SSH 端口", "修改后需重启 Manager 生效") \
    /* ===== tftp ===== */ \
    X(CFG_G_TFTP, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "启用 TFTP", "UDP 69 端口 TFTP 服务") \
    X(CFG_G_TFTP, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "69", 1, 65535, NULL, "TFTP 端口", "端口范围 1–65535，0 非法") \
    X(CFG_G_TFTP, "root", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "share", 0, 0, NULL, "TFTP 根目录", "相对工作目录或绝对路径，必须在工作目录内且不含 ..") \
    X(CFG_G_TFTP, "bind_ip", CFG_T_STR, CFG_UI_EDIT, CFG_F_IPV4, "", 0, 0, NULL, "TFTP 绑定 IP", "空表示全部地址，或回退板网 IP") \
    X(CFG_G_TFTP, "create_board_dirs", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "自动创建板卡目录", "上传到未指定板卡目录时自动创建") \
    X(CFG_G_TFTP, "allow_write", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "允许写入", "关闭时只读") \
    /* ===== nfs ===== */ \
    X(CFG_G_NFS, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "启用 NFS", "内置 NFSv3 服务") \
    X(CFG_G_NFS, "root", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "share", 0, 0, NULL, "NFS 根目录", "相对工作目录或绝对路径，必须在工作目录内且不含 ..") \
    X(CFG_G_NFS, "export_alias", CFG_T_STR, CFG_UI_EDIT, CFG_F_NFS_ALIAS, "/share", 0, 0, NULL, "NFS 导出别名", "以 / 开头，不含空格与 ..") \
    X(CFG_G_NFS, "uid", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "0", 0, 2147483647, NULL, "NFS UID", "Windows 忽略") \
    X(CFG_G_NFS, "gid", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "0", 0, 2147483647, NULL, "NFS GID", "Windows 忽略") \
    /* ===== board_net ===== */ \
    X(CFG_G_BOARD_NET, "cidr", CFG_T_STR, CFG_UI_EDIT, CFG_F_CIDR24, "", 0, 0, NULL, "板卡网段 CIDR", "/24 或更小的 IPv4 网段，如 192.168.0.0/24") \
    X(CFG_G_BOARD_NET, "host_ip", CFG_T_STR, CFG_UI_EDIT, CFG_F_IPV4, "", 0, 0, NULL, "板卡网段本机 IP", "IPv4，空自动") \
    /* ===== agent_net ===== */ \
    X(CFG_G_AGENT_NET, "cidr", CFG_T_STR, CFG_UI_EDIT, CFG_F_CIDR24, "", 0, 0, NULL, "Agent 网段 CIDR", "/24 或更小的 IPv4 网段，如 192.168.1.0/24") \
    X(CFG_G_AGENT_NET, "host_ip", CFG_T_STR, CFG_UI_EDIT, CFG_F_IPV4, "", 0, 0, NULL, "Agent 网段本机 IP", "IPv4，空自动；/health.host_ip 优先取它") \
    /* ===== tcp_forward ===== */ \
    X(CFG_G_TCP_FORWARD, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "启用 TCP 转发", "启用时必须至少配置一个网段") \
    X(CFG_G_TCP_FORWARD, "listen_ip", CFG_T_STR, CFG_UI_EDIT, CFG_F_IPV4, "0.0.0.0", 0, 0, NULL, "转发监听 IP", "空串保留，等同 0.0.0.0") \
    X(CFG_G_TCP_FORWARD, "port_base", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "22000", 1, 65280, NULL, "转发基端口", "每条规则占 256 个端口（port_base..port_base+255）") \
    X(CFG_G_TCP_FORWARD, "target_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "22", 1, 65535, NULL, "转发目标端口", "板端目标端口，默认 22") \
    X(CFG_G_TCP_FORWARD, "rules", CFG_T_JSON, CFG_UI_JSON, CFG_F_JSON_ARRAY, "[]", 0, 0, NULL, "扩展转发规则", "最多 8 条规则（有主规则时 rules ≤7），可覆盖 cidr/target_port/port_base/listen_ip") \
    X(CFG_G_TCP_FORWARD, "board_cidr", CFG_T_STR, CFG_UI_EDIT, CFG_F_CIDR24, "", 0, 0, NULL, "主规则板卡网段", "空则使用 board_net.cidr") \
    /* ===== tunnel ===== */ \
    X(CFG_G_TUNNEL, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "启用 Tunnel", "仅保存配置，绝不自动启动，需手动 /tunnel/start") \
    X(CFG_G_TUNNEL, "server_addr", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "sshbridge.online", 0, 0, NULL, "服务端地址", "Tunnel 服务端主机") \
    X(CFG_G_TUNNEL, "server_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "7321", 1, 65535, NULL, "服务端端口", "Tunnel 服务端端口") \
    X(CFG_G_TUNNEL, "token", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "Tunnel 令牌", "服务端认证令牌") \
    X(CFG_G_TUNNEL, "dashboard_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "7322", 1, 65535, NULL, "面板端口", "服务端面板端口") \
    X(CFG_G_TUNNEL, "dashboard_user", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "admin", 0, 0, NULL, "面板用户名", "服务端面板用户名") \
    X(CFG_G_TUNNEL, "dashboard_password", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "面板密码", "服务端面板密码") \
    X(CFG_G_TUNNEL, "local_host", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "127.0.0.1", 0, 0, NULL, "本地监听地址", "本地转发目标地址") \
    X(CFG_G_TUNNEL, "local_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "0", 0, 65535, NULL, "本地端口", "0 表示自动使用 HTTP 端口") \
    X(CFG_G_TUNNEL, "http_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "18087", 0, 65535, NULL, "本地 HTTP 映射端口", "0 表示使用默认 18087") \
    X(CFG_G_TUNNEL, "remote_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "0", 0, 65535, NULL, "远端 HTTP 端口", "0 表示自动") \
    X(CFG_G_TUNNEL, "map_http", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "映射 HTTP", "map_http 与 map_inbound_ssh 至少一个为真") \
    X(CFG_G_TUNNEL, "map_inbound_ssh", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "映射入站 SSH", "公网端口 28000–28999 自动分配") \
    X(CFG_G_TUNNEL, "inbound_ssh_remote_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "0", 0, 65535, NULL, "入站 SSH 远端端口", "0 自动分配；手动指定必须落在 28000–28999") \
    X(CFG_G_TUNNEL, "proxy_name", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "代理名称", "服务端代理标识，可空") \
    X(CFG_G_TUNNEL, "exe_path", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "Tunnel 客户端路径", "空表示使用内置实现") \
    /* ===== share ===== */ \
    X(CFG_G_SHARE, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用共享目录", "HTTP 文件浏览与下载服务") \
    X(CFG_G_SHARE, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "18082", 1, 65535, NULL, "共享服务端口", "独立文件浏览端口") \
    X(CFG_G_SHARE, "root", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "share", 0, 0, NULL, "共享根目录", "相对工作目录或绝对路径，必须在工作目录内且不含 ..") \
    /* ===== discovery ===== */ \
    X(CFG_G_DISCOVERY, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用设备发现", "UDP 发现广播") \
    X(CFG_G_DISCOVERY, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "18071", 1, 65535, NULL, "发现端口", "另一族协议固定 UDP 38472") \
    /* ===== relays ===== */ \
    X(CFG_G_RELAY_ITEM, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用继电器", "继电器是否启用") \
    X(CFG_G_RELAY_ITEM, "port", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "串口名", "Windows 串口名（自动加 \\\\.\\ 前缀）或通用串口路径") \
    X(CFG_G_RELAY_ITEM, "linux_port", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "Linux 串口路径", "Linux 专用，空则回退 port") \
    X(CFG_G_RELAY_ITEM, "relay_channels", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "1", 1, 16, NULL, "继电器通道数", "1–16") \
    X(CFG_G_RELAY_ITEM, "baudrate", CFG_T_INT, CFG_UI_COMBO_EDIT, CFG_F_NONE, "9600", 50, 10000000, "9600|19200|38400|57600|115200|230400|460800|921600|1000000|1500000|2000000|3000000", "继电器波特率", "50–10,000,000") \
    X(CFG_G_RELAY_ITEM, "io_inverted", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "IO 反相", "控制电平反相") \
    X(CFG_G_RELAY_ITEM, "post_write_delay_ms", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "100", 0, 60000, NULL, "写入后延时", "毫秒，0–60000") \
    X(CFG_G_RELAY_ITEM, "polarity_inverted", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "极性反相", "兼容同义字段") \
    /* ===== boards ===== */ \
    X(CFG_G_BOARD_ITEM, "name", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "通道名", "跨 boards 与 ssh 全局唯一，作为字典键") \
    X(CFG_G_BOARD_ITEM, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用通道", "禁用时关闭而不删除配置") \
    X(CFG_G_BOARD_ITEM, "discoverable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "可发现", "参与发现与展示") \
    X(CFG_G_BOARD_ITEM, "serial_device", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "COM5", 0, 0, NULL, "串口设备", "Windows COMx；Linux /dev/ttyUSBx") \
    X(CFG_G_BOARD_ITEM, "baudrate", CFG_T_INT, CFG_UI_COMBO_EDIT, CFG_F_NONE, "115200", 50, 10000000, "9600|19200|38400|57600|115200|230400|460800|921600|1000000|1500000|2000000|3000000", "波特率", "50–10,000,000") \
    X(CFG_G_BOARD_ITEM, "databits", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "8", 5, 8, "5|6|7|8", "数据位", "5–8") \
    X(CFG_G_BOARD_ITEM, "parity", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "none", 0, 0, "none|even|odd|mark|space", "校验位", "none/even/odd/mark/space") \
    X(CFG_G_BOARD_ITEM, "stopbits", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "1", 0, 0, "1|1.5|2", "停止位", "1/1.5/2") \
    X(CFG_G_BOARD_ITEM, "flowcontrol", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "none", 0, 0, "none|rtscts|xonxoff", "流控", "none/rtscts/xonxoff") \
    X(CFG_G_BOARD_ITEM, "dtr", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "DTR", "打开时初始 DTR 状态") \
    X(CFG_G_BOARD_ITEM, "rts", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "RTS", "打开时初始 RTS 状态") \
    X(CFG_G_BOARD_ITEM, "line_ending", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "lf", 0, 0, "lf|cr|crlf", "行尾", "仅影响 /command 类文本命令") \
    X(CFG_G_BOARD_ITEM, "encoding", CFG_T_ENUM, CFG_UI_COMBO, CFG_F_NONE, "utf-8", 0, 0, "utf-8|gbk|latin1", "编码", "仅显示解码，不影响写入") \
    X(CFG_G_BOARD_ITEM, "auto_open", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "自动打开", "启动时自动打开串口") \
    X(CFG_G_BOARD_ITEM, "username", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "root", 0, 0, NULL, "入站用户名", "入站 SSH 密码链与登录候选") \
    X(CFG_G_BOARD_ITEM, "password", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "入站密码", "入站 SSH 密码链") \
    X(CFG_G_BOARD_ITEM, "target_username", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "板端用户名", "板端登录账号（login 脚本与探测成功写回）") \
    X(CFG_G_BOARD_ITEM, "target_password", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "板端密码", "板端登录密码") \
    X(CFG_G_BOARD_ITEM, "buffer_size", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "1048576", 65536, 1073741824, NULL, "日志环大小", "继承 default.buffer_size；65536–1GiB，向上取 2 的幂") \
    X(CFG_G_BOARD_ITEM, "log_enabled", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "磁盘日志", "继承 default.log_enabled") \
    X(CFG_G_BOARD_ITEM, "log_dir", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "logs", 0, 0, NULL, "日志目录", "继承 default.log_dir") \
    X(CFG_G_BOARD_ITEM, "timestamp", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "时间戳", "行首插入 13 列 [HH:MM:SS.d] ") \
    X(CFG_G_BOARD_ITEM, "buttons", CFG_T_JSON, CFG_UI_JSON, CFG_F_JSON_ARRAY, "[]", 0, 0, NULL, "按钮", "统一按钮模型数组") \
    X(CFG_G_BOARD_ITEM, "actions", CFG_T_JSON, CFG_UI_JSON, CFG_F_JSON_ARRAY, "[]", 0, 0, NULL, "旧版动作", "兼容字段，原样保留") \
    X(CFG_G_BOARD_ITEM, "relay_actions", CFG_T_JSON, CFG_UI_JSON, CFG_F_JSON_ARRAY, "[]", 0, 0, NULL, "旧版继电器动作", "兼容字段，原样保留") \
    X(CFG_G_BOARD_ITEM, "port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "2201", 1, 65535, NULL, "兼容端口", "历史兼容字段，保留写回，不参与新逻辑") \
    /* ===== ssh ===== */ \
    X(CFG_G_SSH_ITEM, "name", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "Link 名", "跨 boards 与 ssh 全局唯一，作为字典键") \
    X(CFG_G_SSH_ITEM, "enable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "启用 Link", "禁用时关闭而不删除配置") \
    X(CFG_G_SSH_ITEM, "discoverable", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "可发现", "参与发现与展示") \
    X(CFG_G_SSH_ITEM, "target_host", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "", 0, 0, NULL, "目标主机", "兼容别名 host，target_host 优先并同步") \
    X(CFG_G_SSH_ITEM, "target_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "22", 1, 65535, NULL, "目标端口", "兼容别名 port/remote_port/ssh_port") \
    X(CFG_G_SSH_ITEM, "target_username", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "root", 0, 0, NULL, "目标用户名", "兼容别名 username") \
    X(CFG_G_SSH_ITEM, "target_password", CFG_T_SECRET, CFG_UI_PASS, CFG_F_NONE, "", 0, 0, NULL, "目标密码", "兼容别名 password") \
    X(CFG_G_SSH_ITEM, "term", CFG_T_STR, CFG_UI_EDIT, CFG_F_NONE, "xterm", 0, 0, NULL, "终端类型", "远端 PTY 终端类型环境值") \
    X(CFG_G_SSH_ITEM, "width", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "80", 20, 500, NULL, "PTY 宽", "20–500") \
    X(CFG_G_SSH_ITEM, "height", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "24", 5, 300, NULL, "PTY 高", "5–300") \
    X(CFG_G_SSH_ITEM, "connect_timeout", CFG_T_DBL, CFG_UI_EDIT, CFG_F_NONE, "15", 0.1, 3600, NULL, "连接超时", "秒，0.1–3600") \
    X(CFG_G_SSH_ITEM, "keepalive", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "30", 0, 86400, NULL, "心跳", "秒，0 关闭，0–86400") \
    X(CFG_G_SSH_ITEM, "buttons", CFG_T_JSON, CFG_UI_JSON, CFG_F_JSON_ARRAY, "[]", 0, 0, NULL, "按钮", "统一按钮模型数组") \
    X(CFG_G_SSH_ITEM, "buffer_size", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "1048576", 65536, 1073741824, NULL, "日志环大小", "继承 default.buffer_size；65536–1GiB，向上取 2 的幂") \
    X(CFG_G_SSH_ITEM, "log_enabled", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "true", 0, 0, NULL, "磁盘日志", "继承 default.log_enabled") \
    X(CFG_G_SSH_ITEM, "log_dir", CFG_T_PATH, CFG_UI_EDIT, CFG_F_NONE, "logs", 0, 0, NULL, "日志目录", "继承 default.log_dir") \
    X(CFG_G_SSH_ITEM, "timestamp", CFG_T_BOOL, CFG_UI_CHECK, CFG_F_NONE, "false", 0, 0, NULL, "时间戳", "行首插入 13 列 [HH:MM:SS.d] ") \
    X(CFG_G_SSH_ITEM, "inbound_port", CFG_T_INT, CFG_UI_EDIT, CFG_F_NONE, "0", 0, 65535, NULL, "入站兼容端口", "兼容字段，共享入站网关下保持 0") \


/* 兼容保留：不再使用的旧分组 ID 对应的校验错误码 */
enum CfgValidateCode {
    CFG_VALID_OK = 0,
    CFG_VALID_ERR_JSON_PARSE = 1,
    CFG_VALID_ERR_TYPE = 2,
    CFG_VALID_ERR_RANGE = 3,
    CFG_VALID_ERR_OPTION = 4,
    CFG_VALID_ERR_IPV4 = 5,
    CFG_VALID_ERR_CIDR24 = 6,
    CFG_VALID_ERR_JSON_ARRAY = 7,
    CFG_VALID_ERR_CREDS = 8,
    CFG_VALID_ERR_STRUCT = 9,
    CFG_VALID_ERR_UNKNOWN = 10
} CfgValidateCode;

typedef struct CfgSchemaGroup {
    int id;
    const char *section;
    int gkind;
    const char *prefix;
    const char *label;
} CfgSchemaGroup;

typedef struct CfgSchemaField {
    int grp;
    const char *key;
    int type;
    int ui;
    unsigned flags;
    const char *defval;
    double minval;
    double maxval;
    const char *options;
    const char *label;
    const char *hint;
} CfgSchemaField;

#ifdef __cplusplus
extern "C" {
#endif

const CfgSchemaGroup *config_schema_groups(size_t *count);
const CfgSchemaField *config_schema_fields(size_t *count);
const CfgSchemaGroup *config_schema_find_group(int grp);
const CfgSchemaField *config_schema_find_field(int grp, const char *key);

int config_schema_is_ipv4(const char *text);
int config_schema_is_cidr24(const char *text);
int config_schema_option_has(const char *options, const char *value);
int config_schema_text_to_bool(const char *text);
int config_schema_parse_bool_strict(const char *text, int *out);

int config_schema_validate_value(const CfgSchemaField *field, const char *text,
                                 char *normalized, size_t normalized_cap,
                                 char *err, size_t errcap);

int config_schema_validate_config_json(const char *json_text, char *err, size_t errcap);

#ifdef __cplusplus
}
#endif

#endif /* SSH_BRIDGE_CONFIG_SCHEMA_H */
