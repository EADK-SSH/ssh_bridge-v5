package httpapi

import (
	"strings"
	"testing"
)

func TestExecShellWrapperAddsNewlineBeforeMarker(t *testing.T) {
	marker := "end_cmd_deadbeef_0001"
	got := execShellWrapper("printf 68656c6c6f", marker)
	want := "printf 68656c6c6f; echo; echo " + marker
	if got != want {
		t.Fatalf("execShellWrapper=%q want %q", got, want)
	}
}

func TestExtractExecOutputKeepsNoTrailingNewlineOutput(t *testing.T) {
	marker := "end_cmd_deadbeef_0001"
	raw := "[root@opt-tl3588-ab ~]# printf 68656c6c6f; echo; echo " + marker + "\r\n" +
		"68656c6c6f\r\n" +
		"\r\n" +
		"[18:41:21.9] " + marker + "\r\n" +
		"[root@opt-tl3588-ab ~]# "
	out, found := extractExecOutput(raw, marker, "printf 68656c6c6f")
	if !found {
		t.Fatalf("marker not found in %q", raw)
	}
	if strings.TrimSpace(out) != "68656c6c6f" {
		t.Fatalf("output=%q want 68656c6c6f", out)
	}
}
