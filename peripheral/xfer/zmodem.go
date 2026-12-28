package xfer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"ssh-bridge-v5/core/bridge"
)

// 纯 Go ZMODEM 发送端（兼容 lrzsz rz / sz）。
// 协议常量与帧格式参考 ZMODEM 规范及 lrzsz，但实现不依赖任何外部 sz/rz 可执行文件。
const (
	zmZPAD   = '*'
	zmZDLE   = 0x18
	zmZDLEE  = zmZDLE ^ 0x40
	zmZBIN   = 'A'
	zmZHEX   = 'B'
	zmZBIN32 = 'C'

	zmZRQINIT    = 0
	zmZRINIT     = 1
	zmZSINIT     = 2
	zmZACK       = 3
	zmZFILE      = 4
	zmZSKIP      = 5
	zmZNAK       = 6
	zmZABORT     = 7
	zmZFIN       = 8
	zmZRPOS      = 9
	zmZDATA      = 10
	zmZEOF       = 11
	zmZFERR      = 12
	zmZCRC       = 13
	zmZCHALLENGE = 14
	zmZCOMPL     = 15
	zmZCAN       = 16
	zmZFREECNT   = 17

	zmZCRCE = 'h'
	zmZCRCG = 'i'
	zmZCRCQ = 'j'
	zmZCRCW = 'k'

	zmCANFDX  = 0x01
	zmCANFC32 = 0x20
	zmESCCTL  = 0x40

	zmZCBIN = 1

	zmXON  = 0x11
	zmXOFF = 0x13
)

const (
	zmSubpacketSize = 1024
	zmMaxRetries    = 12
)

type zmHeader struct {
	typ   byte
	pos   uint32
	hdr   [4]byte
	crc32 bool
}

type zmSender struct {
	x        *xfer
	m        *Manager
	chName   string
	payload  []byte
	filename string

	crc32    bool
	ctlesc   bool
	turbo    bool
	lastSent byte
}

// sendZmodem 在任意平台使用纯 Go 实现发送 ZMODEM 文件。
func sendZmodem(ctx context.Context, ch *bridge.SerialChannel, payload []byte, filename string, timeout time.Duration, m *Manager) error {
	lk := m.channelLock(ch.Name())
	lk.Lock()
	defer lk.Unlock()
	ch.BeginTask()
	defer ch.EndTask()
	m.setStart(ch.Name(), ProtoZmodem, filename, int64(len(payload)))
	fail := func(err error) error {
		if err == nil {
			err = errTimeout
		}
		m.setError(err)
		return err
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if strings.TrimSpace(filename) == "" {
		return fail(errors.New("filename is required for zmodem"))
	}
	base := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `\/:`) {
		return fail(errors.New("invalid filename"))
	}
	x := &xfer{ctx: ctx, ch: ch, ring: ch.Ring(), deadline: time.Now().Add(timeout)}
	x.arm()
	// 回看最近一小段输出，兼容对端 rz 在本次请求之前已发出 ZRINIT 的情况。
	if total := x.ring.Total(); total > 2048 {
		x.cursor = total - 2048
	} else {
		x.cursor = 0
	}
	oldWriter := x.writeFn
	x.writeFn = ch.WriteBytes
	defer func() { x.writeFn = oldWriter }()

	z := &zmSender{x: x, m: m, chName: ch.Name(), payload: payload, filename: base, turbo: false}
	if err := z.run(); err != nil {
		return fail(err)
	}
	m.setDone(int64(len(payload)))
	return nil
}

func (z *zmSender) run() error {
	rxBuf, err := z.handshake()
	if err != nil {
		return err
	}
	if rxBuf <= 0 || rxBuf > 65535 {
		rxBuf = 1024
	}
	subSize := zmSubpacketSize
	if rxBuf < subSize {
		subSize = rxBuf
	}
	if subSize < 32 {
		subSize = 32
	}
	z.x.buf = z.x.buf[:0]

	// ZFILE 头 + 文件信息子包（文件名 NUL + 大小/时间/权限/序号/剩余信息）。
	var info bytes.Buffer
	info.WriteString(z.filename)
	info.WriteByte(0)
	fmt.Fprintf(&info, "%d %d %o 0 0 0", len(z.payload), time.Now().Unix(), 0100644)
	info.WriteByte(0)
	hdr := [4]byte{0, 0, 0, zmZCBIN}
	if err := z.sendFileHeader(zmZFILE, hdr, info.Bytes()); err != nil {
		return err
	}
	pos, err := z.waitFileAccept()
	if err != nil {
		return err
	}
	if pos > uint32(len(z.payload)) {
		return errors.New("receiver requested position beyond end of file")
	}

	if err := z.sendFileData(pos, subSize); err != nil {
		return err
	}
	if err := z.finish(); err != nil {
		return err
	}
	return nil
}

