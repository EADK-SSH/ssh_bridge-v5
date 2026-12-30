package schema

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Defaults 返回完整默认配置：全部扁平段按 schema 默认值填充，三个字典段（relays/boards/ssh）为空对象。
func Defaults(env Env) map[string]any {
	root := map[string]any{}
	for _, g := range All(env) {
		if g.Group == "boards" || g.Group == "ssh" || g.Group == "relays" {
			root[g.Group] = map[string]any{}
			continue
		}
		sec := map[string]any{}
		prefix := g.Group + "."
		for _, f := range g.Fields {
			key := strings.TrimPrefix(f.Path, prefix)
			sec[key] = cloneValue(f.Default)
		}
		root[g.Group] = sec
	}
	return root
}

func cloneValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, vv := range t {
			out[k] = cloneValue(vv)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = cloneValue(vv)
		}
		return out
	default:
		return v
	}
}

// cloneMap 深拷贝 map[string]any。
func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneValue(v)
	}
	return out
}

// mergeInto 把 src 深合并进 dst：对象递归合并，数组与标量整体替换。
func mergeInto(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok2 := dst[k].(map[string]any); ok2 {
				mergeInto(dm, sm)
				continue
			}
		}
		dst[k] = cloneValue(v)
	}
}

func hasKey(m map[string]any, section, key string) bool {
	sec, ok := asMap(m[section])
	if !ok {
		return false
	}
	_, ok = sec[key]
	return ok
}

// fillMissing 把扁平段里缺失或为 null 的字段补回 schema 默认值（未知键保持不动）。
func fillMissing(root map[string]any, env Env) {
	for _, g := range All(env) {
		if g.Group == "boards" || g.Group == "ssh" || g.Group == "relays" {
			if _, ok := root[g.Group]; !ok || root[g.Group] == nil {
				root[g.Group] = map[string]any{}
			}
			continue
		}
		sec, ok := asMap(root[g.Group])
		if !ok || sec == nil {
			sec = map[string]any{}
			root[g.Group] = sec
		}
		prefix := g.Group + "."
		for _, f := range g.Fields {
			key := strings.TrimPrefix(f.Path, prefix)
			if v, exists := sec[key]; !exists || v == nil {
				sec[key] = cloneValue(f.Default)
			}
		}
	}
}

// CompleteConfig 把任意（可能不完整的）配置对象补全为完整配置：
// 以默认值为底深合并 → 补齐缺失/null 字段 → 同步 http_port/web.port。
// 未知键与旧顶层兼容字段（powershell/telnet/relay_devices）原样保留。
func CompleteConfig(provided map[string]any, env Env) map[string]any {
	if provided == nil {
		provided = map[string]any{}
	}
	hasDefPort := hasKey(provided, "default", "http_port")
	hasWebPort := hasKey(provided, "web", "port")
	base := Defaults(env)
	mergeInto(base, provided)
	fillMissing(base, env)
	def, _ := asMap(base["default"])
	web, _ := asMap(base["web"])
	switch {
	case hasDefPort:
		web["port"] = def["http_port"]
	case hasWebPort:
		def["http_port"] = web["port"]
	default:
		web["port"] = def["http_port"]
	}
	return base
}

// SaveAtomic 原子写盘：临时文件 → 校验可解析 → 备份旧文件为 .bak → 原子替换。
// 任一步失败原文件保持不变，并清理临时文件（§9.1 / TC-CFG-011）。
func SaveAtomic(path string, root map[string]any) error {
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化配置失败: %w", err)
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return fmt.Errorf("刷盘失败: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("关闭临时配置文件失败: %w", err)
	}
	var check map[string]any
	if err := json.Unmarshal(data, &check); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("临时配置校验失败: %w", err)
	}
	// 备份上一版（仅当旧文件是合法 JSON 对象）
	if old, err := readFileRetry(path); err == nil {
		var om map[string]any
		if json.Unmarshal(old, &om) == nil {
			_ = os.WriteFile(path+".bak", old, 0o644)
		}
	}
	// 原子替换。Windows 上目标文件可能被其他进程（编辑器/杀毒/读取方）短暂持有而
	// 导致 rename 失败（共享冲突），短暂重试若干次再判定失败，避免可恢复的瞬时冲突变 500。
	var renameErr error
	for attempt := 0; attempt < 12; attempt++ {
		if renameErr = os.Rename(tmp, path); renameErr == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	os.Remove(tmp)
	return fmt.Errorf("替换配置文件失败: %w", renameErr)
}

