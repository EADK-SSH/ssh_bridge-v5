// Package sendfile 实现串口发文件协议族（xmodem/ymodem/kermit/srec/raw/zmodem）
// 与全局最近一次进度状态。协议参考 v4 serial_xfer.c，用纯 Go 标准库实现。
package sendfile

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"ssh-bridge-v5/core/bridge"
)

// 协议规范名。
const (
	ProtoXmodem = "xmodem"
	ProtoYmodem = "ymodem"
	ProtoKermit = "kermit"
	ProtoSrec   = "srec"
	ProtoZmodem = "zmodem"
	ProtoRaw    = "raw"
)

// ErrUnsupportedProtocol 表示协议名不在支持列表。
var ErrUnsupportedProtocol = errors.New("unsupported protocol")

// ErrZmodemUnsupported 保留用于旧版本兼容（当前全平台均支持纯 Go ZMODEM）。
var ErrZmodemUnsupported = errors.New("zmodem is not supported")

// Progress 是 /send_file/progress 返回的全局最近一次进度。
type Progress struct {
	OK       bool    `json:"ok"`
	State    int     `json:"state"` // 0 闲置 / 1 运行 / 2 完成 / 3 错误
	Channel  string  `json:"channel"`
	Protocol string  `json:"protocol"`
	Filename string  `json:"filename"`
	Sent     int64   `json:"sent"`
	Total    int64   `json:"total"`
	Pct      float64 `json:"pct"`
	Error    string  `json:"error"`
}

// CanonicalProtocol 将别名规范化为标准协议名。
func CanonicalProtocol(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "xmodem", "xmodem-crc", "xmodem_crc", "loadx":
		return ProtoXmodem, true
	case "ymodem", "loady":
		return ProtoYmodem, true
	case "kermit", "loadb":
		return ProtoKermit, true
	case "srec", "s-record", "srecord", "loads":
		return ProtoSrec, true
	case "zmodem", "loadz":
		return ProtoZmodem, true
	case "raw":
		return ProtoRaw, true
	default:
		return "", false
	}
}

// Manager 维护全局进度与每通道串行锁。
type Manager struct {
	mu      sync.Mutex
	prog    Progress
	chanMu  map[string]*sync.Mutex
	runHook func() // 测试可注入（可选），当前未使用
}

// NewManager 创建发文件管理器。
func NewManager() *Manager {
	return &Manager{prog: Progress{OK: true, State: 0}, chanMu: map[string]*sync.Mutex{}}
}

// Progress 返回当前进度快照。
func (m *Manager) Progress() Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prog
}

func (m *Manager) setStart(ch, proto, filename string, total int64) {
	m.mu.Lock()
	m.prog = Progress{OK: true, State: 1, Channel: ch, Protocol: proto, Filename: filename, Total: total}
	m.mu.Unlock()
}

func (m *Manager) setSent(sent int64) {
	m.mu.Lock()
	if m.prog.State == 1 {
		m.prog.Sent = sent
		if m.prog.Total > 0 {
			m.prog.Pct = float64(sent) * 100 / float64(m.prog.Total)
			if m.prog.Pct > 100 {
				m.prog.Pct = 100
			}
		}
	}
	m.mu.Unlock()
}

func (m *Manager) setDone(total int64) {
	m.mu.Lock()
	if m.prog.State == 1 {
		m.prog.State = 2
		m.prog.Sent = total
		m.prog.Total = total
		m.prog.Pct = 100
		m.prog.Error = ""
	}
	m.mu.Unlock()
}

func (m *Manager) setError(err error) {
	m.mu.Lock()
	if m.prog.State == 1 {
		m.prog.State = 3
		m.prog.Error = err.Error()
	}
	m.mu.Unlock()
}

func (m *Manager) channelLock(name string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.chanMu[name]
	if l == nil {
		l = &sync.Mutex{}
		m.chanMu[name] = l
	}
	return l
}

