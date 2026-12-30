package schema

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testEnv() Env { return Env{OS: "windows", SerialDeviceDefault: "COM5"} }

func mustDefaults(t *testing.T) map[string]any {
	t.Helper()
	root := Defaults(testEnv())
	if fe := Validate(root, testEnv()); fe != nil {
		t.Fatalf("默认配置应通过校验: %v", fe)
	}
	return root
}

func sub(t *testing.T, root map[string]any, section string) map[string]any {
	t.Helper()
	m, ok := root[section].(map[string]any)
	if !ok {
		t.Fatalf("段 %s 不是对象", section)
	}
	return m
}

func TestSchemaGroupOrderAndFieldPathUnique(t *testing.T) {
	groups := All(testEnv())
	wantOrder := []string{
		"default", "web", "agent", "inbound_ssh", "tftp", "nfs", "board_net", "agent_net",
		"tcp_forward", "tunnel", "share", "discovery", "relays", "boards", "ssh",
	}
	if len(groups) != len(wantOrder) {
		t.Fatalf("分组数=%d 期望 %d", len(groups), len(wantOrder))
	}
	seen := map[string]string{}
	for i, g := range groups {
		if g.Group != wantOrder[i] {
			t.Fatalf("第 %d 组=%s 期望 %s", i, g.Group, wantOrder[i])
		}
		if g.Label == "" || len(g.Fields) == 0 {
			t.Fatalf("分组 %s 缺少 label 或 fields", g.Group)
		}
		prefix := g.Group + "."
		for _, f := range g.Fields {
			if !strings.HasPrefix(f.Path, prefix) {
				t.Fatalf("字段 %s 不属于分组 %s", f.Path, g.Group)
			}
			if prev, dup := seen[f.Path]; dup {
				t.Fatalf("字段路径重复: %s（%s 与 %s）", f.Path, prev, g.Group)
			}
			seen[f.Path] = g.Group
			if f.Type == "" || f.Label == "" || f.Help == "" {
				t.Fatalf("字段 %s 元数据不完整: %+v", f.Path, f)
			}
			switch f.Type {
			case "int", "double":
				if f.Min == nil || f.Max == nil || *f.Min > *f.Max {
					t.Fatalf("数值字段 %s 缺少 min/max 或范围非法", f.Path)
				}
			case "enum":
				if len(f.Enum) == 0 {
					t.Fatalf("枚举字段 %s 缺少 enum", f.Path)
				}
			case "secret":
				if !f.Sensitive {
					t.Fatalf("secret 字段 %s 必须 sensitive=true", f.Path)
				}
			}
		}
	}
	// 关键默认值抽查（TC-CFG-014）
	flat := Defaults(testEnv())
	checks := []struct {
		sec, key string
		want     any
	}{
		{"default", "http_port", DefaultHTTPPort},
		{"web", "port", DefaultHTTPPort},
		{"web", "enable", true},
		{"web", "require_token", false},
		{"web", "token", ""},
		{"agent", "port", 18096},
		{"inbound_ssh", "port", 2222},
		{"tftp", "enable", false},
		{"tftp", "port", 69},
		{"nfs", "enable", false},
		{"nfs", "export_alias", "/share"},
		{"share", "enable", true},
		{"share", "port", 18082},
		{"share", "root", "share"},
		{"tcp_forward", "enable", false},
		{"tcp_forward", "listen_ip", "0.0.0.0"},
		{"tcp_forward", "port_base", 22000},
		{"tcp_forward", "target_port", 22},
		{"tunnel", "enable", false},
		{"tunnel", "server_addr", "sshbridge.online"},
		{"tunnel", "server_port", 7321},
		{"tunnel", "dashboard_port", 7322},
		{"tunnel", "http_port", 18087},
		{"tunnel", "map_http", true},
		{"tunnel", "map_inbound_ssh", false},
		{"discovery", "enable", true},
		{"discovery", "port", 18071},
		{"default", "buffer_size", 1048576},
	}
	for _, c := range checks {
		got := sub(t, flat, c.sec)[c.key]
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("%s.%s 默认值=%v 期望 %v", c.sec, c.key, got, c.want)
		}
	}
	// 字典段默认为空对象
	for _, sec := range []string{"boards", "ssh", "relays"} {
		if m, ok := flat[sec].(map[string]any); !ok || len(m) != 0 {
			t.Fatalf("%s 默认为空对象，实际 %v", sec, flat[sec])
		}
	}
	// schema 默认值与 Defaults 一致（扁平段逐字段）
	for _, g := range groups {
		if g.Group == "boards" || g.Group == "ssh" || g.Group == "relays" {
			continue
		}
		sec := sub(t, flat, g.Group)
		for _, f := range g.Fields {
			key := strings.TrimPrefix(f.Path, g.Group+".")
			if !reflect.DeepEqual(sec[key], f.Default) {
				t.Fatalf("%s schema 默认 %v 与 Defaults %v 不一致", f.Path, f.Default, sec[key])
			}
		}
	}
	// ui_settings 不混入主配置
	for _, g := range groups {
		if g.Group == "ui_settings" {
			t.Fatalf("ui_settings 不应出现在主配置 schema")
		}
	}
}

