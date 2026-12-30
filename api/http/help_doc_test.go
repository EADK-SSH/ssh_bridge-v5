package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/service/device"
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
	if env := s.newHelpEnv("http://127.0.0.1:18081", map[string]any{}); env.OSName != "Windows" || env.Curl != "curl.exe" || env.Python != "python" {
		t.Fatalf("未显式注入 OSName 时应回退 Store.Env().OS=windows，实际 %+v", env)
	}
	s.opts.OSName = "linux"
	if env := s.newHelpEnv("http://127.0.0.1:18081", map[string]any{}); env.OSName != "Linux" || env.Curl != "curl" || env.Python != "python3" {
		t.Fatalf("显式注入 OSName=linux 应覆盖 Store 环境，实际 %+v", env)
	}
}

func newHelpTestServer(t *testing.T) *Server {
	t.Helper()
	store, err := schema.NewStore(t.TempDir(), schema.Env{OS: "windows", SerialDeviceDefault: "COM5"})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	s := New(Options{ListenAddr: "127.0.0.1:0", HTTPPort: 18081, Store: store, HostIP: "192.0.2.10"})
	return s
}

func renderHelpChannel(t *testing.T, s *Server, c helpChannelInfo) string {
	t.Helper()
	snap := s.opts.Store.Snapshot()
	channels := []helpChannelInfo{c}
	return s.buildChannelMarkdown(s.Operations(), channels, snap, c.Name, "http://127.0.0.1:18081", true)
}

func TestHelpBrowserNavigationStandaloneDocument(t *testing.T) {
	s := newHelpTestServer(t)
	s.opts.ShellHTML = func() string {
		return `<!doctype html><html><body><div id="sidebar" class="sidebar"></div><div id="page-root"></div><p>SPA</p></body></html>`
	}
	h := s.Handler()
	for _, path := range []string{"/agent-help", "/help", "/docs"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:39281"
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Upgrade-Insecure-Requests", "1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 浏览器导航状态=%d body=%s", path, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		if !strings.Contains(body, `<div class="wrap">`) || !strings.Contains(body, "Agent 控制手册") {
			t.Fatalf("%s 应返回独立纯文档 HTML，实际前缀=%q", path, body[:minInt(len(body), 200)])
		}
		for _, forbidden := range []string{`id="sidebar"`, `id="page-root"`, `class="sidebar"`, "v4-help-bar", "v4-help-toolbar"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("%s 不应包含 Web SPA 外壳标记 %q", path, forbidden)
			}
		}
		// Agent/curl 默认仍是 Markdown。
		req2 := httptest.NewRequest(http.MethodGet, path, nil)
		rec2 := httptest.NewRecorder()
		h.ServeHTTP(rec2, req2)
		if ct := rec2.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") || strings.Contains(rec2.Body.String(), "<div class=\"wrap\">") {
			t.Fatalf("%s 无 Accept 应返回纯 Markdown，实际 Content-Type=%q body=%q", path, ct, rec2.Body.String()[:minInt(rec2.Body.Len(), 80)])
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func TestHelpGeneratedJSONTypesAndCompleteness(t *testing.T) {
	s := newHelpTestServer(t)
	serial := helpChannelInfo{
		Name: "SER_A", Kind: "serial", Key: "board", Detail: "COM7@115200", User: "root",
		State: "shell", Term: "80x24", Buttons: []string{"reboot"},
		ButtonsFull: []device.Button{{ID: "reboot", Label: "重启", Enable: true, Backend: "commands"}},
	}
	md := renderHelpChannel(t, s, serial)
	for _, bad := range []string{
		`"ttl_ms":"`, `"timeout":"`, `"duration":"`, `"interval":"`, `"idle_ms":"`, `"min_bytes":"`,
		`"timeout_ms":"`, `"rows":"`, `"cols":"`, `"target_port":"`, `"baudrate":"`, "{{", "<板名>", "<link名>",
	} {
		if strings.Contains(md, bad) {
			t.Fatalf("串口单板手册不应出现 %q", bad)
		}
	}
	for _, want := range []string{
		`"ttl_ms":3600000`, `"idle_ms":300`, `"min_bytes":1`, `"timeout_ms":30000`,
		`"timeout":60`, `"duration":8`, `"interval":0.05`, `"timeout":3`,
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("串口单板手册缺少 %q", want)
		}
	}
	for _, want := range []string{
		"/agent/probe", "/agent/state", "/agent/context", "/channel/stats", "/events?channel=SER_A",
		"/agent/mark", "/agent/log", "/log/disk", "/log/download", "/agent/exec", "/command_block",
		"/lock", "/unlock", "/wait", "/expect", "/send_keys", `<up><down><left><right>`, `<c-c>`, `<ctrl+c>`,
		"/write", "/channel/configure", "/serial/open", "/serial/close", "/serial/configure",
		"/serial/lines", "/serial/break", "/reconnect", "/resize", "stty cols 80 rows 24",
		"/tftp/upload", "/share/upload", "/tftp/mkdir", "/tftp/rename", "/tftp/delete", "/tftp/md5", "/tftp/abspath",
		"/send_file", `"base64":"<BASE64>"`, `"protocol":"ymodem"`, `"timeout_ms":300000`, "/send_file/progress",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("串口单板手册缺少 %q", want)
		}
	}
	if strings.Contains(md, "/link/configure -H") || strings.Contains(md, `"link":"SER_A"`) {
		t.Fatalf("串口单板手册不应生成 link 写命令")
	}

	ssh := helpChannelInfo{
		Name: "SSH_A", Kind: "ssh", Key: "link", Detail: "172.16.22.8:22", User: "root",
		State: "shell", Term: "80x24",
	}
	smd := renderHelpChannel(t, s, ssh)
	for _, want := range []string{
		"/link/configure", `"target_host":"172.16.22.8"`, `"target_port":22`, "/resize", `"cols":120`, `"rows":36`,
		"/channel/configure", "/reconnect", "scp ./Image root@172.16.22.8:/tmp/Image",
		"/tftp/upload", "/share/upload", "/wait", "/expect", "/channel/stats",
	} {
		if !strings.Contains(smd, want) {
			t.Fatalf("SSH 单板手册缺少 %q", want)
		}
	}
	for _, bad := range []string{`"ttl_ms":"`, `"timeout":"`, "{{", "<板名>"} {
		if strings.Contains(smd, bad) {
			t.Fatalf("SSH 单板手册不应出现 %q", bad)
		}
	}
	for _, badPath := range []string{"/serial/open\n", "/serial/close\n", "/serial/configure\n", "/serial/lines\n", "/serial/break\n", "/send_file\n"} {
		if strings.Contains(smd, badPath) {
			t.Fatalf("SSH 单板手册不应生成串口命令 %q", strings.TrimSpace(badPath))
		}
	}
}

