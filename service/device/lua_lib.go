package device

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func luaGF(fn func(*luaState, []any) ([]any, error)) *luaGoFunc {
	return &luaGoFunc{fn: fn}
}

func argAt(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return nil
}

func argStr(args []any, i int) (string, error) {
	v := argAt(args, i)
	if s, ok := v.(string); ok {
		return s, nil
	}
	return "", fmt.Errorf("bad argument #%d (string expected, got %s)", i+1, luaTypeName(v))
}

func argNum(args []any, i int) (float64, error) {
	v := argAt(args, i)
	if n, ok := v.(float64); ok {
		return n, nil
	}
	return 0, fmt.Errorf("bad argument #%d (number expected, got %s)", i+1, luaTypeName(v))
}

func installLuaLibs(st *luaState) {
	g := st.globals
	g.set("print", luaGF(func(st *luaState, args []any) ([]any, error) {
		parts := make([]string, 0, len(args))
		for _, a := range args {
			parts = append(parts, luaToString(a))
		}
		st.env.printf("%s\n", strings.Join(parts, "\t"))
		return nil, nil
	}))
	g.set("msleep", luaGF(func(st *luaState, args []any) ([]any, error) {
		n, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		ms := int(n)
		if ms < 0 {
			ms = 0
		}
		if ms > 120000 {
			ms = 120000
		}
		if err := st.env.sleep(ms); err != nil {
			return nil, err
		}
		return nil, nil
	}))
	g.set("relay", luaGF(func(st *luaState, args []any) ([]any, error) {
		name, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		chn, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		mode, err := argStr(args, 2)
		if err != nil {
			return nil, err
		}
		if err := st.env.relayOp(name, int(chn), mode); err != nil {
			return nil, err
		}
		return nil, nil
	}))
	g.set("action", luaGF(func(st *luaState, args []any) ([]any, error) {
		id, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		if err := st.env.runAction(id); err != nil {
			return nil, err
		}
		return nil, nil
	}))
	g.set("tostring", luaGF(func(st *luaState, args []any) ([]any, error) {
		return []any{luaToString(argAt(args, 0))}, nil
	}))
	g.set("tonumber", luaGF(func(st *luaState, args []any) ([]any, error) {
		v := argAt(args, 0)
		base := 10
		if len(args) > 1 {
			if bn, err := argNum(args, 1); err == nil {
				base = int(bn)
			}
		}
		switch x := v.(type) {
		case float64:
			return []any{x}, nil
		case string:
			s := strings.TrimSpace(x)
			var f float64
			var err error
			if base != 10 {
				i, e := strconv.ParseInt(s, base, 64)
				f, err = float64(i), e
			} else {
				f, err = strconv.ParseFloat(s, 64)
			}
			if err == nil {
				return []any{f}, nil
			}
			return []any{nil}, nil
		}
		return []any{nil}, nil
	}))
	g.set("type", luaGF(func(st *luaState, args []any) ([]any, error) {
		return []any{luaTypeName(argAt(args, 0))}, nil
	}))
	g.set("error", luaGF(func(st *luaState, args []any) ([]any, error) {
		return nil, lerr(st.curLine, "%s", luaToString(argAt(args, 0)))
	}))
	g.set("assert", luaGF(func(st *luaState, args []any) ([]any, error) {
		if luaTruthy(argAt(args, 0)) {
			return args, nil
		}
		if len(args) > 1 {
			return nil, lerr(st.curLine, "%s", luaToString(args[1]))
		}
		return nil, lerr(st.curLine, "assertion failed!")
	}))
	g.set("pcall", luaGF(func(st *luaState, args []any) ([]any, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("bad argument #1 to 'pcall' (value expected)")
		}
		rets, err := st.call(args[0], args[1:], st.curLine)
		if err != nil {
			msg := err.Error()
			if le, ok := err.(*luaError); ok {
				msg = le.Msg
			}
			return []any{false, msg}, nil
		}
		return append([]any{true}, rets...), nil
	}))
	g.set("pairs", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			if argAt(args, 0) == nil {
				return nil, fmt.Errorf("bad argument #1 to 'pairs' (table expected, got nil)")
			}
			return nil, fmt.Errorf("bad argument #1 to 'pairs' (table expected)")
		}
		keys := t.keys()
		i := 0
		iter := luaGF(func(st *luaState, _ []any) ([]any, error) {
			for i < len(keys) {
				k := keys[i]
				i++
				if v := t.get(k); v != nil {
					return []any{k, v}, nil
				}
			}
			return []any{nil}, nil
		})
		// 每次调用 pairs 得到独立迭代状态
		return []any{iter, t, nil}, nil
	}))
	g.set("ipairs", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'ipairs' (table expected)")
		}
		iter := luaGF(func(st *luaState, a []any) ([]any, error) {
			idx := 0
			if n, ok := luaAsInt(argAt(a, 1)); ok {
				idx = n
			}
			next := float64(idx + 1)
			v := t.get(next)
			if v == nil {
				return []any{nil}, nil
			}
			return []any{next, v}, nil
		})
		return []any{iter, t, float64(0)}, nil
	}))
	g.set("next", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'next' (table expected)")
		}
		keys := t.keys()
		cur := argAt(args, 1)
		start := 0
		if cur != nil {
			for i, k := range keys {
				if luaEqual(k, cur) {
					start = i + 1
					break
				}
			}
		}
		for ; start < len(keys); start++ {
			k := keys[start]
			if v := t.get(k); v != nil {
				return []any{k, v}, nil
			}
		}
		return []any{nil}, nil
	}))
	installStringLib(st)
	installTableLib(st)
	installMathLib(st)
	installUTF8Lib(st)
	installChannelLib(st)
}