// ApplyResult 描述一次配置写入/重载后的应用摘要。
type ApplyResult struct {
	Changed         []string // 发生变化的顶层段
	RestartRequired []string // 需要重启生效的路径
	ReloadHint      string   // 中文提示（无重启项时为空）
}

// Store 持有运行期配置（内存真源）与磁盘持久化。
type Store struct {
	mu         sync.RWMutex
	uiMu       sync.Mutex
	workDir    string // 运行期工作目录（绝对路径）
	configPath string
	env        Env
	root       map[string]any
	note       string // 启动加载诊断（回退备份/默认时非空）
}

// NewStore 打开工作目录下的 config.json 并建立配置仓；永不因配置损坏而失败：
// 非法配置回退 config.json.bak，再不行回退内置默认，并把原因记录在 Note()。
func NewStore(workDir string, env Env) (*Store, error) {
	abs, err := filepath.Abs(workDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("创建工作目录失败: %w", err)
	}
	env.WorkDir = abs
	s := &Store{workDir: abs, configPath: filepath.Join(abs, "config.json"), env: env}
	root, note := loadInitial(s.configPath, env)
	s.root = root
	s.note = note
	return s, nil
}

// readFileRetry 读取配置文件。Windows 上目标文件可能正处于另一次原子替换的瞬间，
// 外部进程/并发 goroutine 打开会短暂拿到共享冲突（Permission denied / sharing violation），
// 这里退避重试若干次（约 120ms）再判定失败，避免把可恢复的瞬时冲突暴露成 500。
func readFileRetry(path string) ([]byte, error) {
	var err error
	for attempt := 0; attempt < 12; attempt++ {
		var b []byte
		if b, err = os.ReadFile(path); err == nil {
			return b, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, err
}

func loadInitial(configPath string, env Env) (map[string]any, string) {
	raw, err := readFileRetry(configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Defaults(env), ""
		}
		return Defaults(env), fmt.Sprintf("读取 config.json 失败（%v），已使用内置默认配置", err)
	}
	root, note := parseAndValidate(raw, env)
	if note == "" {
		return root, ""
	}
	// 回退 .bak
	if bak, err := readFileRetry(configPath + ".bak"); err == nil {
		if r2, n2 := parseAndValidate(bak, env); n2 == "" {
			return r2, note + "，已回退到备份 config.json.bak"
		}
	}
	return Defaults(env), note + "，且无可用备份，已使用内置默认配置"
}

// parseAndValidate 解析一份配置 JSON：CompleteConfig → Validate → Normalize。
// 成功返回 (root, "")；失败返回 (nil, 中文原因)。
func parseAndValidate(raw []byte, env Env) (map[string]any, string) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, "config.json 不是合法的 JSON 对象"
	}
	root := CompleteConfig(m, env)
	if fe := Validate(root, env); fe != nil {
		return nil, "config.json 校验失败：" + fe.Message
	}
	Normalize(root, env)
	return root, ""
}

// Env 返回平台上下文。
func (s *Store) Env() Env { return s.env }

// WorkDir 返回运行期工作目录（绝对路径）。
func (s *Store) WorkDir() string { return s.workDir }

// ConfigPath 返回主配置文件路径。
func (s *Store) ConfigPath() string { return s.configPath }

// Note 返回启动加载诊断（空串表示配置正常加载）。
func (s *Store) Note() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.note
}

// Snapshot 返回当前配置的深拷贝。
func (s *Store) Snapshot() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMap(s.root)
}

