package bridge

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"ssh-bridge-v5/core/cmdq"
	"ssh-bridge-v5/core/log"
	"ssh-bridge-v5/platform/common"
)

// 串口的可运行期修改字段（/serial/configure）。
type SerialUpdate struct {
	BaudRate    *int
	DataBits    *int
	Parity      *string
	StopBits    *string
	FlowControl *string
	Timestamp   *bool
	DTR         *bool
	RTS         *bool
}

// 通用运行期修改字段（/channel/configure 的串口子集）。
type RuntimeUpdate struct {
	Timestamp    *bool
	Encoding     *string
	Discoverable *bool
}

type channelState struct {
	port            common.SerialPort
	running         bool
	wantOpen        bool
	connected       bool
	connectedSince  time.Time
	everConnected   bool
	lastErr         string
	lastErrIsAuth   bool
	rxBytes         uint64
	txBytes         uint64
	reconnects      uint64
	connectFailures uint64
	writeErrors     uint64
	lastRxAt        time.Time
	lastTxAt        time.Time
	closed          bool
	width           int
	height          int
	nextRetry       time.Time
}

// SerialChannel 是一个串口通道实例：持有日志环、TX 队列、串口句柄与 RX/TX/重连执行体。
type SerialChannel struct {
	name     string
	provider common.SerialProvider
	now      func() time.Time

	q     *cmdq.Queue
	ring  *logbuf.Ring
	baker *logbuf.Baker
	tsOn  atomic.Bool

	// 日志发布与磁盘日志（pubMu 保证 ring.Append 与磁盘/命名日志入队的顺序一致，无重叠无缺口）。
	pubMu           sync.Mutex
	disk            *DiskLogger
	lastDiskDropped uint64
	logDir          string          // 解析后的绝对日志目录（空 = 不可用，不启用磁盘/命名日志）
	activeNamed     *namedLogWriter // 活动命名日志（由 pubMu 保护，RX 路径仅入队）

	// 命名日志控制面与进程内记录（namedMu 串行化 start/finish/archive；锁序恒为 namedMu → pubMu）。
	namedMu   sync.Mutex
	namedLogs map[string]*namedLogRecord

	specMu sync.RWMutex
	spec   SerialSpec

	opMu    sync.Mutex // 串行化控制面（open/close/configure/reconnect/lines/break 与重连尝试）
	stateMu sync.Mutex
	st      channelState

	execMu sync.Mutex   // 仅 /agent/exec 使用的通道执行互斥锁（§2.2.3）
	active atomic.Int64 // 通道相关活动任务计数（/command_block、/agent/exec、/send_keys、/expect）

	wakeCh  chan struct{} // 仅唤醒 reconcileLoop（缓冲 1，非广播）
	stateCh chan struct{} // 端口/连接状态变化广播（关闭-重建模式，受 stateMu 保护）
	stopCh  chan struct{}
	wg      sync.WaitGroup

	authFailures      atomic.Uint64
	keepaliveFailures atomic.Uint64

	// 输入来源标签（网页终端着色用；不进入日志字节，不影响 /log 原文与下载）。
	tagMu          sync.Mutex
	inputTags      []InputTag
	nextInputTagID uint64
}

func newSerialChannel(spec SerialSpec, epoch uint32, provider common.SerialProvider, now func() time.Time, logDir string) *SerialChannel {
	if now == nil {
		now = time.Now
	}
	ring, err := logbuf.New(spec.BufferSize)
	if err != nil {
		// parseBoardSpec 已保证容量合法；万一兜底到最小容量。
		ring, _ = logbuf.New(logbuf.MinCap)
	}
	ring.SetEpoch(epoch)
	baker := logbuf.NewBaker(now)
	baker.SetEnabled(spec.Timestamp)
	c := &SerialChannel{
		name:     spec.Name,
		provider: provider,
		now:      now,
		q:        cmdq.New(breakQueueCapacity),
		ring:     ring,
		baker:    baker,
		spec:     spec,
		logDir:   logDir,
		wakeCh:   make(chan struct{}, 1),
		stateCh:  make(chan struct{}),
		stopCh:   make(chan struct{}),
	}
	c.tsOn.Store(spec.Timestamp)
	c.st = channelState{
		running:  spec.Enabled,
		wantOpen: spec.Enabled && spec.AutoOpen,
		width:    defaultWidth,
		height:   defaultHeight,
	}
	if spec.IsLink {
		c.st.width = spec.Width
		c.st.height = spec.Height
	}
	if spec.LogEnabled && logDir != "" {
		// 新通道环为空，无需回填标记；目录不可用时静默不启用（状态 log_disk_active=false）。
		_ = c.diskEnableLocked(false)
	}
	c.wg.Add(3)
	go c.reconcileLoop()
	go c.rxLoop()
	go c.txLoop()
	if spec.Enabled && spec.AutoOpen {
		c.wake()
	}
	return c
}

