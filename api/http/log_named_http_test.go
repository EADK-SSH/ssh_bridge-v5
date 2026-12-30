package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogNamedHTTPLifecycleAndArchive(t *testing.T) {
	s, _ := newLogTestServer(t, nil)
	h := s.Handler()

	code, body, _ := pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"start","name":"启动测试","description":"第一行描述\r\n第二行描述"}`, nil)
	if code != 200 || body["ok"] != true || body["action"] != "start" {
		t.Fatalf("start 失败: %d %v", code, body)
	}
	id, _ := body["id"].(string)
	path, _ := body["path"].(string)
	if !strings.HasPrefix(id, "nl-") || path == "" {
		t.Fatalf("start 响应缺 id/path: %v", body)
	}
	if body["board"] != "A" || body["channel"] != "serial" || body["name"] != "启动测试" ||
		body["description"] != "第一行描述\n第二行描述" || body["started_at"] == "" {
		t.Fatalf("start 响应字段不符: %v", body)
	}
	if body["start_epoch"] != float64(0) || body["start_total"] != float64(0) {
		t.Fatalf("start_cursor 字段不符: %v", body)
	}
	if !strings.Contains(filepath.ToSlash(path), "/logs/named/") {
		t.Fatalf("path 应在 logs/named 下: %s", path)
	}
	fi1, err := os.Stat(path)
	if err != nil || fi1.Size() == 0 {
		t.Fatalf("命名日志文件应已创建并写入文件头: %v", err)
	}
	headBytes, _ := os.ReadFile(path)
	head := string(headBytes)
	for _, want := range []string{
		"# Named Log: 启动测试\n", "id: " + id + "\n", "channel: A\n",
		"description:\n第一行描述\n第二行描述\n", "\n\n===== LOG =====\n",
	} {
		if !strings.Contains(head, want) {
			t.Fatalf("文件头缺少 %q:\n%s", want, head)
		}
	}

	// 重复 start → 409 + 活动日志字段
	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"start","name":"重复","description":"冲突"}`, nil)
	if code != 409 || body["error"] != "named log already active" || body["active_id"] != id ||
		body["active_name"] != "启动测试" || body["active_path"] != path || body["active_started_at"] == "" {
		t.Fatalf("重复 start 应 409 带活动信息: %d %v", code, body)
	}

	// 错误 id 的 finish 不影响活动日志
	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"finish","id":"nl-wrong","result":"错误结束"}`, nil)
	if code != 409 || body["error"] != "named log id mismatch" {
		t.Fatalf("id 不匹配应 409: %d %v", code, body)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("错误 finish 不应影响活动日志文件: %v", err)
	}

	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"finish","id":"`+id+`","result":"执行结果：通过\r\n第二条"}`, nil)
	if code != 200 || body["ok"] != true || body["action"] != "finish" || body["id"] != id ||
		body["archived"] != false || body["path"] != path || body["ended_at"] == "" ||
		body["captured_bytes"] != float64(0) || body["dropped_bytes"] != float64(0) {
		t.Fatalf("finish 响应不符: %d %v", code, body)
	}
	data, _ := os.ReadFile(path)
	content := string(data)
	for _, want := range []string{"===== RESULT =====\n", "ended_at: ", "captured_bytes: 0\n", "dropped_bytes: 0\n", "result:\n执行结果：通过\n第二条\n"} {
		if !strings.Contains(content, want) {
			t.Fatalf("finish 后文件缺少 %q:\n%s", want, content)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("finish 后文件应保留: %v", err)
	}

	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"finish","result":"重复"}`, nil)
	if code != 409 || body["error"] != "named log not active" {
		t.Fatalf("重复 finish 应 409: %d %v", code, body)
	}

	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"archive","id":"`+id+`"}`, nil)
	if code != 200 || body["ok"] != true || body["action"] != "archive" || body["id"] != id ||
		body["archived"] != true || body["already_archived"] != false || body["source_path"] != path ||
		body["path"] == "" || body["archived_at"] == "" {
		t.Fatalf("archive 响应不符: %d %v", code, body)
	}
	arcPath, _ := body["path"].(string)
	if !strings.Contains(filepath.ToSlash(arcPath), "/logs/archive/") {
		t.Fatalf("归档路径应在 logs/archive 下: %s", arcPath)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("归档后原文件应不存在: %v", err)
	}
	arcData, err := os.ReadFile(arcPath)
	if err != nil || string(arcData) != content {
		t.Fatalf("归档文件内容应保持一致: %v", err)
	}

	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"archive","id":"`+id+`"}`, nil)
	if code != 200 || body["already_archived"] != true || body["path"] != arcPath {
		t.Fatalf("重复 archive 应幂等: %d %v", code, body)
	}
	if _, exists := body["source_path"]; exists {
		t.Fatalf("重复 archive 不应有 source_path: %v", body)
	}

	// 活动日志不可归档
	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"start","name":"活动拒绝归档","description":"验证 409"}`, nil)
	if code != 200 {
		t.Fatalf("start 活动日志失败: %d %v", code, body)
	}
	activeID := body["id"].(string)
	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"archive","id":"`+activeID+`"}`, nil)
	if code != 409 || body["error"] != "named log still active" {
		t.Fatalf("归档活动日志应 409: %d %v", code, body)
	}
	if code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"finish","result":"done"}`, nil); code != 200 {
		t.Fatalf("收尾活动日志失败: %d %v", code, body)
	}
	if code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"archive","id":"`+activeID+`"}`, nil); code != 200 {
		t.Fatalf("归档已完成日志失败: %d %v", code, body)
	}
}

func TestLogNamedHTTPValidation(t *testing.T) {
	s, _ := newLogTestServer(t, nil)
	h := s.Handler()

	cases := []struct {
		name string
		body string
		code int
		err  string
	}{
		{"缺寻址", `{"action":"start","name":"n","description":"d"}`, 400, "board or link required"},
		{"双寻址", `{"board":"A","link":"L","action":"start","name":"n","description":"d"}`, 400, "board or link required"},
		{"未知板", `{"board":"NOPE","action":"start","name":"n","description":"d"}`, 404, "channel not found"},
		{"缺 action", `{"board":"A"}`, 400, "action required"},
		{"action 类型错", `{"board":"A","action":123}`, 400, "invalid action"},
		{"未知 action", `{"board":"A","action":"reset"}`, 400, "invalid action (want start|finish|archive)"},
		{"start 缺 name", `{"board":"A","action":"start","description":"d"}`, 400, "name required"},
		{"start name 空白", `{"board":"A","action":"start","name":"  ","description":"d"}`, 400, "name required"},
		{"start name 类型错", `{"board":"A","action":"start","name":1,"description":"d"}`, 400, "name must be string"},
		{"start name 超长", `{"board":"A","action":"start","name":"` + strings.Repeat("名", 121) + `","description":"d"}`, 400, "name too long (max 120 chars)"},
		{"start name 控制字符", `{"board":"A","action":"start","name":"a\nb","description":"d"}`, 400, "invalid name (control characters not allowed)"},
		{"start 缺 description", `{"board":"A","action":"start","name":"n"}`, 400, "description required"},
		{"start description 类型错", `{"board":"A","action":"start","name":"n","description":1}`, 400, "description must be string"},
		{"start description 空白控制", `{"board":"A","action":"start","name":"n","description":"\u0000 "}`, 400, "description required"},
		{"start description 超长", `{"board":"A","action":"start","name":"n","description":"` + strings.Repeat("a", 8193) + `"}`, 400, "description too long (max 8192 bytes)"},
		{"finish 类型错", `{"board":"A","action":"finish","result":1}`, 400, "result must be string"},
		{"archive 缺 id", `{"board":"A","action":"archive"}`, 400, "id required"},
		{"archive id 类型错", `{"board":"A","action":"archive","id":1}`, 400, "id must be string"},
		{"archive id 空白", `{"board":"A","action":"archive","id":"  "}`, 400, "id required"},
		{"archive id 非法", `{"board":"A","action":"archive","id":"../escape"}`, 400, "invalid id"},
	}
	for _, c := range cases {
		code, body, _ := pauseDo(t, h, "POST", "/log/named", c.body, nil)
		if code != c.code || body["error"] != c.err {
			t.Fatalf("%s: 期望 %d %q，实际 %d %v", c.name, c.code, c.err, code, body)
		}
	}

	// finish 无活动日志
	code, body, _ := pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"finish","result":"x"}`, nil)
	if code != 409 || body["error"] != "named log not active" {
		t.Fatalf("无活动 finish 应 409: %d %v", code, body)
	}
	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"archive","id":"nl-missing"}`, nil)
	if code != 404 || body["error"] != "named log not found" {
		t.Fatalf("不存在 archive 应 404: %d %v", code, body)
	}

	// 开启活动日志后校验 finish 的错误分支均不破坏活动日志
	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"start","name":"校验","description":"校验错误分支"}`, nil)
	if code != 200 {
		t.Fatalf("start: %d %v", code, body)
	}
	activeID := body["id"].(string)
	for _, c := range []struct {
		body string
		err  string
	}{
		{`{"board":"A","action":"finish"}`, "result required"},
		{`{"board":"A","action":"finish","result":"  \u0000 "}`, "result required"},
		{`{"board":"A","action":"finish","result":"` + strings.Repeat("a", 8193) + `"}`, "result too long (max 8192 bytes)"},
		{`{"board":"A","action":"finish","id":123,"result":"ok"}`, "id must be string"},
		{`{"board":"A","action":"finish","id":"bad/id","result":"ok"}`, "invalid id"},
	} {
		code, body, _ = pauseDo(t, h, "POST", "/log/named", c.body, nil)
		if code != 400 || body["error"] != c.err {
			t.Fatalf("finish 分支 %q 期望 400 %q，实际 %d %v", c.body, c.err, code, body)
		}
	}
	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"finish","id":"`+activeID+`","result":"ok"}`, nil)
	if code != 200 {
		t.Fatalf("校验失败后活动日志应仍可 finish: %d %v", code, body)
	}
}

func TestLogNamedHTTPBypassesLockAndPause(t *testing.T) {
	s, _ := newLogTestServer(t, nil)
	h := s.Handler()
	// 其他 SID 持锁
	code, body, _ := pauseDo(t, h, "POST", "/lock", `{"board":"A","session_id":"other-agent","ttl_ms":60000}`, nil)
	if code != 200 {
		t.Fatalf("lock: %d %v", code, body)
	}
	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"start","name":"锁下命名日志","description":"持锁期间仍可记录"}`, map[string]string{"X-Agent-Session": "my-agent"})
	if code != 200 {
		t.Fatalf("持锁期间命名日志 start 不应受阻: %d %v", code, body)
	}
	id := body["id"].(string)
	// 人类暂停 Agent
	code, body, _ = pauseDo(t, h, "POST", "/agent/pause", `{"board":"A"}`, nil)
	if code != 200 {
		t.Fatalf("pause: %d %v", code, body)
	}
	// 写接口应被暂停拦截，确认暂停确实生效
	code, body, _ = pauseDo(t, h, "POST", "/command", `{"board":"A","command":"true"}`, map[string]string{"X-Agent-Session": "my-agent"})
	if code != 423 || body["error"] != "agent_paused" {
		t.Fatalf("暂停期间 /command 应 423 agent_paused: %d %v", code, body)
	}
	code, body, _ = pauseDo(t, h, "POST", "/log/named",
		`{"board":"A","action":"finish","id":"`+id+`","result":"暂停中也能收尾"}`, map[string]string{"X-Agent-Session": "my-agent"})
	if code != 200 {
		t.Fatalf("暂停期间命名日志 finish 不应受阻: %d %v", code, body)
	}
	code, body, _ = pauseDo(t, h, "POST", "/log/named", `{"board":"A","action":"archive","id":"`+id+`"}`, map[string]string{"X-Agent-Session": "my-agent"})
	if code != 200 || body["archived"] != true {
		t.Fatalf("暂停期间命名日志 archive 不应受阻: %d %v", code, body)
	}
}

