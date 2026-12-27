package device

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

type luaError struct {
	Line int
	Msg  string
}

func (e *luaError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("line %d: %s", e.Line, e.Msg)
	}
	return e.Msg
}

func lerr(line int, format string, args ...any) *luaError {
	return &luaError{Line: line, Msg: fmt.Sprintf(format, args...)}
}

// ---- values ----

type luaGoFunc struct {
	fn func(*luaState, []any) ([]any, error)
}

type luaFunc struct {
	params  []string
	body    *luaBlock
	closure *luaScope
	line    int
}

type luaTable struct {
	arr  []any
	hash map[any]any
}

func newLuaTable() *luaTable { return &luaTable{hash: map[any]any{}} }

func luaNormKey(k any) any {
	if f, ok := k.(float64); ok {
		if math.IsNaN(f) {
			return nil
		}
		if f == math.Trunc(f) && !math.IsInf(f, 0) {
			return f
		}
		return f
	}
	switch k.(type) {
	case string, bool:
		return k
	}
	return fmt.Sprintf("%v", k)
}

func luaAsInt(k any) (int, bool) {
	if f, ok := k.(float64); ok && f == math.Trunc(f) && !math.IsInf(f, 0) {
		return int(f), true
	}
	return 0, false
}

func (t *luaTable) get(k any) any {
	if t == nil {
		return nil
	}
	if i, ok := luaAsInt(k); ok {
		if i >= 1 && i <= len(t.arr) {
			return t.arr[i-1]
		}
		return nil
	}
	if k == nil {
		return nil
	}
	return t.hash[luaNormKey(k)]
}

func (t *luaTable) set(k, v any) {
	if t == nil || k == nil {
		return
	}
	if i, ok := luaAsInt(k); ok && i >= 1 {
		if i <= len(t.arr) {
			t.arr[i-1] = v
			if i == len(t.arr) {
				for len(t.arr) > 0 && t.arr[len(t.arr)-1] == nil {
					t.arr = t.arr[:len(t.arr)-1]
				}
			}
			return
		}
		if i == len(t.arr)+1 && v != nil {
			t.arr = append(t.arr, v)
			// 吸收后续已存在于 hash 的连续整数键
			for {
				next := float64(len(t.arr) + 1)
				if hv, ok := t.hash[next]; ok {
					t.arr = append(t.arr, hv)
					delete(t.hash, next)
					continue
				}
				break
			}
			return
		}
	}
	if v == nil {
		delete(t.hash, luaNormKey(k))
		return
	}
	t.hash[luaNormKey(k)] = v
}

func (t *luaTable) length() int {
	n := 0
	for {
		if v := t.get(float64(n + 1)); v != nil {
			n++
		} else {
			break
		}
	}
	return n
}

func (t *luaTable) keys() []any {
	var out []any
	for i, v := range t.arr {
		if v != nil {
			out = append(out, float64(i+1))
		}
	}
	var hk []any
	for k := range t.hash {
		hk = append(hk, k)
	}
	sort.Slice(hk, func(i, j int) bool {
		return fmt.Sprint(hk[i]) < fmt.Sprint(hk[j])
	})
	out = append(out, hk...)
	return out
}

func luaTruthy(v any) bool {
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return true
}

func luaToString(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && !math.IsInf(x, 0) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', 14, 64)
	case *luaTable:
		return fmt.Sprintf("table: %p", x)
	case *luaGoFunc, *luaFunc:
		return fmt.Sprintf("function: %p", x)
	default:
		return fmt.Sprint(x)
	}
}

func luaAsNumber(v any, line int) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return f, nil
		}
	}
	return 0, lerr(line, "attempt to perform arithmetic on a %s value", luaTypeName(v))
}

func luaTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "nil"
	case bool:
		return "boolean"
	case float64:
		return "number"
	case string:
		return "string"
	case *luaTable:
		return "table"
	case *luaGoFunc, *luaFunc:
		return "function"
	}
	return "userdata"
}

// ---- scopes & state ----

type luaScope struct {
	parent *luaScope
	vars   map[string]any
}

type luaState struct {
	env     *scriptEnv
	globals *luaTable
	root    *luaScope
	steps   int64
	curLine int
	varargs []any
	// 供 action 调用时限制嵌套深度（脚本已禁止嵌套，仍保留防护）
	callDepth int
}

