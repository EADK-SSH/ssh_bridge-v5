package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"
)

func newTestServer() *Server {
	return New(Options{
		ListenAddr:     "127.0.0.1:0",
		HTTPPort:       18081,
		InboundSSHPort: 2222,
		HostIP:         "192.0.2.10",
		BridgeCount:    func() int { return 0 },
		Now:            func() time.Time { return time.Unix(1798363815, 0) },
	})
}

func getJSON(t *testing.T, h http.Handler, method, path string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s %s 响应不是 JSON 对象: %q (err=%v)", method, path, rec.Body.String(), err)
	}
	return rec.Code, body
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// 对应 TC-BAS-001：/health 与 /version 同构且字段完整。
func TestHealthAndVersionIsomorphic(t *testing.T) {
	s := newTestServer()
	h := s.Handler()

	code1, health := getJSON(t, h, http.MethodGet, "/health")
	code2, ver := getJSON(t, h, http.MethodGet, "/version")
	if code1 != 200 || code2 != 200 {
		t.Fatalf("状态码 health=%d version=%d", code1, code2)
	}
	k1, k2 := sortedKeys(health), sortedKeys(ver)
	if len(k1) != len(k2) {
		t.Fatalf("字段数不同: %v vs %v", k1, k2)
	}
	for i := range k1 {
		if k1[i] != k2[i] {
			t.Fatalf("字段集合不同: %v vs %v", k1, k2)
		}
	}
	wantKeys := []string{
		"api_enabled", "bridge_count", "build_utc", "contact", "display_name", "expire_days",
		"expire_utc", "expired", "host_ip", "http_port", "inbound_ssh_port", "inbound_ssh_shared",
		"ok", "product", "releases", "tool", "version",
	}
	if len(k1) != len(wantKeys) {
		t.Fatalf("字段集合=%v, want=%v", k1, wantKeys)
	}
	for i := range wantKeys {
		if k1[i] != wantKeys[i] {
			t.Fatalf("字段集合=%v, want=%v", k1, wantKeys)
		}
	}
	if health["ok"] != true || health["tool"] != "ssh-bridge" || health["api_enabled"] != true || health["expired"] != false {
		t.Fatalf("基础布尔字段不符: %v", health)
	}
	if health["http_port"] != float64(18081) || health["inbound_ssh_port"] != float64(2222) || health["bridge_count"] != float64(0) || health["expire_days"] != float64(180) {
		t.Fatalf("数值字段不符: %v", health)
	}
	if health["inbound_ssh_shared"] != true || health["host_ip"] != "192.0.2.10" {
		t.Fatalf("共享网关/主机 IP 字段不符: %v", health)
	}
	if health["version"] != "dev-unknown" {
		t.Fatalf("默认应为开发构建版本 dev-unknown，实际 %v", health["version"])
	}
}

