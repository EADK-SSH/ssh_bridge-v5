package device

import (
	"fmt"
	"strconv"
)

// ---- AST ----

type luaStmt interface{ stmtLine() int }
type luaExpr interface{ exprLine() int }

type luaBlock struct{ stmts []luaStmt }

type stLocal struct {
	line  int
	names []string
	exprs []luaExpr
}
type stAssign struct {
	line    int
	targets []luaExpr
	exprs   []luaExpr
}
type stCall struct {
	line int
	call *exCall
}
type stDo struct {
	line int
	body *luaBlock
}
type stWhile struct {
	line int
	cond luaExpr
	body *luaBlock
}
type stRepeat struct {
	line int
	body *luaBlock
	cond luaExpr
}
type stIf struct {
	line int
	arms []luaIfArm
	els  *luaBlock
}
type luaIfArm struct {
	cond luaExpr
	body *luaBlock
}
type stForNum struct {
	line       int
	name       string
	start, end luaExpr
	step       luaExpr
	body       *luaBlock
}
type stForIn struct {
	line  int
	names []string
	exprs []luaExpr
	body  *luaBlock
}
type stReturn struct {
	line  int
	exprs []luaExpr
}
type stBreak struct{ line int }

func (s *stLocal) stmtLine() int  { return s.line }
func (s *stAssign) stmtLine() int { return s.line }
func (s *stCall) stmtLine() int   { return s.line }
func (s *stDo) stmtLine() int     { return s.line }
func (s *stWhile) stmtLine() int  { return s.line }
func (s *stRepeat) stmtLine() int { return s.line }
func (s *stIf) stmtLine() int     { return s.line }
func (s *stForNum) stmtLine() int { return s.line }
func (s *stForIn) stmtLine() int  { return s.line }
func (s *stReturn) stmtLine() int { return s.line }
func (s *stBreak) stmtLine() int  { return s.line }

type exNil struct{ line int }
type exBool struct {
	line int
	val  bool
}
type exNumber struct {
	line int
	val  float64
}
type exString struct {
	line int
	val  string
}
type exVararg struct{ line int }
type exVar struct {
	line int
	name string
}
type exIndex struct {
	line int
	obj  luaExpr
	key  luaExpr
}
type exCall struct {
	line   int
	fn     luaExpr
	method string // 非空表示 obj:method(args)
	args   []luaExpr
}
type exBin struct {
	line int
	op   string
	a, b luaExpr
}
type exUn struct {
	line int
	op   string
	e    luaExpr
}
type exTable struct {
	line int
	arr  []luaExpr
	keys []luaExpr
	vals []luaExpr
}
type exFunc struct {
	line   int
	params []string
	body   *luaBlock
}

func (e *exNil) exprLine() int    { return e.line }
func (e *exBool) exprLine() int   { return e.line }
func (e *exNumber) exprLine() int { return e.line }
func (e *exString) exprLine() int { return e.line }
func (e *exVararg) exprLine() int { return e.line }
func (e *exVar) exprLine() int    { return e.line }
func (e *exIndex) exprLine() int  { return e.line }
func (e *exCall) exprLine() int   { return e.line }
func (e *exBin) exprLine() int    { return e.line }
func (e *exUn) exprLine() int     { return e.line }
func (e *exTable) exprLine() int  { return e.line }
func (e *exFunc) exprLine() int   { return e.line }

// ---- parser ----

type luaParser struct {
	toks []luaTok
	pos  int
}

func parseLua(src string) (*luaBlock, error) {
	toks, err := lexLua(src)
	if err != nil {
		return nil, err
	}
	p := &luaParser{toks: toks}
	blk := &luaBlock{}
	for !p.at("eof") {
		st, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		blk.stmts = append(blk.stmts, st)
	}
	return blk, nil
}

func (p *luaParser) cur() luaTok { return p.toks[p.pos] }
func (p *luaParser) at(k string) bool {
	return p.cur().kind == k
}
func (p *luaParser) next() luaTok {
	t := p.toks[p.pos]
	if p.pos < len(p.toks)-1 {
		p.pos++
	}
	return t
}
func (p *luaParser) accept(k string) bool {
	if p.at(k) {
		p.next()
		return true
	}
	return false
}
func (p *luaParser) expect(k string) (luaTok, error) {
	if !p.at(k) {
		return luaTok{}, fmt.Errorf("line %d: expected '%s' near '%s'", p.cur().line, k, p.cur().text)
	}
	return p.next(), nil
}

