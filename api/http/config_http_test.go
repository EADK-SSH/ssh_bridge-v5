package httpapi

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ssh-bridge-v5/api/schema"
)

func statFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:]), nil
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写文件 %s 失败: %v", path, err)
	}
}

func newStoreServer(t *testing.T) (*Server, *schema.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := schema.NewStore(dir, schema.Env{OS: "windows", SerialDeviceDefault: "COM5"})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	s := New(Options{
		ListenAddr:     "127.0.0.1:0",
		HTTPPort:       18081,
		InboundSSHPort: 2222,
		HostIP:         "192.0.2.10",
		HostIPFn: func() string {
			if ip := store.AgentNetHostIP(); ip != "" {
				return ip
			}
			return "192.0.2.10"
		},
		Store: store,
		Now:   func() time.Time { return time.Unix(1798363815, 0).UTC() },
	})
	return s, store, dir
}

func doReq(t *testing.T, h http.Handler, method, path, body, contentType string) (int, map[string]any, http.Header) {
	t.Helper()
	var rd *bytes.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	ct := rec.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("%s %s Content-Type=%q 期望 JSON", method, path, ct)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%s %s 响应不是 JSON 对象: %q", method, path, rec.Body.String())
	}
	return rec.Code, m, rec.Header()
}

func TestStatusEndpoint(t *testing.T) {
	s, _, _ := newStoreServer(t)
	h := s.Handler()
	code, body, _ := doReq(t, h, "GET", "/status", "", "")
	if code != 200 {
		t.Fatalf("/status 状态码=%d", code)
	}
	for _, k := range []string{"http_port", "bridge_count", "boards", "bridges"} {
		if _, ok := body[k]; !ok {
			t.Fatalf("/status 缺少字段 %s: %v", k, body)
		}
	}
	if _, ok := body["view"]; ok {
		t.Fatalf("无 view 参数时不应返回 view 字段")
	}
	if body["http_port"] != float64(18081) || body["bridge_count"] != float64(0) {
		t.Fatalf("/status 数值不对: %v", body)
	}
	code, body, _ = doReq(t, h, "GET", "/status?view=agent", "", "")
	if code != 200 || body["view"] != "agent" {
		t.Fatalf("/status?view=agent 应带 view=agent: %d %v", code, body)
	}
	code, body, _ = doReq(t, h, "GET", "/status?board=nope", "", "")
	if code != 404 || body["error"] != "channel not found" {
		t.Fatalf("未知通道应 404 channel not found: %d %v", code, body)
	}
	code, _, _ = doReq(t, h, "GET", "/status?link=nope", "", "")
	if code != 404 {
		t.Fatalf("/status?link=nope 应 404，实际 %d", code)
	}
	code, body, _ = doReq(t, h, "GET", "/status?board=a&link=b", "", "")
	if code != 400 || body["error"] != "board or link required" {
		t.Fatalf("同时给 board/link 应 400: %d %v", code, body)
	}
	code, body, _ = doReq(t, h, "POST", "/status", "", "")
	if code != 405 || body["error"] != "method not allowed" {
		t.Fatalf("POST /status 应 405: %d %v", code, body)
	}
}

