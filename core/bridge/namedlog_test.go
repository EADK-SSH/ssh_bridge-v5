package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func namedLogTestManager(t *testing.T, wd string) *Manager {
	t.Helper()
	p := newFakeProvider()
	m := NewManager(Options{Provider: p, OS: "linux", WorkDir: wd})
	cfg := map[string]any{
		"default": map[string]any{"buffer_size": float64(65536)},
		"boards": map[string]any{
			"SER_X": map[string]any{
				"serial_device": "X1", "auto_open": false, "enable": true,
				"timestamp": false, "log_enabled": false, "log_dir": "mylogs",
			},
		},
	}
	m.ApplyConfig(cfg)
	return m
}

func TestNamedLogLifecycleCaptureAndArchive(t *testing.T) {
	wd := t.TempDir()
	m := namedLogTestManager(t, wd)
	defer m.Close()
	ch, err := m.SerialChannel("SER_X")
	if err != nil {
		t.Fatal(err)
	}
	// start 之前的输出不应进入命名日志，只影响 start_cursor
	ch.publishRX([]byte("BEFORE\n"))

	start, err := ch.StartNamedLog("启动测试", "第一行描述\r\n第二行描述\x00")
	if err != nil {
		t.Fatalf("StartNamedLog: %v", err)
	}
	if start.ID == "" || !strings.HasPrefix(start.ID, "nl-") {
		t.Fatalf("id 不符: %q", start.ID)
	}
	if start.Channel != "SER_X" || start.Name != "启动测试" || start.Description != "第一行描述\n第二行描述" {
		t.Fatalf("start 信息不符: %+v", start)
	}
	wantDir := filepath.Join(wd, "mylogs", "named")
	if filepath.Dir(start.Path) != wantDir {
		t.Fatalf("命名日志应位于 %s，实际 %s", wantDir, start.Path)
	}
	if start.StartTotal != uint64(len("BEFORE\n")) || start.StartEpoch != 0 {
		t.Fatalf("start_cursor 不符: epoch=%d total=%d", start.StartEpoch, start.StartTotal)
	}
	head := readFileStr(t, start.Path)
	for _, want := range []string{
		"# Named Log: 启动测试\n",
		"id: " + start.ID + "\n",
		"channel: SER_X\n",
		"started_at: ",
		"start_cursor: epoch=0 total=7\n",
		"description:\n第一行描述\n第二行描述\n",
		"\n\n===== LOG =====\n",
	} {
		if !strings.Contains(head, want) {
			t.Fatalf("文件头缺少 %q:\n%s", want, head)
		}
	}
	if strings.Contains(head, "BEFORE") {
		t.Fatalf("start 之前的历史不应写入命名日志:\n%s", head)
	}

	// 重复 start 冲突并带活动日志信息
	_, err = ch.StartNamedLog("另一个", "不应成功")
	var activeErr *NamedLogActiveError
	if !errors.Is(err, ErrNamedLogActive) || !errors.As(err, &activeErr) {
		t.Fatalf("重复 start 应返回 NamedLogActiveError: %v", err)
	}
	if activeErr.Active.ID != start.ID || activeErr.Active.Path != start.Path || activeErr.Active.Name != "启动测试" {
		t.Fatalf("冲突信息不符: %+v", activeErr.Active)
	}

	// 活动期间 RX：包含被拆到两块中的 ANSI 序列、中文与 C0 控制字符
	chunks := [][]byte{
		[]byte("A\x1b["),
		[]byte("31mB\x1b[0m\r\n"),
		[]byte("中文输出\x00\x07\n"),
		[]byte("\x1b]0;title\x07tail\n"),
	}
	var totalBytes uint64
	for _, c := range chunks {
		ch.publishRX(c)
		totalBytes += uint64(len(c))
	}

	// id 不匹配不能结束活动日志
	if _, err := ch.FinishNamedLog("nl-mismatch", "结果"); !errors.Is(err, ErrNamedLogIDMismatch) {
		t.Fatalf("id 不匹配应返回 ErrNamedLogIDMismatch: %v", err)
	}
	// 之后仍应继续被捕获
	ch.publishRX([]byte("STILL-CAPTURED\n"))
	totalBytes += uint64(len("STILL-CAPTURED\n"))

	fin, err := ch.FinishNamedLog(start.ID, "执行结果：通过\r\n第二条\x00")
	if err != nil {
		t.Fatalf("FinishNamedLog: %v", err)
	}
	if fin.ID != start.ID || fin.Name != "启动测试" || fin.Channel != "SER_X" || fin.Path != start.Path {
		t.Fatalf("finish 信息不符: %+v", fin)
	}
	if fin.CapturedBytes != totalBytes || fin.DroppedBytes != 0 {
		t.Fatalf("字节统计不符: captured=%d dropped=%d want=%d", fin.CapturedBytes, fin.DroppedBytes, totalBytes)
	}
	if fin.StartedAt.IsZero() || fin.EndedAt.IsZero() || fin.EndedAt.Before(fin.StartedAt) {
		t.Fatalf("时间不符: %v -> %v", fin.StartedAt, fin.EndedAt)
	}
	content := readFileStr(t, start.Path)
	if strings.Contains(content, "\x1b") || strings.Contains(content, "\x00") || strings.Contains(content, "\x07") {
		t.Fatalf("日志区应剥离 ANSI/C0: %q", content)
	}
	logPart := strings.SplitN(content, "===== LOG =====\n", 2)
	if len(logPart) != 2 {
		t.Fatalf("缺少 LOG 分隔: %q", content)
	}
	bodyAndFooter := logPart[1]
	resultIdx := strings.Index(bodyAndFooter, "\n===== RESULT =====\n")
	if resultIdx < 0 {
		t.Fatalf("缺少 RESULT 分隔: %q", bodyAndFooter)
	}
	body := bodyAndFooter[:resultIdx]
	for _, want := range []string{"AB\r\n", "中文输出\n", "tail\n", "STILL-CAPTURED\n"} {
		if !strings.Contains(body, want) {
			t.Fatalf("日志正文缺少 %q: %q", want, body)
		}
	}
	if strings.Contains(body, "BEFORE") || strings.Contains(body, "title") {
		t.Fatalf("日志正文不应包含 start 前内容或 OSC 标题: %q", body)
	}
	footer := bodyAndFooter[resultIdx:]
	for _, want := range []string{
		"===== RESULT =====\n",
		"ended_at: ",
		"captured_bytes: " + itoaU64(totalBytes) + "\n",
		"dropped_bytes: 0\n",
		"result:\n执行结果：通过\n第二条\n",
	} {
		if !strings.Contains(footer, want) {
			t.Fatalf("尾部缺少 %q:\n%s", want, footer)
		}
	}

	// finish 之后的输出不再进入旧文件；再次 finish 返回 not active
	ch.publishRX([]byte("AFTER\n"))
	if _, err := ch.FinishNamedLog(start.ID, "重复结束"); !errors.Is(err, ErrNamedLogNotActive) {
		t.Fatalf("重复 finish 应返回 ErrNamedLogNotActive: %v", err)
	}
	if got := readFileStr(t, start.Path); got != content {
		t.Fatalf("finish 后文件内容不应再变化")
	}

	// 归档：移动到 archive，原文件消失；重复归档幂等
	arc, err := ch.ArchiveNamedLog(start.ID)
	if err != nil {
		t.Fatalf("ArchiveNamedLog: %v", err)
	}
	if arc.AlreadyArchived || arc.SourcePath != start.Path || arc.ID != start.ID || arc.Name != "启动测试" || arc.Channel != "SER_X" {
		t.Fatalf("archive 信息不符: %+v", arc)
	}
	wantArcDir := filepath.Join(wd, "mylogs", "archive")
	if filepath.Dir(arc.Path) != wantArcDir {
		t.Fatalf("归档路径应在 %s，实际 %s", wantArcDir, arc.Path)
	}
	if _, err := os.Stat(start.Path); !os.IsNotExist(err) {
		t.Fatalf("归档后原文件应不存在: %v", err)
	}
	if got := readFileStr(t, arc.Path); got != content {
		t.Fatalf("归档后内容应保持不变")
	}
	arc2, err := ch.ArchiveNamedLog(start.ID)
	if err != nil {
		t.Fatalf("重复归档: %v", err)
	}
	if !arc2.AlreadyArchived || arc2.Path != arc.Path || arc2.SourcePath != "" {
		t.Fatalf("重复归档幂等信息不符: %+v", arc2)
	}

	// 活动日志不可归档；结束后可归档
	s2, err := ch.StartNamedLog("第二次", "测试活动归档拒绝")
	if err != nil {
		t.Fatalf("第二次 start: %v", err)
	}
	if _, err := ch.ArchiveNamedLog(s2.ID); !errors.Is(err, ErrNamedLogStillActive) {
		t.Fatalf("活动日志归档应返回 ErrNamedLogStillActive: %v", err)
	}
	if _, err := ch.FinishNamedLog("", "默认结束当前活动日志"); err != nil {
		t.Fatalf("id 留空 finish: %v", err)
	}
	if _, err := ch.ArchiveNamedLog(s2.ID); err != nil {
		t.Fatalf("第二次归档: %v", err)
	}
}

