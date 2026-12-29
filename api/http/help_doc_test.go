package httpapi

import (
	"testing"

	"ssh-bridge-v5/api/schema"
)

// 验证帮助页平台信息由装配层/配置仓注入，不依赖宿主机运行时探测（设计 §3.7 平台隔离）。
func TestHelpPlatformInjection(t *testing.T) {
	cases := []struct {
		in       string
		wantOS   string
		wantCurl string
	}{
		{"windows", "Windows", "curl.exe"},
		{"linux", "Linux", "curl"},
		{"darwin", "macOS", "curl"},
		{"", "Linux", "curl"},
	}
	for _, tc := range cases {
		gotOS, gotCurl := helpPlatformDisplay(tc.in)
		if gotOS != tc.wantOS || gotCurl != tc.wantCurl {
			t.Fatalf("helpPlatformDisplay(%q)=(%q,%q)，期望 (%q,%q)", tc.in, gotOS, gotCurl, tc.wantOS, tc.wantCurl)
		}
	}

	store, err := schema.NewStore(t.TempDir(), schema.Env{OS: "windows", SerialDeviceDefault: "COM5"})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	s := New(Options{ListenAddr: "127.0.0.1:0", HTTPPort: 18081, Store: store, HostIP: "192.0.2.10"})
	if env := s.newHelpEnv("http://127.0.0.1:18081", map[string]any{}); env.OSName != "Windows" || env.Curl != "curl.exe" {
		t.Fatalf("未显式注入 OSName 时应回退 Store.Env().OS=windows，实际 %+v", env)
	}
	s.opts.OSName = "linux"
	if env := s.newHelpEnv("http://127.0.0.1:18081", map[string]any{}); env.OSName != "Linux" || env.Curl != "curl" {
		t.Fatalf("显式注入 OSName=linux 应覆盖 Store 环境，实际 %+v", env)
	}
}
