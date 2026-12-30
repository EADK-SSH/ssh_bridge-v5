//go:build windows

// Package windows 提供 Windows 平台实现（串口、平台默认值）。
// 串口实现只使用标准库 syscall + kernel32.dll，不引入任何第三方模块（零依赖硬性规则）。
package windows

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"ssh-bridge-v5/platform/common"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procCreateFileW        = kernel32.NewProc("CreateFileW")
	procGetCommState       = kernel32.NewProc("GetCommState")
	procSetCommState       = kernel32.NewProc("SetCommState")
	procSetCommTimeouts    = kernel32.NewProc("SetCommTimeouts")
	procReadFile           = kernel32.NewProc("ReadFile")
	procWriteFile          = kernel32.NewProc("WriteFile")
	procEscapeCommFunction = kernel32.NewProc("EscapeCommFunction")
	procGetCommModemStatus = kernel32.NewProc("GetCommModemStatus")
	procClearCommError     = kernel32.NewProc("ClearCommError")
	procQueryDosDeviceW    = kernel32.NewProc("QueryDosDeviceW")
	procCreateEventW       = kernel32.NewProc("CreateEventW")
	procResetEvent         = kernel32.NewProc("ResetEvent")
	procWaitForSingleObj   = kernel32.NewProc("WaitForSingleObject")
	procCancelIoEx         = kernel32.NewProc("CancelIoEx")
	procGetOverlappedRes   = kernel32.NewProc("GetOverlappedResult")
)

const (
	genericRead    = 0x80000000
	genericWrite   = 0x40000000
	openExisting   = 3
	fileAttrNormal = 0x80
	invalidHandle  = ^uintptr(0)
	maxDword       = 0xFFFFFFFF

	// DCB 标志位（winbase.h）。
	fBinary             = 0x0001
	fParity             = 0x0002
	fOutxCtsFlow        = 0x0004
	fOutX               = 0x0100
	fInX                = 0x0200
	fDtrControlMask     = 0x0030
	dtrControlEnable    = 0x0010
	dtrControlDisable   = 0x0000
	fRtsControlMask     = 0x3000
	rtsControlEnable    = 0x1000
	rtsControlHandshake = 0x2000
	rtsControlDisable   = 0x0000

	// EscapeCommFunction 代码。
	escSetRTS   = 3
	escClrRTS   = 4
	escSetDTR   = 5
	escClrDTR   = 6
	escSetBREAK = 8
	escClrBREAK = 9

	// GetCommModemStatus 位。
	msCTSOn  = 0x0010
	msDSROn  = 0x0020
	msRingOn = 0x0040
	msRLSDOn = 0x0080

	// ClearCommError 错误位。
	ceRxOver   = 0x0001
	ceOverrun  = 0x0002
	ceRxParity = 0x0004
	ceFrame    = 0x0008
	ceBreak    = 0x0010

	breakHoldMs = 200

	fileFlagOverlapped    = 0x40000000
	waitObject0           = 0
	errorIOPending        = syscall.Errno(997)
	readTimeoutFallbackMs = 600000
)

// dcb 对应 Win32 DCB 结构（28 字节）。
type dcb struct {
	DCBlength  uint32
	BaudRate   uint32
	Flags      uint32
	WReserved  uint16
	XonLim     uint16
	XoffLim    uint16
	ByteSize   uint8
	Parity     uint8
	StopBits   uint8
	XonChar    int8
	XoffChar   int8
	ErrorChar  int8
	EofChar    int8
	EvtChar    int8
	WReserved1 uint16
}

// commTimeouts 对应 Win32 COMMTIMEOUTS。
type commTimeouts struct {
	ReadIntervalTimeout         uint32
	ReadTotalTimeoutMultiplier  uint32
	ReadTotalTimeoutConstant    uint32
	WriteTotalTimeoutMultiplier uint32
	WriteTotalTimeoutConstant   uint32
}