func TestValidateFieldErrors(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(root map[string]any)
		wantField string
		wantSub   string
	}{
		{"http_port=0", func(r map[string]any) { sub(t, r, "default")["http_port"] = 0 }, "default.http_port", "1–65535"},
		{"http_port=65536", func(r map[string]any) { sub(t, r, "default")["http_port"] = 65536 }, "default.http_port", "1–65535"},
		{"http_port 非整数", func(r map[string]any) { sub(t, r, "default")["http_port"] = "abc" }, "default.http_port", "必须为整数"},
		{"http_port 小数", func(r map[string]any) { sub(t, r, "default")["http_port"] = 80.5 }, "default.http_port", "必须为整数"},
		{"port_base 越界", func(r map[string]any) { sub(t, r, "tcp_forward")["port_base"] = 65281 }, "tcp_forward.port_base", "必须在 1–65280 之间"},
		{"buffer 过小", func(r map[string]any) { sub(t, r, "default")["buffer_size"] = 65535 }, "default.buffer_size", "65536–1073741824"},
		{"buffer 过大", func(r map[string]any) { sub(t, r, "default")["buffer_size"] = 1073741825 }, "default.buffer_size", "65536–1073741824"},
		{"枚举非法", func(r map[string]any) { sub(t, r, "default")["parity"] = "bogus" }, "default.parity", "允许：none/even/odd/mark/space"},
		{"tftp.port=0", func(r map[string]any) { sub(t, r, "tftp")["port"] = 0 }, "tftp.port", "1–65535"},
		{"connect_timeout 过小", func(r map[string]any) { sub(t, r, "default")["connect_timeout"] = 0.05 }, "default.connect_timeout", "0.1–3600"},
		{"keepalive 过大", func(r map[string]any) { sub(t, r, "default")["keepalive"] = 86401 }, "default.keepalive", "0–86400"},
		{"bool 类型错", func(r map[string]any) { sub(t, r, "web")["enable"] = "yes" }, "web.enable", "必须为布尔值"},
		{"require_token 空 token", func(r map[string]any) {
			sub(t, r, "web")["require_token"] = true
			sub(t, r, "web")["token"] = ""
		}, "web.token", "require_token"},
		{"require_token 空白 token", func(r map[string]any) {
			sub(t, r, "web")["require_token"] = true
			sub(t, r, "web")["token"] = "   \t "
		}, "web.token", "require_token"},
		{"nfs alias 无斜杠", func(r map[string]any) { sub(t, r, "nfs")["export_alias"] = "share" }, "nfs.export_alias", "以 / 开头"},
		{"nfs alias 含空格", func(r map[string]any) { sub(t, r, "nfs")["export_alias"] = "/sh are" }, "nfs.export_alias", "以 / 开头"},
		{"nfs alias 含 ..", func(r map[string]any) { sub(t, r, "nfs")["export_alias"] = "/a..b" }, "nfs.export_alias", "以 / 开头"},
		{"board_net 前缀 /23", func(r map[string]any) { sub(t, r, "board_net")["cidr"] = "192.168.1.0/23" }, "board_net.cidr", "/24"},
		{"board_net 主机位非0", func(r map[string]any) { sub(t, r, "board_net")["cidr"] = "192.168.1.1/24" }, "board_net.cidr", "主机位"},
		{"board_net 非法 IP", func(r map[string]any) { sub(t, r, "board_net")["cidr"] = "999.0.0.0/24" }, "board_net.cidr", "不是合法的 IPv4 CIDR"},
		{"board_net 非 CIDR", func(r map[string]any) { sub(t, r, "board_net")["cidr"] = "192.168.1.1" }, "board_net.cidr", "不是合法的 IPv4 CIDR"},
		{"agent_net host_ip 非法", func(r map[string]any) { sub(t, r, "agent_net")["host_ip"] = "not-ip" }, "agent_net.host_ip", "不是合法的 IP 地址"},
		{"tcp_forward 启用无网段", func(r map[string]any) { sub(t, r, "tcp_forward")["enable"] = true }, "tcp_forward.enable", "至少一个网段"},
		{"tunnel 两映射都关", func(r map[string]any) {
			sub(t, r, "tunnel")["map_http"] = false
			sub(t, r, "tunnel")["map_inbound_ssh"] = false
		}, "tunnel.map_http", "至少一个为 true"},
		{"tunnel remote port 越界", func(r map[string]any) { sub(t, r, "tunnel")["inbound_ssh_remote_port"] = 29000 }, "tunnel.inbound_ssh_remote_port", "28000–28999"},
		{"段不是对象", func(r map[string]any) { r["web"] = "oops" }, "web", "必须为 JSON 对象"},
		{"boards 不是对象", func(r map[string]any) { r["boards"] = []any{} }, "boards", "必须为 JSON 对象"},
		{"通道名含空格", func(r map[string]any) {
			pushBoard(r, "bad name", map[string]any{"serial_device": "COM1"})
		}, "boards.bad name.name", "通道名不能包含"},
		{"通道名含 ..", func(r map[string]any) {
			pushBoard(r, "a..b", map[string]any{})
		}, "boards.a..b.name", ".."},
		{"通道名字段与键不一致", func(r map[string]any) {
			pushBoard(r, "SER_A", map[string]any{"name": "OTHER"})
		}, "boards.SER_A.name", "不一致"},
		{"跨段重名", func(r map[string]any) {
			pushBoard(r, "DUP", map[string]any{})
			pushSSH(r, "DUP", map[string]any{})
		}, "ssh.DUP.name", "重名"},
		{"boards 通道字段越界", func(r map[string]any) {
			pushBoard(r, "SER_A", map[string]any{"baudrate": 5})
		}, "boards.SER_A.baudrate", "50–10000000"},
		{"boards 枚举非法", func(r map[string]any) {
			pushBoard(r, "SER_A", map[string]any{"parity": "none2"})
		}, "boards.SER_A.parity", "允许"},
		{"relays 通道数越界", func(r map[string]any) {
			sub(t, r, "relays")["r1"] = map[string]any{"relay_channels": 17}
		}, "relays.r1.relay_channels", "1–16"},
		{"规则数超限", func(r map[string]any) {
			rules := make([]any, 9)
			for i := range rules {
				rules[i] = map[string]any{"port_base": 23000 + i*256}
			}
			sub(t, r, "tcp_forward")["rules"] = rules
		}, "tcp_forward.rules", "超过上限 8"},
		{"规则字段非法", func(r map[string]any) {
			sub(t, r, "tcp_forward")["rules"] = []any{map[string]any{"target_port": 0}}
		}, "tcp_forward.rules[0].target_port", "1–65535"},
		{"规则 cidr 非法", func(r map[string]any) {
			sub(t, r, "tcp_forward")["rules"] = []any{map[string]any{"cidr": "10.0.0.5/24"}}
		}, "tcp_forward.rules[0].cidr", "主机位"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := mustDefaults(t)
			c.mutate(root)
			fe := Validate(root, testEnv())
			if fe == nil {
				t.Fatalf("期望校验失败，实际通过")
			}
			if fe.Field != c.wantField {
				t.Fatalf("field=%q 期望 %q（message=%q）", fe.Field, c.wantField, fe.Message)
			}
			if !strings.Contains(fe.Message, c.wantSub) {
				t.Fatalf("message=%q 应包含 %q", fe.Message, c.wantSub)
			}
			if !strings.HasPrefix(fe.Message, fe.Field+" ") {
				t.Fatalf("message 应以字段路径开头: %q", fe.Message)
			}
		})
	}
}

