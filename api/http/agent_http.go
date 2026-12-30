package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/keys"
	"ssh-bridge-v5/core/lock"
	"ssh-bridge-v5/service/device"
	"ssh-bridge-v5/service/events"
)

// ---- POST /lock ----

func (s *Server) handleLock(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	_ = ch
	sid := s.sessionID(r, m)
	if err := lock.ValidateSession(sid); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	var ttlPtr *int64
	if v, exists := m["ttl_ms"]; exists && v != nil {
		f, isNum := v.(float64)
		if !isNum || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			WriteError(w, http.StatusBadRequest, "invalid ttl_ms")
			return
		}
		t := int64(f)
		ttlPtr = &t
	}
	ttl, err := lock.NormalizeTTL(ttlPtr)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	// 仅在显式提供（header 或 body）时更新 agent_host；缺省由 Acquire 在新锁时按 SID 前缀推断，续租保留原值。
	explicitHost := ""
	if h := s.agentHost(r, m, ""); h != "" {
		if strings.TrimSpace(r.Header.Get("X-Agent-Host")) != "" {
			explicitHost = h
		} else if v, ok := m["agent_host"].(string); ok && strings.TrimSpace(v) != "" {
			explicitHost = lock.CleanHost(v)
		}
	}
	holder, renewed, err := s.locks.Acquire(name, sid, explicitHost, ttl)
	if errors.Is(err, lock.ErrAgentLock) {
		writeAgentLocked(w, holder)
		return
	}
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !renewed {
		s.emitLock("lock.acquire", name, holder, "")
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"board":         name,
		"held":          true,
		"session_id":    holder.SessionID,
		"agent_host":    holder.AgentHost,
		"ttl_ms":        holder.TTLms,
		"expires_in_ms": holder.ExpiresInMs,
	})
}

// ---- POST /unlock ----

func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	_, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	sid := s.sessionID(r, m)
	if err := lock.ValidateSession(sid); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	holder, released, err := s.locks.Release(name, sid)
	if errors.Is(err, lock.ErrAgentLock) {
		writeAgentLocked(w, holder)
		return
	}
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if released {
		s.emitLock("lock.release", name, holder, "")
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "held": false})
}

// ---- GET /agent/probe、/agent/state ----

func (s *Server) handleAgentProbe(w http.ResponseWriter, r *http.Request) {
	ch, _, ok := s.resolveAnyChannelQuery(w, r, false)
	if !ok {
		return
	}
	WriteJSON(w, http.StatusOK, ch.Probe())
}

func (s *Server) boardButtonIDs(name string) []string {
	out := []string{}
	entry, ok := s.lookupChannelEntry(name)
	if !ok || entry == nil {
		return out
	}
	if arr, isArr := entry["buttons"].([]any); isArr {
		for _, it := range arr {
			if bm, isMap := it.(map[string]any); isMap {
				if id, isStr := bm["id"].(string); isStr && id != "" {
					out = append(out, id)
				}
			}
		}
		return out
	}
	btns, _, _ := device.ExtractButtons(entry)
	for _, b := range btns {
		if b.ID != "" {
			out = append(out, b.ID)
		}
	}
	return out
}

func (s *Server) agentStateItem(ch *bridge.SerialChannel) map[string]any {
	item := ch.Probe()
	name, _ := item["board"].(string)
	item["buttons"] = s.boardButtonIDs(name)
	item["log_bytes"] = len(ch.LogSnapshot(false).Data)
	return item
}

func (s *Server) handleAgentState(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	q := r.URL.Query()
	hasSel := q.Get("board") != "" || q.Get("link") != "" || q.Get("name") != ""
	if hasSel {
		ch, _, ok := s.resolveAnyChannelQuery(w, r, true)
		if !ok {
			return
		}
		WriteJSON(w, http.StatusOK, s.agentStateItem(ch))
		return
	}
	channels := []map[string]any{}
	for _, n := range s.opts.Bridge.Names() {
		ch, err := s.opts.Bridge.AnyChannel(n)
		if err != nil {
			continue
		}
		channels = append(channels, s.agentStateItem(ch))
	}
	WriteJSON(w, http.StatusOK, map[string]any{"channels": channels})
}

