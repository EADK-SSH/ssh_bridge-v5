// Package inbound 实现 ssh-bridge-v5 的共享入站 SSH 网关（设计文档 §2.9）。
//
// 单端口（默认 2222）共享所有通道：SSH 用户名 = 通道名；完整 SSH2 传输层
// （curve25519-sha256 / ssh-ed25519 / aes128-ctr / hmac-sha2-256）与
// password / none 认证、pty-req / shell / exec 会话均由本包用 Go 标准库实现，
// 不依赖系统 sshd 或外部库。
package inbound

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"sync"
	"time"

	"ssh-bridge-v5/core/bridge"
)

const (
	chanWindow       = 4 << 20
	chanMaxPacket    = 32 * 1024
	execWait         = 2 * time.Second
	slowReaderNotice = "[output skipped: slow reader]\r\n"
)

// Event 是入站网关产生的会话事件（本地事件类型，避免 core 反向依赖 service/events）。
// 由装配层（cmd）转换为 service/events.Event 写入事件时间线。
type Event struct {
	Op      string
	Channel string
	Remote  string
	Detail  map[string]any
}

// Options 是入站 SSH 网关的启动参数。
type Options struct {
	ListenAddr string
	// Auth 返回用户对应的期望密码与通道是否存在。
	Auth func(user string) (password string, exists bool)
	// Channel 按通道名取共享串口通道。
	Channel func(name string) (*bridge.SerialChannel, error)
	// OnEvent 记录会话事件（protocol:"ssh"）。
	OnEvent func(Event)
	// Logf 诊断日志（可为 nil）。
	Logf func(format string, args ...any)
}

// Server 是共享入站 SSH 监听器。
type Server struct {
	opts    Options
	ln      net.Listener
	hostKey ed25519.PrivateKey

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

// New 创建入站 SSH 网关。
func New(opts Options) *Server {
	return &Server{opts: opts, conns: map[net.Conn]struct{}{}}
}

// Start 开始监听；ListenAddr 为空时不启动（禁用）。
func (s *Server) Start() error {
	if s.opts.ListenAddr == "" {
		return nil
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", s.opts.ListenAddr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return errors.New("inbound ssh server closed")
	}
	s.hostKey = priv
	s.ln = ln
	s.mu.Unlock()
	go s.acceptLoop()
	return nil
}

// Addr 返回实际监听地址（未启动返回空串）。
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// Close 停止监听并关闭全部活动连接。
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.ln
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	var err error
	if ln != nil {
		err = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
	return err
}

func (s *Server) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

func (s *Server) acceptLoop() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = c.Close()
			return
		}
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				_ = c.Close()
			}()
			s.serveConn(c)
		}()
	}
}

func (s *Server) serveConn(c net.Conn) {
	defer func() {
		if r := recover(); r != nil {
			s.logf("[inbound-ssh] panic: %v", r)
		}
	}()
	s.mu.Lock()
	hostKey := s.hostKey
	s.mu.Unlock()
	br := bufio.NewReaderSize(c, 64*1024)
	t := newSSHTransport(c, br, hostKey)
	auth := func(user string) (string, bool) {
		if s.opts.Auth == nil {
			return "", false
		}
		return s.opts.Auth(user)
	}
	user, err := t.handshake(auth)
	if err != nil {
		s.logf("[inbound-ssh] handshake from %s failed: %v", c.RemoteAddr(), err)
		return
	}
	ch, err := s.opts.Channel(user)
	if err != nil || ch == nil {
		t.sendDisconnect(14, "unknown channel: "+user)
		return
	}
	remote := c.RemoteAddr().String()
	sess := &sshSession{
		server: s, t: t, ch: ch, user: user, remote: remote, conn: c,
		wake: make(chan struct{}, 1), stop: make(chan struct{}),
	}
	s.emit(user, remote, "session.open", map[string]any{"protocol": "ssh", "phase": "open"})
	reason := "client closed"
	defer func() {
		sess.shutdown()
		detail := map[string]any{"protocol": "ssh", "phase": "close"}
		if reason != "" {
			detail["reason"] = reason
		}
		s.emit(user, remote, "session.close", detail)
	}()
	reason = sess.run()
}