func itoaU64(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func TestNamedLogWriterQueueOverflow(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	w, err := newNamedLogWriter(namedLogWriterOpts{
		NamedDir: filepath.Join(dir, "named"), ArchiveDir: filepath.Join(dir, "archive"),
		Channel: "SER_Q", Name: "队列溢出", Description: "验证队列满丢最旧",
		ID: "nl-queue-test", StartedAt: now, Now: func() time.Time { return now },
		QueueCap: 16, Flush: time.Hour,
	})
	if err != nil {
		t.Fatalf("newNamedLogWriter: %v", err)
	}
	payload := make([]byte, 100)
	for i := range payload {
		payload[i] = byte('A' + i%26)
	}
	w.enqueue(payload)
	fin, err := w.finish("完成", now.Add(time.Second))
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if fin.CapturedBytes != 100 || fin.DroppedBytes != 84 {
		t.Fatalf("统计不符: captured=%d dropped=%d", fin.CapturedBytes, fin.DroppedBytes)
	}
	content := readFileStr(t, w.meta.Path)
	if !strings.Contains(content, string(payload[len(payload)-16:])) {
		t.Fatalf("文件应保留最新 16 字节: %q", content)
	}
	if !strings.Contains(content, "dropped_bytes: 84\n") || !strings.Contains(content, "captured_bytes: 100\n") {
		t.Fatalf("尾部统计不符: %q", content)
	}
}

func TestNamedLogShutdownAutoFinish(t *testing.T) {
	wd := t.TempDir()
	m := namedLogTestManager(t, wd)
	ch, err := m.SerialChannel("SER_X")
	if err != nil {
		t.Fatal(err)
	}
	start, err := ch.StartNamedLog("关闭自动收尾", "验证通道关闭时自动结束命名日志")
	if err != nil {
		t.Fatalf("StartNamedLog: %v", err)
	}
	ch.publishRX([]byte("before shutdown\n"))
	m.Close()
	content := readFileStr(t, start.Path)
	if !strings.Contains(content, "before shutdown\n") {
		t.Fatalf("关闭前输出应已写入: %q", content)
	}
	if !strings.Contains(content, "===== RESULT =====\n") || !strings.Contains(content, "通道已关闭，命名日志自动结束") {
		t.Fatalf("关闭时应自动追加结束尾部: %q", content)
	}
	// 再次调用 shutdown 不应重复追加
	ch.shutdownNamedLog()
	if got := readFileStr(t, start.Path); got != content {
		t.Fatalf("重复收尾不应改动文件")
	}
}

func TestNamedLogArchiveAfterRestart(t *testing.T) {
	wd := t.TempDir()
	m1 := namedLogTestManager(t, wd)
	ch1, err := m1.SerialChannel("SER_X")
	if err != nil {
		t.Fatal(err)
	}
	start, err := ch1.StartNamedLog("重启归档测试", "验证无内存记录时按文件扫描归档")
	if err != nil {
		t.Fatalf("StartNamedLog: %v", err)
	}
	ch1.publishRX([]byte("restart archive content\n"))
	if _, err := ch1.FinishNamedLog(start.ID, "已完成"); err != nil {
		t.Fatalf("FinishNamedLog: %v", err)
	}
	origContent := readFileStr(t, start.Path)
	m1.Close()

	m2 := namedLogTestManager(t, wd)
	defer m2.Close()
	ch2, err := m2.SerialChannel("SER_X")
	if err != nil {
		t.Fatal(err)
	}
	arc, err := ch2.ArchiveNamedLog(start.ID)
	if err != nil {
		t.Fatalf("重启后归档: %v", err)
	}
	if arc.AlreadyArchived || arc.SourcePath != start.Path || arc.Name != "重启归档测试" || arc.Channel != "SER_X" {
		t.Fatalf("重启后归档信息不符: %+v", arc)
	}
	if _, err := os.Stat(arc.Path); err != nil {
		t.Fatalf("归档文件不存在: %v", err)
	}
	if got := readFileStr(t, arc.Path); got != origContent {
		t.Fatalf("归档内容不一致")
	}
	arc2, err := ch2.ArchiveNamedLog(start.ID)
	if err != nil || !arc2.AlreadyArchived || arc2.Path != arc.Path {
		t.Fatalf("重启后重复归档应幂等: %+v err=%v", arc2, err)
	}
}

func TestNamedLogValidationAndUnavailableDir(t *testing.T) {
	// WorkDir 为空：log_dir 解析为空串，命名日志不可用
	mNoDir := NewManager(Options{Provider: newFakeProvider(), OS: "linux"})
	defer mNoDir.Close()
	mNoDir.ApplyConfig(map[string]any{
		"default": map[string]any{"buffer_size": float64(65536)},
		"boards": map[string]any{
			"SER_N": map[string]any{"serial_device": "N1", "auto_open": false, "enable": true},
		},
	})
	chNoDir, err := mNoDir.SerialChannel("SER_N")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := chNoDir.StartNamedLog("名称", "描述"); !errors.Is(err, ErrNamedLogDir) {
		t.Fatalf("无 log_dir 应返回 ErrNamedLogDir: %v", err)
	}
	if _, err := chNoDir.FinishNamedLog("", "结果"); !errors.Is(err, ErrNamedLogNotActive) {
		t.Fatalf("无活动日志 finish 应返回 ErrNamedLogNotActive: %v", err)
	}
	if _, err := chNoDir.ArchiveNamedLog("nl-doesnotexist"); !errors.Is(err, ErrNamedLogNotFound) {
		t.Fatalf("无此日志 archive 应返回 ErrNamedLogNotFound: %v", err)
	}

	wd := t.TempDir()
	m := namedLogTestManager(t, wd)
	defer m.Close()
	ch, err := m.SerialChannel("SER_X")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ch.StartNamedLog("   ", "描述"); !errors.Is(err, ErrBadParam) {
		t.Fatalf("空名称应返回 ErrBadParam: %v", err)
	}
	if _, err := ch.StartNamedLog("名称", " \x00 "); !errors.Is(err, ErrBadParam) {
		t.Fatalf("空描述应返回 ErrBadParam: %v", err)
	}
	if _, err := ch.FinishNamedLog("", "  "); !errors.Is(err, ErrBadParam) {
		t.Fatalf("空 result 应返回 ErrBadParam: %v", err)
	}
	if _, err := ch.FinishNamedLog("bad/id!", "结果"); !errors.Is(err, ErrNamedLogBadID) {
		t.Fatalf("非法 id finish 应返回 ErrNamedLogBadID: %v", err)
	}
	if _, err := ch.ArchiveNamedLog("../escape"); !errors.Is(err, ErrNamedLogBadID) {
		t.Fatalf("非法 id archive 应返回 ErrNamedLogBadID: %v", err)
	}
	if _, err := ch.StartNamedLog("名称", "描述"); err != nil {
		t.Fatalf("合法 start 失败: %v", err)
	}
	// 非法 result/id 校验失败不应破坏活动日志
	if _, err := ch.FinishNamedLog("", ""); !errors.Is(err, ErrBadParam) {
		t.Fatalf("空 result 应返回 ErrBadParam: %v", err)
	}
	if _, err := ch.FinishNamedLog("", "最终结果"); err != nil {
		t.Fatalf("校验失败后活动日志应仍可正常 finish: %v", err)
	}
}
