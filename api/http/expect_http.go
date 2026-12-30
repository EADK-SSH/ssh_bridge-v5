package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/keys"
	"ssh-bridge-v5/service/wait"
)

type expectStep = wait.Step

func parseExpectWait(w http.ResponseWriter, wm map[string]any) (expectStep, bool) {
	var st expectStep
	st.Mode = "text"
	if v, exists := wm["mode"]; exists && v != nil {
		str, ok := v.(string)
		if !ok || (str != "text" && str != "state" && str != "idle") {
			WriteError(w, http.StatusBadRequest, "invalid wait mode")
			return st, false
		}
		st.Mode = str
	}
	if v, exists := wm["pattern"]; exists && v != nil {
		if _, ok := v.(string); !ok {
			WriteError(w, http.StatusBadRequest, "pattern is required")
			return st, false
		}
	}
	var targetRaw any
	if v, exists := wm["target"]; exists && v != nil {
		targetRaw = v
		if _, ok := parseTargetField(v); !ok {
			WriteError(w, http.StatusBadRequest, "invalid target state")
			return st, false
		}
	}
	if v, exists := wm["idle_ms"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 20, 60000)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid idle_ms")
			return st, false
		}
		st.IdleMs = n
	} else {
		st.IdleMs = 200
	}
	if v, exists := wm["min_bytes"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 1, 65536)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid min_bytes")
			return st, false
		}
		st.MinBytes = n
	} else {
		st.MinBytes = 1
	}
	if st.Mode == "text" {
		p, ok := wm["pattern"].(string)
		if !ok || p == "" {
			WriteError(w, http.StatusBadRequest, "pattern is required")
			return st, false
		}
		if len(p) > 4096 {
			WriteError(w, http.StatusBadRequest, "pattern too long")
			return st, false
		}
		if strings.ContainsRune(p, 0) {
			WriteError(w, http.StatusBadRequest, "invalid pattern")
			return st, false
		}
		st.PatternS = p
		st.Pattern = []byte(p)
	}
	if st.Mode == "state" {
		if targetRaw == nil {
			WriteError(w, http.StatusBadRequest, "invalid target state")
			return st, false
		}
		arr, ok := parseTargetField(targetRaw)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid target state")
			return st, false
		}
		st.Targets = arr
	}
	// 步骤超时在 wait 对象内（§4.4.9 示例：{wait:{mode,timeout_ms}}）。
	st.TimeoutMs = 5000
	if v, exists := wm["timeout_ms"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 50, 60000)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid step timeout")
			return st, false
		}
		st.TimeoutMs = n
	}
	return st, true
}

func parseExpectSteps(w http.ResponseWriter, m map[string]any) ([]expectStep, bool) {
	raw, exists := m["steps"]
	if !exists || raw == nil {
		WriteError(w, http.StatusBadRequest, "invalid steps")
		return nil, false
	}
	arr, ok := raw.([]any)
	if !ok || len(arr) == 0 {
		WriteError(w, http.StatusBadRequest, "invalid steps")
		return nil, false
	}
	if len(arr) > 16 {
		WriteError(w, http.StatusBadRequest, "too many steps (max 16)")
		return nil, false
	}
	steps := make([]expectStep, 0, len(arr))
	for _, it := range arr {
		sm, ok := it.(map[string]any)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid step wait")
			return nil, false
		}
		wraw, hasWait := sm["wait"]
		wm, ok := wraw.(map[string]any)
		if !hasWait || !ok || wm == nil {
			WriteError(w, http.StatusBadRequest, "invalid step wait")
			return nil, false
		}
		st, ok := parseExpectWait(w, wm)
		if !ok {
			return nil, false
		}
		// 兼容将 timeout_ms 放在步骤顶层（若给出则覆盖 wait 内值）。
		if v, exists := sm["timeout_ms"]; exists && v != nil {
			n, ok := jsonIntInRange(v, 50, 60000)
			if !ok {
				WriteError(w, http.StatusBadRequest, "invalid step timeout")
				return nil, false
			}
			st.TimeoutMs = n
		}
		// send 可选：text / keys 恰给一个。
		if sv, hasSend := sm["send"]; hasSend && sv != nil {
			smSend, ok := sv.(map[string]any)
			if !ok {
				WriteError(w, http.StatusBadRequest, "invalid step send")
				return nil, false
			}
			tv, hasText := smSend["text"]
			kv, hasKeys := smSend["keys"]
			if hasText == hasKeys {
				WriteError(w, http.StatusBadRequest, "invalid step send")
				return nil, false
			}
			if hasText {
				str, ok := tv.(string)
				if !ok || str == "" || len(str) > 4096 || strings.ContainsRune(str, 0) {
					WriteError(w, http.StatusBadRequest, "invalid step send")
					return nil, false
				}
				st.HasSend = true
				st.SendKind = "text"
				st.SendText = []byte(str)
				st.SendSize = len(st.SendText)
			} else {
				str, ok := kv.(string)
				if !ok || str == "" || len(str) > 256 {
					WriteError(w, http.StatusBadRequest, "invalid step send")
					return nil, false
				}
				toks, err := keys.Parse(str)
				if err != nil || len(toks) == 0 || len(toks) > keys.MaxTokens {
					WriteError(w, http.StatusBadRequest, "invalid step send")
					return nil, false
				}
				size := 0
				for _, t := range toks {
					if len(t) > 256 {
						WriteError(w, http.StatusBadRequest, "invalid step send")
						return nil, false
					}
					size += len(t)
				}
				st.HasSend = true
				st.SendKind = "keys"
				st.SendToks = toks
				st.SendSize = size
			}
		}
		if dv, hasDelay := sm["delay_ms"]; hasDelay && dv != nil {
			n, ok := jsonIntInRange(dv, 0, 5000)
			if !ok {
				WriteError(w, http.StatusBadRequest, "invalid delay_ms")
				return nil, false
			}
			if !st.HasSend {
				WriteError(w, http.StatusBadRequest, "delay_ms requires send")
				return nil, false
			}
			st.DelayMs = n
			st.DelayGiven = true
		}
		steps = append(steps, st)
	}
	return steps, true
}

