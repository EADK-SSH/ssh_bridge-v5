package httpapi

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"ssh-bridge-v5/api/schema"
)

// 「暂停 Agent」运行期状态（设计文档 §2.10）：按通道保存一个截止时间；
// 人工点击按钮开始/重置倒计时，倒计时内 Agent 的通道写请求直接返回 423 agent_paused，
// 不进入 cmdq；倒计时到期自动恢复。该状态只在内存中，不写配置（倒计时时长来自配置）。

type agentPauseEntry struct {
	Deadline        time.Time
	DurationSeconds int
}

// humanUIHeader 由网页静态脚本（core.js 的 api()）在所有同源请求上附带，
// 用于把浏览器里的人工操作与 Agent API 请求区分开：暂停期间人工操作照常放行。
const humanUIHeader = "X-Human-UI"

// isHumanUIRequest 判断请求是否为网页人工操作：显式 X-Human-UI: 1，
// 或旧缓存页面带来的 web- 前缀 SID。Agent 请求不带该头，且 SID 不会是 web-。
func (s *Server) isHumanUIRequest(r *http.Request, body map[string]any) bool {
	if strings.TrimSpace(r.Header.Get(humanUIHeader)) == "1" {
		return true
	}
	return strings.HasPrefix(s.sessionID(r, body), "web-")
}

func (s *Server) agentPauseSeconds() int {
	if s.opts.Store != nil {
		return s.opts.Store.AgentPauseSeconds()
	}
	return schema.DefaultAgentPauseSeconds
}

// agentPauseStateLocked 读取并惰性清理已到期的暂停状态；调用方须持有 pauseMu。
func (s *Server) agentPauseStateLocked(channel string, now time.Time) map[string]any {
	e, ok := s.pauses[channel]
	if !ok {
		return nil
	}
	rem := e.Deadline.Sub(now)
	if rem <= 0 {
		delete(s.pauses, channel)
		return nil
	}
	ms := rem.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	sec := int((ms + 999) / 1000)
	return map[string]any{
		"paused":              true,
		"in_use":              true,
		"remaining_ms":        ms,
		"remaining_seconds":   sec,
		"retry_after_ms":      ms,
		"retry_after_seconds": sec,
		"duration_seconds":    e.DurationSeconds,
		"until":               e.Deadline.UTC().Format(time.RFC3339),
	}
}

// agentPauseState 返回通道当前暂停状态（未暂停或已到期返回 nil）。
func (s *Server) agentPauseState(channel string) map[string]any {
	if channel == "" {
		return nil
	}
	now := s.opts.Now()
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	return s.agentPauseStateLocked(channel, now)
}

// setAgentPause 开始或重置通道的暂停倒计时，返回新的状态对象。
func (s *Server) setAgentPause(channel string) map[string]any {
	sec := s.agentPauseSeconds()
	now := s.opts.Now()
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	s.pauses[channel] = agentPauseEntry{
		Deadline:        now.Add(time.Duration(sec) * time.Second),
		DurationSeconds: sec,
	}
	return s.agentPauseStateLocked(channel, now)
}

// guardAgentPause 在通道暂停期间拦截 Agent 写请求（网页人工操作放行）。
// 返回 true 表示可继续；返回 false 时已写出 423 JSON 响应。
func (s *Server) guardAgentPause(w http.ResponseWriter, r *http.Request, body map[string]any, channel string) bool {
	if channel == "" || s.isHumanUIRequest(r, body) {
		return true
	}
	st := s.agentPauseState(channel)
	if st == nil {
		return true
	}
	sec, _ := st["remaining_seconds"].(int)
	ms, _ := st["remaining_ms"].(int64)
	msg := "当前人在使用，暂停一会儿，还有 " + strconv.Itoa(sec) + " 秒可以继续使用"
	w.Header().Set("Retry-After", strconv.Itoa(sec))
	WriteJSON(w, http.StatusLocked, map[string]any{
		"error":               "agent_paused",
		"paused":              true,
		"in_use":              true,
		"message":             msg,
		"remaining_ms":        ms,
		"remaining_seconds":   sec,
		"retry_after_ms":      ms,
		"retry_after_seconds": sec,
		"duration_seconds":    st["duration_seconds"],
	})
	return false
}

// handleAgentPause 实现 POST /agent/pause：人工点击开始/重置当前通道的暂停倒计时。
func (s *Server) handleAgentPause(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	_, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	st := s.setAgentPause(name)
	resp := map[string]any{"ok": true, "channel": name}
	if link, _ := m["link"].(string); link != "" {
		resp["link"] = name
	} else {
		resp["board"] = name
	}
	for k, v := range st {
		resp[k] = v
	}
	WriteJSON(w, http.StatusOK, resp)
}
