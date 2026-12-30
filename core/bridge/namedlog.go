package bridge

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	logbuf "ssh-bridge-v5/core/log"
)

// 命名日志（POST /log/named，设计文档 §2.6.1）：
// AI 在开始一段操作前提供 name + description，开启独立日志文件；
// 这段操作期间的通道 RX 输出写入同一文件（头部为描述，随后是清洗后的日志记录）；
// 操作结束后提供 result，追加到文件尾部并结束保存；已结束的日志可按 id 归档到 archive 目录。
const (
	namedLogQueueCapDefault = 2 << 20
	namedLogFlushDefault    = 250 * time.Millisecond
	namedLogBatch           = 64 << 10
	namedLogDirName         = "named"
	namedLogArchiveDirName  = "archive"
	namedLogMaxNameRunes    = 120
	namedLogMaxTextBytes    = 8192
)

var (
	// ErrNamedLogDir 命名日志目录不可用（log_dir 为空或无法创建/打开文件）。
	ErrNamedLogDir = errors.New("named log start failed: log_dir empty or cannot open")
	// ErrNamedLogActive 通道已有活动命名日志。
	ErrNamedLogActive = errors.New("named log already active")
	// ErrNamedLogNotActive 通道当前没有活动命名日志。
	ErrNamedLogNotActive = errors.New("named log not active")
	// ErrNamedLogIDMismatch finish 传入的 id 与当前活动命名日志不一致。
	ErrNamedLogIDMismatch = errors.New("named log id mismatch")
	// ErrNamedLogStillActive 试图归档仍在记录的命名日志。
	ErrNamedLogStillActive = errors.New("named log still active")
	// ErrNamedLogNotFound 找不到指定 id 的命名日志文件。
	ErrNamedLogNotFound = errors.New("named log not found")
	// ErrNamedLogBadID 命名日志 id 非法（防路径穿越）。
	ErrNamedLogBadID = errors.New("invalid named log id")
)

// NamedLogStart 是 start 成功后返回的命名日志信息。
type NamedLogStart struct {
	ID          string
	Channel     string
	Name        string
	Description string
	Path        string
	StartedAt   time.Time
	StartEpoch  uint32
	StartTotal  uint64
}

// NamedLogFinish 是 finish 成功后返回的命名日志信息。
type NamedLogFinish struct {
	ID            string
	Channel       string
	Name          string
	Path          string
	StartedAt     time.Time
	EndedAt       time.Time
	CapturedBytes uint64
	DroppedBytes  uint64
}

// NamedLogArchive 是 archive 成功后返回的命名日志信息。
type NamedLogArchive struct {
	ID              string
	Channel         string
	Name            string
	Path            string
	SourcePath      string
	ArchivedAt      time.Time
	AlreadyArchived bool
}

// NamedLogActiveError 携带当前活动命名日志信息，供 HTTP 层返回冲突详情。
type NamedLogActiveError struct {
	Active NamedLogStart
}

func (e *NamedLogActiveError) Error() string { return ErrNamedLogActive.Error() }
func (e *NamedLogActiveError) Unwrap() error { return ErrNamedLogActive }

type namedLogWriterOpts struct {
	NamedDir    string
	ArchiveDir  string
	Channel     string
	Name        string
	Description string
	ID          string
	StartedAt   time.Time
	StartEpoch  uint32
	StartTotal  uint64
	Now         func() time.Time
	QueueCap    int
	Flush       time.Duration
}

type namedLogWriter struct {
	meta namedLogStartInternal

	mu       sync.Mutex
	q        []byte
	qHead    int
	qLen     int
	captured uint64
	dropped  uint64
	closed   bool
	footer   []byte
	stopOnce sync.Once
	writeErr error

	file   *os.File
	wakeCh chan struct{}
	stopCh chan struct{}
	doneCh chan struct{}
	flush  time.Duration
}

type namedLogStartInternal struct {
	NamedLogStart
	NamedDir   string
	ArchiveDir string
}

type namedLogRecord struct {
	start         NamedLogStart
	namedDir      string
	archiveDir    string
	path          string
	endedAt       time.Time
	capturedBytes uint64
	droppedBytes  uint64
	archived      bool
	archivedAt    time.Time
}

