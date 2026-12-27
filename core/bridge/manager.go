package bridge

import (
	"path/filepath"
	"sort"
	"sync"
	"time"

	"ssh-bridge-v5/platform/common"
)

// Options 是通道注册表启动参数。
type Options struct {
	// Provider 平台串口实现（由 cmd 主程序按平台注入；为 nil 时通道无法打开端口，但仍可建环/入队）。
	Provider common.SerialProvider
	// OS 平台名（"windows"/"linux"，决定 serial_device 兜底默认值）。
	OS string
	// WorkDir 运行期工作目录（解析 log_dir 的基准；为空表示测试环境，不启用磁盘日志落盘）。
	WorkDir string
	// Now 时钟（测试可注入）。
	Now func() time.Time
}

// Manager 持有全部串口通道（M1 起；SSH Link 在后续里程碑加入），并负责配置热应用。
type Manager struct {
	mu       sync.Mutex
	channels map[string]*SerialChannel
	epochs   map[string]uint32 // 通道名 → 历史最大世代号（删除后不复用，§2.4）
	provider common.SerialProvider
	osName   string
	workDir  string
	now      func() time.Time
}

// NewManager 创建通道注册表。
func NewManager(opts Options) *Manager {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	provider := opts.Provider
	if provider == nil {
		provider = nopProvider{}
	}
	return &Manager{
		channels: map[string]*SerialChannel{},
		epochs:   map[string]uint32{},
		provider: provider,
		osName:   opts.OS,
		workDir:  opts.WorkDir,
		now:      now,
	}
}

// resolveLogDir 把配置的 log_dir 解析为绝对日志目录（§2.6）：
// 空视为 <work_dir>/logs；相对路径相对工作目录；绝对路径保持。WorkDir 为空（测试环境）返回空串。
func (m *Manager) resolveLogDir(raw string) string {
	if m.workDir == "" {
		return ""
	}
	wd := m.workDir
	if wd == "" {
		wd = "."
	}
	if raw == "" {
		return filepath.Join(wd, "logs")
	}
	if filepath.IsAbs(raw) {
		return filepath.Clean(raw)
	}
	return filepath.Clean(filepath.Join(wd, raw))
}

// nopProvider 在未注入平台实现时兜底（打开一律失败）。
type nopProvider struct{}

func (nopProvider) Open(p common.SerialParams) (common.SerialPort, error) {
	return nil, ErrSerialControl
}
func (nopProvider) EnumPorts() []common.PortInfo { return []common.PortInfo{} }

// ApplyConfig 按配置快照手术式热应用（设计文档 §9.6）：
//   - 新通道：按该名历史世代号建环（全新为 0），auto_open 时立即打开；
//   - 已存在且连接字段（设备/波特率/数据位/校验/停止位/流控/环容量）未变：原地更新
//     timestamp/encoding/line_ending/discoverable/dtr/rts/启用状态，不重建、不清环；
//   - 已存在但连接字段变化：重建通道（旧环 epoch+1、新环空、重连）；
//   - 配置中已删除：停止并关闭通道，保留该名世代计数。
//
// ssh.* 条目在 M1 暂不建通道（SSH Link 属后续里程碑）。
func (m *Manager) ApplyConfig(snap map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	boardsRaw, _ := asMap(snap["boards"])
	defRaw, _ := asMap(snap["default"])
	names := portsSorted(boardsRaw)
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		entry, ok := asMap(boardsRaw[name])
		if !ok {
			entry = map[string]any{}
		}
		spec := parseBoardSpec(name, entry, defRaw, m.osName)
		logDir := m.resolveLogDir(spec.LogDir)
		seen[name] = true
		if ch, exists := m.channels[name]; exists {
			old := ch.specSnapshot()
			if old.connSignature() == spec.connSignature() {
				ch.applySpec(spec, logDir)
				continue
			}
			oldEpoch := ch.epoch()
			ch.shutdown()
			m.channels[name] = newSerialChannel(spec, oldEpoch+1, m.provider, m.now, logDir)
			m.epochs[name] = oldEpoch + 1
			continue
		}
		ep := uint32(0)
		if hist, seenBefore := m.epochs[name]; seenBefore {
			// 曾删除过的同名通道重新出现：按历史世代值 +1（删除不复位世代计数）。
			ep = hist + 1
		}
		m.epochs[name] = ep
		m.channels[name] = newSerialChannel(spec, ep, m.provider, m.now, logDir)
	}
	for name, ch := range m.channels {
		if !seen[name] {
			ch.shutdown()
			delete(m.channels, name)
		}
	}
}

// Close 停止并关闭全部通道（进程退出）。
func (m *Manager) Close() {
	m.mu.Lock()
	chs := make([]*SerialChannel, 0, len(m.channels))
	for _, ch := range m.channels {
		chs = append(chs, ch)
	}
	m.channels = map[string]*SerialChannel{}
	m.mu.Unlock()
	for _, ch := range chs {
		ch.shutdown()
	}
}

// Count 返回通道数量（/health.bridge_count、/status.bridge_count）。
func (m *Manager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.channels)
}

// Names 返回通道名（按字典序）。
func (m *Manager) Names() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.channels))
	for name := range m.channels {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// SerialChannel 按名取串口通道；不存在返回 ErrNotFound。
func (m *Manager) SerialChannel(name string) (*SerialChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.channels[name]
	if !ok {
		return nil, ErrNotFound
	}
	return ch, nil
}

// Statuses 返回按名称排序的全部通道状态对象。
func (m *Manager) Statuses() []map[string]any {
	m.mu.Lock()
	chs := make(map[string]*SerialChannel, len(m.channels))
	for k, v := range m.channels {
		chs[k] = v
	}
	m.mu.Unlock()
	names := make([]string, 0, len(chs))
	for k := range chs {
		names = append(names, k)
	}
	sort.Strings(names)
	out := make([]map[string]any, 0, len(names))
	for _, n := range names {
		out = append(out, chs[n].Status())
	}
	return out
}

// SerialPorts 枚举本机串口（/serial/ports）。
func (m *Manager) SerialPorts() []common.PortInfo {
	ports := m.provider.EnumPorts()
	if ports == nil {
		return []common.PortInfo{}
	}
	return ports
}

// EpochOf 返回通道名当前世代号（诊断/测试用）；不存在返回 0。
func (m *Manager) EpochOf(name string) uint32 {
	m.mu.Lock()
	ch, ok := m.channels[name]
	m.mu.Unlock()
	if !ok {
		return 0
	}
	return ch.epoch()
}