func pushBoard(root map[string]any, name string, entry map[string]any) {
	m, _ := root["boards"].(map[string]any)
	if m == nil {
		m = map[string]any{}
		root["boards"] = m
	}
	m[name] = entry
}

func pushSSH(root map[string]any, name string, entry map[string]any) {
	m, _ := root["ssh"].(map[string]any)
	if m == nil {
		m = map[string]any{}
		root["ssh"] = m
	}
	m[name] = entry
}

func TestValidateBoundariesAccepted(t *testing.T) {
	root := mustDefaults(t)
	sub(t, root, "default")["http_port"] = 65535
	sub(t, root, "default")["buffer_size"] = 65536
	sub(t, root, "default")["connect_timeout"] = 0.1
	sub(t, root, "default")["keepalive"] = 86400
	sub(t, root, "tcp_forward")["port_base"] = 65280
	sub(t, root, "tunnel")["inbound_ssh_remote_port"] = 28000
	sub(t, root, "tunnel")["map_http"] = false
	sub(t, root, "tunnel")["map_inbound_ssh"] = true
	sub(t, root, "web")["require_token"] = true
	sub(t, root, "web")["token"] = "secret-token"
	sub(t, root, "inbound_ssh")["port"] = 1
	sub(t, root, "board_net")["cidr"] = "192.168.0.0/24"
	sub(t, root, "board_net")["host_ip"] = "192.168.0.1"
	sub(t, root, "tcp_forward")["enable"] = true
	pushBoard(root, "SER_A", map[string]any{"baudrate": 50, "serial_device": "COM7"})
	pushSSH(root, "LINK_A", map[string]any{"target_host": "10.0.0.2", "target_port": 22})
	sub(t, root, "relays")["r1"] = map[string]any{"relay_channels": 16, "baudrate": 50, "post_write_delay_ms": 60000}
	if fe := Validate(root, testEnv()); fe != nil {
		t.Fatalf("边界合法值应通过: %v", fe)
	}
	// 有主规则时 rules ≤7，8 条应失败
	rules := make([]any, 8)
	for i := range rules {
		rules[i] = map[string]any{"port_base": 23000 + i*256, "target_port": 22}
	}
	sub(t, root, "tcp_forward")["rules"] = rules
	if fe := Validate(root, testEnv()); fe == nil || fe.Field != "tcp_forward.rules" {
		t.Fatalf("有主规则时 8 条规则应被拒，实际 %v", fe)
	}
	// 只有规则网段（无主网段）时 8 条允许
	sub(t, root, "board_net")["cidr"] = ""
	rules[0] = map[string]any{"cidr": "10.1.2.0/24", "target_port": 22}
	if fe := Validate(root, testEnv()); fe != nil {
		t.Fatalf("无主网段时 8 条规则应通过: %v", fe)
	}
	// 无主网段无规则网段但 enable=true → 失败
	sub(t, root, "tcp_forward")["rules"] = []any{}
	if fe := Validate(root, testEnv()); fe == nil || fe.Field != "tcp_forward.enable" {
		t.Fatalf("启用转发但无任何网段应被拒，实际 %v", fe)
	}
}

