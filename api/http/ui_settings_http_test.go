package httpapi

import "testing"

func TestUISettingsAutoBottomIdleSeconds(t *testing.T) {
	s, store, _ := newStoreServer(t)
	h := s.Handler()

	code, body, _ := doReq(t, h, "GET", "/ui_settings", "", "")
	if code != 200 || body["auto_bottom_idle_seconds"] != float64(60) {
		t.Fatalf("/ui_settings 默认 auto_bottom_idle_seconds 应为 60: code=%d body=%v", code, body)
	}

	code, body, _ = doReq(t, h, "POST", "/ui_settings", `{"auto_bottom_idle_seconds":15}`, "application/json")
	if code != 200 || body["auto_bottom_idle_seconds"] != float64(15) || store.UISettings()["auto_bottom_idle_seconds"] != float64(15) {
		t.Fatalf("保存 auto_bottom_idle_seconds=15 失败: code=%d body=%v stored=%v", code, body, store.UISettings())
	}

	for _, bad := range []string{
		`{"auto_bottom_idle_seconds":-1}`,
		`{"auto_bottom_idle_seconds":3601}`,
		`{"auto_bottom_idle_seconds":1.5}`,
		`{"auto_bottom_idle_seconds":"15"}`,
	} {
		code, _, _ = doReq(t, h, "POST", "/ui_settings", bad, "application/json")
		if code != 400 {
			t.Fatalf("非法 auto_bottom_idle_seconds 应返回 400，实际 %d: %s", code, bad)
		}
	}
	if store.UISettings()["auto_bottom_idle_seconds"] != float64(15) {
		t.Fatalf("非法请求不应修改已保存值: %v", store.UISettings())
	}

	code, body, _ = doReq(t, h, "POST", "/ui_settings", `{"auto_bottom_idle_seconds":0}`, "application/json")
	if code != 200 || body["auto_bottom_idle_seconds"] != float64(0) || store.UISettings()["auto_bottom_idle_seconds"] != float64(0) {
		t.Fatalf("auto_bottom_idle_seconds=0 应接受并关闭空闲回底: code=%d body=%v stored=%v", code, body, store.UISettings())
	}
}

func TestUISettingsLogHighlight(t *testing.T) {
	s, store, _ := newStoreServer(t)
	h := s.Handler()
	code, body, _ := doReq(t, h, "GET", "/ui_settings", "", "")
	if code != 200 || body["log_highlight"] != true {
		t.Fatalf("/ui_settings 默认 log_highlight 应为 true: code=%d body=%v", code, body)
	}
	code, body, _ = doReq(t, h, "POST", "/ui_settings", `{"log_highlight":false}`, "application/json")
	if code != 200 || body["log_highlight"] != false || store.UISettings()["log_highlight"] != false {
		t.Fatalf("保存 log_highlight=false 失败: code=%d body=%v stored=%v", code, body, store.UISettings())
	}
	for _, bad := range []string{`{"log_highlight":"false"}`, `{"log_highlight":1}`, `{"log_highlight":null}`} {
		code, _, _ = doReq(t, h, "POST", "/ui_settings", bad, "application/json")
		if code != 400 {
			t.Fatalf("非法 log_highlight 应返回 400，实际 %d: %s", code, bad)
		}
	}
	if store.UISettings()["log_highlight"] != false {
		t.Fatalf("非法请求不应修改已保存值: %v", store.UISettings())
	}
	code, body, _ = doReq(t, h, "POST", "/ui_settings", `{"log_highlight":true}`, "application/json")
	if code != 200 || body["log_highlight"] != true || store.UISettings()["log_highlight"] != true {
		t.Fatalf("恢复 log_highlight=true 失败: code=%d body=%v stored=%v", code, body, store.UISettings())
	}
}
