// Package wait 实现等待引擎（/wait）与有界交互序列（/expect）（设计文档 §3.7 / Appendix E.8）。
//
// 本包只做业务算法：只读通道日志环/状态并驱动发送，不写日志环、不取 Agent 锁、
// 不依赖 HTTP 或界面。请求 JSON 的解析/校验与 HTTP 状态码映射由 api/http 负责。
package wait

import (
	"bytes"
	"context"
	"time"

	"ssh-bridge-v5/core/bridge"
)

// Spec 是 /wait 的等待规格（由 API 层解析校验后传入）。
type Spec struct {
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

// CursorError 表示日志游标失效（epoch/since/truncated），由 API 层映射为 409。
// Step 仅在 /expect 场景使用（0 表示 /wait，不输出 step/completed_steps 字段）。
type CursorError struct {
	Reason    string
	Board     string
	Epoch     uint32
	Total     uint64
	Since     uint64
	ScanPos   uint64
	Step      int
	Completed int
}

func (e *CursorError) Error() string { return "log cursor invalid: " + e.Reason }

func cursorErr(reason, board string, epoch uint32, total, since, scanPos uint64) *CursorError {
	return &CursorError{Reason: reason, Board: board, Epoch: epoch, Total: total, Since: since, ScanPos: scanPos}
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

func makeOutput(ch *bridge.SerialChannel, since, cursor uint64) (string, bool) {
	data, truncated, _, _, _ := ch.LogRange(since, cursor)
	text := bridge.DecodeText(data, ch.Spec().Encoding)
	text, cut := bridge.TrimOutputTail(text, bridge.MaxWaitOutputBytes)
	return text, truncated || cut
}

// Start 执行一次 /wait。返回值：
//   - resp：HTTP 200 的响应体（命中或超时）；
//   - cerr：游标失效（映射 409）；
//   - alive：false 表示客户端已断开，不应写响应。
func Start(ctx context.Context, ch *bridge.SerialChannel, name string, sp Spec) (map[string]any, *CursorError, bool) {
	startTime := time.Now()
	deadline := startTime.Add(time.Duration(sp.TimeoutMs) * time.Millisecond)
	ring := ch.Ring()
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
				return nil, cursorErr("epoch", name, baseEpoch, baseTotal, sp.Since, sp.Since), true
			}
			if sp.Since > baseTotal {
				return nil, cursorErr("since", name, baseEpoch, baseTotal, sp.Since, sp.Since), true
			}
			if sp.Since < floorOf(baseTotal) {
				return nil, cursorErr("truncated", name, baseEpoch, baseTotal, sp.Since, sp.Since), true
			}
			start = sp.Since
		}
		scanPos := start
		scannedEnd := start
		first := true
		for {
			snap := ring.Snapshot(true)
			if snap.Epoch != baseEpoch {
				return nil, cursorErr("epoch", name, snap.Epoch, snap.Total, start, scanPos), true
			}
			floor := floorOf(snap.Total)
			if scanPos < floor {
				return nil, cursorErr("truncated", name, snap.Epoch, snap.Total, start, scanPos), true
			}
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
					out, outTrunc := makeOutput(ch, start, cursor)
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
						"state":            ch.ProbeState(),
						"output":           out,
						"output_truncated": outTrunc,
						"pattern":          sp.PatternStr,
						"match_abs":        abs,
						"match_end":        end,
						"matched_text":     bridge.DecodeText(sp.Pattern, ch.Spec().Encoding),
					}
					return resp, nil, true
				}
				off += idx + 1
			}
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
				out, outTrunc := makeOutput(ch, start, cursor)
				return map[string]any{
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
					"state":            ch.ProbeState(),
					"output":           out,
					"output_truncated": outTrunc,
					"pattern":          sp.PatternStr,
					"match_abs":        nil,
					"match_end":        nil,
					"matched_text":     "",
				}, nil, true
			}
			remain := time.Until(deadline)
			if remain > 50*time.Millisecond {
				remain = 50 * time.Millisecond
			}
			if !waitForRing(ctx, ch, remain) {
				return nil, nil, false
			}
		}
	case "state":
		initial := ch.ProbeState()
		start := baseTotal
		if bridge.ContainsTarget(sp.Targets, initial) {
			cursor := ring.Total()
			out, outTrunc := makeOutput(ch, start, cursor)
			return map[string]any{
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
			}, nil, true
		}
		for {
			cur := ch.ProbeState()
			if bridge.ContainsTarget(sp.Targets, cur) {
				cursor := ring.Total()
				out, outTrunc := makeOutput(ch, start, cursor)
				return map[string]any{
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
				}, nil, true
			}
			if !time.Now().Before(deadline) {
				curTotal := ring.Total()
				out, outTrunc := makeOutput(ch, start, curTotal)
				return map[string]any{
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
				}, nil, true
			}
			remain := time.Until(deadline)
			if remain > 50*time.Millisecond {
				remain = 50 * time.Millisecond
			}
			if !waitForRing(ctx, ch, remain) {
				return nil, nil, false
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
				out, outTrunc := makeOutput(ch, start, cursor)
				return map[string]any{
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
					"state":            ch.ProbeState(),
					"idle_ms":          sp.IdleMs,
					"min_bytes":        sp.MinBytes,
					"bytes":            bytesNew,
					"output":           out,
					"output_truncated": outTrunc,
				}, nil, true
			}
			if !now.Before(deadline) {
				cursor := total
				out, outTrunc := makeOutput(ch, start, cursor)
				return map[string]any{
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
					"state":            ch.ProbeState(),
					"idle_ms":          sp.IdleMs,
					"min_bytes":        sp.MinBytes,
					"bytes":            bytesNew,
					"output":           out,
					"output_truncated": outTrunc,
				}, nil, true
			}
			remain := time.Until(deadline)
			if remain > 50*time.Millisecond {
				remain = 50 * time.Millisecond
			}
			if remIdle := time.Until(lastChange.Add(time.Duration(sp.IdleMs) * time.Millisecond)); remIdle > 0 && remIdle < remain {
				remain = remIdle
			}
			if !waitForRing(ctx, ch, remain) {
				return nil, nil, false
			}
		}
	}
	return nil, &CursorError{Reason: "invalid mode", Board: name}, true
}
