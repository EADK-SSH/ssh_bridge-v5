package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"time"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/keys"
	"ssh-bridge-v5/core/probe"
)

type expectStep struct {
	Mode      string
	Pattern   []byte
	PatternS  string
	Targets   []string
	IdleMs    int
	MinBytes  int
	TimeoutMs int

	HasSend  bool
	SendKind string // "text" | "keys"
	SendText []byte
	SendToks [][]byte
	SendSize int

	DelayMs    int
	DelayGiven bool
}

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

func expectTranscriptBase(idx int, st expectStep) map[string]any {
	return map[string]any{
		"index":      idx,
		"wait":       map[string]any{"mode": st.Mode, "timeout_ms": st.TimeoutMs},
		"matched":    false,
		"timed_out":  false,
		"elapsed_ms": int64(0),
		"send":       nil,
	}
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

	ctx := r.Context()
	ring := ch.Ring()
	startTime := time.Now()
	deadline := startTime.Add(time.Duration(timeoutMs) * time.Millisecond)
	baseEpoch := ring.Epoch()
	baseTotal := ring.Total()
	capBytes := uint64(ring.Cap())
	floorOf := func(total uint64) uint64 {
		if total > capBytes {
			return total - capBytes
		}
		return 0
	}
	initialSince := baseTotal
	if hasSince {
		if reqEpoch != baseEpoch {
			expect409(w, "epoch", name, 1, 0, baseEpoch, baseTotal, reqSince, reqSince)
			return
		}
		if reqSince > baseTotal {
			expect409(w, "since", name, 1, 0, baseEpoch, baseTotal, reqSince, reqSince)
			return
		}
		if reqSince < floorOf(baseTotal) {
			expect409(w, "truncated", name, 1, 0, baseEpoch, baseTotal, reqSince, reqSince)
			return
		}
		initialSince = reqSince
	}
	scanStart := initialSince
	completed := 0
	transcript := []map[string]any{}
	totalSteps := len(steps)
	lastStepTextMatched := false
	lastMatchEnd := uint64(0)

	finishTimeout := func(elapsed int64, curTotal uint64, epoch uint32) {
		cursor := curTotal
		if cursor < initialSince {
			cursor = initialSince
		}
		out, outTrunc := makeWaitOutput(ch, initialSince, cursor)
		WriteJSON(w, http.StatusOK, map[string]any{
			"board":            name,
			"ok":               false,
			"timed_out":        true,
			"elapsed_ms":       elapsed,
			"timeout_ms":       timeoutMs,
			"completed_steps":  completed,
			"total_steps":      totalSteps,
			"failed_step":      completed + 1,
			"since":            initialSince,
			"epoch":            epoch,
			"cursor":           cursor,
			"total":            curTotal,
			"state":            channelProbeState(ch),
			"output":           out,
			"output_truncated": outTrunc,
			"steps":            transcript,
		})
	}

	for i := range steps {
		st := &steps[i]
		stepNo := i + 1
		entry := expectTranscriptBase(stepNo, *st)
		if ctx.Err() != nil {
			return
		}
		// 总预算检查。
		now := time.Now()
		if !now.Before(deadline) {
			entry["matched"] = false
			entry["timed_out"] = true
			entry["elapsed_ms"] = int64(0)
			fillModeFields(entry, st, false, 0, 0, "", ch, 0, ring)
			entry["send"] = nil
			transcript = append(transcript, entry)
			finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch())
			return
		}
		if ring.Epoch() != baseEpoch {
			expect409(w, "epoch", name, stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart)
			return
		}
		remaining := time.Until(deadline)
		stepBudget := time.Duration(st.TimeoutMs) * time.Millisecond
		if remaining < stepBudget {
			stepBudget = remaining
		}
		stepDeadline := time.Now().Add(stepBudget)
		stepStart := time.Now()
		matched := false
		var matchAbs, matchEnd uint64
		var matchedText string
		var idleBytes uint64
		var stateVal string

		switch st.Mode {
		case "text":
			scannedEnd := scanStart
			scanPos := scanStart
			firstScan := true
			for {
				snap := ring.Snapshot(true)
				if snap.Epoch != baseEpoch {
					expect409(w, "epoch", name, stepNo, completed, snap.Epoch, snap.Total, scanStart, scanPos)
					return
				}
				floor := floorOf(snap.Total)
				if scanPos < floor {
					expect409(w, "truncated", name, stepNo, completed, snap.Epoch, snap.Total, scanStart, scanPos)
					return
				}
				if scanStart > snap.Total {
					expect409(w, "since", name, stepNo, completed, snap.Epoch, snap.Total, scanStart, scanPos)
					return
				}
				base := snap.Total - uint64(len(snap.Data))
				from := scanPos
				if from < base {
					from = base
				}
				search := snap.Data[from-base:]
				off := 0
				for off <= len(search)-len(st.Pattern) {
					idx := bytes.Index(search[off:], st.Pattern)
					if idx < 0 {
						break
					}
					abs := from + uint64(off+idx)
					end := abs + uint64(len(st.Pattern))
					if end > scannedEnd {
						matched = true
						matchAbs, matchEnd = abs, end
						matchedText = decodeChannelText(st.Pattern, ch.Spec().Encoding)
						break
					}
					off += idx + 1
				}
				if matched {
					break
				}
				scannedEnd = snap.Total
				if snap.Total >= uint64(len(st.Pattern)-1) {
					np := snap.Total - uint64(len(st.Pattern)-1)
					if np < scanStart {
						np = scanStart
					}
					scanPos = np
				} else {
					scanPos = scanStart
				}
				_ = firstScan
				firstScan = false
				if !time.Now().Before(stepDeadline) {
					break
				}
				remain := time.Until(stepDeadline)
				if remain > 50*time.Millisecond {
					remain = 50 * time.Millisecond
				}
				if !waitForRing(ctx, ch, remain) {
					return
				}
			}
		case "state":
			stateVal = ch.ProbeState()
			if probe.ContainsTarget(st.Targets, stateVal) {
				matched = true
				break
			}
			for {
				stateVal = ch.ProbeState()
				if probe.ContainsTarget(st.Targets, stateVal) {
					matched = true
					break
				}
				if ring.Epoch() != baseEpoch {
					expect409(w, "epoch", name, stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart)
					return
				}
				if !time.Now().Before(stepDeadline) {
					break
				}
				remain := time.Until(stepDeadline)
				if remain > 50*time.Millisecond {
					remain = 50 * time.Millisecond
				}
				if !waitForRing(ctx, ch, remain) {
					return
				}
			}
		case "idle":
			startTotal := ring.Total()
			lastTotal := startTotal
			lastChange := time.Now()
			for {
				total := ring.Total()
				now2 := time.Now()
				if total != lastTotal {
					lastTotal = total
					lastChange = now2
				}
				if total > startTotal {
					idleBytes = total - startTotal
				}
				if ring.Epoch() != baseEpoch {
					expect409(w, "epoch", name, stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart)
					return
				}
				if idleBytes >= uint64(st.MinBytes) && now2.Sub(lastChange) >= time.Duration(st.IdleMs)*time.Millisecond {
					matched = true
					break
				}
				if !now2.Before(stepDeadline) {
					break
				}
				remain := time.Until(stepDeadline)
				if remain > 50*time.Millisecond {
					remain = 50 * time.Millisecond
				}
				if remIdle := time.Until(lastChange.Add(time.Duration(st.IdleMs) * time.Millisecond)); remIdle > 0 && remIdle < remain {
					remain = remIdle
				}
				if !waitForRing(ctx, ch, remain) {
					return
				}
			}
		}

		elapsed := time.Since(stepStart).Milliseconds()
		if !matched {
			// 等待超时：不执行本步 send，后续步骤不发。
			entry["matched"] = false
			entry["timed_out"] = true
			entry["elapsed_ms"] = elapsed
			fillModeFields(entry, st, false, matchAbs, matchEnd, matchedText, ch, idleBytes, ring)
			if st.Mode == "state" {
				entry["state"] = stateVal
			}
			entry["send"] = nil
			transcript = append(transcript, entry)
			finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch())
			return
		}

		// 等待命中：决定后续扫描起点。
		stepCompletionTotal := ring.Total()
		if st.HasSend {
			// 延迟期间检查断开/总超时。
			if st.DelayMs > 0 {
				delayDeadline := time.Now().Add(time.Duration(st.DelayMs) * time.Millisecond)
				for {
					if ctx.Err() != nil {
						return
					}
					if !time.Now().Before(deadline) {
						entry["matched"] = true
						entry["timed_out"] = true
						entry["elapsed_ms"] = time.Since(stepStart).Milliseconds()
						fillModeFields(entry, st, true, matchAbs, matchEnd, matchedText, ch, idleBytes, ring)
						if st.Mode == "state" {
							entry["state"] = stateVal
						}
						entry["send"] = nil
						transcript = append(transcript, entry)
						finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch())
						return
					}
					if !time.Now().Before(delayDeadline) {
						break
					}
					wait := time.Until(delayDeadline)
					if rem := time.Until(deadline); rem < wait {
						wait = rem
					}
					if wait > 50*time.Millisecond {
						wait = 50 * time.Millisecond
					}
					if wait > 0 {
						select {
						case <-ctx.Done():
							return
						case <-time.After(wait):
						}
					}
				}
			}
			if ctx.Err() != nil {
				return
			}
			if !time.Now().Before(deadline) {
				entry["matched"] = true
				entry["timed_out"] = true
				entry["elapsed_ms"] = time.Since(stepStart).Milliseconds()
				fillModeFields(entry, st, true, matchAbs, matchEnd, matchedText, ch, idleBytes, ring)
				if st.Mode == "state" {
					entry["state"] = stateVal
				}
				entry["send"] = nil
				transcript = append(transcript, entry)
				finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch())
				return
			}
			if ring.Epoch() != baseEpoch {
				expect409(w, "epoch", name, stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart)
				return
			}
			// 发送前一刻捕获 pre_send_total。
			preSendTotal := ring.Total()
			var sendErr error
			if st.SendKind == "text" {
				sendErr = ch.WriteBytes(st.SendText)
			} else {
				for _, tok := range st.SendToks {
					if sendErr = ch.WriteBytes(tok); sendErr != nil {
						break
					}
				}
			}
			if sendErr != nil {
				code := http.StatusServiceUnavailable
				msg := sendErr.Error()
				if !errors.Is(sendErr, bridge.ErrNotRunning) && !errors.Is(sendErr, bridge.ErrQueueFull) {
					msg = "send failed"
				}
				WriteJSON(w, code, map[string]any{
					"error":           msg,
					"failed_step":     stepNo,
					"completed_steps": completed,
				})
				return
			}
			entry["send"] = map[string]any{"kind": st.SendKind, "bytes": st.SendSize}
			scanStart = preSendTotal
		} else {
			if st.Mode == "text" {
				scanStart = matchEnd
			} else {
				scanStart = stepCompletionTotal
			}
		}
		entry["matched"] = true
		entry["timed_out"] = false
		entry["elapsed_ms"] = elapsed
		fillModeFields(entry, st, true, matchAbs, matchEnd, matchedText, ch, idleBytes, ring)
		if st.Mode == "state" {
			entry["state"] = stateVal
		}
		transcript = append(transcript, entry)
		completed = stepNo
		lastStepTextMatched = st.Mode == "text"
		if lastStepTextMatched {
			lastMatchEnd = matchEnd
		}
	}

	curTotal := ring.Total()
	epoch := ring.Epoch()
	cursor := curTotal
	if lastStepTextMatched && lastMatchEnd > 0 {
		cursor = lastMatchEnd
	}
	if cursor < initialSince {
		cursor = initialSince
	}
	out, outTrunc := makeWaitOutput(ch, initialSince, cursor)
	WriteJSON(w, http.StatusOK, map[string]any{
		"board":            name,
		"ok":               true,
		"timed_out":        false,
		"elapsed_ms":       time.Since(startTime).Milliseconds(),
		"timeout_ms":       timeoutMs,
		"completed_steps":  completed,
		"total_steps":      totalSteps,
		"failed_step":      nil,
		"since":            initialSince,
		"epoch":            epoch,
		"cursor":           cursor,
		"total":            curTotal,
		"state":            channelProbeState(ch),
		"output":           out,
		"output_truncated": outTrunc,
		"steps":            transcript,
	})
}

func fillModeFields(entry map[string]any, st *expectStep, matched bool, matchAbs, matchEnd uint64, matchedText string, ch *bridge.SerialChannel, idleBytes uint64, ring interface{ Epoch() uint32 }) {
	switch st.Mode {
	case "text":
		if matched {
			entry["match_abs"] = matchAbs
			entry["match_end"] = matchEnd
			entry["matched_text"] = matchedText
		} else {
			entry["match_abs"] = nil
			entry["match_end"] = nil
			entry["matched_text"] = ""
		}
	case "state":
		entry["state"] = ch.ProbeState()
	case "idle":
		entry["bytes"] = idleBytes
	}
}
