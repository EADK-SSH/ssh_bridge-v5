package share

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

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

func TestNormalizeRejectsTraversalAndBadPaths(t *testing.T) {
	bad := []string{
		"", ".", "..", "/etc/passwd", "//server/share", "a//b", "a/./b", "a/../b",
		`a\..\b`, "C:/Windows", "a\x00b", strings.Repeat("a", 4097),
		"%2e%2e%2fsecret", "%252e%252e%252fsecret", "a/%2e%2e/b",
	}
	for _, in := range bad {
		if got, err := Normalize(in); err == nil {
			t.Fatalf("Normalize(%q) 应拒绝，返回 %q", in, got)
		}
	}
	good := map[string]string{
		"a/b.txt":   "a/b.txt",
		`a\b\c.bin`: "a/b/c.bin",
		"中文/文件.md":  "中文/文件.md",
		"a.b.c":     "a.b.c",
	}
	for in, want := range good {
		got, err := Normalize(in)
		if err != nil || got != want {
			t.Fatalf("Normalize(%q)=%q,%v want %q", in, got, err, want)
		}
	}
	if runtime.GOOS == "windows" {
		for _, in := range []string{"CON", "dir/nul.txt", "file.", "a:b", "a?b"} {
			if got, err := Normalize(in); err == nil {
				t.Fatalf("Windows Normalize(%q) 应拒绝，返回 %q", in, got)
			}
		}
	}
}

func TestSafeUploadName(t *testing.T) {
	for _, in := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", "%2e%2e%2fetc", "dir/file.txt"} {
		if got, err := SafeUploadName(in); err == nil {
			t.Fatalf("SafeUploadName(%q) 应拒绝，返回 %q", in, got)
		}
	}
	for _, in := range []string{"a.bin", "中文 文件.txt", "normal-file_1.tar.gz"} {
		got, err := SafeUploadName(in)
		if err != nil || got != in {
			t.Fatalf("SafeUploadName(%q)=%q,%v", in, got, err)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := SafeUploadName("CON.txt"); err == nil {
			t.Fatal("Windows 保留名 CON.txt 应拒绝")
		}
	}
}

func TestResolveContainmentAndSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	f, err := New(root, "shared", true, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	abs, err := f.Resolve("dir/file.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(f.AbsRoot(), "dir", "file.txt")
	if abs != want {
		t.Fatalf("Resolve=%q want %q", abs, want)
	}
	if _, err := f.Resolve("", false); err == nil {
		t.Fatal("空路径在 allowRoot=false 时应拒绝")
	}
	if got, err := f.Resolve("", true); err != nil || got != f.AbsRoot() {
		t.Fatalf("Resolve(root)=%q,%v", got, err)
	}
	outside := t.TempDir()
	link := filepath.Join(f.AbsRoot(), "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前环境无法创建符号链接，跳过逃逸用例: %v", err)
	}
	if got, err := f.Resolve("escape/secret.txt", false); err == nil {
		t.Fatalf("符号链接逃逸应拒绝，返回 %q", got)
	}
	if !within(f.EffectiveRoot(), filepath.Join(f.EffectiveRoot(), "a", "b")) {
		t.Fatal("within 应接受根内路径")
	}
	if within(f.EffectiveRoot(), outside) {
		t.Fatal("within 应拒绝根外路径")
	}
}
