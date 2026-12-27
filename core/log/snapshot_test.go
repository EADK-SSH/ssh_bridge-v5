package logbuf

import (
	"bytes"
	"errors"
	"testing"
)

func TestSnapshotViewAndFull(t *testing.T) {
	r, _ := New(MinCap)
	r.Append([]byte("hello\n"))
	if _, _, mark := r.SetMark(); mark != 6 {
		t.Fatalf("mark=%d", mark)
	}
	r.SoftClear()
	r.Append([]byte("world\n"))

	snap := r.Snapshot(false)
	if string(snap.Data) != "world\n" || snap.Epoch != 1 || snap.Total != 12 || snap.ViewAbs != 6 || snap.Cap != MinCap {
		t.Fatalf("默认视图快照不符: %+v data=%q", snap, snap.Data)
	}
	if !snap.HasMark || snap.Mark != 6 {
		t.Fatalf("快照应携带 mark=6: %+v", snap)
	}
	full := r.Snapshot(true)
	if string(full.Data) != "hello\nworld\n" {
		t.Fatalf("full 快照应为整环: %q", full.Data)
	}
	// 快照不得改变状态
	if r.Total() != 12 || r.ViewAbs() != 6 || r.Epoch() != 1 {
		t.Fatalf("Snapshot 不应改状态")
	}
}

func TestSnapshotOverwriteClamp(t *testing.T) {
	r, _ := New(MinCap)
	r.Append(bytes.Repeat([]byte("a"), MinCap+100))
	snap := r.Snapshot(true)
	if len(snap.Data) != MinCap || snap.Total != uint64(MinCap+100) {
		t.Fatalf("覆盖后整环应恰好 cap 字节: len=%d total=%d", len(snap.Data), snap.Total)
	}
	if !bytes.Equal(snap.Data, bytes.Repeat([]byte("a"), MinCap)) {
		t.Fatalf("覆盖后内容不符")
	}
}

func TestCursorReadSemantics(t *testing.T) {
	r, _ := New(MinCap)
	if _, _, mark := r.SetMark(); mark != 0 {
		t.Fatalf("mark=%d", mark)
	}
	r.Append([]byte("abc"))
	// 同 epoch 正常增量
	res, err := r.CursorRead(1, 0)
	if err != nil || !res.EpochOK || res.Truncated || string(res.Data) != "bc" || res.Total != 3 || res.Epoch != 0 || !res.HasMark || res.Mark != 0 || res.Cap != MinCap {
		t.Fatalf("正常增量不符: %+v err=%v data=%q", res, err, res.Data)
	}
	// since==total 空增量
	res, err = r.CursorRead(3, 0)
	if err != nil || len(res.Data) != 0 || res.Total != 3 || !res.EpochOK {
		t.Fatalf("空增量不符: %+v err=%v", res, err)
	}
	// since>total
	if _, err = r.CursorRead(4, 0); !errors.Is(err, ErrSinceExceedsTotal) {
		t.Fatalf("since>total 应返回 ErrSinceExceedsTotal: %v", err)
	}
	// 软清后旧 epoch：返回当前视图 + 当前 epoch，epochOK=false，不判截断
	r.SoftClear()
	res, err = r.CursorRead(1, 0)
	if err != nil || res.EpochOK || res.Epoch != 1 || res.Truncated || res.Dropped != 0 || len(res.Data) != 0 {
		t.Fatalf("epoch 不符应返回当前视图: %+v err=%v", res, err)
	}
	// 同 epoch 被覆盖：返回恰好 cap 字节，truncated=1，dropped=(total-cap)-since
	r2, _ := New(MinCap)
	r2.Append(bytes.Repeat([]byte("b"), MinCap+50))
	res, err = r2.CursorRead(10, 0)
	if err != nil || !res.EpochOK || !res.Truncated || len(res.Data) != MinCap || res.Dropped != 50-10 || res.Total != uint64(MinCap+50) {
		t.Fatalf("覆盖增量不符: %+v err=%v len=%d", res, err, len(res.Data))
	}
}