func (s *Server) emit(channel, remote, op string, detail map[string]any) {
	if s.opts.OnEvent == nil {
		return
	}
	s.opts.OnEvent(Event{Op: op, Channel: channel, Remote: remote, Detail: detail})
}

type sshSession struct {
	server *Server
	t      *sshTransport
	ch     *bridge.SerialChannel
	user   string
	remote string
	conn   net.Conn

	mu          sync.Mutex
	opened      bool
	clientChan  uint32
	win         uint32
	maxPkt      uint32
	localWindow uint32
	shell       bool
	closed      bool
	streamStop  chan struct{}
	streamWG    sync.WaitGroup

	wake chan struct{}
	stop chan struct{}
}

func (s *sshSession) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *sshSession) shutdown() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	stopStream := s.streamStop
	s.mu.Unlock()
	close(s.stop)
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if stopStream != nil {
		select {
		case <-stopStream:
		default:
			close(stopStream)
		}
	}
	s.streamWG.Wait()
}

func (s *sshSession) run() string {
	for {
		p, err := s.t.readPacket()
		if err != nil {
			return err.Error()
		}
		if len(p) == 0 {
			return "empty packet"
		}
		switch p[0] {
		case sshMsgIgnore, sshMsgDebug, sshMsgExtInfo:
			continue
		case sshMsgDisconnect:
			return "client disconnected"
		case sshMsgGlobalReq:
			rr := &sshReader{b: p}
			rr.byte()
			_ = rr.string()
			wantReply := rr.boolean()
			if wantReply {
				_ = s.t.writePacket([]byte{sshMsgReqFail})
			}
		case sshMsgChanOpen:
			if !s.handleOpen(p) {
				return "channel open rejected"
			}
		case sshMsgChanWindow:
			rr := &sshReader{b: p}
			rr.byte()
			recip := rr.uint32()
			inc := rr.uint32()
			if rr.err != nil || recip != 0 {
				continue
			}
			s.mu.Lock()
			s.win += inc
			s.mu.Unlock()
			s.signal()
		case sshMsgChanData:
			rr := &sshReader{b: p}
			rr.byte()
			recip := rr.uint32()
			data := rr.string()
			if rr.err != nil || recip != 0 {
				continue
			}
			s.ch.RecordInput(bridge.InputKindHuman)
			_ = s.ch.WriteBytes(data)
			s.mu.Lock()
			clientChan := s.clientChan
			s.mu.Unlock()
			adj := []byte{sshMsgChanWindow}
			adj = putUint32(adj, clientChan)
			adj = putUint32(adj, uint32(len(data)))
			_ = s.t.writePacket(adj)
		case sshMsgChanEOF:
			// 半关闭：保留输出流，等客户端 CHANNEL_CLOSE。
			continue
		case sshMsgChanReq:
			if s.handleRequest(p) {
				return "channel request close"
			}
		case sshMsgChanClose:
			rr := &sshReader{b: p}
			rr.byte()
			recip := rr.uint32()
			if rr.err == nil && recip == 0 {
				s.mu.Lock()
				clientChan := s.clientChan
				opened := s.opened
				s.opened = false
				s.mu.Unlock()
				if opened {
					cl := []byte{sshMsgChanClose}
					cl = putUint32(cl, clientChan)
					_ = s.t.writePacket(cl)
				}
			}
			return "channel closed"
		default:
			continue
		}
	}
}