func TestHelpGlobalTemplateAccuracy(t *testing.T) {
	s := newHelpTestServer(t)
	md := s.buildHelpMarkdownOpts(s.Operations(), "", "http://127.0.0.1:18081", true)
	if strings.Contains(md, `"ttl_ms":"`) || strings.Contains(md, `"idle_ms":"`) {
		t.Fatalf("全局手册生成的 JSON 数字字段不应加引号")
	}
	for _, want := range []string{
		`"base64":"<文件内容的BASE64>"`, "没有本地 `path` 字段", "/resize", "window-change",
		"`/expect` 会按步骤发送文本/按键并过锁校验", "timed_out:true",
		"`<ctrl+c>`", "256 字节", "CLI 未封装", "/agent/context?board=<板名>&lines=40", "last_nonempty_line",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("全局手册缺少/不符合口径 %q", want)
		}
	}
	for _, bad := range []string{`"path":"<本地文件路径>"`, "超时返回 409 细节", "discover/lock/unlock", "注意 V5 是 `c-`，不是 `ctrl+`"} {
		if strings.Contains(md, bad) {
			t.Fatalf("全局手册仍含错误口径 %q", bad)
		}
	}
}

func TestHelpLoginCandidatesPerChannel(t *testing.T) {
	snap := map[string]any{
		"default": map[string]any{"login_credentials": []any{map[string]any{"username": "root", "password": "secret"}}},
		"boards":  map[string]any{"SER_A": map[string]any{"target_username": "serialuser", "target_password": "spass"}},
		"ssh":     map[string]any{"SSH_A": map[string]any{"target_username": "sshuser", "target_password": "hpass"}},
	}
	ser := helpLoginCandidates(snap, "SER_A")
	for _, want := range []string{"通道 `SER_A`（boards）", "`serialuser`", "default.login_credentials[0]", "已配置，本页不回显"} {
		if !strings.Contains(ser, want) {
			t.Fatalf("串口候选缺少 %q:\n%s", want, ser)
		}
	}
	if strings.Contains(ser, "spass") || strings.Contains(ser, "secret") {
		t.Fatalf("登录候选页不应回显明文密码")
	}
	ssh := helpLoginCandidates(snap, "SSH_A")
	for _, want := range []string{"通道 `SSH_A`（ssh）", "`sshuser`", "default.login_credentials[0]"} {
		if !strings.Contains(ssh, want) {
			t.Fatalf("SSH 候选缺少 %q（修前 boards 不存在会 break 漏掉 ssh）:\n%s", want, ssh)
		}
	}
}

