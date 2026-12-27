package logbuf

import (
	"testing"
	"time"
)

func fixedClock(h, m, s, tenths int) func() time.Time {
	t := time.Date(2026, 12, 27, h, m, s, tenths*100_000_000, time.Local)
	return func() time.Time { return t }
}

func TestBakerDisabledPassthrough(t *testing.T) {
	b := NewBaker(fixedClock(9, 5, 7, 1))
	in := "abc\r\ndef\nghi\x1b[31mred"
	out := string(b.Bake([]byte(in)))
	if out != in {
		t.Fatalf("关闭时不应改写数据: %q", out)
	}
	if b.AtLineStart() {
		t.Fatalf("结尾为普通字符，不应处于行首")
	}
}

func TestBakerLineStartAndCRLF(t *testing.T) {
	b := NewBaker(fixedClock(9, 5, 7, 1))
	b.SetEnabled(true)
	// 行首插入 [09:05:07.1]
	out := string(b.Bake([]byte("abc")))
	if out != "[09:05:07.1] abc" {
		t.Fatalf("首行输出不对: %q", out)
	}
	// 跨块继续：行中不插戳
	out = string(b.Bake([]byte("def")))
	if out != "def" {
		t.Fatalf("跨块行中不应插戳: %q", out)
	}
	// CRLF：\r 输出、回到行首；\n 原样输出，不产生空时间戳；下一行行首插一次
	out = string(b.Bake([]byte("\r\nghi")))
	if out != "\r\n[09:05:07.1] ghi" {
		t.Fatalf("CRLF 后输出不对: %q", out)
	}
	// 连续空行不插戳
	out = string(b.Bake([]byte("\n\n\nxyz")))
	if out != "\n\n\n[09:05:07.1] xyz" {
		t.Fatalf("连续换行后输出不对: %q", out)
	}
	// 单独的 \r 也回到行首
	out = string(b.Bake([]byte("\rz")))
	if out != "\r[09:05:07.1] z" {
		t.Fatalf("单独 CR 后输出不对: %q", out)
	}
}

func TestBakerSplitCRLF(t *testing.T) {
	b := NewBaker(fixedClock(23, 59, 59, 9))
	b.SetEnabled(true)
	out := string(b.Bake([]byte("line1\r")))
	if out != "[23:59:59.9] line1\r" {
		t.Fatalf("CR 结尾输出不对: %q", out)
	}
	out = string(b.Bake([]byte("\nline2")))
	if out != "\n[23:59:59.9] line2" {
		t.Fatalf("跨块 CRLF 输出不对: %q", out)
	}
}

func TestBakerESCPrefix(t *testing.T) {
	b := NewBaker(fixedClock(0, 0, 0, 0))
	b.SetEnabled(true)
	out := string(b.Bake([]byte("\x1b[32mok\x1b[0m\n\x1b[31merr")))
	want := "[00:00:00.0] \x1b[32mok\x1b[0m\n[00:00:00.0] \x1b[31merr"
	if out != want {
		t.Fatalf("ESC 行首处理不对:\n got %q\nwant %q", out, want)
	}
}

func TestBakerToggleMidLine(t *testing.T) {
	b := NewBaker(fixedClock(12, 0, 0, 5))
	out := string(b.Bake([]byte("line1")))
	if out != "line1" {
		t.Fatalf("关闭时不改数据: %q", out)
	}
	b.SetEnabled(true)
	// 行中开启：不插戳
	out = string(b.Bake([]byte("-tail\nnext")))
	if out != "-tail\n[12:00:00.5] next" {
		t.Fatalf("行中开启后应下一行才插戳: %q", out)
	}
	b.SetEnabled(false)
	out = string(b.Bake([]byte(" more\nnext2")))
	if out != " more\nnext2" {
		t.Fatalf("行尾关闭后下一行不应插戳: %q", out)
	}
	b.SetEnabled(true)
	out = string(b.Bake([]byte("\nnext3")))
	if out != "\n[12:00:00.5] next3" {
		t.Fatalf("再次开启后下一行应插戳: %q", out)
	}
}

func TestBakerPrefixWidthAndRange(t *testing.T) {
	b := NewBaker(fixedClock(15, 42, 8, 7))
	b.SetEnabled(true)
	out := b.Bake([]byte("x"))
	if len(out) != TimeStampWidth+1 {
		t.Fatalf("前缀宽度应固定 13，实际总长 %d: %q", len(out), out)
	}
	if string(out[:TimeStampWidth]) != "[15:42:08.7] " {
		t.Fatalf("前缀格式不对: %q", out[:TimeStampWidth])
	}
}

func TestBakerDoesNotModifyInput(t *testing.T) {
	b := NewBaker(fixedClock(1, 2, 3, 4))
	b.SetEnabled(true)
	in := []byte("abc\ndef")
	cp := string(in)
	_ = b.Bake(in)
	if string(in) != cp {
		t.Fatalf("Bake 不应修改入参")
	}
}
