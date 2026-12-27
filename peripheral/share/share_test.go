package share

import "testing"

func TestWindowsBadSegment(t *testing.T) {
	bad := []string{
		"a.bin::$DATA", "a.bin:stream", "CON", "nul", "Aux.txt", "COM1", "lpt9.log",
		"file.", "file ", "a<b", "a>b", `a"b`, "a|b", "a?b", "a*b", "a\x01b",
	}
	for _, s := range bad {
		if !windowsBadSegment(s) {
			t.Fatalf("windowsBadSegment(%q) 应为 true", s)
		}
	}
	good := []string{"a.bin", "normal-file_1.txt", "中文名.bin", "COM10", "CONSOLE.txt", "a.b.c"}
	for _, s := range good {
		if windowsBadSegment(s) {
			t.Fatalf("windowsBadSegment(%q) 应为 false", s)
		}
	}
}
