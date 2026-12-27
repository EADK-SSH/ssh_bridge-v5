package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readFileStr(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func TestDiskLoggerWriteDrainAndAppend(t *testing.T) {
	dir := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 27, 10, 0, 0, 0, time.Local) }
	o := diskLoggerOpts{Dir: dir, Name: "SER_A", Flush: 10 * time.Millisecond, Now: now}
	dl, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("newDiskLogger: %v", err)
	}
	p := dl.Path()
	if !strings.HasSuffix(p, "SER_A-20261227.log") {
		t.Fatalf("路径命名不符: %s", p)
	}
	dl.enqueue([]byte("line1\n"))
	dl.enqueue([]byte("line2\n"))
	dl.CloseDrain()
	if got := readFileStr(t, p); got != "line1\nline2\n" {
		t.Fatalf("抽干后内容不符: %q", got)
	}
	if dl.Dropped() != 0 {
		t.Fatalf("dropped=%d", dl.Dropped())
	}
	// 重新创建同名 logger（模拟重启）：追加不覆盖
	dl2, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	dl2.enqueue([]byte("line3\n"))
	dl2.CloseDrain()
	if got := readFileStr(t, p); got != "line1\nline2\nline3\n" {
		t.Fatalf("重启追加后内容不符: %q", got)
	}
}

func TestDiskLoggerQueueOverflowDropped(t *testing.T) {
	dir := t.TempDir()
	o := diskLoggerOpts{
		Dir: dir, Name: "Q", QueueCap: 16, MaxBytes: 1 << 20,
		Flush: time.Hour, // 不在测试期间定时落盘
		Now:   time.Now,
	}
	dl, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("newDiskLogger: %v", err)
	}
	// 连续入队 100 字节（队列只有 16 字节），必丢最旧
	payload := make([]byte, 100)
	for i := range payload {
		payload[i] = byte('A' + i%26)
	}
	dl.enqueue(payload)
	dl.CloseDrain()
	if dl.Dropped() == 0 {
		t.Fatalf("队列溢出应累计 dropped > 0")
	}
	got := readFileStr(t, dl.Path())
	if len(got) == 0 || !strings.HasSuffix(string(payload), got) {
		t.Fatalf("落盘内容应为最新尾部: len=%d", len(got))
	}
	if uint64(len(got))+dl.Dropped() != uint64(len(payload)) {
		t.Fatalf("written(%d)+dropped(%d) 应等于入队总量 %d", len(got), dl.Dropped(), len(payload))
	}
}

func TestDiskLoggerRotationAndPrune(t *testing.T) {
	dir := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 27, 10, 0, 0, 0, time.Local) }
	o := diskLoggerOpts{
		Dir: dir, Name: "R", MaxBytes: 100, MaxFiles: 2,
		Flush: 5 * time.Millisecond, Now: now,
	}
	dl, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("newDiskLogger: %v", err)
	}
	chunk := make([]byte, 60)
	for i := range chunk {
		chunk[i] = 'x'
	}
	// 7×60=420 字节：第 2、4、6 次写后触发轮转（.1/.2/.3），第 3 次轮转后裁剪最旧 → 剩 .2/.3 + 当前文件
	for i := 0; i < 7; i++ {
		dl.enqueue(chunk)
		time.Sleep(15 * time.Millisecond)
	}
	dl.CloseDrain()
	entries, _ := os.ReadDir(dir)
	var hists []string
	total := 0
	for _, e := range entries {
		total++
		if e.Name() != "R-20261227.log" {
			hists = append(hists, e.Name())
		}
	}
	if total != 3 {
		t.Fatalf("应保留当前文件 + 2 个历史文件，实际 %d: %v", total, entries)
	}
	if len(hists) != 2 {
		t.Fatalf("历史文件应保留 2 个: %v", hists)
	}
	if _, err := os.Stat(filepath.Join(dir, "R-20261227.1.log")); !os.IsNotExist(err) {
		t.Fatalf("最旧历史 .1 应被裁剪")
	}
	if _, err := os.Stat(filepath.Join(dir, "R-20261227.2.log")); err != nil {
		t.Fatalf("应保留 .2: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "R-20261227.3.log")); err != nil {
		t.Fatalf("应保留 .3: %v", err)
	}
	if got := readFileStr(t, filepath.Join(dir, "R-20261227.log")); len(got) != 60 {
		t.Fatalf("当前文件应有最后一批 60 字节，实际 %d", len(got))
	}
}

