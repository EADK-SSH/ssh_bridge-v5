package bridge

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"ssh-bridge-v5/platform/common"
)

// ---- 内存回环串口夹具（替代真实串口做单测） ----

type fakeDevice struct {
	mu         sync.Mutex
	rx         []byte // 通道写出（对端应收到）
	tx         []byte // 对端注入（通道应读入）
	openCount  int
	closeCount int
	failOpen   bool
	failWrite  bool
	dtr, rts   bool
	breaks     int
	errs       common.SerialErrors
	openErr    string
}

func (d *fakeDevice) signal() {}

type fakeProvider struct {
	mu   sync.Mutex
	devs map[string]*fakeDevice
}

func newFakeProvider() *fakeProvider { return &fakeProvider{devs: map[string]*fakeDevice{}} }

func (p *fakeProvider) dev(path string) *fakeDevice {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, ok := p.devs[path]
	if !ok {
		d = &fakeDevice{dtr: true, rts: true}
		p.devs[path] = d
	}
	return d
}

func (p *fakeProvider) Open(params common.SerialParams) (common.SerialPort, error) {
	d := p.dev(params.Path)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failOpen {
		if d.openErr != "" {
			return nil, errors.New(d.openErr)
		}
		return nil, errors.New("open failed (fake)")
	}
	d.openCount++
	d.dtr = params.DTR
	d.rts = params.RTS
	return &fakePort{dev: d, params: params}, nil
}

func (p *fakeProvider) EnumPorts() []common.PortInfo {
	return []common.PortInfo{{Device: "FAKE1", Path: `/Device/FAKE1`}}
}

type fakePort struct {
	dev    *fakeDevice
	params common.SerialParams
	mu     sync.Mutex
	closed bool
}

func (f *fakePort) Read(p []byte, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	for {
		f.dev.mu.Lock()
		if len(f.dev.tx) > 0 {
			n := copy(p, f.dev.tx)
			f.dev.tx = f.dev.tx[n:]
			f.dev.mu.Unlock()
			return n, nil
		}
		f.dev.mu.Unlock()
		f.mu.Lock()
		closed := f.closed
		f.mu.Unlock()
		if closed {
			return 0, errors.New("port closed")
		}
		if time.Now().After(deadline) {
			return 0, nil
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *fakePort) Write(p []byte, timeout time.Duration) (int, error) {
	f.dev.mu.Lock()
	defer f.dev.mu.Unlock()
	if f.dev.failWrite {
		return 0, errors.New("write failed (fake)")
	}
	if len(p) > 4096 {
		// 模拟真实串口：分两次写出
		half := len(p) / 2
		f.dev.rx = append(f.dev.rx, p[:half]...)
		return half, nil
	}
	f.dev.rx = append(f.dev.rx, p...)
	return len(p), nil
}

func (f *fakePort) SetLine(dtr, rts *bool) error {
	f.dev.mu.Lock()
	defer f.dev.mu.Unlock()
	if dtr != nil {
		f.dev.dtr = *dtr
	}
	if rts != nil {
		f.dev.rts = *rts
	}
	return nil
}

func (f *fakePort) SendBreak() error {
	f.dev.mu.Lock()
	defer f.dev.mu.Unlock()
	f.dev.breaks++
	return nil
}

func (f *fakePort) ModemLines() (common.ModemLines, error) {
	f.dev.mu.Lock()
	defer f.dev.mu.Unlock()
	return common.ModemLines{CTS: true, DSR: f.dev.dtr, DCD: false, RI: false}, nil
}

func (f *fakePort) ErrorCounters() (common.SerialErrors, bool) {
	f.dev.mu.Lock()
	defer f.dev.mu.Unlock()
	return f.dev.errs, true
}

func (f *fakePort) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	f.dev.mu.Lock()
	f.dev.closeCount++
	f.dev.mu.Unlock()
	return nil
}

// inject / rxBytes helpers
func (d *fakeDevice) inject(s string) {
	d.mu.Lock()
	d.tx = append(d.tx, []byte(s)...)
	d.mu.Unlock()
}

func (d *fakeDevice) rxString() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return string(d.rx)
}

