//go:build linux

// Package linux 是 Linux 平台适配实现（设计文档 §5）。
package linux

import "ssh-bridge-v5/platform/common"

// Defaults 返回 Linux 平台默认值。
func Defaults() common.Defaults {
	return common.Defaults{OS: "linux", SerialDeviceDefault: "/dev/ttyUSB0"}
}

// linuxProvider 是 common.SerialProvider 的 Linux 实现。
type linuxProvider struct{}

// Provider 返回 Linux 串口平台实现（由 cmd 主程序注入核心包）。
func Provider() common.SerialProvider { return &linuxProvider{} }
