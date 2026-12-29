// 出站 SSH Link 客户端传输层（设计文档 §3.7/§5），归属 core/bridge 内部实现。
package bridge

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	clientVersion = "SSH-2.0-ssh-bridge-v5_1.0"
	maxPacket     = 256 * 1024
	localWindow   = 4 << 20
	maxChunk      = 32 * 1024

	msgDisconnect  = 1
	msgIgnore      = 2
	msgUnimplement = 3
	msgDebug       = 4
	msgServiceReq  = 5
	msgServiceAcc  = 6
	msgExtInfo     = 7
	msgKexInit     = 20
	msgNewKeys     = 21
	msgKexInit2    = 30
	msgKexReply    = 31
	msgUserauthReq = 50
	msgUserauthBad = 51
	msgUserauthOK  = 52
	msgBanner      = 53
	msgGlobalReq   = 80
	msgReqSuccess  = 81
	msgReqFail     = 82
	msgChanOpen    = 90
	msgChanOpenOK  = 91
	msgChanOpenBad = 92
	msgChanWindow  = 93
	msgChanData    = 94
	msgChanExtData = 95
	msgChanEOF     = 96
	msgChanClose   = 97
	msgChanReq     = 98
	msgChanSuccess = 99
	msgChanFail    = 100
)

var (
	// ErrLinkAuth 表示用户名/密码认证被服务端拒绝。
	ErrLinkAuth = errors.New("ssh authentication failed")
	errBad      = errors.New("ssh protocol error")
)

type sshReader struct {
	b   []byte
	off int
	err error
}

func (r *sshReader) byte() byte {
	if r.err != nil || r.off+1 > len(r.b) {
		r.err = errBad
		return 0
	}
	v := r.b[r.off]
	r.off++
	return v
}

func (r *sshReader) boolean() bool { return r.byte() != 0 }

func (r *sshReader) uint32() uint32 {
	if r.err != nil || r.off+4 > len(r.b) {
		r.err = errBad
		return 0
	}
	v := binary.BigEndian.Uint32(r.b[r.off : r.off+4])
	r.off += 4
	return v
}

func (r *sshReader) string() []byte {
	n := r.uint32()
	if r.err != nil {
		return nil
	}
	if uint64(r.off)+uint64(n) > uint64(len(r.b)) {
		r.err = errBad
		return nil
	}
	v := r.b[r.off : r.off+int(n)]
	r.off += int(n)
	return v
}

func putUint32(b []byte, v uint32) []byte {
	var t [4]byte
	binary.BigEndian.PutUint32(t[:], v)
	return append(b, t[:]...)
}

func putString(b, s []byte) []byte {
	b = putUint32(b, uint32(len(s)))
	return append(b, s...)
}

func putNameList(b []byte, list string) []byte { return putString(b, []byte(list)) }

// mpint 按 SSH 类型编码大端无符号整数（前导 0 防符号位，零编码为空串）。
func mpint(raw []byte) []byte {
	for len(raw) > 0 && raw[0] == 0 {
		raw = raw[1:]
	}
	if len(raw) == 0 {
		return []byte{0, 0, 0, 0}
	}
	if raw[0]&0x80 != 0 {
		raw = append([]byte{0}, raw...)
	}
	return putString(nil, raw)
}

func deriveKey(k, h []byte, letter byte, sessionID []byte, n int) []byte {
	var out []byte
	buf := make([]byte, 0, len(k)+len(h)+1+len(sessionID)+64)
	buf = append(buf, k...)
	buf = append(buf, h...)
	buf = append(buf, letter)
	buf = append(buf, sessionID...)
	sum := sha256.Sum256(buf)
	out = append(out, sum[:]...)
	for len(out) < n {
		buf = buf[:0]
		buf = append(buf, k...)
		buf = append(buf, h...)
		buf = append(buf, out...)
		sum = sha256.Sum256(buf)
		out = append(out, sum[:]...)
	}
	return out[:n]
}

func nameListContains(list, name string) bool {
	start := 0
	for i := 0; i <= len(list); i++ {
		if i == len(list) || list[i] == ',' {
			if list[start:i] == name {
				return true
			}
			start = i + 1
		}
	}
	return false
}

func chooseName(offered string, supported []string) string {
	for _, s := range supported {
		if nameListContains(offered, s) {
			return s
		}
	}
	return ""
}