func (d *fakeDevice) rxSnapshot() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]byte, len(d.rx))
	copy(out, d.rx)
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(3 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func boardSnap(overrides map[string]any) map[string]any {
	entry := map[string]any{"auto_open": true}
	for k, v := range overrides {
		entry[k] = v
	}
	return map[string]any{
		"default": map[string]any{"buffer_size": float64(65536)},
		"boards":  map[string]any{"A": entry},
	}
}

func newTestManager(p common.SerialProvider) *Manager {
	return NewManager(Options{Provider: p, OS: "linux"})
}

func TestLineEndingRules(t *testing.T) {
	cases := []struct{ le, text, want string }{
		{"lf", "echo hi", "echo hi\n"},
		{"lf", "echo hi\n", "echo hi\n"},
		{"cr", "echo hi", "echo hi\r"},
		{"cr", "echo hi\r", "echo hi\r"},
		{"crlf", "echo hi", "echo hi\r\n"},
		{"crlf", "echo hi\r\n", "echo hi\r\n"},
		{"weird", "x", "x\n"},
	}
	for _, c := range cases {
		if got := string(AppendLineEnding(c.text, c.le)); got != c.want {
			t.Errorf("le=%s text=%q got %q want %q", c.le, c.text, got, c.want)
		}
	}
	raw := map[string]string{
		"\n": "\n", "\\n": "\n", "\r": "\r", "\\r": "\r", "\t": "\t", "\\t": "\t",
		"\x03": "\x03", "\\x03": "\x03", "ABC": "ABC", "<enter>": "<enter>", "echo RAW": "echo RAW",
	}
	for in, want := range raw {
		if got := string(RawCommandBytes(in)); got != want {
			t.Errorf("raw %q got %q want %q", in, got, want)
		}
	}
}

func TestSerialChannelDataPlaneAndStats(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "baudrate": float64(115200)}))
	ch, err := m.SerialChannel("A")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })

	// /write 原样字节，无自动行尾
	if err := ch.WriteBytes([]byte("AT+RESET\r")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "tx bytes", func() bool { return dev.rxString() == "AT+RESET\r" })
	// /command lf 追加
	if _, err := ch.SendCommand("echo END", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "command tx", func() bool { return dev.rxString() == "AT+RESET\recho END\n" })
	// 已带行尾不重复
	if _, err := ch.SendCommand("echo END\n", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "no dup", func() bool { return dev.rxString() == "AT+RESET\recho END\necho END\n" })

	// RX → ring → stats（烘焙前计数）
	dev.inject("echo END\r\n")
	waitFor(t, "rx in ring", func() bool { return string(ch.ring.ReadView(false)) == "echo END\r\n" })
	st := ch.Stats()
	if st["rx_bytes"].(uint64) != 10 || st["tx_bytes"].(uint64) != uint64(len(dev.rxString())) {
		t.Fatalf("stats bytes wrong: rx=%v tx=%v", st["rx_bytes"], st["tx_bytes"])
	}
	if st["connected"] != true || st["connected_since"] == nil || st["last_rx_at"] == nil || st["last_tx_at"] == nil {
		t.Fatalf("stats time fields wrong: %+v", st)
	}
	if st["ssh"] != nil {
		t.Fatal("serial stats ssh must be null")
	}
	ser := st["serial"].(map[string]any)
	ml, ok := ser["modem_lines"].(map[string]any)
	if !ok || ml["cts"] != true {
		t.Fatalf("modem_lines missing: %+v", ser)
	}
	if _, ok := ser["errors"].(map[string]any); !ok {
		t.Fatalf("errors missing: %+v", ser)
	}
	if st["tx_queue_bytes"].(int) != 0 || st["tx_queue_high_water"].(int) < 0 {
		t.Fatalf("queue stats wrong: %+v", st)
	}
	// Status 字段集
	status := ch.Status()
	for _, k := range []string{"name", "type", "channel_type", "running", "connected", "serial_connected",
		"want_open", "device", "baudrate", "databits", "parity", "stopbits", "flowcontrol", "timestamp",
		"log_enabled", "log_disk_active", "log_disk_path", "log_disk_dropped", "log_bytes",
		"pending_commands", "encoding", "view_abs", "epoch", "width", "height", "last_serial_error", "agent_lock"} {
		if _, ok := status[k]; !ok {
			t.Errorf("status missing %s", k)
		}
	}
	if status["width"] != 80 || status["height"] != 24 || status["type"] != "serial" || status["channel_type"] != "board" {
		t.Fatalf("status wrong: %+v", status)
	}
	if status["agent_lock"] != nil {
		t.Fatal("agent_lock must be null")
	}
	// raw:true 不追加行尾，控制字符归一
	dev.mu.Lock()
	dev.rx = nil
	dev.mu.Unlock()
	if _, err := ch.SendCommand("ABC", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "raw ABC", func() bool { return dev.rxString() == "ABC" })
	if _, err := ch.SendCommand("\\x03", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "raw ctrl-c", func() bool { return dev.rxString() == "ABC\x03" })
	if _, err := ch.SendCommand("<enter>", true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "raw literal", func() bool { return dev.rxString() == "ABC\x03<enter>" })
}