// publishRX 是 RX 入环的唯一入口：同锁内先写日志环、再复制入磁盘旁路队列（设计文档 §2.3）。
func (c *SerialChannel) publishRX(data []byte) {
	if len(data) == 0 {
		return
	}
	c.pubMu.Lock()
	c.ring.Append(data)
	if c.disk != nil {
		c.disk.enqueue(data)
	}
	if c.activeNamed != nil {
		c.activeNamed.enqueue(data)
	}
	c.pubMu.Unlock()
}

// diskEnableLocked 启用磁盘日志（调用方必须持有 pubMu）。backfill=true 时先写
// "# ring-backfill" 标记再写当前整环内容（运行期开启回填，§2.6）。
func (c *SerialChannel) diskEnableLocked(backfill bool) error {
	if c.disk != nil {
		return nil
	}
	if c.logDir == "" {
		return fmt.Errorf("%w: log_dir empty or cannot open", ErrLogDisk)
	}
	dl, err := newDiskLogger(diskLoggerOpts{Dir: c.logDir, Name: c.name, Now: c.now})
	if err != nil {
		return fmt.Errorf("%w: log_dir empty or cannot open", ErrLogDisk)
	}
	if backfill {
		dl.enqueue([]byte(diskBackfillMarker))
		snap := c.ring.Snapshot(true)
		if len(snap.Data) > 0 {
			dl.enqueue(snap.Data)
		}
	}
	c.disk = dl
	return nil
}

// diskDisableLocked 停用并抽干磁盘日志（调用方必须持有 pubMu）；保留 dropped 供状态展示。
func (c *SerialChannel) diskDisableLocked() {
	dl := c.disk
	if dl == nil {
		return
	}
	c.disk = nil
	c.lastDiskDropped = dl.Dropped()
	dl.CloseDrain()
}

// SetDiskLog 运行期开关磁盘日志（POST /log/disk）：开启时回填当前整环并归零 dropped；
// 关闭时先抽干队列再停止（保留 dropped 展示）；目录不可用返回 ErrLogDisk 且状态不变。
func (c *SerialChannel) SetDiskLog(enabled bool) error {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	if enabled {
		if c.disk != nil {
			return nil
		}
		c.lastDiskDropped = 0
		return c.diskEnableLocked(true)
	}
	c.diskDisableLocked()
	return nil
}

// DiskState 返回磁盘日志状态：active（是否启用）、当前文件路径、dropped 字节数。
func (c *SerialChannel) DiskState() (active bool, path string, dropped uint64) {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	if c.disk != nil {
		return true, c.disk.Path(), c.disk.Dropped()
	}
	return false, "", c.lastDiskDropped
}

func (c *SerialChannel) wake() {
	select {
	case c.wakeCh <- struct{}{}:
	default:
	}
}

// stateChan 返回当前状态广播通道（下次端口/连接状态变化时关闭）。
func (c *SerialChannel) stateChan() <-chan struct{} {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.stateCh
}

// broadcastLocked 唤醒所有等待状态变化的 RX/TX 执行体；调用方必须持有 stateMu。
func (c *SerialChannel) broadcastLocked() {
	close(c.stateCh)
	c.stateCh = make(chan struct{})
}

func (c *SerialChannel) specSnapshot() SerialSpec {
	c.specMu.RLock()
	defer c.specMu.RUnlock()
	return c.spec
}

func (c *SerialChannel) stateSnapshot() channelState {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.st
}

func (c *SerialChannel) currentPort() common.SerialPort {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.st.port
}

// openSerialDevice 返回串口通道当前已打开的物理设备；未打开或 Link 返回 false。
func (c *SerialChannel) openSerialDevice() (string, bool) {
	spec := c.specSnapshot()
	if spec.IsLink {
		return "", false
	}
	c.stateMu.Lock()
	open := c.st.port != nil && !c.st.closed
	c.stateMu.Unlock()
	if !open {
		return "", false
	}
	return spec.Device, true
}

// Name 返回通道名。
func (c *SerialChannel) Name() string { return c.name }

// Spec 返回当前已应用的通道配置快照（供 /serial/configure persist 写回已应用值）。
func (c *SerialChannel) Spec() SerialSpec { return c.specSnapshot() }

// epoch 返回当前日志环世代号。
func (c *SerialChannel) epoch() uint32 { return c.ring.Epoch() }

// reconcileLoop 在通道期望打开但尚未连接时按退避（100ms→2s 封顶）反复尝试打开。
func (c *SerialChannel) reconcileLoop() {
	defer c.wg.Done()
	var backoff time.Duration
	for {
		select {
		case <-c.stopCh:
			return
		case <-c.wakeCh:
		}
		for {
			c.opMu.Lock()
			c.stateMu.Lock()
			need := !c.st.closed && c.st.running && c.st.wantOpen && c.st.port == nil
			c.stateMu.Unlock()
			if !need {
				c.opMu.Unlock()
				break
			}
			err := c.tryOpenLocked()
			c.opMu.Unlock()
			if err == nil {
				backoff = 0
				break
			}
			if backoff == 0 {
				backoff = initialReconnectWait * time.Millisecond
			} else {
				backoff *= 2
				if backoff > maxReconnectBackoff*time.Millisecond {
					backoff = maxReconnectBackoff * time.Millisecond
				}
			}
			if c.isLink() && c.stateSnapshot().lastErrIsAuth && backoff < 10*time.Second {
				backoff = 10 * time.Second
			}
			c.stateMu.Lock()
			c.st.nextRetry = c.now().Add(backoff)
			c.stateMu.Unlock()
			select {
			case <-c.stopCh:
				return
			case <-c.wakeCh:
				backoff = 0
			case <-time.After(backoff):
			}
		}
		backoff = 0
	}
}