func TestValidateChannelLimit64(t *testing.T) {
	root := mustDefaults(t)
	for i := 0; i < 64; i++ {
		pushBoard(root, "SER_"+itoa(i), map[string]any{})
	}
	if fe := Validate(root, testEnv()); fe != nil {
		t.Fatalf("64 个通道应通过: %v", fe)
	}
	pushSSH(root, "LINK_1", map[string]any{})
	fe := Validate(root, testEnv())
	if fe == nil || fe.Field != "boards" || !strings.Contains(fe.Message, "64") {
		t.Fatalf("65 个通道应被拒，实际 %v", fe)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func TestNormalizePow2AndSSHAliases(t *testing.T) {
	if RoundPow2(65536) != 65536 || RoundPow2(65537) != 131072 || RoundPow2(100000) != 131072 ||
		RoundPow2(1048576) != 1048576 || RoundPow2(1048577) != 2097152 {
		t.Fatalf("RoundPow2 结果不对")
	}
	root := mustDefaults(t)
	sub(t, root, "default")["buffer_size"] = 100000
	pushBoard(root, "SER_A", map[string]any{"buffer_size": 70000})
	pushSSH(root, "LINK_A", map[string]any{
		"host": "10.0.0.9", "username": "u1", "password": "inbound-p1", "port": 2222, "buffer_size": 90000,
	})
	pushSSH(root, "LINK_B", map[string]any{
		"host": "1.1.1.1", "target_host": "2.2.2.2", "port": 2222, "target_port": 2022, "username": "alias", "target_username": "canon",
	})
	pushSSH(root, "LINK_C", map[string]any{
		"target_host": "10.0.0.10", "target_password": "outbound-p2", "password": "inbound-p3",
	})
	Normalize(root, testEnv())
	if sub(t, root, "default")["buffer_size"] != 131072 {
		t.Fatalf("default.buffer_size 应向上取整为 131072，实际 %v", sub(t, root, "default")["buffer_size"])
	}
	boards := sub(t, root, "boards")
	if boards["SER_A"].(map[string]any)["buffer_size"] != 131072 {
		t.Fatalf("boards.SER_A.buffer_size 应向上取整为 131072")
	}
	sshSec := sub(t, root, "ssh")
	la := sshSec["LINK_A"].(map[string]any)
	if la["target_host"] != "10.0.0.9" || la["target_username"] != "u1" || la["target_port"] != 2222 {
		t.Fatalf("别名未同步到 target_*: %v", la)
	}
	if la["password"] != "inbound-p1" {
		t.Fatalf("ssh.password 应保留为独立入站密码: %v", la)
	}
	if _, has := la["target_password"]; has {
		t.Fatalf("ssh.password 不应再同步为 target_password: %v", la)
	}
	if la["buffer_size"] != 131072 {
		t.Fatalf("ssh.LINK_A.buffer_size 应向上取整为 131072，实际 %v", la["buffer_size"])
	}
	lb := sshSec["LINK_B"].(map[string]any)
	if lb["target_host"] != "2.2.2.2" || lb["host"] != "2.2.2.2" || lb["target_port"] != 2022 || lb["port"] != 2022 || lb["target_username"] != "canon" || lb["username"] != "canon" {
		t.Fatalf("target_* 应优先并回写别名: %v", lb)
	}
	lc := sshSec["LINK_C"].(map[string]any)
	if lc["target_password"] != "outbound-p2" || lc["password"] != "inbound-p3" {
		t.Fatalf("出站 target_password 与入站 password 应保持独立: %v", lc)
	}
}

func TestCompleteConfigPortSyncAndUnknownPreserved(t *testing.T) {
	env := testEnv()
	// 只给 default.http_port
	cfg := CompleteConfig(map[string]any{
		"default":       map[string]any{"http_port": 19000},
		"x_custom":      map[string]any{"keep": 1},
		"powershell":    map[string]any{"legacy": true},
		"telnet":        map[string]any{"port": 23},
		"relay_devices": []any{"old"},
	}, env)
	if sub(t, cfg, "web")["port"] != 19000 {
		t.Fatalf("default.http_port 应同步到 web.port，实际 %v", sub(t, cfg, "web")["port"])
	}
	if cfg["x_custom"] == nil || cfg["powershell"] == nil || cfg["telnet"] == nil || cfg["relay_devices"] == nil {
		t.Fatalf("未知键/旧顶层字段应保留: %v", cfg)
	}
	if fe := Validate(cfg, env); fe != nil {
		t.Fatalf("补全配置应通过校验: %v", fe)
	}
	// 只给 web.port
	cfg = CompleteConfig(map[string]any{"web": map[string]any{"port": 19001}}, env)
	if sub(t, cfg, "default")["http_port"] != 19001 {
		t.Fatalf("web.port 应同步到 default.http_port，实际 %v", sub(t, cfg, "default")["http_port"])
	}
	// 两者都给：default.http_port 优先
	cfg = CompleteConfig(map[string]any{
		"default": map[string]any{"http_port": 19002},
		"web":     map[string]any{"port": 19003},
	}, env)
	if sub(t, cfg, "web")["port"] != 19002 {
		t.Fatalf("两者并存时 default.http_port 优先，实际 web.port=%v", sub(t, cfg, "web")["port"])
	}
	// 部分对象：缺失字段以默认补齐，字符串数组按整体替换
	cfg = CompleteConfig(map[string]any{
		"web":         map[string]any{"require_token": true, "token": "tok"},
		"tcp_forward": map[string]any{"rules": []any{map[string]any{"cidr": "10.0.0.0/24"}}},
	}, env)
	if sub(t, cfg, "web")["token"] != "tok" || sub(t, cfg, "web")["port"] != DefaultHTTPPort {
		t.Fatalf("缺章节应以默认补齐: %v", sub(t, cfg, "web"))
	}
	if fe := Validate(cfg, env); fe != nil {
		t.Fatalf("部分对象补全后应通过校验: %v", fe)
	}
	// 缺失/null 字段补默认
	cfg = CompleteConfig(map[string]any{"web": map[string]any{"port": nil}}, env)
	if sub(t, cfg, "web")["port"] != DefaultHTTPPort {
		t.Fatalf("null 字段应回填默认值，实际 %v", sub(t, cfg, "web")["port"])
	}
}

func newTempStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := NewStore(dir, testEnv())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	return st, dir
}

func TestStoreInitialLoadAndSaveAtomic(t *testing.T) {
	st, dir := newTempStore(t)
	if st.Note() != "" {
		t.Fatalf("干净目录不应有诊断: %q", st.Note())
	}
	if st.HTTPPort() != DefaultHTTPPort {
		t.Fatalf("默认 http_port 应为 18081，实际 %d", st.HTTPPort())
	}
	if on, port := st.InboundSSH(); !on || port != 2222 {
		t.Fatalf("默认 inbound_ssh 应为 true/2222，实际 %v/%d", on, port)
	}
	cfgPath := filepath.Join(dir, "config.json")
	// 尚未保存：磁盘无 config.json
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("初始不应写盘")
	}
	// 第一次保存
	snap := st.Snapshot()
	sub(t, snap, "default")["alias"] = "host-a"
	res, fe, err := st.ReplaceFull(snap)
	if fe != nil || err != nil {
		t.Fatalf("ReplaceFull 失败: %v %v", fe, err)
	}
	if len(res.Changed) == 0 {
		t.Fatalf("修改 alias 应报告变化段")
	}
	first, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("保存后应有 config.json: %v", err)
	}
	if _, err := os.Stat(cfgPath + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("保存后不应残留 .tmp")
	}
	if _, err := os.Stat(cfgPath + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("首次保存无旧文件，不应生成 .bak")
	}
	// 第二次保存 → .bak 为上一版
	snap = st.Snapshot()
	sub(t, snap, "default")["alias"] = "host-b"
	if _, fe, err := st.ReplaceFull(snap); fe != nil || err != nil {
		t.Fatalf("第二次 ReplaceFull 失败")
	}
	bak, err := os.ReadFile(cfgPath + ".bak")
	if err != nil || string(bak) != string(first) {
		t.Fatalf(".bak 应为上一版内容: err=%v", err)
	}
	second, _ := os.ReadFile(cfgPath)
	if string(second) == string(first) {
		t.Fatalf("config.json 应更新")
	}
	// 校验失败：不写盘，内存不变
	bad := st.Snapshot()
	sub(t, bad, "default")["http_port"] = 70000
	_, fe, err = st.ReplaceFull(bad)
	if fe == nil || fe.Field != "default.http_port" || err != nil {
		t.Fatalf("非法端口应返回 FieldError，实际 fe=%v err=%v", fe, err)
	}
	third, _ := os.ReadFile(cfgPath)
	if string(third) != string(second) {
		t.Fatalf("校验失败不应改动磁盘")
	}
	if sub(t, st.Snapshot(), "default")["alias"] != "host-b" {
		t.Fatalf("校验失败不应改变内存配置")
	}
	// 解析落盘 JSON 校验为完整配置
	var onDisk map[string]any
	if err := json.Unmarshal(third, &onDisk); err != nil {
		t.Fatalf("config.json 应为合法 JSON: %v", err)
	}
	if len(onDisk) < 15 {
		t.Fatalf("落盘配置应包含全部段，实际段数 %d", len(onDisk))
	}
}

