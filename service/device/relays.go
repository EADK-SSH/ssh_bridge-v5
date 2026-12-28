package device

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ssh-bridge-v5/platform/common"
)

// 继电器逻辑/线电平协议常量（§10.2）。
const (
	relayFrameHeader = 0xA0
	relayMinPostMs   = 100
)

// RelayConfig 是单个继电器的运行期配置。
type RelayConfig struct {
	Name           string
	Enable         bool
	Port           string
	LinuxPort      string
	Channels       int
	BaudRate       int
	IOInverted     bool
	PolarityInv    bool
	PostWriteDelay int
	Raw            map[string]any
	EffectivePort  string
	EffectiveBaud  int
}

// ParseRelay 从配置条目解析继电器。
func ParseRelay(name string, m map[string]any, osName string) RelayConfig {
	rc := RelayConfig{Name: name, Raw: m}
	rc.Enable = boolField(m, "enable", true)
	rc.Port = strField(m, "port", "")
	rc.LinuxPort = strField(m, "linux_port", "")
	winPort := strField(m, "windows_port", "")
	rc.Channels = intField(m, "relay_channels", 1)
	if rc.Channels < 1 {
		rc.Channels = 1
	}
	if rc.Channels > 16 {
		rc.Channels = 16
	}
	rc.BaudRate = intField(m, "baudrate", 9600)
	rc.IOInverted = boolField(m, "io_inverted", false)
	rc.PolarityInv = boolField(m, "polarity_inverted", false)
	rc.PostWriteDelay = intField(m, "post_write_delay_ms", 100)
	if rc.PostWriteDelay < 0 {
		rc.PostWriteDelay = 0
	}
	if osName == "linux" {
		rc.EffectivePort = firstNonEmptyStr(rc.LinuxPort, rc.Port, winPort)
		switch rc.BaudRate {
		case 9600, 19200, 38400, 57600, 115200:
			rc.EffectiveBaud = rc.BaudRate
		default:
			rc.EffectiveBaud = 9600
		}
	} else {
		rc.EffectivePort = firstNonEmptyStr(winPort, rc.Port, rc.LinuxPort)
		rc.EffectiveBaud = rc.BaudRate
		if rc.EffectiveBaud <= 0 {
			rc.EffectiveBaud = 9600
		}
	}
	return rc
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// RelayConfigs 从配置根快照读取全部继电器（按名称排序由调用方处理）。
func RelayConfigs(root map[string]any, osName string) map[string]RelayConfig {
	out := map[string]RelayConfig{}
	sec, _ := root["relays"].(map[string]any)
	for name, v := range sec {
		if m, ok := v.(map[string]any); ok {
			out[name] = ParseRelay(name, m, osName)
		}
	}
	return out
}

// ControlError 是继电器可读错误（也用于按钮执行结果）。
type ControlError struct{ Msg string }

func (e *ControlError) Error() string { return e.Msg }

func ctlErr(format string, args ...any) error {
	return &ControlError{Msg: fmt.Sprintf(format, args...)}
}

// RelayFrame 构造 4 字节帧 [A0, channel, value, checksum]。
func RelayFrame(channel int, logicalOn, inverted bool) []byte {
	val := byte(0)
	if logicalOn {
		val = 1
	}
	if inverted {
		val ^= 1
	}
	ch := byte(channel)
	sum := byte((relayFrameHeader + int(ch) + int(val)) & 0xFF)
	return []byte{relayFrameHeader, ch, val, sum}
}

// RelayController 串行化同一继电器的动作（不同继电器可并行）。
type RelayController struct {
	provider common.SerialProvider
	osName   string
	mu       sync.Mutex
	locks    map[string]*sync.Mutex
}

// NewRelayController 创建控制器。
func NewRelayController(provider common.SerialProvider, osName string) *RelayController {
	return &RelayController{provider: provider, osName: osName, locks: map[string]*sync.Mutex{}}
}

func (rc *RelayController) lockFor(name string) *sync.Mutex {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	m, ok := rc.locks[name]
	if !ok {
		m = &sync.Mutex{}
		rc.locks[name] = m
	}
	return m
}

func (rc *RelayController) writeFrame(cfg RelayConfig, channel int, logicalOn, inverted bool) error {
	if rc.provider == nil {
		return ctlErr("relay serial provider not configured")
	}
	if cfg.EffectivePort == "" {
		return ctlErr("relay port not configured")
	}
	port, err := rc.provider.Open(common.SerialParams{
		Path:        cfg.EffectivePort,
		BaudRate:    cfg.EffectiveBaud,
		DataBits:    8,
		Parity:      common.ParityNone,
		StopBits:    common.Stop1,
		FlowControl: common.FlowNone,
		DTR:         rc.osName == "windows",
		RTS:         rc.osName == "windows",
	})
	if err != nil {
		return ctlErr("relay port open failed: %v", err)
	}
	defer func() { _ = port.Close() }()
	frame := RelayFrame(channel, logicalOn, inverted)
	n, werr := port.Write(frame, 2*time.Second)
	if werr != nil || n != len(frame) {
		if werr == nil {
			werr = errors.New("short write")
		}
		return ctlErr("relay write failed: %v", werr)
	}
	delay := cfg.PostWriteDelay
	if delay < relayMinPostMs {
		delay = relayMinPostMs
	}
	time.Sleep(time.Duration(delay) * time.Millisecond)
	return nil
}

// RelayOp 执行一次继电器动作（on/off/pulse），按钮级极性覆盖（hasPolarity）优先。
func (rc *RelayController) RelayOp(all map[string]RelayConfig, name string, channel int, mode string, holdSeconds float64, hasPolarity, buttonPolarity bool) error {
	cfg, ok := all[name]
	if !ok {
		return ctlErr("relay '%s' not found", name)
	}
	if !cfg.Enable {
		return ctlErr("relay '%s' disabled", name)
	}
	if channel < 1 || channel > cfg.Channels {
		return ctlErr("channel out of range")
	}
	if cfg.EffectivePort == "" {
		return ctlErr("relay port not configured")
	}
	ioInv := cfg.IOInverted || cfg.PolarityInv
	mu := rc.lockFor(name)
	mu.Lock()
	defer mu.Unlock()
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on", "hold_on":
		// 与 v4 一致：on/off 只受继电器级 io_inverted 影响，按钮级 polarity_inverted 仅用于 pulse。
		return rc.writeFrame(cfg, channel, true, ioInv)
	case "off", "hold_off":
		return rc.writeFrame(cfg, channel, false, ioInv)
	default: // pulse
		if holdSeconds <= 0 {
			holdSeconds = 1.0
		}
		// 与 v4 relay_ctrl_pulse 一致：先发脉冲线电平（io_inverted XOR 按钮 polarity_inverted）
		// 并保持 hold_seconds，再回到相反的稳态线电平。默认极性为先 0 后 1；
		// 反相/按钮极性覆盖时为先 1 后 0。具体触点是接电源、接 RESET 还是接其它按键，
		// 由外部接线和用户配置决定，本工具只保证按配置输出触点闭合/释放序列。
		pulsePol := false
		if hasPolarity {
			pulsePol = buttonPolarity
		}
		pulseWire := ioInv != pulsePol
		if err := rc.writeFrame(cfg, channel, false, pulseWire); err != nil {
			return err
		}
		time.Sleep(time.Duration(holdSeconds * float64(time.Second)))
		return rc.writeFrame(cfg, channel, false, !pulseWire)
	}
}

// RelaysFromRoot 辅助：按名称从快照取继电器配置。
func RelaysFromRoot(store interface{ Snapshot() map[string]any }, osName string) map[string]RelayConfig {
	if store == nil {
		return map[string]RelayConfig{}
	}
	return RelayConfigs(store.Snapshot(), osName)
}
