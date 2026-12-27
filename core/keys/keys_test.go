package keys

import (
	"bytes"
	"strings"
	"testing"
)

func TestParseNamedAndLiteral(t *testing.T) {
	toks, err := Parse("a<enter><bs><tab><esc><space><up><down><left><right><home><end>")
	if err != nil {
		t.Fatal(err)
	}
	want := [][]byte{{'a'}, {'\r'}, {0x7f}, {'\t'}, {0x1b}, {' '}, []byte("\x1b[A"), []byte("\x1b[B"), []byte("\x1b[D"), []byte("\x1b[C"), []byte("\x1b[H"), []byte("\x1b[F")}
	if len(toks) != len(want) {
		t.Fatalf("tokens=%d want %d", len(toks), len(want))
	}
	for i := range want {
		if !bytes.Equal(toks[i], want[i]) {
			t.Fatalf("token %d = %q want %q", i, toks[i], want[i])
		}
	}
}

func TestParseFnAndEditKeys(t *testing.T) {
	toks, err := Parse("<insert><del><pgup><pgdn><f1><f4><f5><f12><app-up><app-down><app-left><app-right><app-home><app-end>")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"\x1b[2~", "\x1b[3~", "\x1b[5~", "\x1b[6~", "\x1bOP", "\x1bOS", "\x1b[15~", "\x1b[24~", "\x1bOA", "\x1bOB", "\x1bOD", "\x1bOC", "\x1bOH", "\x1bOF"}
	for i, w := range want {
		if string(toks[i]) != w {
			t.Fatalf("token %d = %q want %q", i, toks[i], w)
		}
	}
}

func TestParseModifiers(t *testing.T) {
	cases := map[string]string{
		"<c-c>":    "\x03",
		"<c-a>":    "\x01",
		"<c-v>":    "\x16",
		"<c-d>":    "\x04",
		"<c-z>":    "\x1a",
		"<c-[>":    "\x1b",
		"<c-\\>":   "\x1c",
		"<c-]>":    "\x1d",
		"<c-^>":    "\x1e",
		"<c-_>":    "\x1f",
		"<nul>":    "\x00",
		"<s-tab>":  "\x1b[Z",
		"<a-up>":   "\x1b[1;3A",
		"<c-up>":   "\x1b[1;5C",
		"<s-up>":   "\x1b[1;2A",
		"<c-s-up>": "\x1b[1;6A",
		"<s-del>":  "\x1b[3;2~",
		"<a-x>":    "\x1bx",
	}
	for in, want := range cases {
		if in == "<c-up>" {
			want = "\x1b[1;5A"
		}
		toks, err := Parse(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if len(toks) != 1 || string(toks[0]) != want {
			t.Fatalf("%s => %q (n=%d) want %q", in, toks[0], len(toks), want)
		}
	}
}

func TestParseLiteralAnglesAndUTF8(t *testing.T) {
	toks, err := Parse("<<x>>中文")
	if err != nil {
		t.Fatal(err)
	}
	if len(toks) != 6 {
		t.Fatalf("tokens=%d (%q)", len(toks), toks)
	}
	if string(toks[0]) != "<" || string(toks[1]) != "x" || string(toks[2]) != ">" || string(toks[3]) != ">" || string(toks[4]) != "中" || string(toks[5]) != "文" {
		t.Fatalf("unexpected %q", toks)
	}
	if _, err := Parse("<bogus>"); err == nil || !strings.Contains(err.Error(), "unknown key token: <bogus>") {
		t.Fatalf("err=%v", err)
	}
	if _, err := Parse("<c->"); err == nil {
		t.Fatal("expected error for <c->")
	}
}
