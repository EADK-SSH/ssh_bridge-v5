package httpapi

import (
	"math"
	"net/http"
	"strings"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/service/device"
)

func (s *Server) deviceSvc() *device.Service {
	return s.device
}

// lookupChannelEntry 返回通道配置条目与所属段（boards/ssh）。
func (s *Server) lookupChannelEntry(name string) (map[string]any, bool) {
	if s.opts.Store == nil {
		return nil, false
	}
	snap := s.opts.Store.Snapshot()
	for _, sec := range []string{"boards", "ssh"} {
		m, _ := snap[sec].(map[string]any)
		if e, ok := m[name].(map[string]any); ok {
			return e, true
		}
	}
	return nil, false
}

func (s *Server) handleActions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	board := q.Get("board")
	link := q.Get("link")
	if (board == "") == (link == "") {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return
	}
	name := board
	if link != "" {
		name = link
	}
	entry, ok := s.lookupChannelEntry(name)
	if !ok {
		WriteError(w, http.StatusNotFound, "channel not found")
		return
	}
	btns, rawActions, rawRelayActions := device.ExtractButtons(entry)
	// 只列出统一 buttons[]（ExtractButtons 为兼容查找合并了 actions；完整视图单独给出 legacy 字段）
	var unified []device.Button
	if arr, ok := entry["buttons"].([]any); ok {
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				unified = append(unified, device.ParseButton(m))
			}
		}
	}
	if q.Get("view") == "agent" {
		list := make([]map[string]any, 0, len(unified))
		for _, b := range unified {
			list = append(list, device.ButtonSummary(b))
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok": true, "board": name, "view": "agent", "buttons": list,
		})
		return
	}
	full := make([]map[string]any, 0, len(unified))
	for _, b := range unified {
		full = append(full, device.ButtonFull(b))
	}
	if rawActions == nil {
		rawActions = []any{}
	}
	if rawRelayActions == nil {
		rawRelayActions = []any{}
	}
	_ = btns
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"board":         name,
		"actions":       rawActions,
		"relay_actions": rawRelayActions,
		"buttons":       full,
	})
}

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	board, _ := m["board"].(string)
	link, _ := m["link"].(string)
	id, _ := m["id"].(string)
	if (board == "") == (link == "") || strings.TrimSpace(id) == "" {
		WriteError(w, http.StatusBadRequest, "board or link and id required")
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	name := board
	var (
		ch  *bridge.SerialChannel
		err error
	)
	if link != "" {
		name = link
		ch, err = s.opts.Bridge.LinkChannel(name)
	} else {
		ch, err = s.opts.Bridge.SerialChannel(name)
	}
	if err != nil {
		WriteError(w, http.StatusNotFound, "channel not found")
		return
	}
	// 暂停 Agent 期间拦截 Agent 发起的按钮动作（网页人工点击带 X-Human-UI，照常放行）；
	// 这是「永不 409/423」在暂停场景下唯一的主动拦截，避免 Agent 用按钮绕过暂停。
	if !s.guardAgentPause(w, r, m, name) {
		return
	}
	entry, exists := s.lookupChannelEntry(name)
	if !exists {
		WriteError(w, http.StatusNotFound, "channel not found")
		return
	}
	btns, _, _ := device.ExtractButtons(entry)
	var btn *device.Button
	for i := range btns {
		if btns[i].ID == id {
			b := btns[i]
			btn = &b
			break
		}
	}
	if btn == nil {
		WriteError(w, http.StatusNotFound, "action id not found")
		return
	}
	if s.device == nil {
		WriteError(w, http.StatusNotImplemented, "device service not configured")
		return
	}
	s.recordChannelInput(ch, r, m)
	results := s.device.Execute(r.Context(), ch, name, *btn)
	truncated := false
	for _, rr := range results {
		if rr.Truncated {
			truncated = true
		}
	}
	resp := map[string]any{"ok": true, "id": btn.ID, "results": results}
	if truncated {
		resp["truncated"] = true
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRelays(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		WriteError(w, http.StatusNotImplemented, "store not configured")
		return
	}
	osName := "linux"
	if env := s.opts.Store.Env(); env.OS != "" {
		osName = env.OS
	}
	if r.Method == http.MethodGet {
		snap := s.opts.Store.Snapshot()
		cfgs := device.RelayConfigs(snap, osName)
		list := make([]map[string]any, 0, len(cfgs))
		relays, _ := snap["relays"].(map[string]any)
		names := boardSortedKeys(relays)
		for _, name := range names {
			rc := cfgs[name]
			item := map[string]any{}
			for k, v := range rc.Raw {
				// 兼容清理旧版本误写回的接口控制字段，不把它们当继电器配置返回。
				if k == "op" || k == "config" {
					continue
				}
				item[k] = v
			}
			item["name"] = name
			item["enable"] = rc.Enable
			item["effective_port"] = rc.EffectivePort
			item["actual_baudrate"] = rc.EffectiveBaud
			item["relay_channels"] = rc.Channels
			list = append(list, item)
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "relays": list, "count": len(list)})
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	op, _ := m["op"].(string)
	name, _ := m["name"].(string)
	if !device.ValidRelayName(name) {
		WriteError(w, http.StatusBadRequest, "invalid name")
		return
	}
	snap := s.opts.Store.Snapshot()
	root, okCopy := copyConfigMap(snap)
	if !okCopy {
		WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	relays := configSection(root, "relays")
	applyFields := func(entry map[string]any, fields map[string]any) {
		for k, v := range fields {
			// name 是字典键；op/config 是请求控制字段，不能写回继电器配置条目。
			if k == "name" || k == "op" || k == "config" {
				continue
			}
			entry[k] = v
		}
	}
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
		return true
	}
	switch op {
	case "add":
		if _, exists := relays[name]; exists {
			WriteError(w, http.StatusBadRequest, "relay already exists")
			return
		}
		entry := map[string]any{
			"enable": true, "port": "", "windows_port": "", "linux_port": "", "relay_channels": float64(1),
			"baudrate": float64(9600), "io_inverted": false, "post_write_delay_ms": float64(100),
		}
		if cfg, ok := m["config"].(map[string]any); ok {
			applyFields(entry, cfg)
		}
		applyFields(entry, m)
		relays[name] = entry
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "add", "name": name})
	case "set":
		entry, exists := relays[name].(map[string]any)
		if !exists {
			WriteError(w, http.StatusNotFound, "relay not found")
			return
		}
		if cfg, ok := m["config"].(map[string]any); ok {
			applyFields(entry, cfg)
		}
		applyFields(entry, m)
		for _, k := range []string{"op", "config", "name"} {
			delete(entry, k)
		}
		relays[name] = entry
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "set", "name": name})
	case "delete":
		if _, exists := relays[name]; !exists {
			WriteError(w, http.StatusNotFound, "relay not found")
			return
		}
		delete(relays, name)
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "delete", "name": name, "deleted": true})
	case "enable":
		entry, exists := relays[name].(map[string]any)
		if !exists {
			WriteError(w, http.StatusNotFound, "relay not found")
			return
		}
		var val bool
		okVal := false
		if v, has := m["enabled"]; has {
			val, okVal = v.(bool)
		} else if v, has := m["enable"]; has {
			val, okVal = v.(bool)
		}
		if !okVal {
			WriteError(w, http.StatusBadRequest, "invalid enabled")
			return
		}
		entry["enable"] = val
		if !save() {
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "enable", "name": name, "enabled": val})
	case "test":
		// op=test：不写配置，直接对已保存的继电器输出一次 ON/OFF/脉冲（用于网页硬件自检）。
		if _, exists := relays[name]; !exists {
			WriteError(w, http.StatusNotFound, "relay not found")
			return
		}
		if s.device == nil {
			WriteError(w, http.StatusNotImplemented, "device service not configured")
			return
		}
		chNum := 1
		if v, has := m["channel"]; has && v != nil {
			f, ok := v.(float64)
			if !ok || f != float64(int(f)) || f < 1 || f > 16 {
				WriteError(w, http.StatusBadRequest, "channel must be 1-16")
				return
			}
			chNum = int(f)
		}
		mode := "pulse"
		if v, has := m["mode"]; has && v != nil {
			str, ok := v.(string)
			if !ok {
				WriteError(w, http.StatusBadRequest, "invalid mode")
				return
			}
			if strings.TrimSpace(str) != "" {
				mode = strings.ToLower(strings.TrimSpace(str))
			}
		}
		switch mode {
		case "pulse", "on", "hold_on", "off", "hold_off":
		default:
			WriteError(w, http.StatusBadRequest, "invalid mode")
			return
		}
		hold := 1.0
		if v, has := m["hold_seconds"]; has && v != nil {
			f, ok := v.(float64)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 30 {
				WriteError(w, http.StatusBadRequest, "hold_seconds must be 0-30")
				return
			}
			hold = f
		}
		if err := s.device.Relays.RelayOp(s.device.RelaysSnapshot(), name, chNum, mode, hold, false, false); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "op": "test", "name": name, "channel": chNum, "mode": mode, "hold_seconds": hold})
	default:
		WriteError(w, http.StatusBadRequest, "unknown op")
	}
}

func (s *Server) handleRelayActions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	board := q.Get("board")
	link := q.Get("link")
	if (board == "") == (link == "") {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return
	}
	if link != "" {
		WriteError(w, http.StatusNotFound, "channel not found")
		return
	}
	entry, ok := s.lookupChannelEntry(board)
	if !ok {
		WriteError(w, http.StatusNotFound, "channel not found")
		return
	}
	btns, _, _ := device.ExtractButtons(entry)
	list := make([]map[string]any, 0)
	for _, b := range btns {
		if b.Backend == "relay" {
			list = append(list, device.ButtonFull(b))
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "board": board, "relay_actions": list})
}