// overlapped 对应 Win32 OVERLAPPED（amd64 布局：32 字节）。
type overlapped struct {
	Internal     uintptr
	InternalHigh uintptr
	Offset       uint32
	OffsetHigh   uint32
	HEvent       uintptr
}

// comstat 对应 Win32 COMSTAT（只读所需字段）。
type comstat struct {
	Flags    uint32
	CBInQue  uint32
	CBOutQue uint32
}

// serialPort 是 Windows 串口句柄实现（Overlapped 事件驱动读取，零轮询空闲占用）。
type serialPort struct {
	h       syscall.Handle
	readEv  syscall.Handle
	writeEv syscall.Handle
	closed  atomic.Bool

	readMu      sync.Mutex
	writeMu     sync.Mutex
	mu          sync.Mutex // 保护 errCounters
	errCounters common.SerialErrors
}

// Read 用 Overlapped ReadFile 请求 1 字节并按 event 等待：任一字节到达即完成，
// 不会像普通 ReadFile 请求 4096 字节那样等满总超时（实测 200ms→3ms），空闲时
// 线程阻塞在 WaitForSingleObject 上而不是 1ms 轮询。
func (p *serialPort) Read(buf []byte, timeout time.Duration) (int, error) {
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	if len(buf) == 0 {
		return 0, nil
	}
	p.readMu.Lock()
	defer p.readMu.Unlock()
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	procResetEvent.Call(uintptr(p.readEv))
	ov := overlapped{HEvent: uintptr(p.readEv)}
	var n uint32
	r, _, e := procReadFile.Call(uintptr(p.h), uintptr(unsafe.Pointer(&buf[0])), 1, uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&ov)))
	if r != 0 {
		if n > 0 {
			return int(n), nil
		}
		return 0, nil
	}
	if e != errorIOPending {
		p.noteCommError()
		if p.closed.Load() {
			return 0, errors.New("port closed")
		}
		if e != syscall.Errno(0) {
			return 0, e
		}
		return 0, errors.New("read failed")
	}
	waitMs := uint32(0)
	if timeout > 0 {
		waitMs = uint32((timeout + time.Millisecond - 1) / time.Millisecond)
		if waitMs == 0 {
			waitMs = 1
		}
	}
	w, _, _ := procWaitForSingleObj.Call(uintptr(p.readEv), uintptr(waitMs))
	if w == waitObject0 {
		r, _, e = procGetOverlappedRes.Call(uintptr(p.h), uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&n)), 1)
		if r == 0 {
			if p.closed.Load() {
				return 0, errors.New("port closed")
			}
			p.noteCommError()
			if e != syscall.Errno(0) {
				return 0, e
			}
			return 0, errors.New("read failed")
		}
		return int(n), nil
	}
	// 超时或等待失败：取消挂起操作并回收 OVERLAPPED，避免缓冲区在返回后仍被驱动写入。
	procCancelIoEx.Call(uintptr(p.h), uintptr(unsafe.Pointer(&ov)))
	r, _, _ = procGetOverlappedRes.Call(uintptr(p.h), uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&n)), 1)
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	if r != 0 && n > 0 {
		return int(n), nil
	}
	if w == ^uintptr(0) {
		return 0, errors.New("wait read failed")
	}
	return 0, nil
}

// noteCommError 仅在读写失败路径调用 ClearCommError，把驱动错误位累加到内存计数
// （查询类接口 /channel/stats 绝不调用 ClearCommError，见 TC-STAT-004）。
func (p *serialPort) noteCommError() {
	var flags uint32
	var st comstat
	if r, _, _ := procClearCommError.Call(uintptr(p.h), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&st))); r == 0 {
		return
	}
	if flags == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if flags&ceFrame != 0 {
		p.errCounters.Frame++
	}
	if flags&ceRxParity != 0 {
		p.errCounters.Parity++
	}
	if flags&ceOverrun != 0 {
		p.errCounters.Overrun++
	}
	if flags&ceBreak != 0 {
		p.errCounters.Break++
	}
	if flags&ceRxOver != 0 {
		p.errCounters.BufferOverrun++
	}
}

