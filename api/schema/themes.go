package schema

// WebThemes 返回 Web UI 允许的 154 个主题标识（首个为默认 aurora，基线见设计文档 §8.6/§9.3）。
func WebThemes() []string {
	base := []string{
		"aurora", "ocean", "forest", "sunset", "midnight", "rose", "amber", "mint",
		"slate", "violet", "crimson", "teal", "sand", "nord", "dracula",
	}
	out := make([]string, 0, 154)
	out = append(out, base...)
	for i := len(base) + 1; i <= 154; i++ {
		out = append(out, "theme-"+threeDigits(i))
	}
	return out
}

func threeDigits(n int) string {
	s := "000" + itoaSmall(n)
	return s[len(s)-3:]
}

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// IsValidTheme 判断主题标识是否在允许集合内。
func IsValidTheme(id string) bool {
	for _, t := range WebThemes() {
		if t == id {
			return true
		}
	}
	return false
}