func TestOperationsAndAPIHelp(t *testing.T) {
	s, _, _ := newStoreServer(t)
	h := s.Handler()
	code, body, _ := doReq(t, h, "GET", "/operations", "", "")
	if code != 200 {
		t.Fatalf("/operations 状态码=%d", code)
	}
	ops, ok := body["operations"].([]any)
	if !ok || len(ops) == 0 {
		t.Fatalf("/operations 必须返回对象包裹数组: %v", body)
	}
	if len(ops) != 80 {
		t.Fatalf("/operations 操作数应为设计基线 80，实际 %d", len(ops))
	}
	names := map[string]bool{}
	for _, o := range ops {
		m := o.(map[string]any)
		for _, k := range []string{"name", "method", "path", "description", "auth"} {
			if _, ok := m[k]; !ok {
				t.Fatalf("操作缺少字段 %s: %v", k, m)
			}
		}
		names[m["name"].(string)] = true
	}
	for _, want := range []string{"status", "operations", "config_full", "config_basic", "reload", "api_help", "health"} {
		if !names[want] {
			t.Fatalf("/operations 缺少操作 %s: %v", want, names)
		}
	}
	code, helpBody, _ := doReq(t, h, "GET", "/api/help", "", "")
	if code != 200 || helpBody["ok"] != true {
		t.Fatalf("/api/help 响应不对: %d %v", code, helpBody)
	}
	if helpBody["product"] == "" || helpBody["version"] == "" || helpBody["base_url"] == "" {
		t.Fatalf("/api/help 缺少基础字段: %v", helpBody)
	}
	helpOps, _ := helpBody["operations"].([]any)
	if len(helpOps) != len(ops) {
		t.Fatalf("/api/help 操作数=%d 应与 /operations 的 %d 一致", len(helpOps), len(ops))
	}
	exs, _ := helpBody["examples"].([]any)
	if len(exs) != len(ops) {
		t.Fatalf("/api/help examples 数=%d 期望 %d", len(exs), len(ops))
	}
	for _, e := range exs {
		em := e.(map[string]any)
		if !strings.HasPrefix(em["curl"].(string), "curl ") {
			t.Fatalf("example 应为可复制 curl: %v", em)
		}
	}
	// /api/help 必须有 health 且 auth=none，其它为 bearer
	for _, o := range helpOps {
		om := o.(map[string]any)
		if om["name"] == "health" && om["auth"] != "none" {
			t.Fatalf("health 的 auth 应为 none: %v", om)
		}
		if om["name"] != "health" && om["auth"] != "bearer" {
			t.Fatalf("%s 的 auth 应为 bearer: %v", om["name"], om)
		}
	}
}

func TestConfigSchemaEndpoint(t *testing.T) {
	s, _, _ := newStoreServer(t)
	h := s.Handler()
	code, body, _ := doReq(t, h, "GET", "/config/schema", "", "")
	if code != 200 {
		t.Fatalf("/config/schema 状态码=%d", code)
	}
	groups, ok := body["groups"].([]any)
	if !ok || len(groups) != 15 {
		t.Fatalf("groups 数=%d 期望 15", len(groups))
	}
	var order []string
	total := 0
	for _, g := range groups {
		gm := g.(map[string]any)
		order = append(order, gm["group"].(string))
		if gm["label"] == "" {
			t.Fatalf("group %v 缺 label", gm["group"])
		}
		fields := gm["fields"].([]any)
		total += len(fields)
		for _, f := range fields {
			fm := f.(map[string]any)
			for _, k := range []string{"path", "type", "default", "min", "max", "enum", "sensitive", "restart", "label", "help"} {
				if _, ok := fm[k]; !ok {
					t.Fatalf("字段 %v 缺少元数据 %s", fm["path"], k)
				}
			}
		}
	}
	wantOrder := []string{"default", "web", "agent", "inbound_ssh", "tftp", "nfs", "board_net", "agent_net",
		"tcp_forward", "tunnel", "share", "discovery", "relays", "boards", "ssh"}
	for i := range wantOrder {
		if order[i] != wantOrder[i] {
			t.Fatalf("groups 顺序不对: %v", order)
		}
	}
	if total < 100 {
		t.Fatalf("字段总数=%d 明显偏少", total)
	}
	// 重复请求字节级稳定
	_, _, _ = doReq(t, h, "GET", "/config/schema", "", "")
	req := httptest.NewRequest("GET", "/config/schema", nil)
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, req)
	req2 := httptest.NewRequest("GET", "/config/schema", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec1.Body.String() != rec2.Body.String() {
		t.Fatalf("/config/schema 重复请求应字节级稳定")
	}
	// GET /config/full 默认值与 schema 默认值一致（抽查）
	_, full, _ := doReq(t, h, "GET", "/config/full", "", "")
	def, _ := full["default"].(map[string]any)
	if def["http_port"] != float64(18081) || def["buffer_size"] != float64(1048576) {
		t.Fatalf("/config/full 默认值不对: %v", def)
	}
}

