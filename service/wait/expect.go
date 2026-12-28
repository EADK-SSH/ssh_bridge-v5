package wait

import (
	"bytes"
	"context"
	"time"

	"ssh-bridge-v5/core/bridge"
)

// Step 是 /expect 的一步（wait 条件 + 可选 send）。由 API 层解析校验。
type Step struct {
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

// ExpectRequest 是一次 /expect 的输入规格。
type ExpectRequest struct {
	Steps     []Step
	TimeoutMs int
	HasSince  bool
	Since     uint64
	Epoch     uint32
}

// SendError 表示期望步骤中的 send 失败（API 层映射 503）。
type SendError struct {
	Err       error
	Step      int
	Completed int
}

func (e *SendError) Error() string { return e.Err.Error() }
func (e *SendError) Unwrap() error { return e.Err }

func expectTranscriptBase(idx int, st Step) map[string]any {
	return map[string]any{
		"index":      idx,
		"wait":       map[string]any{"mode": st.Mode, "timeout_ms": st.TimeoutMs},
		"matched":    false,
		"timed_out":  false,
		"elapsed_ms": int64(0),
		"send":       nil,
	}
}

func fillModeFields(entry map[string]any, st *Step, matched bool, matchAbs, matchEnd uint64, matchedText string, ch *bridge.SerialChannel, idleBytes uint64) {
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

// RunExpect 执行一次有界交互序列（1–16 步）。返回值与 Start 类似：
// resp（HTTP 200，成功或超时）、cerr（409 游标失效）、serr（503 send 失败）、alive（false 表示断连）。
func RunExpect(ctx context.Context, ch *bridge.SerialChannel, name string, req ExpectRequest) (map[string]any, *CursorError, *SendError, bool) {
	steps := req.Steps
	timeoutMs := req.TimeoutMs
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
	if req.HasSince {
		if req.Epoch != baseEpoch {
			return nil, &CursorError{Reason: "epoch", Board: name, Epoch: baseEpoch, Total: baseTotal, Since: req.Since, ScanPos: req.Since, Step: 1, Completed: 0}, nil, true
		}
		if req.Since > baseTotal {
			return nil, &CursorError{Reason: "since", Board: name, Epoch: baseEpoch, Total: baseTotal, Since: req.Since, ScanPos: req.Since, Step: 1, Completed: 0}, nil, true
		}
		if req.Since < floorOf(baseTotal) {
			return nil, &CursorError{Reason: "truncated", Board: name, Epoch: baseEpoch, Total: baseTotal, Since: req.Since, ScanPos: req.Since, Step: 1, Completed: 0}, nil, true
		}
		initialSince = req.Since
	}
	scanStart := initialSince
	completed := 0
	transcript := []map[string]any{}
	totalSteps := len(steps)
	lastStepTextMatched := false
	lastMatchEnd := uint64(0)

	mkCursor := func(reason string, step, completed int, epoch uint32, total, since, scanPos uint64) *CursorError {
		return &CursorError{Reason: reason, Board: name, Epoch: epoch, Total: total, Since: since, ScanPos: scanPos, Step: step, Completed: completed}
	}

	finishTimeout := func(elapsed int64, curTotal uint64, epoch uint32) map[string]any {
		cursor := curTotal
		if cursor < initialSince {
			cursor = initialSince
		}
		out, outTrunc := makeOutput(ch, initialSince, cursor)
		return map[string]any{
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
			"state":            ch.ProbeState(),
			"output":           out,
			"output_truncated": outTrunc,
			"steps":            transcript,
		}
	}

	for i := range steps {
		st := &steps[i]
		stepNo := i + 1
		entry := expectTranscriptBase(stepNo, *st)
		if ctx.Err() != nil {
			return nil, nil, nil, false
		}
		now := time.Now()
		if !now.Before(deadline) {
			entry["matched"] = false
			entry["timed_out"] = true
			entry["elapsed_ms"] = int64(0)
			fillModeFields(entry, st, false, 0, 0, "", ch, 0)
			entry["send"] = nil
			transcript = append(transcript, entry)
			return finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch()), nil, nil, true
		}
		if ring.Epoch() != baseEpoch {
			return nil, mkCursor("epoch", stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart), nil, true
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
			for {
				snap := ring.Snapshot(true)
				if snap.Epoch != baseEpoch {
					return nil, mkCursor("epoch", stepNo, completed, snap.Epoch, snap.Total, scanStart, scanPos), nil, true
				}
				floor := floorOf(snap.Total)
				if scanPos < floor {
					return nil, mkCursor("truncated", stepNo, completed, snap.Epoch, snap.Total, scanStart, scanPos), nil, true
				}
				if scanStart > snap.Total {
					return nil, mkCursor("since", stepNo, completed, snap.Epoch, snap.Total, scanStart, scanPos), nil, true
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
						matchedText = bridge.DecodeText(st.Pattern, ch.Spec().Encoding)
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
				if !time.Now().Before(stepDeadline) {
					break
				}
				remain := time.Until(stepDeadline)
				if remain > 50*time.Millisecond {
					remain = 50 * time.Millisecond
				}
				if !waitForRing(ctx, ch, remain) {
					return nil, nil, nil, false
				}
			}
		case "state":
			stateVal = ch.ProbeState()
			if bridge.ContainsTarget(st.Targets, stateVal) {
				matched = true
				break
			}
			for {
				stateVal = ch.ProbeState()
				if bridge.ContainsTarget(st.Targets, stateVal) {
					matched = true
					break
				}
				if ring.Epoch() != baseEpoch {
					return nil, mkCursor("epoch", stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart), nil, true
				}
				if !time.Now().Before(stepDeadline) {
					break
				}
				remain := time.Until(stepDeadline)
				if remain > 50*time.Millisecond {
					remain = 50 * time.Millisecond
				}
				if !waitForRing(ctx, ch, remain) {
					return nil, nil, nil, false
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
					return nil, mkCursor("epoch", stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart), nil, true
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
					return nil, nil, nil, false
				}
			}
		}

		elapsed := time.Since(stepStart).Milliseconds()
		if !matched {
			entry["matched"] = false
			entry["timed_out"] = true
			entry["elapsed_ms"] = elapsed
			fillModeFields(entry, st, false, matchAbs, matchEnd, matchedText, ch, idleBytes)
			if st.Mode == "state" {
				entry["state"] = stateVal
			}
			entry["send"] = nil
			transcript = append(transcript, entry)
			return finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch()), nil, nil, true
		}

		stepCompletionTotal := ring.Total()
		if st.HasSend {
			if st.DelayMs > 0 {
				delayDeadline := time.Now().Add(time.Duration(st.DelayMs) * time.Millisecond)
				for {
					if ctx.Err() != nil {
						return nil, nil, nil, false
					}
					if !time.Now().Before(deadline) {
						entry["matched"] = true
						entry["timed_out"] = true
						entry["elapsed_ms"] = time.Since(stepStart).Milliseconds()
						fillModeFields(entry, st, true, matchAbs, matchEnd, matchedText, ch, idleBytes)
						if st.Mode == "state" {
							entry["state"] = stateVal
						}
						entry["send"] = nil
						transcript = append(transcript, entry)
						return finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch()), nil, nil, true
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
							return nil, nil, nil, false
						case <-time.After(wait):
						}
					}
				}
			}
			if ctx.Err() != nil {
				return nil, nil, nil, false
			}
			if !time.Now().Before(deadline) {
				entry["matched"] = true
				entry["timed_out"] = true
				entry["elapsed_ms"] = time.Since(stepStart).Milliseconds()
				fillModeFields(entry, st, true, matchAbs, matchEnd, matchedText, ch, idleBytes)
				if st.Mode == "state" {
					entry["state"] = stateVal
				}
				entry["send"] = nil
				transcript = append(transcript, entry)
				return finishTimeout(time.Since(startTime).Milliseconds(), ring.Total(), ring.Epoch()), nil, nil, true
			}
			if ring.Epoch() != baseEpoch {
				return nil, mkCursor("epoch", stepNo, completed, ring.Epoch(), ring.Total(), scanStart, scanStart), nil, true
			}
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
				return nil, nil, &SendError{Err: sendErr, Step: stepNo, Completed: completed}, true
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
		fillModeFields(entry, st, true, matchAbs, matchEnd, matchedText, ch, idleBytes)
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
	out, outTrunc := makeOutput(ch, initialSince, cursor)
	return map[string]any{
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
		"state":            ch.ProbeState(),
		"output":           out,
		"output_truncated": outTrunc,
		"steps":            transcript,
	}, nil, nil, true
}