func newLuaState(env *scriptEnv) *luaState {
	st := &luaState{env: env, globals: newLuaTable()}
	st.root = &luaScope{vars: map[string]any{}}
	st.globals.set("_G", st.globals)
	installLuaLibs(st)
	return st
}

func (sc *luaScope) lookup(name string) (any, bool) {
	for s := sc; s != nil; s = s.parent {
		if v, ok := s.vars[name]; ok {
			return v, true
		}
	}
	return nil, false
}

func (sc *luaScope) setExisting(name string, v any) bool {
	for s := sc; s != nil; s = s.parent {
		if _, ok := s.vars[name]; ok {
			s.vars[name] = v
			return true
		}
	}
	return false
}

func (st *luaState) getVar(sc *luaScope, name string) any {
	if v, ok := sc.lookup(name); ok {
		return v
	}
	return st.globals.get(name)
}

func (st *luaState) setVar(sc *luaScope, name string, v any) {
	if sc.setExisting(name, v) {
		return
	}
	st.globals.set(name, v)
}

func (st *luaState) tick(line int) error {
	st.steps++
	st.curLine = line
	if st.steps%128 == 0 {
		if err := st.env.checkDeadline(); err != nil {
			return lerr(line, "%v", err)
		}
	}
	return nil
}

// ---- control flow ----

type luaCtrl struct {
	kind int // 0 normal, 1 break, 2 return
	rets []any
}

func (st *luaState) execBlock(sc *luaScope, blk *luaBlock) (luaCtrl, error) {
	if blk == nil {
		return luaCtrl{}, nil
	}
	for _, s := range blk.stmts {
		c, err := st.execStmt(sc, s)
		if err != nil {
			return luaCtrl{}, err
		}
		if c.kind != 0 {
			return c, nil
		}
	}
	return luaCtrl{}, nil
}

