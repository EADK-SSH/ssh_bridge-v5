package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// 磁盘日志常量（设计文档 §2.6、§5）。
const (
	diskQueueCapDefault   = 2 << 20  // 2MiB 内存队列
	diskMaxBytesDefault   = 64 << 20 // 64MiB 轮转阈值
	diskMaxFilesDefault   = 32       // 保留最近 32 个历史文件
	diskFlushBatch        = 64 << 10 // 单批 64KiB
	diskFlushEveryDefault = 250 * time.Millisecond
	diskIdleCloseDefault  = 300 * time.Second
	diskBackfillMarker    = "# ring-backfill\n"
)

// ErrLogDisk 磁盘日志开关失败（HTTP 层映射 400 log disk toggle failed: log_dir empty or cannot open）。
var ErrLogDisk = errors.New("log disk toggle failed")

// diskLoggerOpts 是 DiskLogger 的构造参数（阈值/保留数/空闲可注入以便单测）。
type diskLoggerOpts struct {
	Dir       string
	Name      string
	MaxBytes  int64
	MaxFiles  int
	QueueCap  int
	Flush     time.Duration
	IdleClose time.Duration
	Now       func() time.Time
}

// DiskLogger 是每通道一个的磁盘日志旁路消费者（设计文档 §2.6）：
//   - RX 只调 enqueue 把字节复制进固定容量内存队列（满丢最旧并累计 dropped），绝不做磁盘 I/O；
//   - 独立 flusher 执行体批量出队写盘（单批 64KiB），入队唤醒 + 250ms 定期 flush+Sync；
//   - 当前文件 <dir>/<通道>-YYYYMMDD.log，跨日切换新文件；写满 MaxBytes 轮转为
//     <通道>-YYYYMMDD.N.log 并只保留最近 MaxFiles 个历史文件；
//   - 空闲 IdleClose 关闭句柄（保留意图，下次写入以追加方式重开）；
//   - CloseDrain 先抽干队列再停止并关闭文件，保证尾部不丢。
type DiskLogger struct {
	opts diskLoggerOpts

	mu       sync.Mutex
	q        []byte
	qHead    int
	qLen     int
	dropped  uint64
	path     string
	closed   bool
	stopOnce sync.Once

	// flusher 独占字段（仅在 flusher goroutine 访问）
	file     *os.File
	fileDay  string
	fileSize int64

	wakeCh chan struct{}
	stopCh chan struct{}
	doneCh chan struct{}
}

// sanitizeFileName 把通道名净化为安全文件名（只保留字母数字 _ . -，其余替换为 _，防路径穿越）。
func sanitizeFileName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	s := b.String()
	if s == "" || s == "." || s == ".." {
		return "_"
	}
	return s
}

// newDiskLogger 创建并启动磁盘日志（同步打开当前文件，失败返回错误）。
func newDiskLogger(o diskLoggerOpts) (*DiskLogger, error) {
	if o.Dir == "" {
		return nil, ErrLogDisk
	}
	if o.Name == "" {
		o.Name = "channel"
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = diskMaxBytesDefault
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = diskMaxFilesDefault
	}
	if o.QueueCap <= 0 {
		o.QueueCap = diskQueueCapDefault
	}
	if o.Flush <= 0 {
		o.Flush = diskFlushEveryDefault
	}
	if o.IdleClose <= 0 {
		o.IdleClose = diskIdleCloseDefault
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	d := &DiskLogger{
		opts:   o,
		q:      make([]byte, o.QueueCap),
		wakeCh: make(chan struct{}, 1),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	// 同步打开当前文件（目录不可建/不可写则立即失败，供 /log/disk 回滚）。
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return nil, ErrLogDisk
	}
	day := o.Now().Format("20060102")
	path := filepath.Join(o.Dir, sanitizeFileName(o.Name)+"-"+day+".log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, ErrLogDisk
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, ErrLogDisk
	}
	d.file = f
	d.fileDay = day
	d.fileSize = st.Size()
	d.path = path
	go d.run()
	return d, nil
}

// Path 返回当前日志文件路径。
func (d *DiskLogger) Path() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.path
}

// Dropped 返回因队列满被丢弃的字节数。
func (d *DiskLogger) Dropped() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dropped
}

