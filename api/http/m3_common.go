package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/lock"
	"ssh-bridge-v5/service/events"
)

// ---- S-4 公共 helper：会话标识、Agent 锁守卫、状态装饰、事件记录 ----

// sessionID 按 §4.1 解析有效会话标识：header X-Agent-Session > query session_id > body session_id。
func (s *Server) sessionID(r *http.Request, body map[string]any) string {
	if h := strings.TrimSpace(r.Header.Get("X-Agent-Session")); h != "" {
		return h
	}
	if q := strings.TrimSpace(r.URL.Query().Get("session_id")); q != "" {
		return q
	}
	if body != nil {
		if v, ok := body["session_id"].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// inputActor 判断一次 HTTP 通道写入的输入来源：带非网页 SID 的请求视为 Agent，
// 无 SID、网页人工请求（X-Human-UI 或 web- 前缀 SID）视为人（默认色）。
func (s *Server) inputActor(r *http.Request, body map[string]any) string {
	sid := s.sessionID(r, body)
	if sid == "" || s.isHumanUIRequest(r, body) {
		return bridge.InputKindHuman
	}
	return bridge.InputKindAgent
}

// recordChannelInput 在真正写入/发送前登记输入来源标签（供网页终端着色，不影响日志字节）。
func (s *Server) recordChannelInput(ch *bridge.SerialChannel, r *http.Request, body map[string]any) {
	if ch == nil {
		return
	}
	ch.RecordInput(s.inputActor(r, body))
}

func (s *Server) agentHost(r *http.Request, body map[string]any, sid string) string {
	hdr := r.Header.Get("X-Agent-Host")
	bodyHost := ""
	if body != nil {
		if v, ok := body["agent_host"].(string); ok {
			bodyHost = v
		}
	}
	return lock.InferHost(hdr, bodyHost, sid)
}

func writeAgentLocked(w http.ResponseWriter, h lock.Holder) {
	WriteJSON(w, http.StatusLocked, map[string]any{
		"error":         "agent_lock",
		"held":          true,
		"session_id":    h.SessionID,
		"agent_host":    h.AgentHost,
		"expires_in_ms": h.ExpiresInMs,
	})
}

// guardLock 先检查「暂停 Agent」状态（人工网页请求放行），再检查通道 Agent 租约锁：
// 他人持有（或未带 SID）返回 423；同 SID 放行。
func (s *Server) guardLock(w http.ResponseWriter, r *http.Request, body map[string]any, channel string) bool {
	if !s.guardAgentPause(w, r, body, channel) {
		return false
	}
	if s.locks == nil || channel == "" {
		return true
	}
	sid := s.sessionID(r, body)
	if h, allowed := s.locks.Check(channel, sid); !allowed {
		writeAgentLocked(w, h)
		return false
	}
	return true
}

func (s *Server) emit(e events.Event) {
	if s.events == nil {
		return
	}
	s.events.Add(e)
}

func (s *Server) emitLock(op, channel string, actor lock.Holder, reason string) {
	detail := map[string]any{
		"session_id": actor.SessionID,
		"agent_host": actor.AgentHost,
		"ttl_ms":     actor.TTLms,
	}
	if reason != "" {
		detail["reason"] = reason
	}
	_ = op
	s.emit(events.Event{
		Kind:    "lock",
		Op:      op,
		Channel: events.StrPtr(channel),
		Actor: events.Actor{
			Type:      "agent",
			SessionID: events.StrPtr(actor.SessionID),
			Host:      strPtrOrNil(actor.AgentHost),
		},
		OK:     true,
		Detail: detail,
	})
}

func strPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) decorateStatus(st map[string]any) map[string]any {
	name, _ := st["name"].(string)
	if name == "" {
		return st
	}
	if s.locks != nil {
		if h, ok := s.locks.Snapshot(name); ok {
			st["agent_lock"] = map[string]any{
				"held":          true,
				"session_id":    h.SessionID,
				"agent_host":    h.AgentHost,
				"ttl_ms":        h.TTLms,
				"expires_in_ms": h.ExpiresInMs,
			}
		} else {
			st["agent_lock"] = nil
		}
	} else {
		st["agent_lock"] = nil
	}
	st["agent_pause"] = s.agentPauseState(name)
	return st
}

// resolveAnyChannelBody 解析 board|link 二选一寻址并定位通道（Link 走 SSH Link 运行时）。
func (s *Server) resolveAnyChannelBody(w http.ResponseWriter, m map[string]any) (*bridge.SerialChannel, string, bool) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return nil, "", false
	}
	name, isLink, ok := bodyAddr(w, m)
	if !ok {
		return nil, "", false
	}
	var (
		ch  *bridge.SerialChannel
		err error
	)
	if isLink {
		ch, err = s.opts.Bridge.LinkChannel(name)
	} else {
		ch, err = s.opts.Bridge.SerialChannel(name)
	}
	if err != nil {
		respondBridgeErr(w, err, false)
		return nil, "", false
	}
	return ch, name, true
}