func TestConfigFullRoundTripAndValidation(t *testing.T) {
	s, store, dir := newStoreServer(t)
	h := s.Handler()

	code, full, _ := doReq(t, h, "GET", "/config/full", "", "")
	if code != 200 || full["default"] == nil || full["web"] == nil || full["tcp_forward"] == nil {
		t.Fatalf("GET /config/full 应返回完整配置: %d", code)
	}
	// 修改一个合法字段 + 未知键 + 旧顶层字段
	full["x_custom"] = map[string]any{"keep": float64(1)}
	full["powershell"] = map[string]any{"legacy": true}
	full["telnet"] = map[string]any{"port": float64(23)}
	full["relay_devices"] = []any{"old"}
	def := full["default"].(map[string]any)
	def["alias"] = "cfg-alias"
	data, _ := json.Marshal(full)
	code, resp, _ := doReq(t, h, "POST", "/config/full", string(data), "application/json")
	if code != 200 || resp["ok"] != true {
		t.Fatalf("POST /config/full 失败: %d %v", code, resp)
	}
	if _, has := resp["reload_hint"]; has {
		t.Fatalf("仅改 alias 不应有 reload_hint: %v", resp)
	}
	// 落盘并保留未知键
	_, got, _ := doReq(t, h, "GET", "/config/full", "", "")
	if got["x_custom"] == nil || got["powershell"] == nil || got["telnet"] == nil || got["relay_devices"] == nil {
		t.Fatalf("未知键/旧顶层字段应保留: %v", got)
	}
	if got["default"].(map[string]any)["alias"] != "cfg-alias" {
		t.Fatalf("alias 未更新")
	}
	if _, err := statFile(dir + "/config.json"); err != nil {
		t.Fatalf("config.json 应已写盘: %v", err)
	}
	// {raw: "<JSON 字符串>"}
	full["default"].(map[string]any)["alias"] = "raw-alias"
	raw, _ := json.Marshal(full)
	body, _ := json.Marshal(map[string]any{"raw": string(raw)})
	code, resp, _ = doReq(t, h, "POST", "/config/full", string(body), "application/json")
	if code != 200 || resp["ok"] != true {
		t.Fatalf("{raw: string} 失败: %d %v", code, resp)
	}
	_, got, _ = doReq(t, h, "GET", "/config/full", "", "")
	if got["default"].(map[string]any)["alias"] != "raw-alias" {
		t.Fatalf("{raw: string} 未生效")
	}
	// {raw: <对象>}
	full["default"].(map[string]any)["alias"] = "raw-obj-alias"
	body, _ = json.Marshal(map[string]any{"raw": full})
	code, _, _ = doReq(t, h, "POST", "/config/full", string(body), "application/json")
	if code != 200 {
		t.Fatalf("{raw: object} 失败: %d", code)
	}
	_, got, _ = doReq(t, h, "GET", "/config/full", "", "")
	if got["default"].(map[string]any)["alias"] != "raw-obj-alias" {
		t.Fatalf("{raw: object} 未生效")
	}
	// raw 非法 JSON
	code, resp, _ = doReq(t, h, "POST", "/config/full", `{"raw":"{not json"}`, "application/json")
	if code != 400 || resp["error"] != "invalid json" {
		t.Fatalf("raw 非法 JSON 应 400 invalid json: %d %v", code, resp)
	}
	// 请求体语法错误 / 非对象
	code, resp, _ = doReq(t, h, "POST", "/config/full", `{oops`, "application/json")
	if code != 400 || resp["error"] != "invalid json" {
		t.Fatalf("语法错误应 400 invalid json: %d %v", code, resp)
	}
	code, resp, _ = doReq(t, h, "POST", "/config/full", `[1,2]`, "application/json")
	if code != 400 || resp["error"] != "invalid json" {
		t.Fatalf("非对象应 400 invalid json: %d %v", code, resp)
	}
	// 字段非法：400 + 字段路径 + 不写盘不生效
	before, _ := statFile(dir + "/config.json")
	full["default"].(map[string]any)["http_port"] = float64(70000)
	body, _ = json.Marshal(full)
	code, resp, _ = doReq(t, h, "POST", "/config/full", string(body), "application/json")
	if code != 400 || !strings.Contains(resp["error"].(string), "default.http_port") || resp["field"] != "default.http_port" {
		t.Fatalf("非法端口应 400 字段级错误: %d %v", code, resp)
	}
	after, _ := statFile(dir + "/config.json")
	if before != after {
		t.Fatalf("校验失败不应改动 config.json")
	}
	// 类型错误（合法 JSON）
	full["default"].(map[string]any)["http_port"] = "abc"
	body, _ = json.Marshal(full)
	code, resp, _ = doReq(t, h, "POST", "/config/full", string(body), "application/json")
	if code != 400 || resp["field"] != "default.http_port" {
		t.Fatalf("类型错误应 400 default.http_port: %d %v", code, resp)
	}
	// 修改 http_port 返回 reload_hint
	full["default"].(map[string]any)["http_port"] = float64(19000)
	body, _ = json.Marshal(full)
	code, resp, _ = doReq(t, h, "POST", "/config/full", string(body), "application/json")
	if code != 200 || resp["reload_hint"] == nil {
		t.Fatalf("改 http_port 应返回 reload_hint: %d %v", code, resp)
	}
	_, got, _ = doReq(t, h, "GET", "/config/full", "", "")
	if got["web"].(map[string]any)["port"] != float64(19000) {
		t.Fatalf("http_port 应同步 web.port: %v", got["web"])
	}
	_ = store
	// 方法不允许
	code, resp, _ = doReq(t, h, "PUT", "/config/full", "{}", "application/json")
	if code != 405 || resp["error"] != "method not allowed" {
		t.Fatalf("PUT /config/full 应 405: %d %v", code, resp)
	}
}