// enqueue 把字节复制进内存队列（非阻塞、无 I/O）。队列满丢最旧并累计 dropped。
func (d *DiskLogger) enqueue(p []byte) {
	if len(p) == 0 {
		return
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	capn := len(d.q)
	if len(p) >= capn {
		// 新数据本身超过整队：全部旧数据丢弃，只保留 p 的最后 capn 字节。
		d.dropped += uint64(d.qLen) + uint64(len(p)-capn)
		d.qHead = 0
		d.qLen = capn
		copy(d.q, p[len(p)-capn:])
		d.mu.Unlock()
		d.signal()
		return
	}
	if over := d.qLen + len(p) - capn; over > 0 {
		d.qHead = (d.qHead + over) % capn
		d.qLen -= over
		d.dropped += uint64(over)
	}
	start := (d.qHead + d.qLen) % capn
	first := capn - start
	if first > len(p) {
		first = len(p)
	}
	copy(d.q[start:start+first], p[:first])
	if first < len(p) {
		copy(d.q[0:], p[first:])
	}
	d.qLen += len(p)
	d.mu.Unlock()
	d.signal()
}

func (d *DiskLogger) signal() {
	select {
	case d.wakeCh <- struct{}{}:
	default:
	}
}

// pop 从队列头部取出至多 max 字节到 dst 并返回实际字节数。
func (d *DiskLogger) pop(dst []byte) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.qLen == 0 {
		return 0
	}
	n := len(dst)
	if n > d.qLen {
		n = d.qLen
	}
	capn := len(d.q)
	first := capn - d.qHead
	if first > n {
		first = n
	}
	copy(dst[:first], d.q[d.qHead:d.qHead+first])
	if first < n {
		copy(dst[first:n], d.q[:n-first])
	}
	d.qHead = (d.qHead + n) % capn
	d.qLen -= n
	return n
}

// CloseDrain 停止接收新数据并抽干队列、Sync、关闭文件（幂等）。
func (d *DiskLogger) CloseDrain() {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	d.stopOnce.Do(func() { close(d.stopCh) })
	<-d.doneCh
}

func (d *DiskLogger) run() {
	defer close(d.doneCh)
	ticker := time.NewTicker(d.opts.Flush)
	defer ticker.Stop()
	buf := make([]byte, diskFlushBatch)
	lastActivity := d.opts.Now()
	lastSync := d.opts.Now()
	dirty := false
	for {
		select {
		case <-d.stopCh:
			// 抽干队列（可能不止一批），Sync 后关闭。
			for {
				n := d.pop(buf)
				if n == 0 {
					break
				}
				d.writeChunk(buf[:n])
			}
			d.syncAndMaybeRotate(true)
			d.closeFile()
			return
		case <-d.wakeCh:
			d.drainAvailable(buf)
			lastActivity = d.opts.Now()
			dirty = true
			if d.opts.Now().Sub(lastSync) >= d.opts.Flush {
				d.syncAndMaybeRotate(false)
				lastSync = d.opts.Now()
				dirty = false
			}
		case now := <-ticker.C:
			if !dirty {
				n := d.pop(buf)
				if n > 0 {
					d.writeChunk(buf[:n])
					dirty = true
					// 继续把当前已到达的都写完（避免每 250ms 只写一批）
					for {
						m := d.pop(buf)
						if m == 0 {
							break
						}
						d.writeChunk(buf[:m])
					}
				}
			}
			if dirty {
				d.syncAndMaybeRotate(false)
				lastSync = now
				dirty = false
			}
			if d.file != nil && now.Sub(lastActivity) >= d.opts.IdleClose {
				d.closeFile()
			}
		}
	}
}

// drainAvailable 把队列中当前已有的数据全部写出（每次 64KiB）。
func (d *DiskLogger) drainAvailable(buf []byte) {
	for {
		n := d.pop(buf)
		if n == 0 {
			return
		}
		d.writeChunk(buf[:n])
	}
}

// ensureFile 由 flusher 调用：按当前日期打开（追加）当前文件；跨日切换。
func (d *DiskLogger) ensureFile() bool {
	day := d.opts.Now().Format("20060102")
	want := filepath.Join(d.opts.Dir, sanitizeFileName(d.opts.Name)+"-"+day+".log")
	if d.file != nil && d.fileDay == day {
		return true
	}
	if d.file != nil {
		// 跨日：关闭旧日文件（保留为历史文件）
		_ = d.file.Sync()
		_ = d.file.Close()
		d.file = nil
	}
	if err := os.MkdirAll(d.opts.Dir, 0o755); err != nil {
		return false
	}
	f, err := os.OpenFile(want, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return false
	}
	d.file = f
	d.fileDay = day
	d.fileSize = st.Size()
	d.mu.Lock()
	d.path = want
	d.mu.Unlock()
	return true
}

