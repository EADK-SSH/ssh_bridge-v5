package device

import (
	"fmt"
	"strconv"
	"strings"
)

type luaTok struct {
	kind string // name, number, string, eof, or operator/keyword literal
	text string
	line int
	num  float64
	str  string
}

var luaKeywords = map[string]bool{
	"and": true, "break": true, "do": true, "else": true, "elseif": true, "end": true,
	"false": true, "for": true, "function": true, "if": true, "in": true, "local": true,
	"nil": true, "not": true, "or": true, "repeat": true, "return": true, "then": true,
	"true": true, "until": true, "while": true,
}

type luaLexer struct {
	src   string
	pos   int
	line  int
	toks  []luaTok
	start bool
}

func lexLua(src string) ([]luaTok, error) {
	l := &luaLexer{src: src, line: 1, start: true}
	if err := l.run(); err != nil {
		return nil, err
	}
	return l.toks, nil
}

func (l *luaLexer) add(kind, text string, line int) {
	l.toks = append(l.toks, luaTok{kind: kind, text: text, line: line})
}

func (l *luaLexer) run() error {
	// 跳过 UTF-8 BOM 与首行 shebang (#!lua)
	if strings.HasPrefix(l.src, "\xef\xbb\xbf") {
		l.pos += 3
	}
	if strings.HasPrefix(l.src, "#!") {
		for l.pos < len(l.src) && l.src[l.pos] != '\n' {
			l.pos++
		}
	}
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '\n' {
			l.line++
			l.pos++
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v' {
			l.pos++
			continue
		}
		// 注释
		if c == '-' && l.pos+1 < len(l.src) && l.src[l.pos+1] == '-' {
			l.pos += 2
			if strings.HasPrefix(l.src[l.pos:], "[") {
				if _, ok := l.longBracket(); ok {
					continue
				}
			}
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
			continue
		}
		ln := l.line
		// long string
		if c == '[' {
			if eq, ok := l.longBracket(); ok {
				content, err := l.readLongString(eq)
				if err != nil {
					return fmt.Errorf("line %d: %v", ln, err)
				}
				l.toks = append(l.toks, luaTok{kind: "string", text: content, line: ln, str: content})
				continue
			}
		}
		if c == '"' || c == '\'' {
			s, err := l.readQuoted(c)
			if err != nil {
				return fmt.Errorf("line %d: %v", ln, err)
			}
			l.toks = append(l.toks, luaTok{kind: "string", text: s, line: ln, str: s})
			continue
		}
		if c >= '0' && c <= '9' || (c == '.' && l.pos+1 < len(l.src) && l.src[l.pos+1] >= '0' && l.src[l.pos+1] <= '9') {
			num, raw, err := l.readNumber()
			if err != nil {
				return fmt.Errorf("line %d: %v", ln, err)
			}
			l.toks = append(l.toks, luaTok{kind: "number", text: raw, line: ln, num: num})
			continue
		}
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			j := l.pos + 1
			for j < len(l.src) && (l.src[j] == '_' || l.src[j] >= 'a' && l.src[j] <= 'z' || l.src[j] >= 'A' && l.src[j] <= 'Z' || l.src[j] >= '0' && l.src[j] <= '9') {
				j++
			}
			word := l.src[l.pos:j]
			l.pos = j
			if luaKeywords[word] {
				l.toks = append(l.toks, luaTok{kind: word, text: word, line: ln})
			} else {
				l.toks = append(l.toks, luaTok{kind: "name", text: word, line: ln})
			}
			continue
		}
		// 运算符（最长匹配）
		ops3 := []string{"...", "//="}
		ops2 := []string{"==", "~=", "<=", ">=", "..", "::", "//", "<<", ">>"}
		matched := ""
		for _, op := range ops3 {
			if strings.HasPrefix(l.src[l.pos:], op) {
				matched = op
				break
			}
		}
		if matched == "" {
			for _, op := range ops2 {
				if strings.HasPrefix(l.src[l.pos:], op) {
					matched = op
					break
				}
			}
		}
		if matched != "" {
			l.pos += len(matched)
			l.toks = append(l.toks, luaTok{kind: matched, text: matched, line: ln})
			continue
		}
		if strings.ContainsRune("+-*/%^#<>=(){}[],;:.", rune(c)) {
			l.pos++
			l.toks = append(l.toks, luaTok{kind: string(c), text: string(c), line: ln})
			continue
		}
		return fmt.Errorf("line %d: unexpected character %q", ln, c)
	}
	l.toks = append(l.toks, luaTok{kind: "eof", line: l.line})
	return nil
}

