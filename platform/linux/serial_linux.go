//go:build linux

// Package linux 提供 Linux 平台实现（串口、平台默认值）。
// 串口实现只使用标准库 syscall（termios/termios2/ppoll/ioctl），不引入第三方模块。
package linux

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"ssh-bridge-v5/platform/common"
)

const (
	ioctlTCGETS      = 0x5401
	ioctlTCSETS      = 0x5402
	ioctlTCGETS2     = 0x802C542A
	ioctlTCSETS2     = 0x402C542B
	ioctlTIOCMGET    = 0x5415
	ioctlTIOCMBIS    = 0x5416
	ioctlTIOCMBIC    = 0x5417
	ioctlTCSBRK      = 0x5409
	ioctlTIOCGICOUNT = 0x545D

	iflagIGNBRK = 0x1
	iflagBRKINT = 0x2
	iflagPARMRK = 0x8
	iflagISTRIP = 0x20
	iflagINLCR  = 0x40
	iflagIGNCR  = 0x80
	iflagICRNL  = 0x100
	iflagIXON   = 0x400
	iflagIXANY  = 0x800
	iflagIXOFF  = 0x1000
	oflagOPOST  = 0x1
	lflagISIG   = 0x1
	lflagICANON = 0x2
	lflagECHO   = 0x8
	lflagECHONL = 0x40
	lflagIEXTEN = 0x8000

	cflagCSIZE   = 0x30
	cflagCS5     = 0x0
	cflagCS6     = 0x10
	cflagCS7     = 0x20
	cflagCS8     = 0x30
	cflagCSTOPB  = 0x40
	cflagCREAD   = 0x80
	cflagPARENB  = 0x100
	cflagPARODD  = 0x200
	cflagCLOCAL  = 0x800
	cflagCBAUD   = 0x100F
	cflagBOTHER  = 0x1000
	cflagCMSPAR  = 0x40000000
	cflagCRTSCTS = 0x80000000

	tiocmDTR = 0x002
	tiocmRTS = 0x004

	pollIN   = 0x1
	pollOUT  = 0x4
	pollERR  = 0x8
	pollHUP  = 0x10
	pollNVAL = 0x20

	ccVMIN  = 6
	ccVTIME = 5
)

// baudTable 是 termios 标准波特率 → Bxxx 编码（asm-generic）。
var baudTable = map[int]uint32{
	50: 1, 75: 2, 110: 3, 134: 4, 150: 5, 200: 6, 300: 7, 600: 8, 1200: 9,
	1800: 10, 2400: 11, 4800: 12, 9600: 13, 19200: 14, 38400: 15,
	57600: 0x1001, 115200: 0x1002, 230400: 0x1003, 460800: 0x1004,
	500000: 0x1005, 576000: 0x1006, 921600: 0x1007, 1000000: 0x1008,
	1152000: 0x1009, 1500000: 0x100A, 2000000: 0x100B, 2500000: 0x100C,
	3000000: 0x100D, 3500000: 0x100E, 4000000: 0x100F,
}

// termios2 对应内核 struct termios2（44 字节，支持 BOTHER 任意波特率）。
type termios2 struct {
	Iflag  uint32
	Oflag  uint32
	Cflag  uint32
	Lflag  uint32
	Line   uint8
	Cc     [19]uint8
	Ispeed uint32
	Ospeed uint32
}

type pollfd struct {
	Fd      int32
	Events  int16
	Revents int16
}

type timespec struct {
	Sec  int64
	Nsec int64
}

// serialICounter 对应内核 struct serial_icounter_struct（TIOCGICOUNT）。
type serialICounter struct {
	CTS        uint32
	DSR        uint32
	RNG        uint32
	DCD        uint32
	RX         uint32
	TX         uint32
	Frame      uint32
	Overrun    uint32
	Parity     uint32
	Brk        uint32
	BufOverrun uint32
	Reserved   [9]uint32
}