func TestStoreFaultFallback(t *testing.T) {
	env := testEnv()
	// 1) 损坏 JSON 且无备份 → 内置默认 + 诊断
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	os.WriteFile(cfgPath, []byte("{not json"), 0o644)
	st, err := NewStore(dir, env)
	if err != nil {
		t.Fatalf("NewStore 不应失败: %v", err)
	}
	if st.Note() == "" || st.HTTPPort() != DefaultHTTPPort {
		t.Fatalf("损坏配置应回退默认并记录诊断: note=%q", st.Note())
	}
	// 2) 损坏 JSON + 有效备份 → 使用备份
	goodCfg := mustDefaults(t)
	sub(t, goodCfg, "default")["alias"] = "from-bak"
	bakData, _ := json.Marshal(goodCfg)
	os.WriteFile(cfgPath, []byte("{broken"), 0o644)
	os.WriteFile(cfgPath+".bak", bakData, 0o644)
	st, _ = NewStore(dir, env)
	if st.Note() == "" || !strings.Contains(st.Note(), "备份") {
		t.Fatalf("应回退备份并说明: note=%q", st.Note())
	}
	if sub(t, st.Snapshot(), "default")["alias"] != "from-bak" {
		t.Fatalf("应加载 .bak 内容")
	}
	// 3) 字段非法（require_token=true token 空）+ 有效备份 → 回退备份
	badCfg := mustDefaults(t)
	sub(t, badCfg, "web")["require_token"] = true
	sub(t, badCfg, "web")["token"] = "  "
	badData, _ := json.Marshal(badCfg)
	os.WriteFile(cfgPath, badData, 0o644)
	st, _ = NewStore(dir, env)
	if st.Note() == "" || sub(t, st.Snapshot(), "default")["alias"] != "from-bak" {
		t.Fatalf("字段非法应回退备份: note=%q", st.Note())
	}
	// 4) 字段非法且无备份 → 内置默认
	os.Remove(cfgPath + ".bak")
	st, _ = NewStore(dir, env)
	if st.Note() == "" || sub(t, st.Snapshot(), "default")["alias"] != "" {
		t.Fatalf("无备份应回退内置默认: note=%q alias=%v", st.Note(), sub(t, st.Snapshot(), "default")["alias"])
	}
	// 5) 有效配置正常加载，无诊断；未知字段保留
	uCfg := mustDefaults(t)
	uCfg["x_custom"] = map[string]any{"keep": 1}
	uCfg["powershell"] = map[string]any{"legacy": true}
	uData, _ := json.Marshal(uCfg)
	os.WriteFile(cfgPath, uData, 0o644)
	st, _ = NewStore(dir, env)
	if st.Note() != "" {
		t.Fatalf("有效配置不应有诊断: %q", st.Note())
	}
	if st.Snapshot()["x_custom"] == nil || st.Snapshot()["powershell"] == nil {
		t.Fatalf("未知/旧字段应保留")
	}
}