// longBracket 在 l.pos 指向 '[' 时检查 [=*[，成功则跳过开括号返回 true。
func (l *luaLexer) longBracket() (int, bool) {
	if l.pos >= len(l.src) || l.src[l.pos] != '[' {
		return 0, false
	}
	j := l.pos + 1
	eq := 0
	for j < len(l.src) && l.src[j] == '=' {
		eq++
		j++
	}
	if j < len(l.src) && l.src[j] == '[' {
		l.pos = j + 1
		return eq, true
	}
	return 0, false
}

func (l *luaLexer) readLongString(eq int) (string, error) {
	closer := "]" + strings.Repeat("=", eq) + "]"
	idx := strings.Index(l.src[l.pos:], closer)
	if idx < 0 {
		return "", fmt.Errorf("unterminated long string")
	}
	content := l.src[l.pos : l.pos+idx]
	l.pos += idx + len(closer)
	l.line += strings.Count(content, "\n")
	return content, nil
}

func (l *luaLexer) readQuoted(q byte) (string, error) {
	l.pos++ // skip quote
	var b strings.Builder
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		l.pos++
		if c == q {
			return b.String(), nil
		}
		if c == '\n' {
			l.line++
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if l.pos >= len(l.src) {
			break
		}
		e := l.src[l.pos]
		l.pos++
		switch e {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case '\'':
			b.WriteByte('\'')
		case '\n':
			l.line++
			b.WriteByte('\n')
		case 'x':
			if l.pos+1 < len(l.src) {
				if v, err := strconv.ParseUint(l.src[l.pos:l.pos+2], 16, 8); err == nil {
					b.WriteByte(byte(v))
					l.pos += 2
					continue
				}
			}
			b.WriteByte('x')
		case 'z':
			for l.pos < len(l.src) && (l.src[l.pos] == ' ' || l.src[l.pos] == '\t' || l.src[l.pos] == '\n' || l.src[l.pos] == '\r') {
				if l.src[l.pos] == '\n' {
					l.line++
				}
				l.pos++
			}
		default:
			if e >= '0' && e <= '9' {
				v := int(e - '0')
				for n := 0; n < 2 && l.pos < len(l.src) && l.src[l.pos] >= '0' && l.src[l.pos] <= '9'; n++ {
					v = v*10 + int(l.src[l.pos]-'0')
					l.pos++
				}
				b.WriteByte(byte(v))
			} else {
				b.WriteByte(e)
			}
		}
	}
	return "", fmt.Errorf("unterminated string")
}

func (l *luaLexer) readNumber() (float64, string, error) {
	j := l.pos
	if strings.HasPrefix(l.src[j:], "0x") || strings.HasPrefix(l.src[j:], "0X") {
		j += 2
		for j < len(l.src) && (l.src[j] >= '0' && l.src[j] <= '9' || l.src[j] >= 'a' && l.src[j] <= 'f' || l.src[j] >= 'A' && l.src[j] <= 'F' || l.src[j] == '.') {
			j++
		}
		raw := l.src[l.pos:j]
		l.pos = j
		s := strings.TrimPrefix(strings.TrimPrefix(raw, "0x"), "0X")
		if strings.Contains(s, ".") {
			return 0, raw, fmt.Errorf("bad hex number %q", raw)
		}
		v, err := strconv.ParseUint(s, 16, 64)
		if err != nil {
			return 0, raw, fmt.Errorf("bad number %q", raw)
		}
		return float64(v), raw, nil
	}
	for j < len(l.src) && l.src[j] >= '0' && l.src[j] <= '9' {
		j++
	}
	if j < len(l.src) && l.src[j] == '.' && !(j+1 < len(l.src) && l.src[j+1] == '.') {
		j++
		for j < len(l.src) && l.src[j] >= '0' && l.src[j] <= '9' {
			j++
		}
	}
	if j < len(l.src) && (l.src[j] == 'e' || l.src[j] == 'E') {
		j++
		if j < len(l.src) && (l.src[j] == '+' || l.src[j] == '-') {
			j++
		}
		for j < len(l.src) && l.src[j] >= '0' && l.src[j] <= '9' {
			j++
		}
	}
	raw := l.src[l.pos:j]
	l.pos = j
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, raw, fmt.Errorf("bad number %q", raw)
	}
	return v, raw, nil
}