type serialPort struct {
	fd     int
	closed atomic.Bool

	mu       sync.Mutex
	baseline serialICounter
	hasBase  bool
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg))
	if e != 0 {
		return e
	}
	return nil
}

func ioctlVal(fd int, req uintptr, val uintptr) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, val)
	if e != 0 {
		return e
	}
	return nil
}

// buildTermios 按参数填充原始模式 termios 标志（termios 与 termios2 共用）。
func applyTermios(i *uint32, o *uint32, c *uint32, l *uint32, cc []uint8, params common.SerialParams) error {
	if params.BaudRate < 50 || params.BaudRate > 10000000 {
		return fmt.Errorf("baudrate out of range: %d", params.BaudRate)
	}
	if params.DataBits < 5 || params.DataBits > 8 {
		return fmt.Errorf("databits out of range: %d", params.DataBits)
	}
	// 原始模式（cfmakeraw 语义）
	*i &^= iflagIGNBRK | iflagBRKINT | iflagPARMRK | iflagISTRIP | iflagINLCR | iflagIGNCR | iflagICRNL | iflagIXON | iflagIXOFF | iflagIXANY
	*o &^= oflagOPOST
	*l &^= lflagECHO | lflagECHONL | lflagICANON | lflagISIG | lflagIEXTEN

	*c &^= cflagCSIZE | cflagPARENB | cflagPARODD | cflagCSTOPB | cflagCMSPAR | cflagCRTSCTS | cflagCBAUD
	*c |= cflagCREAD | cflagCLOCAL
	switch params.DataBits {
	case 5:
		*c |= cflagCS5
	case 6:
		*c |= cflagCS6
	case 7:
		*c |= cflagCS7
	case 8:
		*c |= cflagCS8
	}
	switch params.Parity {
	case "", common.ParityNone:
	case common.ParityEven:
		*c |= cflagPARENB
	case common.ParityOdd:
		*c |= cflagPARENB | cflagPARODD
	case common.ParityMark:
		*c |= cflagPARENB | cflagPARODD | cflagCMSPAR
	case common.ParitySpace:
		*c |= cflagPARENB | cflagCMSPAR
	default:
		return fmt.Errorf("invalid parity: %q", params.Parity)
	}
	switch params.StopBits {
	case "", common.Stop1:
	case common.Stop1_5:
		if params.DataBits != 5 {
			return errors.New("stopbits 1.5 requires databits 5")
		}
		*c |= cflagCSTOPB
	case common.Stop2:
		*c |= cflagCSTOPB
	default:
		return fmt.Errorf("invalid stopbits: %q", params.StopBits)
	}
	switch params.FlowControl {
	case "", common.FlowNone:
	case common.FlowRTSCTS:
		*c |= cflagCRTSCTS
	case common.FlowXONXOFF:
		*i |= iflagIXON | iflagIXOFF
	default:
		return fmt.Errorf("invalid flowcontrol: %q", params.FlowControl)
	}
	if b, std := baudTable[params.BaudRate]; std {
		*c |= b
	}
	cc[ccVMIN] = 1
	cc[ccVTIME] = 0
	return nil
}

