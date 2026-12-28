package stats

import "ssh-bridge-v5/core/bridge"

// Snapshot 返回通道诊断只读快照（设计文档 Appendix E.11）。
// 只读取内存计数与平台只读状态，不取锁、不写日志环、不复位 OS 错误标志。
func Snapshot(ch *bridge.SerialChannel) map[string]any {
	if ch == nil {
		return map[string]any{}
	}
	return ch.Stats()
}
