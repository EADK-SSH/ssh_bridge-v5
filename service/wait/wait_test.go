package wait

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/platform/common"
)

type memDevice struct {
	mu      sync.Mutex
	tx      []byte
	writes  []byte
	onWrite func([]byte)
	closed  bool
}

type memPort struct {
	dev *memDevice
}

func (p *memPort) Read(b []byte, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	for {
		p.dev.mu.Lock()
		if len(p.dev.tx) > 0 {
			n := copy(b, p.dev.tx)
			p.dev.tx = p.dev.tx[n:]
			p.dev.mu.Unlock()
			return n, nil
		}
		closed := p.dev.closed
		p.dev.mu.Unlock()
		if closed {
			return 0, errors.New("closed")
		}
		if time.Now().After(deadline) {
			return 0, nil
		}
		time.Sleep(time.Millisecond)
	}
}

func (p *memPort) Write(b []byte, timeout time.Duration) (int, error) {
	cp := append([]byte(nil), b...)
	p.dev.mu.Lock()
	p.dev.writes = append(p.dev.writes, cp...)
	hook := p.dev.onWrite
	closed := p.dev.closed
	p.dev.mu.Unlock()
	if closed {
		return 0, errors.New("closed")
	}
	if hook != nil {
		hook(cp)
	}
	return len(cp), nil
}

func (p *memPort) SetLine(dtr, rts *bool) error { return nil }
func (p *memPort) SendBreak() error             { return nil }
func (p *memPort) ModemLines() (common.ModemLines, error) {
	return common.ModemLines{CTS: true, DSR: true}, nil
}
func (p *memPort) ErrorCounters() (common.SerialErrors, bool) { return common.SerialErrors{}, true }
func (p *memPort) Close() error {
	p.dev.mu.Lock()
	p.dev.closed = true
	p.dev.mu.Unlock()
	return nil
}

type memProvider struct{ dev *memDevice }

func (p *memProvider) Open(common.SerialParams) (common.SerialPort, error) {
	return &memPort{dev: p.dev}, nil
}
func (p *memProvider) EnumPorts() []common.PortInfo {
	return []common.PortInfo{{Device: "MEM1", Path: "MEM1"}}
}

func (d *memDevice) inject(s string) {
	d.mu.Lock()
	d.tx = append(d.tx, []byte(s)...)
	d.mu.Unlock()
}

func (d *memDevice) written() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return string(d.writes)
}

func newWaitTestChannel(t *testing.T) (*bridge.SerialChannel, *memDevice) {
	t.Helper()
	dev := &memDevice{}
	m := bridge.NewManager(bridge.Options{Provider: &memProvider{dev: dev}, OS: "linux"})
	m.ApplyConfig(map[string]any{
		"default": map[string]any{"buffer_size": float64(65536)},
		"boards": map[string]any{"A": map[string]any{
			"serial_device": "MEM1",
			"auto_open":     true,
		}},
	})
	ch, err := m.SerialChannel("A")
	if err != nil {
		t.Fatalf("SerialChannel: %v", err)
	}
	if err := ch.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = ch.Close() })
	return ch, dev
}