type transport struct {
	conn        net.Conn
	seqIn, seqW uint32
	readCipher  cipher.Stream
	writeCipher cipher.Stream
	readMAC     []byte
	writeMAC    []byte
	sessionID   []byte
	wmu         sync.Mutex
}

func (t *transport) writeRaw(b []byte) error {
	for len(b) > 0 {
		n, err := t.conn.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (t *transport) writePacket(payload []byte) error {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	block := 8
	if t.writeCipher != nil {
		block = aes.BlockSize
	}
	plainLen := 4 + 1 + len(payload)
	pad := block - (plainLen % block)
	if pad < 4 {
		pad += block
	}
	plen := 1 + len(payload) + pad
	plain := make([]byte, 4+plen)
	binary.BigEndian.PutUint32(plain[:4], uint32(plen))
	plain[4] = byte(pad)
	copy(plain[5:], payload)
	if pad > 0 {
		if _, err := rand.Read(plain[5+len(payload):]); err != nil {
			return err
		}
	}
	seq := t.seqW
	t.seqW++
	if t.writeCipher == nil {
		return t.writeRaw(plain)
	}
	mac := hmac.New(sha256.New, t.writeMAC)
	var seqb [4]byte
	binary.BigEndian.PutUint32(seqb[:], seq)
	mac.Write(seqb[:])
	mac.Write(plain)
	out := make([]byte, len(plain)+sha256.Size)
	t.writeCipher.XORKeyStream(out[:len(plain)], plain)
	copy(out[len(plain):], mac.Sum(nil))
	return t.writeRaw(out)
}

func (t *transport) readPacket() ([]byte, error) {
	var plain []byte
	if t.readCipher == nil {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(t.conn, hdr); err != nil {
			return nil, err
		}
		plen := binary.BigEndian.Uint32(hdr)
		if plen < 5 || plen > maxPacket {
			return nil, fmt.Errorf("ssh packet length %d out of range", plen)
		}
		plain = make([]byte, 4+int(plen))
		copy(plain, hdr)
		if _, err := io.ReadFull(t.conn, plain[4:]); err != nil {
			return nil, err
		}
	} else {
		first := make([]byte, 8)
		if _, err := io.ReadFull(t.conn, first); err != nil {
			return nil, err
		}
		t.readCipher.XORKeyStream(first, first)
		plen := binary.BigEndian.Uint32(first[:4])
		if plen < 5 || plen > maxPacket || (4+int(plen))%aes.BlockSize != 0 {
			return nil, fmt.Errorf("ssh packet length %d out of range", plen)
		}
		plain = make([]byte, 4+int(plen))
		copy(plain, first)
		if len(plain) > 8 {
			rest := make([]byte, len(plain)-8)
			if _, err := io.ReadFull(t.conn, rest); err != nil {
				return nil, err
			}
			t.readCipher.XORKeyStream(rest, rest)
			copy(plain[8:], rest)
		}
		macBuf := make([]byte, sha256.Size)
		if _, err := io.ReadFull(t.conn, macBuf); err != nil {
			return nil, err
		}
		seq := t.seqIn
		mac := hmac.New(sha256.New, t.readMAC)
		var seqb [4]byte
		binary.BigEndian.PutUint32(seqb[:], seq)
		mac.Write(seqb[:])
		mac.Write(plain)
		if !hmac.Equal(mac.Sum(nil), macBuf) {
			return nil, errors.New("ssh mac mismatch")
		}
	}
	t.seqIn++
	pad := int(plain[4])
	if pad < 4 || pad > len(plain)-5 {
		return nil, fmt.Errorf("ssh invalid padding %d", pad)
	}
	return plain[5 : len(plain)-pad], nil
}

func (t *transport) activateKeys(secret, h []byte, write bool) error {
	sid := t.sessionID
	if len(sid) == 0 {
		sid = h
	}
	var ivL, keyL, macL byte
	if write {
		ivL, keyL, macL = 'A', 'C', 'E'
	} else {
		ivL, keyL, macL = 'B', 'D', 'F'
	}
	iv := deriveKey(secret, h, ivL, sid, aes.BlockSize)
	key := deriveKey(secret, h, keyL, sid, 16)
	mac := deriveKey(secret, h, macL, sid, sha256.Size)
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	stream := cipher.NewCTR(block, iv)
	if write {
		t.writeCipher, t.writeMAC = stream, mac
	} else {
		t.readCipher, t.readMAC = stream, mac
	}
	if t.sessionID == nil {
		t.sessionID = append([]byte(nil), h...)
	}
	return nil
}

func (t *transport) readVersion() (string, error) {
	buf := make([]byte, 0, 128)
	var one [1]byte
	for {
		if len(buf) >= 255 {
			return "", errors.New("ssh identification line too long")
		}
		if _, err := io.ReadFull(t.conn, one[:]); err != nil {
			return "", err
		}
		if one[0] == '\n' {
			line := string(buf)
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			if len(line) >= 4 && line[:4] == "SSH-" {
				return line, nil
			}
			buf = buf[:0]
			continue
		}
		buf = append(buf, one[0])
	}
}

func makeKexInit() []byte {
	p := []byte{msgKexInit}
	cookie := make([]byte, 16)
	_, _ = rand.Read(cookie)
	p = append(p, cookie...)
	p = putNameList(p, "curve25519-sha256,curve25519-sha256@libssh.org")
	p = putNameList(p, "ssh-ed25519")
	p = putNameList(p, "aes128-ctr")
	p = putNameList(p, "aes128-ctr")
	p = putNameList(p, "hmac-sha2-256")
	p = putNameList(p, "hmac-sha2-256")
	p = putNameList(p, "none")
	p = putNameList(p, "none")
	p = putNameList(p, "")
	p = putNameList(p, "")
	p = append(p, 0)
	p = putUint32(p, 0)
	return p
}

// AuthError 在认证失败时返回，包装 ErrLinkAuth。
type AuthError struct{ msg string }

func (e *AuthError) Error() string { return e.msg }
func (e *AuthError) Unwrap() error { return ErrLinkAuth }

// Session 是已认证并打开 shell 的 SSH Link 会话。
type LinkSession struct {
	t      *transport
	conn   net.Conn
	chID   uint32
	term   string
	width  atomic.Int32
	height atomic.Int32

	inMu   sync.Mutex
	inBuf  []byte
	inEOF  bool
	notify chan struct{}

	winMu        sync.Mutex
	remoteWindow uint32
	remoteMaxPk  uint32
	cond         *sync.Cond

	reqOrder sync.Mutex // 串行化请求-应答交互
	reqMu    sync.Mutex
	replyCh  chan bool

	kaStop   chan struct{}
	kaOnce   sync.Once
	closed   atomic.Bool
	onKAFail func()
}

// Options 是 Dial 参数。
type LinkOptions struct {
	Host            string
	Port            int
	Username        string
	Password        string
	Term            string
	Width           int
	Height          int
	ConnectTimeout  time.Duration
	Keepalive       int // 秒，0 表示关闭
	OnKeepaliveFail func()
}

// Dial 连接并认证 SSH 服务端，请求 PTY 并打开交互 shell。
func DialLink(opts LinkOptions) (*LinkSession, error) {
	if opts.ConnectTimeout <= 0 {
		opts.ConnectTimeout = 15 * time.Second
	}
	if opts.Term == "" {
		opts.Term = "xterm"
	}
	if opts.Width < 1 {
		opts.Width = 80
	}
	if opts.Height < 1 {
		opts.Height = 24
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(opts.Host, fmt.Sprintf("%d", opts.Port)), opts.ConnectTimeout)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(opts.ConnectTimeout)
	_ = conn.SetDeadline(deadline)
	t := &transport{conn: conn}
	v, err := handshake(t, opts.Username, opts.Password)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	s := &LinkSession{
		t:        t,
		conn:     conn,
		term:     opts.Term,
		notify:   make(chan struct{}, 1),
		kaStop:   make(chan struct{}),
		onKAFail: opts.OnKeepaliveFail,
	}
	s.width.Store(int32(opts.Width))
	s.height.Store(int32(opts.Height))
	// 打开 session 通道。
	p := []byte{msgChanOpen}
	p = putString(p, []byte("session"))
	p = putUint32(p, 0)
	p = putUint32(p, localWindow)
	p = putUint32(p, maxChunk)
	if err := t.writePacket(p); err != nil {
		_ = conn.Close()
		return nil, err
	}
	gotOpen := false
	for !gotOpen {
		pkt, err := t.readPacket()
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		if len(pkt) == 0 {
			continue
		}
		switch pkt[0] {
		case msgChanOpenOK:
			r := &sshReader{b: pkt, off: 1}
			s.chID = r.uint32()
			r.uint32() // sender channel
			win := r.uint32()
			maxp := r.uint32()
			if r.err != nil || maxp == 0 {
				_ = conn.Close()
				return nil, errBad
			}
			s.remoteWindow, s.remoteMaxPk = win, maxp
			s.cond = sync.NewCond(&s.winMu)
			gotOpen = true
		case msgChanOpenBad:
			_ = conn.Close()
			return nil, fmt.Errorf("ssh channel open failed")
		case msgDisconnect:
			_ = conn.Close()
			return nil, fmt.Errorf("ssh disconnected")
		case msgIgnore, msgDebug, msgExtInfo:
		default:
			// 其它消息在连接建立阶段忽略
		}
	}
	// 启动读循环（从此刻起消费所有消息）。
	go s.readLoop()
	// pty-req
	pt := []byte{msgChanReq}
	pt = putUint32(pt, s.chID)
	pt = putString(pt, []byte("pty-req"))
	pt = append(pt, 1)
	pt = putString(pt, []byte(opts.Term))
	pt = putUint32(pt, uint32(opts.Width))
	pt = putUint32(pt, uint32(opts.Height))
	pt = putUint32(pt, 0)
	pt = putUint32(pt, 0)
	pt = putString(pt, []byte{0})
	if err := s.chanRequest(pt, true); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("ssh pty-req: %w", err)
	}
	sh := []byte{msgChanReq}
	sh = putUint32(sh, s.chID)
	sh = putString(sh, []byte("shell"))
	sh = append(sh, 1)
	if err := s.chanRequest(sh, true); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("ssh shell: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	_ = v
	if opts.Keepalive > 0 {
		go s.keepaliveLoop(time.Duration(opts.Keepalive) * time.Second)
	}
	return s, nil
}

func handshake(t *transport, user, password string) (string, error) {
	if err := t.writeRaw([]byte(clientVersion + "\r\n")); err != nil {
		return "", err
	}
	serverVersion, err := t.readVersion()
	if err != nil {
		return "", err
	}
	clientKex := makeKexInit()
	if err := t.writePacket(clientKex); err != nil {
		return "", err
	}
	var serverKex []byte
	for serverKex == nil {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			continue
		}
		switch p[0] {
		case msgKexInit:
			serverKex = append([]byte(nil), p...)
		case msgIgnore, msgDebug:
		case msgDisconnect:
			return "", errors.New("ssh disconnected during kex")
		default:
			return "", fmt.Errorf("ssh unexpected message %d before kexinit", p[0])
		}
	}
	r := &sshReader{b: serverKex}
	r.byte()
	if len(serverKex) < 17 {
		return "", errBad
	}
	r.off = 17
	kex := string(r.string())
	hostKeyAlg := string(r.string())
	c2sCipher := string(r.string())
	s2cCipher := string(r.string())
	c2sMAC := string(r.string())
	s2cMAC := string(r.string())
	_ = r.string()
	_ = r.string()
	_ = r.string()
	_ = r.string()
	firstFollows := r.boolean()
	_ = r.uint32()
	if r.err != nil {
		return "", r.err
	}
	if chooseName(kex, []string{"curve25519-sha256", "curve25519-sha256@libssh.org"}) == "" ||
		chooseName(hostKeyAlg, []string{"ssh-ed25519"}) == "" ||
		chooseName(c2sCipher, []string{"aes128-ctr"}) == "" ||
		chooseName(s2cCipher, []string{"aes128-ctr"}) == "" ||
		chooseName(c2sMAC, []string{"hmac-sha2-256"}) == "" ||
		chooseName(s2cMAC, []string{"hmac-sha2-256"}) == "" {
		return "", errors.New("ssh no matching algorithm")
	}
	if firstFollows {
		if _, err := t.readPacket(); err != nil {
			return "", err
		}
	}
	curve := ecdh.X25519()
	priv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	qc := priv.PublicKey().Bytes()
	req := []byte{msgKexInit2}
	req = putString(req, qc)
	if err := t.writePacket(req); err != nil {
		return "", err
	}
	var reply []byte
	for reply == nil {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			continue
		}
		switch p[0] {
		case msgKexReply:
			reply = p
		case msgIgnore, msgDebug:
		default:
			return "", fmt.Errorf("ssh unexpected message %d waiting kex reply", p[0])
		}
	}
	rr := &sshReader{b: reply, off: 1}
	hostBlob := rr.string()
	qs := rr.string()
	sigBlob := rr.string()
	if rr.err != nil || len(qs) != 32 || len(hostBlob) == 0 || len(sigBlob) == 0 {
		return "", errBad
	}
	hkb := &sshReader{b: hostBlob}
	hkType := string(hkb.string())
	hostPub := hkb.string()
	if hkb.err != nil || hkType != "ssh-ed25519" || len(hostPub) != ed25519.PublicKeySize {
		return "", errors.New("ssh unsupported host key")
	}
	remotePub, err := curve.NewPublicKey(qs)
	if err != nil {
		return "", err
	}
	secret, err := priv.ECDH(remotePub)
	if err != nil {
		return "", err
	}
	kmpint := mpint(secret)
	hbuf := make([]byte, 0, len(clientKex)+len(serverKex)+256)
	hbuf = putString(hbuf, []byte(clientVersion))
	hbuf = putString(hbuf, []byte(serverVersion))
	hbuf = putString(hbuf, clientKex)
	hbuf = putString(hbuf, serverKex)
	hbuf = putString(hbuf, hostBlob)
	hbuf = putString(hbuf, qc)
	hbuf = putString(hbuf, qs)
	hbuf = append(hbuf, kmpint...)
	hs := sha256.Sum256(hbuf)
	h := hs[:]
	sb := &sshReader{b: sigBlob}
	sigType := string(sb.string())
	sig := sb.string()
	if sb.err != nil || sigType != "ssh-ed25519" || len(sig) != ed25519.SignatureSize {
		return "", errors.New("ssh bad host key signature")
	}
	if !ed25519.Verify(ed25519.PublicKey(hostPub), h, sig) {
		return "", errors.New("ssh host key signature verification failed")
	}
	if err := t.writePacket([]byte{msgNewKeys}); err != nil {
		return "", err
	}
	if err := t.activateKeys(kmpint, h, true); err != nil {
		return "", err
	}
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			continue
		}
		switch p[0] {
		case msgNewKeys:
			goto keysDone
		case msgIgnore, msgDebug:
		default:
			return "", fmt.Errorf("ssh unexpected message %d waiting newkeys", p[0])
		}
	}