func TestLogNamedOperationAndHelpExamples(t *testing.T) {
	s, _ := newLogTestServer(t, nil)
	h := s.Handler()
	code, body, _ := doReq(t, h, "GET", "/operations", "", "")
	if code != 200 {
		t.Fatalf("/operations: %d", code)
	}
	ops, _ := body["operations"].([]any)
	foundOp := false
	for _, o := range ops {
		m := o.(map[string]any)
		if m["name"] == "log_named" {
			foundOp = true
			if m["method"] != "POST" || m["path"] != "/log/named" || m["auth"] != "bearer" || m["description"] == "" {
				t.Fatalf("log_named 操作定义不符: %v", m)
			}
		}
	}
	if !foundOp {
		t.Fatalf("/operations 缺少 log_named")
	}
	code, helpBody, _ := doReq(t, h, "GET", "/api/help", "", "")
	if code != 200 {
		t.Fatalf("/api/help: %d", code)
	}
	examples, _ := helpBody["examples"].([]any)
	foundEx := false
	for _, e := range examples {
		m := e.(map[string]any)
		if m["title"] == "log_named" {
			foundEx = true
			curl, _ := m["curl"].(string)
			if !strings.Contains(curl, "/log/named") || !strings.Contains(curl, `"action":"start"`) || !strings.Contains(curl, "Authorization: Bearer") {
				t.Fatalf("log_named 帮助示例不符: %q", curl)
			}
		}
	}
	if !foundEx {
		t.Fatalf("/api/help examples 缺少 log_named")
	}
}
