package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	"ssh-bridge-v5/platform/common"
)

type probeFakeProvider struct {
	*fakeProvider
	ports  []common.PortInfo
	states map[string]string
	probed []string
}

func (p *probeFakeProvider) EnumPorts() []common.PortInfo {
	return append([]common.PortInfo(nil), p.ports...)
}

func (p *probeFakeProvider) ProbePorts(devices []string) map[string]string {
	p.probed = append([]string(nil), devices...)
	out := make(map[string]string, len(devices))
	for _, dev := range devices {
		if st := p.states[dev]; st != "" {
			out[dev] = st
		} else {
			out[dev] = common.PortStateFree
		}
	}
	return out
}

func TestSerialPortsDefaultContractUnchanged(t *testing.T) {
	pp := &probeFakeProvider{fakeProvider: newFakeProvider(), ports: []common.PortInfo{
		{Device: "COM3", Path: `\Device\COM3`},
	}}
	m := NewManager(Options{Provider: pp, OS: "windows"})
	defer m.Close()
	ports := m.SerialPorts()
	b, err := json.Marshal(ports)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `[{"device":"COM3","path":"\\Device\\COM3"}]`; got != want {
		t.Fatalf("default /serial/ports JSON changed: got %s want %s", got, want)
	}
	if strings.Contains(string(b), "state") || strings.Contains(string(b), "channel") {
		t.Fatalf("default /serial/ports must not expose state/channel: %s", b)
	}
}

func TestSerialPortsWithStatusSelfProbeAndUnknown(t *testing.T) {
	fp := newFakeProvider()
	pp := &probeFakeProvider{
		fakeProvider: fp,
		ports: []common.PortInfo{
			{Device: "/dev/ttyS9", Path: "/dev/ttyS9"},     // 本实例通道 A 已打开
			{Device: "/dev/ttyUSB0", Path: "/dev/ttyUSB0"}, // 外部程序占用
			{Device: "/dev/ttyS1", Path: "/dev/ttyS1"},     // 空闲
			{Device: "/dev/ttyS2", Path: "/dev/ttyS2"},     // 未知
			{Device: "/dev/ttyS3", Path: "/dev/ttyS3"},     // 探测返回非法值 → unknown
		},
		states: map[string]string{
			"/dev/ttyUSB0": common.PortStateBusy,
			"/dev/ttyS1":   common.PortStateFree,
			"/dev/ttyS2":   common.PortStateUnknown,
			"/dev/ttyS3":   "bogus",
		},
	}
	m := NewManager(Options{Provider: pp, OS: "linux"})
	defer m.Close()
	m.ApplyConfig(boardSnap(map[string]any{"serial_device": "/dev/ttyS9", "baudrate": float64(115200)}))
	ch, err := m.SerialChannel("A")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "connected", func() bool { return ch.stateSnapshot().connected })

	ports := m.SerialPortsWithStatus()
	if len(ports) != 5 {
		t.Fatalf("ports=%d want 5", len(ports))
	}
	want := []struct{ state, channel string }{
		{common.PortStateBusy, "A"},
		{common.PortStateBusy, ""},
		{common.PortStateFree, ""},
		{common.PortStateUnknown, ""},
		{common.PortStateUnknown, ""},
	}
	for i, w := range want {
		if ports[i].State != w.state || ports[i].Channel != w.channel {
			t.Errorf("port %s: got state=%q channel=%q want state=%q channel=%q", ports[i].Device, ports[i].State, ports[i].Channel, w.state, w.channel)
		}
	}
	if len(pp.probed) != 5 {
		t.Fatalf("ProbePorts got devices %v", pp.probed)
	}
	// JSON 中 state/channel 正确出现且 channel 仅自占用时存在
	b, _ := json.Marshal(ports)
	if !strings.Contains(string(b), `"state":"busy","channel":"A"`) {
		t.Fatalf("self busy JSON missing channel: %s", b)
	}
	for i := 1; i < len(ports); i++ {
		if ports[i].Channel != "" {
			t.Fatalf("external/free port must not have channel: %+v", ports[i])
		}
	}
}

func TestSerialPortsWithStatusNoProviderProbeIsUnknown(t *testing.T) {
	fp := newFakeProvider()
	m := NewManager(Options{Provider: fp, OS: "linux"})
	defer m.Close()
	ports := m.SerialPortsWithStatus()
	if len(ports) != 1 || ports[0].State != common.PortStateUnknown || ports[0].Channel != "" {
		t.Fatalf("without probe support expected unknown, got %+v", ports)
	}
}

func TestWindowsSerialPathKeyMatching(t *testing.T) {
	m := NewManager(Options{OS: "windows"})
	for _, s := range []string{"COM7", "com7", `\\.\COM7`, `\\?\COM7`, `\Device\COM7`, "COM7:"} {
		if got := m.serialPathKey(s); got != "com7" {
			t.Errorf("serialPathKey(%q)=%q want com7", s, got)
		}
	}
}
