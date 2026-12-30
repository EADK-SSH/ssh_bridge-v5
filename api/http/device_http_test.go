package httpapi

import (
	"strings"
	"testing"
	"time"

	"ssh-bridge-v5/platform/common"
	"ssh-bridge-v5/service/device"
)

type capRelayPort struct {
	p *capRelayProvider
}

func (c *capRelayPort) Read([]byte, time.Duration) (int, error) { return 0, nil }
func (c *capRelayPort) Write(b []byte, _ time.Duration) (int, error) {
	c.p.frames = append(c.p.frames, b...)
	return len(b), nil
}
func (c *capRelayPort) SetLine(dtr, rts *bool) error           { return nil }
func (c *capRelayPort) SendBreak() error                       { return nil }
func (c *capRelayPort) ModemLines() (common.ModemLines, error) { return common.ModemLines{}, nil }
func (c *capRelayPort) ErrorCounters() (common.SerialErrors, bool) {
	return common.SerialErrors{}, false
}
func (c *capRelayPort) Close() error { return nil }

type capRelayProvider struct {
	frames []byte
	paths  []string
}

func (c *capRelayProvider) Open(p common.SerialParams) (common.SerialPort, error) {
	c.paths = append(c.paths, p.Path)
	return &capRelayPort{p: c}, nil
}
func (c *capRelayProvider) EnumPorts() []common.PortInfo { return nil }

func hexFrames(b []byte) string {
	const h = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, x := range b {
		out = append(out, h[x>>4], h[x&0x0f])
	}
	return string(out)
}

func TestRelayAPIConfigNotPollutedAndDirectTestWorks(t *testing.T) {
	s, store, _ := newStoreServer(t)
	prov := &capRelayProvider{}
	s.device = device.New(device.Options{
		OSName:         "windows",
		Provider:       prov,
		ConfigSnapshot: store.Snapshot,
	})
	h := s.Handler()

	code, resp, _ := doReq(t, h, "POST", "/relays",
		`{"op":"add","name":"24V","config":{"enable":true,"windows_port":"COM3","port":"","linux_port":"","relay_channels":2,"baudrate":9600,"post_write_delay_ms":0}}`,
		"application/json")
	if code != 200 || resp["ok"] != true {
		t.Fatalf("add relay failed: %d %v", code, resp)
	}
	rawRelay := func() map[string]any {
		relays, _ := store.Snapshot()["relays"].(map[string]any)
		m, _ := relays["24V"].(map[string]any)
		return m
	}
	entry := rawRelay()
	for _, forbidden := range []string{"op", "config", "name"} {
		if _, exists := entry[forbidden]; exists {
			t.Fatalf("relay config must not persist request field %q: %v", forbidden, entry)
		}
	}
	if entry["windows_port"] != "COM3" {
		t.Fatalf("windows_port=%v want COM3", entry["windows_port"])
	}

	// 保存时保留原字段、清理旧版本可能残留的 op/config，并允许 v4 设备路径写法。
	code, resp, _ = doReq(t, h, "POST", "/relays",
		`{"op":"set","name":"24V","config":{"windows_port":"\\Device\\COM3"}}`, "application/json")
	if code != 200 {
		t.Fatalf("set relay failed: %d %v", code, resp)
	}
	entry = rawRelay()
	if entry["windows_port"] != `\Device\COM3` || entry["relay_channels"] != float64(2) || entry["enable"] != true {
		t.Fatalf("set relay did not merge fields: %v", entry)
	}
	for _, forbidden := range []string{"op", "config", "name"} {
		if _, exists := entry[forbidden]; exists {
			t.Fatalf("set relay must clean request field %q: %v", forbidden, entry)
		}
	}

	// windows_port 进入统一 schema 校验。
	code, resp, _ = doReq(t, h, "POST", "/relays",
		`{"op":"set","name":"24V","config":{"windows_port":123}}`, "application/json")
	if code != 400 || resp["field"] != "relays.24V.windows_port" {
		t.Fatalf("invalid windows_port should be 400 field relays.24V.windows_port: %d %v", code, resp)
	}

	// 改回规范 COM 名后直测通道 2 闭合保持：验证 /relays op=test 打开正确端口并发出 A0 02 01 A3。
	code, resp, _ = doReq(t, h, "POST", "/relays",
		`{"op":"set","name":"24V","config":{"windows_port":"COM3"}}`, "application/json")
	if code != 200 {
		t.Fatalf("restore windows_port failed: %d %v", code, resp)
	}
	code, resp, _ = doReq(t, h, "POST", "/relays",
		`{"op":"test","name":"24V","channel":2,"mode":"on"}`, "application/json")
	if code != 200 || resp["ok"] != true {
		t.Fatalf("relay test on channel 2 failed: %d %v", code, resp)
	}
	if len(prov.paths) != 1 || prov.paths[0] != "COM3" {
		t.Fatalf("relay opened paths=%v want [COM3]", prov.paths)
	}
	if got := strings.ToLower(hexFrames(prov.frames)); got != "a00201a3" {
		t.Fatalf("relay frame=%s want a00201a3", got)
	}
}
