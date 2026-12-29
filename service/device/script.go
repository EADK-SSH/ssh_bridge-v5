package device

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/keys"
)

// scriptMark 是脚本独立游标 {epoch, seen}。
type scriptMark struct {
	Epoch uint32
	Seen  uint64
}

// scriptEnv 是单次脚本执行的上下文。
type scriptEnv struct {
	ctx      context.Context
	svc      *Service
	ch       *bridge.SerialChannel
	channel  string
	button   Button
	deadline time.Time
	out      limitedBuffer
}

func newScriptEnv(ctx context.Context, svc *Service, ch *bridge.SerialChannel, channel string, b Button) *scriptEnv {
	env := &scriptEnv{ctx: ctx, svc: svc, ch: ch, channel: channel, button: b, deadline: time.Now().Add(svc.scriptLimit)}
	env.out.limit = MaxOutputBytes
	return env
}

func (e *scriptEnv) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(&e.out, format, args...)
}

func (e *scriptEnv) remaining() time.Duration {
	return time.Until(e.deadline)
}

func (e *scriptEnv) checkDeadline() error {
	select {
	case <-e.ctx.Done():
		return fmt.Errorf("script timeout")
	default:
	}
	if time.Now().After(e.deadline) {
		return fmt.Errorf("script timeout")
	}
	return nil
}

// sleep 检查截止时间并睡眠（ms 已被调用方夹紧）。
func (e *scriptEnv) sleep(ms int) error {
	if ms < 0 {
		ms = 0
	}
	if ms > 120000 {
		ms = 120000
	}
	if err := e.checkDeadline(); err != nil {
		return err
	}
	if ms == 0 {
		return nil
	}
	d := time.Duration(ms) * time.Millisecond
	if rem := e.remaining(); d > rem {
		d = rem
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-e.ctx.Done():
		return fmt.Errorf("script timeout")
	case <-t.C:
	}
	return e.checkDeadline()
}

func (e *scriptEnv) writeRaw(s string) error {
	if err := e.checkDeadline(); err != nil {
		return err
	}
	if e.ch == nil {
		return fmt.Errorf("channel not found")
	}
	if e.ch.Closed() {
		return fmt.Errorf("channel closed")
	}
	if err := e.ch.WriteBytes([]byte(s)); err != nil {
		return err
	}
	return nil
}

func (e *scriptEnv) sendSingle(tok string) error {
	toks, err := keys.Parse(tok)
	if err != nil {
		return err
	}
	if len(toks) != 1 {
		return fmt.Errorf("send expects single key or character")
	}
	return e.writeRaw(string(toks[0]))
}

func (e *scriptEnv) sendKeysSeq(seq string) error {
	if len(seq) > 256 {
		seq = seq[:256]
	}
	toks, err := keys.Parse(seq)
	if err != nil {
		return err
	}
	if len(toks) == 0 {
		return fmt.Errorf("keys is required")
	}
	if len(toks) > keys.MaxTokens {
		return fmt.Errorf("too many key tokens (max %d)", keys.MaxTokens)
	}
	for _, t := range toks {
		if err := e.writeRaw(string(t)); err != nil {
			return err
		}
	}
	return nil
}

func (e *scriptEnv) sendKeysLoop(seq string, duration, interval float64) (int, error) {
	if len(seq) > 256 {
		seq = seq[:256]
	}
	toks, err := keys.Parse(seq)
	if err != nil {
		return 0, err
	}
	if len(toks) == 0 {
		return 0, fmt.Errorf("keys is required")
	}
	if len(toks) > keys.MaxTokens {
		return 0, fmt.Errorf("too many key tokens (max %d)", keys.MaxTokens)
	}
	if duration < 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		duration = 7.0
	}
	if interval < 0 || math.IsNaN(interval) || math.IsInf(interval, 0) {
		interval = 0.1
	}
	start := time.Now()
	dur := time.Duration(duration * float64(time.Second))
	iv := time.Duration(interval * float64(time.Second))
	sent := 0
loop:
	for {
		for i, t := range toks {
			if err := e.checkDeadline(); err != nil {
				return sent, err
			}
			if err := e.writeRaw(string(t)); err != nil {
				return sent, err
			}
			sent++
			stopNow := false
			if i == len(toks)-1 && time.Since(start) >= dur {
				stopNow = true
			}
			if stopNow {
				break loop
			}
			if iv > 0 {
				time.Sleep(iv)
			}
		}
	}
	return sent, nil
}

func (e *scriptEnv) mark() scriptMark {
	if e.ch == nil {
		return scriptMark{}
	}
	r := e.ch.Ring()
	return scriptMark{Epoch: r.Epoch(), Seen: r.Total()}
}

func (e *scriptEnv) readSince(m scriptMark) string {
	if e.ch == nil {
		return ""
	}
	cur, err := e.ch.LogCursor(m.Seen, m.Epoch)
	if err != nil {
		return ""
	}
	return decodeText(cur.Data)
}

