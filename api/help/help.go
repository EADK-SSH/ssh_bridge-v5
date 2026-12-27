// Package help 生成机器可读帮助（设计文档 §3.7、§4.2、附录 E.14）。
//
// /operations 与 /api/help 均由同一份操作表派生：每个操作在 HTTP 层注册路由时
// 同时登记名称、方法、路径、说明与可直接复制的 curl 示例，避免多处手写漂移。
package help

import (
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
// 示例未显式给出时按实际 base_url（host:port）自动生成可直接复制的 curl 命令。
func Index(ops []Operation, hostIP string, httpPort int) map[string]any {
	list := make([]Operation, len(ops))
	copy(list, ops)
	examples := make([]Example, 0, len(ops))
	base := "http://127.0.0.1"
	if httpPort > 0 {
		base = "http://" + hostForURL(hostIP) + ":" + itoa(httpPort)
	}
	for _, o := range ops {
		curl := strings.TrimSpace(o.Example)
		if curl == "" {
			curl = autoCurl(o.Method, o.Path, base)
		}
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

func hostForURL(h string) string {
	if h == "" {
		return "127.0.0.1"
	}
	return h
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