// 生成的手册中，同一种功能的指令示例只能保留一条：同一命令行不得重复，
// 同一 (method, path) 的 curl 示例也不得重复（send_keys 的单发/轮询属于不同模式，
// action 的不同按钮 id 属于不同按钮，单独区分）。
func TestHelpNoDuplicateCommandExamples(t *testing.T) {
	s := newHelpTestServer(t)
	serial := helpChannelInfo{
		Name: "SER_A", Kind: "serial", Key: "board", Detail: "COM7@115200", User: "root",
		State: "shell", Term: "80x24", Buttons: []string{"reboot"},
		ButtonsFull: []device.Button{{ID: "reboot", Label: "重启", Enable: true, Backend: "commands"}},
	}
	ssh := helpChannelInfo{
		Name: "SSH_A", Kind: "ssh", Key: "link", Detail: "172.16.22.8:22", User: "root",
		State: "shell", Term: "80x24",
	}
	docs := map[string]string{
		"global": s.buildHelpMarkdownOpts(s.Operations(), "", "http://127.0.0.1:18081", true),
		"serial": renderHelpChannel(t, s, serial),
		"ssh":    renderHelpChannel(t, s, ssh),
	}
	cmdPrefixes := []string{"curl ", "curl.exe ", "python eadk_board.py ", "python3 eadk_board.py ", "ssh ", "scp ", "wget ", "mount ",
		"setenv ", "tftp ", "booti ", "base64 ", "echo ", "ping "}
	for name, md := range docs {
		seenLine := map[string]bool{}
		seenOp := map[string]bool{}
		for _, raw := range strings.Split(md, "\n") {
			line := strings.TrimSpace(raw)
			if line == "" || strings.HasPrefix(line, "|") {
				continue
			}
			isCmd := false
			for _, p := range cmdPrefixes {
				if strings.HasPrefix(line, p) {
					isCmd = true
					break
				}
			}
			if !isCmd {
				continue
			}
			if seenLine[line] {
				t.Errorf("%s 手册存在重复命令行: %s", name, line)
				continue
			}
			seenLine[line] = true
			if !(strings.HasPrefix(line, "curl ") || strings.HasPrefix(line, "curl.exe ")) {
				continue
			}
			key := helpCurlOpKey(line)
			if key == "" {
				continue
			}
			if strings.HasSuffix(key, "/send_keys") && strings.Contains(line, `"duration"`) {
				key += "#poll"
			}
			if strings.HasSuffix(key, "/action") {
				if i := strings.Index(line, `"id":"`); i >= 0 {
					rest := line[i+6:]
					if j := strings.Index(rest, `"`); j > 0 {
						key += "#" + rest[:j]
					}
				}
			}
			if seenOp[key] {
				t.Errorf("%s 手册存在同功能重复指令 %s: %s", name, key, line)
				continue
			}
			seenOp[key] = true
		}
	}
}

func helpCurlOpKey(line string) string {
	method := "GET"
	if i := strings.Index(line, " -X "); i >= 0 {
		rest := strings.TrimSpace(line[i+4:])
		if j := strings.IndexAny(rest, " \t"); j > 0 {
			method = rest[:j]
		} else if rest != "" {
			method = rest
		}
	}
	i := strings.Index(line, "http://")
	if i < 0 {
		i = strings.Index(line, "https://")
	}
	if i < 0 {
		return ""
	}
	rest := line[i:]
	if j := strings.IndexAny(rest, "\" \t"); j > 0 {
		rest = rest[:j]
	}
	path := rest
	if j := strings.IndexAny(path, "?#"); j >= 0 {
		path = path[:j]
	}
	if k := strings.Index(path, "://"); k >= 0 {
		hostRest := path[k+3:]
		if j := strings.Index(hostRest, "/"); j >= 0 {
			path = hostRest[j:]
		} else {
			path = "/"
		}
	}
	return method + " " + path
}
