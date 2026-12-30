package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"time"

	"ssh-bridge-v5/api/help"
	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/bridge"
)

// MaxBodyBytes 是普通 JSON 请求体上限（64MiB）；超限返回 413 payload too large。
const MaxBodyBytes = 64 << 20

// readBodyLimited 读取受限请求体；超限或读失败时已写出响应并返回 ok=false。
// 超限时仍会读到 limit+1 字节（不读无界），随后回 413 并带 Connection: close，
// 让 net/http 正常排空剩余小尾巴后关连接（避免 Windows/客户端直接收到 RST 读不到 413）。
func readBodyLimited(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "internal error")
		return nil, false
	}
	if int64(len(data)) > limit {
		// 超限：先尽量排空剩余请求体（最多再读 limit 字节），避免服务端提前关连接
		// 导致客户端还在发送时直接收到 RST（Windows 上表现为 10054）而读不到 413 响应体。
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, limit))
		w.Header().Set("Connection", "close")
		WriteError(w, http.StatusRequestEntityTooLarge, "payload too large")
		return nil, false
	}
	return data, true
}

// drainBody 丢弃请求体（有界）。POST 处理器若不读请求体，Go 在 Windows 上对带
// Content-Length 的小请求体收尾时可能直接复位连接，客户端拿不到响应（实测 WinError 10054）。
func drainBody(r *http.Request) {
	if r.Body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, MaxBodyBytes+1))
}

// decodeJSONObject 解析 JSON 对象；失败时已写出 400 invalid json。
func decodeJSONObject(w http.ResponseWriter, data []byte) (map[string]any, bool) {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil || m == nil {
		WriteError(w, http.StatusBadRequest, "invalid json")
		return nil, false
	}
	return m, true
}

// writeFieldError 写出字段级校验错误：400 {"error":"<字段路径 + 中文原因>","field":"<字段路径>"}。
func writeFieldError(w http.ResponseWriter, fe *schema.FieldError) {
	WriteErrorFields(w, http.StatusBadRequest, fe.Message, map[string]any{"field": fe.Field})
}

func mapOf(m map[string]any, key string) map[string]any {
	if sub, ok := m[key].(map[string]any); ok {
		return sub
	}
	return map[string]any{}
}

func strOf(m map[string]any, key, def string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return def
}

// handleStatus 实现 GET /status（设计文档 §4.2 #1、§4.4.1）。
// 无参：总览 {http_port, bridge_count, boards:[名称], bridges:[状态对象]}；
// ?board=/&link=：单通道状态对象；?view=agent 附加 view 字段。
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	board := q.Get("board")
	link := q.Get("link")
	agentView := q.Get("view") == "agent"
	if board != "" && link != "" {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return
	}
	if board != "" || link != "" {
		if s.opts.Bridge == nil {
			WriteError(w, http.StatusNotFound, "channel not found")
			return
		}
		var (
			ch  *bridge.SerialChannel
			err error
		)
		if link != "" {
			ch, err = s.opts.Bridge.LinkChannel(link)
		} else {
			ch, err = s.opts.Bridge.SerialChannel(board)
		}
		if err != nil {
			respondBridgeErr(w, err, false)
			return
		}
		st := s.decorateStatus(ch.Status())
		if agentView {
			st["view"] = "agent"
		}
		WriteJSON(w, http.StatusOK, st)
		return
	}
	names := []string{}
	bridges := []map[string]any{}
	if s.opts.Bridge != nil {
		names = s.opts.Bridge.Names()
		bridges = s.opts.Bridge.Statuses()
		if names == nil {
			names = []string{}
		}
		for _, b := range bridges {
			s.decorateStatus(b)
		}
	}
	resp := map[string]any{
		"http_port":    s.opts.HTTPPort,
		"bridge_count": s.opts.BridgeCount(),
		"boards":       names,
		"bridges":      bridges,
	}
	if agentView {
		resp["view"] = "agent"
	}
	WriteJSON(w, http.StatusOK, resp)
}

// handleOperations 实现 GET /operations：对象包裹的公开操作表。
func (s *Server) handleOperations(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, help.Operations(s.Operations()))
}

// handleConfigSchema 实现 GET /config/schema：全部分组与字段描述（固定顺序）。
func (s *Server) handleConfigSchema(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"groups":      schema.All(s.opts.Store.Env()),
		"themes":      schema.WebThemes(),
		"theme_names": schema.ThemeLabels(),
		"theme_count": len(schema.WebThemes()),
	})
}

// handleConfigFull 实现 GET/POST /config/full（设计文档 §4.2 #6、§9.5）。
func (s *Server) handleConfigFull(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	if r.Method == http.MethodGet {
		WriteJSON(w, http.StatusOK, s.opts.Store.Snapshot())
		return
	}
	data, ok := readBodyLimited(w, r, MaxBodyBytes)
	if !ok {
		return
	}
	m, ok := decodeJSONObject(w, data)
	if !ok {
		return
	}
	provided := m
	// {raw: "<JSON 字符串>" | <对象>} 包装形式
	if len(m) == 1 {
		if raw, exists := m["raw"]; exists {
			switch rv := raw.(type) {
			case string:
				var rm map[string]any
				if err := json.Unmarshal([]byte(rv), &rm); err != nil || rm == nil {
					WriteError(w, http.StatusBadRequest, "invalid json")
					return
				}
				provided = rm
			case map[string]any:
				provided = rv
			default:
				WriteError(w, http.StatusBadRequest, "invalid json")
				return
			}
		}
	}
	res, fe, err := s.opts.Store.ReplaceFull(provided)
	if fe != nil {
		writeFieldError(w, fe)
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return
	}
	s.applyConfigToBridge()
	body := map[string]any{"ok": true}
	if len(res.RestartRequired) > 0 {
		body["reload_hint"] = res.ReloadHint
		body["restart_required"] = res.RestartRequired
	}
	WriteJSON(w, http.StatusOK, body)
}