// tryOpenLocked 调用方必须持有 opMu。成功时登记连接并更新计数；失败记 connect_failures 与 last_serial_error。
func (c *SerialChannel) tryOpenLocked() error {
	spec := c.specSnapshot()
	var (
		p   common.SerialPort
		err error
	)
	if spec.IsLink {
		p, err = c.openLinkPort(spec)
	} else {
		params := common.SerialParams{
			Path:        spec.Device,
			BaudRate:    spec.BaudRate,
			DataBits:    spec.DataBits,
			Parity:      spec.Parity,
			StopBits:    spec.StopBits,
			FlowControl: spec.FlowControl,
			DTR:         spec.DTR,
			RTS:         spec.RTS,
		}
		p, err = c.provider.Open(params)
	}
	if err != nil {
		c.stateMu.Lock()
		c.st.connectFailures++
		c.st.lastErr = err.Error()
		c.st.lastErrIsAuth = errors.Is(err, ErrLinkAuth)
		if c.st.lastErrIsAuth {
			c.authFailures.Add(1)
		}
		c.st.nextRetry = time.Time{}
		c.stateMu.Unlock()
		return err
	}
	c.stateMu.Lock()
	if c.st.closed || !c.st.running || !c.st.wantOpen {
		c.stateMu.Unlock()
		_ = p.Close()
		return ErrNotRunning
	}
	c.st.port = p
	c.st.connected = true
	c.st.connectedSince = c.now()
	c.st.lastErr = ""
	c.st.lastErrIsAuth = false
	c.st.nextRetry = time.Time{}
	if lp, ok := p.(*linkPort); ok {
		w, h := lp.Size()
		c.st.width, c.st.height = w, h
	}
	if c.st.everConnected {
		c.st.reconnects++
	} else {
		c.st.everConnected = true
	}
	c.broadcastLocked()
	c.stateMu.Unlock()
	c.wake()
	return nil
}

// detachPort 当 port 仍是当前句柄时摘除并关闭它（RX/TX 错误路径调用），随后唤醒重连。
func (c *SerialChannel) detachPort(p common.SerialPort, errMsg string) {
	c.stateMu.Lock()
	if c.st.port != p {
		c.stateMu.Unlock()
		return
	}
	c.st.port = nil
	c.st.connected = false
	c.st.connectedSince = time.Time{}
	if errMsg != "" {
		c.st.lastErr = errMsg
	}
	c.broadcastLocked()
	c.stateMu.Unlock()
	_ = p.Close()
	c.wake()
}

