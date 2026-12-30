package help

import (
	"net"
	"strconv"
	"strings"

	"ssh-bridge-v5/core/version"
)

// Operation 是一条公开操作的机器可读描述（/operations.operations[] 与 /api/help.operations[] 元素）。
type Operation struct {
	Name        string `json:"name"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Description string `json:"description"`
	Auth        string `json:"auth"`              // none | bearer（require_token=true 时需 Bearer Token；health/version 恒为 none）
	Example     string `json:"example,omitempty"` // 可直接复制执行的 curl 示例
}

// Example 是一条帮助示例。
type Example struct {
	Title  string `json:"title"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Curl   string `json:"curl"`
}

// Operations 返回 /operations 的响应体：对象包裹数组（G-A4：不得返回裸数组）。
func Operations(ops []Operation) map[string]any {
	list := make([]Operation, len(ops))
	copy(list, ops)
	return map[string]any{
		"operations": list,
		"count":      len(list),
	}
}

// Index 返回 /api/help 的响应体：机器可读帮助 + 可复制示例，与 /operations 同源。
// 未指定默认通道时保留 main/board 作为模板占位，供离线文档与单测使用。
func Index(ops []Operation, hostIP string, httpPort int) map[string]any {
	return IndexForChannel(ops, hostIP, httpPort, "main", "board")
}

// IndexForChannel 使用运行时默认通道（serial 用 board、ssh 用 link）生成示例。
// 示例未显式给出时按实际 base_url（host:port）生成可直接复制执行的 curl 命令；
// 带必填参数/请求体的操作使用内置可用示例，bearer 操作统一附带 Authorization 头占位。
func IndexForChannel(ops []Operation, hostIP string, httpPort int, channel, key string) map[string]any {
	channel = strings.TrimSpace(channel)
	if channel == "" {
		channel = "main"
	}
	key = strings.TrimSpace(key)
	if key != "link" {
		key = "board"
	}
	list := make([]Operation, len(ops))
	copy(list, ops)
	examples := make([]Example, 0, len(ops))
	base := "http://127.0.0.1"
	if httpPort > 0 {
		base = "http://" + net.JoinHostPort(cleanHost(hostIP), strconv.Itoa(httpPort))
	}
	for _, o := range ops {
		curl := buildExample(o, base, channel, key)
		if curl == "" {
			continue
		}
		examples = append(examples, Example{
			Title:  o.Name,
			Method: firstMethod(o.Method),
			Path:   o.Path,
			Curl:   curl,
		})
	}
	return map[string]any{
		"ok":               true,
		"product":          version.Product,
		"display_name":     version.DisplayName,
		"version":          version.Version,
		"base_url":         base,
		"examples_channel": channel,
		"examples_key":     key,
		"examples_note":    "示例已填入当前默认通道；含 <...> 的字段（如按钮 id、BASE64）请按 /agent/probe、/actions 或实际文件替换后再执行。",
		"auth_hint":        `require_token=true 时请设置 SSH_BRIDGE_TOKEN 环境变量并在请求头携带 Authorization: Bearer $SSH_BRIDGE_TOKEN；示例已预留该请求头，未启用鉴权时可忽略`,
		"operations":       list,
		"examples":         examples,
	}
}

func firstMethod(m string) string {
	if i := strings.IndexByte(m, '/'); i >= 0 {
		return m[:i]
	}
	return m
}

// expectJSON 用单引号包裹 JSON 请求体，保留 JSON 转义字符，供 sh/bash 直接复制执行。
func expectJSON(base, path, body string) string {
	return `curl -s -X POST "{base}` + path + `" -H "Content-Type: application/json" -d '` + body + `'`
}