keysDone:
	if err := t.activateKeys(kmpint, h, false); err != nil {
		return "", err
	}
	// service request ssh-userauth
	sr := []byte{msgServiceReq}
	sr = putString(sr, []byte("ssh-userauth"))
	if err := t.writePacket(sr); err != nil {
		return "", err
	}
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			continue
		}
		switch p[0] {
		case msgServiceAcc:
			goto auth
		case msgExtInfo, msgIgnore, msgDebug:
		case msgDisconnect:
			return "", errors.New("ssh disconnected before auth")
		default:
			return "", fmt.Errorf("ssh unexpected message %d waiting service accept", p[0])
		}
	}
auth:
	// 认证：有密码用 password，空密码先用 none（服务端免密则成功）。
	ar := []byte{msgUserauthReq}
	ar = putString(ar, []byte(user))
	ar = putString(ar, []byte("ssh-connection"))
	if password == "" {
		ar = putString(ar, []byte("none"))
	} else {
		ar = putString(ar, []byte("password"))
		ar = append(ar, 0)
		ar = putString(ar, []byte(password))
	}
	if err := t.writePacket(ar); err != nil {
		return "", err
	}
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			continue
		}
		switch p[0] {
		case msgUserauthOK:
			return user, nil
		case msgUserauthBad:
			return "", &AuthError{msg: "ssh authentication failed"}
		case msgBanner, msgExtInfo, msgIgnore, msgDebug:
		case msgDisconnect:
			d := &sshReader{b: p, off: 1}
			reason := d.uint32()
			if reason == 14 {
				return "", &AuthError{msg: "ssh authentication failed (too many attempts)"}
			}
			return "", errors.New("ssh disconnected during auth")
		default:
			return "", fmt.Errorf("ssh unexpected message %d during auth", p[0])
		}
	}
}

