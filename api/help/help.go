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
// 示例未显式给出时按实际 base_url（host:port）生成可直接复制执行的 curl 命令；
// 带必填参数/请求体的操作使用内置可用示例，bearer 操作统一附带 Authorization 头占位。
func Index(ops []Operation, hostIP string, httpPort int) map[string]any {
	list := make([]Operation, len(ops))
	copy(list, ops)
	examples := make([]Example, 0, len(ops))
	base := "http://127.0.0.1"
	if httpPort > 0 {
		base = "http://" + net.JoinHostPort(cleanHost(hostIP), strconv.Itoa(httpPort))
	}
	for _, o := range ops {
		curl := buildExample(o, base)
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
		"ok":           true,
		"product":      version.Product,
		"display_name": version.DisplayName,
		"version":      version.Version,
		"base_url":     base,
		"auth_hint":    `require_token=true 时请设置 SSH_BRIDGE_TOKEN 环境变量并在请求头携带 Authorization: Bearer $SSH_BRIDGE_TOKEN；示例已预留该请求头，未启用鉴权时可忽略`,
		"operations":   list,
		"examples":     examples,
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
// {base} 在生成时替换为实际 base_url。示例统一由 buildExample 按 auth 追加鉴权头。
var curatedExamples = map[string]string{
	"status":            `curl -s "{base}/status?board=main"`,
	"channel_stats":     `curl -s "{base}/channel/stats?board=main"`,
	"log":               `curl -s "{base}/log?board=main&chars=4096"`,
	"log_download":      `curl -s "{base}/log/download?board=main"`,
	"agent_log":         `curl -s "{base}/agent/log?board=main&all=1"`,
	"agent_probe":       `curl -s "{base}/agent/probe?board=main"`,
	"agent_state":       `curl -s "{base}/agent/state?board=main"`,
	"agent_help":        `curl -s "{base}/agent-help?board=main&format=markdown"`,
	"channel_help":      `curl -s "{base}/agent-help/main"`,
	"actions":           `curl -s "{base}/actions?board=main"`,
	"relay_actions":     `curl -s "{base}/relay-actions?board=main"`,
	"tftp_files":        `curl -s "{base}/tftp/files?path="`,
	"tftp_abspath":      `curl -s "{base}/tftp/abspath?path=tmp"`,
	"tftp_download":     `curl -s "{base}/tftp/download?path=firmware.bin"`,
	"tftp_md5":          `curl -s "{base}/tftp/md5?path=firmware.bin"`,
	"tcp_forward_map":   `curl -s "{base}/tcp_forward/map?ip=192.168.1.100"`,
	"share_file":        `curl -s "{base}/share/readme.txt"`,
	"tftp_upload":       `curl -s -X POST --data-binary @firmware.bin "{base}/tftp/upload?path=firmware.bin&offset=0"`,
	"share_upload":      `curl -s -X POST -F "dir=common" -F "file=@firmware.bin" "{base}/share/upload"`,
	"lock":              expectJSON("{base}", "/lock", `{"board":"main","session_id":"agent-1","ttl_ms":60000}`),
	"unlock":            expectJSON("{base}", "/unlock", `{"board":"main","session_id":"agent-1"}`),
	"serial_open":       expectJSON("{base}", "/serial/open", `{"board":"main"}`),
	"serial_close":      expectJSON("{base}", "/serial/close", `{"board":"main"}`),
	"serial_break":      expectJSON("{base}", "/serial/break", `{"board":"main"}`),
	"serial_configure":  expectJSON("{base}", "/serial/configure", `{"board":"main","baudrate":115200}`),
	"serial_lines":      expectJSON("{base}", "/serial/lines", `{"board":"main","dtr":true,"rts":true}`),
	"channel_configure": expectJSON("{base}", "/channel/configure", `{"board":"main","timestamp":true,"encoding":"utf-8","persist":true}`),
	"reconnect":         expectJSON("{base}", "/reconnect", `{"board":"main"}`),
	"write":             expectJSON("{base}", "/write", `{"board":"main","data":"ls\r"}`),
	"command":           expectJSON("{base}", "/command", `{"board":"main","command":"uname -a"}`),
	"command_block":     expectJSON("{base}", "/command_block", `{"board":"main","command":"uname -a","timeout":2}`),
	"log_disk":          expectJSON("{base}", "/log/disk", `{"board":"main","enabled":true}`),
	"clear_log":         expectJSON("{base}", "/log/clear", `{"board":"main"}`),
	"agent_mark":        expectJSON("{base}", "/agent/mark", `{"board":"main"}`),
	"agent_exec":        expectJSON("{base}", "/agent/exec", `{"board":"main","command":"uname -a","timeout":30}`),
	"send_keys":         expectJSON("{base}", "/send_keys", `{"board":"main","keys":"<ctrl-c>"}`),
	"wait":              expectJSON("{base}", "/wait", `{"board":"main","mode":"text","pattern":"login:","timeout_ms":5000}`),
	"expect":            expectJSON("{base}", "/expect", `{"board":"main","steps":[{"wait":{"pattern":"login:","timeout_ms":5000},"send":{"text":"root\n"}}]}`),
	"resize":            expectJSON("{base}", "/resize", `{"board":"main","cols":120,"rows":40}`),
	"feedback":          expectJSON("{base}", "/feedback", `{"text":"hello"}`),
	"action":            expectJSON("{base}", "/action", `{"board":"main","id":"login"}`),
	"tftp_mkdir":        expectJSON("{base}", "/tftp/mkdir", `{"path":"tmp"}`),
	"tftp_delete":       expectJSON("{base}", "/tftp/delete", `{"path":"tmp/old.bin"}`),
	"tftp_rename":       expectJSON("{base}", "/tftp/rename", `{"from":"a.bin","to":"b.bin"}`),
	"send_file":         expectJSON("{base}", "/send_file", `{"board":"main","hex":"68656c6c6f","filename":"hello.txt","protocol":"xmodem"}`),
	"link_configure":    expectJSON("{base}", "/link/configure", `{"link":"link1","target_host":"192.168.1.10","target_port":22}`),
	"system_update":     expectJSON("{base}", "/system/update", `{"force":false}`),
}

func buildExample(o Operation, base string) string {
	curl := strings.TrimSpace(o.Example)
	if curl == "" {
		if tmpl, ok := curatedExamples[o.Name]; ok {
			curl = strings.ReplaceAll(tmpl, "{base}", base)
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