func installStringLib(st *luaState) {
	lib := newLuaTable()
	lib.set("len", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{float64(len(s))}, nil
	}))
	lib.set("upper", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{strings.ToUpper(s)}, nil
	}))
	lib.set("lower", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{strings.ToLower(s)}, nil
	}))
	lib.set("reverse", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		b := []byte(s)
		for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
			b[i], b[j] = b[j], b[i]
		}
		return []any{string(b)}, nil
	}))
	lib.set("rep", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		n, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		sep := ""
		if len(args) > 2 {
			sep, _ = argStr(args, 2)
		}
		if int(n) <= 0 {
			return []any{""}, nil
		}
		if int(n)*len(s) > 1<<20 {
			return nil, fmt.Errorf("resulting string too large")
		}
		parts := make([]string, int(n))
		for i := range parts {
			parts[i] = s
		}
		return []any{strings.Join(parts, sep)}, nil
	}))
	lib.set("sub", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		i, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		start := int(i)
		end := len(s)
		if len(args) > 2 && args[2] != nil {
			e, err := argNum(args, 2)
			if err != nil {
				return nil, err
			}
			end = int(e)
		}
		if start < 0 {
			start = len(s) + start + 1
		}
		if end < 0 {
			end = len(s) + end + 1
		}
		if start < 1 {
			start = 1
		}
		if end > len(s) {
			end = len(s)
		}
		if start > end {
			return []any{""}, nil
		}
		return []any{s[start-1 : end]}, nil
	}))
	lib.set("byte", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		i := 1
		if len(args) > 1 {
			n, err := argNum(args, 1)
			if err != nil {
				return nil, err
			}
			i = int(n)
		}
		if i < 0 {
			i = len(s) + i + 1
		}
		if i < 1 {
			i = 1
		}
		j := i
		if len(args) > 2 && args[2] != nil {
			n, err := argNum(args, 2)
			if err != nil {
				return nil, err
			}
			j = int(n)
			if j < 0 {
				j = len(s) + j + 1
			}
		}
		if i > len(s) || j < i {
			return nil, nil
		}
		if j > len(s) {
			j = len(s)
		}
		var out []any
		for k := i; k <= j; k++ {
			out = append(out, float64(s[k-1]))
		}
		return out, nil
	}))
	lib.set("char", luaGF(func(st *luaState, args []any) ([]any, error) {
		b := make([]byte, 0, len(args))
		for i := range args {
			n, err := argNum(args, i)
			if err != nil {
				return nil, err
			}
			b = append(b, byte(int(n)))
		}
		return []any{string(b)}, nil
	}))
	lib.set("format", luaGF(luaStringFormat))
	lib.set("find", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		pat, err := argStr(args, 1)
		if err != nil {
			return nil, err
		}
		init := 1
		if len(args) > 2 && args[2] != nil {
			n, err := argNum(args, 2)
			if err != nil {
				return nil, err
			}
			init = int(n)
		}
		if init < 0 {
			init = len(s) + init + 1
		}
		if init < 1 {
			init = 1
		}
		if init > len(s)+1 {
			return []any{nil}, nil
		}
		idx := strings.Index(s[init-1:], pat)
		if idx < 0 {
			return []any{nil}, nil
		}
		return []any{float64(init + idx), float64(init + idx + len(pat) - 1)}, nil
	}))
	lib.set("gsub", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		pat, err := argStr(args, 1)
		if err != nil {
			return nil, err
		}
		repl, _ := argStr(args, 2)
		if pat == "" {
			return []any{s, float64(0)}, nil
		}
		n := strings.Count(s, pat)
		return []any{strings.ReplaceAll(s, pat, repl), float64(n)}, nil
	}))
	st.globals.set("string", lib)
}

