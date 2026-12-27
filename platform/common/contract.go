// Package common 声明平台契约与平台差异数据（设计文档 §3.7 / 附录 E.15）。
//
// 共享核心（core/、service/、api/）只能依赖 platform/common 提供的契约，
// 不得出现 runtime.GOOS 分支；具体实现位于 platform/{windows,linux}，
// 由 cmd 入口按构建标签选择。
package common

// Defaults 平台相关的默认值（参与配置 schema 默认值与 /config/schema 导出）。
type Defaults struct {
	// OS 平台标识："windows" / "linux"。
	OS string
	// SerialDeviceDefault 新建串口通道默认设备路径（Windows COM5；Linux /dev/ttyUSB0）。
	SerialDeviceDefault string
}
