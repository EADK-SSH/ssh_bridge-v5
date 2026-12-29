// Package keys 实现设计文档 §6.2/§6.5 的按键序列解析器（零依赖叶子包）。
// 输入是 /send_keys keys 或 /expect step send.keys 的原始字符串，输出为按顺序发送的字节 token。
package keys

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxTokens 是单次按键序列允许的最大 token 数（§6.5）。
const MaxTokens = 128

// Parse 把按键序列解析为 token 列表（每个 token 是一段待写字节）。
// 普通文本按 UTF-8 字符逐个成为字面 token；`<<` 表示字面 `<`；其余 `<...>` 为命名/组合键。
func Parse(s string) ([][]byte, error) {
	var out [][]byte
	for i := 0; i < len(s); {
		if s[i] == '<' {
			if i+1 < len(s) && s[i+1] == '<' {
				out = append(out, []byte{'<'})
				i += 2
				continue
			}
			if j := strings.IndexByte(s[i+1:], '>'); j >= 0 {
				name := s[i+1 : i+1+j]
				b, err := resolveNamed(name)
				if err != nil {
					return nil, err
				}
				out = append(out, b)
				i = i + 1 + j + 1
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			out = append(out, []byte{s[i]})
			i++
			continue
		}
		out = append(out, []byte(s[i:i+size]))
		i += size
	}
	return out, nil
}

func resolveNamed(name string) ([]byte, error) {
	// V4 兼容：同时接受 <ctrl+c>/<control+c>/<ctl+c>、<C-c>/<M-x>、<alt+up> 等写法；
	// 统一归一化为本包内部的 s-/c-/a- 前缀形式，再走同一解析逻辑。
	norm, ok := normalizeV4Chord(name)
	if !ok {
		return nil, fmt.Errorf("unknown key token: <%s>", name)
	}
	name = norm
	low := strings.ToLower(name)
	switch low {
	case "enter", "return", "cr":
		return []byte{'\r'}, nil
	case "lf", "newline":
		return []byte{'\n'}, nil
	case "bs", "backspace":
		return []byte{0x7f}, nil
	case "delete":
		return []byte("\x1b[3~"), nil
	case "tab":
		return []byte{'\t'}, nil
	case "esc", "escape":
		return []byte{0x1b}, nil
	case "space":
		return []byte{' '}, nil
	case "nul":
		return []byte{0x00}, nil
	case "up":
		return []byte("\x1b[A"), nil
	case "down":
		return []byte("\x1b[B"), nil
	case "right":
		return []byte("\x1b[C"), nil
	case "left":
		return []byte("\x1b[D"), nil
	case "home":
		return []byte("\x1b[H"), nil
	case "end":
		return []byte("\x1b[F"), nil
	case "insert":
		return []byte("\x1b[2~"), nil
	case "del":
		return []byte("\x1b[3~"), nil
	case "pgup":
		return []byte("\x1b[5~"), nil
	case "pgdn":
		return []byte("\x1b[6~"), nil
	case "app-up":
		return []byte("\x1bOA"), nil
	case "app-down":
		return []byte("\x1bOB"), nil
	case "app-right":
		return []byte("\x1bOC"), nil
	case "app-left":
		return []byte("\x1bOD"), nil
	case "app-home":
		return []byte("\x1bOH"), nil
	case "app-end":
		return []byte("\x1bOF"), nil
	case "s-tab":
		return []byte("\x1b[Z"), nil
	case "f1":
		return []byte("\x1bOP"), nil
	case "f2":
		return []byte("\x1bOQ"), nil
	case "f3":
		return []byte("\x1bOR"), nil
	case "f4":
		return []byte("\x1bOS"), nil
	case "f5":
		return []byte("\x1b[15~"), nil
	case "f6":
		return []byte("\x1b[17~"), nil
	case "f7":
		return []byte("\x1b[18~"), nil
	case "f8":
		return []byte("\x1b[19~"), nil
	case "f9":
		return []byte("\x1b[20~"), nil
	case "f10":
		return []byte("\x1b[21~"), nil
	case "f11":
		return []byte("\x1b[23~"), nil
	case "f12":
		return []byte("\x1b[24~"), nil
	}
	// 修饰键：可叠加 s-/c-/a- 前缀（如 <c-up>、<a-up>、<s-del>、<c-s-up>）。
	if b, ok := resolveModified(name); ok {
		return b, nil
	}
	return nil, fmt.Errorf("unknown key token: <%s>", name)
}

// normalizeV4Chord 把 V4 支持的多种按键写法归一化为 c-/s-/a- 前缀形式。
// 返回 false 表示不是可识别的组合键；普通命名键原样返回 true 交给 resolveNamed。
func normalizeV4Chord(name string) (string, bool) {
	// Emacs 风格缩写 <C-c>/<M-x>（无 '+'，首段是单个修饰字母）。
	if !strings.Contains(name, "+") && len(name) >= 3 && name[1] == '-' {
		rest := name[2:]
		switch strings.ToLower(name[:1]) {
		case "c":
			return "c-" + rest, rest != ""
		case "m", "a":
			return "a-" + rest, rest != ""
		case "s":
			return "s-" + rest, rest != ""
		}
	}
	if strings.Contains(name, "+") {
		parts := strings.Split(name, "+")
		var pre strings.Builder
		var keyParts []string
		for _, raw := range parts {
			p := strings.ToLower(strings.TrimSpace(raw))
			if p == "" {
				continue
			}
			switch p {
			case "ctrl", "control", "ctl":
				pre.WriteString("c-")
			case "shift":
				pre.WriteString("s-")
			case "alt", "meta", "option", "opt":
				pre.WriteString("a-")
			default:
				keyParts = append(keyParts, strings.TrimSpace(raw))
			}
		}
		if pre.Len() > 0 && len(keyParts) > 0 {
			return pre.String() + strings.Join(keyParts, "+"), true
		}
	}
	return name, true
}

func resolveModified(name string) ([]byte, bool) {
	rest := name
	var shift, alt, ctrl bool
	for {
		low := strings.ToLower(rest)
		switch {
		case strings.HasPrefix(low, "s-") && len(rest) > 2:
			shift = true
			rest = rest[2:]
		case strings.HasPrefix(low, "c-") && len(rest) > 2:
			ctrl = true
			rest = rest[2:]
		case strings.HasPrefix(low, "a-") && len(rest) > 2:
			alt = true
			rest = rest[2:]
		default:
			goto done
		}
	}
done:
	if rest == name {
		return nil, false
	}
	low := strings.ToLower(rest)
	// Ctrl 单字符：<c-c>、<c-[>、<c-\>、<c-]>、<c-^>、<c-_>、<c-@>、<c-2> 等。
	if ctrl && !alt && !shift && utf8.RuneCountInString(rest) == 1 {
		r, _ := utf8.DecodeRuneInString(rest)
		switch r {
		case '@', '2':
			return []byte{0x00}, true
		case '[':
			return []byte{0x1b}, true
		case '\\':
			return []byte{0x1c}, true
		case ']':
			return []byte{0x1d}, true
		case '^':
			return []byte{0x1e}, true
		case '_':
			return []byte{0x1f}, true
		case '?':
			return []byte{0x7f}, true
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			up := r
			if up >= 'a' && up <= 'z' {
				up = up - 'a' + 'A'
			}
			return []byte{byte(up & 0x1f)}, true
		}
		if r >= 0x20 && r < 0x7f {
			return []byte{byte(r & 0x1f)}, true
		}
		return nil, false
	}
	// Alt + 可打印字符（且无其他修饰）→ ESC + 字符。
	if alt && !shift && !ctrl {
		if _, ok := modKeyFinal(low); !ok {
			if r, _ := utf8.DecodeRuneInString(rest); r != utf8.RuneError && len(rest) == utf8.RuneLen(r) && r >= 0x20 && r != 0x7f {
				return append([]byte{0x1b}, rest...), true
			}
			return nil, false
		}
	}
	m := 1
	if shift {
		m += 1
	}
	if alt {
		m += 2
	}
	if ctrl {
		m += 4
	}
	// 方向 / Home / End：CSI 1;m X
	switch low {
	case "up", "down", "right", "left", "home", "end":
		final := map[string]byte{"up": 'A', "down": 'B', "right": 'C', "left": 'D', "home": 'H', "end": 'F'}[low]
		if m == 1 {
			return []byte{0x1b, '[', final}, true
		}
		return []byte(fmt.Sprintf("\x1b[1;%d%c", m, final)), true
	}
	// 编辑键：CSI code;m ~
	switch low {
	case "insert", "del", "pgup", "pgdn":
		code := map[string]int{"insert": 2, "del": 3, "pgup": 5, "pgdn": 6}[low]
		if m == 1 {
			return []byte(fmt.Sprintf("\x1b[%d~", code)), true
		}
		return []byte(fmt.Sprintf("\x1b[%d;%d~", code, m)), true
	}
	// F1–F4：CSI 1;m P/Q/R/S
	switch low {
	case "f1", "f2", "f3", "f4":
		final := map[string]byte{"f1": 'P', "f2": 'Q', "f3": 'R', "f4": 'S'}[low]
		if m == 1 {
			return []byte{0x1b, '[', final}, true
		}
		return []byte(fmt.Sprintf("\x1b[1;%d%c", m, final)), true
	}
	// F5–F12：CSI code;m ~
	fcodes := map[string]int{"f5": 15, "f6": 17, "f7": 18, "f8": 19, "f9": 20, "f10": 21, "f11": 23, "f12": 24}
	if code, ok := fcodes[low]; ok {
		if m == 1 {
			return []byte(fmt.Sprintf("\x1b[%d~", code)), true
		}
		return []byte(fmt.Sprintf("\x1b[%d;%d~", code, m)), true
	}
	if low == "tab" {
		if shift && !alt && !ctrl {
			return []byte("\x1b[Z"), true
		}
		if m == 1 {
			return []byte{'\t'}, true
		}
	}
	return nil, false
}

func modKeyFinal(low string) (byte, bool) {
	switch low {
	case "up", "down", "right", "left", "home", "end", "insert", "del", "pgup", "pgdn", "tab",
		"f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
		return 1, true
	}
	return 0, false
}

// Encode 把 token 拼接为一段字节（/expect 用于校验 token 编码长度）。
func Encode(toks [][]byte) []byte {
	n := 0
	for _, t := range toks {
		n += len(t)
	}
	out := make([]byte, 0, n)
	for _, t := range toks {
		out = append(out, t...)
	}
	return out
}