func (st *luaState) execStmt(sc *luaScope, s luaStmt) (luaCtrl, error) {
	if err := st.tick(s.stmtLine()); err != nil {
		return luaCtrl{}, err
	}
	switch x := s.(type) {
	case *stLocal:
		vals, err := st.evalExprList(sc, x.exprs)
		if err != nil {
			return luaCtrl{}, err
		}
		for i, n := range x.names {
			v := any(nil)
			if i < len(vals) {
				v = vals[i]
			}
			sc.vars[n] = v
		}
	case *stAssign:
		vals, err := st.evalExprList(sc, x.exprs)
		if err != nil {
			return luaCtrl{}, err
		}
		for i, t := range x.targets {
			v := any(nil)
			if i < len(vals) {
				v = vals[i]
			}
			if err := st.assign(sc, t, v); err != nil {
				return luaCtrl{}, err
			}
		}
	case *stCall:
		_, err := st.evalCall(sc, x.call)
		if err != nil {
			return luaCtrl{}, err
		}
	case *stDo:
		return st.execBlock(&luaScope{parent: sc, vars: map[string]any{}}, x.body)
	case *stIf:
		for _, arm := range x.arms {
			v, err := st.evalOne(sc, arm.cond)
			if err != nil {
				return luaCtrl{}, err
			}
			if luaTruthy(v) {
				return st.execBlock(&luaScope{parent: sc, vars: map[string]any{}}, arm.body)
			}
		}
		if x.els != nil {
			return st.execBlock(&luaScope{parent: sc, vars: map[string]any{}}, x.els)
		}
	case *stWhile:
		for {
			if err := st.tick(x.line); err != nil {
				return luaCtrl{}, err
			}
			cond, err := st.evalOne(sc, x.cond)
			if err != nil {
				return luaCtrl{}, err
			}
			if !luaTruthy(cond) {
				break
			}
			c, err := st.execBlock(&luaScope{parent: sc, vars: map[string]any{}}, x.body)
			if err != nil {
				return luaCtrl{}, err
			}
			if c.kind == 1 {
				break
			}
			if c.kind == 2 {
				return c, nil
			}
		}
	case *stRepeat:
		for {
			iterScope := &luaScope{parent: sc, vars: map[string]any{}}
			c, err := st.execBlock(iterScope, x.body)
			if err != nil {
				return luaCtrl{}, err
			}
			if c.kind == 1 {
				break
			}
			if c.kind == 2 {
				return c, nil
			}
			cond, err := st.evalOne(sc, x.cond)
			if err != nil {
				return luaCtrl{}, err
			}
			if luaTruthy(cond) {
				break
			}
		}
	case *stForNum:
		sv, err := st.evalOne(sc, x.start)
		if err != nil {
			return luaCtrl{}, err
		}
		ev, err := st.evalOne(sc, x.end)
		if err != nil {
			return luaCtrl{}, err
		}
		stepv, err := st.evalOne(sc, x.step)
		if err != nil {
			return luaCtrl{}, err
		}
		start, err := luaAsNumber(sv, x.line)
		if err != nil {
			return luaCtrl{}, err
		}
		end, err := luaAsNumber(ev, x.line)
		if err != nil {
			return luaCtrl{}, err
		}
		step, err := luaAsNumber(stepv, x.line)
		if err != nil {
			return luaCtrl{}, err
		}
		if step == 0 {
			return luaCtrl{}, lerr(x.line, "'for' step is zero")
		}
		for i := start; (step > 0 && i <= end) || (step < 0 && i >= end); i += step {
			if err := st.tick(x.line); err != nil {
				return luaCtrl{}, err
			}
			is := &luaScope{parent: sc, vars: map[string]any{x.name: i}}
			c, err := st.execBlock(is, x.body)
			if err != nil {
				return luaCtrl{}, err
			}
			if c.kind == 1 {
				break
			}
			if c.kind == 2 {
				return c, nil
			}
		}
	case *stForIn:
		vals, err := st.evalExprList(sc, x.exprs)
		if err != nil {
			return luaCtrl{}, err
		}
		if len(vals) < 1 {
			return luaCtrl{}, lerr(x.line, "bad 'for' iterator")
		}
		iter := vals[0]
		state := any(nil)
		if len(vals) > 1 {
			state = vals[1]
		}
		ctrl := any(nil)
		if len(vals) > 2 {
			ctrl = vals[2]
		}
		for {
			if err := st.tick(x.line); err != nil {
				return luaCtrl{}, err
			}
			rets, err := st.call(iter, []any{state, ctrl}, x.line)
			if err != nil {
				return luaCtrl{}, err
			}
			if len(rets) == 0 || rets[0] == nil {
				break
			}
			ctrl = rets[0]
			is := &luaScope{parent: sc, vars: map[string]any{}}
			for i, n := range x.names {
				if i < len(rets) {
					is.vars[n] = rets[i]
				} else {
					is.vars[n] = nil
				}
			}
			c, err := st.execBlock(is, x.body)
			if err != nil {
				return luaCtrl{}, err
			}
			if c.kind == 1 {
				break
			}
			if c.kind == 2 {
				return c, nil
			}
		}
	case *stReturn:
		vals, err := st.evalExprList(sc, x.exprs)
		if err != nil {
			return luaCtrl{}, err
		}
		return luaCtrl{kind: 2, rets: vals}, nil
	case *stBreak:
		return luaCtrl{kind: 1}, nil
	}
	return luaCtrl{}, nil
}

func (st *luaState) assign(sc *luaScope, target luaExpr, v any) error {
	switch t := target.(type) {
	case *exVar:
		st.setVar(sc, t.name, v)
		return nil
	case *exIndex:
		obj, err := st.evalOne(sc, t.obj)
		if err != nil {
			return err
		}
		tbl, ok := obj.(*luaTable)
		if !ok {
			return lerr(t.line, "attempt to index a %s value", luaTypeName(obj))
		}
		key, err := st.evalOne(sc, t.key)
		if err != nil {
			return err
		}
		tbl.set(key, v)
		return nil
	}
	return lerr(target.exprLine(), "cannot assign")
}

func (st *luaState) evalOne(sc *luaScope, e luaExpr) (any, error) {
	vals, err := st.eval(sc, e)
	if err != nil {
		return nil, err
	}
	if len(vals) == 0 {
		return nil, nil
	}
	return vals[0], nil
}

func (st *luaState) evalExprList(sc *luaScope, exprs []luaExpr) ([]any, error) {
	var out []any
	for i, e := range exprs {
		v, err := st.eval(sc, e)
		if err != nil {
			return nil, err
		}
		if i == len(exprs)-1 {
			out = append(out, v...)
		} else if len(v) > 0 {
			out = append(out, v[0])
		} else {
			out = append(out, nil)
		}
	}
	return out, nil
}