// normalizeNamedLogText 统一换行并去除 NUL 等不可打印 C0/DEL 字节（保留换行与 Tab），裁剪首尾空白。
func normalizeNamedLogText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			// 丢弃不可打印控制字符
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func normalizeNamedLogName(s string) string {
	s = normalizeNamedLogText(s)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.TrimSpace(s)
}

// namedLogSafeName 把日志名称净化为适合跨平台文件名的片段（保留 Unicode 字母数字，其他替换为 _）。
func namedLogSafeName(name string) string {
	var b strings.Builder
	n := 0
	for _, r := range name {
		if n >= 40 {
			break
		}
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		n++
	}
	s := strings.Trim(b.String(), "._-")
	if s == "" {
		return "log"
	}
	return s
}

func validNamedLogID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

var namedLogIDSeq atomic.Uint64

func newNamedLogID(now time.Time) string {
	stamp := now.UTC().Format("20060102-150405")
	var rb [4]byte
	if _, err := rand.Read(rb[:]); err == nil {
		return fmt.Sprintf("nl-%s-%s", stamp, hex.EncodeToString(rb[:]))
	}
	return fmt.Sprintf("nl-%s-%08x", stamp, uint32(namedLogIDSeq.Add(1)))
}

func namedLogTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func buildNamedLogHeader(m NamedLogStart) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# Named Log: %s\n", m.Name)
	fmt.Fprintf(&b, "id: %s\n", m.ID)
	fmt.Fprintf(&b, "channel: %s\n", m.Channel)
	fmt.Fprintf(&b, "started_at: %s\n", namedLogTime(m.StartedAt))
	fmt.Fprintf(&b, "start_cursor: epoch=%d total=%d\n", m.StartEpoch, m.StartTotal)
	b.WriteString("description:\n")
	b.WriteString(m.Description)
	b.WriteString("\n\n===== LOG =====\n")
	return []byte(b.String())
}

func buildNamedLogFooter(endedAt time.Time, captured, dropped uint64, result string) []byte {
	var b strings.Builder
	b.WriteString("\n===== RESULT =====\n")
	fmt.Fprintf(&b, "ended_at: %s\n", namedLogTime(endedAt))
	fmt.Fprintf(&b, "captured_bytes: %d\n", captured)
	fmt.Fprintf(&b, "dropped_bytes: %d\n", dropped)
	b.WriteString("result:\n")
	b.WriteString(result)
	b.WriteString("\n")
	return []byte(b.String())
}

// newNamedLogWriter 同步创建并打开独立日志文件、写入文件头，然后启动异步写线程。
// 目录不可创建或文件无法打开时返回 ErrNamedLogDir。
func newNamedLogWriter(o namedLogWriterOpts) (*namedLogWriter, error) {
	if strings.TrimSpace(o.NamedDir) == "" || strings.TrimSpace(o.ID) == "" {
		return nil, ErrNamedLogDir
	}
	if o.QueueCap <= 0 {
		o.QueueCap = namedLogQueueCapDefault
	}
	if o.Flush <= 0 {
		o.Flush = namedLogFlushDefault
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if err := os.MkdirAll(o.NamedDir, 0o755); err != nil {
		return nil, ErrNamedLogDir
	}
	base := fmt.Sprintf("%s-%s-%s.log", o.StartedAt.UTC().Format("20060102-150405"), namedLogSafeName(o.Name), o.ID)
	path := filepath.Join(o.NamedDir, base)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, ErrNamedLogDir
	}
	meta := namedLogStartInternal{
		NamedLogStart: NamedLogStart{
			ID:          o.ID,
			Channel:     o.Channel,
			Name:        o.Name,
			Description: o.Description,
			Path:        path,
			StartedAt:   o.StartedAt,
			StartEpoch:  o.StartEpoch,
			StartTotal:  o.StartTotal,
		},
		NamedDir:   o.NamedDir,
		ArchiveDir: o.ArchiveDir,
	}
	if _, err := f.Write(buildNamedLogHeader(meta.NamedLogStart)); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, ErrNamedLogDir
	}
	w := &namedLogWriter{
		meta:   meta,
		q:      make([]byte, o.QueueCap),
		file:   f,
		flush:  o.Flush,
		wakeCh: make(chan struct{}, 1),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	go w.run()
	return w, nil
}