func (z *zmSender) handshake() (int, error) {
	// 先看缓冲区里是否已有对端就绪的 ZRINIT。
	if h, err := z.waitHeader(300 * time.Millisecond); err == nil {
		if rx, ok, herr := z.handleRinit(h); ok {
			return rx, herr
		}
	}
	for attempt := 0; attempt < 4; attempt++ {
		if err := z.sendHexHeader(zmZRQINIT, 0, [4]byte{}); err != nil {
			return 0, err
		}
		end := time.Now().Add(4 * time.Second)
		for time.Now().Before(end) {
			h, err := z.waitHeader(time.Until(end))
			if err != nil {
				if errors.Is(err, errTimeout) {
					break
				}
				return 0, err
			}
			switch h.typ {
			case zmZRINIT:
				rx, ok, herr := z.handleRinit(h)
				if ok {
					return rx, herr
				}
			case zmZCHALLENGE:
				_ = z.sendHexHeader(zmZACK, h.pos, [4]byte{})
			case zmZCAN:
				return 0, errors.New("receiver cancelled zmodem session")
			case zmZABORT, zmZFERR:
				return 0, errors.New("receiver aborted zmodem session")
			}
		}
	}
	return 0, errTimeout
}

func (z *zmSender) handleRinit(h zmHeader) (int, bool, error) {
	flags := h.hdr[3]
	z.crc32 = flags&zmCANFC32 != 0
	z.ctlesc = flags&zmESCCTL != 0
	rx := int(h.hdr[0]) | int(h.hdr[1])<<8
	if rx == 0 {
		rx = 1024
	}
	return rx, true, nil
}

func (z *zmSender) waitFileAccept() (uint32, error) {
	retries := 0
	for {
		h, err := z.waitHeader(5 * time.Second)
		if err != nil {
			if errors.Is(err, errTimeout) {
				if retries++; retries <= 3 {
					hdr := [4]byte{0, 0, 0, zmZCBIN}
					var info bytes.Buffer
					info.WriteString(z.filename)
					info.WriteByte(0)
					fmt.Fprintf(&info, "%d %d %o 0 0 0", len(z.payload), time.Now().Unix(), 0100644)
					info.WriteByte(0)
					if e := z.sendFileHeader(zmZFILE, hdr, info.Bytes()); e != nil {
						return 0, e
					}
					continue
				}
			}
			return 0, err
		}
		switch h.typ {
		case zmZRPOS:
			return h.pos, nil
		case zmZACK:
			if retries++; retries > 3 {
				return 0, errors.New("receiver keeps rejecting file header")
			}
			hdr := [4]byte{0, 0, 0, zmZCBIN}
			var info bytes.Buffer
			info.WriteString(z.filename)
			info.WriteByte(0)
			fmt.Fprintf(&info, "%d %d %o 0 0 0", len(z.payload), time.Now().Unix(), 0100644)
			info.WriteByte(0)
			if err := z.sendFileHeader(zmZFILE, hdr, info.Bytes()); err != nil {
				return 0, err
			}
		case zmZNAK:
			if retries++; retries > 3 {
				return 0, errors.New("receiver keeps rejecting file header")
			}
			hdr := [4]byte{0, 0, 0, zmZCBIN}
			var info bytes.Buffer
			info.WriteString(z.filename)
			info.WriteByte(0)
			fmt.Fprintf(&info, "%d %d %o 0 0 0", len(z.payload), time.Now().Unix(), 0100644)
			info.WriteByte(0)
			if err := z.sendFileHeader(zmZFILE, hdr, info.Bytes()); err != nil {
				return 0, err
			}
		case zmZRINIT:
			// 对端可能在我们发出 ZFILE 前已排队的 ZRINIT，忽略并继续等 ZRPOS/ZACK。
		case zmZSKIP:
			return 0, errors.New("receiver skipped file")
		case zmZCAN:
			return 0, errors.New("receiver cancelled transfer")
		case zmZABORT, zmZFERR, zmZFIN:
			return 0, errors.New("receiver aborted transfer")
		case zmZCRC:
			_ = z.sendHeaderValue(zmZCRC, z.crcFor(h.pos), zmZCRC)
			// 继续等待 ZRPOS/ZACK
		case zmZCHALLENGE:
			_ = z.sendHexHeader(zmZACK, h.pos, [4]byte{})
		}
	}
}

