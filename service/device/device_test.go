package device

import (
	"context"
	"strings"
	"testing"
	"time"

	"ssh-bridge-v5/platform/common"
)

type capSerialProvider struct {
	frames []byte
	paths  []string
}

type capSerialPort struct {
	p *capSerialProvider
}

func (c *capSerialPort) Read([]byte, time.Duration) (int, error) { return 0, nil }
func (c *capSerialPort) Write(b []byte, _ time.Duration) (int, error) {
	c.p.frames = append(c.p.frames, b...)
	return len(b), nil
}
func (c *capSerialPort) SetLine(dtr, rts *bool) error           { return nil }
func (c *capSerialPort) SendBreak() error                       { return nil }
func (c *capSerialPort) ModemLines() (common.ModemLines, error) { return common.ModemLines{}, nil }
func (c *capSerialPort) ErrorCounters() (common.SerialErrors, bool) {
	return common.SerialErrors{}, false
}
func (c *capSerialPort) Close() error { return nil }

func (c *capSerialProvider) Open(p common.SerialParams) (common.SerialPort, error) {
	c.paths = append(c.paths, p.Path)
	return &capSerialPort{p: c}, nil
}
func (c *capSerialProvider) EnumPorts() []common.PortInfo { return nil }

func TestRelayOpPulseCompatibility(t *testing.T) {
	mk := func(extra map[string]any) RelayConfig {
		m := map[string]any{"linux_port": "/dev/ttyUSB2", "relay_channels": 2,
			"baudrate": 9600, "io_inverted": false, "post_write_delay_ms": 0}
		for k, v := range extra {
			m[k] = v
		}
		return ParseRelay("r", m, "linux")
	}
	cases := []struct {
		name       string
		cfg        RelayConfig
		ch         int
		hasPol     bool
		pol        bool
		wantFrames string
	}{
		{"default pulse off-then-on", mk(nil), 1, false, false, "a00100a1a00101a2"},
		{"button polarity true", mk(nil), 1, true, true, "a00101a2a00100a1"},
		{"io inverted pulse", mk(map[string]any{"io_inverted": true}), 2, false, false, "a00201a3a00200a2"},
		{"io inverted + button polarity true", mk(map[string]any{"io_inverted": true}), 1, true, true, "a00100a1a00101a2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &capSerialProvider{}
			rc := NewRelayController(p, "linux")
			all := map[string]RelayConfig{"r": tc.cfg}
			if err := rc.RelayOp(all, "r", tc.ch, "pulse", 0.01, tc.hasPol, tc.pol); err != nil {
				t.Fatalf("RelayOp: %v", err)
			}
			got := strings.ToLower(strings.TrimSpace(hexBytes(p.frames)))
			if got != tc.wantFrames {
				t.Fatalf("frames=%s want=%s", got, tc.wantFrames)
			}
			if len(p.paths) != 2 || p.paths[0] != "/dev/ttyUSB2" {
				t.Fatalf("open paths=%v", p.paths)
			}
		})
	}
}

func TestRelayOnOffIgnoresButtonPolarity(t *testing.T) {
	cfg := ParseRelay("r", map[string]any{"linux_port": "/dev/ttyUSB2", "relay_channels": 1,
		"io_inverted": false, "post_write_delay_ms": 0}, "linux")
	p := &capSerialProvider{}
	rc := NewRelayController(p, "linux")
	all := map[string]RelayConfig{"r": cfg}
	if err := rc.RelayOp(all, "r", 1, "on", 0, true, true); err != nil {
		t.Fatal(err)
	}
	if err := rc.RelayOp(all, "r", 1, "off", 0, true, true); err != nil {
		t.Fatal(err)
	}
	if got := strings.ToLower(hexBytes(p.frames)); got != "a00101a2a00100a1" {
		t.Fatalf("on/off frames=%s", got)
	}
}