// ---- POST /agent/exec ----

func stripANSIAndTS(s string) string {
	// 去掉 ANSI CSI/OSC/ESC 序列。
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			if i+1 < len(s) && s[i+1] == '[' {
				j := i + 2
				for j < len(s) && !(s[j] >= 0x40 && s[j] <= 0x7e) {
					j++
				}
				if j < len(s) {
					j++
				}
				i = j
				continue
			}
			if i+1 < len(s) && (s[i+1] == ']' || s[i+1] == '(' || s[i+1] == ')') {
				j := i + 2
				for j < len(s) && s[j] != 0x07 && s[j] != 0x1b {
					j++
				}
				if j < len(s) && s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j += 2
				} else if j < len(s) {
					j++
				}
				i = j
				continue
			}
			i++
			if i < len(s) {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	str := strings.ReplaceAll(b.String(), "\r", "")
	// 去掉行首时间戳前缀 [HH:MM:SS.mmm] 或 [HH:MM:SS.d]
	trimmed := strings.TrimLeft(str, " \t")
	if strings.HasPrefix(trimmed, "[") {
		if idx := strings.Index(trimmed, "] "); idx > 0 && idx <= 16 {
			head := trimmed[1:idx]
			okTS := true
			for _, r := range head {
				if !(unicode.IsDigit(r) || r == ':' || r == '.') {
					okTS = false
					break
				}
			}
			if okTS {
				str = trimmed[idx+2:]
			}
		}
	}
	return str
}

func cleanExecLine(line string) string {
	return strings.TrimSpace(stripANSIAndTS(line))
}

func markerMatched(cleaned, marker string) bool {
	if cleaned == marker {
		return true
	}
	return strings.HasSuffix(cleaned, marker) && !strings.Contains(cleaned, "echo") && !strings.Contains(cleaned, ";")
}

func extractExecOutput(raw, marker, command string) (output string, found bool) {
	lines := strings.Split(raw, "\n")
	idx := -1
	for i, line := range lines {
		if markerMatched(cleanExecLine(line), marker) {
			idx = i
			found = true
			break
		}
	}
	end := len(lines)
	if found {
		end = idx
	}
	cmdTrim := strings.TrimSpace(command)
	var kept []string
	for _, line := range lines[:end] {
		cl := cleanExecLine(line)
		if cl == "" {
			kept = append(kept, "")
			continue
		}
		if strings.Contains(cl, marker) {
			continue
		}
		if strings.Contains(cl, ";") && (strings.Contains(cl, cmdTrim) || strings.Contains(cl, "echo")) {
			continue
		}
		if cmdTrim != "" && strings.Contains(cl, cmdTrim) {
			// 命令回显（裸回显或带提示符）跳过；只跳过看起来是回显的行：去空白后以命令开头。
			t := strings.TrimSpace(cl)
			if strings.HasPrefix(t, cmdTrim) {
				continue
			}
		}
		kept = append(kept, cl)
	}
	return strings.TrimSpace(strings.Join(kept, "\n")), found
}

func noteBox(note string) string {
	lines := strings.Split(strings.ReplaceAll(note, "\r", ""), "\n")
	width := 48
	for _, l := range lines {
		w := 0
		for _, r := range l {
			if r > 0x2e80 {
				w += 2
			} else {
				w++
			}
		}
		if w+4 > width {
			width = w + 4
		}
	}
	if width > 120 {
		width = 120
	}
	center := func(s string) string {
		w := 0
		for _, r := range s {
			if r > 0x2e80 {
				w += 2
			} else {
				w++
			}
		}
		pad := width - 2 - w
		if pad < 0 {
			pad = 0
		}
		left := pad / 2
		return "*" + strings.Repeat(" ", left) + s + strings.Repeat(" ", pad-left) + "*"
	}
	var b strings.Builder
	b.WriteString(strings.Repeat("*", width))
	b.WriteString("\r")
	b.WriteString(center("agent execute"))
	b.WriteString("\r")
	for _, l := range lines {
		b.WriteString(center(l))
		b.WriteString("\r")
	}
	b.WriteString(strings.Repeat("*", width))
	b.WriteString("\r")
	return b.String()
}