// RawJSON 返回当前配置的格式化 JSON（供 /config/basic.raw_config）。
func (s *Store) RawJSON() string {
	data, _ := json.MarshalIndent(s.Snapshot(), "", "  ")
	return string(data)
}

// Section 返回某个顶层段的深拷贝（不存在返回空对象）。
func (s *Store) Section(name string) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m, ok := asMap(s.root[name]); ok {
		return cloneMap(m)
	}
	return map[string]any{}
}

func (s *Store) intIn(section, key string, def int) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m, ok := asMap(s.root[section]); ok {
		if n, ok2 := toInt(m[key]); ok2 {
			return int(n)
		}
	}
	return def
}

func (s *Store) boolIn(section, key string, def bool) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m, ok := asMap(s.root[section]); ok {
		if b, ok2 := m[key].(bool); ok2 {
			return b
		}
	}
	return def
}

func (s *Store) strIn(section, key, def string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m, ok := asMap(s.root[section]); ok {
		if v, ok2 := m[key].(string); ok2 {
			return v
		}
	}
	return def
}

// HTTPPort 返回配置的 HTTP 端口（default.http_port）。
func (s *Store) HTTPPort() int { return s.intIn("default", "http_port", DefaultHTTPPort) }

// AgentPauseSeconds 返回「暂停 Agent」倒计时秒数（agent.pause_seconds），越界回退默认值。
func (s *Store) AgentPauseSeconds() int {
	v := s.intIn("agent", "pause_seconds", DefaultAgentPauseSeconds)
	if v < MinAgentPauseSeconds || v > MaxAgentPauseSeconds {
		return DefaultAgentPauseSeconds
	}
	return v
}

// InboundSSH 返回共享入站 SSH 的启用状态与端口。
func (s *Store) InboundSSH() (bool, int) {
	return s.boolIn("inbound_ssh", "enable", true), s.intIn("inbound_ssh", "port", DefaultInboundSSHPort)
}

// InboundSSHAuth 按入站 SSH 认证规则返回用户名（通道名）是否存在及有效密码：
// 通道 password（SSH Link 兼容 target_password）→ default.password → 空则免密。
func (s *Store) InboundSSHAuth(username string) (string, bool) {
	if username == "" {
		return "", false
	}
	snap := s.Snapshot()
	str := func(m map[string]any, k string) string {
		if m == nil {
			return ""
		}
		v, _ := m[k].(string)
		return v
	}
	m, _ := snap["boards"].(map[string]any)
	if e, ok := m[username].(map[string]any); ok {
		pw := str(e, "password")
		if pw == "" {
			def, _ := snap["default"].(map[string]any)
			pw = str(def, "password")
		}
		return pw, true
	}
	m, _ = snap["ssh"].(map[string]any)
	if e, ok := m[username].(map[string]any); ok {
		pw := str(e, "target_password")
		if pw == "" {
			pw = str(e, "password")
		}
		if pw == "" {
			def, _ := snap["default"].(map[string]any)
			pw = str(def, "password")
		}
		return pw, true
	}
	return "", false
}

// AgentNetHostIP 返回 agent_net.host_ip（未配置为空串）。
func (s *Store) AgentNetHostIP() string { return s.strIn("agent_net", "host_ip", "") }

// AgentNetCIDR 返回 agent_net.cidr（用于对外 IP 解析顺序，见设计文档 §11.9）。
func (s *Store) AgentNetCIDR() string { return s.strIn("agent_net", "cidr", "") }

// ResolvedDirs 返回解析后的绝对工作目录与日志目录：
// work_dir 为相对路径时相对运行期工作目录解析；log_dir 为空或相对时相对解析后的工作目录。
func (s *Store) ResolvedDirs() (workDir, logDir string) {
	workCfg := s.strIn("default", "work_dir", "./")
	if workCfg == "" {
		workCfg = "./"
	}
	if filepath.IsAbs(workCfg) {
		workDir = filepath.Clean(workCfg)
	} else {
		workDir = filepath.Clean(filepath.Join(s.workDir, workCfg))
	}
	logCfg := s.strIn("default", "log_dir", "logs")
	if logCfg == "" {
		logDir = filepath.Join(workDir, "logs")
	} else if filepath.IsAbs(logCfg) {
		logDir = filepath.Clean(logCfg)
	} else {
		logDir = filepath.Clean(filepath.Join(workDir, logCfg))
	}
	return workDir, logDir
}

