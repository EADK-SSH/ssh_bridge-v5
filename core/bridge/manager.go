package bridge

import (
	"path/filepath"
	"sort"
	"strings"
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
//   - 新通道（boards.* 串口与 ssh.* Link 合并登记）：按该名历史世代号建环（全新为 0），启用时自动连接；
//   - 已存在且连接字段（串口设备/波特率/…/环容量，Link 目标/端口/凭据/环容量）未变：原地更新；
//   - 已存在但连接字段变化：重建通道（旧环 epoch+1、新环空、重连）；
//   - 配置中已删除：停止并关闭通道，保留该名世代计数。
func (m *Manager) ApplyConfig(snap map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	boardsRaw, _ := asMap(snap["boards"])
	sshRaw, _ := asMap(snap["ssh"])
	defRaw, _ := asMap(snap["default"])
	seen := make(map[string]bool, len(boardsRaw)+len(sshRaw))
	applyOne := func(name string, spec SerialSpec) {
		logDir := m.resolveLogDir(spec.LogDir)
		seen[name] = true
		prov := m.provider
		if spec.IsLink {
			prov = nil
		}
		if ch, exists := m.channels[name]; exists {
			old := ch.specSnapshot()
			if old.IsLink == spec.IsLink && old.connSignature() == spec.connSignature() {
				ch.applySpec(spec, logDir)
				return
			}
			oldEpoch := ch.epoch()
			ch.shutdown()
			m.channels[name] = newSerialChannel(spec, oldEpoch+1, prov, m.now, logDir)
			m.epochs[name] = oldEpoch + 1
			return
		}
		ep := uint32(0)
		if hist, seenBefore := m.epochs[name]; seenBefore {
			ep = hist + 1
		}
		m.epochs[name] = ep
		m.channels[name] = newSerialChannel(spec, ep, prov, m.now, logDir)
	}
	for _, name := range portsSorted(boardsRaw) {
		entry, ok := asMap(boardsRaw[name])
		if !ok {
			entry = map[string]any{}
		}
		applyOne(name, parseBoardSpec(name, entry, defRaw, m.osName))
	}
	for _, name := range portsSorted(sshRaw) {
		entry, ok := asMap(sshRaw[name])
		if !ok {
			entry = map[string]any{}
		}
		applyOne(name, parseLinkSpec(name, entry, defRaw))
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

// SerialChannel 按名取串口通道；不存在返回 ErrNotFound，目标是 Link 返回 ErrNotSerial。
func (m *Manager) SerialChannel(name string) (*SerialChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.channels[name]
	if !ok {
		return nil, ErrNotFound
	}
	if ch.IsLink() {
		return nil, ErrNotSerial
	}
	return ch, nil
}

// LinkChannel 按名取 SSH Link 通道；不存在或目标是串口返回 ErrNotFound。
func (m *Manager) LinkChannel(name string) (*SerialChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.channels[name]
	if !ok || !ch.IsLink() {
		return nil, ErrNotFound
	}
	return ch, nil
}

// AnyChannel 按名取任意通道（串口或 Link）；不存在返回 ErrNotFound。
func (m *Manager) AnyChannel(name string) (*SerialChannel, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ch, ok := m.channels[name]
	if !ok {
		return nil, ErrNotFound
	}
	return ch, nil
}

// RebuildLinkSpec 以新的规格重建 SSH Link 通道（凭据变化时日志环清空、世代号 +1）。
func (m *Manager) RebuildLinkSpec(name string, spec SerialSpec) error {
	if !spec.IsLink {
		return ErrBadParam
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.channels[name]
	if !ok || !old.IsLink() {
		return ErrNotFound
	}
	oldEpoch := old.epoch()
	old.shutdown()
	logDir := m.resolveLogDir(spec.LogDir)
	m.channels[name] = newSerialChannel(spec, oldEpoch+1, nil, m.now, logDir)
	m.epochs[name] = oldEpoch + 1
	return nil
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

// SerialPortsWithStatus 枚举本机串口并附加占用状态（/serial/ports?status=1）。
// 先识别当前实例已打开的串口通道（state=busy, channel=通道名），再由平台可选探测能力
// 检查其他进程占用；平台不支持或无法判断时 state=unknown，不猜测为空闲。
func (m *Manager) SerialPortsWithStatus() []common.PortInfo {
	ports := m.SerialPorts()
	if len(ports) == 0 {
		return ports
	}
	owners := m.openSerialOwners()
	prober, canProbe := m.provider.(common.SerialPortProbeProvider)
	var probes map[string]string
	if canProbe {
		devices := make([]string, 0, len(ports))
		for _, p := range ports {
			devices = append(devices, p.Device)
		}
		probes = prober.ProbePorts(devices)
	}
	for i := range ports {
		p := &ports[i]
		owner := owners[m.serialPathKey(p.Path)]
		if owner == "" {
			owner = owners[m.serialPathKey(p.Device)]
		}
		if owner != "" {
			p.State = common.PortStateBusy
			p.Channel = owner
			continue
		}
		p.Channel = ""
		if !canProbe {
			p.State = common.PortStateUnknown
			continue
		}
		st := probes[p.Device]
		if st != common.PortStateFree && st != common.PortStateBusy && st != common.PortStateUnknown {
			st = common.PortStateUnknown
		}
		p.State = st
	}
	return ports
}

// openSerialOwners 返回当前实例中已实际打开串口句柄的设备键 → 通道名。
func (m *Manager) openSerialOwners() map[string]string {
	m.mu.Lock()
	list := make([]*SerialChannel, 0, len(m.channels))
	for _, ch := range m.channels {
		list = append(list, ch)
	}
	m.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
	owners := map[string]string{}
	for _, ch := range list {
		if ch == nil {
			continue
		}
		dev, open := ch.openSerialDevice()
		if !open {
			continue
		}
		key := m.serialPathKey(dev)
		if key == "" {
			continue
		}
		if _, exists := owners[key]; !exists {
			owners[key] = ch.name
		}
	}
	return owners
}

// serialPathKey 把同一串口的不同写法归一为同一比较键：
// Windows 去掉 \\.\、\\?\、\Device\ 前缀并忽略大小写/末尾冒号；Linux 解析符号链接后清理路径。
func (m *Manager) serialPathKey(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if m.osName == "windows" || strings.ContainsAny(s, `\`) {
		l := strings.ToLower(s)
		for _, pre := range []string{`\\.\`, `\\?\`, `\device\`} {
			if strings.HasPrefix(l, pre) {
				l = strings.TrimPrefix(l, pre)
				break
			}
		}
		return strings.TrimSuffix(l, ":")
	}
	if resolved, err := filepath.EvalSymlinks(s); err == nil {
		s = resolved
	}
	return filepath.Clean(s)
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