func (st *luaState) eval(sc *luaScope, e luaExpr) ([]any, error) {
	if e == nil {
		return []any{nil}, nil
	}
	if err := st.tick(e.exprLine()); err != nil {
		return nil, err
	}
	switch x := e.(type) {
	case *exNil:
		return []any{nil}, nil
	case *exBool:
		return []any{x.val}, nil
	case *exNumber:
		return []any{x.val}, nil
	case *exString:
		return []any{x.val}, nil
	case *exVararg:
		return append([]any{}, st.varargs...), nil
	case *exParen:
		vals, err := st.eval(sc, x.inner)
		if err != nil {
			return nil, err
		}
		return []any{firstOrNil(vals, nil)}, nil
	case *exVar:
		return []any{st.getVar(sc, x.name)}, nil
	case *exIndex:
		obj, err := st.evalOne(sc, x.obj)
		if err != nil {
			return nil, err
		}
		key, err := st.evalOne(sc, x.key)
		if err != nil {
			return nil, err
		}
		switch o := obj.(type) {
		case *luaTable:
			return []any{o.get(key)}, nil
		case string:
			if st.globals.get("string") != nil {
				if lib, ok := st.globals.get("string").(*luaTable); ok {
					return []any{lib.get(key)}, nil
				}
			}
			return []any{nil}, nil
		default:
			return nil, lerr(x.line, "attempt to index a %s value", luaTypeName(obj))
		}
	case *exCall:
		return st.evalCall(sc, x)
	case *exUn:
		v, err := st.evalOne(sc, x.e)
		if err != nil {
			return nil, err
		}
		switch x.op {
		case "not":
			return []any{!luaTruthy(v)}, nil
		case "-":
			n, err := luaAsNumber(v, x.line)
			if err != nil {
				return nil, err
			}
			return []any{-n}, nil
		case "#":
			switch o := v.(type) {
			case string:
				return []any{float64(len(o))}, nil
			case *luaTable:
				return []any{float64(o.length())}, nil
			default:
				return nil, lerr(x.line, "attempt to get length of a %s value", luaTypeName(v))
			}
		}
	case *exBin:
		return st.evalBin(sc, x)
	case *exTable:
		t := newLuaTable()
		for i, ae := range x.arr {
			vals, err := st.eval(sc, ae)
			if err != nil {
				return nil, err
			}
			if i == len(x.arr)-1 {
				for _, v := range vals {
					if v != nil {
						t.arr = append(t.arr, v)
					}
				}
			} else if len(vals) > 0 {
				t.arr = append(t.arr, vals[0])
			} else {
				t.arr = append(t.arr, nil)
			}
		}
		for i := range x.keys {
			k, err := st.evalOne(sc, x.keys[i])
			if err != nil {
				return nil, err
			}
			v, err := st.evalOne(sc, x.vals[i])
			if err != nil {
				return nil, err
			}
			t.set(k, v)
		}
		return []any{t}, nil
	case *exFunc:
		return []any{&luaFunc{params: x.params, body: x.body, closure: sc, line: x.line}}, nil
	}
	return []any{nil}, nil
}

func firstOrNil(vals []any, err error) any {
	if err != nil || len(vals) == 0 {
		return nil
	}
	return vals[0]
}

func mustEval(vals []any, err error) ([]any, error) { return vals, err }

func (st *luaState) evalCall(sc *luaScope, c *exCall) ([]any, error) {
	var fn any
	var args []any
	if c.method != "" {
		obj, err := st.evalOne(sc, c.fn)
		if err != nil {
			return nil, err
		}
		switch o := obj.(type) {
		case *luaTable:
			fn = o.get(c.method)
		case string:
			lib, _ := st.globals.get("string").(*luaTable)
			if lib != nil {
				fn = lib.get(c.method)
			}
		default:
			return nil, lerr(c.line, "attempt to index a %s value", luaTypeName(obj))
		}
		args = append(args, obj)
	} else {
		v, err := st.evalOne(sc, c.fn)
		if err != nil {
			return nil, err
		}
		fn = v
	}
	vals, err := st.evalExprList(sc, c.args)
	if err != nil {
		return nil, err
	}
	args = append(args, vals...)
	return st.call(fn, args, c.line)
}