// diffConfig 比较新旧配置，得出变化段与需重启项。
func diffConfig(oldRoot, newRoot map[string]any) ApplyResult {
	res := ApplyResult{}
	keys := map[string]bool{}
	for k := range oldRoot {
		keys[k] = true
	}
	for k := range newRoot {
		keys[k] = true
	}
	for k := range keys {
		a, _ := json.Marshal(oldRoot[k])
		b, _ := json.Marshal(newRoot[k])
		if string(a) != string(b) {
			res.Changed = append(res.Changed, k)
		}
	}
	if intOf(oldRoot, "default", "http_port") != intOf(newRoot, "default", "http_port") {
		res.RestartRequired = append(res.RestartRequired, "default.http_port")
	}
	if intOf(oldRoot, "inbound_ssh", "port") != intOf(newRoot, "inbound_ssh", "port") {
		res.RestartRequired = append(res.RestartRequired, "inbound_ssh.port")
	}
	if len(res.RestartRequired) > 0 {
		res.ReloadHint = strings.Join(res.RestartRequired, "、") + " 修改需重启 Manager 生效"
	}
	return res
}

func intOf(root map[string]any, section, key string) int {
	if m, ok := asMap(root[section]); ok {
		if n, ok2 := toInt(m[key]); ok2 {
			return int(n)
		}
	}
	return 0
}

// ReplaceFull 全量替换配置：补全默认 → 校验 → 归一化 → 原子写盘 → 切换内存真源。
// 校验失败返回 *FieldError（不写盘）；写盘失败返回 error（内存保持不变）。
func (s *Store) ReplaceFull(provided map[string]any) (ApplyResult, *FieldError, error) {
	cand := CompleteConfig(provided, s.env)
	if fe := Validate(cand, s.env); fe != nil {
		return ApplyResult{}, fe, nil
	}
	Normalize(cand, s.env)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := SaveAtomic(s.configPath, cand); err != nil {
		return ApplyResult{}, nil, err
	}
	res := diffConfig(s.root, cand)
	s.root = cand
	s.note = ""
	return res, nil, nil
}

// UpdateBasic 按 /config/basic 语义做部分更新：只覆盖请求中出现的字段。
// 仅接受 http_port、inbound_ssh{enable,port}、alias、auto_discover_serial、auto_follow_active、
// log_dir、work_dir、board_net{cidr,host_ip}、agent_net{cidr,host_ip}；nav_open 由调用方写入 ui_settings。
func (s *Store) UpdateBasic(fields map[string]any) (ApplyResult, *FieldError, error) {
	cand := cloneMap(s.Snapshot())
	def, _ := asMap(cand["default"])
	inbound, _ := asMap(cand["inbound_ssh"])
	boardNet, _ := asMap(cand["board_net"])
	agentNet, _ := asMap(cand["agent_net"])
	web, _ := asMap(cand["web"])
	for k, v := range fields {
		switch k {
		case "http_port":
			def["http_port"] = v
		case "inbound_ssh":
			if m, ok := asMap(v); ok {
				for ik, iv := range m {
					if ik == "enable" || ik == "port" {
						inbound[ik] = iv
					}
				}
			} else if v != nil {
				return ApplyResult{}, errf("inbound_ssh", "必须为对象 {enable, port}"), nil
			}
		case "alias", "auto_discover_serial", "auto_follow_active", "log_dir", "work_dir":
			def[k] = v
		case "board_net":
			if m, ok := asMap(v); ok {
				for nk, nv := range m {
					if nk == "cidr" || nk == "host_ip" {
						boardNet[nk] = nv
					}
				}
			} else if v != nil {
				return ApplyResult{}, errf("board_net", "必须为对象 {cidr, host_ip}"), nil
			}
		case "agent_net":
			if m, ok := asMap(v); ok {
				for nk, nv := range m {
					if nk == "cidr" || nk == "host_ip" {
						agentNet[nk] = nv
					}
				}
			} else if v != nil {
				return ApplyResult{}, errf("agent_net", "必须为对象 {cidr, host_ip}"), nil
			}
		case "nav_open":
			// 界面偏好，不属于主配置，由 HTTP 层写入 ui_settings.json
		default:
			// 其它未知字段忽略（前向兼容）
		}
	}
	// http_port 与 web.port 同步
	if v, ok := def["http_port"]; ok {
		web["port"] = v
	}
	cand = CompleteConfig(cand, s.env)
	if fe := Validate(cand, s.env); fe != nil {
		return ApplyResult{}, fe, nil
	}
	Normalize(cand, s.env)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := SaveAtomic(s.configPath, cand); err != nil {
		return ApplyResult{}, nil, err
	}
	res := diffConfig(s.root, cand)
	s.root = cand
	s.note = ""
	return res, nil, nil
}

