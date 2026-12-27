// Package bridge 实现通道核心（设计文档 §2 数据面、§4.4 接口语义）。
//
// 职责：
//   - Manager：通道注册表 + 配置手术式热应用（新增/原地更新/重建/删除）+ 世代号历史；
//   - SerialChannel：串口通道的 RX/TX 线程、重连退避、日志环与时间戳烘焙、控制面；
//   - 命令编码规则（行尾追加、/command raw 单控制字符归一）。
//
// 约束：共享核心不得出现平台条件分支——串口平台能力全部经 platform/common.SerialProvider 注入。
package bridge

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// 通道类型常量。
const (
	TypeSerial = "serial"
	TypeSSH    = "ssh"

	ChannelBoard = "board"
	ChannelLink  = "link"

	// 串口默认值（与 api/schema 默认一致；仅在配置缺省时兜底）。
	defaultBaudrate      = 115200
	defaultBufferSize    = 1048576
	defaultSerialWin     = "COM5"
	defaultSerialLinux   = "/dev/ttyUSB0"
	defaultEncoding      = "utf-8"
	defaultLineEnding    = "lf"
	defaultWidth         = 80
	defaultHeight        = 24
	breakQueueCapacity   = 65536
	maxReconnectBackoff  = 2000 // ms
	initialReconnectWait = 100  // ms
)

// 语义错误（HTTP 层据此映射状态码与错误文案）。
var (
	// ErrNotFound 通道不存在（404 channel not found）。
	ErrNotFound = errors.New("channel not found")
	// ErrNotSerial 目标不是串口通道（400 serial channel required）。
	ErrNotSerial = errors.New("serial channel required")
	// ErrNotRunning 通道被禁用或未运行（503 bridge is not running）。
	ErrNotRunning = errors.New("bridge is not running")
	// ErrQueueFull 发送队列已满（503 send queue full）。
	ErrQueueFull = errors.New("send queue full")
	// ErrSerialControl 串口控制失败（503 serial control failed）。
	ErrSerialControl = errors.New("serial control failed")
	// ErrBadParam 参数非法（400，附带具体文案）。
	ErrBadParam = errors.New("bad parameter")
)

// SerialSpec 是串口通道的解析后配置（缺省已按 default 段与内置默认补齐）。
type SerialSpec struct {
	Name         string
	Enabled      bool
	Discoverable bool
	Device       string
	BaudRate     int
	DataBits     int
	Parity       string
	StopBits     string
	FlowControl  string
	DTR          bool
	RTS          bool
	LineEnding   string
	Encoding     string
	AutoOpen     bool
	Timestamp    bool
	BufferSize   int
	LogEnabled   bool
	LogDir       string
}

// connSignature 返回"连接相关字段"签名：变化时需重建通道（新环、epoch+1、重连）。
// timestamp/encoding/line_ending/discoverable/dtr/rts/log_* 属原地更新项，不进签名。
func (s SerialSpec) connSignature() string {
	return fmt.Sprintf("%s|%d|%d|%s|%s|%s|%d", s.Device, s.BaudRate, s.DataBits, s.Parity, s.StopBits, s.FlowControl, s.BufferSize)
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func pickStr(entry, def map[string]any, key, fallback string) string {
	if v, ok := entry[key].(string); ok && v != "" {
		return v
	}
	if v, ok := def[key].(string); ok && v != "" {
		return v
	}
	return fallback
}

func pickBool(entry, def map[string]any, key string, fallback bool) bool {
	if v, ok := entry[key].(bool); ok {
		return v
	}
	if v, ok := def[key].(bool); ok {
		return v
	}
	return fallback
}

func pickInt(entry, def map[string]any, key string, fallback int) int {
	for _, m := range []map[string]any{entry, def} {
		switch v := m[key].(type) {
		case float64:
			return int(v)
		case int:
			return v
		case int64:
			return int(v)
		}
	}
	return fallback
}

// parseBoardSpec 把 boards.<名> 条目与 default 段解析为 SerialSpec（未做范围校验——校验在 schema 层）。
func parseBoardSpec(name string, entry, def map[string]any, osName string) SerialSpec {
	defDev := defaultSerialWin
	if osName == "linux" {
		defDev = defaultSerialLinux
	}
	bs := pickInt(entry, def, "buffer_size", defaultBufferSize)
	if bs < 65536 {
		bs = 65536
	}
	// 向上取 2 的幂（schema 已归一；这里防御性再取整）。
	p := 1
	for p < bs && p < (1<<30) {
		p <<= 1
	}
	bs = p
	return SerialSpec{
		Name:         name,
		Enabled:      pickBool(entry, def, "enable", true),
		Discoverable: pickBool(entry, def, "discoverable", true),
		Device:       pickStr(entry, def, "serial_device", defDev),
		BaudRate:     pickInt(entry, def, "baudrate", defaultBaudrate),
		DataBits:     pickInt(entry, def, "databits", 8),
		Parity:       pickStr(entry, def, "parity", "none"),
		StopBits:     pickStr(entry, def, "stopbits", "1"),
		FlowControl:  pickStr(entry, def, "flowcontrol", "none"),
		DTR:          pickBool(entry, def, "dtr", true),
		RTS:          pickBool(entry, def, "rts", true),
		LineEnding:   pickStr(entry, def, "line_ending", defaultLineEnding),
		Encoding:     pickStr(entry, def, "encoding", defaultEncoding),
		AutoOpen:     pickBool(entry, def, "auto_open", true),
		Timestamp:    pickBool(entry, def, "timestamp", false),
		BufferSize:   bs,
		LogEnabled:   pickBool(entry, def, "log_enabled", true),
		LogDir:       pickStr(entry, def, "log_dir", "logs"),
	}
}

// LineEndingBytes 把 line_ending 枚举映射为实际追加字节（§4.4.3）：
// cr→\r，crlf→\r\n，其余（lf/未知）→\n。
func LineEndingBytes(lineEnding string) []byte {
	switch lineEnding {
	case "cr":
		return []byte("\r")
	case "crlf":
		return []byte("\r\n")
	default:
		return []byte("\n")
	}
}

// AppendLineEnding 按通道行尾规则为文本命令追加行尾；已带对应行尾时不重复追加。
func AppendLineEnding(text, lineEnding string) []byte {
	le := LineEndingBytes(lineEnding)
	if len(text) >= len(le) && strings.HasSuffix(text, string(le)) {
		return []byte(text)
	}
	out := make([]byte, 0, len(text)+len(le))
	out = append(out, text...)
	out = append(out, le...)
	return out
}

// RawCommandBytes 实现 /command raw:true 规则（§4.4.3）：
// 不追加行尾、不解析按键 token；整串为单个控制字符 \n/\r/\t/\x03 或其字面转义文本
// （"\n"、"\\n" 等）时归一为对应 1 字节；其余按 UTF-8 原样写出。
func RawCommandBytes(text string) []byte {
	switch text {
	case "\n", "\\n":
		return []byte{'\n'}
	case "\r", "\\r":
		return []byte{'\r'}
	case "\t", "\\t":
		return []byte{'\t'}
	case "\x03", "\\x03":
		return []byte{0x03}
	}
	return []byte(text)
}

// portsSorted 返回 boards 字典中按名称排序的键。
func portsSorted(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
