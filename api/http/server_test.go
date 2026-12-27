package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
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
}

func TestRouteRegistry(t *testing.T) {
	s := newTestServer()
	routes := s.Routes()
	if len(routes) != 2 {
		t.Fatalf("S-0 路由数应为 2，实际 %d: %v", len(routes), routes)
	}
	seen := map[string]bool{}
	for _, r := range routes {
		seen[r.Method+" "+r.Path] = true
	}
	for _, want := range []string{"GET /health", "GET /version"} {
		if !seen[want] {
			t.Fatalf("缺少路由 %s", want)
		}
	}
}