func TestDiskLoggerDayRollover(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 12, 27, 23, 59, 0, 0, time.Local)
	now := func() time.Time { return day }
	o := diskLoggerOpts{Dir: dir, Name: "D", Flush: 5 * time.Millisecond, Now: now}
	dl, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("newDiskLogger: %v", err)
	}
	dl.enqueue([]byte("day1\n"))
	dl.CloseDrain()
	day = time.Date(2026, 12, 28, 0, 1, 0, 0, time.Local)
	dl2, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("newDiskLogger day2: %v", err)
	}
	if !strings.HasSuffix(dl2.Path(), "D-20261228.log") {
		t.Fatalf("跨日应切新文件: %s", dl2.Path())
	}
	dl2.enqueue([]byte("day2\n"))
	dl2.CloseDrain()
	if readFileStr(t, filepath.Join(dir, "D-20261227.log")) != "day1\n" {
		t.Fatalf("day1 文件被改")
	}
	if readFileStr(t, filepath.Join(dir, "D-20261228.log")) != "day2\n" {
		t.Fatalf("day2 内容不符")
	}
}

func TestDiskLoggerIdleCloseReopen(t *testing.T) {
	dir := t.TempDir()
	o := diskLoggerOpts{Dir: dir, Name: "I", Flush: 10 * time.Millisecond, IdleClose: 40 * time.Millisecond, Now: time.Now}
	dl, err := newDiskLogger(o)
	if err != nil {
		t.Fatalf("newDiskLogger: %v", err)
	}
	dl.enqueue([]byte("first\n"))
	time.Sleep(120 * time.Millisecond) // 空闲关闭句柄
	dl.enqueue([]byte("second\n"))     // 下次写入以追加方式重开
	dl.CloseDrain()
	if got := readFileStr(t, dl.Path()); got != "first\nsecond\n" {
		t.Fatalf("空闲关闭再重开内容不符: %q", got)
	}
}

