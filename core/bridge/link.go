package bridge

import (
	"errors"
	"fmt"
	"ssh-bridge-v5/platform/common"
	"time"
)

// LinkUpdate 是 POST /channel/configure 对 SSH Link 的运行期更新字段。
type LinkUpdate struct {
	Timestamp      *bool
	Encoding       *string
	Discoverable   *bool
	Term           *string
	Width          *int
	Height         *int
	ConnectTimeout *float64
	Keepalive      *int
	TargetUsername *string
	TargetPassword *string
}

// linkPort 把 LinkSession 适配为 common.SerialPort，复用 RX/TX 线程与队列。
type linkPort struct {
	s *LinkSession
}

func (p *linkPort) Read(b []byte, timeout time.Duration) (int, error)  { return p.s.Read(b, timeout) }
func (p *linkPort) Write(b []byte, timeout time.Duration) (int, error) { return p.s.Write(b, timeout) }
func (p *linkPort) SetLine(dtr, rts *bool) error                       { return errors.New("not a serial channel") }
func (p *linkPort) SendBreak() error                                   { return errors.New("not a serial channel") }
func (p *linkPort) ModemLines() (common.ModemLines, error) {
	return common.ModemLines{}, errors.New("not a serial channel")
}
func (p *linkPort) ErrorCounters() (common.SerialErrors, bool) { return common.SerialErrors{}, false }
func (p *linkPort) Close() error                               { return p.s.Close() }
func (p *linkPort) Size() (int, int)                           { return p.s.Size() }
func (p *linkPort) Resize(cols, rows int) error                { return p.s.Resize(cols, rows) }

// IsLink 返回通道是否为 SSH Link。
func (c *SerialChannel) IsLink() bool { return c.specSnapshot().IsLink }

func (c *SerialChannel) isLink() bool { return c.IsLink() }

func (c *SerialChannel) openLinkPort(spec SerialSpec) (common.SerialPort, error) {
	if spec.TargetHost == "" {
		return nil, errors.New("target_host required")
	}
	sess, err := DialLink(LinkOptions{
		Host:            spec.TargetHost,
		Port:            spec.TargetPort,
		Username:        spec.TargetUser,
		Password:        spec.TargetPassword,
		Term:            spec.Term,
		Width:           spec.Width,
		Height:          spec.Height,
		ConnectTimeout:  time.Duration(spec.ConnectTimeout * float64(time.Second)),
		Keepalive:       spec.Keepalive,
		OnKeepaliveFail: func() { c.keepaliveFailures.Add(1) },
	})
	if err != nil {
		return nil, err
	}
	return &linkPort{s: sess}, nil
}

func (c *SerialChannel) linkStatus() map[string]any {
	spec := c.specSnapshot()
	st := c.stateSnapshot()
	diskActive, diskPath, diskDropped := c.DiskState()
	nextMs := int64(0)
	if !st.nextRetry.IsZero() && st.nextRetry.After(c.now()) {
		nextMs = st.nextRetry.Sub(c.now()).Milliseconds()
	}
	w, h := st.width, st.height
	if w <= 0 {
		w = spec.Width
	}
	if h <= 0 {
		h = spec.Height
	}
	return map[string]any{
		"name":             c.name,
		"board_name":       c.name, // V4 兼容别名（老 CLI 通过 /status?link=...&view=agent 读取）
		"type":             TypeSSH,
		"channel_type":     ChannelLink,
		"running":          st.running,
		"connected":        st.connected,
		"shell_connected":  st.connected, // V4 兼容别名
		"want_open":        st.wantOpen,
		"discoverable":     spec.Discoverable,
		"target_host":      spec.TargetHost,
		"target_port":      spec.TargetPort,
		"target_username":  spec.TargetUser,
		"term":             spec.Term,
		"connect_timeout":  spec.ConnectTimeout,
		"keepalive":        spec.Keepalive,
		"timestamp":        spec.Timestamp,
		"log_enabled":      spec.LogEnabled,
		"log_disk_active":  diskActive,
		"log_disk_path":    diskPath,
		"log_disk_dropped": diskDropped,
		"log_bytes":        len(c.ring.ReadView(false)),
		"rx_bytes":         st.rxBytes,
		"tx_bytes":         st.txBytes,
		"last_rx_at":       formatTimeOrNil(st.lastRxAt),
		"pending_commands": c.q.PendingCommands(),
		"encoding":         spec.Encoding,
		"view_abs":         c.ring.ViewAbs(),
		"epoch":            c.ring.Epoch(),
		"width":            w,
		"height":           h,
		"last_shell_error": st.lastErr,
		"reconnect_count":  st.reconnects,
		"reconnects":       st.reconnects,
		"auth_failures":    c.authFailures.Load(),
		"next_retry_ms":    nextMs,
		"agent_lock":       nil,
	}
}

func (c *SerialChannel) linkStats() map[string]any {
	st := c.stateSnapshot()
	var connectedSince any
	if st.connected && !st.connectedSince.IsZero() {
		connectedSince = formatTimeOrNil(st.connectedSince)
	}
	return map[string]any{
		"ok":                  true,
		"board":               c.name,
		"channel_type":        ChannelLink,
		"type":                TypeSSH,
		"connected":           st.connected,
		"connected_since":     connectedSince,
		"rx_bytes":            st.rxBytes,
		"tx_bytes":            st.txBytes,
		"tx_queue_bytes":      c.q.Len(),
		"tx_queue_high_water": c.q.HighWater(),
		"last_rx_at":          formatTimeOrNil(st.lastRxAt),
		"last_tx_at":          formatTimeOrNil(st.lastTxAt),
		"reconnects":          st.reconnects,
		"connect_failures":    st.connectFailures,
		"write_errors":        st.writeErrors,
		"serial":              nil,
		"ssh": map[string]any{
			"auth_failures":      c.authFailures.Load(),
			"keepalive_failures": c.keepaliveFailures.Load(),
		},
	}
}