func TestUnknownPathAndMethod(t *testing.T) {
	s := newTestServer()
	h := s.Handler()

	code, body := getJSON(t, h, http.MethodGet, "/definitely-not-exist")
	if code != 404 || body["error"] == nil || body["error"] == "" {
		t.Fatalf("未知路径应 404 + error，实际 %d %v", code, body)
	}
	code, body = getJSON(t, h, http.MethodPost, "/health")
	if code != 405 || body["error"] == nil || body["error"] == "" {
		t.Fatalf("错误方法应 405 + error，实际 %d %v", code, body)
	}
	// 带请求体的 404/405：处理器必须排空请求体后再回响应（Windows 上不排空会 RST/10054）
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/definitely-not-exist", 404},
		{http.MethodPost, "/health", 405},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"a":1}`))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var m map[string]any
		if rec.Code != tc.want || json.Unmarshal(rec.Body.Bytes(), &m) != nil || m["error"] == nil {
			t.Fatalf("%s %s 带体应 %d + JSON error，实际 %d %q", tc.method, tc.path, tc.want, rec.Code, rec.Body.String())
		}
		// 请求体应已被读完（可在复用连接上继续读）
		if n, _ := io.Copy(io.Discard, req.Body); n != 0 {
			t.Fatalf("%s %s 处理器应已排空请求体，剩余 %d 字节", tc.method, tc.path, n)
		}
	}
}

// 117 个固定 method+path 处理器：覆盖设计 §4.3 固定入口（9 个 /agent-help/*.md|py
// 静态帮助入口由 D3–D5 动态处理器承接，不重复固定注册），并含 2 个 /share/tools/* 工具下载扩展别名。
func TestRouteRegistry(t *testing.T) {
	s := newTestServer()
	routes := s.Routes()
	seen := map[string]bool{}
	for _, r := range routes {
		seen[r.Method+" "+r.Path] = true
	}
	want := []string{
		"GET /health", "GET /version", "GET /status", "GET /operations",
		"GET /config/schema", "GET /config/full", "POST /config/full",
		"GET /config/basic", "POST /config/basic", "POST /reload", "GET /api/help",
		// S-2 新增通道与串口控制路由
		"GET /serial/ports", "POST /serial/open", "POST /serial/close", "POST /serial/break",
		"POST /serial/configure", "POST /serial/lines", "POST /channel/configure",
		"POST /reconnect", "POST /write", "POST /command", "POST /command_block",
		"GET /channel/stats",
		// S-3 新增日志完整面路由
		"GET /log", "POST /log/clear", "GET /log/download", "GET /agent/log",
		"POST /agent/mark", "POST /log/disk", "GET /ws/log",
		// S-4 新增锁/探测/等待/序列/时间线/通道增删改路由
		"POST /lock", "POST /unlock", "GET /agent/probe", "GET /agent/state", "GET /agent/context",
		"POST /agent/exec", "POST /send_keys", "POST /wait", "POST /expect",
		"GET /events", "GET /boards", "POST /boards",
		// S-7 新增设备控制面路由
		"GET /actions", "POST /action", "GET /relays", "POST /relays", "GET /relay-actions",
		// S-5 新增终端/Web UI/偏好/反馈/帮助操作与页面路由
		"POST /resize", "GET /ui_settings", "POST /ui_settings", "POST /feedback",
		"POST /agent/pause",
		"GET /agent-help", "GET /docs", "GET /help",
		"GET /", "GET /config", "GET /tftp", "GET /tftp/", "GET /share", "GET /share/",
		"GET /nfs", "GET /nfs/", "GET /tcp-forward", "GET /tcp-forward/", "GET /tcp_forward",
		"GET /tcp_forward/", "GET /tunnel", "GET /tunnel/", "GET /relay", "GET /relay/",
		"GET /board-actions", "GET /board-actions/", "GET /button-script", "GET /button-script/",
		"GET /button-script.html",
		// S-8 新增文件与网络服务路由
		"GET /agent/scan",
		"GET /tftp/status", "GET /tftp/ips", "GET /tftp/config", "POST /tftp/config",
		"GET /tftp/files", "GET /tftp/abspath", "POST /tftp/mkdir", "POST /tftp/upload",
		"GET /tftp/download", "GET /tftp/md5", "POST /tftp/delete", "POST /tftp/rename",
		"POST /share/upload",
		"GET /nfs/status", "GET /nfs/config", "POST /nfs/config",
		"GET /tcp_forward/status", "GET /tcp_forward/config", "POST /tcp_forward/config", "GET /tcp_forward/map",
		"GET /share/tools/eadk_board.md", "GET /share/tools/eadk_board.py",
		"GET /tcp-forward/status", "GET /tcp-forward/config", "POST /tcp-forward/config", "GET /tcp-forward/map",
		// S-9 新增发文件 / Tunnel / 自升级 / Link 配置路由
		"POST /send_file", "GET /send_file/progress", "POST /xmodem", "GET /xmodem/progress",
		"POST /link/configure", "POST /system/update", "GET /system/update/status",
		"GET /tunnel/config", "POST /tunnel/config", "GET /tunnel/status", "POST /tunnel/start", "POST /tunnel/stop",
		// S-10 收口：延迟埋点与兼容别名
		"GET /lat", "GET /lat/reset", "GET /share/abspath", "POST /tftp/upload_multi",
	}
	if len(routes) != len(want) {
		t.Fatalf("路由数应为 %d，实际 %d: %v", len(want), len(routes), routes)
	}
	for _, w := range want {
		if !seen[w] {
			t.Fatalf("缺少路由 %s", w)
		}
	}
}