// chanRequest 发送 channel 请求；wantReply=true 时等待 CHANNEL_SUCCESS/FAILURE。
func (s *LinkSession) chanRequest(payload []byte, wantReply bool) error {
	s.reqOrder.Lock()
	defer s.reqOrder.Unlock()
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	var ch chan bool
	if wantReply {
		ch = make(chan bool, 1)
		s.reqMu.Lock()
		s.replyCh = ch
		s.reqMu.Unlock()
	}
	if err := s.t.writePacket(payload); err != nil {
		s.reqMu.Lock()
		if s.replyCh == ch {
			s.replyCh = nil
		}
		s.reqMu.Unlock()
		return err
	}
	if !wantReply {
		return nil
	}
	select {
	case ok := <-ch:
		if !ok {
			return errors.New("request denied")
		}
		return nil
	case <-time.After(10 * time.Second):
		s.reqMu.Lock()
		if s.replyCh == ch {
			s.replyCh = nil
		}
		s.reqMu.Unlock()
		return errors.New("request timeout")
	case <-s.kaStop:
		return io.ErrClosedPipe
	}
}

// Resize 发送 window-change 请求调整远端 PTY 尺寸（不等待回复）。
func (s *LinkSession) Resize(cols, rows int) error {
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	cols, rows = clampInt(cols, 1, 500), clampInt(rows, 1, 300)
	p := []byte{msgChanReq}
	p = putUint32(p, s.chID)
	p = putString(p, []byte("window-change"))
	p = append(p, 0)
	p = putUint32(p, uint32(cols))
	p = putUint32(p, uint32(rows))
	p = putUint32(p, 0)
	p = putUint32(p, 0)
	if err := s.t.writePacket(p); err != nil {
		return err
	}
	s.width.Store(int32(cols))
	s.height.Store(int32(rows))
	return nil
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Size 返回当前 PTY 尺寸。
func (s *LinkSession) Size() (int, int) { return int(s.width.Load()), int(s.height.Load()) }

// Read 读取远端输出；超时返回 (0, nil)。
func (s *LinkSession) Read(p []byte, timeout time.Duration) (int, error) {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		s.inMu.Lock()
		if len(s.inBuf) > 0 {
			n := copy(p, s.inBuf)
			s.inBuf = s.inBuf[n:]
			s.inMu.Unlock()
			return n, nil
		}
		if s.inEOF {
			s.inMu.Unlock()
			return 0, io.EOF
		}
		s.inMu.Unlock()
		select {
		case <-s.notify:
		case <-deadline.C:
			return 0, nil
		case <-s.kaStop:
			s.inMu.Lock()
			eof := s.inEOF
			s.inMu.Unlock()
			if eof {
				return 0, io.EOF
			}
			return 0, io.ErrClosedPipe
		}
	}
}