func TestConfigBasicEndpoint(t *testing.T) {
	s, store, _ := newStoreServer(t)
	h := s.Handler()
	code, b, _ := doReq(t, h, "GET", "/config/basic", "", "")
	if code != 200 || b["ok"] != true {
		t.Fatalf("GET /config/basic 失败: %d %v", code, b)
	}
	wantKeys := []string{"ok", "config_path", "work_dir_cfg", "log_dir_cfg", "work_dir", "log_dir",
		"http_port", "inbound_ssh", "nav_open", "alias", "auto_discover_serial", "auto_follow_active",
		"board_net", "agent_net", "raw_config"}
	for _, k := range wantKeys {
		if _, ok := b[k]; !ok {
			t.Fatalf("GET /config/basic 缺少字段 %s", k)
		}
	}
	if b["http_port"] != float64(18081) || b["nav_open"] != "same" || b["work_dir_cfg"] != "./" || b["log_dir_cfg"] != "logs" {
		t.Fatalf("基础视图默认值不对: %v", b)
	}
	in := b["inbound_ssh"].(map[string]any)
	if in["enable"] != true || in["port"] != float64(2222) {
		t.Fatalf("inbound_ssh 不对: %v", in)
	}
	bn := b["board_net"].(map[string]any)
	if _, ok := bn["cidr"]; !ok {
		t.Fatalf("board_net 缺 cidr: %v", bn)
	}
	// raw_config 是完整配置文本
	var rawCfg map[string]any
	if err := json.Unmarshal([]byte(b["raw_config"].(string)), &rawCfg); err != nil {
		t.Fatalf("raw_config 应为合法 JSON 文本: %v", err)
	}
	_, full, _ := doReq(t, h, "GET", "/config/full", "", "")
	if rawCfg["default"].(map[string]any)["http_port"] != full["default"].(map[string]any)["http_port"] {
		t.Fatalf("raw_config 应与 /config/full 一致")
	}

	// 部分更新：只给 alias
	code, resp, _ := doReq(t, h, "POST", "/config/basic", `{"alias":"basic1"}`, "application/json")
	if code != 200 || resp["ok"] != true {
		t.Fatalf("POST alias 失败: %d %v", code, resp)
	}
	_, b, _ = doReq(t, h, "GET", "/config/basic", "", "")
	if b["alias"] != "basic1" || b["http_port"] != float64(18081) {
		t.Fatalf("只应改 alias 保留其他字段: %v", b)
	}
	// http_port 联动 web.port + reload_hint
	code, resp, _ = doReq(t, h, "POST", "/config/basic", `{"http_port":19100}`, "application/json")
	if code != 200 || resp["reload_hint"] == nil {
		t.Fatalf("改 http_port 应返回 reload_hint: %d %v", code, resp)
	}
	_, full, _ = doReq(t, h, "GET", "/config/full", "", "")
	if full["web"].(map[string]any)["port"] != float64(19100) || full["default"].(map[string]any)["http_port"] != float64(19100) {
		t.Fatalf("http_port 应同步 web.port: %v / %v", full["default"], full["web"])
	}
	_, b, _ = doReq(t, h, "GET", "/config/basic", "", "")
	if b["http_port"] != float64(19100) {
		t.Fatalf("basic.http_port 应为 19100: %v", b["http_port"])
	}
	// inbound_ssh 部分更新
	code, _, _ = doReq(t, h, "POST", "/config/basic", `{"inbound_ssh":{"port":2223}}`, "application/json")
	if code != 200 {
		t.Fatalf("改 inbound_ssh.port 失败: %d", code)
	}
	_, b, _ = doReq(t, h, "GET", "/config/basic", "", "")
	in = b["inbound_ssh"].(map[string]any)
	if in["enable"] != true || in["port"] != float64(2223) {
		t.Fatalf("inbound_ssh 应只改 port 保留 enable: %v", in)
	}
	// inbound_ssh.port 变更 → /health 反映新端口
	_, health, _ := doReq(t, h, "GET", "/health", "", "")
	if health["inbound_ssh_port"] != float64(2223) {
		t.Fatalf("/health.inbound_ssh_port 应取配置值 2223: %v", health["inbound_ssh_port"])
	}
	// nav_open → ui_settings.json 同源
	code, _, _ = doReq(t, h, "POST", "/config/basic", `{"nav_open":"blank"}`, "application/json")
	if code != 200 {
		t.Fatalf("POST nav_open 失败: %d", code)
	}
	_, b, _ = doReq(t, h, "GET", "/config/basic", "", "")
	if b["nav_open"] != "blank" || store.UISettings()["nav_open"] != "blank" {
		t.Fatalf("nav_open 应写入 ui_settings 并反映在 GET: %v", b["nav_open"])
	}
	// nav_open 非法 → 400，不写任何东西
	before, _ := statFile(store.ConfigPath())
	code, resp, _ = doReq(t, h, "POST", "/config/basic", `{"alias":"should-not-apply","nav_open":"weird"}`, "application/json")
	if code != 400 || resp["field"] != "nav_open" {
		t.Fatalf("nav_open 非法应 400: %d %v", code, resp)
	}
	after, _ := statFile(store.ConfigPath())
	if before != after {
		t.Fatalf("nav_open 非法不应写配置")
	}
	_, b, _ = doReq(t, h, "GET", "/config/basic", "", "")
	if b["alias"] != "basic1" {
		t.Fatalf("nav_open 非法时同请求的 alias 也不应生效: %v", b["alias"])
	}
	// 非法值矩阵
	bad := []struct {
		body  string
		field string
	}{
		{`{"http_port":0}`, "default.http_port"},
		{`{"http_port":65536}`, "default.http_port"},
		{`{"http_port":-1}`, "default.http_port"},
		{`{"http_port":"abc"}`, "default.http_port"},
		{`{"inbound_ssh":{"port":0}}`, "inbound_ssh.port"},
		{`{"inbound_ssh":{"port":70000}}`, "inbound_ssh.port"},
		{`{"board_net":{"cidr":"192.168.1.0/23"}}`, "board_net.cidr"},
		{`{"board_net":{"cidr":"192.168.1.1/24"}}`, "board_net.cidr"},
		{`{"board_net":{"cidr":"999.0.0.0/24"}}`, "board_net.cidr"},
		{`{"agent_net":{"host_ip":"not-ip"}}`, "agent_net.host_ip"},
	}
	for _, c := range bad {
		code, resp, _ := doReq(t, h, "POST", "/config/basic", c.body, "application/json")
		if code != 400 || resp["field"] != c.field {
			t.Fatalf("%s 应 400 field=%s，实际 %d %v", c.body, c.field, code, resp)
		}
	}
	// 语法错误
	code, resp, _ = doReq(t, h, "POST", "/config/basic", `{bad`, "application/json")
	if code != 400 || resp["error"] != "invalid json" {
		t.Fatalf("语法错误应 400 invalid json: %d %v", code, resp)
	}
	// board_net / agent_net 合法更新 → /health.host_ip 动态取 agent_net.host_ip
	code, _, _ = doReq(t, h, "POST", "/config/basic", `{"board_net":{"cidr":"192.168.0.0/24","host_ip":"192.168.0.1"},"agent_net":{"cidr":"192.168.5.0/24","host_ip":"192.168.5.9"}}`, "application/json")
	if code != 200 {
		t.Fatalf("POST 网段失败: %d", code)
	}
	_, b, _ = doReq(t, h, "GET", "/config/basic", "", "")
	bn = b["board_net"].(map[string]any)
	an := b["agent_net"].(map[string]any)
	if bn["cidr"] != "192.168.0.0/24" || bn["host_ip"] != "192.168.0.1" || an["host_ip"] != "192.168.5.9" {
		t.Fatalf("网段未更新: %v %v", bn, an)
	}
	_, health, _ = doReq(t, h, "GET", "/health", "", "")
	if health["host_ip"] != "192.168.5.9" {
		t.Fatalf("/health.host_ip 应优先 agent_net.host_ip: %v", health["host_ip"])
	}
}

