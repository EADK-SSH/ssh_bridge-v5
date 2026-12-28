package httpapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"ssh-bridge-v5/api/help"
	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/version"
)

var webPages = []struct{ Path, Page, Title string }{
	{"/", "dashboard", "SSH Bridge · 控制台"},
	{"/config", "config", "配置中心 · SSH Bridge"},
	{"/tftp", "tftp", "TFTP / Share · SSH Bridge"},
	{"/tftp/", "tftp", "TFTP / Share · SSH Bridge"},
	{"/share", "share", "Share 浏览 · SSH Bridge"},
	{"/share/", "share", "Share 浏览 · SSH Bridge"},
	{"/nfs", "nfs", "NFS · SSH Bridge"},
	{"/nfs/", "nfs", "NFS · SSH Bridge"},
	{"/tcp-forward", "tcp-forward", "TCP 转发 · SSH Bridge"},
	{"/tcp-forward/", "tcp-forward", "TCP 转发 · SSH Bridge"},
	{"/tcp_forward", "tcp-forward", "TCP 转发 · SSH Bridge"},
	{"/tcp_forward/", "tcp-forward", "TCP 转发 · SSH Bridge"},
	{"/tunnel", "tunnel", "Tunnel · SSH Bridge"},
	{"/tunnel/", "tunnel", "Tunnel · SSH Bridge"},
	{"/relay", "relay", "继电器 · SSH Bridge"},
	{"/relay/", "relay", "继电器 · SSH Bridge"},
	{"/board-actions", "board-actions", "板卡按钮 · SSH Bridge"},
	{"/board-actions/", "board-actions", "板卡按钮 · SSH Bridge"},
	{"/button-script", "button-script", "按钮脚本 · SSH Bridge"},
	{"/button-script/", "button-script", "按钮脚本 · SSH Bridge"},
	{"/button-script.html", "button-script", "按钮脚本 · SSH Bridge"},
}

func (s *Server) webEnabled() bool {
	if s.opts.Store == nil {
		return true
	}
	web := s.opts.Store.Section("web")
	if v, ok := web["enable"].(bool); ok {
		return v
	}
	return true
}

func isWebPagePath(p string) bool {
	for _, pg := range webPages {
		if pg.Path == p {
			return true
		}
	}
	return false
}

// isBrowserNav 判断请求是否来自浏览器地址栏导航（与 handleAgentHelp 的页面壳判定一致）。
func isBrowserNav(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Mode")), "navigate") ||
		strings.TrimSpace(r.Header.Get("Upgrade-Insecure-Requests")) == "1"
}

func (s *Server) registerWebRoutes() {
	for _, pg := range webPages {
		pg := pg
		s.rt.Handle(http.MethodGet, pg.Path, func(w http.ResponseWriter, r *http.Request) {
			if !s.webEnabled() {
				drainBody(r)
				WriteError(w, http.StatusNotFound, "not found")
				return
			}
			s.writeWebShell(w, r, pg.Page, pg.Title)
		})
	}
	s.rt.HandlePrefix("/webui/", s.handleWebUI)
	s.rt.HandlePrefix("/agent-help/", func(w http.ResponseWriter, r *http.Request) { s.handleHelpDynamic(w, r, "/agent-help/") })
	s.rt.HandlePrefix("/help/", func(w http.ResponseWriter, r *http.Request) { s.handleHelpDynamic(w, r, "/help/") })
	s.rt.HandlePrefix("/docs/", func(w http.ResponseWriter, r *http.Request) { s.handleHelpDynamic(w, r, "/docs/") })
}

func (s *Server) writeWebShell(w http.ResponseWriter, r *http.Request, page, title string) {
	shell := ""
	if s.opts.ShellHTML != nil {
		shell = s.opts.ShellHTML()
	}
	pageHTML := strings.ReplaceAll(shell, "__TITLE__", html.EscapeString(title))
	pageHTML = strings.ReplaceAll(pageHTML, "__PAGE__", page)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self' ws: wss:; img-src 'self' data:")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, pageHTML)
	}
}

