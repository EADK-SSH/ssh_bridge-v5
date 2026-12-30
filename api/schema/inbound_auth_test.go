package schema

import (
	"testing"
)

func applyInboundTestConfig(t *testing.T, st *Store, global string) {
	t.Helper()
	snap := st.Snapshot()
	def := snap["default"].(map[string]any)
	def["password"] = global
	def["http_port"] = 18081
	snap["boards"] = map[string]any{
		"B_OWN":     map[string]any{"serial_device": "COM5", "password": "board-own"},
		"B_INHERIT": map[string]any{"serial_device": "COM5"},
		"B_EMPTY":   map[string]any{"serial_device": "COM5", "password": ""},
	}
	snap["ssh"] = map[string]any{
		"L_OWN":         map[string]any{"target_host": "127.0.0.1", "password": "link-own", "target_password": "outbound-own"},
		"L_INHERIT":     map[string]any{"target_host": "127.0.0.1", "target_password": "outbound-only"},
		"L_TARGET_ONLY": map[string]any{"target_host": "127.0.0.1", "target_password": "outbound-only-2"},
		"L_EMPTY":       map[string]any{"target_host": "127.0.0.1", "password": "", "target_password": "outbound-only-3"},
	}
	if _, fe, err := st.ReplaceFull(snap); fe != nil || err != nil {
		t.Fatalf("ReplaceFull 失败: fe=%v err=%v", fe, err)
	}
}

func TestInboundSSHAuthPrecedence(t *testing.T) {
	st, err := NewStore(t.TempDir(), testEnv())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	applyInboundTestConfig(t, st, "global-pass")

	want := map[string]string{
		"B_OWN":         "board-own",
		"B_INHERIT":     "global-pass",
		"B_EMPTY":       "global-pass",
		"L_OWN":         "link-own",
		"L_INHERIT":     "global-pass",
		"L_TARGET_ONLY": "global-pass",
		"L_EMPTY":       "global-pass",
	}
	for user, expected := range want {
		got, exists := st.InboundSSHAuth(user)
		if !exists || got != expected {
			t.Fatalf("InboundSSHAuth(%q) = (%q,%v)，期望 (%q,true)", user, got, exists, expected)
		}
	}
	if _, exists := st.InboundSSHAuth("UNKNOWN"); exists {
		t.Fatalf("未知通道不应存在")
	}
	if _, exists := st.InboundSSHAuth(""); exists {
		t.Fatalf("空用户名不应存在")
	}

	// 全局密码也清空后：没设独立密码的通道变免密，独立密码仍保留。
	applyInboundTestConfig(t, st, "")
	wantEmpty := map[string]string{
		"B_OWN":         "board-own",
		"B_INHERIT":     "",
		"B_EMPTY":       "",
		"L_OWN":         "link-own",
		"L_INHERIT":     "",
		"L_TARGET_ONLY": "",
		"L_EMPTY":       "",
	}
	for user, expected := range wantEmpty {
		got, exists := st.InboundSSHAuth(user)
		if !exists || got != expected {
			t.Fatalf("无全局密码时 InboundSSHAuth(%q) = (%q,%v)，期望 (%q,true)", user, got, exists, expected)
		}
	}
}

func TestInboundSSHLinkPasswordIndependentOfTargetPassword(t *testing.T) {
	st, err := NewStore(t.TempDir(), testEnv())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	snap := st.Snapshot()
	snap["default"].(map[string]any)["password"] = ""
	snap["ssh"] = map[string]any{
		"ONLY_OUTBOUND": map[string]any{"target_host": "127.0.0.1", "target_password": "only-outbound"},
	}
	if _, fe, err := st.ReplaceFull(snap); fe != nil || err != nil {
		t.Fatalf("ReplaceFull 失败: fe=%v err=%v", fe, err)
	}
	got, exists := st.InboundSSHAuth("ONLY_OUTBOUND")
	if !exists || got != "" {
		t.Fatalf("仅配置 target_password 时入站应免密，实际 (%q,%v)", got, exists)
	}
	// 出站密码仍保存在配置中，不被入站链消费或清空。
	entry := st.Section("ssh")["ONLY_OUTBOUND"].(map[string]any)
	if entry["target_password"] != "only-outbound" {
		t.Fatalf("target_password 不应被改写: %v", entry)
	}
}
