package device

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/platform/common"
)

// MaxOutputBytes 是脚本/host 命令输出上限（64KiB）。
const MaxOutputBytes = 64 * 1024

// DefaultScriptLimit 是单次脚本墙钟上限（§10.4.1）。
const DefaultScriptLimit = 180 * time.Second

// Options 构建设备控制面服务。
type Options struct {
	Store    *schema.Store
	Bridge   *bridge.Manager
	Provider common.SerialProvider
	OSName   string
	// ScriptLimit 覆盖脚本墙钟上限（测试用；<=0 使用 180s）。
	ScriptLimit time.Duration
}

// Service 是设备控制面执行器（按钮 / 继电器 / 脚本）。
type Service struct {
	Store       *schema.Store
	Bridge      *bridge.Manager
	Relays      *RelayController
	osName      string
	scriptLimit time.Duration
}

// New 创建设备控制面服务。
func New(opts Options) *Service {
	osName := opts.OSName
	if osName == "" {
		osName = runtime.GOOS
	}
	limit := opts.ScriptLimit
	if limit <= 0 {
		limit = DefaultScriptLimit
	}
	return &Service{
		Store:       opts.Store,
		Bridge:      opts.Bridge,
		Relays:      NewRelayController(opts.Provider, osName),
		osName:      osName,
		scriptLimit: limit,
	}
}

// RelaysSnapshot 返回当前继电器配置。
func (s *Service) RelaysSnapshot() map[string]RelayConfig {
	if s.Store == nil {
		return map[string]RelayConfig{}
	}
	return RelayConfigs(s.Store.Snapshot(), s.osName)
}

// Execute 执行一个按钮，返回结果列表。ch 可为 nil（例如仅继电器按钮或通道已删除时的 host 按钮）。
func (s *Service) Execute(ctx context.Context, ch *bridge.SerialChannel, channel string, b Button) []Result {
	if ch != nil {
		ch.BeginTask()
		defer ch.EndTask()
	}
	switch b.Backend {
	case "relay":
		err := s.Relays.RelayOp(s.RelaysSnapshot(), b.Relay, b.RelayChannel, b.Mode, b.HoldSeconds, b.HasPolarity, b.PolarityInverted)
		if err != nil {
			return []Result{{Cmd: "relay", OK: false, Output: err.Error()}}
		}
		return []Result{{Cmd: "relay", OK: true, Output: "ok"}}
	case "script":
		return []Result{s.execScript(ctx, ch, channel, b)}
	default: // commands
		if b.Run == "host" {
			return s.execHostCommands(ctx, b)
		}
		return s.execChannelCommands(ch, b.Commands)
	}
}

func (s *Service) execChannelCommands(ch *bridge.SerialChannel, cmds []string) []Result {
	out := make([]Result, 0, len(cmds))
	if ch == nil {
		return []Result{{Cmd: "commands", OK: false, Output: "channel not found"}}
	}
	for _, cmd := range cmds {
		_, err := ch.SendCommand(cmd, false)
		if err != nil {
			out = append(out, Result{Cmd: cmd, OK: false, Output: err.Error()})
			continue
		}
		out = append(out, Result{Cmd: cmd, OK: true, Pending: true})
	}
	return out
}

type limitedBuffer struct {
	buf       []byte
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if len(l.buf) < l.limit {
		remain := l.limit - len(l.buf)
		if len(p) <= remain {
			l.buf = append(l.buf, p...)
		} else {
			l.buf = append(l.buf, p[:remain]...)
			l.truncated = true
		}
	} else if len(p) > 0 {
		l.truncated = true
	}
	return len(p), nil
}

func (s *Service) execHostCommands(ctx context.Context, b Button) []Result {
	cmds := b.Commands
	truncated := false
	if len(cmds) > MaxHostCommands {
		cmds = cmds[:MaxHostCommands]
		truncated = true
	}
	results := make([]Result, 0, len(cmds))
	for i, cmd := range cmds {
		if i > 0 && b.DelayMs > 0 {
			select {
			case <-ctx.Done():
				results = append(results, Result{Cmd: cmd, OK: false, Output: "canceled"})
				return results
			case <-time.After(time.Duration(b.DelayMs) * time.Millisecond):
			}
		}
		var c *exec.Cmd
		if s.osName == "windows" {
			c = exec.CommandContext(ctx, "cmd", "/C", cmd)
		} else {
			c = exec.CommandContext(ctx, "/bin/sh", "-c", cmd)
		}
		lb := &limitedBuffer{limit: MaxOutputBytes}
		c.Stdout = lb
		c.Stderr = lb
		err := c.Run()
		// 合并 stdout+stderr 由同一 limitedBuffer 顺序捕获（exec 包并发写入由 os/exec 串行化）
		r := Result{Cmd: cmd, OK: err == nil, Output: string(lb.buf), Truncated: lb.truncated}
		if err != nil {
			if r.Output != "" && !strings.HasSuffix(r.Output, "\n") {
				r.Output += "\n"
			}
			r.Output += err.Error()
		}
		results = append(results, r)
		if err != nil && b.StopOnError {
			break
		}
	}
	if truncated && len(results) > 0 {
		results[len(results)-1].Truncated = true
	}
	return results
}

// SaveCredentials 将登录成功后的实际用户名/密码写回通道配置（target_username/target_password）。
func (s *Service) SaveCredentials(channel, user, pass string) error {
	if s.Store == nil {
		return errors.New("store not configured")
	}
	snap := s.Store.Snapshot()
	secName := "boards"
	if _, ok := snap["boards"].(map[string]any)[channel]; !ok {
		if _, ok2 := snap["ssh"].(map[string]any)[channel]; ok2 {
			secName = "ssh"
		}
	}
	sec, _ := snap[secName].(map[string]any)
	entry, ok := sec[channel].(map[string]any)
	if !ok {
		return fmt.Errorf("channel %q not found in config", channel)
	}
	entry["target_username"] = user
	entry["target_password"] = pass
	_, fe, err := s.Store.ReplaceFull(snap)
	if fe != nil {
		return errors.New(fe.Message)
	}
	if err != nil {
		return err
	}
	if s.Bridge != nil {
		s.Bridge.ApplyConfig(s.Store.Snapshot())
	}
	return nil
}

// ChannelCredentials 读取通道配置中的登录凭据。
func (s *Service) ChannelCredentials(channel string) (string, string) {
	if s.Store == nil {
		return "", ""
	}
	snap := s.Store.Snapshot()
	for _, secName := range []string{"boards", "ssh"} {
		sec, _ := snap[secName].(map[string]any)
		if entry, ok := sec[channel].(map[string]any); ok {
			return strField(entry, "target_username", ""), strField(entry, "target_password", "")
		}
	}
	return "", ""
}

// WaitGate 串行保护：脚本并发运行时的资源计数（供测试/诊断）。
var activeScripts sync.Map

// ActiveScripts 返回当前运行中的脚本按钮数。
func ActiveScripts() int {
	n := 0
	activeScripts.Range(func(_, _ any) bool { n++; return true })
	return n
}