func TestStoreReload(t *testing.T) {
	st, dir := newTempStore(t)
	cfgPath := filepath.Join(dir, "config.json")
	// 首次保存默认配置
	if _, fe, err := st.ReplaceFull(st.Snapshot()); fe != nil || err != nil {
		t.Fatalf("保存默认失败: %v %v", fe, err)
	}
	// 磁盘修改 alias + http_port
	disk := st.Snapshot()
	sub(t, disk, "default")["alias"] = "reloaded"
	sub(t, disk, "default")["http_port"] = 19000
	sub(t, disk, "web")["port"] = 19000
	data, _ := json.MarshalIndent(disk, "", "  ")
	os.WriteFile(cfgPath, data, 0o644)
	res, fe, err := st.Reload()
	if fe != nil || err != nil {
		t.Fatalf("Reload 失败: %v %v", fe, err)
	}
	if sub(t, st.Snapshot(), "default")["alias"] != "reloaded" || st.HTTPPort() != 19000 {
		t.Fatalf("Reload 后内存应更新")
	}
	if len(res.RestartRequired) != 1 || res.RestartRequired[0] != "default.http_port" || res.ReloadHint == "" {
		t.Fatalf("http_port 变更应提示重启: %+v", res)
	}
	found := false
	for _, c := range res.Changed {
		if c == "default" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Changed 应包含 default: %v", res.Changed)
	}
	// 磁盘写坏 → Reload 返回 FieldError，旧配置保持
	os.WriteFile(cfgPath, []byte("{oops"), 0o644)
	if _, fe, err := st.Reload(); fe == nil || err != nil {
		t.Fatalf("损坏文件 Reload 应返回 FieldError: %v %v", fe, err)
	}
	if st.HTTPPort() != 19000 {
		t.Fatalf("Reload 失败应保持旧配置")
	}
	// 文件不存在
	os.Remove(cfgPath)
	if _, fe, _ := st.Reload(); fe == nil || !strings.Contains(fe.Message, "不存在") {
		t.Fatalf("文件不存在应报错: %v", fe)
	}
}

