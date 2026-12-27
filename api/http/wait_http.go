package httpapi

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"

	"ssh-bridge-v5/core/bridge"
	logbuf "ssh-bridge-v5/core/log"
	"ssh-bridge-v5/core/probe"
)

type waitSpec struct {
	Mode         string
	Pattern      []byte
	PatternStr   string
	Targets      []string
	IdleMs       int
	MinBytes     int
	TimeoutMs    int
	SincePresent bool
	EpochPresent bool
	Since        uint64
	Epoch        uint32
}

func parseTargetField(v any) ([]string, bool) {
	switch tv := v.(type) {
	case string:
		arr, ok := probe.NormalizeTargets([]string{tv})
		return arr, ok
	case []any:
		if len(tv) == 0 {
			return nil, false
		}
		items := make([]string, 0, len(tv))
		for _, it := range tv {
			str, ok := it.(string)
			if !ok {
				return nil, false
			}
			items = append(items, str)
		}
		return probe.NormalizeTargets(items)
	default:
		return nil, false
	}
}

func parseWaitSpec(w http.ResponseWriter, m map[string]any) (waitSpec, bool) {
	var sp waitSpec
	sp.Mode = "text"
	if v, exists := m["mode"]; exists && v != nil {
		str, ok := v.(string)
		if !ok || (str != "text" && str != "state" && str != "idle") {
			WriteError(w, http.StatusBadRequest, "invalid wait mode")
			return sp, false
		}
		sp.Mode = str
	}
	// 先校验所有已知字段类型（非当前模式字段忽略，但类型错误仍 400）。
	if v, exists := m["pattern"]; exists && v != nil {
		if _, ok := v.(string); !ok {
			WriteError(w, http.StatusBadRequest, "pattern is required")
			return sp, false
		}
	}
	var targetRaw any
	if v, exists := m["target"]; exists && v != nil {
		targetRaw = v
		if _, ok := parseTargetField(v); !ok {
			WriteError(w, http.StatusBadRequest, "invalid target state")
			return sp, false
		}
	}
	if v, exists := m["idle_ms"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 20, 60000)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid idle_ms")
			return sp, false
		}
		sp.IdleMs = n
	} else {
		sp.IdleMs = 200
	}
	if v, exists := m["min_bytes"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 1, 65536)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid min_bytes")
			return sp, false
		}
		sp.MinBytes = n
	} else {
		sp.MinBytes = 1
	}
	sp.TimeoutMs = 30000
	if v, exists := m["timeout_ms"]; exists && v != nil {
		n, ok := jsonIntInRange(v, 100, 120000)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid timeout_ms")
			return sp, false
		}
		sp.TimeoutMs = n
	}
	_, sp.SincePresent = m["since"]
	_, sp.EpochPresent = m["epoch"]
	if m["since"] == nil && sp.SincePresent {
		// JSON null 视为未给
		if _, exists := m["since"]; exists {
			// 保留存在性用于成对校验：null 按类型错误处理
		}
	}
	sp.SincePresent = m["since"] != nil
	sp.EpochPresent = m["epoch"] != nil
	if sp.Mode != "text" {
		if sp.SincePresent || sp.EpochPresent {
			WriteError(w, http.StatusBadRequest, "since/epoch only valid for text mode")
			return sp, false
		}
	}
	if sp.Mode == "text" {
		pat, ok := m["pattern"].(string)
		if !ok || pat == "" {
			WriteError(w, http.StatusBadRequest, "pattern is required")
			return sp, false
		}
		if len(pat) > 4096 {
			WriteError(w, http.StatusBadRequest, "pattern too long")
			return sp, false
		}
		if strings.ContainsRune(pat, 0) {
			WriteError(w, http.StatusBadRequest, "invalid pattern")
			return sp, false
		}
		sp.PatternStr = pat
		sp.Pattern = []byte(pat)
		if sp.SincePresent != sp.EpochPresent {
			WriteError(w, http.StatusBadRequest, "since and epoch required together")
			return sp, false
		}
		if sp.SincePresent {
			s, ok1 := jsonNonNegInt(m["since"])
			e, ok2 := jsonNonNegInt(m["epoch"])
			if !ok1 || !ok2 || e > uint64(^uint32(0)) {
				WriteError(w, http.StatusBadRequest, "invalid since or epoch")
				return sp, false
			}
			sp.Since = s
			sp.Epoch = uint32(e)
		}
	}
	if sp.Mode == "state" {
		if targetRaw == nil {
			WriteError(w, http.StatusBadRequest, "invalid target state")
			return sp, false
		}
		arr, ok := parseTargetField(targetRaw)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid target state")
			return sp, false
		}
		sp.Targets = arr
	}
	return sp, true
}