func TestLineEndingInPlaceUpdateNoRebuild(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })
	dev.inject("hist")
	waitFor(t, "hist", func() bool { return ch.ring.Total() == 4 })
	// 只改 line_ending：原地更新，不重建、不清环
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "line_ending": "crlf"}))
	ch2, _ := m.SerialChannel("A")
	if ch2 != ch {
		t.Fatal("line_ending change must not rebuild channel")
	}
	if ch.ring.Total() != 4 || ch.ring.Epoch() != 0 {
		t.Fatalf("ring must be preserved: total=%d epoch=%d", ch.ring.Total(), ch.ring.Epoch())
	}
	dev.mu.Lock()
	dev.rx = nil
	dev.mu.Unlock()
	if _, err := ch.SendCommand("x", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "crlf", func() bool { return dev.rxString() == "x\r\n" })
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "line_ending": "cr"}))
	if _, err := ch.SendCommand("y", false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cr", func() bool { return dev.rxString() == "x\r\ny\r" })
}

func TestTimestampBakeAcrossChunks(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "timestamp": true}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })
	dev.inject("abc\n")
	waitFor(t, "first line", func() bool { return ch.ring.Total() == 17 })
	dev.inject("de")
	time.Sleep(20 * time.Millisecond)
	dev.inject("f\r\n")
	waitFor(t, "second line", func() bool { return ch.ring.Total() == 17+15+3 })
	out := string(ch.ring.ReadView(false))
	re := regexp.MustCompile(`^\[\d{2}:\d{2}:\d{2}\.\d\] abc\n\[\d{2}:\d{2}:\d{2}\.\d\] def\r\n$`)
	if !re.MatchString(out) {
		t.Fatalf("baked output mismatch: %q", out)
	}
	if ch.stateSnapshot().rxBytes != 9 {
		t.Fatalf("rx_bytes must exclude baked ts: %d", ch.stateSnapshot().rxBytes)
	}
	// 动态关闭时间戳：之后不再插戳
	if err := ch.ConfigureRuntime(RuntimeUpdate{Timestamp: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	dev.inject("plain\n")
	waitFor(t, "plain line", func() bool { return strings.HasSuffix(string(ch.ring.ReadView(false)), "plain\n") })
	if strings.Contains(string(ch.ring.ReadView(false)), "\n[") == false {
		t.Fatal("expected previous baked lines to remain")
	}
}

func boolPtr(b bool) *bool    { return &b }
func intPtr(i int) *int       { return &i }
func strPtr(s string) *string { return &s }

func TestConfigureSerialNoRebuild(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })
	dev.inject("keep-me")
	waitFor(t, "rx", func() bool { return ch.ring.Total() == 7 })
	openBefore := dev.openCount
	// 改波特率：关开端口但不重建、不清环、epoch 不变、total 延续
	if err := ch.ConfigureSerial(SerialUpdate{BaudRate: intPtr(9600)}); err != nil {
		t.Fatal(err)
	}
	if dev.openCount != openBefore+1 {
		t.Fatalf("expected reopen: open %d -> %d", openBefore, dev.openCount)
	}
	if ch.ring.Total() != 7 || ch.ring.Epoch() != 0 || !ch.stateSnapshot().connected {
		t.Fatalf("ring/epoch/conn must be preserved: total=%d epoch=%d conn=%v", ch.ring.Total(), ch.ring.Epoch(), ch.stateSnapshot().connected)
	}
	if ch.Status()["baudrate"] != 9600 {
		t.Fatalf("baudrate status=%v", ch.Status()["baudrate"])
	}
	// 非法参数
	if err := ch.ConfigureSerial(SerialUpdate{BaudRate: intPtr(49)}); !errors.Is(err, ErrBadParam) {
		t.Fatalf("baud 49 want ErrBadParam got %v", err)
	}
	if err := ch.ConfigureSerial(SerialUpdate{StopBits: strPtr("1.5"), DataBits: intPtr(8)}); !errors.Is(err, ErrBadParam) {
		t.Fatalf("stopbits 1.5+databits8 want ErrBadParam got %v", err)
	}
	if err := ch.ConfigureSerial(SerialUpdate{Parity: strPtr("foo")}); !errors.Is(err, ErrBadParam) {
		t.Fatalf("bad parity want ErrBadParam got %v", err)
	}
	// 改 timestamp/dtr/rts 原地
	if err := ch.ConfigureSerial(SerialUpdate{Timestamp: boolPtr(true), DTR: boolPtr(false), RTS: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	if dev.dtr || dev.rts {
		t.Fatalf("lines not applied: dtr=%v rts=%v", dev.dtr, dev.rts)
	}
	if ch.ring.Epoch() != 0 || ch.ring.Total() != 7 {
		t.Fatalf("runtime fields must not rebuild: epoch=%d total=%d", ch.ring.Epoch(), ch.ring.Total())
	}
	// 运行期重开失败：恢复旧参数并尽力恢复连接
	dev.mu.Lock()
	dev.failOpen = true
	dev.mu.Unlock()
	err := ch.ConfigureSerial(SerialUpdate{BaudRate: intPtr(57600)})
	if !errors.Is(err, ErrSerialControl) {
		t.Fatalf("expected ErrSerialControl got %v", err)
	}
	if ch.Status()["baudrate"] != 9600 {
		t.Fatalf("baudrate must roll back to 9600, got %v", ch.Status()["baudrate"])
	}
	dev.mu.Lock()
	dev.failOpen = false
	dev.mu.Unlock()
	// 恢复连接（退避重连）
	waitFor(t, "reconnect after rollback", func() bool { return ch.stateSnapshot().connected })
}

func TestReconnectCloseOpenQueue(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })
	if ch.stateSnapshot().reconnects != 0 {
		t.Fatal("first connect must not count as reconnect")
	}
	since1 := ch.stateSnapshot().connectedSince
	time.Sleep(5 * time.Millisecond)
	if err := ch.Reconnect(); err != nil {
		t.Fatal(err)
	}
	if !ch.stateSnapshot().connected || ch.stateSnapshot().reconnects != 1 {
		t.Fatalf("reconnect counts wrong: %+v", ch.stateSnapshot())
	}
	if !ch.stateSnapshot().connectedSince.After(since1) {
		t.Fatal("connected_since must be updated by reconnect")
	}
	if ch.ring.Epoch() != 0 {
		t.Fatal("reconnect must not change epoch")
	}
	// 关闭：want_open=0，不自动重开；/write 仍入队（running=true），待打开后送出
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	st := ch.stateSnapshot()
	if st.connected || st.wantOpen || !st.running {
		t.Fatalf("after close state wrong: %+v", st)
	}
	time.Sleep(250 * time.Millisecond)
	if dev.openCount != 2 {
		t.Fatalf("closed channel must not auto-reopen: openCount=%d", dev.openCount)
	}
	dev.mu.Lock()
	dev.rx = nil
	dev.mu.Unlock()
	if err := ch.WriteBytes([]byte("queued-while-closed")); err != nil {
		t.Fatalf("write while closed should queue: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if dev.rxString() != "" {
		t.Fatal("bytes must not be sent while closed")
	}
	if ch.q.Len() != len("queued-while-closed") {
		t.Fatalf("queue len=%d", ch.q.Len())
	}
	if err := ch.Open(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "queued flushed", func() bool { return dev.rxString() == "queued-while-closed" })
	if ch.stateSnapshot().reconnects != 2 {
		t.Fatalf("reopen after close should count reconnect: %d", ch.stateSnapshot().reconnects)
	}
	// 幂等 open/close
	if err := ch.Open(); err != nil {
		t.Fatal(err)
	}
	if dev.openCount != 3 {
		t.Fatalf("idempotent open must not reopen: %d", dev.openCount)
	}
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	// Reconnect with want_open=false is no-op
	if err := ch.Reconnect(); err != nil {
		t.Fatal(err)
	}
	if ch.stateSnapshot().connected {
		t.Fatal("reconnect with want_open=0 must not open")
	}
}