// resolveAnyChannelQuery 从 query 解析 board/link/name（GET /agent/probe、/agent/state 等）。
// allowName=true 时额外接受 name 参数（/agent/state 使用，name 可为任意通道）。
func (s *Server) resolveAnyChannelQuery(w http.ResponseWriter, r *http.Request, allowName bool) (*bridge.SerialChannel, string, bool) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return nil, "", false
	}
	q := r.URL.Query()
	board := q.Get("board")
	link := q.Get("link")
	name := ""
	if allowName {
		name = q.Get("name")
	}
	count := 0
	for _, v := range []string{board, link, name} {
		if v != "" {
			count++
		}
	}
	if count != 1 {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return nil, "", false
	}
	var (
		ch     *bridge.SerialChannel
		err    error
		errKey string
	)
	switch {
	case link != "":
		ch, err = s.opts.Bridge.LinkChannel(link)
		errKey = link
	case board != "":
		ch, err = s.opts.Bridge.SerialChannel(board)
		errKey = board
	default:
		ch, err = s.opts.Bridge.AnyChannel(name)
		errKey = name
	}
	if err != nil {
		respondBridgeErr(w, err, false)
		return nil, "", false
	}
	return ch, errKey, true
}

// ---- 事件记录中间件（§4.4.8：所有非只读 POST 完成时记录，/wait 不记录，GET 不记录） ----

type captureWriter struct {
	http.ResponseWriter
	status int
	buf    bytes.Buffer
}

func (c *captureWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	if c.buf.Len() < 8192 {
		remain := 8192 - c.buf.Len()
		if len(p) < remain {
			c.buf.Write(p)
		} else {
			c.buf.Write(p[:remain])
		}
	}
	return c.ResponseWriter.Write(p)
}

func (s *Server) eventMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path == "/wait" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		var bodyMap map[string]any
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if r.Body != nil && (ct == "" || strings.Contains(ct, "json")) &&
			(r.ContentLength < 0 || r.ContentLength <= 1<<20) {
			if data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1)); err == nil && len(data) <= 1<<20 {
				r.Body = io.NopCloser(bytes.NewReader(data))
				if len(data) > 0 {
					var m map[string]any
					if json.Unmarshal(data, &m) == nil {
						bodyMap = m
					}
				}
			} else {
				r.Body = io.NopCloser(bytes.NewReader(data))
			}
		}
		cw := &captureWriter{ResponseWriter: w}
		next.ServeHTTP(cw, r)
		if cw.status == 0 {
			cw.status = http.StatusOK
		}
		s.recordHTTPEvent(r, bodyMap, cw, time.Since(start))
	})
}