// configure 在已打开的 fd 上应用参数（标准波特率走 termios，非标走 termios2+BOTHER）。
func configure(fd int, params common.SerialParams) error {
	if _, std := baudTable[params.BaudRate]; std || params.BaudRate == 0 {
		var t syscall.Termios
		if err := ioctl(fd, ioctlTCGETS, unsafe.Pointer(&t)); err != nil {
			return fmt.Errorf("TCGETS: %w", err)
		}
		if err := applyTermios(&t.Iflag, &t.Oflag, &t.Cflag, &t.Lflag, t.Cc[:], params); err != nil {
			return err
		}
		if err := ioctl(fd, ioctlTCSETS, unsafe.Pointer(&t)); err != nil {
			return fmt.Errorf("TCSETS: %w", err)
		}
		return nil
	}
	var t2 termios2
	if err := ioctl(fd, ioctlTCGETS2, unsafe.Pointer(&t2)); err != nil {
		return fmt.Errorf("TCGETS2: %w", err)
	}
	if err := applyTermios(&t2.Iflag, &t2.Oflag, &t2.Cflag, &t2.Lflag, t2.Cc[:], params); err != nil {
		return err
	}
	t2.Cflag = (t2.Cflag &^ cflagCBAUD) | cflagBOTHER
	t2.Ispeed = uint32(params.BaudRate)
	t2.Ospeed = uint32(params.BaudRate)
	if err := ioctl(fd, ioctlTCSETS2, unsafe.Pointer(&t2)); err != nil {
		return fmt.Errorf("TCSETS2: %w", err)
	}
	return nil
}

// Open 打开 Linux 串口（原始模式）。
func (p *linuxProvider) Open(params common.SerialParams) (common.SerialPort, error) {
	path := strings.TrimSpace(params.Path)
	if path == "" {
		return nil, errors.New("serial device path is empty")
	}
	// 先校验参数合法性（避免打开后才发现非法）——用一次 dry-run 检查。
	dummy := make([]uint8, 32)
	var a, b, c, d uint32
	if err := applyTermios(&a, &b, &c, &d, dummy, params); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s failed: %w", path, err)
	}
	port := &serialPort{fd: fd}
	if err := configure(fd, params); err != nil {
		_ = port.Close()
		return nil, err
	}
	dtr, rts := params.DTR, params.RTS
	if err := port.SetLine(&dtr, &rts); err != nil {
		// 部分伪终端/适配器不支持线控：不视为打开失败（线控接口会单独返回错误）。
		_ = err
	}
	var base serialICounter
	if err := ioctl(fd, ioctlTIOCGICOUNT, unsafe.Pointer(&base)); err == nil {
		port.baseline = base
		port.hasBase = true
	}
	return port, nil
}

func timespecFromDuration(d time.Duration) timespec {
	if d < 0 {
		d = 0
	}
	return timespec{Sec: int64(d / time.Second), Nsec: int64(d % time.Second)}
}

// poll 等待 fd 上的事件（毫秒精度）。返回 revents。
func (p *serialPort) poll(events int16, timeout time.Duration) (int16, error) {
	pf := pollfd{Fd: int32(p.fd), Events: events}
	ts := timespecFromDuration(timeout)
	_, _, e := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&pf)), 1, uintptr(unsafe.Pointer(&ts)), 0, 0, 0)
	if e == syscall.EINTR {
		return 0, nil
	}
	if e != 0 {
		return 0, e
	}
	return pf.Revents, nil
}

func (p *serialPort) Read(buf []byte, timeout time.Duration) (int, error) {
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	if len(buf) == 0 {
		return 0, nil
	}
	deadline := time.Now().Add(timeout)
	for {
		remain := time.Until(deadline)
		if remain < 0 {
			remain = 0
		}
		rev, err := p.poll(pollIN, remain)
		if err != nil {
			return 0, err
		}
		if p.closed.Load() {
			return 0, errors.New("port closed")
		}
		if rev == 0 {
			return 0, nil
		}
		if rev&pollNVAL != 0 {
			return 0, errors.New("port closed")
		}
		if rev&(pollIN|pollHUP|pollERR) != 0 {
			n, rerr := syscall.Read(p.fd, buf)
			if n > 0 {
				return n, nil
			}
			if rerr == syscall.EAGAIN || rerr == syscall.EINTR {
				if time.Now().After(deadline) {
					return 0, nil
				}
				continue
			}
			if rerr != nil {
				return 0, rerr
			}
			if rev&pollIN == 0 {
				return 0, errors.New("device hangup")
			}
		}
		if time.Now().After(deadline) {
			return 0, nil
		}
	}
}