// Run 在通道上执行一次发文件（阻塞到完成/失败/超时）。每次运行覆盖全局进度。
func (m *Manager) Run(ctx context.Context, ch *bridge.SerialChannel, payload []byte, filename, proto string, timeout time.Duration) error {
	if proto == ProtoZmodem {
		return sendZmodem(ctx, ch, payload, filename, timeout, m)
	}
	if proto == ProtoRaw {
		m.setStart(ch.Name(), proto, filename, int64(len(payload)))
		if err := ch.WriteBytes(payload); err != nil {
			m.setError(errors.New("file transfer failed or timed out"))
			return err
		}
		m.setDone(int64(len(payload)))
		return nil
	}
	lk := m.channelLock(ch.Name())
	lk.Lock()
	defer lk.Unlock()
	ch.BeginTask()
	defer ch.EndTask()
	m.setStart(ch.Name(), proto, filename, int64(len(payload)))
	x := &xfer{ctx: ctx, ch: ch, ring: ch.Ring(), deadline: time.Now().Add(timeout)}
	x.arm()
	var err error
	switch proto {
	case ProtoXmodem:
		err = x.xmodem(payload, m.setSent)
	case ProtoYmodem:
		err = x.ymodem(payload, filename, m.setSent)
	case ProtoKermit:
		err = x.kermit(payload, filename, m.setSent)
	case ProtoSrec:
		err = x.srec(payload, m.setSent)
	default:
		err = ErrUnsupportedProtocol
	}
	if err != nil {
		m.setError(err)
		return err
	}
	m.setDone(int64(len(payload)))
	return nil
}

// xfer 封装一次协议传输的读环游标与超时。
type xfer struct {
	ctx  context.Context
	ch   *bridge.SerialChannel
	ring interface {
		Total() uint64
		Epoch() uint32
		ReadFrom(uint64, uint32) ([]byte, bool, uint64, bool, error)
	}
	epoch    uint32
	cursor   uint64
	deadline time.Time
	buf      []byte
	writeFn  func([]byte) error
}

const (
	byteNUL = 0x00
	byteSOH = 0x01
	byteSTX = 0x02
	byteEOT = 0x04
	byteACK = 0x06
	byteNAK = 0x15
	byteCAN = 0x18
	byteC   = 0x43
	byteSUB = 0x1A
)

var (
	errTimeout = errors.New("file transfer failed or timed out")
	errCancel  = errors.New("transfer cancelled")
)

func (x *xfer) arm() {
	x.epoch = x.ring.Epoch()
	x.cursor = x.ring.Total()
}

// primeInit 仅当环中最后一个字节本身就是接收就绪控制符（'C'/NAK）时回看它，
// 既支持板端先进入接收态再发起请求，又避免把历史载荷中的普通字节误当启动信号。
func (x *xfer) primeInit() {
	total := x.ring.Total()
	if total == 0 {
		return
	}
	data, trunc, _, epochOK, err := x.ring.ReadFrom(total-1, x.epoch)
	if err != nil || !epochOK || trunc || len(data) == 0 {
		return
	}
	last := data[len(data)-1]
	if last == byteC || last == byteNAK {
		x.cursor = total - 1
	}
}

// pull 把环里新到字节读入内部缓冲。
func (x *xfer) pull() {
	data, trunc, _, epochOK, err := x.ring.ReadFrom(x.cursor, x.epoch)
	if err != nil {
		return
	}
	if !epochOK {
		// 日志被软清：从当前尾部重新同步，忽略之前内容
		x.epoch = x.ring.Epoch()
		x.cursor = x.ring.Total()
		return
	}
	if trunc {
		// 游标被覆盖：把游标挪到当前窗口起点
		x.cursor = x.ring.Total() - uint64(len(data))
	}
	x.cursor += uint64(len(data))
	x.buf = append(x.buf, data...)
}