// Write 写数据到远端通道（遵守远端窗口与最大包长）。
func (s *LinkSession) Write(p []byte, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	written := 0
	for len(p) > 0 {
		s.winMu.Lock()
		for s.remoteWindow == 0 && !s.closed.Load() {
			s.winMu.Unlock()
			if time.Now().After(deadline) {
				return written, errors.New("ssh write timeout")
			}
			time.Sleep(5 * time.Millisecond)
			s.winMu.Lock()
		}
		if s.closed.Load() {
			s.winMu.Unlock()
			return written, io.ErrClosedPipe
		}
		n := len(p)
		if n > maxChunk {
			n = maxChunk
		}
		if uint32(n) > s.remoteMaxPk {
			n = int(s.remoteMaxPk)
		}
		if uint32(n) > s.remoteWindow {
			n = int(s.remoteWindow)
		}
		s.remoteWindow -= uint32(n)
		s.winMu.Unlock()
		pkt := []byte{msgChanData}
		pkt = putUint32(pkt, s.chID)
		pkt = putString(pkt, p[:n])
		if err := s.t.writePacket(pkt); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
		if time.Now().After(deadline) && len(p) > 0 {
			return written, errors.New("ssh write timeout")
		}
	}
	return written, nil
}

func (s *LinkSession) readLoop() {
	defer s.markClosed()
	for {
		pkt, err := s.t.readPacket()
		if err != nil {
			s.finishRead()
			return
		}
		if len(pkt) == 0 {
			continue
		}
		switch pkt[0] {
		case msgChanData:
			r := &sshReader{b: pkt, off: 1}
			_ = r.uint32()
			data := r.string()
			if r.err != nil {
				continue
			}
			s.inMu.Lock()
			s.inBuf = append(s.inBuf, data...)
			s.inMu.Unlock()
			select {
			case s.notify <- struct{}{}:
			default:
			}
			// 本地窗口补充：消费后若低于半窗，立即发 WINDOW_ADJUST 补满。
			if len(data) > 0 {
				adj := []byte{msgChanWindow}
				adj = putUint32(adj, s.chID)
				adj = putUint32(adj, uint32(len(data)))
				_ = s.t.writePacket(adj)
			}
		case msgChanWindow:
			r := &sshReader{b: pkt, off: 1}
			_ = r.uint32()
			inc := r.uint32()
			if r.err == nil && inc > 0 {
				s.winMu.Lock()
				if ^uint32(0)-s.remoteWindow < inc {
					s.remoteWindow = ^uint32(0)
				} else {
					s.remoteWindow += inc
				}
				s.winMu.Unlock()
			}
		case msgChanEOF, msgChanClose:
			if pkt[0] == msgChanClose {
				cp := []byte{msgChanClose}
				cp = putUint32(cp, s.chID)
				_ = s.t.writePacket(cp)
			}
			s.finishRead()
			return
		case msgChanSuccess, msgChanFail:
			s.reqMu.Lock()
			ch := s.replyCh
			s.replyCh = nil
			s.reqMu.Unlock()
			if ch != nil {
				select {
				case ch <- pkt[0] == msgChanSuccess:
				default:
				}
			}
		case msgReqSuccess, msgReqFail:
			// 全局请求只有 keepalive 使用：服务端回 Success 或 Failure 都证明连接存活。
			// 旧 OpenSSH/Dropbear 可能对 keepalive@openssh.com 回 REQUEST_FAILURE，不能据此断链。
			s.reqMu.Lock()
			ch := s.replyCh
			s.replyCh = nil
			s.reqMu.Unlock()
			if ch != nil {
				select {
				case ch <- true:
				default:
				}
			}
		case msgGlobalReq:
			r := &sshReader{b: pkt, off: 1}
			_ = r.string()
			want := r.boolean()
			if want {
				_ = s.t.writePacket([]byte{msgReqFail})
			}
		case msgChanReq:
			r := &sshReader{b: pkt, off: 1}
			_ = r.uint32()
			_ = r.string()
			want := r.boolean()
			if want {
				fail := []byte{msgChanFail}
				_ = s.t.writePacket(fail)
			}
		case msgDisconnect:
			s.finishRead()
			return
		case msgIgnore, msgDebug, msgExtInfo, msgUnimplement, msgChanExtData:
		}
	}
}