func (p *luaParser) parseStmt() (luaStmt, error) {
	t := p.cur()
	switch t.kind {
	case ";":
		p.next()
		return p.parseStmt()
	case "local":
		p.next()
		if p.at("function") {
			p.next()
			nt, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			fn, err := p.parseFuncBody(nt.line, nil)
			if err != nil {
				return nil, err
			}
			return &stLocal{line: t.line, names: []string{nt.text}, exprs: []luaExpr{fn}}, nil
		}
		var names []string
		for {
			nt, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			names = append(names, nt.text)
			if !p.accept(",") {
				break
			}
		}
		var exprs []luaExpr
		if p.accept("=") {
			var err error
			exprs, err = p.parseExprList()
			if err != nil {
				return nil, err
			}
		}
		return &stLocal{line: t.line, names: names, exprs: exprs}, nil
	case "function":
		p.next()
		nt, err := p.expect("name")
		if err != nil {
			return nil, err
		}
		var target luaExpr = &exVar{line: nt.line, name: nt.text}
		for p.accept(".") {
			ft, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			target = &exIndex{line: ft.line, obj: target, key: &exString{line: ft.line, val: ft.text}}
		}
		var params []string
		if p.accept(":") {
			mt, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			params = append(params, "self")
			target = &exIndex{line: mt.line, obj: target, key: &exString{line: mt.line, val: mt.text}}
		}
		fn, err := p.parseFuncBody(t.line, params)
		if err != nil {
			return nil, err
		}
		return &stAssign{line: t.line, targets: []luaExpr{target}, exprs: []luaExpr{fn}}, nil
	case "if":
		return p.parseIf()
	case "while":
		p.next()
		cond, err := p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		if _, err = p.expect("do"); err != nil {
			return nil, err
		}
		body, err := p.parseBlock("end")
		if err != nil {
			return nil, err
		}
		if _, err = p.expect("end"); err != nil {
			return nil, err
		}
		return &stWhile{line: t.line, cond: cond, body: body}, nil
	case "repeat":
		p.next()
		body, err := p.parseBlock("until")
		if err != nil {
			return nil, err
		}
		if _, err = p.expect("until"); err != nil {
			return nil, err
		}
		cond, err := p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		return &stRepeat{line: t.line, body: body, cond: cond}, nil
	case "do":
		p.next()
		body, err := p.parseBlock("end")
		if err != nil {
			return nil, err
		}
		if _, err = p.expect("end"); err != nil {
			return nil, err
		}
		return &stDo{line: t.line, body: body}, nil
	case "for":
		return p.parseFor()
	case "return":
		p.next()
		var exprs []luaExpr
		if !p.blockEnd() && !p.at(";") {
			var err error
			exprs, err = p.parseExprList()
			if err != nil {
				return nil, err
			}
		}
		p.accept(";")
		return &stReturn{line: t.line, exprs: exprs}, nil
	case "break":
		p.next()
		return &stBreak{line: t.line}, nil
	default:
		// assignment or call
		first, err := p.parsePrefixExpr()
		if err != nil {
			return nil, err
		}
		if c, ok := first.(*exCall); ok && !p.at("=") && !p.at(",") {
			return &stCall{line: t.line, call: c}, nil
		}
		targets := []luaExpr{first}
		for p.accept(",") {
			e, err := p.parsePrefixExpr()
			if err != nil {
				return nil, err
			}
			targets = append(targets, e)
		}
		if _, err := p.expect("="); err != nil {
			return nil, err
		}
		exprs, err := p.parseExprList()
		if err != nil {
			return nil, err
		}
		return &stAssign{line: t.line, targets: targets, exprs: exprs}, nil
	}
}

func (p *luaParser) blockEnd() bool {
	switch p.cur().kind {
	case "eof", "end", "else", "elseif", "until":
		return true
	}
	return false
}

func (p *luaParser) parseBlock(stops ...string) (*luaBlock, error) {
	blk := &luaBlock{}
	for {
		if p.at("eof") {
			break
		}
		stop := false
		for _, s := range stops {
			if p.at(s) {
				stop = true
			}
		}
		if stop {
			break
		}
		st, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		blk.stmts = append(blk.stmts, st)
	}
	return blk, nil
}