func TestStartTextMatch(t *testing.T) {
	ch, dev := newWaitTestChannel(t)
	done := make(chan map[string]any, 1)
	go func() {
		resp, cerr, alive := Start(context.Background(), ch, "A", Spec{
			Mode: "text", Pattern: []byte("boot"), PatternStr: "boot", TimeoutMs: 1500,
		})
		if cerr != nil || !alive {
			t.Errorf("unexpected cerr=%v alive=%v", cerr, alive)
		}
		done <- resp
	}()
	time.Sleep(30 * time.Millisecond)
	dev.inject("hello\nbooting now\n")
	select {
	case resp := <-done:
		if resp["matched"] != true || resp["timed_out"] != false {
			t.Fatalf("resp=%v", resp)
		}
		out, _ := resp["output"].(string)
		if out != "hello\nboot" {
			t.Fatalf("output should stop at matched text, got %q", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait timeout")
	}
}

func TestStartTextTimeout(t *testing.T) {
	ch, _ := newWaitTestChannel(t)
	start := time.Now()
	resp, cerr, alive := Start(context.Background(), ch, "A", Spec{
		Mode: "text", Pattern: []byte("never"), PatternStr: "never", TimeoutMs: 60,
	})
	if cerr != nil || !alive {
		t.Fatalf("cerr=%v alive=%v", cerr, alive)
	}
	if resp["timed_out"] != true || resp["matched"] != false {
		t.Fatalf("resp=%v", resp)
	}
	if time.Since(start) < 50*time.Millisecond {
		t.Fatal("timeout returned too early")
	}
}

func TestStartTextCursorInvalid(t *testing.T) {
	ch, _ := newWaitTestChannel(t)
	_, cerr, alive := Start(context.Background(), ch, "A", Spec{
		Mode: "text", Pattern: []byte("x"), PatternStr: "x", TimeoutMs: 100,
		SincePresent: true, EpochPresent: true, Since: 999999, Epoch: 1,
	})
	if !alive || cerr == nil {
		t.Fatalf("want cursor error, got cerr=%v alive=%v", cerr, alive)
	}
	if cerr.Reason != "since" && cerr.Reason != "epoch" {
		t.Fatalf("unexpected reason %q", cerr.Reason)
	}
}

func TestStartStateMatch(t *testing.T) {
	ch, dev := newWaitTestChannel(t)
	dev.inject("root@board:~# ")
	deadline := time.Now().Add(time.Second)
	for ch.ProbeState() != bridge.StateShell && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	resp, cerr, alive := Start(context.Background(), ch, "A", Spec{
		Mode: "state", Targets: []string{"shell"}, TimeoutMs: 500,
	})
	if cerr != nil || !alive || resp["matched"] != true || resp["state"] != "shell" {
		t.Fatalf("resp=%v cerr=%v alive=%v", resp, cerr, alive)
	}
}

func TestStartIdleMatch(t *testing.T) {
	ch, dev := newWaitTestChannel(t)
	go func() {
		time.Sleep(30 * time.Millisecond)
		dev.inject("abc")
	}()
	resp, cerr, alive := Start(context.Background(), ch, "A", Spec{
		Mode: "idle", IdleMs: 40, MinBytes: 3, TimeoutMs: 1000,
	})
	if cerr != nil || !alive || resp["matched"] != true {
		t.Fatalf("resp=%v cerr=%v alive=%v", resp, cerr, alive)
	}
}

func TestStartCanceledOnDisconnect(t *testing.T) {
	ch, _ := newWaitTestChannel(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		_, _, alive := Start(ctx, ch, "A", Spec{
			Mode: "text", Pattern: []byte("never"), PatternStr: "never", TimeoutMs: 5000,
		})
		done <- alive
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case alive := <-done:
		if alive {
			t.Fatal("expected alive=false when context canceled")
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("cancel did not take effect within 500ms")
	}
}

func TestRunExpectWaitSendAndMatch(t *testing.T) {
	ch, dev := newWaitTestChannel(t)
	dev.onWrite = func(b []byte) {
		s := string(b)
		switch {
		case strings.Contains(s, "root"):
			go func() { time.Sleep(15 * time.Millisecond); dev.inject("\r\nPassword:") }()
		case strings.Contains(s, "admin"):
			go func() { time.Sleep(15 * time.Millisecond); dev.inject("\r\nroot@board:~# ") }()
		}
	}
	steps := []Step{
		{Mode: "text", Pattern: []byte("login:"), PatternS: "login:", TimeoutMs: 800, HasSend: true, SendKind: "text", SendText: []byte("root\r"), SendSize: 5},
		{Mode: "text", Pattern: []byte("Password:"), PatternS: "Password:", TimeoutMs: 800, HasSend: true, SendKind: "text", SendText: []byte("admin\r"), SendSize: 6},
		{Mode: "state", Targets: []string{"shell"}, TimeoutMs: 800},
	}
	go func() { time.Sleep(20 * time.Millisecond); dev.inject("board login:") }()
	resp, cerr, serr, alive := RunExpect(context.Background(), ch, "A", ExpectRequest{Steps: steps, TimeoutMs: 3000})
	if !alive || cerr != nil || serr != nil {
		t.Fatalf("alive=%v cerr=%v serr=%v", alive, cerr, serr)
	}
	if resp["ok"] != true || resp["completed_steps"] != 3 {
		t.Fatalf("resp=%v", resp)
	}
	if w := dev.written(); !strings.Contains(w, "root\r") || !strings.Contains(w, "admin\r") {
		t.Fatalf("sent bytes missing: %q", w)
	}
}

func TestRunExpectTimeoutDoesNotSend(t *testing.T) {
	ch, dev := newWaitTestChannel(t)
	resp, cerr, serr, alive := RunExpect(context.Background(), ch, "A", ExpectRequest{
		TimeoutMs: 120,
		Steps: []Step{{
			Mode: "text", Pattern: []byte("no-such-prompt"), PatternS: "no-such-prompt", TimeoutMs: 80,
			HasSend: true, SendKind: "text", SendText: []byte("SHOULD_NOT_SEND"), SendSize: 16,
		}},
	})
	if !alive || cerr != nil || serr != nil {
		t.Fatalf("alive=%v cerr=%v serr=%v", alive, cerr, serr)
	}
	if resp["timed_out"] != true || resp["completed_steps"] != 0 {
		t.Fatalf("resp=%v", resp)
	}
	if dev.written() != "" {
		t.Fatalf("must not send after timeout, wrote %q", dev.written())
	}
}

func TestRunExpectCursorInvalidFirstStep(t *testing.T) {
	ch, _ := newWaitTestChannel(t)
	_, cerr, serr, alive := RunExpect(context.Background(), ch, "A", ExpectRequest{
		TimeoutMs: 500,
		HasSince:  true, Since: 999999, Epoch: 1,
		Steps: []Step{{Mode: "text", Pattern: []byte("x"), PatternS: "x", TimeoutMs: 100}},
	})
	if !alive || serr != nil || cerr == nil {
		t.Fatalf("alive=%v cerr=%v serr=%v", alive, cerr, serr)
	}
	if cerr.Step != 1 || cerr.Completed != 0 {
		t.Fatalf("unexpected cursor err %+v", cerr)
	}
}
