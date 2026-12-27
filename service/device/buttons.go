// Package device 实现设备控制面：统一按钮模型、继电器协议、Lua 沙箱与行式 DSL 脚本。
package device

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
)

// MaxScriptBytes 是脚本体上限（32KiB）。
const MaxScriptBytes = 32768

// MaxHostCommands 是 host 模式单次最多执行的命令数。
const MaxHostCommands = 16

// Button 是统一按钮模型（§10.1）。
type Button struct {
	ID               string
	Label            string
	Enable           bool
	Backend          string // commands / relay / script
	Commands         []string
	Run              string // channel / host
	DelayMs          int
	StopOnError      bool
	Relay            string
	RelayChannel     int
	Mode             string
	HoldSeconds      float64
	PolarityInverted bool
	HasPolarity      bool
	Script           string
	Raw              map[string]any
}

// Result 是 /action 执行结果项。
type Result struct {
	Cmd       string `json:"cmd"`
	OK        bool   `json:"ok"`
	Pending   bool   `json:"pending,omitempty"`
	Output    string `json:"output,omitempty"`
	Line      int    `json:"line,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

func strField(m map[string]any, key, def string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return def
}

func boolField(m map[string]any, key string, def bool) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return def
}

func intField(m map[string]any, key string, def int) int {
	switch v := m[key].(type) {
	case float64:
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			return int(v)
		}
	case int:
		return v
	case int64:
		return int(v)
	}
	return def
}

func floatField(m map[string]any, key string, def float64) float64 {
	switch v := m[key].(type) {
	case float64:
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			return v
		}
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return def
}

// ParseButton 把 JSON 对象解析为 Button；放宽兼容字段，未知字段保留在 Raw。
func ParseButton(m map[string]any) Button {
	b := Button{Raw: m}
	b.ID = strField(m, "id", "")
	b.Label = strField(m, "label", b.ID)
	b.Enable = boolField(m, "enable", true)
	backend := strings.ToLower(strings.TrimSpace(strField(m, "backend", "")))
	_, hasRelay := m["relay"]
	if backend == "" {
		if hasRelay {
			backend = "relay"
		} else {
			backend = "commands"
		}
	}
	b.Backend = backend
	b.Run = strings.ToLower(strings.TrimSpace(strField(m, "run", "channel")))
	if b.Run != "host" {
		b.Run = "channel"
	}
	b.DelayMs = intField(m, "delay_ms", 200)
	if b.DelayMs < 0 {
		b.DelayMs = 0
	}
	b.StopOnError = boolField(m, "stop_on_error", false)
	if arr, ok := m["commands"].([]any); ok {
		for _, it := range arr {
			if s, ok := it.(string); ok {
				b.Commands = append(b.Commands, s)
			} else {
				b.Commands = append(b.Commands, "")
			}
		}
	} else if arrs, ok := m["commands"].([]string); ok {
		b.Commands = append(b.Commands, arrs...)
	}
	b.Relay = strField(m, "relay", "")
	b.RelayChannel = intField(m, "channel", 1)
	b.Mode = strings.ToLower(strings.TrimSpace(strField(m, "mode", "pulse")))
	switch b.Mode {
	case "on", "hold_on":
		b.Mode = "on"
	case "off", "hold_off":
		b.Mode = "off"
	default:
		b.Mode = "pulse"
	}
	b.HoldSeconds = floatField(m, "hold_seconds", 1.0)
	if b.HoldSeconds <= 0 || math.IsNaN(b.HoldSeconds) {
		b.HoldSeconds = 1.0
	}
	if v, exists := m["polarity_inverted"]; exists {
		if bv, ok := v.(bool); ok {
			b.PolarityInverted = bv
			b.HasPolarity = true
		}
	}
	if s, ok := m["script"].(string); ok {
		b.Script = s
	} else if _, exists := m["script"]; exists && m["script"] != nil {
		b.Script = fmt.Sprint(m["script"])
	}
	return b
}

// ValidButtonID 校验按钮 id：1–64 字节，不能含空白/控制字符。
func ValidButtonID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// NormalizeButtons 校验并规范化按钮数组（保留未知字段）。返回写入配置的数组。
func NormalizeButtons(raw any) ([]any, error) {
	arr, ok := raw.([]any)
	if !ok {
		return nil, errors.New("invalid buttons")
	}
	seen := map[string]bool{}
	out := make([]any, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			return nil, errors.New("invalid buttons")
		}
		id, _ := m["id"].(string)
		if !ValidButtonID(id) {
			if strings.ContainsAny(id, " \t\r\n") {
				return nil, fmt.Errorf("invalid button id %q: whitespace not allowed", id)
			}
			return nil, fmt.Errorf("invalid button id %q", id)
		}
		if seen[id] {
			return nil, fmt.Errorf("duplicate button id %q", id)
		}
		seen[id] = true
		// 深拷贝，避免修改调用方 map
		cp := map[string]any{}
		b, _ := json.Marshal(m)
		_ = json.Unmarshal(b, &cp)
		backend := strings.ToLower(strings.TrimSpace(strField(cp, "backend", "")))
		_, hasRelay := cp["relay"]
		if backend == "" {
			if hasRelay {
				backend = "relay"
			} else {
				backend = "commands"
			}
		}
		switch backend {
		case "commands", "relay", "script":
		default:
			return nil, fmt.Errorf("invalid backend %q", backend)
		}
		cp["backend"] = backend
		if _, has := cp["label"]; !has || strField(cp, "label", "") == "" {
			cp["label"] = id
		}
		if _, has := cp["enable"]; !has {
			cp["enable"] = true
		}
		if _, has := cp["delay_ms"]; !has {
			cp["delay_ms"] = 200
		} else if _, ok := cp["delay_ms"].(float64); !ok {
			return nil, fmt.Errorf("invalid delay_ms for button %q", id)
		}
		switch backend {
		case "commands":
			if v, has := cp["commands"]; has && v != nil {
				arr, ok := v.([]any)
				if !ok {
					return nil, fmt.Errorf("invalid commands for button %q", id)
				}
				norm := make([]any, 0, len(arr))
				for _, e := range arr {
					if s, ok := e.(string); ok {
						norm = append(norm, s)
					} else {
						norm = append(norm, "")
					}
				}
				cp["commands"] = norm
			} else {
				cp["commands"] = []any{}
			}
			if _, has := cp["run"]; !has {
				cp["run"] = "channel"
			}
		case "relay":
			if strField(cp, "relay", "") == "" {
				return nil, fmt.Errorf("relay name required for button %q", id)
			}
			if _, has := cp["channel"]; !has {
				cp["channel"] = float64(1)
			}
			if _, has := cp["mode"]; !has {
				cp["mode"] = "pulse"
			}
			if _, has := cp["hold_seconds"]; !has {
				cp["hold_seconds"] = 1.0
			}
		case "script":
			sv, has := cp["script"]
			if !has || sv == nil {
				return nil, fmt.Errorf("script body required for button %q", id)
			}
			s, ok := sv.(string)
			if !ok {
				return nil, fmt.Errorf("invalid script for button %q", id)
			}
			if len(s) > MaxScriptBytes {
				return nil, errors.New("script too large")
			}
		}
		out = append(out, cp)
	}
	return out, nil
}

// NormalizeRelayRaw 校验继电器名（非空、无控制字符）。
func ValidRelayName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// ExtractButtons 从通道配置条目与兼容字段中取出按钮列表（兼容 actions/relay_actions 优先）。
func ExtractButtons(entry map[string]any) ([]Button, []any, []any) {
	var rawActions, rawRelayActions []any
	if a, ok := entry["actions"].([]any); ok {
		rawActions = a
	}
	if a, ok := entry["relay_actions"].([]any); ok {
		rawRelayActions = a
	}
	var out []Button
	seen := map[string]bool{}
	appendList := func(list []any, forceRelay bool) {
		for _, it := range list {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			if forceRelay { // relay_actions 兼容数组：若未写 backend/relay 则按 relay 语义补齐
				cp := map[string]any{}
				for k, v := range m {
					cp[k] = v
				}
				if _, has := cp["backend"]; !has {
					cp["backend"] = "relay"
				}
				m = cp
			}
			b := ParseButton(m)
			if b.ID == "" || seen[b.ID] {
				continue
			}
			seen[b.ID] = true
			out = append(out, b)
		}
	}
	// 兼容查找顺序：actions/relay_actions → buttons
	appendList(rawActions, false)
	appendList(rawRelayActions, true)
	if arr, ok := entry["buttons"].([]any); ok {
		appendList(arr, false)
	}
	return out, rawActions, rawRelayActions
}

// ButtonSummary 是 view=agent 的最小字段视图。
func ButtonSummary(b Button) map[string]any {
	return map[string]any{"id": b.ID, "label": b.Label, "enable": b.Enable}
}

// ButtonFull 是完整视图（含规范化默认字段，保留未知字段）。
func ButtonFull(b Button) map[string]any {
	out := map[string]any{}
	for k, v := range b.Raw {
		out[k] = v
	}
	out["id"] = b.ID
	out["label"] = b.Label
	out["enable"] = b.Enable
	out["backend"] = b.Backend
	switch b.Backend {
	case "commands":
		cmds := make([]any, 0, len(b.Commands))
		for _, c := range b.Commands {
			cmds = append(cmds, c)
		}
		out["commands"] = cmds
		out["run"] = b.Run
		out["delay_ms"] = b.DelayMs
	case "relay":
		out["relay"] = b.Relay
		out["channel"] = b.RelayChannel
		out["mode"] = b.Mode
		out["hold_seconds"] = b.HoldSeconds
	case "script":
		out["script"] = b.Script
	}
	return out
}