func TestQueueFullAndCommandBlock(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "auto_open": false}))
	ch, _ := m.SerialChannel("A")
	if ch.stateSnapshot().connected {
		t.Fatal("auto_open=false must start closed")
	}
	big := make([]byte, 65536)
	for i := range big {
		big[i] = byte('a' + i%26)
	}
	if err := ch.WriteBytes(big); err != nil {
		t.Fatalf("queue 64KiB: %v", err)
	}
	if err := ch.WriteBytes([]byte("x")); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("want ErrQueueFull got %v", err)
	}
	if ch.q.Len() != 65536 || ch.q.HighWater() != 65536 {
		t.Fatalf("queue len=%d hw=%d", ch.q.Len(), ch.q.HighWater())
	}
	if err := ch.Open(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "drain 64KiB", func() bool { return len(dev.rxSnapshot()) == 65536 })
	waitFor(t, "queue empty", func() bool { return ch.q.Len() == 0 })
	if ch.q.HighWater() != 65536 {
		t.Fatalf("high water must not drop: %d", ch.q.HighWater())
	}
	if ch.stateSnapshot().txBytes != 65536 {
		t.Fatalf("tx_bytes=%d", ch.stateSnapshot().txBytes)
	}
	// 命令 pending_commands：关闭端口后入队两条命令，pending=2；打开后归零
	if err := ch.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ch.SendCommand("one", false); err != nil {
		t.Fatal(err)
	}
	pending, err := ch.SendCommand("two", false)
	if err != nil || pending != 2 {
		t.Fatalf("pending=%d err=%v", pending, err)
	}
	if ch.Status()["pending_commands"] != 2 {
		t.Fatalf("status pending=%v", ch.Status()["pending_commands"])
	}
	if err := ch.Open(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "pending zero", func() bool { return ch.q.PendingCommands() == 0 })
	// command_block：窗口计时与增量输出
	dev.mu.Lock()
	dev.rx = nil
	dev.mu.Unlock()
	go func() {
		time.Sleep(60 * time.Millisecond)
		dev.inject("OK-123\n")
	}()
	start := time.Now()
	out, err := ch.CommandBlock("probe", 300*time.Millisecond)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if elapsed < 280*time.Millisecond {
		t.Fatalf("command_block returned early: %v", elapsed)
	}
	if strings.TrimSpace(out) != "OK-123" {
		t.Fatalf("output missing injected echo: %q", out)
	}
	if !strings.HasSuffix(dev.rxString(), "probe\n") {
		t.Fatalf("command block must append line ending: %q", dev.rxString())
	}
	start = time.Now()
	if _, err := ch.CommandBlock("now", 0); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 150*time.Millisecond {
		t.Fatal("timeout 0 must return immediately")
	}
}