// rxLoop 是唯一写日志环的执行体：读串口 → 统计 rx_bytes（烘焙前）→ 时间戳烘焙 → 入环。
func (c *SerialChannel) rxLoop() {
	defer c.wg.Done()
	buf := make([]byte, 4096)
	for {
		select {
		case <-c.stopCh:
			return
		default:
		}
		p := c.currentPort()
		if p == nil {
			ch := c.stateChan()
			select {
			case <-c.stopCh:
				return
			case <-ch:
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		n, err := p.Read(buf, 200*time.Millisecond)
		if n > 0 {
			raw := buf[:n]
			c.stateMu.Lock()
			c.st.rxBytes += uint64(n)
			c.st.lastRxAt = c.now()
			c.stateMu.Unlock()
			data := raw
			if c.tsOn.Load() {
				c.baker.SetEnabled(true)
				data = c.baker.Bake(raw)
			} else {
				c.baker.SetEnabled(false)
			}
			c.publishRX(data)
		}
		if err != nil {
			c.detachPort(p, err.Error())
		}
	}
}

// txLoop 是唯一写串口的执行体：从 TX 队列 Peek → 写串口 → Consume。
func (c *SerialChannel) txLoop() {
	defer c.wg.Done()
	buf := make([]byte, 4096)
	for {
		waitCh := c.q.WaitChan()
		stateCh := c.stateChan()
		select {
		case <-c.stopCh:
			return
		case <-waitCh:
		case <-stateCh:
		case <-time.After(250 * time.Millisecond):
		}
		for {
			select {
			case <-c.stopCh:
				return
			default:
			}
			p := c.currentPort()
			if p == nil {
				break
			}
			n := c.q.Peek(buf)
			if n == 0 {
				break
			}
			wn, err := p.Write(buf[:n], 5*time.Second)
			if wn > 0 {
				c.q.Consume(wn)
				c.stateMu.Lock()
				c.st.txBytes += uint64(wn)
				c.st.lastTxAt = c.now()
				c.stateMu.Unlock()
			}
			if err != nil {
				c.stateMu.Lock()
				c.st.writeErrors++
				c.stateMu.Unlock()
				c.detachPort(p, err.Error())
				break
			}
			if wn == 0 {
				break
			}
		}
	}
}

// shutdown 永久停止通道（删除/重建/进程退出）：关端口、停执行体，不再重连。
func (c *SerialChannel) shutdown() {
	c.stateMu.Lock()
	if c.st.closed {
		c.stateMu.Unlock()
		return
	}
	c.st.closed = true
	c.st.running = false
	c.st.wantOpen = false
	p := c.st.port
	c.st.port = nil
	c.st.connected = false
	c.st.connectedSince = time.Time{}
	c.broadcastLocked()
	c.stateMu.Unlock()
	close(c.stopCh)
	if p != nil {
		_ = p.Close()
	}
	c.wg.Wait()
	// RX 执行体已停：抽干磁盘日志队列并关闭文件。
	c.pubMu.Lock()
	c.diskDisableLocked()
	c.pubMu.Unlock()
	// 收尾仍在记录的活动命名日志（追加自动结束说明并关闭文件）。
	c.shutdownNamedLog()
}

// applySpec 原地应用非连接字段的变化（Manager 热应用调用；连接字段变化由 Manager 重建通道处理）。
// logDir 为该通道解析后的绝对日志目录（WorkDir 为空时为空串）。
func (c *SerialChannel) applySpec(newSpec SerialSpec, logDir string) {
	old := c.specSnapshot()
	c.specMu.Lock()
	c.spec = newSpec
	c.specMu.Unlock()
	c.tsOn.Store(newSpec.Timestamp)
	widthChanged := newSpec.IsLink && (newSpec.Width != old.Width || newSpec.Height != old.Height)

	// 磁盘日志配置变化（log_enabled 或 log_dir）：原地关旧/开新，不重建通道、不清环。
	diskChanged := newSpec.LogEnabled != old.LogEnabled || logDir != c.logDir
	if diskChanged {
		c.pubMu.Lock()
		c.diskDisableLocked()
		c.logDir = logDir
		if newSpec.LogEnabled {
			c.lastDiskDropped = 0
			_ = c.diskEnableLocked(true)
		}
		c.pubMu.Unlock()
	}

	var lineDTR, lineRTS *bool
	if newSpec.DTR != old.DTR {
		v := newSpec.DTR
		lineDTR = &v
	}
	if newSpec.RTS != old.RTS {
		v := newSpec.RTS
		lineRTS = &v
	}
	c.opMu.Lock()
	enableChanged := false
	c.stateMu.Lock()
	if newSpec.Enabled != c.st.running {
		enableChanged = true
		c.st.running = newSpec.Enabled
		if !newSpec.Enabled {
			c.st.wantOpen = false
		} else {
			c.st.wantOpen = newSpec.AutoOpen
		}
	}
	var p common.SerialPort
	if !newSpec.Enabled {
		p = c.st.port
		c.st.port = nil
		c.st.connected = false
		c.st.connectedSince = time.Time{}
	}
	c.broadcastLocked()
	c.stateMu.Unlock()
	if p != nil {
		_ = p.Close()
	}
	if newSpec.Enabled && p == nil && (lineDTR != nil || lineRTS != nil) {
		if cur := c.currentPort(); cur != nil {
			_ = cur.SetLine(lineDTR, lineRTS)
		}
	}
	c.opMu.Unlock()
	_ = enableChanged
	if widthChanged && newSpec.Enabled {
		_ = c.resizeLinkActual(newSpec.Width, newSpec.Height)
	}
	c.wake()
}

// ---- 控制面（HTTP 调用） ----

// Open 置 want_open=1 并打开串口（已开幂等）；失败返回包装了 ErrSerialControl 的错误。
func (c *SerialChannel) Open() error {
	c.opMu.Lock()
	c.stateMu.Lock()
	if c.st.closed {
		c.stateMu.Unlock()
		c.opMu.Unlock()
		return ErrNotFound
	}
	if !c.st.running {
		c.stateMu.Unlock()
		c.opMu.Unlock()
		return ErrNotRunning
	}
	c.st.wantOpen = true
	needOpen := c.st.port == nil
	c.broadcastLocked()
	c.stateMu.Unlock()
	var err error
	if needOpen {
		err = c.tryOpenLocked()
	}
	c.opMu.Unlock()
	c.wake()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSerialControl, err)
	}
	return nil
}

// Close 置 want_open=0 并关闭串口（已关幂等）。
func (c *SerialChannel) Close() error {
	c.opMu.Lock()
	c.stateMu.Lock()
	c.st.wantOpen = false
	p := c.st.port
	c.st.port = nil
	c.st.connected = false
	c.st.connectedSince = time.Time{}
	c.broadcastLocked()
	c.stateMu.Unlock()
	if p != nil {
		_ = p.Close()
	}
	c.opMu.Unlock()
	c.wake()
	return nil
}