func (p *serialPort) Write(buf []byte, timeout time.Duration) (int, error) {
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	deadline := time.Now().Add(timeout)
	written := 0
	for written < len(buf) {
		n, err := syscall.Write(p.fd, buf[written:])
		if n > 0 {
			written += n
			continue
		}
		if err == syscall.EAGAIN {
			remain := time.Until(deadline)
			if remain <= 0 {
				return written, errors.New("write timeout")
			}
			rev, perr := p.poll(pollOUT, remain)
			if perr != nil {
				return written, perr
			}
			if rev == 0 {
				return written, errors.New("write timeout")
			}
			if rev&pollNVAL != 0 {
				return written, errors.New("port closed")
			}
			continue
		}
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return written, err
		}
		return written, errors.New("write returned 0")
	}
	return written, nil
}

func (p *serialPort) SetLine(dtr, rts *bool) error {
	if p.closed.Load() {
		return errors.New("port closed")
	}
	if dtr == nil && rts == nil {
		return nil
	}
	// 两条线可能一置位一清除：分别调用。
	if dtr != nil {
		r := uintptr(ioctlTIOCMBIC)
		if *dtr {
			r = ioctlTIOCMBIS
		}
		v := int32(tiocmDTR)
		if err := ioctl(p.fd, r, unsafe.Pointer(&v)); err != nil {
			return fmt.Errorf("DTR: %w", err)
		}
	}
	if rts != nil {
		r := uintptr(ioctlTIOCMBIC)
		if *rts {
			r = ioctlTIOCMBIS
		}
		v := int32(tiocmRTS)
		if err := ioctl(p.fd, r, unsafe.Pointer(&v)); err != nil {
			return fmt.Errorf("RTS: %w", err)
		}
	}
	return nil
}

func (p *serialPort) SendBreak() error {
	if p.closed.Load() {
		return errors.New("port closed")
	}
	return ioctlVal(p.fd, ioctlTCSBRK, 0) // tcsendbreak(fd, 0)
}

func (p *serialPort) ModemLines() (common.ModemLines, error) {
	if p.closed.Load() {
		return common.ModemLines{}, errors.New("port closed")
	}
	var bits int32
	if err := ioctl(p.fd, ioctlTIOCMGET, unsafe.Pointer(&bits)); err != nil {
		return common.ModemLines{}, err
	}
	return common.ModemLines{
		CTS: bits&0x020 != 0, // TIOCM_CTS
		DSR: bits&0x100 != 0, // TIOCM_DSR
		DCD: bits&0x040 != 0, // TIOCM_CAR
		RI:  bits&0x080 != 0, // TIOCM_RNG
	}, nil
}

// ErrorCounters 通过 TIOCGICOUNT 只读读取驱动累计计数并减去打开基线（不重置驱动计数）。
func (p *serialPort) ErrorCounters() (common.SerialErrors, bool) {
	if p.closed.Load() {
		return common.SerialErrors{}, false
	}
	var cur serialICounter
	if err := ioctl(p.fd, ioctlTIOCGICOUNT, unsafe.Pointer(&cur)); err != nil {
		return common.SerialErrors{}, false
	}
	p.mu.Lock()
	base := p.baseline
	has := p.hasBase
	p.mu.Unlock()
	if !has {
		base = cur
	}
	diff := func(a, b uint32) uint64 {
		if a < b {
			return 0
		}
		return uint64(a - b)
	}
	return common.SerialErrors{
		Frame:         diff(cur.Frame, base.Frame),
		Parity:        diff(cur.Parity, base.Parity),
		Overrun:       diff(cur.Overrun, base.Overrun),
		Break:         diff(cur.Brk, base.Brk),
		BufferOverrun: diff(cur.BufOverrun, base.BufOverrun),
	}, true
}

func (p *serialPort) Close() error {
	if p.closed.Swap(true) {
		return nil
	}
	return syscall.Close(p.fd)
}