func (s *sshSession) handleOpen(p []byte) bool {
	rr := &sshReader{b: p}
	rr.byte()
	typ := string(rr.string())
	sender := rr.uint32()
	win := rr.uint32()
	maxPkt := rr.uint32()
	if rr.err != nil {
		return false
	}
	s.mu.Lock()
	already := s.opened
	s.mu.Unlock()
	if typ != "session" || already {
		fail := []byte{sshMsgChanOpenBad}
		fail = putUint32(fail, sender)
		if already {
			fail = putUint32(fail, 1)
			fail = putString(fail, []byte("only one session per connection"))
		} else {
			fail = putUint32(fail, 3)
			fail = putString(fail, []byte("unsupported channel type"))
		}
		fail = putString(fail, []byte("en"))
		_ = s.t.writePacket(fail)
		return false
	}
	if maxPkt < 1024 {
		maxPkt = 1024
	}
	s.mu.Lock()
	s.opened = true
	s.clientChan = sender
	s.win = win
	s.maxPkt = maxPkt
	s.localWindow = chanWindow
	s.mu.Unlock()
	ok := []byte{sshMsgChanOpenOK}
	ok = putUint32(ok, sender)
	ok = putUint32(ok, 0)
	ok = putUint32(ok, chanWindow)
	ok = putUint32(ok, chanMaxPacket)
	if err := s.t.writePacket(ok); err != nil {
		return false
	}
	return true
}

// handleRequest 处理 CHANNEL_REQUEST；返回 true 表示应结束连接。
func (s *sshSession) handleRequest(p []byte) bool {
	rr := &sshReader{b: p}
	rr.byte()
	recip := rr.uint32()
	req := string(rr.string())
	wantReply := rr.boolean()
	if rr.err != nil || recip != 0 {
		return false
	}
	s.mu.Lock()
	clientChan := s.clientChan
	s.mu.Unlock()
	reply := func(ok bool) {
		if !wantReply {
			return
		}
		t := byte(sshMsgChanFail)
		if ok {
			t = sshMsgChanSuccess
		}
		pkt := []byte{t}
		pkt = putUint32(pkt, clientChan)
		_ = s.t.writePacket(pkt)
	}
	switch req {
	case "pty-req":
		// 只确认，不改变共享通道 PTY 尺寸（§2.9）。
		reply(true)
	case "env":
		reply(true)
	case "window-change":
		// 客户端窗口变化不影响共享通道。
		reply(true)
	case "shell":
		s.mu.Lock()
		if s.shell || s.closed {
			s.mu.Unlock()
			reply(false)
			return false
		}
		s.shell = true
		stop := make(chan struct{})
		s.streamStop = stop
		ring := s.ch.Ring()
		seen := ring.Total()
		epoch := ring.Epoch()
		s.mu.Unlock()
		reply(true)
		s.startShell(stop, seen, epoch)
	case "exec":
		cmd := rr.string()
		if rr.err != nil {
			reply(false)
			return false
		}
		s.mu.Lock()
		if s.shell || s.closed {
			s.mu.Unlock()
			reply(false)
			return false
		}
		s.shell = true
		s.mu.Unlock()
		reply(true)
		go s.runExec(cmd)
	case "subsystem":
		_ = rr.string()
		reply(false)
	default:
		reply(false)
	}
	return false
}

func (s *sshSession) maxChunk() int {
	s.mu.Lock()
	maxPkt := int(s.maxPkt)
	s.mu.Unlock()
	if maxPkt <= 0 || maxPkt > 16000 {
		maxPkt = 16000
	}
	maxPkt -= 9
	if maxPkt < 1 {
		maxPkt = 1
	}
	return maxPkt
}

