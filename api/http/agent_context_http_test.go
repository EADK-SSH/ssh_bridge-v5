package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestAgentContextIsReadOnlyAndClean(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	first := "U-Boot 2024.01\r\n\x1b[32m=>\x1b[0m \r\n"
	ch.Ring().Append([]byte(first))
	h := s.Handler()

	// 设 mark 为第一段末尾，之后再产生新输出。
	rec := rawReq(t, h, "POST", "/agent/mark", `{"board":"A"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("mark: %d %q", rec.Code, rec.Body.String())
	}
	var markResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &markResp); err != nil {
		t.Fatalf("mark 响应不是 JSON: %v", err)
	}
	second := "\x1b]0;tty\x07ok\r\n[root@tl3588 ~]# "
	ch.Ring().Append([]byte(second))

	code, body := getJSON(t, h, http.MethodGet, "/agent/context?board=A&lines=2")
	if code != http.StatusOK || body["ok"] != true || body["board"] != "A" {
		t.Fatalf("context: %d %v", code, body)
	}
	if _, ok := body["state"]; !ok {
		t.Fatalf("context 应包含 probe.state: %v", body)
	}
	if _, ok := body["buttons"].([]any); !ok {
		t.Fatalf("context 应包含 buttons 数组: %v", body["buttons"])
	}
	recent, ok := body["recent"].(map[string]any)
	if !ok {
		t.Fatalf("context 缺 recent: %v", body)
	}
	wantLines := []string{"ok", "[root@tl3588 ~]# "}
	gotLines := recent["lines"].([]any)
	if len(gotLines) != len(wantLines) {
		t.Fatalf("lines=%v want=%v", gotLines, wantLines)
	}
	for i := range wantLines {
		if gotLines[i] != wantLines[i] {
			t.Fatalf("lines[%d]=%q want %q", i, gotLines[i], wantLines[i])
		}
	}
	if recent["text"] != "ok\n[root@tl3588 ~]# " || recent["last_line"] != "[root@tl3588 ~]# " ||
		recent["last_nonempty_line"] != "[root@tl3588 ~]# " {
		t.Fatalf("recent 文本字段不符: %v", recent)
	}
	if recent["line_count"] != float64(2) || recent["total_lines"] != float64(4) || recent["truncated"] != true {
		t.Fatalf("recent 行数/截断字段不符: %v", recent)
	}
	logObj := body["log"].(map[string]any)
	if logObj["epoch"] != float64(0) || logObj["cursor"] != float64(len(first)+len(second)) ||
		logObj["view_bytes"] != float64(len(first)+len(second)) || logObj["has_mark"] != true ||
		logObj["mark"] != markResp["mark"] || logObj["truncated"] != false || logObj["dropped"] != float64(0) {
		t.Fatalf("log 字段不符: %v markResp=%v", logObj, markResp)
	}
	// 只读：mark 未移动，/agent/log 仍返回第二段原文。
	rec = rawReq(t, h, "GET", "/agent/log?board=A&all=1", "")
	if rec.Code != http.StatusOK || rec.Body.String() != second {
		t.Fatalf("context 不应移动 mark: %d %q", rec.Code, rec.Body.String())
	}
	// 默认 lines=40：返回全部 4 行，ANSI 已清洗。
	code, body = getJSON(t, h, http.MethodGet, "/agent/context?name=A")
	if code != http.StatusOK {
		t.Fatalf("context default: %d %v", code, body)
	}
	recent = body["recent"].(map[string]any)
	if recent["line_count"] != float64(4) || recent["total_lines"] != float64(4) || recent["truncated"] != false {
		t.Fatalf("默认行数不符: %v", recent)
	}
	if recent["text"] != "U-Boot 2024.01\n=> \nok\n[root@tl3588 ~]# " {
		t.Fatalf("默认可见文本不符: %q", recent["text"])
	}
}

func TestAgentContextErrorsDoNotMutate(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append([]byte("hello\r\n"))
	h := s.Handler()
	for _, path := range []string{
		"/agent/context",
		"/agent/context?board=A&link=L",
		"/agent/context?board=A&lines=0",
		"/agent/context?board=A&lines=-1",
		"/agent/context?board=A&lines=201",
		"/agent/context?board=A&lines=abc",
		"/agent/context?board=A&lines=",
	} {
		rec := rawReq(t, h, http.MethodGet, path, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应 400: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	for _, path := range []string{"/agent/context?board=NOPE", "/agent/context?link=NOPE"} {
		rec := rawReq(t, h, http.MethodGet, path, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s 应 404: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	// 上限 200 合法；失败请求不改变日志、不设 mark。
	rec := rawReq(t, h, http.MethodGet, "/agent/context?board=A&lines=200", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("lines=200 应 200: %d %q", rec.Code, rec.Body.String())
	}
	rec = rawReq(t, h, http.MethodGet, "/log?board=A", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "hello\r\n" {
		t.Fatalf("日志被改变: %d %q", rec.Code, rec.Body.String())
	}
	rec = rawReq(t, h, http.MethodGet, "/agent/log?board=A&all=1", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "" {
		t.Fatalf("失败请求不应设置 mark: %d %q", rec.Code, rec.Body.String())
	}
}

func TestTerminalViewTextCleansANSIAndControls(t *testing.T) {
	raw := "a\r\n\x1b]0;title\x07b\x1b[1;31mc\x1b[0m\b!\r\n\x1b[?25lprogress\r\x1b[?25h[x\x00y\tz]"
	got := terminalViewText([]byte(raw), "utf-8")
	want := "a\nb!\nprogress\n[xy\tz]"
	if got != want {
		t.Fatalf("terminalViewText=%q want %q", got, want)
	}
	if got := terminalViewText([]byte("中文\r\n"), "utf-8"); got != "中文" {
		t.Fatalf("UTF-8 中文解码=%q want 中文", got)
	}
	if got := terminalViewText(nil, "utf-8"); got != "" {
		t.Fatalf("空日志=%q", got)
	}
	lines, total, last, lastNon := terminalViewLines("", 40)
	if len(lines) != 0 || total != 0 || last != "" || lastNon != "" {
		t.Fatalf("空视图分行不符: %v %d %q %q", lines, total, last, lastNon)
	}
	lines, total, last, lastNon = terminalViewLines("x\ny\n  ", 2)
	if len(lines) != 2 || lines[0] != "y" || lines[1] != "  " || total != 3 || last != "  " || lastNon != "y" {
		t.Fatalf("分行/末非空行不符: %v %d %q %q", lines, total, last, lastNon)
	}
}
