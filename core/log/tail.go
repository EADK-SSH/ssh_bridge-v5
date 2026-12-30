package logbuf

import "bytes"

// TailBytes 返回 b 的尾部至多 n 字节（n<=0 返回空切片）。按字节截取，
// 允许落在多字节字符中间（设计文档 §4.4.2：接口不得报错/越界）。
func TailBytes(b []byte, n int) []byte {
	if n <= 0 || len(b) == 0 {
		return []byte{}
	}
	if n >= len(b) {
		out := make([]byte, len(b))
		copy(out, b)
		return out
	}
	out := make([]byte, n)
	copy(out, b[len(b)-n:])
	return out
}

// TailLines 返回 b 的尾部至多 n 行（n<=0 返回空切片）。
// 行以 '\n' 分隔：换行符本身计入其所在行；若 b 末尾没有换行符，最后一段
// 仍视为一行（完整给出）。不足 n 行时返回全部。
func TailLines(b []byte, n int) []byte {
	if n <= 0 || len(b) == 0 {
		return []byte{}
	}
	// 末尾换行符属于最后一行，先不计入分隔符；再从后向前找第 n 个换行，
	// 其后的字节即最后 n 行的起点；不足 n 行则返回全部。
	end := len(b)
	if b[end-1] == '\n' {
		end--
	}
	idx := 0
	seen := 0
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			seen++
			if seen == n {
				idx = i + 1
				break
			}
		}
	}
	out := make([]byte, len(b)-idx)
	copy(out, b[idx:])
	return out
}

// ControlStripper 是 StripControl 的跨块流式版本：状态在多次 Write 间保持，
// 即使 ANSI 转义序列被拆到不同数据块也能完整剥离（供命名日志流式写盘使用）。
type ControlStripper struct {
	state int
}

const (
	stripNormal = iota
	stripEsc
	stripCSI
	stripOSC
	stripOSCEsc
	stripCharSet
)

// Write 处理一个数据块并返回剥离控制序列后的字节（不修改入参）。
func (s *ControlStripper) Write(data []byte) []byte {
	if len(data) == 0 {
		return []byte{}
	}
	out := make([]byte, 0, len(data))
	for _, c := range data {
		switch s.state {
		case stripNormal:
			switch {
			case c == 0x1B:
				s.state = stripEsc
			case c < 0x20 && c != '\r' && c != '\n' && c != '\t':
				// 丢弃其他 C0 控制字节（BEL/NUL 等）
			default:
				out = append(out, c)
			}
		case stripEsc:
			switch c {
			case '[':
				s.state = stripCSI
			case ']':
				s.state = stripOSC
			case '(', ')', '*', '+', '#', '%':
				s.state = stripCharSet
			default:
				// 其余两字节 ESC 序列：吞掉终止字节后回到正常态
				s.state = stripNormal
			}
		case stripCharSet:
			s.state = stripNormal
		case stripCSI:
			if c >= 0x40 && c <= 0x7E {
				s.state = stripNormal
			}
		case stripOSC:
			if c == 0x07 {
				s.state = stripNormal
			} else if c == 0x1B {
				s.state = stripOSCEsc
			}
		case stripOSCEsc:
			if c == '\\' {
				s.state = stripNormal
			} else if c == 0x1B {
				s.state = stripOSCEsc
			} else {
				s.state = stripOSC
			}
		}
	}
	return out
}

// StripControl 实现 /log/download 默认输出（设计文档 §4.4.2）：
// 去掉 ANSI 转义序列（CSI/OSC/字符集/其它两字节 ESC 序列）以及除 CR(0x0D)、
// LF(0x0A)、TAB(0x09) 之外的全部 C0 控制字节；保留其他可打印字节与 UTF-8 原样。
// 不支持的控制序列只在本地缓冲内解析，绝不报错或越界。
func StripControl(data []byte) []byte {
	if len(data) == 0 {
		return []byte{}
	}
	var s ControlStripper
	return s.Write(data)
}

// TrimFinalNewline 返回去掉末尾单个 '\n'（以及其前紧邻的一个 '\r'）的切片，不修改原数组。
func TrimFinalNewline(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte("\n"))
	return bytes.TrimSuffix(b, []byte("\r"))
}
