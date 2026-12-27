package device

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRelayFrame(t *testing.T) {
	f := RelayFrame(1, true, false)
	if len(f) != 4 || f[0] != 0xA0 || f[1] != 1 || f[2] != 1 || f[3] != 0xA2 {
		t.Fatalf("bad on frame %x", f)
	}
	f = RelayFrame(16, false, false)
	if f[1] != 16 || f[2] != 0 || f[3] != 0xB0 {
		t.Fatalf("bad off frame %x", f)
	}
	f = RelayFrame(1, true, true)
	if f[2] != 0 || f[3] != 0xA1 {
		t.Fatalf("bad inverted on frame %x", f)
	}
}

func TestDSLUnescapeAndKind(t *testing.T) {
	if got := dslUnescape(`A\nB\tC\\D\q`); got != "A\nB\tC\\Dq" {
		t.Fatalf("unescape=%q", got)
	}
	if scriptKind("  \n--lua\nprint(1)") != "lua" || scriptKind("#!lua\nx") != "lua" || scriptKind("--luax") != "dsl" {
		t.Fatal("scriptKind mismatch")
	}
	if _, err := NormalizeButtons([]any{map[string]any{"id": "a"}, map[string]any{"id": "a"}}); err == nil {
		t.Fatal("duplicate id should fail")
	}
}

func TestLuaCoreEval(t *testing.T) {
	svc := New(Options{ScriptLimit: 2 * time.Second})
	env := newScriptEnv(context.Background(), svc, nil, "X", Button{})
	script := `--lua
local s = 0
for i=1,5 do s = s + i end
print("sum", s)
local t = {a=1, 2, 3}
table.insert(t, 4)
print(string.format("%s:%d", string.upper("ok"), #t))
local function f(x) return x*2 end
print(f(21))
local n = 0
while n < 3 do n = n + 1 end
print("n", n)
local u = utf8.len("中文")
print("u", u)
`
	blk, err := parseLua(script)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	st := newLuaState(env)
	if _, err := st.execBlock(&luaScope{parent: st.root, vars: map[string]any{}}, blk); err != nil {
		t.Fatalf("exec: %v", err)
	}
	out := env.out.buf
	for _, want := range []string{"sum\t15", "OK:3", "42", "n\t3", "u\t2"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
}

func TestLuaErrorsAndTimeout(t *testing.T) {
	svc := New(Options{ScriptLimit: 120 * time.Millisecond})
	env := newScriptEnv(context.Background(), svc, nil, "X", Button{})
	res := runLuaScript(env, "--lua\nwhile true do end")
	if res.OK || !strings.Contains(res.Output, "timeout") {
		t.Fatalf("expected timeout: %+v", res)
	}
	env2 := newScriptEnv(context.Background(), svc, nil, "X", Button{})
	res2 := runLuaScript(env2, "--lua\nlocal x = nil\nprint(x.field)")
	if res2.OK || res2.Line != 3 || !strings.Contains(res2.Output, "line 3") {
		t.Fatalf("expected line 3 error: %+v", res2)
	}
	env3 := newScriptEnv(context.Background(), svc, nil, "X", Button{})
	res3 := runLuaScript(env3, "--lua\n-- io/os 不可用\nprint(io, os, require, load)")
	if !res3.OK || !strings.Contains(string(env3.out.buf), "nil\tnil\tnil\tnil") {
		t.Fatalf("sandbox leaked: %+v out=%s", res3, env3.out.buf)
	}
}