func (p *serialPort) Write(buf []byte, timeout time.Duration) (int, error) {
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	if len(buf) == 0 {
		return 0, nil
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if p.closed.Load() {
		return 0, errors.New("port closed")
	}
	procResetEvent.Call(uintptr(p.writeEv))
	ov := overlapped{HEvent: uintptr(p.writeEv)}
	var n uint32
	r, _, e := procWriteFile.Call(uintptr(p.h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&ov)))
	if r != 0 {
		return int(n), nil
	}
	if e != errorIOPending {
		p.noteCommError()
		if p.closed.Load() {
			return 0, errors.New("port closed")
		}
		if e != syscall.Errno(0) {
			return 0, e
		}
		return 0, errors.New("write failed")
	}
	waitMs := 5000
	if timeout > 0 {
		ms := int((timeout + time.Millisecond - 1) / time.Millisecond)
		if ms > 0 {
			waitMs = ms
		}
	}
	w, _, _ := procWaitForSingleObj.Call(uintptr(p.writeEv), uintptr(waitMs))
	if w != waitObject0 {
		procCancelIoEx.Call(uintptr(p.h), uintptr(unsafe.Pointer(&ov)))
		_, _, _ = procGetOverlappedRes.Call(uintptr(p.h), uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&n)), 1)
		if p.closed.Load() {
			return int(n), errors.New("port closed")
		}
		if w == ^uintptr(0) {
			return int(n), errors.New("wait write failed")
		}
		return int(n), errors.New("write timeout")
	}
	r, _, e = procGetOverlappedRes.Call(uintptr(p.h), uintptr(unsafe.Pointer(&ov)), uintptr(unsafe.Pointer(&n)), 1)
	if r == 0 {
		p.noteCommError()
		if p.closed.Load() {
			return 0, errors.New("port closed")
		}
		if e != syscall.Errno(0) {
			return int(n), e
		}
		return int(n), errors.New("write failed")
	}
	return int(n), nil
}

func (p *serialPort) escape(code uintptr) error {
	if p.closed.Load() {
		return errors.New("port closed")
	}
	r, _, e := procEscapeCommFunction.Call(uintptr(p.h), code)
	if r == 0 {
		if e != syscall.Errno(0) {
			return e
		}
		return errors.New("EscapeCommFunction failed")
	}
	return nil
}

func (p *serialPort) SetLine(dtr, rts *bool) error {
	if dtr != nil {
		code := uintptr(escClrDTR)
		if *dtr {
			code = escSetDTR
		}
		if err := p.escape(code); err != nil {
			return err
		}
	}
	if rts != nil {
		code := uintptr(escClrRTS)
		if *rts {
			code = escSetRTS
		}
		if err := p.escape(code); err != nil {
			return err
		}
	}
	return nil
}

func (p *serialPort) SendBreak() error {
	if err := p.escape(escSetBREAK); err != nil {
		return err
	}
	time.Sleep(breakHoldMs * time.Millisecond)
	return p.escape(escClrBREAK)
}

func (p *serialPort) ModemLines() (common.ModemLines, error) {
	if p.closed.Load() {
		return common.ModemLines{}, errors.New("port closed")
	}
	var bits uint32
	r, _, e := procGetCommModemStatus.Call(uintptr(p.h), uintptr(unsafe.Pointer(&bits)))
	if r == 0 {
		if e != syscall.Errno(0) {
			return common.ModemLines{}, e
		}
		return common.ModemLines{}, errors.New("GetCommModemStatus failed")
	}
	return common.ModemLines{
		CTS: bits&msCTSOn != 0,
		DSR: bits&msDSROn != 0,
		DCD: bits&msRLSDOn != 0,
		RI:  bits&msRingOn != 0,
	}, nil
}

func (p *serialPort) ErrorCounters() (common.SerialErrors, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.errCounters, true
}