func TestStoreUpdateBasic(t *testing.T) {
	st, dir := newTempStore(t)
	// 只改 alias，其余保留
	before := st.Snapshot()
	res, fe, err := st.UpdateBasic(map[string]any{"alias": "basic-alias"})
	if fe != nil || err != nil {
		t.Fatalf("UpdateBasic 失败: %v %v", fe, err)
	}
	if len(res.RestartRequired) != 0 {
		t.Fatalf("alias 不需要重启: %+v", res)
	}
	after := st.Snapshot()
	if sub(t, after, "default")["alias"] != "basic-alias" {
		t.Fatalf("alias 未更新")
	}
	if sub(t, after, "default")["http_port"] != sub(t, before, "default")["http_port"] {
		t.Fatalf("未给字段应保留")
	}
	// http_port 同步 web.port + reload_hint
	res, fe, err = st.UpdateBasic(map[string]any{"http_port": 19100})
	if fe != nil || err != nil {
		t.Fatalf("UpdateBasic http_port 失败: %v %v", fe, err)
	}
	if sub(t, st.Snapshot(), "web")["port"] != 19100 || res.ReloadHint == "" {
		t.Fatalf("http_port 应同步 web.port 并返回 reload_hint: %+v", res)
	}
	// inbound_ssh 部分更新
	_, fe, err = st.UpdateBasic(map[string]any{"inbound_ssh": map[string]any{"port": 2223}})
	if fe != nil || err != nil {
		t.Fatalf("UpdateBasic inbound_ssh 失败: %v %v", fe, err)
	}
	on, port := st.InboundSSH()
	if !on || port != 2223 {
		t.Fatalf("inbound_ssh 应只改 port 保留 enable: %v/%d", on, port)
	}
	// board_net / agent_net
	_, fe, err = st.UpdateBasic(map[string]any{
		"board_net": map[string]any{"cidr": "192.168.0.0/24", "host_ip": "192.168.0.1"},
		"agent_net": map[string]any{"cidr": "192.168.1.0/24", "host_ip": "192.168.1.1"},
	})
	if fe != nil || err != nil {
		t.Fatalf("UpdateBasic 网段失败: %v %v", fe, err)
	}
	if st.AgentNetHostIP() != "192.168.1.1" || sub(t, st.Snapshot(), "board_net")["cidr"] != "192.168.0.0/24" {
		t.Fatalf("网段未更新")
	}
	// 非法值：校验失败不写盘不改内存
	md5Path := filepath.Join(dir, "config.json")
	beforeBytes, _ := os.ReadFile(md5Path)
	badCases := []struct {
		fields map[string]any
		field  string
	}{
		{map[string]any{"http_port": 0}, "default.http_port"},
		{map[string]any{"http_port": "abc"}, "default.http_port"},
		{map[string]any{"inbound_ssh": map[string]any{"port": 0}}, "inbound_ssh.port"},
		{map[string]any{"board_net": map[string]any{"cidr": "192.168.1.0/23"}}, "board_net.cidr"},
		{map[string]any{"board_net": map[string]any{"cidr": "192.168.1.1/24"}}, "board_net.cidr"},
		{map[string]any{"agent_net": map[string]any{"host_ip": "not-ip"}}, "agent_net.host_ip"},
	}
	for _, c := range badCases {
		_, fe, err := st.UpdateBasic(c.fields)
		if fe == nil || err != nil {
			t.Fatalf("非法字段 %v 应返回 FieldError", c.fields)
		}
		if fe.Field != c.field {
			t.Fatalf("非法字段 %v field=%q 期望 %q", c.fields, fe.Field, c.field)
		}
	}
	afterBytes, _ := os.ReadFile(md5Path)
	if string(beforeBytes) != string(afterBytes) {
		t.Fatalf("校验失败不应写盘")
	}
	// nav_open 与未知字段被忽略（不属于主配置）
	if _, fe, err := st.UpdateBasic(map[string]any{"nav_open": "blank", "unknown_thing": 1}); fe != nil || err != nil {
		t.Fatalf("nav_open/未知字段应被忽略: %v %v", fe, err)
	}
	if _, ok := st.Snapshot()["unknown_thing"]; ok {
		t.Fatalf("未知字段不应写入主配置")
	}
	// 返回的 reload_hint 文案
	_, fe, err = st.UpdateBasic(map[string]any{"inbound_ssh": map[string]any{"port": 2299}})
	if fe != nil || err != nil {
		t.Fatalf("UpdateBasic 失败: %v %v", fe, err)
	}
}

