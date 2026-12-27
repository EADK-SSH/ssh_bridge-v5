package inbound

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
)

const (
	sshVersion        = "SSH-2.0-ssh-bridge-v5"
	maxSSHPacket      = 256 * 1024
	sshMsgDisconnect  = 1
	sshMsgIgnore      = 2
	sshMsgUnimplement = 3
	sshMsgDebug       = 4
	sshMsgServiceReq  = 5
	sshMsgServiceAcc  = 6
	sshMsgExtInfo     = 7
	sshMsgKexInit     = 20
	sshMsgNewKeys     = 21
	sshMsgKexInit2    = 30 // SSH_MSG_KEX_ECDH_INIT / SSH_MSG_KEXDH_INIT
	sshMsgKexReply    = 31
	sshMsgUserauthReq = 50
	sshMsgUserauthOk  = 52
	sshMsgUserauthBad = 51
	sshMsgGlobalReq   = 80
	sshMsgReqSuccess  = 81
	sshMsgReqFail     = 82
	sshMsgChanOpen    = 90
	sshMsgChanOpenOK  = 91
	sshMsgChanOpenBad = 92
	sshMsgChanWindow  = 93
	sshMsgChanData    = 94
	sshMsgChanExtData = 95
	sshMsgChanEOF     = 96
	sshMsgChanClose   = 97
	sshMsgChanReq     = 98
	sshMsgChanSuccess = 99
	sshMsgChanFail    = 100
)

var (
	errSSHClosed = errors.New("ssh connection closed")
	errSSHBadMac = errors.New("ssh mac mismatch")
)

type sshError struct {
	reason  uint32
	message string
}

func (e *sshError) Error() string { return e.message }

func newSSHError(reason uint32, format string, args ...any) error {
	return &sshError{reason: reason, message: fmt.Sprintf(format, args...)}
}

type sshReader struct {
	b   []byte
	off int
	err error
}

func (r *sshReader) byte() byte {
	if r.err != nil || r.off+1 > len(r.b) {
		r.err = errors.New("ssh field truncated")
		return 0
	}
	v := r.b[r.off]
	r.off++
	return v
}

func (r *sshReader) boolean() bool { return r.byte() != 0 }

func (r *sshReader) uint32() uint32 {
	if r.err != nil || r.off+4 > len(r.b) {
		r.err = errors.New("ssh field truncated")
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
		r.err = errors.New("ssh string truncated")
		return nil
	}
	v := r.b[r.off : r.off+int(n)]
	r.off += int(n)
	return v
}

