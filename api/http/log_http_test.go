package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ssh-bridge-v5/core/bridge"
)

func newLogTestServer(t *testing.T, extraBoards map[string]any) (*Server, *bridge.Manager) {
	t.Helper()
	wd := t.TempDir()
	mgr := bridge.NewManager(bridge.Options{OS: "linux", WorkDir: wd})
	boards := map[string]any{
		"A": map[string]any{
			"serial_device": "/dev/nonexistent", "auto_open": false, "enable": true,
			"log_enabled": false, "log_dir": "logs",
		},
	}
	for k, v := range extraBoards {
		boards[k] = v
	}
	mgr.ApplyConfig(map[string]any{
		"default": map[string]any{"buffer_size": float64(65536)},
		"boards":  boards,
	})
	t.Cleanup(mgr.Close)
	fixed := time.Date(2026, 12, 27, 12, 34, 56, 0, time.UTC)
	s := New(Options{Bridge: mgr, BridgeCount: mgr.Count, Now: func() time.Time { return fixed }})
	return s, mgr
}

func rawReq(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLogDefaultFullLinesChars(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append([]byte("L1\nL2\nL3\n"))
	h := s.Handler()

	rec := rawReq(t, h, "GET", "/log?board=A", "")
	if rec.Code != 200 || rec.Body.String() != "L1\nL2\nL3\n" {
		t.Fatalf("默认读取: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type=%q", ct)
	}
	if rec.Header().Get("X-Log-Epoch") != "0" || rec.Header().Get("X-Log-Total") != "9" ||
		rec.Header().Get("X-Log-Mark") != "none" || rec.Header().Get("X-Log-Truncated") != "0" ||
		rec.Header().Get("X-Log-Dropped") != "0" || rec.Header().Get("X-Log-Bytes") != "9" {
		t.Fatalf("X-Log-* 头不符: %v", rec.Header())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&full=1", ""); rec.Code != 200 || rec.Body.String() != "L1\nL2\nL3\n" {
		t.Fatalf("full 读取不符: %d %q", rec.Code, rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&lines=2", ""); rec.Body.String() != "L2\nL3\n" || rec.Header().Get("X-Log-Bytes") != "6" {
		t.Fatalf("lines=2 不符: %q bytes=%s", rec.Body.String(), rec.Header().Get("X-Log-Bytes"))
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&chars=2", ""); rec.Body.String() != "3\n" {
		t.Fatalf("chars=2 不符: %q", rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&n=3", ""); rec.Body.String() != "L3\n" {
		t.Fatalf("n=3 别名不符: %q", rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&tail=1", ""); rec.Body.String() != "\n" {
		t.Fatalf("tail=1 别名不符: %q", rec.Body.String())
	}
	for _, path := range []string{
		"/log?board=A&lines=2&chars=2", "/log?board=A&lines=0", "/log?board=A&lines=-1", "/log?board=A&lines=abc",
		"/log?board=A&chars=0", "/log?board=A&n=x",
	} {
		rec := rawReq(t, h, "GET", path, "")
		if rec.Code != 400 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s 应 400 JSON: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	// 寻址错误矩阵
	for path, wantCode := range map[string]int{
		"/log":                400,
		"/log?board=A&link=L": 400,
		"/log?link=L":         404,
		"/log?board=NOPE":     404,
	} {
		rec := rawReq(t, h, "GET", path, "")
		if rec.Code != wantCode {
			t.Fatalf("%s 应为 %d: %d %q", path, wantCode, rec.Code, rec.Body.String())
		}
	}
}

func TestLogTagsModeJSON(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	if id := ch.RecordInput(bridge.InputKindAgent); id != 1 {
		t.Fatalf("agent id=%d", id)
	}
	ch.Ring().Append([]byte("A1\n"))
	ch.RecordInput(bridge.InputKindHuman)
	ch.Ring().Append([]byte("H1\n"))
	if id := ch.RecordInput(bridge.InputKindAgent); id != 2 {
		t.Fatalf("agent id=%d", id)
	}
	ch.Ring().Append([]byte("A2\n"))
	h := s.Handler()

	// 默认模式保持原文 text/plain，不受标签影响。
	if rec := rawReq(t, h, "GET", "/log?board=A", ""); rec.Code != 200 || rec.Body.String() != "A1\nH1\nA2\n" {
		t.Fatalf("raw log = %d %q", rec.Code, rec.Body.String())
	}

	rec := rawReq(t, h, "GET", "/log?board=A&chars=5&tags=1", "")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("tags JSON = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	var out struct {
		OK        bool              `json:"ok"`
		Epoch     uint32            `json:"epoch"`
		EpochOK   bool              `json:"epoch_ok"`
		Total     uint64            `json:"total"`
		Start     uint64            `json:"start"`
		Bytes     string            `json:"bytes"`
		Tags      []bridge.InputTag `json:"tags"`
		Truncated bool              `json:"truncated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !out.OK || !out.EpochOK || out.Epoch != 0 || out.Total != 9 || out.Start != 4 ||
		out.Bytes != base64.StdEncoding.EncodeToString([]byte("1\nA2\n")) || out.Truncated {
		t.Fatalf("JSON payload = %+v", out)
	}
	if len(out.Tags) != 2 || out.Tags[0].Kind != bridge.InputKindHuman || out.Tags[0].Offset != 3 ||
		out.Tags[1].Kind != bridge.InputKindAgent || out.Tags[1].ID != 2 || out.Tags[1].Offset != 6 {
		t.Fatalf("tags = %+v", out.Tags)
	}

	rec = rawReq(t, h, "GET", "/log?board=A&since=6&epoch=0&tags=1", "")
	if rec.Code != 200 {
		t.Fatalf("incremental tags JSON = %d %q", rec.Code, rec.Body.String())
	}
	out.Tags = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode incremental: %v", err)
	}
	if out.Start != 6 || out.Total != 9 || out.Bytes != base64.StdEncoding.EncodeToString([]byte("A2\n")) || len(out.Tags) != 1 || out.Tags[0].ID != 2 {
		t.Fatalf("incremental payload = %+v", out)
	}
	// tags=0 不应触发 JSON 模式。
	if rec := rawReq(t, h, "GET", "/log?board=A&tags=0", ""); rec.Code != 200 || rec.Body.String() != "A1\nH1\nA2\n" {
		t.Fatalf("tags=0 = %d %q", rec.Code, rec.Body.String())
	}
}

func TestWriteRecordsAgentAndHumanInputTags(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	h := s.Handler()
	post := func(body, sid, human string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/write", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.Header.Set("X-Agent-Session", sid)
		}
		if human != "" {
			req.Header.Set("X-Human-UI", human)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := post(`{"board":"A","data":"x"}`, "ag-1", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("agent /write = %d %q", rec.Code, rec.Body.String())
	}
	ch.Ring().Append([]byte("out\n"))
	if rec := post(`{"board":"A","data":"y"}`, "web-1", "1"); rec.Code != http.StatusAccepted {
		t.Fatalf("human /write = %d %q", rec.Code, rec.Body.String())
	}
	ch.Ring().Append([]byte("human\n"))
	if rec := post(`{"board":"A","data":"z"}`, "ag-2", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("second agent /write = %d %q", rec.Code, rec.Body.String())
	}

	tags := ch.InputTagsRange(0, ch.Ring().Total())
	if len(tags) != 3 {
		t.Fatalf("tags = %+v", tags)
	}
	if tags[0].Kind != bridge.InputKindAgent || tags[0].ID != 1 || tags[0].Offset != 0 {
		t.Fatalf("tags[0] = %+v", tags[0])
	}
	if tags[1].Kind != bridge.InputKindHuman || tags[1].Offset != 4 {
		t.Fatalf("tags[1] = %+v", tags[1])
	}
	if tags[2].Kind != bridge.InputKindAgent || tags[2].ID != 2 || tags[2].Offset != 10 {
		t.Fatalf("tags[2] = %+v", tags[2])
	}
}

func TestLogIncrementalAndSoftClear(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append([]byte("abcdef"))
	h := s.Handler()

	rec := rawReq(t, h, "GET", "/log?board=A&since=2&epoch=0", "")
	if rec.Code != 200 || rec.Body.String() != "cdef" || rec.Header().Get("X-Log-Epoch") != "0" ||
		rec.Header().Get("X-Log-Total") != "6" || rec.Header().Get("X-Log-Truncated") != "0" ||
		rec.Header().Get("X-Log-Bytes") != "4" || rec.Header().Get("X-Log-Mark") != "none" {
		t.Fatalf("增量读取不符: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&since=6&epoch=0", ""); rec.Code != 200 || rec.Body.String() != "" || rec.Header().Get("X-Log-Bytes") != "0" {
		t.Fatalf("since==total 应空: %d %q", rec.Code, rec.Body.String())
	}
	for path, wantCode := range map[string]int{
		"/log?board=A&since=7&epoch=0":          400,
		"/log?board=A&since=2":                  400,
		"/log?board=A&epoch=0":                  400,
		"/log?board=A&since=2&epoch=0&full=1":   400,
		"/log?board=A&since=2&epoch=0&lines=1":  400,
		"/log?board=A&since=2&epoch=0&chars=1":  400,
		"/log?board=A&since=abc&epoch=0":        400,
		"/log?board=A&since=2&epoch=-1":         400,
		"/log?board=A&since=2&epoch=4294967296": 400,
	} {
		if rec := rawReq(t, h, "GET", path, ""); rec.Code != wantCode {
			t.Fatalf("%s 应 %d: %d %q", path, wantCode, rec.Code, rec.Body.String())
		}
	}
	// 软清
	rec = rawReq(t, h, "POST", "/log/clear", `{"board":"A"}`)
	if rec.Code != 200 {
		t.Fatalf("clear 状态=%d %q", rec.Code, rec.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["cleared"] != float64(1) || body["board"] != "A" || body["cleared_bytes"] != float64(6) || body["log_bytes"] != float64(0) {
		t.Fatalf("clear 响应不符: %v", body)
	}
	if rec.Header().Get("X-Log-Epoch") != "1" || rec.Header().Get("X-Log-Total") != "6" {
		t.Fatalf("clear 头不符: %v", rec.Header())
	}
	ch.Ring().Append([]byte("gh"))
	if rec := rawReq(t, h, "GET", "/log?board=A", ""); rec.Body.String() != "gh" {
		t.Fatalf("软清后默认视图应为新字节: %q", rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&full=1", ""); rec.Body.String() != "abcdefgh" {
		t.Fatalf("full 应为整环: %q", rec.Body.String())
	}
	// 旧 epoch 增量：返回当前视图 + 当前 epoch，不截断
	rec = rawReq(t, h, "GET", "/log?board=A&since=2&epoch=0", "")
	if rec.Code != 200 || rec.Body.String() != "gh" || rec.Header().Get("X-Log-Epoch") != "1" || rec.Header().Get("X-Log-Truncated") != "0" {
		t.Fatalf("旧 epoch 增量不符: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	if rec := rawReq(t, h, "GET", "/log?board=A&since=6&epoch=1", ""); rec.Body.String() != "gh" {
		t.Fatalf("同 epoch 增量不符: %q", rec.Body.String())
	}
	// 寻址/方法错误
	for path, wantCode := range map[string]int{
		"/log/clear": 400,
	} {
		if rec := rawReq(t, h, "POST", path, `{}`); rec.Code != wantCode {
			t.Fatalf("%s 应 %d", path, wantCode)
		}
	}
	if rec := rawReq(t, h, "POST", "/log/clear", `{"board":"A","link":"L"}`); rec.Code != 400 {
		t.Fatalf("board+link 应 400: %d", rec.Code)
	}
	if rec := rawReq(t, h, "POST", "/log/clear", `{"link":"L"}`); rec.Code != 404 {
		t.Fatalf("未知 link 应 404: %d", rec.Code)
	}
	if rec := rawReq(t, h, "POST", "/log/clear", `{"board":"NOPE"}`); rec.Code != 404 {
		t.Fatalf("未知 board 应 404: %d", rec.Code)
	}
}

func TestAgentMarkAndLog(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	h := s.Handler()

	if rec := rawReq(t, h, "GET", "/agent/log?board=A", ""); rec.Code != 400 {
		t.Fatalf("缺 all 应 400: %d %q", rec.Code, rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/agent/log?board=A&all=0", ""); rec.Code != 400 {
		t.Fatalf("all=0 应 400")
	}
	rec := rawReq(t, h, "GET", "/agent/log?board=A&all=1", "")
	if rec.Code != 200 || rec.Body.Len() != 0 || rec.Header().Get("X-Log-Mark") != "none" || rec.Header().Get("X-Log-Bytes") != "0" {
		t.Fatalf("未设标记应 200 空体: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}

	ch.Ring().Append([]byte("one"))
	rec = rawReq(t, h, "POST", "/agent/mark", `{"board":"A"}`)
	if rec.Code != 200 {
		t.Fatalf("mark: %d %q", rec.Code, rec.Body.String())
	}
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m["ok"] != true || m["board"] != "A" || m["previous_mark"] != nil || m["mark"] != float64(3) {
		t.Fatalf("首次 mark 响应不符: %v", m)
	}
	ch.Ring().Append([]byte("two"))
	rec = rawReq(t, h, "GET", "/agent/log?board=A&all=1", "")
	if rec.Code != 200 || rec.Body.String() != "two" || rec.Header().Get("X-Log-Mark") != "3" ||
		rec.Header().Get("X-Log-Truncated") != "0" || rec.Header().Get("X-Log-Dropped") != "0" ||
		rec.Header().Get("X-Log-Bytes") != "3" || rec.Header().Get("X-Log-Total") != "6" {
		t.Fatalf("标记增量不符: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	// 未读也允许再次 mark（标记移动不消费），previous_mark 为旧值
	rec = rawReq(t, h, "POST", "/agent/mark", `{"board":"A"}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m["previous_mark"] != float64(3) || m["mark"] != float64(6) {
		t.Fatalf("再次 mark 响应不符: %v", m)
	}
	if rec := rawReq(t, h, "GET", "/agent/log?board=A&all=1", ""); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Fatalf("重复读取未过期标记应空: %q", rec.Body.String())
	}
	ch.Ring().Append([]byte("Q"))
	if rec := rawReq(t, h, "GET", "/agent/log?board=A&all=1", ""); rec.Body.String() != "Q" {
		t.Fatalf("新字节应在窗口内: %q", rec.Body.String())
	}
	// 寻址错误
	if rec := rawReq(t, h, "POST", "/agent/mark", `{"link":"L"}`); rec.Code != 404 {
		t.Fatalf("mark 未知 link 应 404: %d", rec.Code)
	}
	if rec := rawReq(t, h, "POST", "/agent/mark", `{"board":"NOPE"}`); rec.Code != 404 {
		t.Fatalf("mark 未知 board 应 404: %d", rec.Code)
	}
	if rec := rawReq(t, h, "GET", "/agent/log?board=A&link=L&all=1", ""); rec.Code != 400 {
		t.Fatalf("agent/log board+link 应 400")
	}
	if rec := rawReq(t, h, "GET", "/agent/log?link=L&all=1", ""); rec.Code != 404 {
		t.Fatalf("agent/log link 应 404: %d", rec.Code)
	}
}

func TestLogTruncatedAndDropped(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append(bytes.Repeat([]byte("x"), 65536+10))
	h := s.Handler()
	rec := rawReq(t, h, "GET", "/log?board=A&since=5&epoch=0", "")
	if rec.Code != 200 || rec.Body.Len() != 65536 || rec.Header().Get("X-Log-Truncated") != "1" ||
		rec.Header().Get("X-Log-Dropped") != "5" || rec.Header().Get("X-Log-Total") != "65546" {
		t.Fatalf("覆盖增量不符: %d len=%d %v", rec.Code, rec.Body.Len(), rec.Header())
	}
	rec = rawReq(t, h, "GET", "/log?board=A", "")
	if rec.Code != 200 || rec.Body.Len() != 65536 {
		t.Fatalf("默认读取应回退起点至 total-cap: len=%d", rec.Body.Len())
	}
}

func TestLogDownloadStripRawView(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	raw := "\x1b[31mRED\x1b[0m\x01ok\r\n中文\n"
	ch.Ring().Append([]byte(raw))
	h := s.Handler()

	rec := rawReq(t, h, "GET", "/log/download?board=A", "")
	if rec.Code != 200 || rec.Body.String() != "REDok\r\n中文\n" {
		t.Fatalf("默认下载应去 ANSI/C0: %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("Content-Type=%q", ct)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.Contains(cd, "attachment") || !strings.Contains(cd, `filename="A-log-20261227-123456.txt"`) {
		t.Fatalf("Content-Disposition=%q", cd)
	}
	if rec.Header().Get("X-Log-Epoch") != "0" || rec.Header().Get("X-Log-Total") != "24" {
		t.Fatalf("下载头不符: %v", rec.Header())
	}
	if rec := rawReq(t, h, "GET", "/log/download?board=A&raw=1", ""); rec.Body.String() != raw {
		t.Fatalf("raw=1 应原文: %q", rec.Body.String())
	}
	// 软清后：默认整环含旧内容，view=1 只含新内容
	rawReq(t, h, "POST", "/log/clear", `{"board":"A"}`)
	ch.Ring().Append([]byte("new\n"))
	if rec := rawReq(t, h, "GET", "/log/download?board=A", ""); rec.Body.String() != "REDok\r\n中文\nnew\n" {
		t.Fatalf("默认下载应整环有效区: %q", rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/log/download?board=A&view=1", ""); rec.Body.String() != "new\n" {
		t.Fatalf("view=1 应默认视图: %q", rec.Body.String())
	}
	// chars 在清洗后截尾
	ch.Ring().Append([]byte("\x1b[31mABC\x1b[0m"))
	if rec := rawReq(t, h, "GET", "/log/download?board=A&chars=3", ""); rec.Body.String() != "ABC" {
		t.Fatalf("chars=3 清洗后截尾不符: %q", rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/log/download?board=A&chars=0", ""); rec.Code != 400 {
		t.Fatalf("chars=0 应 400: %d", rec.Code)
	}
	if rec := rawReq(t, h, "GET", "/log/download?link=L", ""); rec.Code != 404 {
		t.Fatalf("link 下载应 404: %d", rec.Code)
	}
}

func TestLogDiskEndpoint(t *testing.T) {
	wd := t.TempDir()
	if err := os.WriteFile(filepath.Join(wd, "blocker"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, mgr := newLogTestServer(t, map[string]any{
		"BAD": map[string]any{
			"serial_device": "/dev/nonexistent", "auto_open": false, "enable": true,
			"log_enabled": true, "log_dir": filepath.Join(wd, "blocker", "sub"),
		},
	})
	_ = wd
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append([]byte("PRE\n"))
	h := s.Handler()

	if st := ch.Status(); st["log_disk_active"] != false || st["log_disk_path"] != "" {
		t.Fatalf("初始未启用: %v %v", st["log_disk_active"], st["log_disk_path"])
	}
	rec := rawReq(t, h, "POST", "/log/disk", `{"board":"A"}`)
	if rec.Code != 200 {
		t.Fatalf("开启磁盘日志失败: %d %q", rec.Code, rec.Body.String())
	}
	var st map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st["log_disk_active"] != true || st["log_disk_path"] == "" || !strings.Contains(st["log_disk_path"].(string), "logs") {
		t.Fatalf("开启后状态不符: %v", st)
	}
	path := st["log_disk_path"].(string)
	// enabled:false 关闭
	rec = rawReq(t, h, "POST", "/log/disk", `{"board":"A","enabled":false}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if rec.Code != 200 || st["log_disk_active"] != false || st["log_disk_path"] != "" {
		t.Fatalf("关闭后状态不符: %d %v", rec.Code, st)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读盘失败: %v", err)
	}
	if string(data) != "# ring-backfill\nPRE\n" {
		t.Fatalf("开启回填内容不符: %q", string(data))
	}
	// enabled:0 数字假 → 关闭态保持 false；缺省 → true；字符串忽略按 true
	rec = rawReq(t, h, "POST", "/log/disk", `{"board":"A","enabled":0}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if rec.Code != 200 || st["log_disk_active"] != false {
		t.Fatalf("enabled:0 应关闭: %v", st)
	}
	rec = rawReq(t, h, "POST", "/log/disk", `{"board":"A","enabled":"no"}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if rec.Code != 200 || st["log_disk_active"] != true {
		t.Fatalf("enabled 非布尔非数字应忽略按 true: %v", st)
	}
	rec = rawReq(t, h, "POST", "/log/disk", `{"board":"A","enabled":false}`)
	if rec.Code != 200 {
		t.Fatalf("再次关闭: %d", rec.Code)
	}
	// 目录不可用 → 400 固定文案且状态不变
	bad, _ := mgr.SerialChannel("BAD")
	rec = rawReq(t, h, "POST", "/log/disk", `{"board":"BAD"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "log disk toggle failed: log_dir empty or cannot open") {
		t.Fatalf("不可用目录应 400 固定文案: %d %q", rec.Code, rec.Body.String())
	}
	if bad.Status()["log_disk_active"] != false {
		t.Fatalf("失败后状态应不变")
	}
	// 寻址
	if rec := rawReq(t, h, "POST", "/log/disk", `{"link":"L"}`); rec.Code != 404 {
		t.Fatalf("未知 link 应 404: %d", rec.Code)
	}
	if rec := rawReq(t, h, "POST", "/log/disk", `{"board":"NOPE"}`); rec.Code != 404 {
		t.Fatalf("未知 board 应 404: %d", rec.Code)
	}
}

// 确认数组 JSON 体不破坏其他错误处理（readJSONBody 已测试）
func TestLogReadJSONBodyBad(t *testing.T) {
	s, _ := newLogTestServer(t, nil)
	h := s.Handler()
	if rec := rawReq(t, h, "POST", "/log/clear", `[1,2]`); rec.Code != 400 {
		t.Fatalf("非对象体应 400: %d", rec.Code)
	}
	if rec := rawReq(t, h, "POST", "/agent/mark", `not-json`); rec.Code != 400 {
		t.Fatalf("非法 JSON 应 400: %d", rec.Code)
	}
	_ = http.StatusOK
}