// writeChunk 写出一批字节；写前若已到轮转阈值先轮转。写失败计为 dropped 并关闭句柄待下次重开。
func (d *DiskLogger) writeChunk(p []byte) {
	if len(p) == 0 {
		return
	}
	if d.file != nil && d.fileSize >= d.opts.MaxBytes {
		d.rotate()
	}
	if !d.ensureFile() {
		d.mu.Lock()
		d.dropped += uint64(len(p))
		d.mu.Unlock()
		return
	}
	n, err := d.file.Write(p)
	d.fileSize += int64(n)
	if err != nil || n < len(p) {
		d.mu.Lock()
		d.dropped += uint64(len(p) - n)
		d.mu.Unlock()
		d.closeFile()
	}
}

// syncAndMaybeRotate：Sync 当前文件；forceRotate（关闭抽干时）不额外触发轮转。
func (d *DiskLogger) syncAndMaybeRotate(forceRotate bool) {
	if d.file == nil {
		return
	}
	_ = d.file.Sync()
	if !forceRotate && d.fileSize >= d.opts.MaxBytes {
		d.rotate()
	}
}

func (d *DiskLogger) closeFile() {
	if d.file == nil {
		return
	}
	_ = d.file.Sync()
	_ = d.file.Close()
	d.file = nil
	d.fileDay = ""
}

// rotate 把当前文件改名为历史文件 <name>-<day>.<n>.log（n 递增），随后关闭句柄由下一次写入重开新文件。
func (d *DiskLogger) rotate() {
	if d.file == nil {
		return
	}
	_ = d.file.Sync()
	_ = d.file.Close()
	d.file = nil
	day := d.fileDay
	dir := d.opts.Dir
	base := sanitizeFileName(d.opts.Name) + "-" + day
	current := filepath.Join(dir, base+".log")
	if _, err := os.Stat(current); err == nil {
		// 历史文件序号取已有最大 n + 1（不复用已被裁剪的号，保持轮转先后可辨认）。
		maxN := 0
		if entries, err := os.ReadDir(dir); err == nil {
			histPrefix := base + "."
			for _, e := range entries {
				name := e.Name()
				if !strings.HasPrefix(name, histPrefix) || !strings.HasSuffix(name, ".log") {
					continue
				}
				mid := strings.TrimSuffix(strings.TrimPrefix(name, histPrefix), ".log")
				if mid == "" {
					continue
				}
				n := 0
				ok := true
				for i := 0; i < len(mid); i++ {
					if mid[i] < '0' || mid[i] > '9' {
						ok = false
						break
					}
					n = n*10 + int(mid[i]-'0')
					if n > 1<<30 {
						ok = false
						break
					}
				}
				if ok && n > maxN {
					maxN = n
				}
			}
		}
		hist := filepath.Join(dir, base+"."+itoaSmall(maxN+1)+".log")
		_ = os.Rename(current, hist)
	}
	d.fileDay = ""
	d.prune()
}

// prune 只保留最近 MaxFiles 个历史文件（排除当前活动文件 <name>-<today>.log）。
func (d *DiskLogger) prune() {
	entries, err := os.ReadDir(d.opts.Dir)
	if err != nil {
		return
	}
	prefix := sanitizeFileName(d.opts.Name) + "-"
	active := sanitizeFileName(d.opts.Name) + "-" + d.opts.Now().Format("20060102") + ".log"
	type histFile struct {
		path string
		mod  time.Time
	}
	var hists []histFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".log") || name == active {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		hists = append(hists, histFile{path: filepath.Join(d.opts.Dir, name), mod: info.ModTime()})
	}
	if len(hists) <= d.opts.MaxFiles {
		return
	}
	sort.Slice(hists, func(i, j int) bool {
		if hists[i].mod.Equal(hists[j].mod) {
			return hists[i].path < hists[j].path
		}
		return hists[i].mod.Before(hists[j].mod)
	})
	for _, h := range hists[:len(hists)-d.opts.MaxFiles] {
		_ = os.Remove(h.path)
	}
}

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