// resizeLinkActual 把实际 PTY 尺寸下发到已连接的 Link；未连接返回 ErrNotRunning。
func (c *SerialChannel) resizeLinkActual(cols, rows int) error {
	if cols < 1 {
		cols = 1
	} else if cols > 500 {
		cols = 500
	}
	if rows < 1 {
		rows = 1
	} else if rows > 300 {
		rows = 300
	}
	c.stateMu.Lock()
	p := c.st.port
	connected := c.st.connected && !c.st.closed && c.st.running
	c.stateMu.Unlock()
	if !connected || p == nil {
		return ErrNotRunning
	}
	lp, ok := p.(*linkPort)
	if !ok {
		return ErrNotRunning
	}
	if err := lp.Resize(cols, rows); err != nil {
		return err
	}
	c.stateMu.Lock()
	c.st.width, c.st.height = cols, rows
	c.stateMu.Unlock()
	c.specMu.Lock()
	c.spec.Width, c.spec.Height = cols, rows
	c.specMu.Unlock()
	return nil
}

// ResizeLink 实现 POST /resize 的 SSH Link 语义：
// 客户端原始视口 cols≥1、rows≥1 夹紧（cols≤500, rows≤300）；开启时间戳时实际列 max(20, cols-13)。
func (c *SerialChannel) ResizeLink(cols, rows int, timestampOn bool) (int, int, error) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	clampInt := func(v, lo, hi int) int {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	cols = clampInt(cols, 1, 500)
	rows = clampInt(rows, 1, 300)
	actualCols := cols
	if timestampOn {
		actualCols = cols - 13
		if actualCols < 20 {
			actualCols = 20
		}
	}
	if err := c.resizeLinkActual(actualCols, rows); err != nil {
		return 0, 0, err
	}
	return actualCols, rows, nil
}

// ValidateLinkUpdate 校验 LinkUpdate 字段范围（400 参数错误统一映射）。
func ValidateLinkUpdate(upd LinkUpdate) error {
	if upd.Encoding != nil && !validEncoding(*upd.Encoding) {
		return fmt.Errorf("%w: invalid encoding (utf-8/gbk/latin1)", ErrBadParam)
	}
	if upd.Width != nil && (*upd.Width < 20 || *upd.Width > 500) {
		return fmt.Errorf("%w: width must be 20-500", ErrBadParam)
	}
	if upd.Height != nil && (*upd.Height < 5 || *upd.Height > 300) {
		return fmt.Errorf("%w: height must be 5-300", ErrBadParam)
	}
	if upd.ConnectTimeout != nil && (*upd.ConnectTimeout < 0.1 || *upd.ConnectTimeout > 3600) {
		return fmt.Errorf("%w: connect_timeout must be 0.1-3600", ErrBadParam)
	}
	if upd.Keepalive != nil && (*upd.Keepalive < 0 || *upd.Keepalive > 86400) {
		return fmt.Errorf("%w: keepalive must be 0-86400", ErrBadParam)
	}
	if upd.Term != nil && *upd.Term == "" {
		return fmt.Errorf("%w: invalid term", ErrBadParam)
	}
	return nil
}

// ApplyLinkUpdate 把已校验的 LinkUpdate 写入规格副本（不触发动作）。
func ApplyLinkUpdate(spec *SerialSpec, upd LinkUpdate) {
	if upd.Timestamp != nil {
		spec.Timestamp = *upd.Timestamp
	}
	if upd.Encoding != nil {
		spec.Encoding = *upd.Encoding
	}
	if upd.Discoverable != nil {
		spec.Discoverable = *upd.Discoverable
	}
	if upd.Term != nil {
		spec.Term = *upd.Term
	}
	if upd.Width != nil {
		spec.Width = *upd.Width
	}
	if upd.Height != nil {
		spec.Height = *upd.Height
	}
	if upd.ConnectTimeout != nil {
		spec.ConnectTimeout = *upd.ConnectTimeout
	}
	if upd.Keepalive != nil {
		spec.Keepalive = *upd.Keepalive
	}
	if upd.TargetUsername != nil {
		spec.TargetUser = *upd.TargetUsername
	}
	if upd.TargetPassword != nil {
		spec.TargetPassword = *upd.TargetPassword
	}
}

// ConfigureLink 应用 POST /channel/configure 的 SSH Link 字段（运行期，不写配置）。
func (c *SerialChannel) ConfigureLink(upd LinkUpdate) error {
	if !c.IsLink() {
		return ErrNotSerial
	}
	if err := ValidateLinkUpdate(upd); err != nil {
		return err
	}
	old := c.specSnapshot()
	credChanged := (upd.TargetUsername != nil && *upd.TargetUsername != old.TargetUser) ||
		(upd.TargetPassword != nil && *upd.TargetPassword != old.TargetPassword)
	c.specMu.Lock()
	ApplyLinkUpdate(&c.spec, upd)
	c.tsOn.Store(c.spec.Timestamp)
	newW, newH := c.spec.Width, c.spec.Height
	c.specMu.Unlock()
	if credChanged {
		_ = c.Reconnect()
	} else if upd.Width != nil || upd.Height != nil {
		_ = c.resizeLinkActual(newW, newH)
	}
	return nil
}

// LinkSpec 返回 SSH Link 的可读规格快照（测试/诊断用）。
func (c *SerialChannel) LinkSpec() SerialSpec { return c.specSnapshot() }