func (s *Server) execMarker(seq uint32) string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		now := time.Now().UnixNano()
		b[0], b[1], b[2], b[3] = byte(now), byte(now>>8), byte(now>>16), byte(now>>24)
	}
	return fmt.Sprintf("end_cmd_%s_%04d", hex.EncodeToString(b), seq%10000)
}

// execShellWrapper 把用户命令与结束标记拼成一行 shell：先 echo 一个空行，
// 保证没有结尾换行的命令输出（如 base64 -w0）与 marker 分处两行，避免被截取逻辑丢弃。
func execShellWrapper(cmd, marker string) string {
	return cmd + "; echo; echo " + marker
}

func (s *Server) handleAgentExec(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if !s.guardLock(w, r, m, name) {
		return
	}
	cmd, ok := execCommandField(w, m)
	if !ok {
		return
	}
	timeoutSec := 60.0
	if v, exists := m["timeout"]; exists && v != nil {
		f, isNum := v.(float64)
		if !isNum || math.IsNaN(f) || math.IsInf(f, 0) {
			WriteError(w, http.StatusBadRequest, "invalid timeout")
			return
		}
		timeoutSec = f
	}
	if timeoutSec < 1 {
		timeoutSec = 1
	}
	if timeoutSec > 600 {
		timeoutSec = 600
	}
	note, _ := m["note"].(string)
	channelType := "board"
	if ch.IsLink() {
		channelType = "link"
	}
	ch.BeginTask()
	defer ch.EndTask()
	start := time.Now()
	deadline := start.Add(time.Duration(timeoutSec * float64(time.Second)))

	// 1. 取通道执行互斥锁（50ms 轮询，等待计入超时）
	acquired := false
	for {
		if ch.ExecTryLock() {
			acquired = true
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !acquired {
		WriteJSON(w, http.StatusOK, map[string]any{
			"board":        name,
			"channel_type": channelType,
			"command":      cmd,
			"marker":       "",
			"timeout":      timeoutSec,
			"timed_out":    true,
			"state":        ch.ProbeState(),
			"output":       "",
		})
		return
	}
	defer ch.ExecUnlock()

	seq := s.execSeq.Add(1)
	marker := s.execMarker(seq)
	startTotal := ch.Ring().Total()
	// 先补一个换行再输出 marker：命令输出没有结尾换行（如 base64 -w0）时，
	// 否则输出会和 marker 挤在同一行，extractExecOutput 会把整行当成 marker 丢弃。
	full := execShellWrapper(cmd, marker)
	if note != "" {
		st := ch.ProbeState()
		if st == "shell" || st == "unknown" {
			full = noteBox(note) + "\r" + full
		}
	}
	s.recordChannelInput(ch, r, m)
	if _, err := ch.SendCommand(full, false); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	timedOut := true
	output := ""
	for {
		cur := ch.Ring().Total()
		data, _, _, _, _ := ch.LogRange(startTotal, cur)
		out, found := extractExecOutput(bridge.DecodeText(data, ch.Spec().Encoding), marker, cmd)
		output = out
		if found {
			timedOut = false
			break
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			break
		}
		wait := 200 * time.Millisecond
		if remain < wait {
			wait = remain
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(wait):
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"board":        name,
		"channel_type": channelType,
		"command":      cmd,
		"marker":       marker,
		"timeout":      timeoutSec,
		"timed_out":    timedOut,
		"state":        ch.ProbeState(),
		"output":       output,
	})
}

func execCommandField(w http.ResponseWriter, m map[string]any) (string, bool) {
	for _, key := range []string{"command", "cmd"} {
		if v, exists := m[key]; exists && v != nil {
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" {
				WriteError(w, http.StatusBadRequest, "command is required")
				return "", false
			}
			return s, true
		}
	}
	WriteError(w, http.StatusBadRequest, "command is required")
	return "", false
}

// ---- POST /send_keys ----

func parseDurationField(m map[string]any, key string, def float64) float64 {
	v, exists := m[key]
	if !exists || v == nil {
		return def
	}
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return def
	}
	return f
}

