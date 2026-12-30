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
	"math"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/version"
	"ssh-bridge-v5/peripheral/share"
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
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if !s.guardAgentPause(w, r, m, name) {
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
	case "auto", "zh-CN", "zh", "zh-Hans", "zh-TW", "zh-Hant", "en", "en-US":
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
	if v, exists := m["auto_bottom_idle_seconds"]; exists {
		f, ok := v.(float64)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < 0 || f > 3600 {
			WriteError(w, http.StatusBadRequest, "invalid auto_bottom_idle_seconds")
			return
		}
		patch["auto_bottom_idle_seconds"] = int(f)
	}
	if v, exists := m["log_highlight"]; exists {
		b, ok := v.(bool)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid log_highlight")
			return
		}
		patch["log_highlight"] = b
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

// BoardCLIAssets 返回随包预置板卡 CLI 的说明与脚本内容（来自 peripheral/share 内嵌资源）。
// 这两个文件同时由 Manager 首次启动补齐到 share/tools/，发布打包也写入同一份内容。
func BoardCLIAssets() (md, py string) {
	mdB, _ := share.BundleRead("tools/eadk_board.md")
	pyB, _ := share.BundleRead("tools/eadk_board.py")
	return string(mdB), string(pyB)
}

func (s *Server) baseURL(r *http.Request) string {
	host := r.Host
	if host == "" {
		host = fmt.Sprintf("127.0.0.1:%d", s.opts.HTTPPort)
	}
	return "http://" + host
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
	// 永远不套 Web SPA 外壳：浏览器直接打开（Accept: text/html）得到独立纯文档页，
	// 与 V4 的 /agent-help 一致；Agent/curl 默认得到 Markdown，?format=md 强制原文。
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
		md, _ := BoardCLIAssets()
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, md)
		return
	case "eadk_board.py":
		_, py := BoardCLIAssets()
		w.Header().Set("Content-Type", "text/x-python; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="eadk_board.py"`)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, py)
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
