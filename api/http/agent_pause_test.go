package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/bridge"
)

func newPauseTestServer(t *testing.T) (*Server, *schema.Store, *bridge.Manager, *time.Time) {
	t.Helper()
	wd := t.TempDir()
	store, err := schema.NewStore(wd, schema.Env{OS: "linux"})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	snap := store.Snapshot()
	snap["boards"] = map[string]any{
		"A": map[string]any{"serial_device": "/dev/nonexistent-a", "auto_open": false, "enable": true, "log_enabled": false},
		"B": map[string]any{"serial_device": "/dev/nonexistent-b", "auto_open": false, "enable": true, "log_enabled": false},
	}
	if _, fe, err := store.ReplaceFull(snap); fe != nil || err != nil {
		t.Fatalf("ReplaceFull: fe=%v err=%v", fe, err)
	}
	mgr := bridge.NewManager(bridge.Options{OS: "linux", WorkDir: wd})
	mgr.ApplyConfig(store.Snapshot())
	t.Cleanup(mgr.Close)
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	s := New(Options{
		Bridge: mgr, BridgeCount: mgr.Count, Store: store,
		Now: func() time.Time { return now },
	})
	return s, store, mgr, &now
}

func pauseDo(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) (int, map[string]any, http.Header) {
	t.Helper()
	var rd *bytes.Reader
	if body != "" {
		rd = bytes.NewReader([]byte(body))
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m, rec.Header()
}

func pendingCommands(mgr *bridge.Manager, name string) int {
	ch, err := mgr.SerialChannel(name)
	if err != nil {
		return -1
	}
	v, ok := ch.Status()["pending_commands"].(int)
	if !ok {
		return -1
	}
	return v
}

func TestAgentPauseBlocksAgentWritesAndExpires(t *testing.T) {
	s, store, mgr, now := newPauseTestServer(t)
	h := s.Handler()
	agent := map[string]string{"X-Agent-Session": "agent-1"}

	// 初始未暂停：/status 带 agent_pause:null，Agent /command 正常入队。
	code, st, _ := pauseDo(t, h, "GET", "/status?board=A", "", nil)
	if code != 200 {
		t.Fatalf("/status=%d %v", code, st)
	}
	if v, ok := st["agent_pause"]; !ok || v != nil {
		t.Fatalf("初始 agent_pause 应为 null: %v", st)
	}
	code, body, _ := pauseDo(t, h, "POST", "/command", `{"board":"A","command":"echo pre"}`, agent)
	if code != http.StatusAccepted || body["queued"] != true {
		t.Fatalf("未暂停时 /command 应 202: %d %v", code, body)
	}
	before := pendingCommands(mgr, "A")
	if before < 1 {
		t.Fatalf("应已入队 1 条命令: %d", before)
	}

	// 配置倒计时 3 秒，点击暂停。
	if _, fe, err := store.UpdateSection("agent", map[string]any{"pause_seconds": 4}); fe != nil || err != nil {
		t.Fatalf("更新 pause_seconds: fe=%v err=%v", fe, err)
	}
	code, pbody, _ := pauseDo(t, h, "POST", "/agent/pause", `{"board":"A"}`, nil)
	if code != 200 || pbody["paused"] != true || pbody["duration_seconds"] != float64(4) || pbody["remaining_ms"] != float64(4000) {
		t.Fatalf("暂停响应不符: %d %v", code, pbody)
	}

	// 暂停期间 Agent 的写入口全部 423 agent_paused；通道队列长度不变（不进 cmdq）。
	code, body, hdr := pauseDo(t, h, "POST", "/command", `{"board":"A","command":"echo blocked"}`, agent)
	if code != http.StatusLocked || body["error"] != "agent_paused" || body["paused"] != true {
		t.Fatalf("/command 暂停应 423 agent_paused: %d %v", code, body)
	}
	if msg, _ := body["message"].(string); !strings.Contains(msg, "当前人在使用，暂停一会儿") || !strings.Contains(msg, "4 秒") {
		t.Fatalf("暂停提示缺少年限/可读文案: %q", msg)
	}
	if body["remaining_seconds"] != float64(4) || body["retry_after_seconds"] != float64(4) || hdr.Get("Retry-After") != "4" {
		t.Fatalf("暂停剩余秒数字段不符: %v retry=%q", body, hdr.Get("Retry-After"))
	}
	if got := pendingCommands(mgr, "A"); got != before {
		t.Fatalf("暂停期间 /command 不得进 cmdq: before=%d after=%d", before, got)
	}
	for _, tc := range []struct {
		path, body string
	}{
		{"/agent/exec", `{"board":"A","command":"echo blocked","timeout":1}`},
		{"/command_block", `{"board":"A","command":"echo blocked","timeout":1}`},
		{"/send_keys", `{"board":"A","keys":"<c-c>","once":true}`},
		{"/expect", `{"board":"A","timeout_ms":100,"steps":[{"wait":{"mode":"state","target":"shell","timeout_ms":100}}]}`},
		{"/write", `{"board":"A","data":"x"}`},
		{"/channel/configure", `{"board":"A","timestamp":true}`},
		{"/log/disk", `{"board":"A","enabled":true}`},
		{"/action", `{"board":"A","id":"x"}`},
		{"/serial/open", `{"board":"A"}`},
		{"/resize", `{"board":"A","cols":100,"rows":30}`},
	} {
		code, body, _ := pauseDo(t, h, "POST", tc.path, tc.body, agent)
		if code != http.StatusLocked || body["error"] != "agent_paused" {
			t.Fatalf("暂停期间 %s 应 423 agent_paused: %d %v", tc.path, code, body)
		}
	}
	if got := pendingCommands(mgr, "A"); got != before {
		t.Fatalf("暂停期间其它写接口不得入队: before=%d after=%d", before, got)
	}

	// 网页人工请求（X-Human-UI:1 或 web- SID）照常放行；无 SID 的 /write 仍按人工路径放行。
	humanHdr := map[string]string{"X-Human-UI": "1", "X-Agent-Session": "web-tab"}
	code, body, _ = pauseDo(t, h, "POST", "/command", `{"board":"A","command":"echo human"}`, humanHdr)
	if code != http.StatusAccepted || body["queued"] != true {
		t.Fatalf("人工页面 /command 暂停期间应放行: %d %v", code, body)
	}
	if got := pendingCommands(mgr, "A"); got != before+1 {
		t.Fatalf("人工命令应入队: before=%d after=%d", before, got)
	}
	code, body, _ = pauseDo(t, h, "POST", "/write", `{"board":"A","data":"human-raw"}`, nil)
	if code != http.StatusAccepted || body["queued"] != true {
		t.Fatalf("无 SID /write 人工路径应放行: %d %v", code, body)
	}
	code, body, _ = pauseDo(t, h, "POST", "/channel/configure", `{"board":"A","timestamp":true}`, humanHdr)
	if code != 200 {
		t.Fatalf("人工页面 /channel/configure 应放行: %d %v", code, body)
	}
	// 人工按钮请求绕过暂停（进入动作查找，找不到按钮返回 404 而非 423）；响应状态对象含 agent_pause。
	code, body, _ = pauseDo(t, h, "POST", "/action", `{"board":"A","id":"nope"}`, humanHdr)
	if code != http.StatusNotFound || body["error"] != "action id not found" {
		t.Fatalf("人工页面 /action 应绕过暂停进入动作查找: %d %v", code, body)
	}
	code, body, _ = pauseDo(t, h, "POST", "/log/disk", `{"board":"A","enabled":true}`, humanHdr)
	if code != 200 {
		t.Fatalf("人工 /log/disk 应放行: %d %v", code, body)
	}
	if ap, ok := body["agent_pause"].(map[string]any); !ok || ap["paused"] != true {
		t.Fatalf("/log/disk 状态响应应包含 agent_pause: %v", body)
	}

	// 其它通道不受 A 暂停影响。
	code, body, _ = pauseDo(t, h, "POST", "/command", `{"board":"B","command":"echo b"}`, agent)
	if code != http.StatusAccepted {
		t.Fatalf("B 通道不应被 A 的暂停拦截: %d %v", code, body)
	}

	// 倒计时未结束时再次点击：按配置重新计时（重置）。
	*now = now.Add(2 * time.Second)
	code, body, _ = pauseDo(t, h, "POST", "/agent/pause", `{"board":"A"}`, nil)
	if code != 200 || body["remaining_ms"] != float64(4000) || body["remaining_seconds"] != float64(4) {
		t.Fatalf("再次点击应重置倒计时: %d %v", code, body)
	}

	// 倒计时中 /status 展示 agent_pause；到期自动恢复，Agent 写请求重新放行。
	*now = now.Add(3 * time.Second)
	code, st, _ = pauseDo(t, h, "GET", "/status?board=A", "", nil)
	if code != 200 {
		t.Fatalf("/status=%d", code)
	}
	ap, _ := st["agent_pause"].(map[string]any)
	if ap == nil || ap["paused"] != true || ap["remaining_seconds"] != float64(1) {
		t.Fatalf("暂停中 /status.agent_pause 不符: %v", st["agent_pause"])
	}
	*now = now.Add(1500 * time.Millisecond)
	code, st, _ = pauseDo(t, h, "GET", "/status?board=A", "", nil)
	if code != 200 || st["agent_pause"] != nil {
		t.Fatalf("到期后 /status.agent_pause 应为 null: %d %v", code, st["agent_pause"])
	}
	code, body, _ = pauseDo(t, h, "POST", "/command", `{"board":"A","command":"echo resumed"}`, agent)
	if code != http.StatusAccepted || body["queued"] != true {
		t.Fatalf("到期后 /command 应恢复 202: %d %v", code, body)
	}
}

func TestAgentPauseDefaultAndValidation(t *testing.T) {
	s, store, _, _ := newPauseTestServer(t)
	h := s.Handler()
	code, body, _ := pauseDo(t, h, "POST", "/agent/pause", `{"board":"A"}`, nil)
	if code != 200 || body["duration_seconds"] != float64(schema.DefaultAgentPauseSeconds) ||
		body["remaining_ms"] != float64(schema.DefaultAgentPauseSeconds*1000) {
		t.Fatalf("默认倒计时应为 %d 秒: %d %v", schema.DefaultAgentPauseSeconds, code, body)
	}
	// 配置校验范围 1–3600。
	snap := store.Snapshot()
	ag := snap["agent"].(map[string]any)
	ag["pause_seconds"] = 0
	if _, fe, _ := store.ReplaceFull(snap); fe == nil || fe.Field != "agent.pause_seconds" {
		t.Fatalf("pause_seconds=0 应校验失败: %+v", fe)
	}
	snap = store.Snapshot()
	ag = snap["agent"].(map[string]any)
	ag["pause_seconds"] = 3601
	if _, fe, _ := store.ReplaceFull(snap); fe == nil || fe.Field != "agent.pause_seconds" {
		t.Fatalf("pause_seconds=3601 应校验失败: %+v", fe)
	}
	// 缺参/未知通道错误。
	code, body, _ = pauseDo(t, h, "POST", "/agent/pause", `{}`, nil)
	if code != 400 {
		t.Fatalf("缺 board/link 应 400: %d %v", code, body)
	}
	code, _, _ = pauseDo(t, h, "POST", "/agent/pause", `{"board":"NOPE"}`, nil)
	if code != 404 {
		t.Fatalf("未知通道应 404: %d", code)
	}
}