func TestChannelDiskBackfillToggleAndFailure(t *testing.T) {
	wd := t.TempDir()
	p := newFakeProvider()
	m := NewManager(Options{Provider: p, OS: "linux", WorkDir: wd})
	cfg := map[string]any{
		"default": map[string]any{"buffer_size": float64(65536)},
		"boards": map[string]any{
			"SER_X": map[string]any{
				"serial_device": "X1", "auto_open": false, "enable": true,
				"log_enabled": false, "log_dir": "mylogs",
			},
			"SER_BAD": map[string]any{
				"serial_device": "X2", "auto_open": false, "enable": true,
				"log_enabled": true, "log_dir": "blocker/sub",
			},
		},
	}
	// blocker 是一个普通文件，blocker/sub 无法建目录 → 启动启用失败但不影响通道
	if err := os.WriteFile(filepath.Join(wd, "blocker"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.ApplyConfig(cfg)
	defer m.Close()

	ch, err := m.SerialChannel("SER_X")
	if err != nil {
		t.Fatal(err)
	}
	if active, path, dropped := ch.DiskState(); active || path != "" || dropped != 0 {
		t.Fatalf("初始未启用状态不符: %v %q %d", active, path, dropped)
	}
	ch.publishRX([]byte("BEFORE\n"))
	// 运行期开启：回填 marker + 整环
	if err := ch.SetDiskLog(true); err != nil {
		t.Fatalf("SetDiskLog(true): %v", err)
	}
	active, path, _ := ch.DiskState()
	if !active || !strings.HasSuffix(path, "mylogs") && !strings.Contains(filepath.Base(path), "SER_X-") {
		t.Fatalf("开启后状态不符: %v %q", active, path)
	}
	if filepath.Dir(path) != filepath.Join(wd, "mylogs") {
		t.Fatalf("日志路径应在解析后的 log_dir 内: %s", path)
	}
	ch.publishRX([]byte("LIVE\n"))
	if err := ch.SetDiskLog(false); err != nil {
		t.Fatalf("SetDiskLog(false): %v", err)
	}
	if active, path, _ := ch.DiskState(); active || path != "" {
		t.Fatalf("关闭后状态不符: %v %q", active, path)
	}
	got := readFileStr(t, path)
	if !strings.HasPrefix(got, diskBackfillMarker+"BEFORE\n") || !strings.HasSuffix(got, "LIVE\n") {
		t.Fatalf("回填+实时内容不符: %q", got)
	}
	// 关闭期间不追加；重新开启再回填当前整环（BEFORE\nLIVE\n）
	ch.publishRX([]byte("MID\n"))
	if got2 := readFileStr(t, path); got2 != got {
		t.Fatalf("关闭期间不应写盘: %q", got2)
	}
	if err := ch.SetDiskLog(true); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if err := ch.SetDiskLog(false); err != nil {
		t.Fatalf("disable2: %v", err)
	}
	got = readFileStr(t, path)
	if !strings.HasSuffix(got, diskBackfillMarker+"BEFORE\nLIVE\nMID\n") {
		t.Fatalf("再次开启应回填当前整环: %q", got)
	}

	// 配置热应用 log_enabled true → 原地开启不重建（epoch 不变）
	ch.publishRX([]byte("\n"))
	cfg["boards"].(map[string]any)["SER_X"].(map[string]any)["log_enabled"] = true
	m.ApplyConfig(cfg)
	if ch.Status()["log_disk_active"] != true || ch.epoch() != 0 {
		t.Fatalf("配置 log_enabled 应原地开启磁盘日志: active=%v epoch=%d", ch.Status()["log_disk_active"], ch.epoch())
	}
	ch.publishRX([]byte("CFG\n"))
	// 配置改为关闭
	cfg["boards"].(map[string]any)["SER_X"].(map[string]any)["log_enabled"] = false
	m.ApplyConfig(cfg)
	if ch.Status()["log_disk_active"] != false || ch.epoch() != 0 {
		t.Fatalf("配置关闭磁盘日志应原地生效")
	}
	if !strings.HasSuffix(readFileStr(t, path), "# ring-backfill\nBEFORE\nLIVE\nMID\n\nCFG\n") {
		t.Fatalf("配置开启后应写入 CFG: %q", readFileStr(t, path))
	}

	// 目录不可用：返回 ErrLogDisk 且状态不变
	bad, err := m.SerialChannel("SER_BAD")
	if err != nil {
		t.Fatal(err)
	}
	if bad.Status()["log_disk_active"] != false {
		t.Fatalf("不可用目录不应启用")
	}
	if err := bad.SetDiskLog(true); !errors.Is(err, ErrLogDisk) {
		t.Fatalf("目录不可用应返回 ErrLogDisk: %v", err)
	}
	if bad.Status()["log_disk_active"] != false {
		t.Fatalf("失败后状态应保持未启用")
	}
}

func TestManagerResolveLogDir(t *testing.T) {
	m := NewManager(Options{OS: "linux", WorkDir: "/tmp/wd"})
	if got := m.resolveLogDir(""); got != filepath.Join("/tmp/wd", "logs") {
		t.Fatalf("空 log_dir 应解析为 work_dir/logs: %s", got)
	}
	if got := m.resolveLogDir("rel/logs"); got != filepath.Join("/tmp/wd", "rel/logs") {
		t.Fatalf("相对路径解析错误: %s", got)
	}
	abs := filepath.Join(t.TempDir(), "abslogs")
	if got := m.resolveLogDir(abs); got != filepath.Clean(abs) {
		t.Fatalf("绝对路径应保持: %s", got)
	}
	m2 := NewManager(Options{OS: "linux"})
	if got := m2.resolveLogDir("logs"); got != "" {
		t.Fatalf("测试环境无 WorkDir 应返回空（不落盘）: %q", got)
	}
}