// curatedExamples 为带必填参数、请求体或特殊载荷的公开操作提供最小可用 curl 模板；
// {base} 替换为实际 base_url，{key}/{ch} 替换为默认通道参数键（board/link）与通道名。
// 示例统一由 buildExample 按 auth 追加鉴权头。
var curatedExamples = map[string]string{
	"status":            `curl -s "{base}/status?{key}={ch}"`,
	"channel_stats":     `curl -s "{base}/channel/stats?{key}={ch}"`,
	"log":               `curl -s "{base}/log?{key}={ch}&chars=4096"`,
	"log_download":      `curl -s "{base}/log/download?{key}={ch}"`,
	"agent_log":         `curl -s "{base}/agent/log?{key}={ch}&all=1"`,
	"agent_probe":       `curl -s "{base}/agent/probe?{key}={ch}"`,
	"agent_state":       `curl -s "{base}/agent/state?{key}={ch}"`,
	"agent_help":        `curl -s "{base}/agent-help?{key}={ch}&format=md"`,
	"channel_help":      `curl -s "{base}/agent-help/{ch}"`,
	"actions":           `curl -s "{base}/actions?{key}={ch}"`,
	"relay_actions":     `curl -s "{base}/relay-actions?{key}={ch}"`,
	"tftp_files":        `curl -s "{base}/tftp/files?path="`,
	"tftp_abspath":      `curl -s "{base}/tftp/abspath?path=skills"`,
	"tftp_download":     `curl -s "{base}/tftp/download?path=skills/ssh-bridge-http-api.md"`,
	"tftp_md5":          `curl -s "{base}/tftp/md5?path=skills/ssh-bridge-http-api.md"`,
	"tcp_forward_map":   `curl -s "{base}/tcp_forward/map?ip=192.168.1.100"`,
	"share_file":        `curl -s "{base}/share/tools/eadk_board.md"`,
	"tftp_upload":       `curl -s -X POST --data-binary @eadk_board.py "{base}/tftp/upload?path={ch}/eadk_board.py&offset=0"`,
	"share_upload":      `curl -s -X POST -F "dir=common" -F "file=@eadk_board.py" "{base}/share/upload"`,
	"lock":              expectJSON("{base}", "/lock", `{"{key}":"{ch}","session_id":"agent-1","ttl_ms":60000}`),
	"unlock":            expectJSON("{base}", "/unlock", `{"{key}":"{ch}","session_id":"agent-1"}`),
	"serial_open":       expectJSON("{base}", "/serial/open", `{"{key}":"{ch}"}`),
	"serial_close":      expectJSON("{base}", "/serial/close", `{"{key}":"{ch}"}`),
	"serial_break":      expectJSON("{base}", "/serial/break", `{"{key}":"{ch}"}`),
	"serial_configure":  expectJSON("{base}", "/serial/configure", `{"{key}":"{ch}","baudrate":115200}`),
	"serial_lines":      expectJSON("{base}", "/serial/lines", `{"{key}":"{ch}","dtr":true,"rts":true}`),
	"channel_configure": expectJSON("{base}", "/channel/configure", `{"{key}":"{ch}","timestamp":true,"encoding":"utf-8","persist":true}`),
	"reconnect":         expectJSON("{base}", "/reconnect", `{"{key}":"{ch}"}`),
	"write":             expectJSON("{base}", "/write", `{"{key}":"{ch}","data":"ls\r"}`),
	"command":           expectJSON("{base}", "/command", `{"{key}":"{ch}","command":"uname -a"}`),
	"command_block":     expectJSON("{base}", "/command_block", `{"{key}":"{ch}","command":"uname -a","timeout":2}`),
	"log_disk":          expectJSON("{base}", "/log/disk", `{"{key}":"{ch}","enabled":true}`),
	"log_named":         expectJSON("{base}", "/log/named", `{"{key}":"{ch}","action":"start","name":"<日志名称>","description":"<这段操作的描述>"}`),
	"clear_log":         expectJSON("{base}", "/log/clear", `{"{key}":"{ch}"}`),
	"agent_mark":        expectJSON("{base}", "/agent/mark", `{"{key}":"{ch}"}`),
	"agent_exec":        expectJSON("{base}", "/agent/exec", `{"{key}":"{ch}","command":"uname -a","timeout":30}`),
	"send_keys":         expectJSON("{base}", "/send_keys", `{"{key}":"{ch}","keys":"<c-c>","once":true}`),
	"wait":              expectJSON("{base}", "/wait", `{"{key}":"{ch}","mode":"idle","idle_ms":300,"min_bytes":1,"timeout_ms":5000}`),
	"expect":            expectJSON("{base}", "/expect", `{"{key}":"{ch}","steps":[{"wait":{"mode":"state","target":"shell","timeout_ms":5000},"send":{"text":"\r"}}]}`),
	"resize":            expectJSON("{base}", "/resize", `{"{key}":"{ch}","cols":120,"rows":40}`),
	"feedback":          expectJSON("{base}", "/feedback", `{"text":"hello"}`),
	"action":            expectJSON("{base}", "/action", `{"{key}":"{ch}","id":"<按钮id>"}`),
	"tftp_mkdir":        expectJSON("{base}", "/tftp/mkdir", `{"path":"tmp"}`),
	"tftp_delete":       expectJSON("{base}", "/tftp/delete", `{"path":"tmp/old.bin"}`),
	"tftp_rename":       expectJSON("{base}", "/tftp/rename", `{"from":"a.bin","to":"b.bin"}`),
	"send_file":         expectJSON("{base}", "/send_file", `{"{key}":"{ch}","hex":"0d","filename":"newline.bin","protocol":"raw"}`),
	"link_configure":    expectJSON("{base}", "/link/configure", `{"link":"link1","target_host":"192.168.1.10","target_port":22}`),
	"system_update":     expectJSON("{base}", "/system/update", `{"force":false}`),
}

func buildExample(o Operation, base, channel, key string) string {
	curl := strings.TrimSpace(o.Example)
	if curl == "" {
		if tmpl, ok := curatedExamples[o.Name]; ok {
			curl = strings.ReplaceAll(tmpl, "{base}", base)
			curl = strings.ReplaceAll(curl, "{ch}", channel)
			curl = strings.ReplaceAll(curl, "{key}", key)
		} else {
			curl = autoCurl(o.Method, o.Path, base)
		}
	}
	if curl == "" {
		return ""
	}
	if o.Auth == "bearer" && !strings.Contains(curl, "Authorization:") {
		const flag = `-H "Authorization: Bearer $SSH_BRIDGE_TOKEN" `
		if strings.HasPrefix(curl, "curl -s ") {
			curl = "curl -s " + flag + strings.TrimPrefix(curl, "curl -s ")
		} else if strings.HasPrefix(curl, "curl ") {
			curl = "curl " + flag + strings.TrimPrefix(curl, "curl ")
		}
	}
	return curl
}

// autoCurl 按方法+路径生成可直接复制执行的 curl 示例。
func autoCurl(method, path, base string) string {
	switch firstMethod(method) {
	case "GET":
		return "curl -s " + base + path
	case "POST":
		return "curl -s -X POST " + base + path
	default:
		return "curl -s " + base + path
	}
}

// cleanHost 去掉空白与 IPv6 方括号，保证 net.JoinHostPort 产出合法的 host:port。
func cleanHost(h string) string {
	h = strings.TrimSpace(h)
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if h == "" {
		return "127.0.0.1"
	}
	return h
}
