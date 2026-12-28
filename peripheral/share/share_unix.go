//go:build !windows

package share

// badPlatformSegment 在非 Windows 平台不做 Win32 保留名/尾点校验。
func badPlatformSegment(string) bool { return false }