func (z *zmSender) sendFileHeader(typ byte, hdr [4]byte, info []byte) error {
	if err := z.sendBinaryHeader(typ, hdr); err != nil {
		return err
	}
	return z.sendDataFrame(info, zmZCRCW)
}

func (z *zmSender) sendFileData(pos uint32, subSize int) error {
	total := uint32(len(z.payload))
	resyncs := 0
	stuck := 0
	for {
		for pos < total {
			end := int(pos) + subSize
			if end > len(z.payload) {
				end = len(z.payload)
			}
			hdr := posBytes(pos)
			if err := z.sendBinaryHeader(zmZDATA, hdr); err != nil {
				return err
			}
			if err := z.sendDataFrame(z.payload[pos:end], zmZCRCW); err != nil {
				return err
			}
			expected := uint32(end)
			accepted := false
			for !accepted {
				h, err := z.waitHeader(6 * time.Second)
				if err != nil {
					if errors.Is(err, errTimeout) {
						if resyncs++; resyncs > zmMaxRetries {
							return errTimeout
						}
						break
					}
					return err
				}
				switch h.typ {
				case zmZACK:
					if h.pos > pos && h.pos <= expected {
						pos = h.pos
						z.m.setSent(int64(pos))
						accepted = true
						stuck = 0
					} else if h.pos == pos {
						if stuck++; stuck > 3 {
							return errors.New("receiver did not advance transfer position")
						}
						accepted = false
						break
					} else if h.pos > expected {
						// 接收端声称收到超过本次发送末尾：按接收端位置继续。
						pos = h.pos
						z.m.setSent(int64(pos))
						accepted = true
					}
				case zmZRPOS:
					resyncs++
					if resyncs > zmMaxRetries {
						return errors.New("too many receiver resync requests")
					}
					if h.pos > total {
						return errors.New("receiver requested position beyond end of file")
					}
					pos = h.pos
					z.m.setSent(int64(pos))
					accepted = true // 跳出 ACK 等待，按新位置重发
				case zmZSKIP:
					return errors.New("receiver skipped file")
				case zmZCAN:
					return errors.New("receiver cancelled transfer")
				case zmZABORT, zmZFERR, zmZFIN:
					return errors.New("receiver aborted transfer")
				case zmZCRC:
					if err := z.sendHeaderValue(zmZCRC, z.crcFor(h.pos), zmZCRC); err != nil {
						return err
					}
				case zmZCHALLENGE:
					_ = z.sendHexHeader(zmZACK, h.pos, [4]byte{})
				}
			}
			if pos < expected {
				// 超时或接收端要求回到更早位置：重新进入外层循环重发。
				break
			}
		}
		if pos >= total {
			break
		}
	}
	if total == 0 {
		if err := z.sendBinaryHeader(zmZDATA, posBytes(0)); err != nil {
			return err
		}
		if err := z.sendDataFrame(nil, zmZCRCE); err != nil {
			return err
		}
	}

	// ZEOF 阶段：接收端回 ZRINIT 表示文件收齐；ZRPOS 则回到数据阶段续传。
	retries := 0
	for {
		if err := z.sendBinaryHeader(zmZEOF, posBytes(total)); err != nil {
			return err
		}
		h, err := z.waitHeader(6 * time.Second)
		if err != nil {
			if errors.Is(err, errTimeout) {
				if retries++; retries <= 3 {
					continue
				}
			}
			return err
		}
		switch h.typ {
		case zmZRINIT:
			return nil
		case zmZACK:
			if retries++; retries > 6 {
				return errors.New("receiver did not confirm end of file")
			}
			continue
		case zmZRPOS:
			if h.pos > total {
				return errors.New("receiver requested position beyond end of file")
			}
			if h.pos == total {
				continue
			}
			return z.sendFileData(h.pos, subSize)
		case zmZSKIP:
			return errors.New("receiver skipped file")
		case zmZCAN:
			return errors.New("receiver cancelled transfer")
		case zmZABORT, zmZFERR, zmZFIN:
			return errors.New("receiver aborted transfer")
		case zmZCRC:
			_ = z.sendHeaderValue(zmZCRC, z.crcFor(h.pos), zmZCRC)
		case zmZCHALLENGE:
			_ = z.sendHexHeader(zmZACK, h.pos, [4]byte{})
		}
	}
}