func (s *LinkSession) finishRead() {
	s.inMu.Lock()
	s.inEOF = true
	s.inMu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *LinkSession) markClosed() {
	s.closed.Store(true)
	s.kaOnce.Do(func() { close(s.kaStop) })
	s.inMu.Lock()
	s.inEOF = true
	s.inMu.Unlock()
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *LinkSession) keepaliveLoop(interval time.Duration) {
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-s.kaStop:
			return
		case <-tk.C:
		}
		p := []byte{msgGlobalReq}
		p = putString(p, []byte("keepalive@openssh.com"))
		p = append(p, 1)
		err := s.globalRequest(p, 10*time.Second)
		if err != nil {
			if s.onKAFail != nil {
				s.onKAFail()
			}
			_ = s.Close()
			return
		}
	}
}

func (s *LinkSession) globalRequest(payload []byte, timeout time.Duration) error {
	s.reqOrder.Lock()
	defer s.reqOrder.Unlock()
	if s.closed.Load() {
		return io.ErrClosedPipe
	}
	ch := make(chan bool, 1)
	s.reqMu.Lock()
	s.replyCh = ch
	s.reqMu.Unlock()
	if err := s.t.writePacket(payload); err != nil {
		s.reqMu.Lock()
		if s.replyCh == ch {
			s.replyCh = nil
		}
		s.reqMu.Unlock()
		return err
	}
	select {
	case ok := <-ch:
		if !ok {
			return errors.New("keepalive rejected")
		}
		return nil
	case <-time.After(timeout):
		s.reqMu.Lock()
		if s.replyCh == ch {
			s.replyCh = nil
		}
		s.reqMu.Unlock()
		return errors.New("keepalive timeout")
	case <-s.kaStop:
		return io.ErrClosedPipe
	}
}

// Close 关闭会话与底层 TCP 连接（幂等）。
func (s *LinkSession) Close() error {
	s.closed.Store(true)
	s.kaOnce.Do(func() { close(s.kaStop) })
	s.finishRead()
	p := []byte{msgChanClose}
	p = putUint32(p, s.chID)
	_ = s.t.writePacket(p)
	return s.conn.Close()
}