func TestDirResolutionAndUISettings(t *testing.T) {
	st, dir := newTempStore(t)
	wd, ld := st.ResolvedDirs()
	if wd != dir {
		t.Fatalf("work_dir='./' 应解析为运行期工作目录 %q，实际 %q", dir, wd)
	}
	if ld != filepath.Join(dir, "logs") {
		t.Fatalf("log_dir='logs' 应解析为 %q，实际 %q", filepath.Join(dir, "logs"), ld)
	}
	// 绝对 work_dir
	absWork := filepath.Join(dir, "data")
	st.UpdateBasic(map[string]any{"work_dir": absWork, "log_dir": "mylogs"})
	wd, ld = st.ResolvedDirs()
	if wd != absWork || ld != filepath.Join(absWork, "mylogs") {
		t.Fatalf("绝对 work_dir 解析不对: %q %q", wd, ld)
	}
	// UI 设置默认与持久化
	ui := st.UISettings()
	if ui["theme"] != "aurora" || ui["nav_open"] != "same" || ui["auto_bottom_idle_seconds"] != 60 || ui["log_highlight"] != true {
		t.Fatalf("UI 默认值不对: %v", ui)
	}
	if err := st.UpdateUISettings(map[string]any{"nav_open": "blank", "theme": "ocean-breeze"}, "2026-12-27T10:00:00Z"); err != nil {
		t.Fatalf("UpdateUISettings 失败: %v", err)
	}
	ui = st.UISettings()
	if ui["nav_open"] != "blank" || ui["theme"] != "ocean-breeze" || ui["updated_at"] != "2026-12-27T10:00:00Z" {
		t.Fatalf("UI 设置未持久化: %v", ui)
	}
	if _, err := os.Stat(filepath.Join(dir, "ui_settings.json")); err != nil {
		t.Fatalf("ui_settings.json 应写入工作目录: %v", err)
	}
	// 损坏的 ui_settings 回退默认
	os.WriteFile(filepath.Join(dir, "ui_settings.json"), []byte("{bad"), 0o644)
	if st.UISettings()["nav_open"] != "same" {
		t.Fatalf("损坏 ui_settings 应回退默认")
	}
}

func TestValidateRootPathsWithinWorkDir(t *testing.T) {
	dir := t.TempDir()
	env := Env{OS: "windows", SerialDeviceDefault: "COM5", WorkDir: dir}
	insideAbs := filepath.Join(dir, "exports", "nfs")
	outsideAbs, err := filepath.Abs(filepath.Join(dir, "..", "outside-root-"+filepath.Base(dir)))
	if err != nil {
		t.Fatalf("计算越界路径失败: %v", err)
	}
	// 工作目录内的绝对路径合法
	root := Defaults(env)
	sub(t, root, "nfs")["root"] = insideAbs
	if fe := Validate(root, env); fe != nil {
		t.Fatalf("工作目录内的绝对 root 应合法: %v", fe)
	}
	// 三个根目录字段：相对 ../ 与工作目录外绝对路径均拒绝
	for _, tc := range []struct {
		field, value, wantSub string
	}{
		{"nfs.root", "../outside", ".. 路径穿越"},
		{"nfs.root", outsideAbs, "必须位于工作目录内"},
		{"tftp.root", "../outside", ".. 路径穿越"},
		{"tftp.root", outsideAbs, "必须位于工作目录内"},
		{"share.root", "../outside", ".. 路径穿越"},
		{"share.root", outsideAbs, "必须位于工作目录内"},
	} {
		cfg := Defaults(env)
		sec := strings.SplitN(tc.field, ".", 2)[0]
		sub(t, cfg, sec)["root"] = tc.value
		fe := Validate(cfg, env)
		if fe == nil || fe.Field != tc.field || !strings.Contains(fe.Message, tc.wantSub) {
			t.Fatalf("%s=%q 期望字段错误含 %q，实际 %+v", tc.field, tc.value, tc.wantSub, fe)
		}
	}
}

func TestStoreRejectsRootPathEscape(t *testing.T) {
	st, dir := newTempStore(t)
	_, fe, err := st.UpdateSection("nfs", map[string]any{"root": "../outside"})
	if fe == nil || fe.Field != "nfs.root" || err != nil {
		t.Fatalf("UpdateSection nfs.root=../outside 应返回字段错误，实际 fe=%+v err=%v", fe, err)
	}
	if sub(t, st.Snapshot(), "nfs")["root"] != "share" {
		t.Fatalf("校验失败不应改动内存配置: %v", sub(t, st.Snapshot(), "nfs")["root"])
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "outside-"+filepath.Base(dir))); err == nil {
		t.Fatalf("越界目录不应被创建")
	}
	if _, fe, err := st.UpdateSection("nfs", map[string]any{"root": "exports"}); fe != nil || err != nil {
		t.Fatalf("工作目录内 root 应保存成功: fe=%+v err=%v", fe, err)
	}
}