// Reconnect 按 want_open 重开：want_open=1 时先断开再立即重开；want_open=0 时无操作返回成功。
func (c *SerialChannel) Reconnect() error {
	c.opMu.Lock()
	c.stateMu.Lock()
	want := c.st.wantOpen && c.st.running && !c.st.closed
	// SSH Link 的 /reconnect 是显式连接请求：即使 auto_open=false 也立即重连，
	// 并把 want_open 置真以便后续断线自动重连（设计文档 §4.2 #26）。
	if c.isLink() && c.st.running && !c.st.closed {
		c.st.wantOpen = true
		want = true
	}
	p := c.st.port
	if want {
		c.st.port = nil
		c.st.connected = false
		c.st.connectedSince = time.Time{}
		c.broadcastLocked()
	}
	c.stateMu.Unlock()
	if p != nil && want {
		_ = p.Close()
	}
	var err error
	if want {
		err = c.tryOpenLocked()
	}
	c.opMu.Unlock()
	c.wake()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSerialControl, err)
	}
	return nil
}

// SetLines 控制 DTR/RTS 输出线；端口未开或 ioctl 失败返回 ErrSerialControl。
func (c *SerialChannel) SetLines(dtr, rts *bool) error {
	c.opMu.Lock()
	p := c.currentPort()
	if p == nil {
		c.opMu.Unlock()
		return fmt.Errorf("%w: port is not open", ErrSerialControl)
	}
	err := p.SetLine(dtr, rts)
	if err == nil {
		c.specMu.Lock()
		if dtr != nil {
			c.spec.DTR = *dtr
		}
		if rts != nil {
			c.spec.RTS = *rts
		}
		c.specMu.Unlock()
	}
	c.opMu.Unlock()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSerialControl, err)
	}
	return nil
}

// SendBreak 发送 BREAK：端口未开或失败返回 ErrSerialControl。
func (c *SerialChannel) SendBreak() error {
	c.opMu.Lock()
	p := c.currentPort()
	if p == nil {
		c.opMu.Unlock()
		return fmt.Errorf("%w: port is not open", ErrSerialControl)
	}
	err := p.SendBreak()
	c.opMu.Unlock()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSerialControl, err)
	}
	return nil
}

func validParity(v string) bool {
	switch v {
	case common.ParityNone, common.ParityOdd, common.ParityEven, common.ParityMark, common.ParitySpace:
		return true
	}
	return false
}

func validStopBits(v string) bool {
	switch v {
	case common.Stop1, common.Stop1_5, common.Stop2:
		return true
	}
	return false
}

func validFlow(v string) bool {
	switch v {
	case common.FlowNone, common.FlowRTSCTS, common.FlowXONXOFF:
		return true
	}
	return false
}

func validEncoding(v string) bool {
	switch v {
	case "utf-8", "gbk", "latin1":
		return true
	}
	return false
}

// ConfigureSerial 运行期重配串口参数（/serial/configure）：必要时自动关开端口，
// 不重建通道对象、不清日志环、epoch 不变、total 延续。
// 参数非法返回 ErrBadParam；运行期打开失败返回 ErrSerialControl 并恢复原参数与原连接。
func (c *SerialChannel) ConfigureSerial(upd SerialUpdate) error {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	old := c.specSnapshot()
	ns := old
	if upd.BaudRate != nil {
		if *upd.BaudRate < 50 || *upd.BaudRate > 10000000 {
			return fmt.Errorf("%w: baudrate out of range (50-10000000)", ErrBadParam)
		}
		ns.BaudRate = *upd.BaudRate
	}
	if upd.DataBits != nil {
		if *upd.DataBits < 5 || *upd.DataBits > 8 {
			return fmt.Errorf("%w: databits out of range (5-8)", ErrBadParam)
		}
		ns.DataBits = *upd.DataBits
	}
	if upd.Parity != nil {
		if !validParity(*upd.Parity) {
			return fmt.Errorf("%w: invalid parity (none/odd/even/mark/space)", ErrBadParam)
		}
		ns.Parity = *upd.Parity
	}
	if upd.StopBits != nil {
		if !validStopBits(*upd.StopBits) {
			return fmt.Errorf("%w: invalid stopbits (1/1.5/2)", ErrBadParam)
		}
		ns.StopBits = *upd.StopBits
	}
	if upd.FlowControl != nil {
		if !validFlow(*upd.FlowControl) {
			return fmt.Errorf("%w: invalid flowcontrol (none/rtscts/xonxoff)", ErrBadParam)
		}
		ns.FlowControl = *upd.FlowControl
	}
	if ns.StopBits == common.Stop1_5 && ns.DataBits != 5 {
		return fmt.Errorf("%w: stopbits 1.5 requires databits 5", ErrBadParam)
	}
	if upd.Timestamp != nil {
		ns.Timestamp = *upd.Timestamp
	}
	if upd.DTR != nil {
		ns.DTR = *upd.DTR
	}
	if upd.RTS != nil {
		ns.RTS = *upd.RTS
	}

	connChanged := ns.BaudRate != old.BaudRate || ns.DataBits != old.DataBits ||
		ns.Parity != old.Parity || ns.StopBits != old.StopBits || ns.FlowControl != old.FlowControl
	lineChanged := ns.DTR != old.DTR || ns.RTS != old.RTS

	if !connChanged {
		c.specMu.Lock()
		c.spec = ns
		c.specMu.Unlock()
		c.tsOn.Store(ns.Timestamp)
		if lineChanged {
			if p := c.currentPort(); p != nil {
				d, r := ns.DTR, ns.RTS
				if err := p.SetLine(&d, &r); err != nil {
					c.specMu.Lock()
					c.spec = old
					c.specMu.Unlock()
					c.tsOn.Store(old.Timestamp)
					return fmt.Errorf("%w: %v", ErrSerialControl, err)
				}
			}
		}
		return nil
	}

	// 连接字段变化：已打开则按新参数关开一次；失败恢复旧参数并尽力重开旧连接。
	c.stateMu.Lock()
	p := c.st.port
	c.st.port = nil
	if p != nil {
		c.st.connected = false
		c.st.connectedSince = time.Time{}
		c.broadcastLocked()
	}
	c.stateMu.Unlock()
	if p != nil {
		_ = p.Close()
	}
	c.specMu.Lock()
	c.spec = ns
	c.specMu.Unlock()
	c.tsOn.Store(ns.Timestamp)
	wasOpen := p != nil
	if !wasOpen {
		return nil
	}
	if err := c.tryOpenLocked(); err != nil {
		c.specMu.Lock()
		c.spec = old
		c.specMu.Unlock()
		c.tsOn.Store(old.Timestamp)
		_ = c.tryOpenLocked() // 尽力恢复旧参数连接
		c.wake()
		return fmt.Errorf("%w: %v", ErrSerialControl, err)
	}
	return nil
}