func luaStringFormat(st *luaState, args []any) ([]any, error) {
	format, err := argStr(args, 0)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	ai := 1
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			b.WriteByte(format[i])
			continue
		}
		if i+1 < len(format) && format[i+1] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		j := i + 1
		for j < len(format) && strings.ContainsRune("-+ #0.123456789", rune(format[j])) {
			j++
		}
		if j >= len(format) {
			b.WriteString(format[i:])
			break
		}
		verb := format[j]
		spec := format[i : j+1]
		arg := argAt(args, ai)
		ai++
		switch verb {
		case 's':
			b.WriteString(fmt.Sprintf(spec, luaToString(arg)))
		case 'd', 'i', 'u':
			n, _ := luaAsNumber(arg, st.curLine)
			if n == 0 {
				n = 0
			}
			b.WriteString(fmt.Sprintf(strings.Replace(spec, "u", "d", 1), int64(n)))
		case 'x', 'X', 'o':
			n, _ := luaAsNumber(arg, st.curLine)
			b.WriteString(fmt.Sprintf(spec, int64(n)))
		case 'f', 'g', 'e', 'E':
			n, _ := luaAsNumber(arg, st.curLine)
			b.WriteString(fmt.Sprintf(spec, n))
		case 'q':
			b.WriteString(strconv.Quote(luaToString(arg)))
		case 'c':
			n, _ := luaAsNumber(arg, st.curLine)
			b.WriteByte(byte(int(n)))
		default:
			b.WriteString(spec)
		}
		i = j
	}
	return []any{b.String()}, nil
}