func TestReloadEndpoint(t *testing.T) {
	s, store, dir := newStoreServer(t)
	h := s.Handler()
	// 先保存一份配置
	code, _, _ := doReq(t, h, "POST", "/config/full", `{"default":{"alias":"first"}}`, "application/json")
	if code != 200 {
		t.Fatalf("初始化保存失败: %d", code)
	}
	// 直接改磁盘：alias + http_port
	disk := store.Snapshot()
	disk["default"].(map[string]any)["alias"] = "from-disk"
	disk["default"].(map[string]any)["http_port"] = float64(19200)
	disk["web"].(map[string]any)["port"] = float64(19200)
	data, _ := json.MarshalIndent(disk, "", "  ")
	writeFile(t, dir+"/config.json", string(data))
	code, resp, _ := doReq(t, h, "POST", "/reload", "", "")
	if code != 200 || resp["ok"] != true {
		t.Fatalf("POST /reload 失败: %d %v", code, resp)
	}
	if resp["reload_hint"] == nil {
		t.Fatalf("http_port 变更应提示 reload_hint: %v", resp)
	}
	applied, _ := resp["applied"].([]any)
	if len(applied) == 0 {
		t.Fatalf("applied 应列出变化段: %v", resp)
	}
	_, got, _ := doReq(t, h, "GET", "/config/full", "", "")
	if got["default"].(map[string]any)["alias"] != "from-disk" {
		t.Fatalf("reload 后内存配置应更新")
	}
	// 写坏磁盘配置 → 400 字段级错误，旧配置保持
	writeFile(t, dir+"/config.json", `{"default":{"http_port":99999}}`)
	code, resp, _ = doReq(t, h, "POST", "/reload", "", "")
	if code != 400 || resp["field"] != "default.http_port" {
		t.Fatalf("坏配置 reload 应 400: %d %v", code, resp)
	}
	_, got, _ = doReq(t, h, "GET", "/config/full", "", "")
	if got["default"].(map[string]any)["alias"] != "from-disk" {
		t.Fatalf("reload 失败应保持旧配置")
	}
	writeFile(t, dir+"/config.json", `{broken`)
	code, resp, _ = doReq(t, h, "POST", "/reload", "", "")
	if code != 400 || !strings.Contains(resp["error"].(string), "JSON") {
		t.Fatalf("非法 JSON reload 应 400: %d %v", code, resp)
	}
	// GET /reload → 405
	code, _, _ = doReq(t, h, "GET", "/reload", "", "")
	if code != 405 {
		t.Fatalf("GET /reload 应 405，实际 %d", code)
	}
}

func TestBodyLimit413(t *testing.T) {
	s, _, _ := newStoreServer(t)
	h := s.Handler()
	big := strings.Repeat("a", MaxBodyBytes+16)
	req := httptest.NewRequest("POST", "/config/full", strings.NewReader(big))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("超 64MiB 请求体应 413，实际 %d", rec.Code)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m["error"] != "payload too large" {
		t.Fatalf("413 错误体不对: %q", rec.Body.String())
	}
}

func TestStoreNilFallback501(t *testing.T) {
	s := newTestServer() // 无 Store
	h := s.Handler()
	for _, path := range []string{"/config/schema", "/config/full", "/config/basic"} {
		code, body, _ := doReq(t, h, "GET", path, "", "")
		if code != 501 || body["error"] == nil {
			t.Fatalf("%s 无 Store 应 501: %d %v", path, code, body)
		}
	}
	code, body, _ := doReq(t, h, "POST", "/reload", "", "")
	if code != 501 {
		t.Fatalf("/reload 无 Store 应 501: %d %v", code, body)
	}
}
