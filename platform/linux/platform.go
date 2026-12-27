//go:build linux

// Package linux 是 Linux 平台适配实现（设计文档 §5）。
package linux

import "ssh-bridge-v5/platform/common"

// Defaults 返回 Linux 平台默认值。
func Defaults() common.Defaults {
	return common.Defaults{OS: "linux", SerialDeviceDefault: "/dev/ttyUSB0"}
}