func TestOpenFailureBackoffAndControlErrors(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("BAD")
	dev.failOpen = true
	dev.openErr = "open BAD failed: no such device"
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "BAD"}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connect failures", func() bool { return ch.stateSnapshot().connectFailures >= 2 })
	st := ch.Status()
	if st["connected"] != false || st["want_open"] != true || st["last_serial_error"] == "" {
		t.Fatalf("status wrong: %+v", st)
	}
	if err := ch.SetLines(boolPtr(true), nil); !errors.Is(err, ErrSerialControl) {
		t.Fatalf("SetLines on closed port want ErrSerialControl got %v", err)
	}
	if err := ch.SendBreak(); !errors.Is(err, ErrSerialControl) {
		t.Fatalf("SendBreak on closed port want ErrSerialControl got %v", err)
	}
	// /serial/open 失败返回 ErrSerialControl
	if err := ch.Open(); !errors.Is(err, ErrSerialControl) {
		t.Fatalf("Open failure want ErrSerialControl got %v", err)
	}
	st = ch.Stats()
	if st["connected"] != false || st["connected_since"] != nil {
		t.Fatalf("stats of disconnected channel wrong: %+v", st)
	}
	ser := st["serial"].(map[string]any)
	if ser["modem_lines"] != nil || ser["errors"] != nil {
		t.Fatalf("disconnected modem_lines/errors must be null: %+v", ser)
	}
	// 恢复设备后可被重连循环自动连上
	dev.mu.Lock()
	dev.failOpen = false
	dev.mu.Unlock()
	waitFor(t, "auto reconnect", func() bool { return ch.stateSnapshot().connected })
	if ch.stateSnapshot().reconnects != 0 {
		// 首次成功连接前的失败不计入 reconnects（首次连接不是重连）
		t.Fatalf("reconnects=%d", ch.stateSnapshot().reconnects)
	}
}