func installTableLib(st *luaState) {
	lib := newLuaTable()
	lib.set("insert", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'insert' (table expected)")
		}
		if len(args) == 2 {
			t.set(float64(t.length()+1), args[1])
			return nil, nil
		}
		pos, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		p := int(pos)
		val := argAt(args, 2)
		if p < 1 {
			p = 1
		}
		n := t.length()
		if p > n+1 {
			p = n + 1
		}
		for i := n; i >= p; i-- {
			t.set(float64(i+1), t.get(float64(i)))
		}
		t.set(float64(p), val)
		return nil, nil
	}))
	lib.set("remove", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'remove' (table expected)")
		}
		n := t.length()
		p := n
		if len(args) > 1 && args[1] != nil {
			v, err := argNum(args, 1)
			if err != nil {
				return nil, err
			}
			p = int(v)
		}
		if p < 1 || p > n {
			return []any{nil}, nil
		}
		old := t.get(float64(p))
		for i := p; i < n; i++ {
			t.set(float64(i), t.get(float64(i+1)))
		}
		t.set(float64(n), nil)
		return []any{old}, nil
	}))
	lib.set("concat", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'concat' (table expected)")
		}
		sep := ""
		if len(args) > 1 && args[1] != nil {
			sep, _ = argStr(args, 1)
		}
		i := 1
		j := t.length()
		if len(args) > 2 && args[2] != nil {
			n, _ := argNum(args, 2)
			i = int(n)
		}
		if len(args) > 3 && args[3] != nil {
			n, _ := argNum(args, 3)
			j = int(n)
		}
		var parts []string
		for k := i; k <= j; k++ {
			v := t.get(float64(k))
			if _, ok := v.(string); !ok {
				if _, ok2 := v.(float64); !ok2 {
					return nil, fmt.Errorf("invalid value (at index %d) in table for 'concat'", k)
				}
			}
			parts = append(parts, luaToString(v))
		}
		return []any{strings.Join(parts, sep)}, nil
	}))
	lib.set("sort", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'sort' (table expected)")
		}
		n := t.length()
		vals := make([]any, n)
		for i := 0; i < n; i++ {
			vals[i] = t.get(float64(i + 1))
		}
		var sortErr error
		cmp := argAt(args, 1)
		sort.SliceStable(vals, func(i, j int) bool {
			if sortErr != nil {
				return false
			}
			if cmp != nil {
				rets, err := st.call(cmp, []any{vals[i], vals[j]}, st.curLine)
				if err != nil {
					sortErr = err
					return false
				}
				return len(rets) > 0 && luaTruthy(rets[0])
			}
			a, b := vals[i], vals[j]
			if sa, ok := a.(string); ok {
				if sb, ok2 := b.(string); ok2 {
					return sa < sb
				}
			}
			na, e1 := luaAsNumber(a, st.curLine)
			nb, e2 := luaAsNumber(b, st.curLine)
			if e1 != nil || e2 != nil {
				sortErr = fmt.Errorf("invalid order function for sorting")
				return false
			}
			return na < nb
		})
		if sortErr != nil {
			return nil, sortErr
		}
		for i, v := range vals {
			t.set(float64(i+1), v)
		}
		return nil, nil
	}))
	lib.set("unpack", luaGF(func(st *luaState, args []any) ([]any, error) {
		t, ok := argAt(args, 0).(*luaTable)
		if !ok {
			return nil, fmt.Errorf("bad argument #1 to 'unpack' (table expected)")
		}
		i := 1
		j := t.length()
		if len(args) > 1 && args[1] != nil {
			n, _ := argNum(args, 1)
			i = int(n)
		}
		if len(args) > 2 && args[2] != nil {
			n, _ := argNum(args, 2)
			j = int(n)
		}
		var out []any
		for k := i; k <= j; k++ {
			out = append(out, t.get(float64(k)))
		}
		return out, nil
	}))
	st.globals.set("table", lib)
}

func installMathLib(st *luaState) {
	lib := newLuaTable()
	lib.set("floor", luaGF(func(st *luaState, args []any) ([]any, error) {
		n, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{math.Floor(n)}, nil
	}))
	lib.set("ceil", luaGF(func(st *luaState, args []any) ([]any, error) {
		n, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{math.Ceil(n)}, nil
	}))
	lib.set("abs", luaGF(func(st *luaState, args []any) ([]any, error) {
		n, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{math.Abs(n)}, nil
	}))
	lib.set("sqrt", luaGF(func(st *luaState, args []any) ([]any, error) {
		n, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		return []any{math.Sqrt(n)}, nil
	}))
	lib.set("fmod", luaGF(func(st *luaState, args []any) ([]any, error) {
		a, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		b, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		return []any{math.Mod(a, b)}, nil
	}))
	lib.set("max", luaGF(func(st *luaState, args []any) ([]any, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("bad argument #1 to 'max' (number expected)")
		}
		mx, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		for i := 1; i < len(args); i++ {
			n, err := argNum(args, i)
			if err != nil {
				return nil, err
			}
			if n > mx {
				mx = n
			}
		}
		return []any{mx}, nil
	}))
	lib.set("min", luaGF(func(st *luaState, args []any) ([]any, error) {
		if len(args) == 0 {
			return nil, fmt.Errorf("bad argument #1 to 'min' (number expected)")
		}
		mn, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		for i := 1; i < len(args); i++ {
			n, err := argNum(args, i)
			if err != nil {
				return nil, err
			}
			if n < mn {
				mn = n
			}
		}
		return []any{mn}, nil
	}))
	lib.set("random", luaGF(func(st *luaState, args []any) ([]any, error) {
		if len(args) == 0 {
			return []any{rand.Float64()}, nil
		}
		n, err := argNum(args, 0)
		if err != nil {
			return nil, err
		}
		if len(args) == 1 {
			if int(n) < 1 {
				return nil, fmt.Errorf("bad argument #1 to 'random' (interval is empty)")
			}
			return []any{float64(1 + rand.Intn(int(n)))}, nil
		}
		m, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		if m < n {
			return nil, fmt.Errorf("bad argument #2 to 'random' (interval is empty)")
		}
		return []any{float64(int(n) + rand.Intn(int(m-n)+1))}, nil
	}))
	lib.set("pi", math.Pi)
	lib.set("huge", math.Inf(1))
	st.globals.set("math", lib)
}