// EnumPorts 扫描 /dev 下 ttyUSB/ttyACM/ttyS/ttyAMA/ttymxc 前缀项。
func (p *linuxProvider) EnumPorts() []common.PortInfo {
	entries, err := os.ReadDir("/dev")
	if err != nil {
		return []common.PortInfo{}
	}
	out := make([]common.PortInfo, 0, 8)
	prefixes := []string{"ttyUSB", "ttyACM", "ttyS", "ttyAMA", "ttymxc"}
	for _, e := range entries {
		name := e.Name()
		match := false
		for _, pre := range prefixes {
			if strings.HasPrefix(name, pre) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		path := "/dev/" + name
		out = append(out, common.PortInfo{Device: path, Path: path})
	}
	return out
}

// linuxPortKey 归一化 /dev 设备路径（解析 by-id 等符号链接后比较）。
func linuxPortKey(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return filepath.Clean(p)
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// linuxOpenProbe 仅在 /proc 访问不完整（无权限读取其他进程 fd）时作为兜底：
// 尝试只读打开并加非阻塞排他 flock；遇到 TIOCEXCL 的进程会让 open 返回 EBUSY / flock EWOULDBLOCK。
func linuxOpenProbe(path string) string {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if err == syscall.EBUSY {
			return common.PortStateBusy
		}
		return common.PortStateUnknown
	}
	defer syscall.Close(fd)
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err == syscall.EWOULDBLOCK || err == syscall.EAGAIN {
			return common.PortStateBusy
		}
		return common.PortStateUnknown
	}
	_ = syscall.Flock(fd, syscall.LOCK_UN)
	return common.PortStateFree
}

// ProbePorts 探测 Linux 串口占用状态（供 GET /serial/ports?status=1）。
// 默认只扫描 /proc/<pid>/fd 的符号链接，不打开端口、不改变线态，也不受 TIOCEXCL 限制；
// 当前实例自身已打开的通道会由 Manager 先识别为 busy 并带 channel 名。
// 若 /proc 中存在无权读取的进程 fd，则对未发现占用的端口用 linuxOpenProbe 兜底，仍无法判断时返回 unknown。
func (p *linuxProvider) ProbePorts(paths []string) map[string]string {
	out := make(map[string]string, len(paths))
	if len(paths) == 0 {
		return out
	}
	keys := make(map[string][]string, len(paths))
	for _, path := range paths {
		k := linuxPortKey(path)
		if k == "" {
			out[path] = common.PortStateUnknown
			continue
		}
		keys[k] = append(keys[k], path)
		out[path] = common.PortStateUnknown
	}
	busy := map[string]bool{}
	denied := false
	entries, err := os.ReadDir("/proc")
	if err != nil {
		denied = true
	} else {
		for _, e := range entries {
			if !e.IsDir() || !allDigits(e.Name()) {
				continue
			}
			fdDir := filepath.Join("/proc", e.Name(), "fd")
			fds, err := os.ReadDir(fdDir)
			if err != nil {
				if os.IsPermission(err) {
					denied = true
				}
				continue
			}
			for _, fd := range fds {
				target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
				if err != nil {
					if os.IsPermission(err) {
						denied = true
					}
					continue
				}
				if !strings.HasPrefix(target, "/dev/") {
					continue
				}
				k := linuxPortKey(target)
				if _, wanted := keys[k]; wanted {
					busy[k] = true
				}
			}
		}
	}
	for k, wantedPaths := range keys {
		state := common.PortStateFree
		if busy[k] {
			state = common.PortStateBusy
		} else if denied {
			// /proc 读取不完整时用只读打开/flock 兜底；不同端口分别探测，避免权限不足误报空闲。
			for _, path := range wantedPaths {
				out[path] = linuxOpenProbe(path)
			}
			continue
		}
		for _, path := range wantedPaths {
			out[path] = state
		}
	}
	return out
}
