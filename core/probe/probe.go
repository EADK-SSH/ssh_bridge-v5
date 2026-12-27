// Package probe 实现终端/登录状态探测状态机（设计文档 §11.10，零依赖叶子包）。
// 只读日志尾部，不修改日志环，不发送任何字节。
package probe

import "strings"

const (
	StateShell        = "shell"
	StateLogin        = "login"
	StatePassword     = "password"
	StateUboot        = "uboot"
	StateUnknown      = "unknown"
	StateDisconnected = "disconnected"
	tailLimit         = 8192
)

// ValidState 判断状态名是否合法。
func ValidState(s string) bool {
	switch s {
	case StateShell, StateLogin, StatePassword, StateUboot, StateUnknown, StateDisconnected:
		return true
	}
	return false
}

// Detect 根据连接状态与最近日志尾部计算探测状态。
// 未连接返回 disconnected；已连接扫描最近 8KiB，去掉 \r 后自末尾向上按行检查，
// 最先（最靠近末尾）出现提示符的行决定状态；同一行优先级 password > login > uboot > shell。
func Detect(connected bool, tail []byte) string {
	if !connected {
		return StateDisconnected
	}
	if len(tail) > tailLimit {
		tail = tail[len(tail)-tailLimit:]
	}
	// 去掉 \r；保留换行结构，便于从末尾按行向上扫描。
	clean := strings.ReplaceAll(string(tail), "\r", "")
	lines := strings.Split(clean, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if st := classifyLine(lines[i]); st != "" {
			return st
		}
	}
	return StateUnknown
}

func classifyLine(line string) string {
	if strings.Contains(line, "Password:") || strings.Contains(line, "password:") ||
		strings.Contains(line, "密 码：") || strings.Contains(line, "密 码:") {
		return StatePassword
	}
	if strings.Contains(line, "login:") {
		return StateLogin
	}
	if strings.Contains(line, "=>") || strings.Contains(line, "U-Boot>") ||
		strings.Contains(line, "hisilicon #") || strings.Contains(line, "BootROM") ||
		strings.Contains(line, "BOOTROM") {
		return StateUboot
	}
	if strings.Contains(line, "# ") || strings.Contains(line, "$ ") ||
		strings.Contains(line, "~ #") || strings.Contains(line, "~ $") ||
		strings.Contains(line, "sh-") ||
		(strings.Contains(line, "@") && (strings.HasSuffix(line, "#") || strings.HasSuffix(line, "$"))) ||
		(strings.HasPrefix(strings.TrimSpace(line), "~") && (strings.HasSuffix(line, "#") || strings.HasSuffix(line, "$"))) {
		return StateShell
	}
	return ""
}

// ContainsTarget 判断当前状态是否在目标集合中。
func ContainsTarget(targets []string, state string) bool {
	for _, t := range targets {
		if t == state {
			return true
		}
	}
	return false
}

// NormalizeTargets 去重并保持输入顺序；空数组或任何非法值返回 false。
func NormalizeTargets(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, false
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !ValidState(s) {
			return nil, false
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}