// ConfigureRuntime 原地更新 timestamp/encoding/discoverable（不清环、不断开、不增 epoch）。
func (c *SerialChannel) ConfigureRuntime(upd RuntimeUpdate) error {
	if upd.Encoding != nil && !validEncoding(*upd.Encoding) {
		return fmt.Errorf("%w: invalid encoding (utf-8/gbk/latin1)", ErrBadParam)
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.specMu.Lock()
	if upd.Timestamp != nil {
		c.spec.Timestamp = *upd.Timestamp
		c.tsOn.Store(*upd.Timestamp)
	}
	if upd.Encoding != nil {
		c.spec.Encoding = *upd.Encoding
	}
	if upd.Discoverable != nil {
		c.spec.Discoverable = *upd.Discoverable
	}
	c.specMu.Unlock()
	return nil
}

// ---- 数据面写入 ----

// WriteBytes 把原始字节入队（/write）。通道未运行 → ErrNotRunning；队列满 → ErrQueueFull。
func (c *SerialChannel) WriteBytes(p []byte) error {
	if !c.stateSnapshot().running {
		return ErrNotRunning
	}
	if err := c.q.TryEnqueue(p); err != nil {
		return ErrQueueFull
	}
	return nil
}

// WriteBytesWait 与 WriteBytes 相同，但队列满时等待 TX 腾出空间，期间可被 stop/cancel 中止。
// 超过队列容量的单次载荷按队列容量切片顺序入队，保证大段输入（如网页长粘贴）不丢字节。
func (c *SerialChannel) WriteBytesWait(p []byte, cancel <-chan struct{}) error {
	for len(p) > 0 {
		if !c.stateSnapshot().running {
			return ErrNotRunning
		}
		n := len(p)
		if cap := c.q.Cap(); n > cap {
			n = cap
		}
		err := c.WriteBytes(p[:n])
		if err == nil {
			p = p[n:]
			continue
		}
		if !errors.Is(err, ErrQueueFull) {
			return err
		}
		spaceCh := c.q.SpaceChan()
		stateCh := c.stateChan()
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-spaceCh:
		case <-stateCh:
		case <-c.stopCh:
			timer.Stop()
			return ErrNotRunning
		case <-cancel:
			timer.Stop()
			return ErrNotRunning
		case <-timer.C:
		}
		timer.Stop()
	}
	return nil
}

func (c *SerialChannel) lineEnding() string {
	if c.isLink() {
		return "lf"
	}
	return c.specSnapshot().LineEnding
}

// SendCommand 按行尾规则（或 raw 规则）入队命令（/command），返回当前 pending_commands。
func (c *SerialChannel) SendCommand(text string, raw bool) (int, error) {
	if !c.stateSnapshot().running {
		return 0, ErrNotRunning
	}
	var b []byte
	if raw {
		b = RawCommandBytes(text)
	} else {
		b = AppendLineEnding(text, c.lineEnding())
	}
	if err := c.q.EnqueueCommand(b); err != nil {
		return 0, ErrQueueFull
	}
	return c.q.PendingCommands(), nil
}

// CommandBlock 入队命令（恒追加行尾，raw 不生效）并等待 timeout 窗口，返回窗口内日志环增量。
func (c *SerialChannel) CommandBlock(text string, timeout time.Duration) (string, error) {
	if !c.stateSnapshot().running {
		return "", ErrNotRunning
	}
	c.BeginTask()
	defer c.EndTask()
	start := c.ring.Total()
	b := AppendLineEnding(text, c.lineEnding())
	if err := c.q.EnqueueCommand(b); err != nil {
		return "", ErrQueueFull
	}
	if timeout > 0 {
		time.Sleep(timeout)
	}
	epoch := c.ring.Epoch()
	data, _, _, _, err := c.ring.ReadFrom(start, epoch)
	if err != nil {
		return "", nil
	}
	return string(data), nil
}

