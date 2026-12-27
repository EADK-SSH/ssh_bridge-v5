//go:build windows

package main

import (
	"ssh-bridge-v5/platform/common"
	"ssh-bridge-v5/platform/windows"
)

// platformDefaults 返回当前构建平台的默认值（构建标签选择实现）。
func platformDefaults() common.Defaults { return windows.Defaults() }

// serialProvider 返回当前构建平台的串口实现（由 main 注入核心包，核心包无平台分支）。
func serialProvider() common.SerialProvider { return windows.Provider() }