func (s *Server) handleSendKeys(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if !s.guardLock(w, r, m, name) {
		return
	}
	rawKeys := ""
	hasKeys := false
	if v, exists := m["keys"]; exists && v != nil {
		str, isStr := v.(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "char/keys is required")
			return
		}
		rawKeys = str
		hasKeys = true
	} else if v, exists := m["char"]; exists && v != nil {
		str, isStr := v.(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "char/keys is required")
			return
		}
		rawKeys = str
	}
	if len(rawKeys) > 256 {
		rawKeys = rawKeys[:256]
	}
	if rawKeys == "" {
		WriteError(w, http.StatusBadRequest, "char/keys is required")
		return
	}
	toks, err := keys.Parse(rawKeys)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(toks) == 0 {
		WriteError(w, http.StatusBadRequest, "char/keys is required")
		return
	}
	if len(toks) > keys.MaxTokens {
		WriteError(w, http.StatusBadRequest, "too many key tokens (max 128)")
		return
	}
	for _, t := range toks {
		if len(t) > 256 {
			WriteError(w, http.StatusBadRequest, "key token too long")
			return
		}
	}
	_ = hasKeys
	duration := parseDurationField(m, "duration", 7.0)
	interval := parseDurationField(m, "interval", 0.1)
	once := false
	if v, exists := m["once"].(bool); exists && v {
		once = true
	}
	ch.BeginTask()
	defer ch.EndTask()
	s.recordChannelInput(ch, r, m)
	startTotal := ch.Ring().Total()
	start := time.Now()
	dur := time.Duration(duration * float64(time.Second))
	iv := time.Duration(interval * float64(time.Second))
	sent := 0
loop:
	for round := 0; ; round++ {
		for i, tok := range toks {
			if err := ch.WriteBytes(tok); err != nil {
				respondBridgeErr(w, err, false)
				return
			}
			sent++
			stopNow := false
			if once {
				stopNow = i == len(toks)-1
			} else if round == 0 {
				stopNow = i == len(toks)-1 && time.Since(start) >= dur
			} else {
				stopNow = time.Since(start) >= dur
			}
			if stopNow {
				break loop
			}
			if iv > 0 {
				select {
				case <-r.Context().Done():
					// 客户端断开：停止继续发送（已入队字节不撤回）
					break loop
				case <-time.After(iv):
				}
			}
		}
		if once {
			break
		}
	}
	curTotal := ch.Ring().Total()
	outBytes, _, _, _, _ := ch.LogRange(startTotal, curTotal)
	text, _ := trimOutputTail(decodeChannelText(outBytes, ch.Spec().Encoding), 4096)
	WriteJSON(w, http.StatusOK, map[string]any{
		"board":       name,
		"char":        rawKeys,
		"duration":    duration,
		"interval":    interval,
		"token_count": len(toks),
		"sent_count":  sent,
		"output":      text,
	})
}

// ---- GET /events ----

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var filter events.Filter
	if q.Has("after_seq") {
		v, err := strconv.ParseUint(q.Get("after_seq"), 10, 64)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "invalid after_seq")
			return
		}
		filter.AfterSeq = &v
	}
	filter.Limit = 50
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > 500 {
			WriteError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		filter.Limit = n
	}
	if q.Has("kind") {
		k := q.Get("kind")
		switch k {
		case "http", "lock", "state", "session", "service":
			filter.Kind = k
		default:
			WriteError(w, http.StatusBadRequest, "invalid event kind")
			return
		}
	}
	if q.Has("actor") {
		a := q.Get("actor")
		switch a {
		case "agent", "human", "system":
			filter.Actor = a
		default:
			WriteError(w, http.StatusBadRequest, "invalid actor")
			return
		}
	}
	filter.Channel = q.Get("channel")
	filter.Op = q.Get("op")
	filter.SessionID = q.Get("session_id")
	if s.events == nil {
		WriteJSON(w, http.StatusOK, events.Result{Events: []events.Event{}, Capacity: events.Capacity})
		return
	}
	WriteJSON(w, http.StatusOK, s.events.Query(filter))
}

// keep context import used in future; helper for tests / cancellation checks.
var _ = context.Canceled
var _ = unicode.IsDigit
