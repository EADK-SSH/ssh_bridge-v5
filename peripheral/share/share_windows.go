//go:build windows

package share

// badPlatformSegment 在 Windows 平台启用 Win32 保留设备名/ADS/尾点等路径绕过校验。
func badPlatformSegment(seg string) bool { return windowsBadSegment(seg) }
