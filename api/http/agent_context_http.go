package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"ssh-bridge-v5/core/bridge"
)

const (
	agentContextDefaultLines = 40
	agentContextMaxLines     = 200
)

// handleAgentContext 一次返回「AI 当前最需要看的上下文」：
// 通道探测 + 按钮摘要 + 日志游标 + 清洗后的当前可见串口文本尾部。
// 纯只读：不移动 mark、不清视图、不取锁、不写操作时间线。
func (s *Server) handleAgentContext(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	maxLines := agentContextDefaultLines
	if vals, exists := r.URL.Query()["lines"]; exists {
		raw := ""
		if len(vals) > 0 {
			raw = strings.TrimSpace(vals[0])
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > agentContextMaxLines {
			WriteError(w, http.StatusBadRequest, "invalid lines (want 1-200)")
			return
		}
		maxLines = n
	}
	ch, name, ok := s.resolveAnyChannelQuery(w, r, true)
	if !ok {
		return
	}
	item := s.agentStateItem(ch)
	snap := ch.LogSnapshot(false)
	view := terminalViewText(snap.Data, ch.Spec().Encoding)
	lines, totalLines, lastLine, lastNonempty := terminalViewLines(view, maxLines)

	var mark any
	if snap.HasMark {
		mark = snap.Mark
	}
	item["log"] = map[string]any{
		"epoch":      snap.Epoch,
		"cursor":     snap.Total,
		"view_bytes": len(snap.Data),
		"cap":        snap.Cap,
		"truncated":  snap.Truncated,
		"dropped":    snap.Dropped,
		"has_mark":   snap.HasMark,
		"mark":       mark,
	}
	item["recent"] = map[string]any{
		"lines":              lines,
		"text":               strings.Join(lines, "\n"),
		"line_count":         len(lines),
		"total_lines":        totalLines,
		"truncated":          totalLines > len(lines),
		"last_line":          lastLine,
		"last_nonempty_line": lastNonempty,
	}
	// 通道名以寻址结果为准（board / link / name 三种寻址均统一回显）。
	item["board"] = name
	item["ok"] = true
	WriteJSON(w, http.StatusOK, item)
}

// terminalViewText 把日志字节转成适合 AI 直接阅读的纯文本：
// 按通道编码解码、去掉 ANSI/OSC/控制字符、处理退格，并把 CR/CRLF 统一成换行。
func terminalViewText(data []byte, encoding string) string {
	raw := bridge.DecodeText(data, encoding)
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	return sanitizeTerminalRunes(raw)
}

func sanitizeTerminalRunes(s string) string {
	rs := []rune(s)
	out := make([]rune, 0, len(rs))
	skipString := false // OSC / DCS / APC 等直到 BEL 或 ST(ESC \)
	for i := 0; i < len(rs); {
		r := rs[i]
		if skipString {
			if r == 0x07 {
				skipString = false
				i++
				continue
			}
			if r == 0x1b && i+1 < len(rs) && rs[i+1] == '\\' {
				skipString = false
				i += 2
				continue
			}
			i++
			continue
		}
		switch r {
		case 0x1b: // ESC
			if i+1 >= len(rs) {
				i++
				continue
			}
			n := rs[i+1]
			switch n {
			case '[': // CSI: 直到 0x40..0x7e 终止字节
				i += 2
				for i < len(rs) {
					c := rs[i]
					i++
					if c >= 0x40 && c <= 0x7e {
						break
					}
				}
			case ']', 'P', 'X', '^', '_':
				skipString = true
				i += 2
			default:
				i += 2
			}
		case '\b':
			if len(out) > 0 && out[len(out)-1] != '\n' {
				out = out[:len(out)-1]
			}
			i++
		case '\r':
			out = append(out, '\n')
			i++
		case '\t', '\n':
			out = append(out, r)
			i++
		default:
			if r >= 0x20 && r != 0x7f {
				out = append(out, r)
			}
			i++
		}
	}
	return strings.TrimRight(string(out), "\n")
}

// terminalViewLines 取清洗后文本的最后 maxLines 行，同时给出总行数与末行/末非空行。
func terminalViewLines(view string, maxLines int) (lines []string, total int, lastLine, lastNonempty string) {
	if view == "" {
		return []string{}, 0, "", ""
	}
	all := strings.Split(view, "\n")
	total = len(all)
	lastLine = all[len(all)-1]
	for i := len(all) - 1; i >= 0; i-- {
		if strings.TrimSpace(all[i]) != "" {
			lastNonempty = all[i]
			break
		}
	}
	start := 0
	if maxLines > 0 && total > maxLines {
		start = total - maxLines
	}
	lines = append([]string{}, all[start:]...)
	return lines, total, lastLine, lastNonempty
}