// basicView 组装 GET /config/basic 的响应（§9.7 映射）。
func (s *Server) basicView() map[string]any {
	st := s.opts.Store
	snap := st.Snapshot()
	def := mapOf(snap, "default")
	inbound := mapOf(snap, "inbound_ssh")
	bn := mapOf(snap, "board_net")
	an := mapOf(snap, "agent_net")
	workDir, logDir := st.ResolvedDirs()
	navOpen, _ := st.UISettings()["nav_open"].(string)
	if navOpen == "" {
		navOpen = "same"
	}
	return map[string]any{
		"ok":                   true,
		"config_path":          st.ConfigPath(),
		"work_dir_cfg":         strOf(def, "work_dir", "./"),
		"log_dir_cfg":          strOf(def, "log_dir", "logs"),
		"work_dir":             workDir,
		"log_dir":              logDir,
		"http_port":            def["http_port"],
		"inbound_ssh":          map[string]any{"enable": inbound["enable"], "port": inbound["port"]},
		"nav_open":             navOpen,
		"alias":                def["alias"],
		"auto_discover_serial": def["auto_discover_serial"],
		"auto_follow_active":   def["auto_follow_active"],
		"board_net":            map[string]any{"cidr": bn["cidr"], "host_ip": bn["host_ip"]},
		"agent_net":            map[string]any{"cidr": an["cidr"], "host_ip": an["host_ip"]},
		"raw_config":           st.RawJSON(),
	}
}

// handleConfigBasic 实现 GET/POST /config/basic（设计文档 §4.2 #32、§9.7）。
func (s *Server) handleConfigBasic(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	if r.Method == http.MethodGet {
		WriteJSON(w, http.StatusOK, s.basicView())
		return
	}
	data, ok := readBodyLimited(w, r, MaxBodyBytes)
	if !ok {
		return
	}
	fields, ok := decodeJSONObject(w, data)
	if !ok {
		return
	}
	// nav_open 属界面偏好：先校验再写任何内容，保证校验失败时零写入
	navVal, hasNav := fields["nav_open"]
	if hasNav {
		nv, isStr := navVal.(string)
		if !isStr || (nv != "blank" && nv != "same" && nv != "browser") {
			WriteErrorFields(w, http.StatusBadRequest, "nav_open 取值非法（允许：blank/same/browser）", map[string]any{"field": "nav_open"})
			return
		}
	}
	res, fe, err := s.opts.Store.UpdateBasic(fields)
	if fe != nil {
		writeFieldError(w, fe)
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return
	}
	if hasNav {
		if err := s.opts.Store.UpdateUISettings(map[string]any{"nav_open": navVal}, s.opts.Now().Format(time.RFC3339)); err != nil {
			WriteError(w, http.StatusInternalServerError, "write failed")
			return
		}
	}
	s.applyConfigToBridge()
	body := map[string]any{"ok": true}
	if len(res.RestartRequired) > 0 {
		body["reload_hint"] = res.ReloadHint
		body["restart_required"] = res.RestartRequired
	}
	WriteJSON(w, http.StatusOK, body)
}

// handleReload 实现 POST /reload：重读磁盘配置并手术式热应用（S-1 阶段为校验切换 + 差异摘要）。
func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	drainBody(r) // /reload 不读请求体，但必须先排空避免连接被复位
	res, fe, err := s.opts.Store.Reload()
	if fe != nil {
		writeFieldError(w, fe)
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.applyConfigToBridge()
	applied := res.Changed
	if applied == nil {
		applied = []string{}
	}
	restart := res.RestartRequired
	if restart == nil {
		restart = []string{}
	}
	body := map[string]any{
		"ok":               true,
		"applied":          applied,
		"restart_required": restart,
	}
	if res.ReloadHint != "" {
		body["reload_hint"] = res.ReloadHint
	}
	WriteJSON(w, http.StatusOK, body)
}

// apiHelpDefaultChannel 为 /api/help 示例挑选一个真实存在的通道：优先当前处于 shell 的
// 通道，其次第一个通道（串口优先由 sort 决定），没有通道时退回 main/board 模板占位。
func (s *Server) apiHelpDefaultChannel() (string, string) {
	if s.opts.Bridge == nil {
		return "main", "board"
	}
	names := s.opts.Bridge.Names()
	sort.Strings(names)
	var fallbackName, fallbackKey string
	for _, n := range names {
		ch, err := s.opts.Bridge.AnyChannel(n)
		if err != nil || ch == nil {
			continue
		}
		key := "board"
		if ch.IsLink() {
			key = "link"
		}
		if fallbackName == "" {
			fallbackName, fallbackKey = n, key
		}
		if ch.ProbeState() == "shell" {
			return n, key
		}
	}
	if fallbackName != "" {
		return fallbackName, fallbackKey
	}
	return "main", "board"
}

// handleAPIHelp 实现 GET /api/help：与 /operations 同源的机器可读帮助 + 可复制示例。
func (s *Server) handleAPIHelp(w http.ResponseWriter, r *http.Request) {
	ch, key := s.apiHelpDefaultChannel()
	WriteJSON(w, http.StatusOK, help.IndexForChannel(s.Operations(), s.effectiveHostIP(), s.opts.HTTPPort, ch, key))
}
