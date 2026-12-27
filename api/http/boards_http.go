package httpapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"unicode"

	"ssh-bridge-v5/core/lock"
)

func validChannelName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return false
		}
	}
	if strings.Contains(name, "..") {
		return false
	}
	return true
}

func copyConfigMap(in map[string]any) (map[string]any, bool) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, false
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, false
	}
	return out, true
}

func configSection(root map[string]any, sec string) map[string]any {
	m, ok := root[sec].(map[string]any)
	if !ok || m == nil {
		m = map[string]any{}
		root[sec] = m
	}
	return m
}

func entryByName(sec map[string]any, name string) (map[string]any, bool) {
	e, ok := sec[name].(map[string]any)
	return e, ok
}

func (s *Server) handleBoards(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	if r.Method == http.MethodGet {
		snap := s.opts.Store.Snapshot()
		boards, _ := snap["boards"].(map[string]any)
		ssh, _ := snap["ssh"].(map[string]any)
		name := r.URL.Query().Get("name")
		if name != "" {
			if e, ok := entryByName(boards, name); ok {
				out := cloneMap(e)
				out["name"] = name
				if _, has := out["type"]; !has {
					out["type"] = "board"
				}
				if _, has := out["buttons"]; !has {
					out["buttons"] = []any{}
				}
				WriteJSON(w, http.StatusOK, out)
				return
			}
			if e, ok := entryByName(ssh, name); ok {
				out := cloneMap(e)
				out["name"] = name
				if _, has := out["type"]; !has {
					out["type"] = "ssh"
				}
				if _, has := out["buttons"]; !has {
					out["buttons"] = []any{}
				}
				WriteJSON(w, http.StatusOK, out)
				return
			}
			WriteError(w, http.StatusNotFound, "channel not found")
			return
		}
		boardList := make([]map[string]any, 0, len(boards))
		for _, k := range boardSortedKeys(boards) {
			e, _ := boards[k].(map[string]any)
			item := cloneMap(e)
			item["name"] = k
			item["type"] = "board"
			if _, has := item["buttons"]; !has {
				item["buttons"] = []any{}
			}
			boardList = append(boardList, item)
		}
		sshList := make([]map[string]any, 0, len(ssh))
		for _, k := range boardSortedKeys(ssh) {
			e, _ := ssh[k].(map[string]any)
			item := cloneMap(e)
			item["name"] = k
			item["type"] = "ssh"
			if _, has := item["buttons"]; !has {
				item["buttons"] = []any{}
			}
			sshList = append(sshList, item)
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"boards": boardList,
			"ssh":    sshList,
			"count":  len(boardList) + len(sshList),
		})
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	op, _ := m["op"].(string)
	if op == "" {
		WriteError(w, http.StatusBadRequest, "op is required")
		return
	}
	name := ""
	if v, ok := m["name"].(string); ok {
		name = v
	} else if v, ok := m["board"].(string); ok {
		name = v
	}
	if !validChannelName(name) {
		WriteError(w, http.StatusBadRequest, "invalid name")
		return
	}
	snap := s.opts.Store.Snapshot()
	root, ok := copyConfigMap(snap)
	if !ok {
		WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	boards := configSection(root, "boards")
	ssh := configSection(root, "ssh")
	save := func() bool {
		_, fe, err := s.opts.Store.ReplaceFull(root)
		if fe != nil {
			writeFieldError(w, fe)
			return false
		}
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "write failed")
			return false
		}
		s.applyConfigToBridge()
		return true
	}
	switch op {
	case "add":
		typ, _ := m["type"].(string)
		if typ != "board" && typ != "ssh" {
			WriteError(w, http.StatusBadRequest, "invalid type")
			return
		}
		var sec, other map[string]any
		if typ == "board" {
			sec, other = boards, ssh
		} else {
			sec, other = ssh, boards
		}
		if _, conflict := other[name]; conflict {
			WriteError(w, http.StatusConflict, "name conflict across sections")
			return
		}
		existing, replaced := entryByName(sec, name)
		entry := map[string]any{}
		if replaced {
			entry = cloneMap(existing)
		}
		if cfg, ok := m["config"].(map[string]any); ok {
			for k, v := range cfg {
				entry[k] = v
			}
		}
		for k, v := range m {
			switch k {
			case "op", "type", "name", "board", "config":
				continue
			}
			entry[k] = v
		}
		entry["name"] = name
		sec[name] = entry
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "add", "name": name, "type": typ, "replaced": replaced})
	case "delete":
		typ, _ := m["type"].(string)
		var sec map[string]any
		found := false
		if typ != "" && typ != "board" && typ != "ssh" {
			WriteError(w, http.StatusBadRequest, "invalid type")
			return
		}
		if typ == "" || typ == "board" {
			if _, ok := boards[name]; ok {
				sec, found = boards, true
			}
		}
		if !found && (typ == "" || typ == "ssh") {
			if _, ok := ssh[name]; ok {
				sec, found = ssh, true
			}
		}
		if !found || sec == nil {
			WriteError(w, http.StatusNotFound, "channel not found")
			return
		}
		if s.locks != nil {
			if _, held := s.locks.Snapshot(name); held {
				WriteError(w, http.StatusConflict, "channel busy")
				return
			}
		}
		if s.opts.Bridge != nil {
			if ch, err := s.opts.Bridge.SerialChannel(name); err == nil && ch.ActiveTasks() > 0 {
				WriteError(w, http.StatusConflict, "channel busy")
				return
			}
		}
		delete(sec, name)
		if !save() {
			return
		}
		if s.locks != nil {
			if h, had := s.locks.Delete(name); had {
				s.emitLock("lock.release", name, h, "channel_deleted")
			}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "delete", "name": name, "deleted": true})
	case "enable":
		var val bool
		okVal := false
		if v, exists := m["enabled"]; exists {
			val, okVal = v.(bool)
		} else if v, exists := m["enable"]; exists {
			val, okVal = v.(bool)
		}
		if !okVal {
			WriteError(w, http.StatusBadRequest, "invalid enabled")
			return
		}
		entry, exists := entryByName(boards, name)
		if !exists {
			entry, exists = entryByName(ssh, name)
		}
		if !exists {
			WriteError(w, http.StatusNotFound, "channel not found")
			return
		}
		entry["enabled"] = val
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "enable", "name": name, "enabled": val})
	case "set_buttons", "set_actions", "set_relay_actions":
		entry, exists := entryByName(boards, name)
		if !exists {
			entry, exists = entryByName(ssh, name)
		}
		if !exists {
			WriteError(w, http.StatusNotFound, "channel not found")
			return
		}
		raw, has := m["buttons"]
		if !has {
			raw = m["actions"]
		}
		if raw == nil {
			raw = []any{}
		}
		arr, ok := raw.([]any)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid buttons")
			return
		}
		seen := map[string]bool{}
		norm := make([]any, 0, len(arr))
		for _, it := range arr {
			bm, ok := it.(map[string]any)
			if !ok {
				WriteError(w, http.StatusBadRequest, "invalid buttons")
				return
			}
			id, ok := bm["id"].(string)
			if !ok || strings.TrimSpace(id) == "" || seen[id] {
				WriteError(w, http.StatusBadRequest, "invalid buttons")
				return
			}
			seen[id] = true
			norm = append(norm, bm)
		}
		entry["buttons"] = norm
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "set_buttons", "name": name, "buttons": len(norm)})
	default:
		WriteError(w, http.StatusBadRequest, "unknown op")
	}
}

func cloneMap(in map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		if b, err := json.Marshal(v); err == nil {
			var nv any
			if json.Unmarshal(b, &nv) == nil {
				out[k] = nv
				continue
			}
		}
		out[k] = v
	}
	return out
}

func boardSortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ensure lock import used
var _ = lock.DefaultTTLMs
