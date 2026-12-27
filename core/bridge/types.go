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

// SerialSpec 是通道配置的解析后规格：串口与 SSH Link 共用（IsLink 区分）。
type SerialSpec struct {
	Name         string
	IsLink       bool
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

	// SSH Link 字段（IsLink=true 时有效）。
	TargetHost     string
	TargetPort     int
	TargetUser     string
	TargetPassword string
	Term           string
	Width          int
	Height         int
	ConnectTimeout float64
	Keepalive      int
}

// connSignature 返回"连接相关字段"签名：变化时需重建通道（新环、epoch+1、重连）。
// timestamp/encoding/discoverable/term/width/height/connect_timeout/keepalive/log_* 属原地更新项。
func (s SerialSpec) connSignature() string {
	if s.IsLink {
		return fmt.Sprintf("ssh|%s|%d|%s|%s|%d", s.TargetHost, s.TargetPort, s.TargetUser, s.TargetPassword, s.BufferSize)
	}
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

// pickFloat 解析浮点字段（JSON 数字 float64/int 或显式 int64）。
func pickFloat(entry, def map[string]any, key string, fallback float64) float64 {
	for _, m := range []map[string]any{entry, def} {
		switch v := m[key].(type) {
		case float64:
			return v
		case int:
			return float64(v)
		case int64:
			return float64(v)
		}
	}
	return fallback
}

func pickFirstStr(entry map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, ok := entry[k].(string); ok && strings.TrimSpace(v) != "" {
			return v, true
		}
	}
	return "", false
}

func pickFirstInt(entry map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		if v, ok := entry[k].(float64); ok && v != 0 {
			return int(v), true
		}
		if v, ok := entry[k].(int); ok && v != 0 {
			return v, true
		}
	}
	return 0, false
}

// parseLinkSpec 把 ssh.<名> 条目与 default 段解析为 Link 通道规格（范围校验在 schema 层）。
func parseLinkSpec(name string, entry, def map[string]any) SerialSpec {
	bs := pickInt(entry, def, "buffer_size", defaultBufferSize)
	if bs < 65536 {
		bs = 65536
	}
	p := 1
	for p < bs && p < (1<<30) {
		p <<= 1
	}
	bs = p
	host, _ := pickFirstStr(entry, "target_host", "host")
	port, ok := pickFirstInt(entry, "target_port", "port", "remote_port", "ssh_port")
	if !ok {
		port = 22
	}
	user, _ := pickFirstStr(entry, "target_username", "username")
	if user == "" {
		user = "root"
	}
	pass := ""
	if v, ok := entry["target_password"].(string); ok {
		pass = v
	} else if v, ok := entry["password"].(string); ok {
		pass = v
	}
	term, _ := pickFirstStr(entry, "term")
	if term == "" {
		term = "xterm"
	}
	w := pickInt(entry, def, "width", defaultWidth)
	if w < 20 {
		w = 20
	}
	if w > 500 {
		w = 500
	}
	h := pickInt(entry, def, "height", defaultHeight)
	if h < 5 {
		h = 5
	}
	if h > 300 {
		h = 300
	}
	ct := pickFloat(entry, def, "connect_timeout", 15.0)
	if ct < 0.1 {
		ct = 15.0
	}
	ka := pickInt(entry, def, "keepalive", 30)
	if ka < 0 {
		ka = 0
	}
	auto := true
	if v, ok := entry["auto_open"].(bool); ok {
		auto = v
	}
	return SerialSpec{
		Name:           name,
		IsLink:         true,
		Enabled:        pickBool(entry, def, "enable", true),
		Discoverable:   pickBool(entry, def, "discoverable", true),
		Device:         host,
		LineEnding:     "lf",
		Encoding:       pickStr(entry, def, "encoding", defaultEncoding),
		AutoOpen:       auto,
		Timestamp:      pickBool(entry, def, "timestamp", false),
		BufferSize:     bs,
		LogEnabled:     pickBool(entry, def, "log_enabled", true),
		LogDir:         pickStr(entry, def, "log_dir", "logs"),
		TargetHost:     strings.TrimSpace(host),
		TargetPort:     port,
		TargetUser:     user,
		TargetPassword: pass,
		Term:           term,
		Width:          w,
		Height:         h,
		ConnectTimeout: ct,
		Keepalive:      ka,
	}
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