func (p *luaParser) parseIf() (luaStmt, error) {
	t := p.next() // if
	s := &stIf{line: t.line}
	cond, err := p.parseExpr(0)
	if err != nil {
		return nil, err
	}
	if _, err = p.expect("then"); err != nil {
		return nil, err
	}
	body, err := p.parseBlock("elseif", "else", "end")
	if err != nil {
		return nil, err
	}
	s.arms = append(s.arms, luaIfArm{cond: cond, body: body})
	for p.accept("elseif") {
		c2, err := p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		if _, err = p.expect("then"); err != nil {
			return nil, err
		}
		b2, err := p.parseBlock("elseif", "else", "end")
		if err != nil {
			return nil, err
		}
		s.arms = append(s.arms, luaIfArm{cond: c2, body: b2})
	}
	if p.accept("else") {
		els, err := p.parseBlock("end")
		if err != nil {
			return nil, err
		}
		s.els = els
	}
	if _, err = p.expect("end"); err != nil {
		return nil, err
	}
	return s, nil
}

func (p *luaParser) parseFor() (luaStmt, error) {
	t := p.next()
	nt, err := p.expect("name")
	if err != nil {
		return nil, err
	}
	if p.accept("=") {
		start, err := p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		if _, err = p.expect(","); err != nil {
			return nil, err
		}
		end, err := p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		var step luaExpr = &exNumber{line: t.line, val: 1}
		if p.accept(",") {
			step, err = p.parseExpr(0)
			if err != nil {
				return nil, err
			}
		}
		if _, err = p.expect("do"); err != nil {
			return nil, err
		}
		body, err := p.parseBlock("end")
		if err != nil {
			return nil, err
		}
		if _, err = p.expect("end"); err != nil {
			return nil, err
		}
		return &stForNum{line: t.line, name: nt.text, start: start, end: end, step: step, body: body}, nil
	}
	names := []string{nt.text}
	for p.accept(",") {
		n2, err := p.expect("name")
		if err != nil {
			return nil, err
		}
		names = append(names, n2.text)
	}
	if _, err = p.expect("in"); err != nil {
		return nil, err
	}
	exprs, err := p.parseExprList()
	if err != nil {
		return nil, err
	}
	if _, err = p.expect("do"); err != nil {
		return nil, err
	}
	body, err := p.parseBlock("end")
	if err != nil {
		return nil, err
	}
	if _, err = p.expect("end"); err != nil {
		return nil, err
	}
	return &stForIn{line: t.line, names: names, exprs: exprs, body: body}, nil
}

func (p *luaParser) parseFuncBody(line int, params []string) (*exFunc, error) {
	if _, err := p.expect("("); err != nil {
		return nil, err
	}
	if !p.at(")") {
		for {
			if p.accept("...") {
				params = append(params, "...")
				break
			}
			nt, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			params = append(params, nt.text)
			if !p.accept(",") {
				break
			}
		}
	}
	if _, err := p.expect(")"); err != nil {
		return nil, err
	}
	body, err := p.parseBlock("end")
	if err != nil {
		return nil, err
	}
	if _, err := p.expect("end"); err != nil {
		return nil, err
	}
	return &exFunc{line: line, params: params, body: body}, nil
}