// sendData 按客户端窗口与最大包长发送一段通道数据；窗口不足时等待 WINDOW_ADJUST。
// 返回已发送字节数；closed 时返回错误。
func (s *sshSession) sendData(data []byte, stop <-chan struct{}) (int, error) {
	sent := 0
	limit := s.maxChunk()
	for sent < len(data) {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return sent, errors.New("session closed")
		}
		avail := int(s.win)
		recip := s.clientChan
		s.mu.Unlock()
		if avail <= 0 {
			select {
			case <-s.wake:
			case <-s.stop:
				return sent, errors.New("session closed")
			case <-stop:
				return sent, errors.New("stream stopped")
			case <-time.After(50 * time.Millisecond):
			}
			if s.isClosed() {
				return sent, errors.New("session closed")
			}
			continue
		}
		n := len(data) - sent
		if n > limit {
			n = limit
		}
		if n > avail {
			n = avail
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return sent, errors.New("session closed")
		}
		if n > int(s.win) {
			n = int(s.win)
		}
		s.win -= uint32(n)
		s.mu.Unlock()
		if n <= 0 {
			continue
		}
		pkt := []byte{sshMsgChanData}
		pkt = putUint32(pkt, recip)
		pkt = putString(pkt, data[sent:sent+n])
		if err := s.t.writePacket(pkt); err != nil {
			return sent, err
		}
		sent += n
	}
	return sent, nil
}

func (s *sshSession) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *sshSession) startShell(stop chan struct{}, seen uint64, epoch uint32) {
	s.streamWG.Add(1)
	go func() {
		defer s.streamWG.Done()
		ring := s.ch.Ring()
		var pending []byte
		for {
			if s.isClosed() {
				return
			}
			if len(pending) == 0 {
				wait := ring.WaitChan()
				res, err := s.ch.LogCursor(seen, epoch)
				if err != nil {
					// 游标超出 total 等异常：重定位到当前末尾，避免空转。
					seen = ring.Total()
					epoch = ring.Epoch()
					select {
					case <-wait:
					case <-s.wake:
					case <-s.stop:
					case <-stop:
						return
					case <-time.After(50 * time.Millisecond):
					}
					continue
				}
				var notice string
				if !res.EpochOK {
					notice = slowReaderNotice
					epoch = res.Epoch
				} else if res.Truncated {
					notice = slowReaderNotice
				}
				seen = res.Total
				if notice != "" || len(res.Data) > 0 {
					pending = make([]byte, 0, len(notice)+len(res.Data))
					pending = append(pending, notice...)
					pending = append(pending, res.Data...)
				}
				if len(pending) == 0 {
					select {
					case <-wait:
					case <-s.wake:
					case <-s.stop:
					case <-stop:
						return
					case <-time.After(50 * time.Millisecond):
					}
					continue
				}
			}
			n, err := s.sendData(pending, stop)
			if err != nil {
				return
			}
			pending = pending[n:]
			if len(pending) > 0 {
				select {
				case <-s.wake:
				case <-s.stop:
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}
	}()
}

func (s *sshSession) runExec(cmd []byte) {
	ring := s.ch.Ring()
	start := ring.Total()
	epoch := ring.Epoch()
	payload := append(append([]byte(nil), cmd...), '\r')
	s.ch.RecordInput(bridge.InputKindHuman)
	_ = s.ch.WriteBytes(payload)
	deadline := time.NewTimer(execWait)
	defer deadline.Stop()
	select {
	case <-deadline.C:
	case <-s.stop:
		return
	}
	res, err := s.ch.LogCursor(start, epoch)
	var data []byte
	if err == nil {
		if !res.EpochOK || res.Truncated {
			data = append(data, slowReaderNotice...)
		}
		data = append(data, res.Data...)
	}
	if len(data) > 0 {
		if _, err := s.sendData(data, nil); err != nil {
			return
		}
	}
	// EOF → exit-status 0 → CLOSE；只关闭本 exec 会话，不影响共享通道。
	s.mu.Lock()
	clientChan := s.clientChan
	s.mu.Unlock()
	eof := []byte{sshMsgChanEOF}
	eof = putUint32(eof, clientChan)
	_ = s.t.writePacket(eof)
	st := []byte{sshMsgChanReq}
	st = putUint32(st, clientChan)
	st = putString(st, []byte("exit-status"))
	st = append(st, 0) // want_reply=false
	st = putUint32(st, 0)
	_ = s.t.writePacket(st)
	cl := []byte{sshMsgChanClose}
	cl = putUint32(cl, clientChan)
	_ = s.t.writePacket(cl)
}
