//go:build windows

package sendfile

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ssh-bridge-v5/core/bridge"
)

func findSZ() string {
	if p := strings.TrimSpace(os.Getenv("SSH_BRIDGE_SZ")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "sz.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// sendZmodem 仅 Windows 启用：载荷写临时目录，启动 sz.exe --tcp-client 与本机回环 TCP 协作，
// 双向转发 sz ↔ 串口，并更新全局进度。
func sendZmodem(ctx context.Context, ch *bridge.SerialChannel, payload []byte, filename string, timeout time.Duration, m *Manager) error {
	lk := m.channelLock(ch.Name())
	lk.Lock()
	defer lk.Unlock()
	ch.BeginTask()
	defer ch.EndTask()
	m.setStart(ch.Name(), ProtoZmodem, filename, int64(len(payload)))
	fail := func(err error) error {
		if err == nil {
			err = errors.New("file transfer failed or timed out")
		}
		m.setError(err)
		return err
	}
	if strings.TrimSpace(filename) == "" {
		return fail(errors.New("filename is required for zmodem"))
	}
	base := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `\/:`) {
		return fail(errors.New("invalid filename"))
	}
	sz := findSZ()
	if sz == "" {
		return fail(errors.New("sz.exe not found"))
	}
	deadline := time.Now().Add(timeout)
	// 等待板端先启动 rz（banner 或协议启动字节 'r'/'z'）
	ring := ch.Ring()
	epoch := ring.Epoch()
	cursor := ring.Total()
	seenRZ := false
	for time.Now().Before(deadline) && !seenRZ {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		data, trunc, _, ok, err := ring.ReadFrom(cursor, epoch)
		if err == nil {
			if !ok {
				epoch = ring.Epoch()
				cursor = ring.Total()
			} else {
				if trunc {
					cursor = ring.Total() - uint64(len(data))
				}
				cursor += uint64(len(data))
				if len(data) > 0 && (strings.Contains(string(data), "rz") || strings.Contains(string(data), "ZMODEM") || strings.ContainsAny(string(data[0]), "rz")) {
					seenRZ = true
				}
			}
		}
		if !seenRZ {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !seenRZ {
		return fail(errors.New("receiver rz not ready"))
	}
	dir, err := os.MkdirTemp("", "sshbridge-zmodem-*")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(dir)
	payloadPath := filepath.Join(dir, base)
	if err := os.WriteFile(payloadPath, payload, 0600); err != nil {
		return fail(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fail(err)
	}
	defer ln.Close()
	c := exec.Command(sz, "--tcp-client", ln.Addr().String(), payloadPath)
	// 让进度覆盖整个文件：sz 启动后通过回环 TCP 输出协议字节到串口。
	if err := c.Start(); err != nil {
		return fail(err)
	}
	doneCh := make(chan error, 1)
	go func() { doneCh <- c.Wait() }()
	type acc struct {
		conn net.Conn
		err  error
	}
	accCh := make(chan acc, 1)
	go func() {
		conn, err := ln.Accept()
		accCh <- acc{conn, err}
	}()
	var conn net.Conn
	select {
	case a := <-accCh:
		if a.err != nil {
			_ = c.Process.Kill()
			<-doneCh
			return fail(a.err)
		}
		conn = a.conn
	case <-time.After(time.Until(deadline)):
		_ = c.Process.Kill()
		<-doneCh
		return fail(errTimeout)
	case <-ctx.Done():
		_ = c.Process.Kill()
		<-doneCh
		return fail(ctx.Err())
	}
	defer conn.Close()
	// TCP(sz)→串口
	go func() {
		buf := make([]byte, 4096)
		var sent int64
		for {
			n, rerr := conn.Read(buf)
			if n > 0 {
				if err := ch.WriteBytes(append([]byte(nil), buf[:n]...)); err != nil {
					return
				}
				sent += int64(n)
				if sent > int64(len(payload)) {
					sent = int64(len(payload))
				}
				m.setSent(sent)
			}
			if rerr != nil {
				return
			}
		}
	}()
	// 串口→TCP(sz)：游标从当前尾部开始
	startCursor := ring.Total()
	curEpoch := ring.Epoch()
	for alive := true; alive; {
		select {
		case werr := <-doneCh:
			if werr != nil {
				return fail(werr)
			}
			m.setDone(int64(len(payload)))
			return nil
		case <-ctx.Done():
			_ = c.Process.Kill()
			<-doneCh
			return fail(ctx.Err())
		case <-time.After(50 * time.Millisecond):
			if !time.Now().Before(deadline) {
				_ = c.Process.Kill()
				<-doneCh
				return fail(errTimeout)
			}
		}
		data, trunc, _, ok, err := ring.ReadFrom(startCursor, curEpoch)
		if err != nil || !ok {
			if !ok {
				curEpoch = ring.Epoch()
				startCursor = ring.Total()
			}
			continue
		}
		if trunc {
			startCursor = ring.Total() - uint64(len(data))
		}
		startCursor += uint64(len(data))
		if len(data) > 0 {
			if _, werr := conn.Write(data); werr != nil {
				_ = c.Process.Kill()
				<-doneCh
				return fail(werr)
			}
		}
	}
	return nil
}