func (st *luaState) evalBin(sc *luaScope, x *exBin) ([]any, error) {
	if x.op == "and" {
		a, err := st.evalOne(sc, x.a)
		if err != nil {
			return nil, err
		}
		if !luaTruthy(a) {
			return []any{a}, nil
		}
		return st.eval(sc, x.b)
	}
	if x.op == "or" {
		a, err := st.evalOne(sc, x.a)
		if err != nil {
			return nil, err
		}
		if luaTruthy(a) {
			return []any{a}, nil
		}
		return st.eval(sc, x.b)
	}
	a, err := st.evalOne(sc, x.a)
	if err != nil {
		return nil, err
	}
	b, err := st.evalOne(sc, x.b)
	if err != nil {
		return nil, err
	}
	switch x.op {
	case "..":
		sa, oka := a.(string)
		sb, okb := b.(string)
		if !oka {
			if _, isNum := a.(float64); isNum {
				sa, oka = luaToString(a), true
			}
		}
		if !okb {
			if _, isNum := b.(float64); isNum {
				sb, okb = luaToString(b), true
			}
		}
		if !oka || !okb {
			bad := a
			if oka {
				bad = b
			}
			return nil, lerr(x.line, "attempt to concatenate a %s value", luaTypeName(bad))
		}
		return []any{sa + sb}, nil
	case "==":
		return []any{luaEqual(a, b)}, nil
	case "~=":
		return []any{!luaEqual(a, b)}, nil
	case "<", ">", "<=", ">=":
		return st.compare(x.line, x.op, a, b)
	}
	na, err := luaAsNumber(a, x.line)
	if err != nil {
		return nil, err
	}
	nb, err := luaAsNumber(b, x.line)
	if err != nil {
		return nil, err
	}
	switch x.op {
	case "+":
		return []any{na + nb}, nil
	case "-":
		return []any{na - nb}, nil
	case "*":
		return []any{na * nb}, nil
	case "/":
		return []any{na / nb}, nil
	case "//":
		return []any{math.Floor(na / nb)}, nil
	case "%":
		return []any{na - math.Floor(na/nb)*nb}, nil
	case "^":
		return []any{math.Pow(na, nb)}, nil
	}
	return []any{nil}, nil
}

func luaEqual(a, b any) bool {
	switch x := a.(type) {
	case nil:
		return b == nil
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	default:
		return a == b
	}
}

func (st *luaState) compare(line int, op string, a, b any) ([]any, error) {
	if sa, ok := a.(string); ok {
		if sb, ok2 := b.(string); ok2 {
			switch op {
			case "<":
				return []any{sa < sb}, nil
			case ">":
				return []any{sa > sb}, nil
			case "<=":
				return []any{sa <= sb}, nil
			case ">=":
				return []any{sa >= sb}, nil
			}
		}
	}
	na, err := luaAsNumber(a, line)
	if err != nil {
		return nil, err
	}
	nb, err := luaAsNumber(b, line)
	if err != nil {
		return nil, err
	}
	switch op {
	case "<":
		return []any{na < nb}, nil
	case ">":
		return []any{na > nb}, nil
	case "<=":
		return []any{na <= nb}, nil
	case ">=":
		return []any{na >= nb}, nil
	}
	return []any{false}, nil
}

func (st *luaState) call(fn any, args []any, line int) ([]any, error) {
	if st.callDepth > 64 {
		return nil, lerr(line, "stack overflow")
	}
	switch f := fn.(type) {
	case *luaGoFunc:
		rets, err := f.fn(st, args)
		if err != nil {
			var le *luaError
			if ok := asLuaErr(err, &le); ok {
				if le.Line == 0 {
					le.Line = line
				}
				return nil, le
			}
			return nil, lerr(line, "%v", err)
		}
		return rets, nil
	case *luaFunc:
		st.callDepth++
		defer func() { st.callDepth-- }()
		sc := &luaScope{parent: f.closure, vars: map[string]any{}}
		st.varargs = nil
		for i, p := range f.params {
			if p == "..." {
				if i < len(args) {
					st.varargs = args[i:]
				}
				continue
			}
			if i < len(args) {
				sc.vars[p] = args[i]
			} else {
				sc.vars[p] = nil
			}
		}
		c, err := st.execBlock(sc, f.body)
		if err != nil {
			return nil, err
		}
		if c.kind == 2 {
			return c.rets, nil
		}
		return nil, nil
	case nil:
		return nil, lerr(line, "attempt to call a nil value")
	default:
		return nil, lerr(line, "attempt to call a %s value", luaTypeName(fn))
	}
}

func asLuaErr(err error, target **luaError) bool {
	if le, ok := err.(*luaError); ok {
		*target = le
		return true
	}
	return false
}
