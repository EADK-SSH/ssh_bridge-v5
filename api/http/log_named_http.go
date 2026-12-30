package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ssh-bridge-v5/core/bridge"
)

const (
	namedLogMaxNameRunes = 120
	namedLogMaxTextBytes = 8192
)

func apiNamedLogTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// handleLogNamed 实现 POST /log/named：AI 执行过程的命名日志（start / finish / archive）。
// 纯日志簿记，不写通道数据，因此不取 Agent 锁、也不受人类暂停 /agent/pause 影响。
func (s *Server) handleLogNamed(w http.ResponseWriter, r *http.Request) {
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
	linkMode := false
	if v, exists := m["link"]; exists && v != nil {
		if _, isStr := v.(string); isStr {
			linkMode = true
		}
	}

	actionVal, exists := m["action"]
	if !exists || actionVal == nil {
		WriteError(w, http.StatusBadRequest, "action required")
		return
	}
	action, isStr := actionVal.(string)
	if !isStr {
		WriteError(w, http.StatusBadRequest, "invalid action")
		return
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "start":
		s.handleNamedLogStart(w, ch, name, linkMode, m)
	case "finish":
		s.handleNamedLogFinish(w, ch, name, linkMode, m)
	case "archive":
		s.handleNamedLogArchive(w, ch, name, linkMode, m)
	default:
		WriteError(w, http.StatusBadRequest, "invalid action (want start|finish|archive)")
	}
}

func namedLogChannelFields(out map[string]any, linkMode bool, name string) {
	if linkMode {
		out["link"] = name
		out["channel"] = "ssh"
	} else {
		out["board"] = name
		out["channel"] = "serial"
	}
}