func (z *zmSender) finish() error {
	for attempt := 0; attempt < 3; attempt++ {
		if err := z.sendHexHeader(zmZFIN, 0, [4]byte{}); err != nil {
			return err
		}
		end := time.Now().Add(2 * time.Second)
		for time.Now().Before(end) {
			h, err := z.waitHeader(time.Until(end))
			if err != nil {
				break
			}
			if h.typ == zmZFIN {
				_ = z.x.send([]byte{'O', 'O'})
				return nil
			}
			if h.typ == zmZCAN {
				return nil
			}
		}
	}
	// 对端未回 ZFIN 时尝试已送达，返回成功但不再等待。
	return nil
}

func (z *zmSender) crcFor(n uint32) uint32 {
	data := z.payload
	if n > 0 && int(n) < len(data) {
		data = data[:n]
	}
	return zmCRC32(data)
}

func (z *zmSender) nextHeader(deadline time.Time) (zmHeader, error) {
	for {
		if err := z.x.ctx.Err(); err != nil {
			return zmHeader{}, err
		}
		if !time.Now().Before(z.x.deadline) {
			return zmHeader{}, errTimeout
		}
		h, consumed, needMore, skip := parseZmHeader(z.x.buf)
		if consumed > 0 {
			z.x.buf = append(z.x.buf[:0], z.x.buf[consumed:]...)
			return h, nil
		}
		if skip > 0 {
			z.x.buf = append(z.x.buf[:0], z.x.buf[skip:]...)
			continue
		}
		if needMore {
			if !time.Now().Before(deadline) {
				return zmHeader{}, errTimeout
			}
			oldLen := len(z.x.buf)
			z.x.pull()
			if len(z.x.buf) == oldLen {
				select {
				case <-z.x.ctx.Done():
					return zmHeader{}, z.x.ctx.Err()
				case <-time.After(5 * time.Millisecond):
				}
			}
			if len(z.x.buf) > 65536 {
				// 防止长时间垃圾输入撑爆缓冲：保留尾部一段。
				z.x.buf = append(z.x.buf[:0], z.x.buf[len(z.x.buf)-4096:]...)
			}
		}
	}
}

func (z *zmSender) waitHeader(wait time.Duration) (zmHeader, error) {
	if wait <= 0 {
		return zmHeader{}, errTimeout
	}
	end := time.Now().Add(wait)
	if end.After(z.x.deadline) {
		end = z.x.deadline
	}
	return z.nextHeader(end)
}

func posBytes(pos uint32) [4]byte {
	return [4]byte{byte(pos), byte(pos >> 8), byte(pos >> 16), byte(pos >> 24)}
}

func (z *zmSender) sendBinaryHeader(typ byte, hdr [4]byte) error {
	out := make([]byte, 0, 24)
	out = append(out, zmZPAD, zmZDLE)
	if z.crc32 {
		out = append(out, zmZBIN32)
	} else {
		out = append(out, zmZBIN)
	}
	z.lastSent = zmZDLE
	out = z.encByte(out, typ)
	for _, b := range hdr {
		out = z.encByte(out, b)
	}
	if z.crc32 {
		crc := uint32(0xffffffff)
		crc = zmUpdCRC32(typ, crc)
		for _, b := range hdr {
			crc = zmUpdCRC32(b, crc)
		}
		crc = ^crc
		for i := 0; i < 4; i++ {
			out = z.encByte(out, byte(crc))
			crc >>= 8
		}
	} else {
		var crc uint16
		crc = zmUpdCRC16(typ, crc)
		for _, b := range hdr {
			crc = zmUpdCRC16(b, crc)
		}
		crc = zmUpdCRC16(0, zmUpdCRC16(0, crc))
		out = z.encByte(out, byte(crc>>8))
		out = z.encByte(out, byte(crc))
	}
	return z.x.send(out)
}