func (p *luaParser) parseExprList() ([]luaExpr, error) {
	var out []luaExpr
	e, err := p.parseExpr(0)
	if err != nil {
		return nil, err
	}
	out = append(out, e)
	for p.accept(",") {
		e, err = p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

func luaBinPrec(op string) (int, bool) {
	switch op {
	case "or":
		return 1, false
	case "and":
		return 2, false
	case "<", ">", "<=", ">=", "~=", "==":
		return 3, false
	case "..":
		return 4, true
	case "+", "-":
		return 5, false
	case "*", "/", "//", "%":
		return 6, false
	case "^":
		return 8, true
	}
	return 0, false
}

func (p *luaParser) parseExpr(minPrec int) (luaExpr, error) {
	var left luaExpr
	t := p.cur()
	switch t.kind {
	case "not", "-", "#":
		p.next()
		e, err := p.parseExpr(7)
		if err != nil {
			return nil, err
		}
		left = &exUn{line: t.line, op: t.kind, e: e}
	case "nil":
		p.next()
		left = &exNil{line: t.line}
	case "true":
		p.next()
		left = &exBool{line: t.line, val: true}
	case "false":
		p.next()
		left = &exBool{line: t.line, val: false}
	case "number":
		p.next()
		left = &exNumber{line: t.line, val: t.num}
	case "string":
		p.next()
		left = &exString{line: t.line, val: t.str}
	case "...":
		p.next()
		left = &exVararg{line: t.line}
	case "function":
		p.next()
		fn, err := p.parseFuncBody(t.line, nil)
		if err != nil {
			return nil, err
		}
		left = fn
	case "{":
		tbl, err := p.parseTable()
		if err != nil {
			return nil, err
		}
		left = tbl
	default:
		e, err := p.parsePrefixExpr()
		if err != nil {
			return nil, err
		}
		left = e
	}
	for {
		op := p.cur().kind
		prec, right := luaBinPrec(op)
		if prec == 0 || prec <= minPrec && !(prec == minPrec && false) {
			if prec == 0 || prec <= minPrec {
				break
			}
		}
		if prec <= minPrec {
			break
		}
		p.next()
		nextMin := prec + 1
		if right {
			nextMin = prec
		}
		rightE, err := p.parseExpr(nextMin)
		if err != nil {
			return nil, err
		}
		left = &exBin{line: p.cur().line, op: op, a: left, b: rightE}
	}
	return left, nil
}

func (p *luaParser) parsePrefixExpr() (luaExpr, error) {
	t := p.cur()
	var e luaExpr
	switch {
	case t.kind == "name":
		p.next()
		e = &exVar{line: t.line, name: t.text}
	case t.kind == "(":
		p.next()
		inner, err := p.parseExpr(0)
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(")"); err != nil {
			return nil, err
		}
		// 括号包住调用强制截断为单值：用恒等包装 exIndex? 用 exCall 不便；用一个特殊的 exParen?
		e = &exParen{line: t.line, inner: inner}
	default:
		return nil, fmt.Errorf("line %d: unexpected token '%s'", t.line, t.text)
	}
	for {
		switch p.cur().kind {
		case ".":
			dt := p.next()
			nt, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			e = &exIndex{line: dt.line, obj: e, key: &exString{line: nt.line, val: nt.text}}
		case "[":
			dt := p.next()
			key, err := p.parseExpr(0)
			if err != nil {
				return nil, err
			}
			if _, err := p.expect("]"); err != nil {
				return nil, err
			}
			e = &exIndex{line: dt.line, obj: e, key: key}
		case ":":
			ct := p.next()
			mt, err := p.expect("name")
			if err != nil {
				return nil, err
			}
			args, err := p.parseCallArgs()
			if err != nil {
				return nil, err
			}
			e = &exCall{line: ct.line, fn: e, method: mt.text, args: args}
		case "(", "{", "string":
			ct := p.cur()
			args, err := p.parseCallArgs()
			if err != nil {
				return nil, err
			}
			e = &exCall{line: ct.line, fn: e, args: args}
		default:
			return e, nil
		}
	}
}

type exParen struct {
	line  int
	inner luaExpr
}

func (e *exParen) exprLine() int { return e.line }

func (p *luaParser) parseCallArgs() ([]luaExpr, error) {
	switch p.cur().kind {
	case "(":
		p.next()
		if p.accept(")") {
			return nil, nil
		}
		args, err := p.parseExprList()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(")"); err != nil {
			return nil, err
		}
		return args, nil
	case "{":
		tbl, err := p.parseTable()
		if err != nil {
			return nil, err
		}
		return []luaExpr{tbl}, nil
	case "string":
		t := p.next()
		return []luaExpr{&exString{line: t.line, val: t.str}}, nil
	}
	return nil, fmt.Errorf("line %d: expected call arguments near '%s'", p.cur().line, p.cur().text)
}

func (p *luaParser) parseTable() (luaExpr, error) {
	t := p.next() // {
	tbl := &exTable{line: t.line}
	for !p.at("}") {
		if p.accept("[") {
			key, err := p.parseExpr(0)
			if err != nil {
				return nil, err
			}
			if _, err := p.expect("]"); err != nil {
				return nil, err
			}
			if _, err := p.expect("="); err != nil {
				return nil, err
			}
			val, err := p.parseExpr(0)
			if err != nil {
				return nil, err
			}
			tbl.keys = append(tbl.keys, key)
			tbl.vals = append(tbl.vals, val)
		} else if p.cur().kind == "name" && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == "=" {
			nt := p.next()
			p.next()
			val, err := p.parseExpr(0)
			if err != nil {
				return nil, err
			}
			tbl.keys = append(tbl.keys, &exString{line: nt.line, val: nt.text})
			tbl.vals = append(tbl.vals, val)
		} else {
			val, err := p.parseExpr(0)
			if err != nil {
				return nil, err
			}
			tbl.arr = append(tbl.arr, val)
		}
		if p.accept(",") || p.accept(";") {
			continue
		}
		break
	}
	if _, err := p.expect("}"); err != nil {
		return nil, err
	}
	return tbl, nil
}

// 确保 strconv 引用（调试辅助预留）
var _ = strconv.Atoi
