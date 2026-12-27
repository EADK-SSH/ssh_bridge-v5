package device

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// dslUnescape 处理 DSL 字符串转义：\n \r \t \\ 生效，其余 \x 按字面 x。
func dslUnescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\':
				b.WriteByte('\\')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func dslUnquote(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		return dslUnescape(raw[1 : len(raw)-1]), true
	}
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		return dslUnescape(raw[1 : len(raw)-1]), true
	}
	return dslUnescape(raw), true
}

// splitDSLArgs 拆分首参数（支持引号）与后续 key=val 参数。
func splitDSLSendKeys(rest string) (string, map[string]float64, error) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", nil, fmt.Errorf("missing sequence")
	}
	var seq string
	idx := 0
	if rest[0] == '"' || rest[0] == '\'' {
		q := rest[0]
		j := 1
		for j < len(rest) && rest[j] != q {
			j++
		}
		if j >= len(rest) {
			return "", nil, fmt.Errorf("unterminated quote")
		}
		seq = dslUnescape(rest[1:j])
		idx = j + 1
	} else {
		if sp := strings.IndexAny(rest, " \t"); sp >= 0 {
			seq = rest[:sp]
			idx = sp
		} else {
			seq = rest
			idx = len(rest)
		}
	}
	opts := map[string]float64{"duration": 7.0, "interval": 0.1}
	for _, f := range strings.Fields(rest[idx:]) {
		kv := strings.SplitN(f, "=", 2)
		if len(kv) != 2 {
			return "", nil, fmt.Errorf("invalid option %q", f)
		}
		v, err := strconv.ParseFloat(kv[1], 64)
		if err != nil || v < 0 {
			return "", nil, fmt.Errorf("invalid %s", kv[0])
		}
		if kv[0] == "duration" || kv[0] == "interval" {
			opts[kv[0]] = v
		} else {
			return "", nil, fmt.Errorf("unknown option %q", kv[0])
		}
	}
	return seq, opts, nil
}

func truncateLineBytes(line string, max int) string {
	if len(line) <= max {
		return line
	}
	b := line[:max]
	for len(b) > 0 && !utf8.ValidString(b) {
		b = b[:len(b)-1]
	}
	return b
}

// runDSLScript 执行行式 DSL。
func runDSLScript(env *scriptEnv, body string) Result {
	lines := strings.Split(body, "\n")
	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimRight(raw, "\r")
		line = truncateLineBytes(line, 512)
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		op := trimmed
		rest := ""
		if sp := strings.IndexAny(trimmed, " \t"); sp >= 0 {
			op = trimmed[:sp]
			rest = strings.TrimSpace(trimmed[sp+1:])
		}
		fail := func(format string, args ...any) Result {
			return Result{Cmd: "script", OK: false, Line: lineNo, Output: fmt.Sprintf("line %d: ", lineNo) + fmt.Sprintf(format, args...)}
		}
		switch op {
		case "msleep":
			ms, err := strconv.Atoi(strings.TrimSpace(rest))
			if err != nil {
				return fail("invalid msleep")
			}
			if err := env.sleep(ms); err != nil {
				return fail("%v", err)
			}
		case "relay":
			fields := strings.Fields(rest)
			if len(fields) != 5 || fields[2] != "ch" {
				return fail("usage: relay <name> ch <N> on|off")
			}
			n, err := strconv.Atoi(fields[3])
			if err != nil {
				return fail("invalid relay channel")
			}
			if err := env.relayOp(fields[1], n, fields[4]); err != nil {
				return fail("%v", err)
			}
		case "write":
			if rest == "" {
				return fail("write requires text")
			}
			text, ok := dslUnquote(rest)
			if !ok {
				return fail("write requires text")
			}
			if err := env.writeRaw(text); err != nil {
				return fail("%v", err)
			}
		case "send":
			if rest == "" {
				return fail("send requires token")
			}
			tok, _ := dslUnquote(rest)
			if tok == "" {
				return fail("send requires token")
			}
			if err := env.sendSingle(tok); err != nil {
				return fail("%v", err)
			}
		case "keys":
			if rest == "" {
				return fail("keys requires sequence")
			}
			seq, _ := dslUnquote(rest)
			if err := env.sendKeysSeq(seq); err != nil {
				return fail("%v", err)
			}
		case "send_keys":
			seq, opts, err := splitDSLSendKeys(rest)
			if err != nil {
				return fail("%v", err)
			}
			if _, err := env.sendKeysLoop(seq, opts["duration"], opts["interval"]); err != nil {
				return fail("%v", err)
			}
		case "login":
			if rest != "" {
				return fail("login takes no arguments")
			}
			if err := env.login(); err != nil {
				return fail("%v", err)
			}
		case "action":
			id, _ := dslUnquote(rest)
			if id == "" {
				return fail("action requires id")
			}
			if err := env.runAction(id); err != nil {
				return fail("%v", err)
			}
		default:
			return fail("unknown op (relay/msleep/write/send/keys/send_keys/login/action)")
		}
	}
	return Result{Cmd: "script", OK: true}
}