func (r *sshReader) rest() []byte {
	if r.err != nil {
		return nil
	}
	v := r.b[r.off:]
	r.off = len(r.b)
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

func putNameList(b []byte, list string) []byte {
	return putString(b, []byte(list))
}

// mpint 按 SSH 类型编码大端无符号整数（含前导 0 与 uint32 长度）。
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

type sshTransport struct {
	conn          io.ReadWriter
	r             io.Reader
	clientVersion string
	serverVersion string

	wmu   chan struct{}
	seqIn uint32
	seqW  uint32

	readCipher  cipher.Stream
	writeCipher cipher.Stream
	readMAC     []byte
	writeMAC    []byte
	sessionID   []byte

	hostKey ed25519.PrivateKey
}

func newSSHTransport(conn io.ReadWriter, r io.Reader, hostKey ed25519.PrivateKey) *sshTransport {
	wmu := make(chan struct{}, 1)
	wmu <- struct{}{}
	return &sshTransport{conn: conn, r: r, wmu: wmu, hostKey: hostKey, serverVersion: sshVersion}
}

func (t *sshTransport) writeRaw(b []byte) error {
	for len(b) > 0 {
		n, err := t.conn.Write(b)
		if err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (t *sshTransport) writePacket(payload []byte) error {
	<-t.wmu
	defer func() { t.wmu <- struct{}{} }()
	return t.writePacketLocked(payload)
}

func (t *sshTransport) writePacketLocked(payload []byte) error {
	block := 8
	if t.writeCipher != nil {
		// AES 块大小为 16；RFC 4253：加密后包长必须是分组长度与 8 的较大者倍数。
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

func (t *sshTransport) readPacket() ([]byte, error) {
	var plain []byte
	if t.readCipher == nil {
		hdr := make([]byte, 4)
		if _, err := io.ReadFull(t.r, hdr); err != nil {
			return nil, err
		}
		plen := binary.BigEndian.Uint32(hdr)
		if plen < 5 || plen > maxSSHPacket {
			return nil, fmt.Errorf("ssh packet length %d out of range", plen)
		}
		plain = make([]byte, 4+int(plen))
		copy(plain, hdr)
		if _, err := io.ReadFull(t.r, plain[4:]); err != nil {
			return nil, err
		}
	} else {
		first := make([]byte, 8)
		if _, err := io.ReadFull(t.r, first); err != nil {
			return nil, err
		}
		t.readCipher.XORKeyStream(first, first)
		plen := binary.BigEndian.Uint32(first[:4])
		if plen < 5 || plen > maxSSHPacket || (4+int(plen))%aes.BlockSize != 0 {
			return nil, fmt.Errorf("ssh packet length %d out of range", plen)
		}
		plain = make([]byte, 4+int(plen))
		copy(plain, first)
		if len(plain) > 8 {
			rest := make([]byte, len(plain)-8)
			if _, err := io.ReadFull(t.r, rest); err != nil {
				return nil, err
			}
			t.readCipher.XORKeyStream(rest, rest)
			copy(plain[8:], rest)
		}
		macBuf := make([]byte, sha256.Size)
		if _, err := io.ReadFull(t.r, macBuf); err != nil {
			return nil, err
		}
		seq := t.seqIn
		mac := hmac.New(sha256.New, t.readMAC)
		var seqb [4]byte
		binary.BigEndian.PutUint32(seqb[:], seq)
		mac.Write(seqb[:])
		mac.Write(plain)
		if !hmac.Equal(mac.Sum(nil), macBuf) {
			return nil, errSSHBadMac
		}
	}
	seq := t.seqIn
	t.seqIn++
	pad := int(plain[4])
	if pad < 4 || pad > len(plain)-5 {
		return nil, fmt.Errorf("ssh invalid padding %d", pad)
	}
	payload := plain[5 : len(plain)-pad]
	_ = seq
	return payload, nil
}

func (t *sshTransport) sendDisconnect(reason uint32, msg string) {
	p := []byte{sshMsgDisconnect}
	p = putUint32(p, reason)
	p = putString(p, []byte(msg))
	p = putString(p, []byte("en"))
	_ = t.writePacket(p)
}

func (t *sshTransport) readVersionLine() error {
	buf := make([]byte, 0, 128)
	var one [1]byte
	for {
		if len(buf) >= 255 {
			return errors.New("ssh identification line too long")
		}
		if _, err := io.ReadFull(t.r, one[:]); err != nil {
			return err
		}
		if one[0] == '\n' {
			line := string(buf)
			if len(line) > 0 && line[len(line)-1] == '\r' {
				line = line[:len(line)-1]
			}
			if len(line) >= 4 && line[:4] == "SSH-" {
				t.clientVersion = line
				return nil
			}
			buf = buf[:0]
			continue
		}
		buf = append(buf, one[0])
	}
}

func (t *sshTransport) writeVersion() error {
	<-t.wmu
	defer func() { t.wmu <- struct{}{} }()
	return t.writeRaw([]byte(t.serverVersion + "\r\n"))
}

func (t *sshTransport) makeKexInit() []byte {
	p := []byte{sshMsgKexInit}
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

func parseKexInit(payload []byte) (kex, hostKey, c2sCipher, s2cCipher, c2sMAC, s2cMAC, c2sComp, s2cComp string, firstFollows bool, err error) {
	r := &sshReader{b: payload}
	r.byte()
	if len(payload) < 17 {
		return "", "", "", "", "", "", "", "", false, errors.New("ssh kexinit too short")
	}
	r.off = 17
	kex = string(r.string())
	hostKey = string(r.string())
	c2sCipher = string(r.string())
	s2cCipher = string(r.string())
	c2sMAC = string(r.string())
	s2cMAC = string(r.string())
	c2sComp = string(r.string())
	s2cComp = string(r.string())
	r.string()
	r.string()
	firstFollows = r.boolean()
	r.uint32()
	if r.err != nil {
		return "", "", "", "", "", "", "", "", false, r.err
	}
	return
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

// deriveKey 按 RFC 4253 §7.2 生成指定长度的密钥材料。
// k 为共享密钥的 mpint 编码（含 uint32 长度与前导 0），h 为交换哈希。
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

// handshake 完成版本交换、KEX、NEWKEYS、service request 与用户认证。
// 成功返回认证通过的通道名（用户名）。
func (t *sshTransport) handshake(auth func(user string) (password string, exists bool)) (string, error) {
	if err := t.writeVersion(); err != nil {
		return "", err
	}
	if err := t.readVersionLine(); err != nil {
		return "", err
	}
	serverKex := t.makeKexInit()
	if err := t.writePacket(serverKex); err != nil {
		return "", err
	}
	var clientKex []byte
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			return "", errors.New("ssh empty packet")
		}
		switch p[0] {
		case sshMsgKexInit:
			clientKex = append([]byte(nil), p...)
			goto gotKex
		case sshMsgIgnore, sshMsgDebug:
			continue
		case sshMsgDisconnect:
			return "", errors.New("ssh client disconnected during kex")
		default:
			return "", fmt.Errorf("ssh unexpected message %d before kexinit", p[0])
		}
	}
gotKex:
	kex, hostKeyAlg, c2sCipher, s2cCipher, c2sMAC, s2cMAC, c2sComp, s2cComp, firstFollows, err := parseKexInit(clientKex)
	if err != nil {
		return "", err
	}
	if chooseName(kex, []string{"curve25519-sha256", "curve25519-sha256@libssh.org"}) == "" ||
		chooseName(hostKeyAlg, []string{"ssh-ed25519"}) == "" ||
		chooseName(c2sCipher, []string{"aes128-ctr"}) == "" ||
		chooseName(s2cCipher, []string{"aes128-ctr"}) == "" ||
		chooseName(c2sMAC, []string{"hmac-sha2-256"}) == "" ||
		chooseName(s2cMAC, []string{"hmac-sha2-256"}) == "" ||
		chooseName(c2sComp, []string{"none"}) == "" ||
		chooseName(s2cComp, []string{"none"}) == "" {
		t.sendDisconnect(3, "no matching algorithm")
		return "", errors.New("ssh no matching algorithm")
	}
	if firstFollows {
		if _, err := t.readPacket(); err != nil {
			return "", err
		}
	}
	var initPayload []byte
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			return "", errors.New("ssh empty packet")
		}
		switch p[0] {
		case sshMsgKexInit2:
			initPayload = p
		case sshMsgIgnore, sshMsgDebug:
			continue
		default:
			return "", fmt.Errorf("ssh unexpected message %d waiting kex init", p[0])
		}
		if initPayload != nil {
			break
		}
	}
	r := &sshReader{b: initPayload}
	r.byte()
	qc := r.string()
	if r.err != nil || len(qc) != 32 {
		t.sendDisconnect(3, "bad client key exchange")
		return "", errors.New("ssh bad client key exchange")
	}
	curve := ecdh.X25519()
	priv, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	remotePub, err := curve.NewPublicKey(qc)
	if err != nil {
		t.sendDisconnect(3, "bad client public key")
		return "", err
	}
	secret, err := priv.ECDH(remotePub)
	if err != nil {
		t.sendDisconnect(3, "key exchange failed")
		return "", err
	}
	qs := priv.PublicKey().Bytes()
	hostPub := t.hostKey.Public().(ed25519.PublicKey)
	hostBlob := putString(nil, []byte("ssh-ed25519"))
	hostBlob = putString(hostBlob, hostPub)

	// H = SHA256(string V_C || string V_S || string I_C || string I_S ||
	//            string K_S || mpint Q_C || mpint Q_S || mpint K)
	hbuf := make([]byte, 0, len(clientKex)+len(serverKex)+256)
	hbuf = putString(hbuf, []byte(t.clientVersion))
	hbuf = putString(hbuf, []byte(t.serverVersion))
	hbuf = putString(hbuf, clientKex)
	hbuf = putString(hbuf, serverKex)
	hbuf = putString(hbuf, hostBlob)
	hbuf = putString(hbuf, qc)
	hbuf = putString(hbuf, qs)
	kmpint := mpint(secret)
	hbuf = append(hbuf, kmpint...)
	hs := sha256.Sum256(hbuf)
	h := hs[:]
	sig := ed25519.Sign(t.hostKey, h)
	sigBlob := putString(nil, []byte("ssh-ed25519"))
	sigBlob = putString(sigBlob, sig)

	reply := []byte{sshMsgKexReply}
	reply = putString(reply, hostBlob)
	reply = putString(reply, qs)
	reply = putString(reply, sigBlob)
	if err := t.writePacket(reply); err != nil {
		return "", err
	}
	if err := t.writePacket([]byte{sshMsgNewKeys}); err != nil {
		return "", err
	}
	// 发送 NEWKEYS 后下一包起使用新写密钥。
	if err := t.activateKeys(kmpint, h, true, nil); err != nil {
		return "", err
	}
	// 读取客户端 NEWKEYS（仍用旧读密钥），之后切换读密钥。
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			return "", errors.New("ssh empty packet")
		}
		switch p[0] {
		case sshMsgNewKeys:
			goto gotNewKeys
		case sshMsgIgnore, sshMsgDebug:
			continue
		default:
			return "", fmt.Errorf("ssh unexpected message %d waiting newkeys", p[0])
		}
	}
gotNewKeys:
	if err := t.activateKeys(kmpint, h, false, nil); err != nil {
		return "", err
	}

	// service request: ssh-userauth
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			return "", errors.New("ssh empty packet")
		}
		switch p[0] {
		case sshMsgServiceReq:
			rr := &sshReader{b: p}
			rr.byte()
			svc := string(rr.string())
			if rr.err != nil || svc != "ssh-userauth" {
				t.sendDisconnect(7, "service not available")
				return "", errors.New("ssh unsupported service")
			}
			acc := []byte{sshMsgServiceAcc}
			acc = putString(acc, []byte("ssh-userauth"))
			if err := t.writePacket(acc); err != nil {
				return "", err
			}
			goto authLoop
		case sshMsgIgnore, sshMsgDebug, sshMsgExtInfo:
			continue
		default:
			return "", fmt.Errorf("ssh unexpected message %d waiting service request", p[0])
		}
	}