// ---- 日志接口（S-3 M2 日志完整面） ----

// Ring 返回本通道环形日志（仅供只读观察与等待唤醒：WS 订阅用 WaitChan/Epoch/Total；
// 写入只能经 RX 路径 publishRX，以保证磁盘旁路与环顺序一致）。
func (c *SerialChannel) Ring() *logbuf.Ring { return c.ring }

// LogSnapshot 返回默认视图或整环的原子快照（GET /log 无 since、GET /log/download 使用）。
func (c *SerialChannel) LogSnapshot(full bool) logbuf.ViewSnapshot { return c.ring.Snapshot(full) }

// LogCursor 按游标增量读取（GET /log?since&epoch 与 WebSocket 补发使用）。
func (c *SerialChannel) LogCursor(since uint64, epoch uint32) (logbuf.CursorResult, error) {
	return c.ring.CursorRead(since, epoch)
}

// LogClear 软清默认视图：只推进 view_abs、epoch++、notify_seq++，不清环字节/磁盘/mark。
func (c *SerialChannel) LogClear() (cleared uint64, epoch uint32, total uint64) {
	cleared = c.ring.SoftClear()
	return cleared, c.ring.Epoch(), c.ring.Total()
}

// LogMark 置 Agent 标记为当前 total；返回此前标记值与是否曾设置。
func (c *SerialChannel) LogMark() (prev uint64, hadPrev bool, mark uint64) {
	return c.ring.SetMark()
}

// LogFromMark 读取 [mark,total)（不修改标记）；标记被覆盖返回整环并带截断与 dropped。
func (c *SerialChannel) LogFromMark() logbuf.MarkResult { return c.ring.MarkSnapshot() }

// Closed 返回通道是否已永久关闭（删除/重建/进程退出）。
func (c *SerialChannel) Closed() bool { return c.stateSnapshot().closed }

// BeginTask/EndTask/ActiveTasks 维护通道活动任务计数（供 /boards delete 判断 409 channel busy）。
func (c *SerialChannel) BeginTask() { c.active.Add(1) }
func (c *SerialChannel) EndTask()   { c.active.Add(-1) }
func (c *SerialChannel) ActiveTasks() int64 {
	return c.active.Load()
}

// ExecTryLock 尝试获取通道执行互斥锁（/agent/exec 以 50ms 轮询调用，等待时间计入超时）。
func (c *SerialChannel) ExecTryLock() bool { return c.execMu.TryLock() }

// ExecUnlock 释放通道执行互斥锁。
func (c *SerialChannel) ExecUnlock() { c.execMu.Unlock() }

// ProbeTail 返回日志环最近 8KiB 原始字节（供状态探测；只读快照，不修改环）。
func (c *SerialChannel) ProbeTail() []byte {
	snap := c.ring.Snapshot(true)
	data := snap.Data
	if len(data) > 8192 {
		data = data[len(data)-8192:]
	}
	return data
}

// ProbeState 按 §11.10 实时计算探测状态（不依赖缓存）。
func (c *SerialChannel) ProbeState() string {
	connected := c.stateSnapshot().connected
	if !connected {
		return StateDisconnected
	}
	return Detect(true, c.ProbeTail())
}

// Probe 返回 /agent/probe 单通道探测对象。
func (c *SerialChannel) Probe() map[string]any {
	st := c.stateSnapshot()
	state := StateDisconnected
	if st.connected {
		state = Detect(true, c.ProbeTail())
	}
	key := "0000"
	for i, b := range []byte(c.name) {
		if i >= 4 {
			break
		}
		key = key[:i] + string(rune('0'+(b%10))) + key[i+1:]
	}
	channelType := ChannelBoard
	typ := TypeSerial
	w, h := defaultWidth, defaultHeight
	if c.isLink() {
		channelType = ChannelLink
		typ = TypeSSH
		st := c.stateSnapshot()
		if st.width > 0 {
			w = st.width
		}
		if st.height > 0 {
			h = st.height
		}
	}
	return map[string]any{
		"board":        c.name,
		"name":         c.name,
		"channel_type": channelType,
		"type":         typ,
		"key":          key,
		"connected":    st.connected,
		"state":        state,
		"terminal":     fmt.Sprintf("%dx%d", w, h),
	}
}

