package httpapi

import (
	"net/http"
	"strings"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/service/wait"
)

type waitSpec = wait.Spec

func parseTargetField(v any) ([]string, bool) {
	switch tv := v.(type) {
	case string:
		arr, ok := bridge.NormalizeTargets([]string{tv})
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
		return bridge.NormalizeTargets(items)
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

	resp, cerr, alive := wait.Start(r.Context(), ch, name, sp)
	if !alive {
		return
	}
	if cerr != nil {
		writeCursorInvalid(w, cerr.Reason, cerr.Board, cerr.Epoch, cerr.Total, cerr.Since, cerr.ScanPos)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}