func TestManagerRebuildEpochHistory(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })
	dev.inject("data")
	waitFor(t, "rx", func() bool { return ch.ring.Total() == 4 })
	// 连接字段不变：原地（timestamp 修改）
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "timestamp": true}))
	ch2, _ := m.SerialChannel("A")
	if ch2 != ch || ch.ring.Total() != 4 || ch.ring.Epoch() != 0 {
		t.Fatalf("in-place update broken: same=%v total=%d epoch=%d", ch2 == ch, ch.ring.Total(), ch.ring.Epoch())
	}
	if ch.specSnapshot().Timestamp != true || !ch.tsOn.Load() {
		t.Fatal("timestamp not applied in place")
	}
	// 连接字段变化（baudrate）：重建 → 新环空、epoch=1、旧连接关闭
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "timestamp": true, "baudrate": float64(9600)}))
	ch3, _ := m.SerialChannel("A")
	if ch3 == ch {
		t.Fatal("baudrate change must rebuild channel")
	}
	if ch3.ring.Total() != 0 || ch3.ring.Epoch() != 1 {
		t.Fatalf("rebuilt ring wrong: total=%d epoch=%d", ch3.ring.Total(), ch3.ring.Epoch())
	}
	waitFor(t, "rebuilt connected", func() bool { return ch3.stateSnapshot().connected })
	if !ch.stateSnapshot().closed {
		t.Fatal("old channel must be shut down")
	}
	// 环容量变化：重建
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "timestamp": true, "baudrate": float64(9600), "buffer_size": float64(131072)}))
	ch4, _ := m.SerialChannel("A")
	if ch4 == ch3 || ch4.ring.Epoch() != 2 || ch4.ring.Cap() != 131072 {
		t.Fatalf("buffer_size change must rebuild: epoch=%d cap=%d", ch4.ring.Epoch(), ch4.ring.Cap())
	}
	// 删除：关闭并移除，世代计数保留
	m.ApplyConfig(map[string]any{"default": map[string]any{"buffer_size": float64(65536)}, "boards": map[string]any{}})
	if m.Count() != 0 {
		t.Fatalf("count=%d", m.Count())
	}
	if !ch4.stateSnapshot().closed {
		t.Fatal("deleted channel must be closed")
	}
	// 同名重建：epoch 接历史 3
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	ch5, _ := m.SerialChannel("A")
	if ch5.ring.Epoch() != 3 {
		t.Fatalf("recreated channel epoch=%d want 3", ch5.ring.Epoch())
	}
	waitFor(t, "recreated connected", func() bool { return ch5.stateSnapshot().connected })
	// 禁用：关闭并 running=false，写请求 ErrNotRunning；启用后恢复
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1", "enable": false}))
	if ch5.stateSnapshot().running || ch5.stateSnapshot().connected {
		t.Fatalf("disabled channel state wrong: %+v", ch5.stateSnapshot())
	}
	if err := ch5.WriteBytes([]byte("x")); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("disabled write want ErrNotRunning got %v", err)
	}
	if _, err := ch5.SendCommand("x", false); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("disabled command want ErrNotRunning got %v", err)
	}
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	waitFor(t, "re-enabled connected", func() bool { return ch5.stateSnapshot().connected })
	if ch5.ring.Epoch() != 3 {
		t.Fatalf("enable toggle must not change epoch: %d", ch5.ring.Epoch())
	}
}