authLoop:
	user := ""
	attempts := 0
	for {
		p, err := t.readPacket()
		if err != nil {
			return "", err
		}
		if len(p) == 0 {
			return "", errors.New("ssh empty packet")
		}
		switch p[0] {
		case sshMsgIgnore, sshMsgDebug, sshMsgExtInfo:
			continue
		case sshMsgDisconnect:
			return "", errors.New("ssh client disconnected")
		case sshMsgUserauthReq:
			rr := &sshReader{b: p}
			rr.byte()
			u := string(rr.string())
			_ = rr.string()
			method := string(rr.string())
			expected, exists := auth(u)
			if !exists {
				// 未知通道：立即拒绝并提示未知通道。
				pkt := []byte{sshMsgUserauthBad}
				pkt = putString(pkt, nil)
				pkt = append(pkt, 0)
				_ = t.writePacket(pkt)
				t.sendDisconnect(14, "unknown channel: "+u)
				return "", fmt.Errorf("ssh unknown channel %q", u)
			}
			if method == "none" {
				if expected == "" {
					user = u
					if err := t.writePacket([]byte{sshMsgUserauthOk}); err != nil {
						return "", err
					}
					return user, nil
				}
				t.sendAuthFailure()
				continue
			}
			if method == "password" {
				_ = rr.boolean()
				pass := rr.string()
				if rr.err != nil {
					t.sendDisconnect(2, "protocol error")
					return "", rr.err
				}
				if expected == "" || hmac.Equal([]byte(pass), []byte(expected)) {
					user = u
					if err := t.writePacket([]byte{sshMsgUserauthOk}); err != nil {
						return "", err
					}
					return user, nil
				}
				attempts++
				if attempts >= 3 {
					t.sendDisconnect(14, "too many authentication failures")
					return "", errors.New("ssh authentication failed")
				}
				t.sendAuthFailure()
				continue
			}
			t.sendAuthFailure()
		default:
			return "", fmt.Errorf("ssh unexpected message %d during auth", p[0])
		}
	}
}

func (t *sshTransport) sendAuthFailure() {
	pkt := []byte{sshMsgUserauthBad}
	pkt = putString(pkt, []byte("password"))
	pkt = append(pkt, 0)
	_ = t.writePacket(pkt)
}

func (t *sshTransport) activateKeys(secret, h []byte, write bool, _ []byte) error {
	sid := t.sessionID
	if len(sid) == 0 {
		sid = h
	}
	var ivLetter, keyLetter, macLetter byte
	if write {
		ivLetter, keyLetter, macLetter = 'B', 'D', 'F'
	} else {
		ivLetter, keyLetter, macLetter = 'A', 'C', 'E'
	}
	iv := deriveKey(secret, h, ivLetter, sid, aes.BlockSize)
	key := deriveKey(secret, h, keyLetter, sid, 16)
	mac := deriveKey(secret, h, macLetter, sid, sha256.Size)
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	stream := cipher.NewCTR(block, iv)
	if write {
		t.writeCipher = stream
		t.writeMAC = mac
	} else {
		t.readCipher = stream
		t.readMAC = mac
	}
	if t.sessionID == nil {
		t.sessionID = append([]byte(nil), h...)
	}
	return nil
}
