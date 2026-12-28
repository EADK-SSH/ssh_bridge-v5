package bridge

import (
	"strings"
	"unicode/utf8"
)

// MaxWaitOutputBytes 是 /wait、/expect 响应中 output 文本的上限（设计文档 §4.4）。
const MaxWaitOutputBytes = 262144

// DecodeText 按通道编码把原始字节解码为可展示文本（无外部依赖，非法 UTF-8 用替换符）。
func DecodeText(data []byte, encoding string) string {
	switch strings.ToLower(encoding) {
	case "latin1":
		var b strings.Builder
		for _, c := range data {
			b.WriteRune(rune(c))
		}
		return b.String()
	case "utf-8", "utf8", "":
		return strings.ToValidUTF8(string(data), "\uFFFD")
	default:
		// gbk 需要码表；当前按 UTF-8 容错解码（不引入外部依赖）。
		return strings.ToValidUTF8(string(data), "\uFFFD")
	}
}

// TrimOutputTail 把已解码文本按 UTF-8 字节数裁剪到 ≤max，保留尾部并保持整字符。
func TrimOutputTail(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	b := []byte(s)
	start := len(b) - max
	for start < len(b) && !utf8.RuneStart(b[start]) {
		start++
	}
	return string(b[start:]), true
}
