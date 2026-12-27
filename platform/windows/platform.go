//go:build windows

// Package windows 是 Windows 平台适配实现（设计文档 §5）。
package windows

import "ssh-bridge-v5/platform/common"

// Defaults 返回 Windows 平台默认值。
func Defaults() common.Defaults {
	return common.Defaults{OS: "windows", SerialDeviceDefault: "COM5"}
}

// windowsProvider 是 common.SerialProvider 的 Windows 实现。
type windowsProvider struct{}

// Provider 返回 Windows 串口平台实现（由 cmd 主程序注入核心包）。
func Provider() common.SerialProvider { return &windowsProvider{} }