// waitByte 等待集合中任一字节；skip 为 true 时丢弃集合前的内容。
func (x *xfer) waitByte(want string, timeout time.Duration) (byte, error) {
	dl := time.Now().Add(timeout)
	if dl.After(x.deadline) {
		dl = x.deadline
	}
	for {
		for i, b := range x.buf {
			if strings.IndexByte(want, b) >= 0 {
				x.buf = append(x.buf[:0], x.buf[i+1:]...)
				return b, nil
			}
		}
		if len(x.buf) > 4096 {
			x.buf = x.buf[len(x.buf)-2048:]
		}
		if err := x.ctx.Err(); err != nil {
			return 0, err
		}
		if !time.Now().Before(dl) {
			return 0, errTimeout
		}
		x.pull()
		if len(x.buf) == 0 {
			select {
			case <-x.ctx.Done():
				return 0, x.ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
}

// waitContains 等待缓冲中出现子串（用于 kermit ready 文本）。
func (x *xfer) waitContains(sub string, timeout time.Duration) bool {
	dl := time.Now().Add(timeout)
	if dl.After(x.deadline) {
		dl = x.deadline
	}
	for {
		if bytes.Contains(x.buf, []byte(sub)) {
			return true
		}
		if len(x.buf) > 8192 {
			x.buf = x.buf[len(x.buf)-4096:]
		}
		if !time.Now().Before(dl) {
			return false
		}
		x.pull()
		time.Sleep(10 * time.Millisecond)
	}
}

func (x *xfer) dropBuf() { x.buf = x.buf[:0] }

func (x *xfer) send(p []byte) error {
	if x.writeFn != nil {
		return x.writeFn(p)
	}
	if err := x.ch.WriteBytes(p); err != nil {
		return err
	}
	return nil
}

func (x *xfer) waitAckOrCan(timeout time.Duration) (byte, error) {
	for {
		b, err := x.waitByte(string([]byte{byteACK, byteNAK, byteCAN, byteC}), timeout)
		if err != nil {
			return 0, err
		}
		if b == byteACK || b == byteNAK || b == byteCAN || b == byteC {
			if b == byteCAN {
				// 连续两个 CAN 才算取消；单个 CAN 继续等待
				if b2, err2 := x.waitByte(string([]byte{byteCAN}), 100*time.Millisecond); err2 == nil && b2 == byteCAN {
					return byteCAN, errCancel
				}
				continue
			}
			return b, nil
		}
	}
}

func crc16x(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func xmodemPacket(seq byte, data []byte, crc bool, padded int) []byte {
	if padded <= 0 {
		padded = 128
	}
	out := make([]byte, 0, 3+padded+2)
	out = append(out, byteSOH, seq, 255-seq)
	p := make([]byte, padded)
	copy(p, data)
	for i := len(data); i < padded; i++ {
		p[i] = byteSUB
	}
	out = append(out, p...)
	if crc {
		var c [2]byte
		binary.BigEndian.PutUint16(c[:], crc16x(p))
		out = append(out, c[0], c[1])
	} else {
		var sum byte
		for _, b := range p {
			sum += b
		}
		out = append(out, sum)
	}
	return out
}

func (x *xfer) xmodem(data []byte, progress func(int64)) error {
	x.primeInit()
	x.dropBuf()
	init, err := x.waitByte(string([]byte{byteNAK, byteC, byteCAN}), x.deadline.Sub(time.Now()))
	if err != nil {
		return err
	}
	if init == byteCAN {
		return errCancel
	}
	useCRC := init == byteC
	blocks := (len(data) + 127) / 128
	if blocks == 0 {
		blocks = 0
	}
	var sent int64
	for i := 0; i < blocks; i++ {
		seq := byte((i + 1) & 0xFF)
		start := i * 128
		end := start + 128
		if end > len(data) {
			end = len(data)
		}
		pkt := xmodemPacket(seq, data[start:end], useCRC, 128)
		ok := false
		for retry := 0; retry < 10; retry++ {
			if err := x.send(pkt); err != nil {
				return err
			}
			b, err := x.waitAckOrCan(10 * time.Second)
			if err != nil {
				return err
			}
			if b == byteACK {
				ok = true
				break
			}
			if b == byteNAK {
				// 若接收端用 NAK 开局但实际要 CRC，下一轮仍按原模式重发
				continue
			}
			if b == byteC {
				useCRC = true
				pkt = xmodemPacket(seq, data[start:end], true, 128)
				continue
			}
		}
		if !ok {
			return errTimeout
		}
		sent += int64(end - start)
		if progress != nil {
			progress(sent)
		}
	}
	// EOT：最多 10 次；收到 NAK 后重发 EOT，收到 ACK 结束。
	for retry := 0; retry < 10; retry++ {
		if err := x.send([]byte{byteEOT}); err != nil {
			return err
		}
		b, err := x.waitAckOrCan(10 * time.Second)
		if err != nil {
			return err
		}
		if b == byteACK {
			return nil
		}
		if b == byteNAK {
			continue
		}
		if b == byteC || b == byteACK {
			continue
		}
	}
	return errTimeout
}

func (x *xfer) ymodem(data []byte, filename string, progress func(int64)) error {
	x.primeInit()
	x.dropBuf()
	init, err := x.waitByte(string([]byte{byteNAK, byteC, byteCAN}), x.deadline.Sub(time.Now()))
	if err != nil {
		return err
	}
	if init == byteCAN {
		return errCancel
	}
	useCRC := init == byteC
	if filename == "" {
		filename = "upload.bin"
	}
	// 块 0：文件名 \0 十进制大小 \0 填充 0
	hdr := make([]byte, 0, 128)
	hdr = append(hdr, []byte(filename)...)
	hdr = append(hdr, 0)
	hdr = append(hdr, []byte(strconv.Itoa(len(data)))...)
	hdr = append(hdr, 0)
	blk0 := xmodemPacket(1, hdr, useCRC, 128)
	blk0[1] = 0
	blk0[2] = 0xFF
	ok := false
	for retry := 0; retry < 10; retry++ {
		if err := x.send(blk0); err != nil {
			return err
		}
		b, err := x.waitAckOrCan(10 * time.Second)
		if err != nil {
			return err
		}
		if b == byteACK {
			ok = true
			break
		}
		if b == byteNAK {
			continue
		}
		if b == byteC {
			useCRC = true
			blk0 = xmodemPacket(1, hdr, true, 128)
			blk0[1] = 0
			blk0[2] = 0xFF
			continue
		}
	}
	if !ok {
		return errTimeout
	}
	// 块 0 后标准接收端会再发一个 'C'
	_, _ = x.waitByte(string([]byte{byteC, byteNAK}), 2*time.Second)

	const chunk = 1024
	seq := 0
	var sent int64
	for off := 0; off < len(data); off += chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		seq = (seq + 1) & 0xFF
		if seq == 0 {
			seq = 1
		}
		pkt := xmodemPacket(byte(seq), data[off:end], useCRC, 1024)
		pkt[0] = byteSTX
		ok := false
		for retry := 0; retry < 10; retry++ {
			if err := x.send(pkt); err != nil {
				return err
			}
			b, err := x.waitAckOrCan(10 * time.Second)
			if err != nil {
				return err
			}
			if b == byteACK {
				ok = true
				break
			}
			if b == byteNAK {
				continue
			}
			if b == byteC {
				useCRC = true
				pkt = xmodemPacket(byte(seq), data[off:end], true, 1024)
				pkt[0] = byteSTX
				continue
			}
		}
		if !ok {
			return errTimeout
		}
		sent += int64(end - off)
		if progress != nil {
			progress(sent)
		}
	}
	// EOT
	for retry := 0; retry < 10; retry++ {
		if err := x.send([]byte{byteEOT}); err != nil {
			return err
		}
		b, err := x.waitAckOrCan(10 * time.Second)
		if err != nil {
			return err
		}
		if b == byteACK {
			break
		}
		if b == byteNAK {
			continue
		}
	}
	// 空块 0 结束批量
	endBlk := xmodemPacket(1, nil, useCRC, 128)
	endBlk[1] = 0
	endBlk[2] = 0xFF
	_ = x.send(endBlk)
	_, _ = x.waitAckOrCan(3 * time.Second)
	return nil
}

// ---- Kermit（U-Boot loadb）----

func kermitToChar(x byte) byte  { return byte((int(x) + 0x20) & 0xff) }
func kermitUnToChar(x byte) int { return (int(x) - 0x20) & 0xff }
func kermitCheck(p []byte) byte {
	total := 0
	for _, b := range p {
		total += int(b)
	}
	return byte((total + ((total >> 6) & 0x03)) & 0x3f)
}

func kermitPacket(seq byte, typ byte, data []byte) []byte {
	const quote = byte('#')
	body := make([]byte, 0, len(data)*2)
	for _, b := range data {
		if b < 0x20 || b == 0x7f || b == quote {
			body = append(body, quote, b^0x40)
		} else {
			body = append(body, b)
		}
	}
	lenField := 3 + len(body) // SEQ + TYPE + DATA + CHECK
	out := make([]byte, 0, len(body)+7)
	out = append(out, 0x01, kermitToChar(byte(lenField&0xff)), kermitToChar(seq&0x3f), typ)
	out = append(out, body...)
	// 校验覆盖长度域、序号、类型与转义后的数据域
	chkInput := make([]byte, 0, len(body)+3)
	chkInput = append(chkInput, out[1], out[2], out[3])
	chkInput = append(chkInput, body...)
	out = append(out, kermitToChar(kermitCheck(chkInput)&0x3f), 0x0d)
	return out
}

func (x *xfer) kermit(data []byte, filename string, progress func(int64)) error {
	// U-Boot loadb 会先打印包含 kermit 的 Ready 文本；回看最近日志并等待，短等待后即使没有也继续尝试。
	if total := x.ring.Total(); total > 0 {
		if total > 4096 {
			x.cursor = total - 4096
		} else {
			x.cursor = 0
		}
	}
	x.dropBuf()
	_ = x.waitContains("kermit", 800*time.Millisecond)
	// Ready 文本只用于确认进入状态；发送前重新对齐到当前尾部，忽略旧日志中的帧字节。
	x.arm()
	x.dropBuf()
	seq := byte(0)
	// waitKermitAck 等待对端 ACK('Y') 或 NAK('N') 帧；按 0x01 起始符扫描，
	// 兼容对端输出的普通文本。帧格式：[0x01][tochar(len)][tochar(seq)][type]...
	waitKermitAck := func(expect byte, timeout time.Duration) error {
		deadline := time.Now().Add(timeout)
		for {
			if !time.Now().Before(deadline) || !time.Now().Before(x.deadline) {
				return errTimeout
			}
			x.pull()
			buf := x.buf
			for i := 0; i+3 < len(buf); i++ {
				if buf[i] != 0x01 {
					continue
				}
				gotSeq := byte(kermitUnToChar(buf[i+2]) & 63)
				typ := buf[i+3]
				if (typ == 'Y' || typ == 'N') && gotSeq == expect&63 {
					x.buf = append(x.buf[:0], buf[i+4:]...)
					if typ == 'Y' {
						return nil
					}
					return errors.New("kermit nak")
				}
			}
			if len(x.buf) > 4096 {
				x.buf = x.buf[len(x.buf)-2048:]
			}
			select {
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	sendRetry := func(typ byte, payload []byte) error {
		for retry := 0; retry < 10; retry++ {
			s := seq
			if err := x.send(kermitPacket(s, typ, payload)); err != nil {
				return err
			}
			if err := waitKermitAck(s, 10*time.Second); err != nil {
				if err == errTimeout {
					return err
				}
				continue // NAK：重发同一包，不推进序号
			}
			seq = (seq + 1) & 0x3f
			return nil
		}
		return errTimeout
	}
	// Send-Init：MAXLEN/TIME/NPAD/PADC/EOL/QCTL 编码与 U-Boot loadb 兼容
	initData := []byte{kermitToChar(94), kermitToChar(5), kermitToChar(0), '@', kermitToChar(0x0d), '#'}
	if err := sendRetry('S', initData); err != nil {
		return err
	}
	fname := filename
	if fname == "" {
		fname = "file.bin"
	}
	if err := sendRetry('F', []byte(fname)); err != nil {
		return err
	}
	var sent int64
	for off := 0; off < len(data); off += 32 {
		end := off + 32
		if end > len(data) {
			end = len(data)
		}
		if err := sendRetry('D', data[off:end]); err != nil {
			return err
		}
		sent += int64(end - off)
		if progress != nil {
			progress(sent)
		}
	}
	if err := sendRetry('Z', nil); err != nil {
		return err
	}
	if err := sendRetry('B', nil); err != nil {
		return err
	}
	return nil
}

// ---- SREC（U-Boot loads）----

func (x *xfer) srec(data []byte, progress func(int64)) error {
	x.dropBuf()
	const lineSize = 32
	// 固定基址 0x00000000 输出 16/24 位地址记录；按数据长度选 S1（16 位）/S2（24 位）/S3（32 位）
	typ := byte('1')
	addrBytes := 2
	if len(data) > 0xFFFF {
		typ = byte('2')
		addrBytes = 3
	}
	if int64(len(data)) > 0xFFFFFF {
		typ = byte('3')
		addrBytes = 4
	}
	mkLine := func(tc byte, ab int, addr uint32, chunk []byte) []byte {
		n := ab + len(chunk) + 1
		raw := make([]byte, 0, 2+n+2)
		raw = append(raw, byte(n))
		for i := ab - 1; i >= 0; i-- {
			raw = append(raw, byte(addr>>(8*i)))
		}
		raw = append(raw, chunk...)
		sum := 0
		for _, b := range raw {
			sum += int(b)
		}
		chk := byte(^sum)
		var out bytes.Buffer
		fmt.Fprintf(&out, "S%c%02X", tc, n)
		for _, b := range raw[1:] {
			fmt.Fprintf(&out, "%02X", b)
		}
		fmt.Fprintf(&out, "%02X\r\n", chk)
		return out.Bytes()
	}
	line := func(addr uint32, chunk []byte) []byte {
		return mkLine(typ, addrBytes, addr, chunk)
	}
	// 头部记录 S0 固定 2 字节地址，不随数据地址宽度变化
	hdr := mkLine('0', 2, 0, []byte("HDR"))
	if err := x.send(hdr); err != nil {
		return err
	}
	var sent int64
	for off := 0; off < len(data); off += lineSize {
		end := off + lineSize
		if end > len(data) {
			end = len(data)
		}
		if err := x.send(line(uint32(off), data[off:end])); err != nil {
			return err
		}
		sent += int64(end - off)
		if progress != nil {
			progress(sent)
		}
		time.Sleep(2 * time.Millisecond)
	}
	// 结束记录 S5（记录数）/S9（起始地址）
	_ = x.send([]byte("S9030000FC\r\n"))
	return nil
}
