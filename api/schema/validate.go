package schema

import (
	"fmt"
	"math"
	"net"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// FieldError 字段级校验错误。HTTP 400 响应中 error 文本 = Message（含字段路径与中文原因），
// 另可带 field 字段给出出错路径。
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *FieldError) Error() string { return e.Message }

func errf(field, format string, args ...any) *FieldError {
	return &FieldError{Field: field, Message: field + " " + fmt.Sprintf(format, args...)}
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || n < math.MinInt64 || n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	}
	return 0, false
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// checkField 对单个字段值做类型/范围/枚举校验（schema 驱动）。
func checkField(f Field, v any) *FieldError {
	switch f.Type {
	case "int":
		n, ok := toInt(v)
		if !ok {
			return errf(f.Path, "必须为整数")
		}
		if (f.Min != nil && float64(n) < *f.Min) || (f.Max != nil && float64(n) > *f.Max) {
			return errf(f.Path, "必须在 %s–%s 之间", fmtNum(*f.Min), fmtNum(*f.Max))
		}
	case "double":
		n, ok := toFloat(v)
		if !ok {
			return errf(f.Path, "必须为数字")
		}
		if (f.Min != nil && n < *f.Min) || (f.Max != nil && n > *f.Max) {
			return errf(f.Path, "必须在 %s–%s 之间", fmtNum(*f.Min), fmtNum(*f.Max))
		}
	case "bool":
		if _, ok := v.(bool); !ok {
			return errf(f.Path, "必须为布尔值 true/false")
		}
	case "str", "path", "secret":
		if _, ok := v.(string); !ok {
			return errf(f.Path, "必须为字符串")
		}
	case "enum":
		s, ok := v.(string)
		if !ok {
			return errf(f.Path, "必须为字符串（允许：%s）", strings.Join(f.Enum, "/"))
		}
		valid := false
		for _, e := range f.Enum {
			if s == e {
				valid = true
				break
			}
		}
		if !valid {
			return errf(f.Path, "取值非法（允许：%s）", strings.Join(f.Enum, "/"))
		}
	case "json":
		// 任意 JSON 值均合法，结构由交叉校验按需约束
	}
	return nil
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func strVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

func boolVal(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

// Validate 校验整份配置（默认值已补齐的完整对象）。返回第一个字段级错误；全部合法返回 nil。
func Validate(root map[string]any, env Env) *FieldError {
	if root == nil {
		return errf("config", "必须为 JSON 对象")
	}
	groups := All(env)
	for _, g := range groups {
		switch g.Group {
		case "boards", "ssh", "relays":
			continue // 字典段单独校验
		}
		if e := validateFlat(root, g); e != nil {
			return e
		}
	}
	if e := validateCrossFlat(root, env); e != nil {
		return e
	}
	names := map[string]string{} // 通道名 -> 所属段
	if e := validateBoards(root, env, names); e != nil {
		return e
	}
	if e := validateSSH(root, env, names); e != nil {
		return e
	}
	if len(names) > MaxChannels {
		return errf("boards", "通道总数 %d 超过上限 %d（boards 与 ssh 合计）", len(names), MaxChannels)
	}
	if e := validateRelays(root, env); e != nil {
		return e
	}
	return nil
}

func validateFlat(root map[string]any, g Group) *FieldError {
	raw, exists := root[g.Group]
	if !exists || raw == nil {
		return nil
	}
	m, ok := asMap(raw)
	if !ok {
		return errf(g.Group, "必须为 JSON 对象")
	}
	prefix := g.Group + "."
	for _, f := range g.Fields {
		key := strings.TrimPrefix(f.Path, prefix)
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		if e := checkField(f, v); e != nil {
			return e
		}
	}
	return nil
}

// validateCrossFlat 校验非字典段的跨字段约束。
func validateCrossFlat(root map[string]any, env Env) *FieldError {
	def, _ := asMap(root["default"])
	web, _ := asMap(root["web"])
	tunnel, _ := asMap(root["tunnel"])
	nfs, _ := asMap(root["nfs"])
	boardNet, _ := asMap(root["board_net"])
	agentNet, _ := asMap(root["agent_net"])
	tcpf, _ := asMap(root["tcp_forward"])
	tftp, _ := asMap(root["tftp"])
	share, _ := asMap(root["share"])

	if boolVal(web, "require_token") && strings.TrimSpace(strVal(web, "token")) == "" {
		return errf("web.token", "启用 require_token 时不能为空（去首尾空白后必须非空）")
	}
	if s := strVal(nfs, "export_alias"); s != "" {
		if !strings.HasPrefix(s, "/") || strings.ContainsAny(s, " \t") || strings.Contains(s, "..") {
			return errf("nfs.export_alias", "必须以 / 开头且不含空格与 ..")
		}
	}
	for _, item := range []struct {
		field string
		key   string
		m     map[string]any
	}{
		{"nfs.root", "root", nfs}, {"tftp.root", "root", tftp}, {"share.root", "root", share},
	} {
		if item.m == nil {
			continue
		}
		raw, ok := item.m[item.key]
		if !ok {
			continue
		}
		if _, isStr := raw.(string); !isStr {
			continue // 类型错误已由 validateFlat 报告
		}
		if e := checkWithinWorkDir(item.field, strVal(item.m, item.key), env.WorkDir); e != nil {
			return e
		}
	}
	for _, pair := range []struct {
		sec, key string
		m        map[string]any
	}{
		{"board_net", "cidr", boardNet}, {"agent_net", "cidr", agentNet},
	} {
		if s := strVal(pair.m, "cidr"); s != "" {
			if e := checkCIDR(pair.sec+"."+pair.key, s); e != nil {
				return e
			}
		}
	}
	for _, pair := range []struct {
		sec, key string
		m        map[string]any
	}{
		{"board_net", "host_ip", boardNet}, {"agent_net", "host_ip", agentNet},
	} {
		if s := strVal(pair.m, "host_ip"); s != "" && net.ParseIP(s) == nil {
			return errf(pair.sec+"."+pair.key, "不是合法的 IP 地址：%s", s)
		}
	}
	// ---- tcp_forward ----
	if s := strVal(tcpf, "listen_ip"); s != "" && s != "0.0.0.0" && net.ParseIP(s) == nil {
		return errf("tcp_forward.listen_ip", "不是合法的 IP 地址：%s", s)
	}
	mainCIDR := strVal(tcpf, "board_cidr")
	if mainCIDR != "" {
		if e := checkCIDR("tcp_forward.board_cidr", mainCIDR); e != nil {
			return e
		}
	}
	var rules []any
	if v, ok := tcpf["rules"]; ok && v != nil {
		arr, ok := v.([]any)
		if !ok {
			return errf("tcp_forward.rules", "必须为数组")
		}
		rules = arr
	}
	hasMain := mainCIDR != "" || strVal(boardNet, "cidr") != ""
	maxRules := 8
	if hasMain {
		maxRules = 7
	}
	if len(rules) > maxRules {
		return errf("tcp_forward.rules", "规则数量 %d 超过上限 %d", len(rules), maxRules)
	}
	ruleHasCIDR := false
	for i, rv := range rules {
		rm, ok := asMap(rv)
		if !ok {
			return errf(fmt.Sprintf("tcp_forward.rules[%d]", i), "必须为 JSON 对象")
		}
		if s := strVal(rm, "cidr"); s != "" {
			ruleHasCIDR = true
			if e := checkCIDR(fmt.Sprintf("tcp_forward.rules[%d].cidr", i), s); e != nil {
				return e
			}
		}
		if v, ok := rm["target_port"]; ok && v != nil {
			n, ok := toInt(v)
			if !ok || n < 1 || n > 65535 {
				return errf(fmt.Sprintf("tcp_forward.rules[%d].target_port", i), "必须在 1–65535 之间")
			}
		}
		if v, ok := rm["port_base"]; ok && v != nil {
			n, ok := toInt(v)
			if !ok || n < 1 || n > 65280 {
				return errf(fmt.Sprintf("tcp_forward.rules[%d].port_base", i), "必须在 1–65280 之间")
			}
		}
		if s := strVal(rm, "listen_ip"); s != "" && s != "0.0.0.0" && net.ParseIP(s) == nil {
			return errf(fmt.Sprintf("tcp_forward.rules[%d].listen_ip", i), "不是合法的 IP 地址：%s", s)
		}
	}
	if boolVal(tcpf, "enable") && !hasMain && !ruleHasCIDR {
		return errf("tcp_forward.enable", "启用转发时必须配置至少一个网段（board_net.cidr、tcp_forward.board_cidr 或 rules[].cidr）")
	}
	_ = def
	// ---- tunnel ----
	if boolVal(tunnel, "map_http") == false && boolVal(tunnel, "map_inbound_ssh") == false {
		return errf("tunnel.map_http", "map_http 与 map_inbound_ssh 至少一个为 true")
	}
	if n, ok := toInt(tunnel["inbound_ssh_remote_port"]); ok && n != 0 && (n < 28000 || n > 28999) {
		return errf("tunnel.inbound_ssh_remote_port", "手动指定时必须落在 28000–28999 之间")
	}
	return nil
}

// checkWithinWorkDir 校验配置中的根目录路径：非空、不含 NUL 与 .. 路径段，
// 解析后必须位于工作目录内；若目标已存在，还禁止通过符号链接跳出工作目录。
func checkWithinWorkDir(field, raw, workDir string) *FieldError {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsRune(s, 0) {
		return errf(field, "不能为空且不能包含 NUL 字符")
	}
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return errf(field, "不能包含 .. 路径穿越")
		}
	}
	clean := filepath.Clean(s)
	if workDir == "" {
		return nil
	}
	base, err := filepath.Abs(workDir)
	if err != nil {
		return errf(field, "工作目录无效")
	}
	target := clean
	if !filepath.IsAbs(target) {
		target = filepath.Join(base, target)
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return errf(field, "路径无效")
	}
	if !pathInside(base, absTarget) {
		return errf(field, "必须位于工作目录内")
	}
	if realBase, err := filepath.EvalSymlinks(base); err == nil {
		if realTarget, err := filepath.EvalSymlinks(absTarget); err == nil && !pathInside(realBase, realTarget) {
			return errf(field, "不能通过符号链接跳出工作目录")
		}
	}
	return nil
}