func expect409(w http.ResponseWriter, reason, board string, step, completed int, epoch uint32, total, since, scanPos uint64) {
	WriteJSON(w, http.StatusConflict, map[string]any{
		"error":           "log cursor invalid",
		"reason":          reason,
		"step":            step,
		"completed_steps": completed,
		"board":           board,
		"epoch":           epoch,
		"total":           total,
		"since":           since,
		"scan_pos":        scanPos,
	})
}

func (s *Server) handleExpect(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	steps, ok := parseExpectSteps(w, m)
	if !ok {
		return
	}
	timeoutMs := 60000
	if v, exists := m["timeout_ms"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 100, 120000)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid timeout_ms")
			return
		}
		timeoutMs = n
	}
	// since/epoch：仅第一 wait mode=text 合法，必须成对非负整数。
	_, sinceExists := m["since"]
	_, epochExists := m["epoch"]
	sinceGiven := sinceExists && m["since"] != nil
	epochGiven := epochExists && m["epoch"] != nil
	var reqSince uint64
	var reqEpoch uint32
	hasSince := false
	if sinceGiven || epochGiven || sinceExists || epochExists {
		if steps[0].Mode != "text" {
			WriteError(w, http.StatusBadRequest, "since/epoch only valid when first wait mode is text")
			return
		}
		if !sinceGiven || !epochGiven {
			WriteError(w, http.StatusBadRequest, "since and epoch required together")
			return
		}
		sVal, ok1 := jsonNonNegInt(m["since"])
		eVal, ok2 := jsonNonNegInt(m["epoch"])
		if !ok1 || !ok2 || eVal > uint64(^uint32(0)) {
			WriteError(w, http.StatusBadRequest, "since and epoch required together")
			return
		}
		reqSince, reqEpoch = sVal, uint32(eVal)
		hasSince = true
	}
	// 入口 Agent 锁检查（0 步执行）。
	if !s.guardLock(w, r, m, name) {
		return
	}
	if s.expectCount.Add(1) > 32 {
		s.expectCount.Add(-1)
		WriteJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many expects", "max_expects": 32})
		return
	}
	defer s.expectCount.Add(-1)
	ch.BeginTask()
	defer ch.EndTask()
	s.recordChannelInput(ch, r, m)

	req := wait.ExpectRequest{Steps: steps, TimeoutMs: timeoutMs, HasSince: hasSince, Since: reqSince, Epoch: reqEpoch}
	resp, cerr, serr, alive := wait.RunExpect(r.Context(), ch, name, req)
	if !alive {
		return
	}
	if cerr != nil {
		expect409(w, cerr.Reason, name, cerr.Step, cerr.Completed, cerr.Epoch, cerr.Total, cerr.Since, cerr.ScanPos)
		return
	}
	if serr != nil {
		code := http.StatusServiceUnavailable
		msg := serr.Err.Error()
		if !errors.Is(serr.Err, bridge.ErrNotRunning) && !errors.Is(serr.Err, bridge.ErrQueueFull) {
			msg = "send failed"
		}
		WriteJSON(w, code, map[string]any{
			"error":           msg,
			"failed_step":     serr.Step,
			"completed_steps": serr.Completed,
		})
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}