func installUTF8Lib(st *luaState) {
	lib := newLuaTable()
	lib.set("len", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		if !utf8.ValidString(s) {
			return []any{nil, float64(1)}, nil
		}
		return []any{float64(utf8.RuneCountInString(s))}, nil
	}))
	lib.set("char", luaGF(func(st *luaState, args []any) ([]any, error) {
		var b strings.Builder
		for i := range args {
			n, err := argNum(args, i)
			if err != nil {
				return nil, err
			}
			b.WriteRune(rune(int(n)))
		}
		return []any{b.String()}, nil
	}))
	lib.set("codepoint", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		i := 1
		j := 1
		if len(args) > 1 && args[1] != nil {
			n, _ := argNum(args, 1)
			i = int(n)
		}
		if len(args) > 2 && args[2] != nil {
			n, _ := argNum(args, 2)
			j = int(n)
		}
		runes := []rune(s)
		if i < 0 {
			i = len(runes) + i + 1
		}
		if j < 0 {
			j = len(runes) + j + 1
		}
		var out []any
		for k := i; k <= j && k >= 1 && k <= len(runes); k++ {
			out = append(out, float64(runes[k-1]))
		}
		return out, nil
	}))
	lib.set("offset", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		n, err := argNum(args, 1)
		if err != nil {
			return nil, err
		}
		idx := int(n)
		if idx < 0 {
			idx = len(s) + idx + 1
		}
		if idx < 1 {
			idx = 1
		}
		if idx > len(s)+1 {
			return []any{nil}, nil
		}
		// 找到第 idx 字节处所在字符边界（简化按字节偏移）
		return []any{float64(idx)}, nil
	}))
	st.globals.set("utf8", lib)
}

