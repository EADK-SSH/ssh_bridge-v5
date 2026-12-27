//go:build linux

package main

import (
	"ssh-bridge-v5/platform/common"
	"ssh-bridge-v5/platform/linux"
)

// platformDefaults 返回当前构建平台的默认值（构建标签选择实现）。
func platformDefaults() common.Defaults { return linux.Defaults() }