func decodeText(b []byte) string {
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

func (e *scriptEnv) readFromPos(pos *scriptMark) (string, error) {
	if e.ch == nil {
		return "", fmt.Errorf("channel not found")
	}
	cur, err := e.ch.LogCursor(pos.Seen, pos.Epoch)
	if err != nil {
		return "", err
	}
	if !cur.EpochOK || cur.Truncated {
		// 环被软清/覆盖：跳到当前有效区，继续读后续新数据
		pos.Seen = cur.Total
		pos.Epoch = cur.Epoch
		return decodeText(cur.Data), nil
	}
	pos.Seen = cur.Total
	pos.Epoch = cur.Epoch
	return decodeText(cur.Data), nil
}

// waitMark 等待新输出包含 needle（区分大小写，与 Lua API 一致）。
func (e *scriptEnv) waitMark(m scriptMark, needle string, timeout float64) (string, bool, error) {
	if e.ch == nil {
		return "", false, fmt.Errorf("channel not found")
	}
	if timeout < 0 || math.IsNaN(timeout) || math.IsInf(timeout, 0) {
		timeout = 5.0
	}
	pos := m
	acc := ""
	end := time.Now().Add(time.Duration(timeout * float64(time.Second)))
	for {
		if err := e.checkDeadline(); err != nil {
			return acc, false, err
		}
		part, err := e.readFromPos(&pos)
		if err != nil {
			return acc, false, err
		}
		if part != "" {
			acc += part
			if needle != "" && strings.Contains(acc, needle) {
				return acc, true, nil
			}
		}
		if time.Now().After(end) {
			return acc, false, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitIdle 收到首字节后静默 idle_ms 返回累积文本；超时返回 false。
func (e *scriptEnv) waitIdle(m scriptMark, idleMs int, timeout float64) (string, bool, error) {
	if e.ch == nil {
		return "", false, fmt.Errorf("channel not found")
	}
	if idleMs < 20 {
		idleMs = 20
	}
	if idleMs > 60000 {
		idleMs = 60000
	}
	if timeout < 0 || math.IsNaN(timeout) || math.IsInf(timeout, 0) {
		timeout = 5.0
	}
	pos := m
	acc := ""
	var lastByte time.Time
	end := time.Now().Add(time.Duration(timeout * float64(time.Second)))
	for {
		if err := e.checkDeadline(); err != nil {
			return acc, false, err
		}
		part, err := e.readFromPos(&pos)
		if err != nil {
			return acc, false, err
		}
		if part != "" {
			acc += part
			lastByte = time.Now()
		}
		if !lastByte.IsZero() && time.Since(lastByte) >= time.Duration(idleMs)*time.Millisecond {
			return acc, true, nil
		}
		if time.Now().After(end) {
			return acc, false, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *scriptEnv) clearLog() int {
	if e.ch != nil {
		_, _, _ = e.ch.LogClear()
	}
	return 1
}

// tailRecent 返回最近 4KiB 文本（用于 login 提示符可能已存在于当前屏幕）。
func (e *scriptEnv) tailRecent() string {
	if e.ch == nil {
		return ""
	}
	snap := e.ch.RingTailSnapshot()
	data := snap.Data
	if len(data) > 4096 {
		data = data[len(data)-4096:]
	}
	return decodeText(data)
}

func (e *scriptEnv) findAction(id string) (Button, error) {
	root := e.svc.Snapshot()
	if root == nil {
		return Button{}, fmt.Errorf("action '%s' not found", id)
	}
	for _, sec := range []string{"boards", "ssh"} {
		m, _ := root[sec].(map[string]any)
		entry, ok := m[e.channel].(map[string]any)
		if !ok {
			continue
		}
		btns, _, _ := ExtractButtons(entry)
		for _, b := range btns {
			if b.ID == id {
				return b, nil
			}
		}
	}
	return Button{}, fmt.Errorf("action '%s' not found", id)
}

// runAction 执行同通道按钮（脚本内 action()）：禁止嵌套脚本，支持 relay/commands（含 host 命令）。
func (e *scriptEnv) runAction(id string) error {
	b, err := e.findAction(id)
	if err != nil {
		return err
	}
	switch b.Backend {
	case "script":
		return fmt.Errorf("action cannot nest script")
	case "relay":
		return e.svc.Relays.RelayOp(e.svc.RelaysSnapshot(), b.Relay, b.RelayChannel, b.Mode, b.HoldSeconds, b.HasPolarity, b.PolarityInverted)
	case "commands":
		if b.Run == "host" {
			// V4 兼容：action() 可触发 host 命令按钮（禁止嵌套 script，host 命令可被脚本编排）。
			for _, r := range e.svc.execHostCommands(e.ctx, b) {
				if !r.OK {
					return fmt.Errorf("host command failed: %s: %s", r.Cmd, r.Output)
				}
			}
			return nil
		}
		delay := b.DelayMs
		if delay < 0 {
			delay = 0
		}
		for _, cmd := range b.Commands {
			if _, err := e.ch.SendCommand(cmd, false); err != nil {
				return err
			}
			if err := e.sleep(delay); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("action '%s' not supported", id)
	}
}

// relayOp 执行脚本内 relay(name, ch, mode)。
func (e *scriptEnv) relayOp(name string, ch int, mode string) error {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m != "on" && m != "off" {
		return fmt.Errorf("relay mode must be on or off")
	}
	return e.svc.Relays.RelayOp(e.svc.RelaysSnapshot(), name, ch, m, 1.0, false, false)
}

// login 执行提示符驱动的安全登录（§10.4.2）：未识别 login: 不发密码，未出现 Password: 不发密码。
func (e *scriptEnv) login() error {
	if e.ch == nil {
		return fmt.Errorf("channel not found")
	}
	user, pass := e.svc.ChannelCredentials(e.channel)
	if user == "" {
		return fmt.Errorf("login needs target_username")
	}
	// 1. login: 提示（允许已显示在当前屏幕，或等待新输出）
	pos := e.mark()
	loginReached := strings.Contains(strings.ToLower(e.tailRecent()), "login:")
	var acc string
	if !loginReached {
		acc, loginReached, _ = e.waitLower(pos, "login:", 5*time.Second)
		_ = acc
	}
	if !loginReached {
		return fmt.Errorf("login prompt not found")
	}
	if err := e.writeRaw(user + "\r"); err != nil {
		return err
	}
	// 2. Password: 提示（必须出现才发送密码）
	pos2 := e.mark()
	_, pwReached, _ := e.waitLower(pos2, "password:", 5*time.Second)
	if !pwReached {
		return fmt.Errorf("password prompt not found")
	}
	if err := e.writeRaw(pass + "\r"); err != nil {
		return err
	}
	// 3. 等待 shell 提示符（# / $ / > 结尾）
	pos3 := e.mark()
	if !e.waitShellPrompt(pos3, 5*time.Second) {
		return fmt.Errorf("shell prompt not found")
	}
	if err := e.svc.SaveCredentials(e.channel, user, pass); err != nil {
		return fmt.Errorf("save credentials failed: %v", err)
	}
	return nil
}

func (e *scriptEnv) waitLower(start scriptMark, needle string, timeout time.Duration) (string, bool, error) {
	pos := start
	acc := ""
	end := time.Now().Add(timeout)
	for {
		if err := e.checkDeadline(); err != nil {
			return acc, false, err
		}
		part, err := e.readFromPos(&pos)
		if err != nil {
			return acc, false, err
		}
		if part != "" {
			acc += part
			if strings.Contains(strings.ToLower(acc), needle) {
				return acc, true, nil
			}
		}
		if time.Now().After(end) {
			return acc, false, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (e *scriptEnv) waitShellPrompt(start scriptMark, timeout time.Duration) bool {
	pos := start
	acc := ""
	end := time.Now().Add(timeout)
	for {
		if err := e.checkDeadline(); err != nil {
			return false
		}
		part, err := e.readFromPos(&pos)
		if err != nil {
			return false
		}
		if part != "" {
			acc += part
			t := strings.TrimRight(stripANSI(acc), " \t\r\n")
			if t != "" {
				last, _ := utf8.DecodeLastRuneInString(t)
				if last == '#' || last == '$' || last == '>' {
					return true
				}
			}
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !((s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z')) {
				j++
			}
			if j < len(s) {
				i = j
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// scriptKind 判定脚本语言：去前导空白后以 --lua 或 #!lua 开头（后随空白/换行/EOF）→ Lua。
func scriptKind(body string) string {
	s := strings.TrimLeft(body, " \t\r\n")
	for _, p := range []string{"--lua", "#!lua"} {
		if strings.HasPrefix(s, p) {
			if len(s) == len(p) {
				return "lua"
			}
			c := s[len(p)]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				return "lua"
			}
		}
	}
	return "dsl"
}

// execScript 执行按钮脚本并返回结果项。
func (s *Service) execScript(ctx context.Context, ch *bridge.SerialChannel, channel string, b Button) Result {
	cmdName := "script"
	kind := scriptKind(b.Script)
	if kind == "lua" {
		cmdName = "lua"
	}
	if len(b.Script) > MaxScriptBytes {
		return Result{Cmd: cmdName, OK: false, Line: 0, Output: "script too large"}
	}
	env := newScriptEnv(ctx, s, ch, channel, b)
	var res Result
	if kind == "lua" {
		res = runLuaScript(env, b.Script)
	} else {
		res = runDSLScript(env, b.Script)
	}
	res.Cmd = cmdName
	res.Truncated = env.out.truncated
	if res.OK {
		out := env.out.buf
		if len(out) == 0 {
			res.Output = "ok"
		} else {
			res.Output = string(out)
		}
	} else if res.Output == "" {
		res.Output = "script failed"
	}
	return res
}