func writeCursorInvalid(w http.ResponseWriter, reason, board string, epoch uint32, total, since, scanPos uint64) {
	WriteJSON(w, http.StatusConflict, map[string]any{
		"error":    "log cursor invalid",
		"reason":   reason,
		"board":    board,
		"epoch":    epoch,
		"total":    total,
		"since":    since,
		"scan_pos": scanPos,
	})
}

// waitForRing 等待下一条通道通知、50ms 兜底或连接关闭；返回 false 表示客户端已断开。
func waitForRing(ctx context.Context, ch *bridge.SerialChannel, d time.Duration) bool {
	ring := ch.Ring()
	select {
	case <-ctx.Done():
		return false
	case <-ring.WaitChan():
		return true
	case <-time.After(d):
		return true
	}
}

func makeWaitOutput(ch *bridge.SerialChannel, since, cursor uint64) (string, bool) {
	data, truncated, _, _, _ := ch.LogRange(since, cursor)
	text := decodeChannelText(data, ch.Spec().Encoding)
	text, cut := trimOutputTail(text, maxWaitOutputBytes)
	return text, truncated || cut
}

func (s *Server) handleWait(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	sp, ok := parseWaitSpec(w, m)
	if !ok {
		return
	}
	// 并发槽位上限 64。
	if s.waitCount.Add(1) > 64 {
		s.waitCount.Add(-1)
		WriteJSON(w, http.StatusTooManyRequests, map[string]any{"error": "too many waiters", "max_waiters": 64})
		return
	}
	defer s.waitCount.Add(-1)

	startTime := time.Now()
	deadline := startTime.Add(time.Duration(sp.TimeoutMs) * time.Millisecond)
	ring := ch.Ring()
	ctx := r.Context()
	baseEpoch := ring.Epoch()
	baseTotal := ring.Total()
	capBytes := uint64(ring.Cap())
	floorOf := func(total uint64) uint64 {
		if total > capBytes {
			return total - capBytes
		}
		return 0
	}

	switch sp.Mode {
	case "text":
		start := baseTotal
		if sp.SincePresent {
			if sp.Epoch != baseEpoch {
				writeCursorInvalid(w, "epoch", name, baseEpoch, baseTotal, sp.Since, sp.Since)
				return
			}
			if sp.Since > baseTotal {
				writeCursorInvalid(w, "since", name, baseEpoch, baseTotal, sp.Since, sp.Since)
				return
			}
			if sp.Since < floorOf(baseTotal) {
				writeCursorInvalid(w, "truncated", name, baseEpoch, baseTotal, sp.Since, sp.Since)
				return
			}
			start = sp.Since
		}
		scanPos := start
		scannedEnd := start
		first := true
		for {
			snap := ring.Snapshot(true)
			if snap.Epoch != baseEpoch {
				writeCursorInvalid(w, "epoch", name, snap.Epoch, snap.Total, start, scanPos)
				return
			}
			floor := floorOf(snap.Total)
			if scanPos < floor {
				writeCursorInvalid(w, "truncated", name, snap.Epoch, snap.Total, start, scanPos)
				return
			}
			// 搜索重叠窗口 [scanPos, total)。
			base := snap.Total - uint64(len(snap.Data))
			from := scanPos
			if from < base {
				from = base
			}
			search := snap.Data[from-base:]
			off := 0
			for off <= len(search)-len(sp.Pattern) {
				idx := bytes.Index(search[off:], sp.Pattern)
				if idx < 0 {
					break
				}
				abs := from + uint64(off+idx)
				end := abs + uint64(len(sp.Pattern))
				if end > scannedEnd {
					cursor := end
					elapsed := time.Since(startTime).Milliseconds()
					if first {
						elapsed = 0
					}
					out, outTrunc := makeWaitOutput(ch, start, cursor)
					resp := map[string]any{
						"board":            name,
						"mode":             "text",
						"matched":          true,
						"timed_out":        false,
						"elapsed_ms":       elapsed,
						"timeout_ms":       sp.TimeoutMs,
						"since":            start,
						"epoch":            snap.Epoch,
						"cursor":           cursor,
						"total":            snap.Total,
						"state":            channelProbeState(ch),
						"output":           out,
						"output_truncated": outTrunc,
						"pattern":          sp.PatternStr,
						"match_abs":        abs,
						"match_end":        end,
						"matched_text":     decodeChannelText(sp.Pattern, ch.Spec().Encoding),
					}
					WriteJSON(w, http.StatusOK, resp)
					return
				}
				off += idx + 1
			}
			// 本轮扫到 total，未命中。
			scannedEnd = snap.Total
			if snap.Total >= uint64(len(sp.Pattern)-1) {
				np := snap.Total - uint64(len(sp.Pattern)-1)
				if np < start {
					np = start
				}
				scanPos = np
			} else {
				scanPos = start
			}
			first = false
			if !time.Now().Before(deadline) {
				curTotal := ring.Total()
				epoch := ring.Epoch()
				cursor := curTotal
				if cursor < start {
					cursor = start
				}
				out, outTrunc := makeWaitOutput(ch, start, cursor)
				WriteJSON(w, http.StatusOK, map[string]any{
					"board":            name,
					"mode":             "text",
					"matched":          false,
					"timed_out":        true,
					"elapsed_ms":       time.Since(startTime).Milliseconds(),
					"timeout_ms":       sp.TimeoutMs,
					"since":            start,
					"epoch":            epoch,
					"cursor":           cursor,
					"total":            curTotal,
					"state":            channelProbeState(ch),
					"output":           out,
					"output_truncated": outTrunc,
					"pattern":          sp.PatternStr,
					"match_abs":        nil,
					"match_end":        nil,
					"matched_text":     "",
				})
				return
			}
			remain := time.Until(deadline)
			if remain > 50*time.Millisecond {
				remain = 50 * time.Millisecond
			}
			if !waitForRing(ctx, ch, remain) {
				return
			}
		}
	case "state":
		initial := ch.ProbeState()
		start := baseTotal
		if probe.ContainsTarget(sp.Targets, initial) {
			cursor := ring.Total()
			out, outTrunc := makeWaitOutput(ch, start, cursor)
			WriteJSON(w, http.StatusOK, map[string]any{
				"board":            name,
				"mode":             "state",
				"matched":          true,
				"timed_out":        false,
				"elapsed_ms":       0,
				"timeout_ms":       sp.TimeoutMs,
				"since":            start,
				"epoch":            ring.Epoch(),
				"cursor":           cursor,
				"total":            ring.Total(),
				"state":            initial,
				"initial_state":    initial,
				"target":           sp.Targets,
				"output":           out,
				"output_truncated": outTrunc,
			})
			return
		}
		for {
			cur := ch.ProbeState()
			if probe.ContainsTarget(sp.Targets, cur) {
				cursor := ring.Total()
				out, outTrunc := makeWaitOutput(ch, start, cursor)
				WriteJSON(w, http.StatusOK, map[string]any{
					"board":            name,
					"mode":             "state",
					"matched":          true,
					"timed_out":        false,
					"elapsed_ms":       time.Since(startTime).Milliseconds(),
					"timeout_ms":       sp.TimeoutMs,
					"since":            start,
					"epoch":            ring.Epoch(),
					"cursor":           cursor,
					"total":            ring.Total(),
					"state":            cur,
					"initial_state":    initial,
					"target":           sp.Targets,
					"output":           out,
					"output_truncated": outTrunc,
				})
				return
			}
			if !time.Now().Before(deadline) {
				curTotal := ring.Total()
				out, outTrunc := makeWaitOutput(ch, start, curTotal)
				WriteJSON(w, http.StatusOK, map[string]any{
					"board":            name,
					"mode":             "state",
					"matched":          false,
					"timed_out":        true,
					"elapsed_ms":       time.Since(startTime).Milliseconds(),
					"timeout_ms":       sp.TimeoutMs,
					"since":            start,
					"epoch":            ring.Epoch(),
					"cursor":           curTotal,
					"total":            curTotal,
					"state":            cur,
					"initial_state":    initial,
					"target":           sp.Targets,
					"output":           out,
					"output_truncated": outTrunc,
				})
				return
			}
			remain := time.Until(deadline)
			if remain > 50*time.Millisecond {
				remain = 50 * time.Millisecond
			}
			if !waitForRing(ctx, ch, remain) {
				return
			}
		}
	case "idle":
		start := baseTotal
		lastTotal := baseTotal
		lastChange := time.Now()
		for {
			total := ring.Total()
			now := time.Now()
			if total != lastTotal {
				lastTotal = total
				lastChange = now
			}
			bytesNew := uint64(0)
			if total > start {
				bytesNew = total - start
			}
			if bytesNew >= uint64(sp.MinBytes) && now.Sub(lastChange) >= time.Duration(sp.IdleMs)*time.Millisecond {
				cursor := total
				out, outTrunc := makeWaitOutput(ch, start, cursor)
				WriteJSON(w, http.StatusOK, map[string]any{
					"board":            name,
					"mode":             "idle",
					"matched":          true,
					"timed_out":        false,
					"elapsed_ms":       time.Since(startTime).Milliseconds(),
					"timeout_ms":       sp.TimeoutMs,
					"since":            start,
					"epoch":            ring.Epoch(),
					"cursor":           cursor,
					"total":            total,
					"state":            channelProbeState(ch),
					"idle_ms":          sp.IdleMs,
					"min_bytes":        sp.MinBytes,
					"bytes":            bytesNew,
					"output":           out,
					"output_truncated": outTrunc,
				})
				return
			}
			if !now.Before(deadline) {
				cursor := total
				out, outTrunc := makeWaitOutput(ch, start, cursor)
				WriteJSON(w, http.StatusOK, map[string]any{
					"board":            name,
					"mode":             "idle",
					"matched":          false,
					"timed_out":        true,
					"elapsed_ms":       time.Since(startTime).Milliseconds(),
					"timeout_ms":       sp.TimeoutMs,
					"since":            start,
					"epoch":            ring.Epoch(),
					"cursor":           cursor,
					"total":            total,
					"state":            channelProbeState(ch),
					"idle_ms":          sp.IdleMs,
					"min_bytes":        sp.MinBytes,
					"bytes":            bytesNew,
					"output":           out,
					"output_truncated": outTrunc,
				})
				return
			}
			remain := time.Until(deadline)
			if remain > 50*time.Millisecond {
				remain = 50 * time.Millisecond
			}
			if remIdle := time.Until(lastChange.Add(time.Duration(sp.IdleMs) * time.Millisecond)); remIdle > 0 && remIdle < remain {
				remain = remIdle
			}
			if !waitForRing(ctx, ch, remain) {
				return
			}
		}
	}
	WriteError(w, http.StatusBadRequest, "invalid wait mode")
}

// helper to keep logbuf import for docs/tests.
var _ = logbuf.MinCap
