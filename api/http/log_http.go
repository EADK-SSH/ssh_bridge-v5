package httpapi

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"ssh-bridge-v5/core/bridge"
	logbuf "ssh-bridge-v5/core/log"
)

// ---- 日志完整面（S-3 M2）公共辅助 ----

// resolveLogChannel 解析 GET 查询串里的 board/link 并定位对应通道（串口或 SSH Link）。
// board 与 link 同给或同缺 → 400 board or link required；未知通道 → 404。
func (s *Server) resolveLogChannel(w http.ResponseWriter, r *http.Request) (*bridge.SerialChannel, string, bool) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return nil, "", false
	}
	q := r.URL.Query()
	board := q.Get("board")
	link := q.Get("link")
	if (board == "") == (link == "") {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return nil, "", false
	}
	name := board
	var (
		ch  *bridge.SerialChannel
		err error
	)
	if link != "" {
		name = link
		ch, err = s.opts.Bridge.LinkChannel(link)
	} else {
		ch, err = s.opts.Bridge.SerialChannel(board)
	}
	if err != nil {
		respondBridgeErr(w, err, false)
		return nil, "", false
	}
	return ch, name, true
}

// truthyParam 解析 1/true/yes（大小写不敏感）为真，其余为假（full/raw/view/all 使用）。
func truthyParam(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// firstQuery 返回按给定别名顺序第一个出现在查询串中的键值（用于 chars 的别名 n/count/tail）。
func firstQuery(q map[string][]string, keys ...string) (val string, key string, ok bool) {
	for _, k := range keys {
		if vs, exists := q[k]; exists {
			if len(vs) > 0 {
				return vs[0], k, true
			}
			return "", k, true
		}
	}
	return "", "", false
}

// parsePositiveInt 解析正整数（>=1）；非法返回 false。
func parsePositiveInt(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// setLogHeaders 写出 /log、/log/download、/agent/log 公用的 X-Log-* 头。
func setLogHeaders(w http.ResponseWriter, epoch uint32, total uint64, mark uint64, hasMark bool, truncated bool, dropped uint64, dataLen int) {
	h := w.Header()
	h.Set("X-Log-Epoch", strconv.FormatUint(uint64(epoch), 10))
	h.Set("X-Log-Total", strconv.FormatUint(total, 10))
	if hasMark {
		h.Set("X-Log-Mark", strconv.FormatUint(mark, 10))
	} else {
		h.Set("X-Log-Mark", "none")
	}
	if truncated {
		h.Set("X-Log-Truncated", "1")
	} else {
		h.Set("X-Log-Truncated", "0")
	}
	h.Set("X-Log-Dropped", strconv.FormatUint(dropped, 10))
	h.Set("X-Log-Bytes", strconv.Itoa(dataLen))
}

// parseSinceEpoch 解析 /log 与 /ws/log 的 since/epoch 对；调用方已确保二者同时存在。
func parseSinceEpoch(sinceStr, epochStr string) (uint64, uint32, bool) {
	since, err := strconv.ParseUint(strings.TrimSpace(sinceStr), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	ep, err := strconv.ParseUint(strings.TrimSpace(epochStr), 10, 32)
	if err != nil {
		return 0, 0, false
	}
	return since, uint32(ep), true
}

// handleLog 实现 GET /log（设计文档 §4.4.2 / §2.4）。
func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	ch, _, ok := s.resolveLogChannel(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	hasSince := q.Has("since")
	hasEpoch := q.Has("epoch")
	full := truthyParam(q.Get("full"))
	linesSet := q.Has("lines")
	charsVal, charsKey, charsSet := firstQuery(q, "chars", "n", "count", "tail")
	tagsMode := truthyParam(q.Get("tags"))

	if hasSince != hasEpoch {
		WriteError(w, http.StatusBadRequest, "since and epoch required together")
		return
	}
	w.Header().Set("Content-Type", "text/plain")

	if hasSince {
		if full || linesSet || charsSet {
			WriteError(w, http.StatusBadRequest, "log cursor cannot be combined with full/lines/chars")
			return
		}
		since, epoch, valid := parseSinceEpoch(q.Get("since"), q.Get("epoch"))
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid since or epoch")
			return
		}
		res, err := ch.LogCursor(since, epoch)
		if err != nil {
			if errors.Is(err, logbuf.ErrSinceExceedsTotal) {
				WriteError(w, http.StatusBadRequest, "since exceeds total")
			} else {
				WriteError(w, http.StatusInternalServerError, "internal error")
			}
			return
		}
		setLogHeaders(w, res.Epoch, res.Total, res.Mark, res.HasMark, res.Truncated, res.Dropped, len(res.Data))
		if tagsMode {
			start := uint64(0)
			if uint64(len(res.Data)) <= res.Total {
				start = res.Total - uint64(len(res.Data))
			}
			WriteJSON(w, http.StatusOK, map[string]any{
				"ok":        true,
				"epoch":     res.Epoch,
				"epoch_ok":  res.EpochOK,
				"total":     res.Total,
				"start":     start,
				"truncated": res.Truncated,
				"dropped":   res.Dropped,
				"bytes":     base64.StdEncoding.EncodeToString(res.Data),
				"tags":      ch.InputTagsRange(start, res.Total),
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(res.Data)
		return
	}

	if linesSet && charsSet {
		WriteError(w, http.StatusBadRequest, "lines and chars cannot be combined")
		return
	}
	linesN := 0
	if linesSet {
		n, valid := parsePositiveInt(q.Get("lines"))
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid lines")
			return
		}
		linesN = n
	}
	charsN := 0
	if charsSet {
		n, valid := parsePositiveInt(charsVal)
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid "+charsKey)
			return
		}
		charsN = n
	}
	snap := ch.LogSnapshot(full)
	data := snap.Data
	if linesSet {
		data = logbuf.TailLines(data, linesN)
	}
	if charsSet {
		data = logbuf.TailBytes(data, charsN)
	}
	setLogHeaders(w, snap.Epoch, snap.Total, snap.Mark, snap.HasMark, false, 0, len(data))
	if tagsMode {
		start := uint64(0)
		if uint64(len(data)) <= snap.Total {
			start = snap.Total - uint64(len(data))
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok":        true,
			"epoch":     snap.Epoch,
			"epoch_ok":  true,
			"total":     snap.Total,
			"start":     start,
			"truncated": false,
			"dropped":   uint64(0),
			"bytes":     base64.StdEncoding.EncodeToString(data),
			"tags":      ch.InputTagsRange(start, snap.Total),
		})
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleLogClear 实现 POST /log/clear：软清默认视图（不清环字节/磁盘/mark）。
func (s *Server) handleLogClear(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok || !s.guardLock(w, r, m, name) {
		return
	}
	cleared, epoch, total := ch.LogClear()
	viewLen := len(ch.LogSnapshot(false).Data)
	w.Header().Set("X-Log-Epoch", strconv.FormatUint(uint64(epoch), 10))
	w.Header().Set("X-Log-Total", strconv.FormatUint(total, 10))
	WriteJSON(w, http.StatusOK, map[string]any{
		"cleared":       1,
		"board":         name,
		"cleared_bytes": cleared,
		"log_bytes":     viewLen,
	})
}

// sanitizeDownloadName 把通道名净化为安全下载文件名主体。
func sanitizeDownloadName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "channel"
	}
	return b.String()
}

// handleLogDownload 实现 GET /log/download：默认整环有效区、去 ANSI 与控制字节、
// raw=1 原文、view=1 默认视图起点、chars=N 尾部 N 字节（清洗后）。
func (s *Server) handleLogDownload(w http.ResponseWriter, r *http.Request) {
	ch, name, ok := s.resolveLogChannel(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	raw := truthyParam(q.Get("raw"))
	view := truthyParam(q.Get("view"))
	charsVal, charsKey, charsSet := firstQuery(q, "chars", "n", "count", "tail")
	charsN := 0
	if charsSet {
		n, valid := parsePositiveInt(charsVal)
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid "+charsKey)
			return
		}
		charsN = n
	}
	// 默认整环有效区 [max(total-cap,0), total)；view=1 用默认视图起点。
	snap := ch.LogSnapshot(!view)
	data := snap.Data
	if !raw {
		data = logbuf.StripControl(data)
	}
	if charsSet {
		data = logbuf.TailBytes(data, charsN)
	}
	fname := fmt.Sprintf("%s-log-%s.txt", sanitizeDownloadName(name), s.opts.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	w.Header().Set("X-Log-Epoch", strconv.FormatUint(uint64(snap.Epoch), 10))
	w.Header().Set("X-Log-Total", strconv.FormatUint(snap.Total, 10))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// handleLogDisk 实现 POST /log/disk：运行期开关磁盘日志（enabled 缺省/非布尔非数字按 true；
// 布尔取原值、数字非 0 为开）。开启时回填当前整环（# ring-backfill + 整环），dropped 归零；
// 关闭时先抽干队列再停止。目录不可用返回 400 log disk toggle failed: log_dir empty or cannot open。
func (s *Server) handleLogDisk(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if !s.guardAgentPause(w, r, m, name) {
		return
	}
	enabled := true
	if v, exists := m["enabled"]; exists && v != nil {
		switch t := v.(type) {
		case bool:
			enabled = t
		case float64:
			enabled = t != 0
		}
	}
	if err := ch.SetDiskLog(enabled); err != nil {
		if errors.Is(err, bridge.ErrLogDisk) {
			WriteError(w, http.StatusBadRequest, "log disk toggle failed: log_dir empty or cannot open")
			return
		}
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleAgentMark 实现 POST /agent/mark：把 Agent 标记置为当前 total。
// 返回 {ok, board, previous_mark, mark}；previous_mark 从未设置过时为 null。
func (s *Server) handleAgentMark(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	prev, hadPrev, mark := ch.LogMark()
	var prevVal any
	if hadPrev {
		prevVal = prev
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"board":         name,
		"previous_mark": prevVal,
		"mark":          mark,
	})
}

// handleAgentLog 实现 GET /agent/log?all=1：返回 [mark,total) 增量（不修改标记）。
// 未设置标记返回空体 + X-Log-Mark: none；标记被覆盖返回整环（最多 cap 字节）+ truncated=1 + dropped。
func (s *Server) handleAgentLog(w http.ResponseWriter, r *http.Request) {
	ch, _, ok := s.resolveLogChannel(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	if !truthyParam(q.Get("all")) {
		WriteError(w, http.StatusBadRequest, "all=1 is required (mark window only; use /log for cursors)")
		return
	}
	res := ch.LogFromMark()
	w.Header().Set("Content-Type", "text/plain")
	setLogHeaders(w, res.Epoch, res.Total, res.Mark, res.HasMark, res.Truncated, res.Dropped, len(res.Data))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.Data)
}
