package logbuf

import "time"

// TimeStampWidth 时间戳前缀固定 13 个 ASCII 字符：`[HH:MM:SS.d] `。
const TimeStampWidth = 13

// Baker 是时间戳烘焙状态机（设计文档 §2.5）：
//   - 只在一逻辑行行首（处于行首状态时遇到的第一个非 \r/\n 字节之前，含 ESC 等控制序列起始字节）插入前缀；
//   - 行中绝不插入；\r 与 \n 原样输出并回到行首，连续 CRLF 不会插入空时间戳；
//   - 状态跨块保存，分块读取不导致行中重复插戳或漏戳；
//   - 开关只影响之后的字节，动态切换后从下一个行首开始生效。
//
// 非并发安全：每个通道只由自己的 RX 执行体调用。
type Baker struct {
	enabled     bool
	atLineStart bool
	now         func() time.Time
}

// NewBaker 创建时间戳烘焙器。now 为 nil 时使用 time.Now。
func NewBaker(now func() time.Time) *Baker {
	if now == nil {
		now = time.Now
	}
	return &Baker{atLineStart: true, now: now}
}

// SetEnabled 动态开关时间戳（只影响之后的字节）。
func (b *Baker) SetEnabled(on bool) { b.enabled = on }

// Enabled 返回当前开关值。
func (b *Baker) Enabled() bool { return b.enabled }

// AtLineStart 返回是否处于行首状态（供状态查询与测试）。
func (b *Baker) AtLineStart() bool { return b.atLineStart }

// Bake 对输入字节流做时间戳烘焙，返回新切片（不修改入参）。
// 未开启时间戳时原样复制。
func (b *Baker) Bake(p []byte) []byte {
	out := make([]byte, 0, len(p)+TimeStampWidth)
	for _, c := range p {
		if c == '\n' || c == '\r' {
			out = append(out, c)
			b.atLineStart = true
			continue
		}
		if b.atLineStart {
			if b.enabled {
				var ts [TimeStampWidth]byte
				formatPrefix(ts[:], b.now())
				out = append(out, ts[:]...)
			}
			b.atLineStart = false
		}
		out = append(out, c)
	}
	return out
}

// formatPrefix 写出 `[HH:MM:SS.d] `（本地时间，十分之一秒取 0–9）。
func formatPrefix(dst []byte, t time.Time) {
	tenth := t.Nanosecond() / int(time.Second/10)
	if tenth > 9 {
		tenth = 9
	}
	dst[0] = '['
	put2 := func(i, v int) {
		dst[i] = byte('0' + v/10)
		dst[i+1] = byte('0' + v%10)
	}
	put2(1, t.Hour())
	dst[3] = ':'
	put2(4, t.Minute())
	dst[6] = ':'
	put2(7, t.Second())
	dst[9] = '.'
	dst[10] = byte('0' + tenth)
	dst[11] = ']'
	dst[12] = ' '
}
