package logbuf

import (
	"bytes"
	"testing"
)

func TestControlStripperCrossChunk(t *testing.T) {
	raw := []byte("a\x1b[31mred\x1b[0m\tb\r\n\x1b]0;title\x07c\x1b(Bd\x00\x07\x1b7e")
	want := "ared\tb\r\ncde"
	if got := string(StripControl(raw)); got != want {
		t.Fatalf("StripControl 整块结果=%q，期望 %q", got, want)
	}
	// 逐字节喂入：跨块的 CSI/OSC/字符集/两字节 ESC 序列应被完整剥离
	var s ControlStripper
	var out bytes.Buffer
	for _, b := range raw {
		out.Write(s.Write([]byte{b}))
	}
	if got := out.String(); got != want {
		t.Fatalf("ControlStripper 跨块结果=%q，期望 %q", got, want)
	}
	// 任意切分点（把序列拆到两块）都必须与整块一致
	for cut := 1; cut < len(raw); cut++ {
		var cs ControlStripper
		got := string(cs.Write(raw[:cut])) + string(cs.Write(raw[cut:]))
		if got != want {
			t.Fatalf("切分点 %d 结果=%q，期望 %q", cut, got, want)
		}
	}
	// 空块不改变状态
	var cs ControlStripper
	_ = cs.Write(nil)
	if got := string(cs.Write([]byte("ok\x1b["))) + string(cs.Write(nil)) + string(cs.Write([]byte("1m!"))); got != "ok!" {
		t.Fatalf("空块/跨块 CSI 结果=%q", got)
	}
}
