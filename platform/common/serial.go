package common

import (
	"errors"
	"time"
)

// 串口校验位枚举（与配置 schema 一致）。
const (
	ParityNone  = "none"
	ParityOdd   = "odd"
	ParityEven  = "even"
	ParityMark  = "mark"
	ParitySpace = "space"
)

// 流控枚举。
const (
	FlowNone    = "none"
	FlowRTSCTS  = "rtscts"
	FlowXONXOFF = "xonxoff"
)

// 停止位枚举（字符串形式，与配置 schema 一致）。
const (
	Stop1   = "1"
	Stop1_5 = "1.5"
	Stop2   = "2"
)

// ErrUnsupported 平台/驱动/适配器不支持所请求的串口能力。
var ErrUnsupported = errors.New("serial operation not supported")

// SerialParams 是打开或重配串口所需的全部参数（设计文档 §5.3）。
type SerialParams struct {
	// Path 为设备路径：Windows 传 "COM7"（由平台实现自动加 \\.\ 前缀）或完整设备路径；
	// Linux 传 "/dev/ttyUSB0"。
	Path string
	// BaudRate 波特率（50–10,000,000；非标波特率 Linux 走 termios2，Windows 仅支持驱动接受的速率）。
	BaudRate int
	// DataBits 数据位 5–8。
	DataBits int
	// Parity 取 ParityNone/ParityOdd/ParityEven/ParityMark/ParitySpace。
	Parity string
	// StopBits 取 Stop1/Stop1_5/Stop2；1.5 仅允许与 5 数据位组合。
	StopBits string
	// FlowControl 取 FlowNone/FlowRTSCTS/FlowXONXOFF。
	FlowControl string
	// DTR / RTS 为打开后的初始输出线状态（§9.4.2 默认 true/true）。
	DTR bool
	RTS bool
}

// 串口占用探测状态（GET /serial/ports?status=1 的 state 字段）。
const (
	PortStateFree    = "free"
	PortStateBusy    = "busy"
	PortStateUnknown = "unknown"
)

// PortInfo 是 /serial/ports 的枚举项（设计文档 §4.4.4）。
//
// 默认枚举仅输出 device/path；带 ?status=1 时追加 state（free/busy/unknown），
// 若占用者是当前实例的串口通道，再追加 channel（通道名）。State/Channel 用 omitempty
// 保持默认 /serial/ports 的 {device, path} 兼容契约不变。
type PortInfo struct {
	Device  string `json:"device"`
	Path    string `json:"path"`
	State   string `json:"state,omitempty"`
	Channel string `json:"channel,omitempty"`
}

// ModemLines 是调制解调器输入线状态（只读快照）。
type ModemLines struct {
	CTS bool `json:"cts"`
	DSR bool `json:"dsr"`
	DCD bool `json:"dcd"`
	RI  bool `json:"ri"`
}

// SerialErrors 是驱动级串口错误计数（只读快照；Windows 为打开后累计，Linux 为相对打开基线的差值）。
type SerialErrors struct {
	Frame         uint64 `json:"frame"`
	Parity        uint64 `json:"parity"`
	Overrun       uint64 `json:"overrun"`
	Break         uint64 `json:"break"`
	BufferOverrun uint64 `json:"buffer_overrun"`
}

// SerialPort 是平台串口句柄契约（一个已打开的串口）。
//
// 并发约定：
//   - Read 只由通道的 RX 执行体调用；Write 只由通道的 TX 执行体调用；
//   - Close 可由控制面并发调用以打断阻塞中的 Read/Write；
//   - SetLine/SendBreak/ModemLines/ErrorCounters 由控制面串行调用（与 Close 互斥）。
type SerialPort interface {
	// Read 最多读取 len(p) 字节。超时且无数据返回 (0, nil)；有数据时返回 (n>0, nil)；
	// 设备断开/句柄关闭等致命错误返回非 nil error（可同时带 n>0）。
	Read(p []byte, timeout time.Duration) (int, error)
	// Write 写出 p 的全部字节；超时或失败返回已写字节数与错误。
	Write(p []byte, timeout time.Duration) (int, error)
	// SetLine 控制 DTR/RTS 输出线；nil 表示该项保持不变。
	SetLine(dtr, rts *bool) error
	// SendBreak 发送 BREAK：Windows 固定置位约 200ms 后释放；Linux tcsendbreak(fd, 0)。
	SendBreak() error
	// ModemLines 读取输入线状态（只读，无副作用）。
	ModemLines() (ModemLines, error)
	// ErrorCounters 读取驱动错误计数（只读，不重置驱动计数）。ok=false 表示平台不支持。
	ErrorCounters() (SerialErrors, bool)
	// Close 关闭句柄（幂等）。
	Close() error
}

// SerialProvider 是平台串口实现的注入接口（由 cmd 主程序按平台注入，核心包不出现平台分支）。
type SerialProvider interface {
	// Open 按参数打开串口（原始模式始终启用）。
	Open(p SerialParams) (SerialPort, error)
	// EnumPorts 枚举本机存在的串口。
	EnumPorts() []PortInfo
}

// SerialPortProbeProvider 是平台可选能力：探测枚举出的串口当前是否被占用。
// ProbePorts 接收 EnumPorts 返回的 device 值列表，返回 device → free/busy/unknown；
// 探测必须只读、尽量不改变串口参数与线态。平台不支持时由 Manager 标记 unknown。
type SerialPortProbeProvider interface {
	ProbePorts(devices []string) map[string]string
}