func TestMarkSnapshotSemantics(t *testing.T) {
	r, _ := New(MinCap)
	m := r.MarkSnapshot()
	if m.HasMark || m.Data != nil || m.Epoch != 0 || m.Total != 0 {
		t.Fatalf("无标记时 MarkSnapshot 不符: %+v", m)
	}
	r.Append([]byte("one"))
	r.SetMark()
	r.Append([]byte("two"))
	m = r.MarkSnapshot()
	if !m.HasMark || m.Mark != 3 || m.Truncated || string(m.Data) != "two" || m.Total != 6 {
		t.Fatalf("标记窗口不符: %+v data=%q", m, m.Data)
	}
	// 覆盖：恰好 cap 字节，dropped=(total-cap)-mark
	r3, _ := New(MinCap)
	r3.Append([]byte("x"))
	r3.SetMark() // mark=1
	r3.Append(bytes.Repeat([]byte("y"), MinCap+1))
	m = r3.MarkSnapshot()
	if !m.HasMark || !m.Truncated || len(m.Data) != MinCap || m.Mark != 1 || m.Dropped != 1 || m.Total != uint64(MinCap+2) {
		t.Fatalf("标记覆盖不符: mark=%d tr=%v len=%d dropped=%d total=%d", m.Mark, m.Truncated, len(m.Data), m.Dropped, m.Total)
	}
}

func TestTailBytes(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"hello", 3, "llo"},
		{"hello", 10, "hello"},
		{"hello", 0, ""},
		{"hello", -1, ""},
		{"", 3, ""},
		{"中文", 4, string([]byte("中文")[2:])},
	}
	for _, c := range cases {
		if got := string(TailBytes([]byte(c.in), c.n)); got != c.want {
			t.Fatalf("TailBytes(%q,%d)=%q want %q", c.in, c.n, got, c.want)
		}
	}
	if got := TailBytes(nil, 2); len(got) != 0 {
		t.Fatalf("nil 输入应返回空")
	}
}

func TestTailLines(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"a\nb\nc\n", 1, "c\n"},
		{"a\nb\nc\n", 2, "b\nc\n"},
		{"a\nb\nc\n", 3, "a\nb\nc\n"},
		{"a\nb\nc\n", 4, "a\nb\nc\n"},
		{"a\nb\nc", 2, "b\nc"},
		{"a\nb\nc", 1, "c"},
		{"a\nb\nc", 5, "a\nb\nc"},
		{"a\n\n", 1, "\n"},
		{"a\n\n", 2, "a\n\n"},
		{"", 2, ""},
		{"abc", 0, ""},
		{"abc", -2, ""},
		{"no-newline", 1, "no-newline"},
	}
	for _, c := range cases {
		if got := string(TailLines([]byte(c.in), c.n)); got != c.want {
			t.Fatalf("TailLines(%q,%d)=%q want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestStripControl(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"color", "A\x1b[31mRED\x1b[0mB", "AREDB"},
		{"csi-params", "\x1b[1;32;40mhi\x1b[m", "hi"},
		{"osc-bel", "x\x1b]0;title\x07y", "xy"},
		{"osc-st", "x\x1b]8;;http://a\x1b\\link\x1b]8;;\x1b\\y", "xlinky"},
		{"charset", "\x1b(Babc\x1b)0d", "abcd"},
		{"esc-two", "a\x1bMb\x1b=c", "abc"},
		{"c0", "a\x00b\x07c\x08d\x7fe\t\n\r", "abcd\x7fe\t\n\r"},
		{"keep-crlf-tab", "a\r\n\tb", "a\r\n\tb"},
		{"utf8", "中文\x1b[31m红\x1b[0m", "中文红"},
		{"unterminated-csi", "abc\x1b[31", "abc"},
		{"unterminated-esc", "abc\x1b", "abc"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		got := string(StripControl([]byte(c.in)))
		if got != c.want {
			t.Fatalf("StripControl %s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestTrimFinalNewline(t *testing.T) {
	if got := string(TrimFinalNewline([]byte("a\r\n"))); got != "a" {
		t.Fatalf("got %q", got)
	}
	if got := string(TrimFinalNewline([]byte("a\n"))); got != "a" {
		t.Fatalf("got %q", got)
	}
	if got := string(TrimFinalNewline([]byte("a\n\n"))); got != "a\n" {
		t.Fatalf("got %q", got)
	}
	if got := string(TrimFinalNewline([]byte("a"))); got != "a" {
		t.Fatalf("got %q", got)
	}
}