// UpdateSection 按顶层段做逐键浅合并：只覆盖 patch 中出现的键，整份配置校验通过后原子写盘。
// 用于 /tunnel/config、/link/configure 等“局部配置”入口，避免暴露整份配置。
func (s *Store) UpdateSection(section string, patch map[string]any) (ApplyResult, *FieldError, error) {
	cand := cloneMap(s.Snapshot())
	sec, ok := asMap(cand[section])
	if !ok || sec == nil {
		sec = map[string]any{}
		cand[section] = sec
	}
	for k, v := range patch {
		sec[k] = cloneValue(v)
	}
	cand = CompleteConfig(cand, s.env)
	if fe := Validate(cand, s.env); fe != nil {
		return ApplyResult{}, fe, nil
	}
	Normalize(cand, s.env)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := SaveAtomic(s.configPath, cand); err != nil {
		return ApplyResult{}, nil, err
	}
	res := diffConfig(s.root, cand)
	s.root = cand
	s.note = ""
	return res, nil, nil
}

// Reload 重新读取磁盘上的 config.json 并校验；成功则切换内存真源，失败保持旧配置。
func (s *Store) Reload() (ApplyResult, *FieldError, error) {
	raw, err := readFileRetry(s.configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ApplyResult{}, errf("config", "配置文件不存在：%s", s.configPath), nil
		}
		return ApplyResult{}, nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return ApplyResult{}, errf("config", "配置文件不是合法的 JSON 对象"), nil
	}
	cand := CompleteConfig(m, s.env)
	if fe := Validate(cand, s.env); fe != nil {
		return ApplyResult{}, fe, nil
	}
	Normalize(cand, s.env)
	s.mu.Lock()
	defer s.mu.Unlock()
	res := diffConfig(s.root, cand)
	s.root = cand
	s.note = ""
	return res, nil, nil
}

// UISettingsPath 返回界面偏好文件路径（工作目录下 ui_settings.json）。
func (s *Store) UISettingsPath() string { return filepath.Join(s.workDir, "ui_settings.json") }

// UISettings 读取界面偏好；文件不存在或损坏时返回默认值（theme=aurora, nav_open=same）。
func (s *Store) UISettings() map[string]any {
	out := map[string]any{
		"theme":                    "aurora",
		"lang":                     "zh-CN",
		"nav_open":                 "same",
		"density":                  "comfortable",
		"auto_bottom_idle_seconds": 60,
		"macros":                   []any{},
		"updated_at":               "",
	}
	raw, err := os.ReadFile(s.UISettingsPath())
	if err != nil {
		return out
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return out
	}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// UpdateUISettings 合并写入界面偏好（原子替换 + .bak，不写主配置）。
func (s *Store) UpdateUISettings(patch map[string]any, updatedAt string) error {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	cur := s.UISettings()
	for k, v := range patch {
		cur[k] = v
	}
	cur["updated_at"] = updatedAt
	return SaveAtomic(s.UISettingsPath(), cur)
}