func normalizeNamedLogAPIText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			// 丢弃不可打印控制字符
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func validNamedLogAPIID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func (s *Server) handleNamedLogStart(w http.ResponseWriter, ch *bridge.SerialChannel, name string, linkMode bool, m map[string]any) {
	rawName, present, _, ok := namedLogAPIString(m, w, "name")
	if !ok {
		return
	}
	if !present {
		WriteError(w, http.StatusBadRequest, "name required")
		return
	}
	logName := strings.TrimSpace(rawName)
	if logName == "" {
		WriteError(w, http.StatusBadRequest, "name required")
		return
	}
	if utf8.RuneCountInString(logName) > namedLogMaxNameRunes {
		WriteError(w, http.StatusBadRequest, "name too long (max 120 chars)")
		return
	}
	for _, r := range logName {
		if unicode.IsControl(r) {
			WriteError(w, http.StatusBadRequest, "invalid name (control characters not allowed)")
			return
		}
	}

	rawDesc, present, _, ok := namedLogAPIString(m, w, "description")
	if !ok {
		return
	}
	if !present {
		WriteError(w, http.StatusBadRequest, "description required")
		return
	}
	desc := normalizeNamedLogAPIText(rawDesc)
	if desc == "" {
		WriteError(w, http.StatusBadRequest, "description required")
		return
	}
	if len(desc) > namedLogMaxTextBytes {
		WriteError(w, http.StatusBadRequest, "description too long (max 8192 bytes)")
		return
	}

	start, err := ch.StartNamedLog(logName, desc)
	if err != nil {
		var activeErr *bridge.NamedLogActiveError
		switch {
		case errors.As(err, &activeErr):
			active := activeErr.Active
			WriteErrorFields(w, http.StatusConflict, "named log already active", map[string]any{
				"active_id":         active.ID,
				"active_name":       active.Name,
				"active_path":       active.Path,
				"active_started_at": apiNamedLogTime(active.StartedAt),
			})
		case errors.Is(err, bridge.ErrNamedLogDir):
			WriteError(w, http.StatusBadRequest, "named log start failed: log_dir empty or cannot open")
		case errors.Is(err, bridge.ErrBadParam):
			WriteError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), bridge.ErrBadParam.Error()+": "))
		default:
			WriteError(w, http.StatusInternalServerError, "named log start failed")
		}
		return
	}
	out := map[string]any{
		"ok":          true,
		"action":      "start",
		"id":          start.ID,
		"name":        start.Name,
		"description": start.Description,
		"path":        start.Path,
		"started_at":  apiNamedLogTime(start.StartedAt),
		"start_epoch": start.StartEpoch,
		"start_total": start.StartTotal,
	}
	namedLogChannelFields(out, linkMode, name)
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleNamedLogFinish(w http.ResponseWriter, ch *bridge.SerialChannel, name string, linkMode bool, m map[string]any) {
	rawResult, present, _, ok := namedLogAPIString(m, w, "result")
	if !ok {
		return
	}
	if !present {
		WriteError(w, http.StatusBadRequest, "result required")
		return
	}
	result := normalizeNamedLogAPIText(rawResult)
	if result == "" {
		WriteError(w, http.StatusBadRequest, "result required")
		return
	}
	if len(result) > namedLogMaxTextBytes {
		WriteError(w, http.StatusBadRequest, "result too long (max 8192 bytes)")
		return
	}

	id := ""
	if v, exists := m["id"]; exists && v != nil {
		str, isStr := v.(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "id must be string")
			return
		}
		id = strings.TrimSpace(str)
		if id != "" && !validNamedLogAPIID(id) {
			WriteError(w, http.StatusBadRequest, "invalid id")
			return
		}
	}

	res, err := ch.FinishNamedLog(id, result)
	if err != nil {
		switch {
		case errors.Is(err, bridge.ErrNamedLogBadID):
			WriteError(w, http.StatusBadRequest, "invalid id")
		case errors.Is(err, bridge.ErrNamedLogNotActive):
			WriteError(w, http.StatusConflict, "named log not active")
		case errors.Is(err, bridge.ErrNamedLogIDMismatch):
			WriteError(w, http.StatusConflict, "named log id mismatch")
		case errors.Is(err, bridge.ErrBadParam):
			WriteError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), bridge.ErrBadParam.Error()+": "))
		default:
			WriteError(w, http.StatusInternalServerError, "named log finish failed")
		}
		return
	}
	out := map[string]any{
		"ok":             true,
		"action":         "finish",
		"id":             res.ID,
		"name":           res.Name,
		"path":           res.Path,
		"started_at":     apiNamedLogTime(res.StartedAt),
		"ended_at":       apiNamedLogTime(res.EndedAt),
		"captured_bytes": res.CapturedBytes,
		"dropped_bytes":  res.DroppedBytes,
		"archived":       false,
	}
	namedLogChannelFields(out, linkMode, name)
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleNamedLogArchive(w http.ResponseWriter, ch *bridge.SerialChannel, name string, linkMode bool, m map[string]any) {
	rawID, present, _, ok := namedLogAPIString(m, w, "id")
	if !ok {
		return
	}
	if !present {
		WriteError(w, http.StatusBadRequest, "id required")
		return
	}
	id := strings.TrimSpace(rawID)
	if id == "" {
		WriteError(w, http.StatusBadRequest, "id required")
		return
	}
	if !validNamedLogAPIID(id) {
		WriteError(w, http.StatusBadRequest, "invalid id")
		return
	}

	res, err := ch.ArchiveNamedLog(id)
	if err != nil {
		switch {
		case errors.Is(err, bridge.ErrNamedLogBadID):
			WriteError(w, http.StatusBadRequest, "invalid id")
		case errors.Is(err, bridge.ErrNamedLogStillActive):
			WriteError(w, http.StatusConflict, "named log still active")
		case errors.Is(err, bridge.ErrNamedLogNotFound):
			WriteError(w, http.StatusNotFound, "named log not found")
		default:
			WriteError(w, http.StatusInternalServerError, "named log archive failed")
		}
		return
	}
	out := map[string]any{
		"ok":               true,
		"action":           "archive",
		"id":               res.ID,
		"name":             res.Name,
		"path":             res.Path,
		"archived":         true,
		"already_archived": res.AlreadyArchived,
		"archived_at":      apiNamedLogTime(res.ArchivedAt),
	}
	if res.SourcePath != "" {
		out["source_path"] = res.SourcePath
	}
	namedLogChannelFields(out, linkMode, name)
	WriteJSON(w, http.StatusOK, out)
}

// namedLogAPIString 读取 JSON 字符串字段：present=false 表示缺失/null；isStr=false 表示类型错误（已写 400）。
func namedLogAPIString(m map[string]any, w http.ResponseWriter, key string) (val string, present, isStr, ok bool) {
	v, exists := m[key]
	if !exists || v == nil {
		return "", false, false, true
	}
	str, isString := v.(string)
	if !isString {
		WriteError(w, http.StatusBadRequest, key+" must be string")
		return "", true, false, false
	}
	return str, true, true, true
}
