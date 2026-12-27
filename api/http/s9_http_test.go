package httpapi

import "testing"

func TestValidUpdateChannel(t *testing.T) {
	okCases := []string{"", "stable", "beta-1", "dev_2", "A0-z_9"}
	for _, s := range okCases {
		if !validUpdateChannel(s) {
			t.Fatalf("validUpdateChannel(%q) 应为 true", s)
		}
	}
	badCases := []string{"../evil", "a/b", "a b", "a?b", "版本", "x\ny", string(make([]byte, 65))}
	for _, s := range badCases {
		if validUpdateChannel(s) {
			t.Fatalf("validUpdateChannel(%q) 应为 false", s)
		}
	}
	long := ""
	for i := 0; i < 65; i++ {
		long += "a"
	}
	if validUpdateChannel(long) {
		t.Fatal("超过 64 字符的 channel 应被拒绝")
	}
}