func (p *serialPort) Close() error {
	if p.closed.Swap(true) {
		return nil
	}
	procCancelIoEx.Call(uintptr(p.h), 0)
	_ = syscall.CloseHandle(p.h)
	if p.readEv != 0 {
		_ = syscall.CloseHandle(p.readEv)
	}
	if p.writeEv != 0 {
		_ = syscall.CloseHandle(p.writeEv)
	}
	return nil
}

// devicePath 将常见 Windows 串口路径写法归一化为 CreateFileW 可打开的 \\.\ 路径。
// 兼容手工配置 COM3、API 返回的 \Device\COM3、QueryDosDevice 的 \Device\... 以及已带前缀的路径。
func devicePath(path string) string {
	p := strings.TrimSpace(path)
	if p == "" {
		return p
	}
	for _, prefix := range []string{`\\.\Device\`, `\Device\`, `\??\`} {
		if rest, ok := strings.CutPrefix(p, prefix); ok {
			return `\\.\` + rest
		}
	}
	if strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\`) {
		return p
	}
	return `\\.\` + p
}

func buildDCB(params common.SerialParams) (*dcb, error) {
	if params.BaudRate < 50 || params.BaudRate > 10000000 {
		return nil, fmt.Errorf("baudrate out of range: %d", params.BaudRate)
	}
	if params.DataBits < 5 || params.DataBits > 8 {
		return nil, fmt.Errorf("databits out of range: %d", params.DataBits)
	}
	d := &dcb{DCBlength: uint32(unsafe.Sizeof(dcb{})), BaudRate: uint32(params.BaudRate), ByteSize: uint8(params.DataBits)}
	d.Flags = fBinary
	switch params.Parity {
	case "", common.ParityNone:
		d.Parity = 0
	case common.ParityOdd:
		d.Parity = 1
		d.Flags |= fParity
	case common.ParityEven:
		d.Parity = 2
		d.Flags |= fParity
	case common.ParityMark:
		d.Parity = 3
		d.Flags |= fParity
	case common.ParitySpace:
		d.Parity = 4
		d.Flags |= fParity
	default:
		return nil, fmt.Errorf("invalid parity: %q", params.Parity)
	}
	switch params.StopBits {
	case "", common.Stop1:
		d.StopBits = 0
	case common.Stop1_5:
		if params.DataBits != 5 {
			return nil, errors.New("stopbits 1.5 requires databits 5")
		}
		d.StopBits = 1
	case common.Stop2:
		d.StopBits = 2
	default:
		return nil, fmt.Errorf("invalid stopbits: %q", params.StopBits)
	}
	d.Flags &^= fDtrControlMask | fRtsControlMask
	d.Flags |= dtrControlEnable | rtsControlEnable
	switch params.FlowControl {
	case "", common.FlowNone:
	case common.FlowRTSCTS:
		d.Flags |= fOutxCtsFlow | rtsControlHandshake
	case common.FlowXONXOFF:
		d.Flags |= fOutX | fInX
	default:
		return nil, fmt.Errorf("invalid flowcontrol: %q", params.FlowControl)
	}
	return d, nil
}

// Open 打开 Windows 串口（原始模式、关闭流控/按参数配置、初始 DTR/RTS）。
func (p *windowsProvider) Open(params common.SerialParams) (common.SerialPort, error) {
	if strings.TrimSpace(params.Path) == "" {
		return nil, errors.New("serial device path is empty")
	}
	d, err := buildDCB(params)
	if err != nil {
		return nil, err
	}
	name, err := syscall.UTF16PtrFromString(devicePath(params.Path))
	if err != nil {
		return nil, err
	}
	h, _, e := procCreateFileW.Call(uintptr(unsafe.Pointer(name)),
		genericRead|genericWrite, 0, 0, openExisting, fileAttrNormal|fileFlagOverlapped, 0)
	if h == invalidHandle {
		if e != syscall.Errno(0) {
			return nil, fmt.Errorf("open %s failed: %w", params.Path, e)
		}
		return nil, fmt.Errorf("open %s failed", params.Path)
	}
	port := &serialPort{h: syscall.Handle(h)}
	fail := func(step string, err error) (common.SerialPort, error) {
		_ = port.Close()
		if err == nil {
			err = errors.New("win32 call failed")
		}
		return nil, fmt.Errorf("%s: %w", step, err)
	}
	readEv, _, ce := procCreateEventW.Call(0, 1, 0, 0)
	if readEv == 0 {
		return fail("CreateEventW(read)", ce)
	}
	port.readEv = syscall.Handle(readEv)
	writeEv, _, ce := procCreateEventW.Call(0, 1, 0, 0)
	if writeEv == 0 {
		return fail("CreateEventW(write)", ce)
	}
	port.writeEv = syscall.Handle(writeEv)
	var cur dcb
	cur.DCBlength = uint32(unsafe.Sizeof(cur))
	if r, _, ce := procGetCommState.Call(h, uintptr(unsafe.Pointer(&cur))); r == 0 {
		return fail("GetCommState", ce)
	}
	// 保留驱动已有的 XonChar/XoffChar 等字符字段，只覆盖速率/帧格式/流控/标志。
	cur.BaudRate = d.BaudRate
	cur.ByteSize = d.ByteSize
	cur.Parity = d.Parity
	cur.StopBits = d.StopBits
	cur.Flags = d.Flags
	if r, _, ce := procSetCommState.Call(h, uintptr(unsafe.Pointer(&cur))); r == 0 {
		return fail("SetCommState", ce)
	}
	tmo := commTimeouts{
		ReadIntervalTimeout:         maxDword,
		ReadTotalTimeoutMultiplier:  0,
		ReadTotalTimeoutConstant:    readTimeoutFallbackMs,
		WriteTotalTimeoutMultiplier: 0,
		WriteTotalTimeoutConstant:   5000,
	}
	if r, _, ce := procSetCommTimeouts.Call(h, uintptr(unsafe.Pointer(&tmo))); r == 0 {
		return fail("SetCommTimeouts", ce)
	}
	dtr, rts := params.DTR, params.RTS
	if err := port.SetLine(&dtr, &rts); err != nil {
		return fail("SetLine", err)
	}
	return port, nil
}

// EnumPorts 逐个探测 COM1..COM256：存在则输出 {device:"COMn", path:"\Device\COMn"}。
func (p *windowsProvider) EnumPorts() []common.PortInfo {
	out := make([]common.PortInfo, 0, 8)
	buf := make([]uint16, 512)
	for i := 1; i <= 256; i++ {
		name := fmt.Sprintf("COM%d", i)
		ptr, err := syscall.UTF16PtrFromString(name)
		if err != nil {
			continue
		}
		r, _, _ := procQueryDosDeviceW.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if r == 0 {
			continue
		}
		out = append(out, common.PortInfo{Device: name, Path: `\Device\` + name})
	}
	return out
}

// ProbePorts 探测 Windows 串口占用状态（供 GET /serial/ports?status=1）。
// 用 dwDesiredAccess=0、dwShareMode=0 的 CreateFileW 仅打开设备对象后立刻关闭：
// 不读 DCB、不改波特率/帧格式、不拉 DTR/RTS；已占用端口会返回共享冲突/拒绝访问（5、32、170），
// 不存在或暂时不可访问返回 unknown，避免把系统错误误报成空闲。
func (p *windowsProvider) ProbePorts(devices []string) map[string]string {
	out := make(map[string]string, len(devices))
	for _, dev := range devices {
		dev = strings.TrimSpace(dev)
		if dev == "" {
			continue
		}
		name, err := syscall.UTF16PtrFromString(devicePath(dev))
		if err != nil {
			out[dev] = common.PortStateUnknown
			continue
		}
		h, _, e := procCreateFileW.Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, openExisting, 0, 0)
		if h == invalidHandle {
			switch e {
			case syscall.Errno(5), syscall.Errno(32), syscall.Errno(170):
				out[dev] = common.PortStateBusy
			default:
				out[dev] = common.PortStateUnknown
			}
			continue
		}
		_ = syscall.CloseHandle(syscall.Handle(h))
		out[dev] = common.PortStateFree
	}
	return out
}