func (z *zmSender) sendDataFrame(data []byte, frameEnd byte) error {
	out := make([]byte, 0, len(data)+16)
	if z.crc32 {
		crc := uint32(0xffffffff)
		for _, b := range data {
			out = z.encByte(out, b)
			crc = zmUpdCRC32(b, crc)
		}
		out = append(out, zmZDLE, frameEnd)
		z.lastSent = frameEnd
		crc = zmUpdCRC32(frameEnd, crc)
		crc = ^crc
		for i := 0; i < 4; i++ {
			out = z.encByte(out, byte(crc))
			crc >>= 8
		}
	} else {
		var crc uint16
		for _, b := range data {
			out = z.encByte(out, b)
			crc = zmUpdCRC16(b, crc)
		}
		out = append(out, zmZDLE, frameEnd)
		z.lastSent = frameEnd
		crc = zmUpdCRC16(frameEnd, crc)
		crc = zmUpdCRC16(0, zmUpdCRC16(0, crc))
		out = z.encByte(out, byte(crc>>8))
		out = z.encByte(out, byte(crc))
	}
	if frameEnd == zmZCRCW {
		out = append(out, zmXON)
		z.lastSent = zmXON
	}
	return z.x.send(out)
}

func (z *zmSender) sendHexHeader(typ byte, pos uint32, hdr [4]byte) error {
	if hdr == ([4]byte{}) {
		hdr = posBytes(pos)
	}
	raw := []byte{typ & 0x7f, hdr[0], hdr[1], hdr[2], hdr[3]}
	crc := zmCRC16(raw)
	out := []byte{zmZPAD, zmZPAD, zmZDLE, zmZHEX}
	const hexdig = "0123456789abcdef"
	for _, b := range raw {
		out = append(out, hexdig[b>>4], hexdig[b&0x0f])
	}
	out = append(out, hexdig[crc>>12], hexdig[(crc>>8)&0x0f], hexdig[(crc>>4)&0x0f], hexdig[crc&0x0f])
	out = append(out, '\r', '\n'|0x80)
	if typ != zmZFIN && typ != zmZACK {
		out = append(out, zmXON)
	}
	return z.x.send(out)
}

// sendHeaderValue 用二进制头回传单个 32 位值（如 ZCRC）。
func (z *zmSender) sendHeaderValue(typ byte, value uint32, _ byte) error {
	return z.sendBinaryHeader(typ, posBytes(value))
}

func (z *zmSender) encByte(out []byte, c byte) []byte {
	escape := false
	if c&0x60 == 0 {
		switch c {
		case zmZDLE, zmXON, zmXOFF, zmXON | 0x80, zmXOFF | 0x80:
			escape = true
		case 0x10, 0x90:
			escape = !z.turbo
		case '\r', '\r' | 0x80:
			if z.ctlesc {
				escape = true
			} else if !z.turbo && (z.lastSent&0x7f) == 0x40 {
				escape = true
			}
		default:
			escape = z.ctlesc
		}
	}
	if escape {
		out = append(out, zmZDLE, c^0x40)
		z.lastSent = c ^ 0x40
	} else {
		out = append(out, c)
		z.lastSent = c
	}
	return out
}