// LogRange 读取绝对区间 [since, cursor) 的字节（用于 /wait 与 /expect 的 output）。
// since 被环覆盖时返回截断后的尾部并置 truncated=true；cursor 超出当前 total 时夹紧到 total。
func (c *SerialChannel) LogRange(since, cursor uint64) (data []byte, truncated bool, epoch uint32, total uint64, cap int) {
	snap := c.ring.Snapshot(true)
	epoch, total, cap = snap.Epoch, snap.Total, snap.Cap
	floor := uint64(0)
	if total > uint64(len(snap.Data)) {
		floor = total - uint64(len(snap.Data))
	}
	start := since
	if start < floor {
		start = floor
		truncated = true
	}
	end := cursor
	if end > total {
		end = total
	}
	if end < start {
		end = start
	}
	if start >= floor && end >= start && end <= total {
		lo := start - floor
		hi := end - floor
		if lo <= uint64(len(snap.Data)) && hi <= uint64(len(snap.Data)) {
			out := make([]byte, hi-lo)
			copy(out, snap.Data[lo:hi])
			return out, truncated, epoch, total, cap
		}
	}
	return []byte{}, truncated, epoch, total, cap
}

// RingTailSnapshot 返回整环快照（供 /wait/expect 文本扫描与 output 裁剪）。
func (c *SerialChannel) RingTailSnapshot() logbuf.ViewSnapshot { return c.ring.Snapshot(true) }

// ---- 状态快照 ----

func formatTimeOrNil(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// Status 返回 /status?board= 的串口通道状态对象（设计文档 §4.4.1，字段只增不减）。
func (c *SerialChannel) Status() map[string]any {
	if c.isLink() {
		return c.linkStatus()
	}
	spec := c.specSnapshot()
	st := c.stateSnapshot()
	diskActive, diskPath, diskDropped := c.DiskState()
	return map[string]any{
		"name":              c.name,
		"board_name":        c.name, // V4 兼容别名（/status?view=agent 与老 CLI 读取）
		"type":              TypeSerial,
		"channel_type":      ChannelBoard,
		"running":           st.running,
		"connected":         st.connected,
		"serial_connected":  st.connected,
		"want_open":         st.wantOpen,
		"device":            spec.Device,
		"baudrate":          spec.BaudRate,
		"databits":          spec.DataBits,
		"parity":            spec.Parity,
		"stopbits":          spec.StopBits,
		"flowcontrol":       spec.FlowControl,
		"timestamp":         spec.Timestamp,
		"log_enabled":       spec.LogEnabled,
		"log_disk_active":   diskActive,
		"log_disk_path":     diskPath,
		"log_disk_dropped":  diskDropped,
		"log_bytes":         len(c.ring.ReadView(false)),
		"rx_bytes":          st.rxBytes,
		"tx_bytes":          st.txBytes,
		"last_rx_at":        formatTimeOrNil(st.lastRxAt),
		"pending_commands":  c.q.PendingCommands(),
		"encoding":          spec.Encoding,
		"view_abs":          c.ring.ViewAbs(),
		"epoch":             c.ring.Epoch(),
		"width":             defaultWidth,
		"height":            defaultHeight,
		"last_serial_error": st.lastErr,
		"agent_lock":        nil,
	}
}

// Stats 返回 /channel/stats?board= 的只读健康快照（TC-STAT-001）。
// 不修改任何计数与环状态；端口正被控制面操作时 modem_lines/errors 返回 null（不等待）。
func (c *SerialChannel) Stats() map[string]any {
	if c.isLink() {
		return c.linkStats()
	}
	st := c.stateSnapshot()
	var connectedSince any
	if st.connected && !st.connectedSince.IsZero() {
		connectedSince = formatTimeOrNil(st.connectedSince)
	} else {
		connectedSince = nil
	}
	out := map[string]any{
		"ok":                  true,
		"board":               c.name,
		"channel_type":        ChannelBoard,
		"type":                TypeSerial,
		"connected":           st.connected,
		"connected_since":     connectedSince,
		"rx_bytes":            st.rxBytes,
		"tx_bytes":            st.txBytes,
		"tx_queue_bytes":      c.q.Len(),
		"tx_queue_high_water": c.q.HighWater(),
		"last_rx_at":          formatTimeOrNil(st.lastRxAt),
		"last_tx_at":          formatTimeOrNil(st.lastTxAt),
		"reconnects":          st.reconnects,
		"connect_failures":    st.connectFailures,
		"write_errors":        st.writeErrors,
		"serial": map[string]any{
			"modem_lines": nil,
			"errors":      nil,
		},
		"ssh": nil,
	}
	// 端口查询用 TryLock：拿不到（控制面正在关开/重配端口）就不查询，绝不在旧 fd 上操作。
	if c.opMu.TryLock() {
		c.stateMu.Lock()
		p := c.st.port
		c.stateMu.Unlock()
		if p != nil {
			serialObj := out["serial"].(map[string]any)
			if ml, err := p.ModemLines(); err == nil {
				serialObj["modem_lines"] = map[string]any{"cts": ml.CTS, "dsr": ml.DSR, "dcd": ml.DCD, "ri": ml.RI}
			}
			if ec, ok := p.ErrorCounters(); ok {
				serialObj["errors"] = map[string]any{
					"frame": ec.Frame, "parity": ec.Parity, "overrun": ec.Overrun,
					"break": ec.Break, "buffer_overrun": ec.BufferOverrun,
				}
			}
		}
		c.opMu.Unlock()
	}
	return out
}