func (s *Server) recordHTTPEvent(r *http.Request, body map[string]any, cw *captureWriter, dur time.Duration) {
	path := r.URL.Path
	op := path
	for _, o := range s.Operations() {
		if o.Path == path && strings.Contains(o.Method, "POST") {
			op = o.Name
			break
		}
	}
	sid := s.sessionID(r, body)
	host := ""
	actorType := "human"
	if sid != "" {
		actorType = "agent"
		host = s.agentHost(r, body, sid)
	}
	remote := ""
	if rh, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		remote = rh
	} else {
		remote = r.RemoteAddr
	}
	channel := ""
	if body != nil {
		if v, ok := body["board"].(string); ok && v != "" {
			channel = v
		} else if v, ok := body["link"].(string); ok && v != "" {
			channel = v
		} else if v, ok := body["name"].(string); ok && v != "" {
			channel = v
		}
	}
	var respObj map[string]any
	if json.Unmarshal(cw.buf.Bytes(), &respObj) == nil && respObj != nil {
		if channel == "" {
			if v, ok := respObj["board"].(string); ok {
				channel = v
			}
		}
	}
	status := cw.status
	ok := status < 400
	errCode := ""
	if respObj != nil {
		if e, exists := respObj["error"].(string); exists {
			errCode = e
		}
		if v, has := respObj["ok"].(bool); has && (op == "expect" || op == "health") {
			ok = v
		}
	}
	detail := map[string]any{}
	if op == "expect" && respObj != nil {
		if v, ok := respObj["ok"].(bool); ok && !v {
			if timedOut, _ := respObj["timed_out"].(bool); timedOut {
				errCode = "timed_out"
				ok = false
			}
		}
		for _, k := range []string{"total_steps", "completed_steps", "failed_step", "timed_out"} {
			if v, exists := respObj[k]; exists {
				detail[k] = v
			}
		}
	}
	var chPtr *string
	if channel != "" {
		chPtr = events.StrPtr(channel)
	}
	var sidPtr, hostPtr *string
	if sid != "" {
		sidPtr = events.StrPtr(sid)
	}
	if host != "" {
		hostPtr = events.StrPtr(host)
	}
	var remotePtr *string
	if remote != "" {
		remotePtr = events.StrPtr(remote)
	}
	ms := dur.Milliseconds()
	s.emit(events.Event{
		Kind:    "http",
		Op:      op,
		Channel: chPtr,
		Actor: events.Actor{
			Type:      actorType,
			SessionID: sidPtr,
			Host:      hostPtr,
			Remote:    remotePtr,
		},
		Method:     events.StrPtr(r.Method),
		Path:       events.StrPtr(path),
		Status:     events.IntPtr(status),
		OK:         ok,
		Error:      errCode,
		DurationMs: events.Int64Ptr(ms),
		Detail:     detail,
	})
}

// ---- 文本解码与 output 裁剪 ----

func decodeChannelText(data []byte, encoding string) string {
	return bridge.DecodeText(data, encoding)
}

const maxWaitOutputBytes = bridge.MaxWaitOutputBytes

// trimOutputTail 把已解码文本按 UTF-8 字节数裁剪到 ≤max，保留尾部并保持整字符。
func trimOutputTail(s string, max int) (string, bool) {
	return bridge.TrimOutputTail(s, max)
}

// parseNonNegInt 严格解析 JSON 非负整数。
func jsonNonNegInt(v any) (uint64, bool) {
	f, ok := v.(float64)
	if !ok || f < 0 || f != float64(uint64(f)) {
		return 0, false
	}
	return uint64(f), true
}

func jsonIntInRange(v any, min, max int) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) {
		return 0, false
	}
	n := int(f)
	if n < min || n > max {
		return 0, false
	}
	return n, true
}

func queryFirst(q url.Values, keys ...string) (string, string, bool) {
	for _, k := range keys {
		if q.Has(k) {
			return q.Get(k), k, true
		}
	}
	return "", "", false
}

func channelProbeState(ch *bridge.SerialChannel) string {
	if ch == nil {
		return bridge.StateDisconnected
	}
	return ch.ProbeState()
}