func contentTypeFor(name string) string {
	switch {
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".js"):
		return "application/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(name, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".md"):
		return "text/markdown; charset=utf-8"
	case strings.HasSuffix(name, ".py"):
		return "text/x-python; charset=utf-8"
	}
	return "application/octet-stream"
}

func (s *Server) handleWebUI(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		drainBody(r)
		WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.webEnabled() {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	raw := strings.TrimPrefix(r.URL.Path, "/webui/")
	if raw == "" || strings.Contains(raw, "..") || strings.ContainsAny(raw, "\\\x00") {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	// 允许单层静态文件名，以及 themes/<主题ID>.css 独立主题样式（每个主题一份 CSS）。
	if strings.Contains(raw, "/") {
		parts := strings.Split(raw, "/")
		if len(parts) != 2 || parts[0] != "themes" || !strings.HasSuffix(parts[1], ".css") ||
			!schema.IsValidTheme(strings.TrimSuffix(parts[1], ".css")) {
			WriteError(w, http.StatusNotFound, "not found")
			return
		}
	}
	if s.opts.WebFS == nil {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	data, err := fs.ReadFile(s.opts.WebFS, raw)
	if err != nil {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", contentTypeFor(raw))
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && len(data) > 512 {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(data)
		_ = zw.Close()
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Vary", "Accept-Encoding")
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(buf.Bytes())
		}
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// ---------- Token 鉴权 ----------

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 过期停用：除 /health、/version、/system/update* 与静态页面/资源外全部 403 api_disabled
		if version.Expired(s.opts.Now()) && !expiredExemptPath(r.URL.Path) {
			s.writeAPIDisabled(w, r)
			return
		}
		if s.opts.Store != nil {
			web := s.opts.Store.Section("web")
			req, _ := web["require_token"].(bool)
			token, _ := web["token"].(string)
			token = strings.TrimSpace(token)
			if req {
				p := r.URL.Path
				navShell := r.URL.RawQuery == "" && isBrowserNav(r) &&
					(p == "/agent-help" || p == "/help" || p == "/docs")
				exempt := p == "/health" || p == "/version" || strings.HasPrefix(p, "/webui/") || isWebPagePath(p) || navShell
				if !exempt {
					got := ""
					if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "Bearer ") {
						got = strings.TrimSpace(a[7:])
					}
					if got == "" {
						got = r.URL.Query().Get("token")
					}
					if token == "" || got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
						_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
						WriteError(w, http.StatusUnauthorized, "unauthorized")
						return
					}
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- /resize ----------

func (s *Server) handleResize(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	cols, okCols := jsonIntInRange(m["cols"], 1, 1<<30)
	if !okCols {
		WriteError(w, http.StatusBadRequest, "cols/rows required")
		return
	}
	rows, okRows := jsonIntInRange(m["rows"], 1, 1<<30)
	if !okRows {
		WriteError(w, http.StatusBadRequest, "cols/rows required")
		return
	}
	ch, _, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if ch.IsLink() {
		// SSH Link：向远端 PTY 发送 window-change，时间戳开启时扣除 13 列前缀。
		if _, _, err := ch.ResizeLink(cols, rows, ch.Spec().Timestamp); err != nil {
			WriteError(w, http.StatusServiceUnavailable, "resize failed")
			return
		}
		WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
		return
	}
	st := ch.Status()
	if running, _ := st["running"].(bool); !running {
		WriteError(w, http.StatusServiceUnavailable, "bridge is not running")
		return
	}
	// 串口通道：只确认在线，不向板端写任何字节，也不改变固定 80 列网格。
	if connected, _ := st["connected"].(bool); !connected {
		WriteError(w, http.StatusServiceUnavailable, "resize failed")
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(st))
}

// ---------- /ui_settings ----------

func syncUILang(out map[string]any) map[string]any {
	lang, _ := out["lang"].(string)
	loc, _ := out["locale"].(string)
	if lang == "" && loc != "" {
		lang = loc
	}
	if lang == "" {
		lang = "zh-CN"
	}
	out["lang"] = lang
	out["locale"] = lang
	if _, ok := out["macros"].([]any); !ok {
		out["macros"] = []any{}
	}
	return out
}

func validUILang(s string) bool {
	switch s {
	case "zh-CN", "zh", "en", "en-US":
		return true
	}
	return false
}

func cleanMacros(v any) ([]any, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) > 64 {
		return nil, false
	}
	out := make([]any, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, false
		}
		name, ok := m["name"].(string)
		name = strings.TrimSpace(name)
		if !ok || name == "" || len([]rune(name)) > 64 || strings.ContainsRune(name, '\x00') {
			return nil, false
		}
		entry := map[string]any{"name": name}
		hasPayload := false
		for _, k := range []string{"text", "keys"} {
			if raw, exists := m[k]; exists && raw != nil {
				sv, ok := raw.(string)
				if !ok || strings.ContainsRune(sv, '\x00') {
					return nil, false
				}
				limit := 4096
				if k == "keys" {
					limit = 256
				}
				if len(sv) > limit {
					return nil, false
				}
				if sv != "" {
					hasPayload = true
				}
				entry[k] = sv
			}
		}
		if !hasPayload {
			return nil, false
		}
		out = append(out, entry)
	}
	return out, true
}

func (s *Server) handleUISettings(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	if r.Method == http.MethodGet {
		WriteJSON(w, http.StatusOK, syncUILang(s.opts.Store.UISettings()))
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	patch := map[string]any{}
	if v, exists := m["theme"]; exists {
		id, ok := v.(string)
		if !ok || !schema.IsValidTheme(id) {
			WriteError(w, http.StatusBadRequest, "invalid theme")
			return
		}
		patch["theme"] = id
	}
	langSet := ""
	for _, k := range []string{"lang", "locale"} {
		if v, exists := m[k]; exists {
			sv, ok := v.(string)
			if !ok || !validUILang(sv) {
				WriteError(w, http.StatusBadRequest, "invalid lang")
				return
			}
			if langSet != "" && langSet != sv {
				WriteError(w, http.StatusBadRequest, "invalid lang")
				return
			}
			langSet = sv
		}
	}
	if langSet != "" {
		patch["lang"] = langSet
		patch["locale"] = langSet
	}
	if v, exists := m["nav_open"]; exists {
		sv, ok := v.(string)
		if !ok || (sv != "blank" && sv != "same" && sv != "browser") {
			WriteError(w, http.StatusBadRequest, "invalid nav_open")
			return
		}
		patch["nav_open"] = sv
	}
	if v, exists := m["density"]; exists {
		sv, ok := v.(string)
		if !ok || (sv != "comfortable" && sv != "compact") {
			WriteError(w, http.StatusBadRequest, "invalid density")
			return
		}
		patch["density"] = sv
	}
	if v, exists := m["macros"]; exists {
		clean, ok := cleanMacros(v)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid macros")
			return
		}
		patch["macros"] = clean
	}
	now := s.opts.Now().UTC()
	cur := s.opts.Store.UISettings()
	if prevStr, _ := cur["updated_at"].(string); prevStr != "" {
		if prev, err := time.Parse(time.RFC3339Nano, prevStr); err == nil && !now.After(prev) {
			now = prev.Add(time.Millisecond)
		}
	}
	// 固定 9 位小数 UTC，保证字符串序与时间序一致且为合法 RFC3339。
	stamp := now.Format("2006-01-02T15:04:05.000000000Z")
	if err := s.opts.Store.UpdateUISettings(patch, stamp); err != nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return
	}
	WriteJSON(w, http.StatusOK, syncUILang(s.opts.Store.UISettings()))
}

// ---------- /feedback ----------

func (s *Server) handleFeedback(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	text, _ := m["text"].(string)
	if strings.TrimSpace(text) == "" {
		WriteError(w, http.StatusBadRequest, "text required")
		return
	}
	if len(text) > 1800 {
		WriteError(w, http.StatusBadRequest, "text too long")
		return
	}
	kind, _ := m["kind"].(string)
	switch kind {
	case "消息", "建议", "问题", "功能":
	default:
		kind = "消息"
	}
	contact, _ := m["contact"].(string)
	contact = strings.TrimSpace(contact)
	if len(contact) > 256 || strings.ContainsAny(contact, "\r\n\x00") || !utf8.ValidString(contact) {
		WriteError(w, http.StatusBadRequest, "invalid contact")
		return
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	content := fmt.Sprintf("[%s][%s] %s", host, kind, text)
	if contact != "" {
		content += " | 联系:" + contact
	}
	url := strings.TrimSpace(os.Getenv("SSH_BRIDGE_FEISHU_WEBHOOK"))
	if url == "" {
		url = strings.TrimSpace(os.Getenv("EADK_FEISHU_WEBHOOK"))
	}
	if url == "" {
		WriteError(w, http.StatusBadGateway, "feishu send failed")
		return
	}
	payload, _ := json.Marshal(map[string]any{"msg_type": "text", "content": map[string]any{"text": content}})
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		WriteError(w, http.StatusBadGateway, "feishu send failed")
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		WriteError(w, http.StatusBadGateway, "feishu send failed")
		return
	}
	var parsed map[string]any
	_ = json.Unmarshal(body, &parsed)
	okCode := false
	for _, k := range []string{"code", "StatusCode"} {
		if f, ok := parsed[k].(float64); ok && f == 0 {
			okCode = true
		}
	}
	if !okCode {
		WriteError(w, http.StatusBadGateway, "feishu send failed")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- Agent 手册 / 帮助 ----------

const buttonScriptHelp = `# 按钮脚本语法（button_script.md）

按钮动作脚本支持 Lua 与简单 DSL，脚本长度不超过 32 KiB，墙钟超时 180 秒。

- Lua 脚本第一行必须为 ` + "`--lua`" + ` 或 ` + "`#!lua`" + `。
- DSL 每行一条指令：` + "`write <text>`" + `、` + "`send_keys <keys>`" + `、` + "`wait <pattern>`" + `、` + "`msleep <ms>`" + `（0–120000）。
- 串口/SSH 通道均可执行；脚本在服务端运行，日志与错误写入操作事件。

示例（Lua）：
    --lua
    eadk.write("help\r")
    eadk.wait("=>", 3000)
`

const boardCLIHelp = `# eadk_board.py 板卡 CLI 说明（eadk_board.md）

零依赖 Python 3 脚本，通过 HTTP 调用 ssh-bridge-v5。
直接下载脚本（附响应文件名）：

    curl -OJ http://127.0.0.1:18081/share/tools/eadk_board.py

或指定保存名：

    curl -fsS -o eadk_board.py http://127.0.0.1:18081/share/tools/eadk_board.py

通道命令示例：

    python eadk_board.py --url http://127.0.0.1:18081 status
    python eadk_board.py --url http://127.0.0.1:18081 ports
    python eadk_board.py --url http://127.0.0.1:18081 --board SER_A log --chars 4096
    python eadk_board.py --url http://127.0.0.1:18081 --board SER_A command "uname -a"
    python eadk_board.py --url http://127.0.0.1:18081 --board SER_A write "ls\\r"
    python eadk_board.py --url http://127.0.0.1:18081 --board SER_A probe
    python eadk_board.py --url http://127.0.0.1:18081 --session agent-1 --board SER_A lock --ttl 60000
    python eadk_board.py --url http://127.0.0.1:18081 --session agent-1 --board SER_A unlock

鉴权：require_token=true 时每个请求都需携带令牌，HTTP 头 Authorization: Bearer <token>
（脚本用 --token 传入），也可以 URL 参数 ?token=<token>。
Agent 独占锁通过 --session 传入 X-Agent-Session 会话标识。
`

// BoardCLIAssets 返回预置板卡 CLI 的说明与脚本内容，供发布打包写入 share/tools/。
func BoardCLIAssets() (md, py string) { return boardCLIHelp, boardCLIPy }

const boardCLIPy = `#!/usr/bin/env python3
"""eadk_board.py — ssh-bridge-v5 零依赖板卡 CLI（仅标准库）。"""
import argparse, json, sys, urllib.request, urllib.error

def call(args, method, path, body=None, headers=None):
    url = args.url.rstrip("/") + path
    h = dict(headers or {})
    if args.token:
        h["Authorization"] = "Bearer " + args.token
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        h["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, method=method, headers=h)
    try:
        with urllib.request.urlopen(req, timeout=args.timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()

def main():
    p = argparse.ArgumentParser(description="ssh-bridge-v5 board CLI")
    p.add_argument("--url", default="http://127.0.0.1:18081")
    p.add_argument("--token", default="")
    p.add_argument("--session", default="")
    p.add_argument("--board", default="")
    p.add_argument("--timeout", type=float, default=30.0)
    sub = p.add_subparsers(dest="cmd", required=True)
    sub.add_parser("status")
    sub.add_parser("ports")
    for name in ("log", "write", "command", "lock", "unlock", "probe"):
        sp = sub.add_parser(name)
        if name == "log":
            sp.add_argument("--chars", type=int, default=4096)
        if name in ("write", "command"):
            sp.add_argument("text")
        if name == "lock":
            sp.add_argument("--ttl", type=int, default=60000)
    a = p.parse_args()
    headers = {}
    if a.session:
        headers["X-Agent-Session"] = a.session
    if a.cmd in ("status", "ports", "log", "probe") or (a.cmd in ("lock", "unlock") and not a.board):
        r = call(a, "GET", "/" + ("serial/ports" if a.cmd == "ports" else ("agent/probe" if a.cmd == "probe" else ("log?board=" + a.board + "&chars=" + str(getattr(a, "chars", 4096)) if a.cmd == "log" else a.cmd))), headers=headers)
    elif a.cmd in ("lock", "unlock"):
        body = {"board": a.board, "session_id": a.session or "cli"}
        if a.cmd == "lock":
            body["ttl_ms"] = a.ttl
        r = call(a, "POST", "/" + a.cmd, body, headers)
    else:
        path = "/write" if a.cmd == "write" else "/command"
        key = "data" if a.cmd == "write" else "command"
        body = {"board": a.board, key: a.text}
        if a.session:
            body["session_id"] = a.session
        r = call(a, "POST", path, body, headers)
    sys.stdout.write(r[1].decode("utf-8", "replace"))
    if r[0] >= 400:
        if r[0] == 403 and b"api_disabled" in r[1]:
            sys.exit(2)
        sys.exit(1)

if __name__ == "__main__":
    main()
`

func (s *Server) baseURL(r *http.Request) string {
	host := r.Host
	if host == "" {
		host = fmt.Sprintf("127.0.0.1:%d", s.opts.HTTPPort)
	}
	return "http://" + host
}

func helpMarkdown(ops []help.Operation, channel, base string) string {
	var b strings.Builder
	b.WriteString("# SSH Bridge v5 Agent 手册\n\n")
	b.WriteString("SOFTWARE: ssh-bridge-v5。全部能力通过 HTTP/WebSocket 暴露，无需网页或桌面即可完成串口控制与日志取证。\n\n")
	b.WriteString("## 核心概念\n\n")
	b.WriteString("- 通道寻址：`board=<串口名>` 或 `link=<SSH Link 名>`，二选一必须给；响应字段 `board` 回显通道名。\n")
	b.WriteString("- Agent 租约锁：`POST /lock` 使用 `X-Agent-Session`（或 body `session_id`）获取；持锁后其他 SID 的受锁写入口返回 423（附 `expires_in_ms`）；人类网页/入站 SSH 键入、`/write` 无 SID、`/resize`、`/log/disk`、`/config/*` 等永不被拦。\n")
	b.WriteString("- 日志游标：`/log` 的 `X-Log-Epoch` + `X-Log-Total` 是绝对坐标；增量读取使用 `?since=&epoch=`；软清递增 epoch。\n")
	b.WriteString("- 等待与序列：优先用 `/wait`（text/state/idle）与 `/expect` 代替固定 sleep；超时返回 200 且 `timed_out:true`。\n")
	b.WriteString("- 鉴权：`web.require_token=true` 时业务接口需 `Authorization: Bearer <token>`；`/health`、`/version` 与静态页面无需 Token。\n\n")
	b.WriteString("## 网络概念对照（三者不要混淆）\n\n")
	b.WriteString("| 概念 | 方向 | 用途 | Agent 公开操作 |\n|---|---|---|---|\n")
	b.WriteString("| 共享入站 SSH 网关 | 他人/Agent → 桥 | 外部客户端连到本桥提供的共享 SSH 入口 | 是（`/inbound_ssh/*`） |\n")
	b.WriteString("| 板网 TCP 转发 | 桥 → 板卡 22 | 桥代替 Agent 连接板卡网段的 TCP 服务 | 是（`/tcp_forward/*`） |\n")
	b.WriteString("| Tunnel | 桥 → 公网 | 把桥的 HTTP 服务与可选入站 SSH 映射到公网，风险最高 | 否：不列入公开操作，仅由人工在网页/桌面确认后手动启停，重启不自动恢复 |\n\n")
	if channel != "" {
		b.WriteString("## 当前通道上下文：" + channel + "\n\n")
		b.WriteString("```sh\n")
		b.WriteString("curl -s " + base + "/agent/probe?board=" + channel + "\n")
		b.WriteString("curl -s " + base + "/log?board=" + channel + "&chars=4096\n")
		b.WriteString("curl -s -X POST " + base + "/lock -H 'Content-Type: application/json' -H 'X-Agent-Session: agent-1' -d '{\"board\":\"" + channel + "\",\"ttl_ms\":60000}'\n")
		b.WriteString("curl -s -X POST " + base + "/command -H 'Content-Type: application/json' -H 'X-Agent-Session: agent-1' -d '{\"board\":\"" + channel + "\",\"command\":\"uname -a\"}'\n")
		b.WriteString("curl -s -X POST " + base + "/unlock -H 'Content-Type: application/json' -H 'X-Agent-Session: agent-1' -d '{\"board\":\"" + channel + "\",\"session_id\":\"agent-1\"}'\n")
		b.WriteString("```\n\n")
	}
	b.WriteString(fmt.Sprintf("## 公开操作总览（%d 条）\n\n", len(ops)))
	b.WriteString("| # | 操作 | 方法 | 路径 | 说明 |\n|---|---|---|---|---|\n")
	for i, o := range ops {
		b.WriteString(fmt.Sprintf("| %d | %s | %s | `%s` | %s |\n", i+1, o.Name, o.Method, o.Path, strings.ReplaceAll(o.Description, "|", "\\|")))
	}
	b.WriteString("\n## 常见工作流\n\n")
	b.WriteString("1. 发现：`GET /status` → `GET /agent/state` → `GET /agent/probe?board=...`。\n")
	b.WriteString("2. 取证：`GET /log?board=...&lines=200`；需要精确窗口用 `/agent/mark` 后再 `GET /agent/log?board=...&all=1`。\n")
	b.WriteString("3. 交互：`POST /lock` → `POST /agent/exec` 或 `/expect` → `POST /unlock`。\n")
	b.WriteString("4. 实时：`GET /ws/log?board=...&since=<total>&epoch=<epoch>`，上行帧直接作为通道原始字节写入。\n\n")
	b.WriteString("## 设计陷阱提醒\n\n")
	b.WriteString("- 423 响应的 `session_id` 是持有者 SID，`expires_in_ms` 是剩余租约；不要用空 SID 重试。\n")
	b.WriteString("- `/send_keys` token 上限 128 个；`/command` 会自动处理行尾，不要重复追加 `\\r`。\n")
	b.WriteString("- `/log/download` 默认清洗 ANSI/C0；需要字节保真用 `raw=1`。\n")
	return b.String()
}

func helpBodyHTML(ops []help.Operation, channel, base string, compact bool) string {
	var b strings.Builder
	b.WriteString("<h1>SSH Bridge v5 Agent 手册</h1>")
	if channel != "" {
		b.WriteString("<h2>当前通道：" + html.EscapeString(channel) + "</h2><pre>" + html.EscapeString(
			"curl -s "+base+"/agent/probe?board="+channel+"\ncurl -s "+base+"/log?board="+channel+"&chars=4096") + "</pre>")
	}
	if !compact {
		b.WriteString("<h2>公开操作总览（" + fmt.Sprint(len(ops)) + " 条）</h2><table><thead><tr><th>#</th><th>操作</th><th>方法</th><th>路径</th><th>说明</th></tr></thead><tbody>")
		for i, o := range ops {
			b.WriteString(fmt.Sprintf("<tr><td>%d</td><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td></tr>", i+1,
				html.EscapeString(o.Name), html.EscapeString(o.Method), html.EscapeString(o.Path), html.EscapeString(o.Description)))
		}
		b.WriteString("</tbody></table>")
	}
	b.WriteString("<h2>核心约定</h2><ul><li>Agent 锁只约束其他 SID 的受锁写入口，人类键入/无 SID /write 永不被拦。</li>")
	b.WriteString("<li>日志游标使用 X-Log-Epoch + X-Log-Total；增量读取 /log?since=&amp;epoch=。</li>")
	b.WriteString("<li>优先用 /wait 与 /expect 代替固定 sleep；超时返回 200 timed_out:true。</li></ul>")
	b.WriteString("<h2>网络概念对照（三者不要混淆）</h2><table><thead><tr><th>概念</th><th>方向</th><th>用途</th><th>Agent 公开操作</th></tr></thead><tbody>")
	b.WriteString("<tr><td>共享入站 SSH 网关</td><td>他人/Agent → 桥</td><td>外部客户端连到本桥提供的共享 SSH 入口</td><td>是（/inbound_ssh/*）</td></tr>")
	b.WriteString("<tr><td>板网 TCP 转发</td><td>桥 → 板卡 22</td><td>桥代替 Agent 连接板卡网段的 TCP 服务</td><td>是（/tcp_forward/*）</td></tr>")
	b.WriteString("<tr><td>Tunnel</td><td>桥 → 公网</td><td>把桥的 HTTP 服务与可选入站 SSH 映射到公网，风险最高</td><td>否：不列入公开操作，仅由人工在网页/桌面确认后手动启停，重启不自动恢复</td></tr>")
	b.WriteString("</tbody></table>")
	b.WriteString("<p><a href=\"/api/help\">/api/help</a> · <a href=\"/operations\">/operations</a> · <a href=\"/agent-help?format=md\">Markdown 原文</a></p>")
	return b.String()
}

func helpHTML(ops []help.Operation, channel, base string) string {
	return "<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><title>SSH Bridge v5 Agent 手册</title>" +
		"<style>body{font:14px/1.55 system-ui,'Microsoft YaHei',sans-serif;max-width:1080px;margin:24px auto;padding:0 16px;color:#17243a}pre,code{font-family:Consolas,monospace}table{border-collapse:collapse;width:100%}th,td{border:1px solid #d4deea;padding:4px 6px;text-align:left;font-size:12.5px}pre{background:#0b1724;color:#d6f1ff;padding:10px;border-radius:6px;overflow:auto}</style></head><body>" +
		helpBodyHTML(ops, channel, base, false) + "</body></html>"
}

func wantsHTML(r *http.Request) (htmlMode bool, ok bool) {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("raw")))
	if raw == "1" || raw == "true" || raw == "yes" {
		return false, true
	}
	f := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	switch f {
	case "":
		if strings.Contains(r.Header.Get("Accept"), "text/html") {
			return true, true
		}
		return false, true
	case "html":
		return true, true
	case "md", "markdown", "text", "plain", "text/plain":
		return false, true
	default:
		return false, false
	}
}

func (s *Server) serveHelp(w http.ResponseWriter, r *http.Request, channel string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		drainBody(r)
		WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	htmlMode, ok := wantsHTML(r)
	if !ok {
		WriteError(w, http.StatusBadRequest, "invalid format")
		return
	}
	ops := s.Operations()
	base := s.baseURL(r)
	fragment := r.URL.Query().Get("fragment") == "1"
	noops := r.URL.Query().Get("noops") == "1"
	var body string
	if htmlMode {
		if fragment {
			body = s.buildHelpBodyHTMLOpts(ops, channel, base, !noops)
		} else {
			body = s.buildHelpHTML(ops, channel, base)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	} else {
		body = s.buildHelpMarkdownOpts(ops, channel, base, !noops)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, body)
	}
}

func (s *Server) handleAgentHelp(w http.ResponseWriter, r *http.Request) {
	// 浏览器地址栏/链接直接打开裸 /agent-help（或 /help、/docs 别名）时进入 Web UI
	// 手册页；脚本/Agent 客户端默认仍得到 Markdown，显式 format=html 得到独立 HTML。
	// 真实浏览器导航带 Sec-Fetch-Mode=lax/navigate 或 Upgrade-Insecure-Requests:1；
	// 无头浏览器经 CDP Page.navigate 时只带后者。
	browserNav := isBrowserNav(r)
	if r.URL.RawQuery == "" && browserNav && s.webEnabled() && s.opts.ShellHTML != nil {
		s.writeWebShell(w, r, "agent-help", "Agent 手册 · SSH Bridge")
		return
	}
	q := r.URL.Query()
	var board, link, name string
	if v := strings.TrimSpace(q.Get("board")); v != "" {
		board = v
	}
	if v := strings.TrimSpace(q.Get("link")); v != "" {
		link = v
	}
	if v := strings.TrimSpace(q.Get("name")); v != "" {
		name = v
	}
	cnt := 0
	for _, v := range []string{board, link, name} {
		if v != "" {
			cnt++
		}
	}
	if cnt > 1 {
		WriteError(w, http.StatusBadRequest, "only one of board, link, or name may be specified")
		return
	}
	if name != "" {
		board = name
	}
	if link != "" {
		board = link
	}
	if board != "" {
		if s.opts.Bridge == nil {
			WriteError(w, http.StatusNotImplemented, "not implemented")
			return
		}
		if _, err := s.opts.Bridge.AnyChannel(board); err != nil {
			WriteError(w, http.StatusNotFound, "channel not found")
			return
		}
	}
	s.serveHelp(w, r, board)
}

func (s *Server) handleHelpDynamic(w http.ResponseWriter, r *http.Request, prefix string) {
	name := strings.TrimPrefix(r.URL.Path, prefix)
	name = strings.TrimSuffix(name, "/")
	switch name {
	case "button_script.md":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, buttonScriptHelp)
		return
	case "eadk_board.md":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, boardCLIHelp)
		return
	case "eadk_board.py":
		w.Header().Set("Content-Type", "text/x-python; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="eadk_board.py"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, boardCLIPy)
		return
	}
	if name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") || strings.ContainsRune(name, '\x00') {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	if _, err := s.opts.Bridge.AnyChannel(name); err != nil {
		WriteError(w, http.StatusNotFound, "channel not found")
		return
	}
	s.serveHelp(w, r, name)
}
