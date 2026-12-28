// genschema 从 api/schema 的单一真源生成桌面端 C 头文件 include/config_schema.h。
// 用法：go run ./tools/genschema
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ssh-bridge-v5/api/schema"
)

type idMap struct {
	id      string
	section string
	kind    string
	prefix  string
	label   string
}

func cstr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(fmt.Sprintf(`\x%02x`, r))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func main() {
	all := schema.All(schema.Env{OS: "windows", SerialDeviceDefault: "COM5"})
	// 保持 v4 桌面端的页签划分：default 拆分基础字段与旧模板字段。
	groups := []idMap{
		{"CFG_G_DEFAULT_BASE", "default", "CFG_GK_OBJECT", "default", "默认与运行"},
		{"CFG_G_DEFAULT_TPL", "default", "CFG_GK_OBJECT", "default_tpl", "默认通道模板"},
		{"CFG_G_WEB", "web", "CFG_GK_OBJECT", "web", "Web 页面"},
		{"CFG_G_AGENT", "agent", "CFG_GK_OBJECT", "agent", "Agent 接入"},
		{"CFG_G_INBOUND", "inbound_ssh", "CFG_GK_OBJECT", "inbound_ssh", "共享入站 SSH"},
		{"CFG_G_TFTP", "tftp", "CFG_GK_OBJECT", "tftp", "TFTP 文件服务"},
		{"CFG_G_NFS", "nfs", "CFG_GK_OBJECT", "nfs", "NFS 文件服务"},
		{"CFG_G_BOARD_NET", "board_net", "CFG_GK_OBJECT", "board_net", "板卡网段"},
		{"CFG_G_AGENT_NET", "agent_net", "CFG_GK_OBJECT", "agent_net", "Agent 网段"},
		{"CFG_G_TCP_FORWARD", "tcp_forward", "CFG_GK_OBJECT", "tcp_forward", "板网 TCP 转发"},
		{"CFG_G_TUNNEL", "tunnel", "CFG_GK_OBJECT", "tunnel", "Tunnel 内网穿透"},
		{"CFG_G_SHARE", "share", "CFG_GK_OBJECT", "share", "共享目录"},
		{"CFG_G_DISCOVERY", "discovery", "CFG_GK_OBJECT", "discovery", "设备发现"},
		{"CFG_G_RELAY_ITEM", "relays", "CFG_GK_NAMED_MAP", "relay", "继电器"},
		{"CFG_G_BOARD_ITEM", "boards", "CFG_GK_NAMED_MAP", "board", "串口通道"},
		{"CFG_G_SSH_ITEM", "ssh", "CFG_GK_NAMED_MAP", "ssh", "SSH Link"},
	}

	var b bytes.Buffer
	b.WriteString(`/*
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
`)
	for _, g := range groups {
		fmt.Fprintf(&b, "    X(%s, %s, %s, %s, %s) \\\n", g.id, cstr(g.section), g.kind, cstr(g.prefix), cstr(g.label))
	}
	b.WriteString("\n#define CFG_SCHEMA_FIELDS(X) \\\n")

	for _, grp := range all {
		var gid idMap
		found := false
		// default 分组按字段拆分到基础/模板两个页签。
		var baseFields, tplFields []schema.Field
		switch grp.Group {
		case "default":
			for _, f := range grp.Fields {
				key := strings.TrimPrefix(f.Path, "default.")
				if key == "discoverable" || key == "serial_device" || key == "baudrate" || key == "databits" ||
					key == "parity" || key == "stopbits" || key == "flowcontrol" || key == "dtr" || key == "rts" ||
					key == "line_ending" || key == "encoding" || key == "auto_open" || key == "timestamp" ||
					key == "connect_timeout" || key == "keepalive" {
					tplFields = append(tplFields, f)
				} else {
					baseFields = append(baseFields, f)
				}
			}
		default:
			for _, g := range groups {
				if g.section == grp.Group {
					gid = g
					found = true
					break
				}
			}
			if !found {
				panic("no group mapping for " + grp.Group)
			}
		}
		emitFields := func(g idMap, fields []schema.Field) {
			fmt.Fprintf(&b, "    /* ===== %s ===== */ \\\n", g.section)
			for _, f := range fields {
				key := f.Path
				if strings.HasPrefix(key, g.section+".") {
					key = strings.TrimPrefix(key, g.section+".")
				}
				if strings.HasPrefix(key, "*.") {
					key = strings.TrimPrefix(key, "*.")
				}
				t := "CFG_T_STR"
				ui := "CFG_UI_EDIT"
				flags := []string{}
				switch f.Type {
				case "secret":
					t, ui = "CFG_T_SECRET", "CFG_UI_PASS"
				case "path":
					t = "CFG_T_PATH"
				case "int":
					t = "CFG_T_INT"
					if key == "baudrate" {
						ui = "CFG_UI_COMBO_EDIT"
					}
				case "double":
					t = "CFG_T_DBL"
				case "bool":
					t, ui = "CFG_T_BOOL", "CFG_UI_CHECK"
				case "enum":
					t, ui = "CFG_T_ENUM", "CFG_UI_COMBO"
				case "json":
					t, ui = "CFG_T_JSON", "CFG_UI_JSON"
					if grp.Group == "default" && key == "login_credentials" {
						// 桌面端配置中心对该字段沿用“每行 用户名:密码”的多行编辑控件。
						t, ui = "CFG_T_CREDS", "CFG_UI_MULTI"
					}
				case "str":
				default:
					panic("unknown type " + f.Type)
				}
				if f.Restart {
					// 桌面端没有单独的“需重启”标记位，重启提示已写入 help 文本。
				}
				if key == "http_port" && grp.Group == "default" {
					flags = append(flags, "CFG_F_MIRROR_WEB")
				}
				if key == "bind_ip" || key == "host_ip" || key == "listen_ip" {
					flags = append(flags, "CFG_F_IPV4")
				}
				if key == "cidr" || key == "board_cidr" {
					flags = append(flags, "CFG_F_CIDR24")
				}
				if key == "export_alias" && grp.Group == "nfs" {
					flags = append(flags, "CFG_F_NFS_ALIAS")
				}
				if f.Type == "json" && t != "CFG_T_CREDS" {
					flags = append(flags, "CFG_F_JSON_ARRAY")
				}
				if len(flags) == 0 {
					flags = append(flags, "CFG_F_NONE")
				}
				def := ""
				switch v := f.Default.(type) {
				case nil:
					def = ""
				case string:
					def = v
				case bool:
					if v {
						def = "true"
					} else {
						def = "false"
					}
				case float64:
					def = fmt.Sprintf("%g", v)
				case int:
					def = fmt.Sprintf("%d", v)
				case int64:
					def = fmt.Sprintf("%d", v)
				default:
					def = jsonText(v)
				}
				opts := ""
				if len(f.Enum) > 0 {
					opts = strings.Join(f.Enum, "|")
				} else if key == "baudrate" {
					opts = "9600|19200|38400|57600|115200|230400|460800|921600|1000000|1500000|2000000|3000000"
				} else if key == "databits" {
					opts = "5|6|7|8"
				} else if key == "stopbits" {
					opts = "1|1.5|2"
				}
				minv, maxv := 0.0, 0.0
				if f.Min != nil {
					minv = *f.Min
				}
				if f.Max != nil {
					maxv = *f.Max
				}
				optC := "NULL"
				if opts != "" {
					optC = cstr(opts)
				}
				fmt.Fprintf(&b, "    X(%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s) \\\n",
					g.id, cstr(key), t, ui, strings.Join(flags, " | "), cstr(def),
					fmtNum(minv), fmtNum(maxv), optC, cstr(f.Label), cstr(f.Help))
			}
		}
		if grp.Group == "default" {
			emitFields(groups[0], baseFields)
			emitFields(groups[1], tplFields)
		} else {
			emitFields(gid, grp.Fields)
		}
	}

	b.WriteString(`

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
`)

	out := filepath.Join("desktop", "include", "config_schema.h")
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	if err := os.WriteFile(out, b.Bytes(), 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s\n", out)
}

func fmtNum(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%g", v)
}