// enqueue 把 RX 字节复制进内存队列（非阻塞、无 I/O）。队列满丢最旧并累计 dropped。
func (w *namedLogWriter) enqueue(p []byte) {
	if len(p) == 0 {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.captured += uint64(len(p))
	capn := len(w.q)
	if len(p) >= capn {
		w.dropped += uint64(w.qLen) + uint64(len(p)-capn)
		w.qHead = 0
		w.qLen = capn
		copy(w.q, p[len(p)-capn:])
		w.mu.Unlock()
		w.signal()
		return
	}
	if over := w.qLen + len(p) - capn; over > 0 {
		w.qHead = (w.qHead + over) % capn
		w.qLen -= over
		w.dropped += uint64(over)
	}
	start := (w.qHead + w.qLen) % capn
	first := capn - start
	if first > len(p) {
		first = len(p)
	}
	copy(w.q[start:start+first], p[:first])
	if first < len(p) {
		copy(w.q[0:], p[first:])
	}
	w.qLen += len(p)
	w.mu.Unlock()
	w.signal()
}

func (w *namedLogWriter) signal() {
	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

func (w *namedLogWriter) pop(dst []byte) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.qLen == 0 {
		return 0
	}
	n := len(dst)
	if n > w.qLen {
		n = w.qLen
	}
	capn := len(w.q)
	first := capn - w.qHead
	if first > n {
		first = n
	}
	copy(dst[:first], w.q[w.qHead:w.qHead+first])
	if first < n {
		copy(dst[first:n], w.q[:n-first])
	}
	w.qHead = (w.qHead + n) % capn
	w.qLen -= n
	return n
}

// finish 停止接收新字节、抽干队列、写入结果尾部并 Sync/关闭文件。
func (w *namedLogWriter) finish(result string, endedAt time.Time) (NamedLogFinish, error) {
	w.mu.Lock()
	first := !w.closed
	var captured, dropped uint64
	if first {
		captured = w.captured
		dropped = w.dropped
		w.closed = true
		w.footer = buildNamedLogFooter(endedAt, captured, dropped, result)
	} else {
		captured = w.captured
		dropped = w.dropped
	}
	w.mu.Unlock()
	if first {
		w.stopOnce.Do(func() { close(w.stopCh) })
	}
	<-w.doneCh
	return NamedLogFinish{
		ID:            w.meta.ID,
		Channel:       w.meta.Channel,
		Name:          w.meta.Name,
		Path:          w.meta.Path,
		StartedAt:     w.meta.StartedAt,
		EndedAt:       endedAt,
		CapturedBytes: captured,
		DroppedBytes:  dropped,
	}, w.writeErr
}

func (w *namedLogWriter) writeRaw(p []byte) {
	if len(p) == 0 || w.file == nil {
		return
	}
	n, err := w.file.Write(p)
	if err != nil || n < len(p) {
		if w.writeErr == nil {
			if err == nil {
				w.writeErr = io.ErrShortWrite
			} else {
				w.writeErr = err
			}
		}
	}
}

func (w *namedLogWriter) run() {
	defer close(w.doneCh)
	ticker := time.NewTicker(w.flush)
	defer ticker.Stop()
	var stripper logbuf.ControlStripper
	buf := make([]byte, namedLogBatch)
	dirty := false

	drain := func() {
		for {
			n := w.pop(buf)
			if n == 0 {
				return
			}
			w.writeRaw(stripper.Write(buf[:n]))
		}
	}

	for {
		select {
		case <-w.stopCh:
			drain()
			w.writeRaw(w.footer)
			if w.file != nil {
				if err := w.file.Sync(); err != nil && w.writeErr == nil {
					w.writeErr = err
				}
				if err := w.file.Close(); err != nil && w.writeErr == nil {
					w.writeErr = err
				}
				w.file = nil
			}
			return
		case <-w.wakeCh:
			drain()
			dirty = true
		case <-ticker.C:
			if dirty && w.file != nil {
				if err := w.file.Sync(); err != nil && w.writeErr == nil {
					w.writeErr = err
				}
				dirty = false
			}
		}
	}
}

// StartNamedLog 为通道开启命名日志：在同一个 pubMu 边界内记录起始游标、写文件头并挂接 RX 旁路，
// 因此只捕获 start 之后的新输出，不包含此前环内历史。每通道同一时刻只允许一个活动命名日志。
func (c *SerialChannel) StartNamedLog(name, description string) (*NamedLogStart, error) {
	name = normalizeNamedLogName(name)
	description = normalizeNamedLogText(description)
	if name == "" {
		return nil, fmt.Errorf("%w: name required", ErrBadParam)
	}
	if description == "" {
		return nil, fmt.Errorf("%w: description required", ErrBadParam)
	}

	c.namedMu.Lock()
	defer c.namedMu.Unlock()

	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	if c.activeNamed != nil {
		return nil, &NamedLogActiveError{Active: c.activeNamed.meta.NamedLogStart}
	}
	if c.logDir == "" {
		return nil, ErrNamedLogDir
	}
	now := c.now()
	namedDir := filepath.Join(c.logDir, namedLogDirName)
	archiveDir := filepath.Join(c.logDir, namedLogArchiveDirName)
	meta := NamedLogStart{
		ID:          newNamedLogID(now),
		Channel:     c.name,
		Name:        name,
		Description: description,
		StartedAt:   now,
		StartEpoch:  c.ring.Epoch(),
		StartTotal:  c.ring.Total(),
	}
	w, err := newNamedLogWriter(namedLogWriterOpts{
		NamedDir:    namedDir,
		ArchiveDir:  archiveDir,
		Channel:     meta.Channel,
		Name:        meta.Name,
		Description: meta.Description,
		ID:          meta.ID,
		StartedAt:   meta.StartedAt,
		StartEpoch:  meta.StartEpoch,
		StartTotal:  meta.StartTotal,
		Now:         c.now,
	})
	if err != nil {
		return nil, err
	}
	c.activeNamed = w
	start := w.meta.NamedLogStart
	return &start, nil
}

// FinishNamedLog 结束通道当前活动命名日志：追加 result 描述到文件尾部，抽干并关闭文件。
// id 为空表示结束当前活动日志；非空时必须与活动日志 id 一致。
func (c *SerialChannel) FinishNamedLog(id, result string) (*NamedLogFinish, error) {
	result = normalizeNamedLogText(result)
	if result == "" {
		return nil, fmt.Errorf("%w: result required", ErrBadParam)
	}
	id = strings.TrimSpace(id)
	if id != "" && !validNamedLogID(id) {
		return nil, ErrNamedLogBadID
	}

	c.namedMu.Lock()
	defer c.namedMu.Unlock()

	c.pubMu.Lock()
	w := c.activeNamed
	if w == nil {
		c.pubMu.Unlock()
		return nil, ErrNamedLogNotActive
	}
	if id != "" && id != w.meta.ID {
		c.pubMu.Unlock()
		return nil, ErrNamedLogIDMismatch
	}
	c.activeNamed = nil
	c.pubMu.Unlock()

	endedAt := c.now()
	res, err := w.finish(result, endedAt)
	c.storeNamedRecord(w, res, endedAt)
	if err != nil {
		return &res, err
	}
	return &res, nil
}

func (c *SerialChannel) storeNamedRecord(w *namedLogWriter, res NamedLogFinish, endedAt time.Time) {
	if c.namedLogs == nil {
		c.namedLogs = make(map[string]*namedLogRecord)
	}
	c.namedLogs[w.meta.ID] = &namedLogRecord{
		start:         w.meta.NamedLogStart,
		namedDir:      w.meta.NamedDir,
		archiveDir:    w.meta.ArchiveDir,
		path:          w.meta.Path,
		endedAt:       endedAt,
		capturedBytes: res.CapturedBytes,
		droppedBytes:  res.DroppedBytes,
	}
}

// shutdownNamedLog 在通道永久关闭时收尾仍在记录的活动命名日志，避免文件句柄和写入线程泄漏。
func (c *SerialChannel) shutdownNamedLog() {
	c.namedMu.Lock()
	defer c.namedMu.Unlock()
	c.pubMu.Lock()
	w := c.activeNamed
	c.activeNamed = nil
	c.pubMu.Unlock()
	if w == nil {
		return
	}
	endedAt := c.now()
	res, _ := w.finish(normalizeNamedLogText("通道已关闭，命名日志自动结束（未收到 AI 结果描述）。"), endedAt)
	c.storeNamedRecord(w, res, endedAt)
}

// ArchiveNamedLog 把已结束的命名日志移动到通道日志目录下的 archive 子目录。
// 支持本进程记录以及进程重启后按 id 在 named/archive 目录中扫描定位；重复归档幂等。
func (c *SerialChannel) ArchiveNamedLog(id string) (*NamedLogArchive, error) {
	id = strings.TrimSpace(id)
	if !validNamedLogID(id) {
		return nil, ErrNamedLogBadID
	}

	c.namedMu.Lock()
	defer c.namedMu.Unlock()

	c.pubMu.Lock()
	active := c.activeNamed
	c.pubMu.Unlock()
	if active != nil && active.meta.ID == id {
		return nil, ErrNamedLogStillActive
	}

	now := c.now()
	if rec := c.namedLogs[id]; rec != nil {
		if rec.archived {
			return &NamedLogArchive{
				ID:              rec.start.ID,
				Channel:         rec.start.Channel,
				Name:            rec.start.Name,
				Path:            rec.path,
				ArchivedAt:      rec.archivedAt,
				AlreadyArchived: true,
			}, nil
		}
		archiveDir := rec.archiveDir
		if archiveDir == "" {
			archiveDir = filepath.Join(filepath.Dir(rec.namedDir), namedLogArchiveDirName)
		}
		src := rec.path
		dst := filepath.Join(archiveDir, filepath.Base(src))
		if err := os.MkdirAll(archiveDir, 0o755); err != nil {
			return nil, err
		}
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				return nil, ErrNamedLogNotFound
			}
			return nil, err
		}
		if err := os.Rename(src, dst); err != nil {
			return nil, err
		}
		rec.path = dst
		rec.archived = true
		rec.archivedAt = now
		return &NamedLogArchive{
			ID:         rec.start.ID,
			Channel:    rec.start.Channel,
			Name:       rec.start.Name,
			Path:       dst,
			SourcePath: src,
			ArchivedAt: now,
		}, nil
	}

	if c.logDir == "" {
		return nil, ErrNamedLogNotFound
	}
	archiveDir := filepath.Join(c.logDir, namedLogArchiveDirName)
	namedDir := filepath.Join(c.logDir, namedLogDirName)
	if p := findNamedLogFile(archiveDir, id); p != "" {
		meta := readNamedLogMetadata(p, c.name)
		at := now
		if fi, err := os.Stat(p); err == nil {
			at = fi.ModTime()
		}
		return &NamedLogArchive{
			ID:              id,
			Channel:         meta.Channel,
			Name:            meta.Name,
			Path:            p,
			ArchivedAt:      at,
			AlreadyArchived: true,
		}, nil
	}
	src := findNamedLogFile(namedDir, id)
	if src == "" {
		return nil, ErrNamedLogNotFound
	}
	meta := readNamedLogMetadata(src, c.name)
	dst := filepath.Join(archiveDir, filepath.Base(src))
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(src, dst); err != nil {
		return nil, err
	}
	return &NamedLogArchive{
		ID:         id,
		Channel:    meta.Channel,
		Name:       meta.Name,
		Path:       dst,
		SourcePath: src,
		ArchivedAt: now,
	}, nil
}