func installChannelLib(st *luaState) {
	ch := newLuaTable()
	ch.set("mark", luaGF(func(st *luaState, args []any) ([]any, error) {
		m := st.env.mark()
		// V4 兼容：channel.mark() 返回当前日志字节游标（number）。
		return []any{float64(m.Seen)}, nil
	}))
	parseMark := func(args []any) (scriptMark, error) {
		// 兼容两种形态：V4 数字游标；以及旧 V5 的 {epoch,seen} 表（保持向后兼容）。
		switch v := argAt(args, 0).(type) {
		case float64:
			m := st.env.mark()
			if v < 0 {
				v = 0
			}
			m.Seen = uint64(v)
			return m, nil
		case *luaTable:
			var m scriptMark
			if e, ok := v.get("epoch").(float64); ok {
				m.Epoch = uint32(e)
			}
			if s, ok := v.get("seen").(float64); ok {
				m.Seen = uint64(s)
			}
			return m, nil
		}
		return scriptMark{}, fmt.Errorf("bad argument #1 (mark number expected)")
	}
	ch.set("read_since", luaGF(func(st *luaState, args []any) ([]any, error) {
		m, err := parseMark(args)
		if err != nil {
			return nil, err
		}
		return []any{st.env.readSince(m)}, nil
	}))
	ch.set("write", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		if err := st.env.writeRaw(s); err != nil {
			return nil, err
		}
		return []any{true}, nil
	}))
	ch.set("send", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		if err := st.env.sendSingle(s); err != nil {
			return nil, err
		}
		return []any{true}, nil
	}))
	ch.set("keys", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		if err := st.env.sendKeysSeq(s); err != nil {
			return nil, err
		}
		return []any{true}, nil
	}))
	ch.set("send_keys", luaGF(func(st *luaState, args []any) ([]any, error) {
		s, err := argStr(args, 0)
		if err != nil {
			return nil, err
		}
		dur := 7.0
		iv := 0.1
		if len(args) > 1 && args[1] != nil {
			n, err := argNum(args, 1)
			if err != nil {
				return nil, err
			}
			dur = n
		}
		if len(args) > 2 && args[2] != nil {
			n, err := argNum(args, 2)
			if err != nil {
				return nil, err
			}
			iv = n
		}
		n, err := st.env.sendKeysLoop(s, dur, iv)
		if err != nil {
			return nil, err
		}
		return []any{float64(n)}, nil
	}))
	ch.set("wait_mark", luaGF(func(st *luaState, args []any) ([]any, error) {
		m, err := parseMark(args)
		if err != nil {
			return nil, err
		}
		needle, err := argStr(args, 1)
		if err != nil {
			return nil, err
		}
		timeout := 5.0
		if len(args) > 2 && args[2] != nil {
			n, err := argNum(args, 2)
			if err != nil {
				return nil, err
			}
			timeout = n
		}
		acc, ok, err := st.env.waitMark(m, needle, timeout)
		if err != nil {
			return nil, err
		}
		if !ok {
			return []any{nil, "timeout"}, nil
		}
		return []any{acc}, nil
	}))
	ch.set("wait_idle", luaGF(func(st *luaState, args []any) ([]any, error) {
		m, err := parseMark(args)
		if err != nil {
			return nil, err
		}
		idleMs := 200
		if len(args) > 1 && args[1] != nil {
			n, err := argNum(args, 1)
			if err != nil {
				return nil, err
			}
			idleMs = int(n)
		}
		timeout := 5.0
		if len(args) > 2 && args[2] != nil {
			n, err := argNum(args, 2)
			if err != nil {
				return nil, err
			}
			timeout = n
		}
		acc, ok, err := st.env.waitIdle(m, idleMs, timeout)
		if err != nil {
			return nil, err
		}
		if !ok {
			return []any{nil, "timeout"}, nil
		}
		return []any{acc}, nil
	}))
	ch.set("clear_log", luaGF(func(st *luaState, args []any) ([]any, error) {
		return []any{float64(st.env.clearLog())}, nil
	}))
	ch.set("login", luaGF(func(st *luaState, args []any) ([]any, error) {
		if err := st.env.login(); err != nil {
			return nil, err
		}
		return []any{true}, nil
	}))
	st.globals.set("channel", ch)
}

// luaRunResult 执行并返回 Result（ok/line/error）。
func runLuaScript(env *scriptEnv, body string) Result {
	blk, err := parseLua(body)
	if err != nil {
		line := 0
		if le, ok := err.(*luaError); ok {
			line = le.Line
		} else {
			line = luaLineFromString(err.Error())
		}
		return Result{Cmd: "lua", OK: false, Line: line, Output: err.Error()}
	}
	st := newLuaState(env)
	sc := &luaScope{parent: st.root, vars: map[string]any{}}
	_, err = st.execBlock(sc, blk)
	if err != nil {
		line := 0
		if le, ok := err.(*luaError); ok {
			line = le.Line
			return Result{Cmd: "lua", OK: false, Line: line, Output: le.Error()}
		}
		line = luaLineFromString(err.Error())
		return Result{Cmd: "lua", OK: false, Line: line, Output: err.Error()}
	}
	return Result{Cmd: "lua", OK: true, Line: 0}
}

func luaLineFromString(s string) int {
	if strings.HasPrefix(s, "line ") {
		rest := strings.TrimPrefix(s, "line ")
		if i := strings.IndexAny(rest, ": "); i > 0 {
			if n, err := strconv.Atoi(rest[:i]); err == nil {
				return n
			}
		}
	}
	return 0
}