// parseZmHeader 从缓冲中解析一个 ZMODEM 头（hex 或二进制）。
// 返回 typ>=0 表示成功；skip>0 表示丢弃前缀垃圾；needMore 表示需继续读。
func parseZmHeader(buf []byte) (h zmHeader, consumed int, needMore bool, skip int) {
	i := bytes.IndexByte(buf, zmZPAD)
	if i < 0 {
		if len(buf) > 0 {
			return h, 0, false, len(buf)
		}
		return h, 0, true, 0
	}
	if i > 0 {
		return h, 0, false, i
	}
	// 连续 ZPAD 后必须出现 ZDLE + 编码类型。
	j := 1
	for j < len(buf) && buf[j] == zmZPAD {
		j++
	}
	if j >= len(buf) {
		return h, 0, true, 0
	}
	if buf[j] != zmZDLE {
		return h, 0, false, 1
	}
	if j+1 >= len(buf) {
		return h, 0, true, 0
	}
	enc := buf[j+1]
	switch enc {
	case zmZHEX:
		start := j + 2
		if len(buf) < start+14 {
			return h, 0, true, 0
		}
		var raw [5]byte
		for k := 0; k < 5; k++ {
			if !isHex(buf[start+2*k]) || !isHex(buf[start+2*k+1]) {
				return h, 0, false, 1
			}
			raw[k] = hexNibble(buf[start+2*k])<<4 | hexNibble(buf[start+2*k+1])
		}
		var crcHex uint16
		for k := 0; k < 4; k++ {
			if !isHex(buf[start+10+k]) {
				return h, 0, false, 1
			}
			crcHex = crcHex<<4 | uint16(hexNibble(buf[start+10+k]))
		}
		if zmCRC16(raw[:]) != crcHex {
			return h, 0, false, 1
		}
		h.typ = raw[0]
		copy(h.hdr[:], raw[1:5])
		h.pos = uint32(raw[1]) | uint32(raw[2])<<8 | uint32(raw[3])<<16 | uint32(raw[4])<<24
		return h, start + 14, false, 0
	case zmZBIN, zmZBIN32:
		idx := j + 2
		var raw [5]byte
		for k := 0; k < 5; k++ {
			v, ni, ok, more := zmReadEscaped(buf, idx)
			if more {
				return h, 0, true, 0
			}
			if !ok {
				return h, 0, false, 1
			}
			raw[k] = v
			idx = ni
		}
		if enc == zmZBIN32 {
			crc := uint32(0xffffffff)
			for _, b := range raw {
				crc = zmUpdCRC32(b, crc)
			}
			for k := 0; k < 4; k++ {
				v, ni, ok, more := zmReadEscaped(buf, idx)
				if more {
					return h, 0, true, 0
				}
				if !ok {
					return h, 0, false, 1
				}
				crc = zmUpdCRC32(v, crc)
				idx = ni
			}
			if crc != 0xDEBB20E3 {
				return h, 0, false, 1
			}
		} else {
			var crc uint16
			for _, b := range raw {
				crc = zmUpdCRC16(b, crc)
			}
			for k := 0; k < 2; k++ {
				v, ni, ok, more := zmReadEscaped(buf, idx)
				if more {
					return h, 0, true, 0
				}
				if !ok {
					return h, 0, false, 1
				}
				crc = zmUpdCRC16(v, crc)
				idx = ni
			}
			if crc != 0 {
				return h, 0, false, 1
			}
		}
		h.typ = raw[0]
		copy(h.hdr[:], raw[1:5])
		h.pos = uint32(raw[1]) | uint32(raw[2])<<8 | uint32(raw[3])<<16 | uint32(raw[4])<<24
		h.crc32 = enc == zmZBIN32
		return h, idx, false, 0
	default:
		return h, 0, false, 1
	}
}

// zmReadEscaped 读取一个 ZDLE 解码后的字节。ok=false 表示非法转义。
// more=true 表示缓冲不足需要继续读取。
func zmReadEscaped(buf []byte, idx int) (b byte, next int, ok bool, more bool) {
	for idx < len(buf) {
		c := buf[idx]
		idx++
		if c&0x60 != 0 {
			return c, idx, true, false
		}
		switch c {
		case zmXON, zmXOFF, zmXON | 0x80, zmXOFF | 0x80:
			continue
		case zmZDLE:
			if idx >= len(buf) {
				return 0, idx, false, true
			}
			e := buf[idx]
			idx++
			switch e {
			case zmXON, zmXOFF, zmXON | 0x80, zmXOFF | 0x80:
				continue
			}
			if e&0x60 == 0x40 {
				return e ^ 0x40, idx, true, false
			}
			return 0, idx, false, false
		default:
			return c, idx, true, false
		}
	}
	return 0, idx, false, true
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func hexNibble(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10
	}
	return 0
}

var zmCRC16Tab = func() [256]uint16 {
	var t [256]uint16
	for i := 0; i < 256; i++ {
		c := uint16(i) << 8
		for j := 0; j < 8; j++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

var zmCRC32Tab = func() [256]uint32 {
	var t [256]uint32
	for i := 0; i < 256; i++ {
		c := uint32(i)
		for j := 0; j < 8; j++ {
			if c&1 != 0 {
				c = c>>1 ^ 0xEDB88320
			} else {
				c >>= 1
			}
		}
		t[i] = c
	}
	return t
}()

func zmUpdCRC16(b byte, crc uint16) uint16 {
	return zmCRC16Tab[(crc>>8)&0xff] ^ (crc << 8) ^ uint16(b)
}

func zmUpdCRC32(b byte, crc uint32) uint32 {
	return zmCRC32Tab[(byte(crc)^b)&0xff] ^ (crc >> 8 & 0x00ffffff)
}

func zmCRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc = zmUpdCRC16(b, crc)
	}
	return zmUpdCRC16(0, zmUpdCRC16(0, crc))
}

func zmCRC32(data []byte) uint32 {
	crc := uint32(0xffffffff)
	for _, b := range data {
		crc = zmUpdCRC32(b, crc)
	}
	return ^crc
}