func findNamedLogFile(dir, id string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	suffix := "-" + id + ".log"
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), suffix) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// readNamedLogMetadata 从命名日志文件头读取 name/channel/id/started_at（最多读前 4KiB）。
func readNamedLogMetadata(path, fallbackChannel string) NamedLogStart {
	meta := NamedLogStart{Channel: fallbackChannel, Name: "named"}
	f, err := os.Open(path)
	if err != nil {
		return meta
	}
	defer f.Close()
	r := bufio.NewReader(io.LimitReader(f, 4096))
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "# Named Log: "):
			meta.Name = strings.TrimSpace(strings.TrimPrefix(line, "# Named Log: "))
		case strings.HasPrefix(line, "id: "):
			meta.ID = strings.TrimSpace(strings.TrimPrefix(line, "id: "))
		case strings.HasPrefix(line, "channel: "):
			if v := strings.TrimSpace(strings.TrimPrefix(line, "channel: ")); v != "" {
				meta.Channel = v
			}
		case strings.HasPrefix(line, "started_at: "):
			if t, e := time.Parse(time.RFC3339, strings.TrimSpace(strings.TrimPrefix(line, "started_at: "))); e == nil {
				meta.StartedAt = t
			}
		case line == "===== LOG =====":
			if meta.Name == "" {
				meta.Name = "named"
			}
			return meta
		}
		if err != nil {
			break
		}
	}
	return meta
}