func TestStatsReadOnlyNoSideEffects(t *testing.T) {
	fp := newFakeProvider()
	dev := fp.dev("DEV1")
	m := newTestManager(fp)
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "DEV1"}))
	ch, _ := m.SerialChannel("A")
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })
	dev.inject("abc")
	waitFor(t, "rx", func() bool { return ch.ring.Total() == 3 })
	before := mapsSnapshot(ch.Stats())
	for i := 0; i < 10; i++ {
		_ = ch.Stats()
	}
	after := mapsSnapshot(ch.Stats())
	for _, k := range []string{"rx_bytes", "tx_bytes", "tx_queue_bytes", "tx_queue_high_water", "reconnects", "connect_failures", "write_errors", "connected", "connected_since", "last_rx_at", "last_tx_at"} {
		if before[k] != after[k] {
			t.Errorf("stats query changed %s: %v -> %v", k, before[k], after[k])
		}
	}
	if ch.ring.Total() != 3 || ch.ring.Epoch() != 0 {
		t.Fatal("stats query must not touch ring")
	}
}

func mapsSnapshot(m map[string]any) map[string]string {
	out := map[string]string{}
	for _, k := range []string{"rx_bytes", "tx_bytes", "tx_queue_bytes", "tx_queue_high_water", "reconnects", "connect_failures", "write_errors", "connected", "connected_since", "last_rx_at", "last_tx_at"} {
		out[k] = fmt.Sprintf("%v", m[k])
	}
	return out
}

func TestApplyConfigParsesDefaults(t *testing.T) {
	m := newTestManager(newFakeProvider())
	defer m.Close()
	m.ApplyConfig(map[string]any{
		"default": map[string]any{
			"buffer_size": float64(131072), "baudrate": float64(9600), "line_ending": "crlf",
			"timestamp": true, "encoding": "gbk", "serial_device": "/dev/ttyS9", "dtr": false,
		},
		"boards": map[string]any{"B1": map[string]any{"auto_open": false}},
	})
	ch, err := m.SerialChannel("B1")
	if err != nil {
		t.Fatal(err)
	}
	s := ch.specSnapshot()
	if s.BufferSize != 131072 || s.BaudRate != 9600 || s.LineEnding != "crlf" || !s.Timestamp ||
		s.Encoding != "gbk" || s.Device != "/dev/ttyS9" || s.DTR || !s.RTS || s.AutoOpen {
		t.Fatalf("spec resolution wrong: %+v", s)
	}
	if ch.ring.Cap() != 131072 || ch.tsOn.Load() != true {
		t.Fatalf("channel init wrong: cap=%d ts=%v", ch.ring.Cap(), ch.tsOn.Load())
	}
	// ssh 段解析为 SSH Link 通道（设计文档 §2.4/§2.10）：默认端口/用户/终端/宽高/超时。
	m.ApplyConfig(map[string]any{"ssh": map[string]any{"L1": map[string]any{
		"target_host": "1.2.3.4", "auto_open": false,
	}}})
	if m.Count() != 1 {
		t.Fatalf("ssh entries must become link channels: count=%d", m.Count())
	}
	lch, err := m.LinkChannel("L1")
	if err != nil {
		t.Fatal(err)
	}
	ls := lch.specSnapshot()
	if !ls.IsLink || ls.TargetHost != "1.2.3.4" || ls.TargetPort != 22 || ls.TargetUser != "root" ||
		ls.Term != "xterm" || ls.Width != 80 || ls.Height != 24 || ls.ConnectTimeout != 15 || ls.Keepalive != 30 {
		t.Fatalf("link spec defaults wrong: %+v", ls)
	}
	if _, err := m.SerialChannel("L1"); err == nil {
		t.Fatal("link channel must not be returned by SerialChannel")
	}
}