func pathInside(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkCIDR 校验 IPv4 CIDR：/24 或更小（前缀 24–32），且主机位必须为 0。
func checkCIDR(field, s string) *FieldError {
	ip, ipnet, err := net.ParseCIDR(s)
	if err != nil || ip.To4() == nil {
		return errf(field, "不是合法的 IPv4 CIDR：%s", s)
	}
	ones, bits := ipnet.Mask.Size()
	if bits != 32 || ones < 24 || ones > 32 {
		return errf(field, "必须是 /24 或更小的 IPv4 网段：%s", s)
	}
	if !ip.Equal(ipnet.IP) {
		return errf(field, "主机位必须为 0（例如 192.168.1.0/24）：%s", s)
	}
	return nil
}

// validChannelName 校验通道名：非空、不含空白/控制字符/斜杠/..。
func validChannelName(field, name string) *FieldError {
	if name == "" {
		return errf(field, "通道名不能为空")
	}
	for _, r := range name {
		if r <= 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' || r == ':' {
			return errf(field, "通道名不能包含空白、控制字符或 / \\ * ? \" < > | :")
		}
	}
	if strings.Contains(name, "..") {
		return errf(field, "通道名不能包含 ..")
	}
	if len(name) > 64 {
		return errf(field, "通道名长度不能超过 64 字节")
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func validateDictEntries(root map[string]any, section string, g Group, env Env, onEntry func(name string, entry map[string]any) *FieldError) *FieldError {
	raw, exists := root[section]
	if !exists || raw == nil {
		return nil
	}
	m, ok := asMap(raw)
	if !ok {
		return errf(section, "必须为 JSON 对象（键为名称）")
	}
	prefix := section + ".*."
	for _, name := range sortedKeys(m) {
		entry, ok := asMap(m[name])
		if !ok {
			return errf(section+"."+name, "必须为 JSON 对象")
		}
		for _, f := range g.Fields {
			key := strings.TrimPrefix(f.Path, prefix)
			if key == "name" {
				continue // 名称由字典键决定，单独校验
			}
			v, ok := entry[key]
			if !ok || v == nil {
				continue
			}
			// 把错误里的通配路径替换成真实通道名
			ff := f
			ff.Path = section + "." + name + "." + key
			if e := checkField(ff, v); e != nil {
				return e
			}
		}
		if e := validChannelName(section+"."+name+".name", name); e != nil {
			return e
		}
		if nm, ok := entry["name"].(string); ok && nm != "" && nm != name {
			return errf(section+"."+name+".name", "与字典键不一致（字典键即通道名）")
		}
		if onEntry != nil {
			if e := onEntry(name, entry); e != nil {
				return e
			}
		}
	}
	return nil
}

func validateBoards(root map[string]any, env Env, names map[string]string) *FieldError {
	g := groupBoards(env.SerialDeviceDefault)
	return validateDictEntries(root, "boards", g, env, func(name string, entry map[string]any) *FieldError {
		names[name] = "boards"
		return nil
	})
}

func validateSSH(root map[string]any, env Env, names map[string]string) *FieldError {
	g := groupSSH()
	return validateDictEntries(root, "ssh", g, env, func(name string, entry map[string]any) *FieldError {
		if prev, dup := names[name]; dup {
			return errf("ssh."+name+".name", "与 %s 段通道重名（通道名必须跨 boards 与 ssh 唯一）", prev)
		}
		names[name] = "ssh"
		return nil
	})
}

func validateRelays(root map[string]any, env Env) *FieldError {
	g := groupRelays()
	raw, exists := root["relays"]
	if !exists || raw == nil {
		return nil
	}
	m, ok := asMap(raw)
	if !ok {
		return errf("relays", "必须为 JSON 对象（键为继电器名）")
	}
	prefix := RelaysPrefix
	for _, name := range sortedKeys(m) {
		entry, ok := asMap(m[name])
		if !ok {
			return errf("relays."+name, "必须为 JSON 对象")
		}
		if name == "" {
			return errf("relays", "继电器名不能为空")
		}
		for _, f := range g.Fields {
			key := strings.TrimPrefix(f.Path, prefix)
			v, ok := entry[key]
			if !ok || v == nil {
				continue
			}
			ff := f
			ff.Path = "relays." + name + "." + key
			if e := checkField(ff, v); e != nil {
				return e
			}
		}
	}
	return nil
}

// RoundPow2 把值向上取整到 2 的幂（用于 buffer_size）。
func RoundPow2(v int) int {
	if v <= 1 {
		return 1
	}
	p := 1
	for p < v && p < (1<<30) {
		p <<= 1
	}
	return p
}

// Normalize 对已通过校验的配置做归一化：buffer_size 向上取 2 的幂（§9.3 / §2.4）。
func Normalize(root map[string]any, env Env) {
	if def, ok := asMap(root["default"]); ok {
		if n, ok := toInt(def["buffer_size"]); ok && n > 0 {
			def["buffer_size"] = RoundPow2(int(n))
		}
	}
	for _, sec := range []string{"boards", "ssh"} {
		m, ok := asMap(root[sec])
		if !ok {
			continue
		}
		for _, name := range sortedKeys(m) {
			entry, ok := asMap(m[name])
			if !ok {
				continue
			}
			if n, ok := toInt(entry["buffer_size"]); ok && n > 0 {
				entry["buffer_size"] = RoundPow2(int(n))
			}
		}
	}
	// 兼容别名同步：host→target_host、username→target_username、password→target_password、
	// port/remote_port/ssh_port→target_port（§9.4.3）。
	if ssh, ok := asMap(root["ssh"]); ok {
		for _, name := range sortedKeys(ssh) {
			entry, ok := asMap(ssh[name])
			if !ok {
				continue
			}
			syncSSHAliases(entry)
		}
	}
}

func syncSSHAliases(entry map[string]any) {
	syncAlias := func(canonical string, aliases ...string) {
		hasCanon := false
		if s, ok := entry[canonical]; ok {
			if str, isStr := s.(string); !isStr || str != "" {
				hasCanon = true
			}
		}
		if !hasCanon {
			for _, a := range aliases {
				if v, ok := entry[a]; ok {
					if s, isStr := v.(string); isStr && s == "" {
						continue
					}
					entry[canonical] = v
					hasCanon = true
					break
				}
			}
		}
		// 同步写回别名（仅当别名原本存在）
		for _, a := range aliases {
			if _, exists := entry[a]; exists {
				if v, ok := entry[canonical]; ok {
					entry[a] = v
				}
			}
		}
	}
	syncAlias("target_host", "host")
	syncAlias("target_username", "username")
	syncAlias("target_password", "password")
	syncAlias("target_port", "port", "remote_port", "ssh_port")
}