func TestRelayMaskROMSequence(t *testing.T) {
	// 继电器只是外部触点：MASKROM 按键闭合保持 → RESET 脉冲一次 → 释放 MASKROM 按键。
	mk := func(port string) RelayConfig {
		return ParseRelay("r", map[string]any{"linux_port": port, "relay_channels": 2,
			"baudrate": 9600, "io_inverted": false, "post_write_delay_ms": 0}, "linux")
	}
	all := map[string]RelayConfig{
		"maskrom": mk("/dev/ttyUSB3"),
		"reset":   mk("/dev/ttyUSB2"),
	}
	p := &capSerialProvider{}
	rc := NewRelayController(p, "linux")
	if err := rc.RelayOp(all, "maskrom", 1, "on", 0, false, false); err != nil {
		t.Fatalf("maskrom on: %v", err)
	}
	if err := rc.RelayOp(all, "reset", 2, "pulse", 0.01, true, true); err != nil {
		t.Fatalf("reset pulse: %v", err)
	}
	if err := rc.RelayOp(all, "maskrom", 1, "off", 0, false, false); err != nil {
		t.Fatalf("maskrom off: %v", err)
	}
	want := "a00101a2a00201a3a00200a2a00100a1"
	if got := strings.ToLower(hexBytes(p.frames)); got != want {
		t.Fatalf("maskrom sequence frames=%s want=%s", got, want)
	}
	wantPaths := []string{"/dev/ttyUSB3", "/dev/ttyUSB2", "/dev/ttyUSB2", "/dev/ttyUSB3"}
	if len(p.paths) != len(wantPaths) {
		t.Fatalf("open paths=%v want=%v", p.paths, wantPaths)
	}
	for i := range wantPaths {
		if p.paths[i] != wantPaths[i] {
			t.Fatalf("open paths=%v want=%v", p.paths, wantPaths)
		}
	}
}

func TestRelayLegacyPortFallback(t *testing.T) {
	raw := map[string]any{"windows_port": "COM7", "linux_port": "/dev/ttyUSB2", "port": "COM9"}
	if got := ParseRelay("r", raw, "windows").EffectivePort; got != "COM7" {
		t.Fatalf("windows effective port=%q", got)
	}
	if got := ParseRelay("r", raw, "linux").EffectivePort; got != "/dev/ttyUSB2" {
		t.Fatalf("linux effective port=%q", got)
	}
	onlyWin := map[string]any{"windows_port": "COM7"}
	if got := ParseRelay("r", onlyWin, "linux").EffectivePort; got != "COM7" {
		t.Fatalf("linux legacy windows_port fallback=%q", got)
	}
	onlyPort := map[string]any{"port": "COM9"}
	if got := ParseRelay("r", onlyPort, "windows").EffectivePort; got != "COM9" {
		t.Fatalf("windows port fallback=%q", got)
	}
}

func TestRelayBaudAllSupportedOnLinux(t *testing.T) {
	for _, baud := range []int{300, 9600, 115200, 921600, 1500000, 2000000, 3000000, 4000000, 10000000, 12345} {
		raw := map[string]any{"linux_port": "/dev/ttyUSB2", "baudrate": baud}
		for _, osName := range []string{"linux", "windows"} {
			if got := ParseRelay("r", raw, osName).EffectiveBaud; got != baud {
				t.Fatalf("%s baud=%d effective=%d", osName, baud, got)
			}
		}
	}
	raw := map[string]any{"linux_port": "/dev/ttyUSB2"}
	if got := ParseRelay("r", raw, "linux").EffectiveBaud; got != 9600 {
		t.Fatalf("missing baud default=%d want 9600", got)
	}
}

func hexBytes(b []byte) string {
	const h = "0123456789abcdef"
	if len(b) == 0 {
		return ""
	}
	out := make([]byte, 0, len(b)*2)
	for _, x := range b {
		out = append(out, h[x>>4], h[x&0x0f])
	}
	return string(out)
}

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
