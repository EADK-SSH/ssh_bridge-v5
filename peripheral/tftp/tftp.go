// Package tftp 实现纯 Go 用户态 TFTP（RFC 1350）读/写服务与状态统计。
package tftp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ssh-bridge-v5/peripheral/share"
)

const (
	opRRQ   = 1
	opWRQ   = 2
	opDATA  = 3
	opACK   = 4
	opERROR = 5
	opOACK  = 6
)

// Config 为 TFTP 服务配置。
type Config struct {
	Enable          bool
	Port            int
	BindIP          string
	Root            string
	AllowWrite      bool
	CreateBoardDirs bool
}

// Server 是 TFTP UDP 服务。
type Server struct {
	mu       sync.Mutex
	cfg      Config
	fs       *share.FS
	conn     *net.UDPConn
	running  bool
	gen      uint64
	lastErr  string
	lastXfer map[string]any
}

// New 创建未启动的 TFTP 服务。
func New() *Server { return &Server{lastXfer: map[string]any{}} }

// Apply 应用配置：启用则监听，禁用则停止；返回可读错误（不崩溃）。
func (s *Server) Apply(fs *share.FS, cfg Config) error {
	s.mu.Lock()
	s.gen++
	old := s.conn
	s.conn = nil
	s.running = false
	s.cfg = cfg
	s.fs = fs
	s.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	if !cfg.Enable {
		s.setErr("")
		return nil
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		err := fmt.Errorf("invalid tftp port %d", cfg.Port)
		s.setErr(err.Error())
		return err
	}
	if fs == nil {
		err := errors.New("share root not configured")
		s.setErr(err.Error())
		return err
	}
	ip := net.ParseIP(cfg.BindIP)
	if cfg.BindIP != "" && ip == nil {
		err := fmt.Errorf("invalid bind_ip %q", cfg.BindIP)
		s.setErr(err.Error())
		return err
	}
	addr := &net.UDPAddr{IP: ip, Port: cfg.Port}
	if ip == nil {
		addr.IP = net.IPv4zero
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		s.setErr(err.Error())
		return err
	}
	s.mu.Lock()
	s.conn = conn
	s.running = true
	s.gen++
	myGen := s.gen
	s.mu.Unlock()
	s.setErr("")
	go s.serve(conn, myGen)
	return nil
}

func (s *Server) setErr(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

func (s *Server) serve(conn *net.UDPConn, gen uint64) {
	buf := make([]byte, 65535)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			s.mu.Lock()
			cur := s.gen == gen
			s.mu.Unlock()
			if !cur {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		if n < 4 {
			continue
		}
		pkt := append([]byte(nil), buf[:n]...)
		s.mu.Lock()
		fs := s.fs
		cfg := s.cfg
		s.mu.Unlock()
		go s.handleRequest(conn, addr, pkt, fs, cfg, gen)
	}
}

func parseCString(p []byte, off int) (string, int, bool) {
	for i := off; i < len(p); i++ {
		if p[i] == 0 {
			return string(p[off:i]), i + 1, true
		}
	}
	return "", 0, false
}

func (s *Server) handleRequest(main *net.UDPConn, addr *net.UDPAddr, pkt []byte, fs *share.FS, cfg Config, gen uint64) {
	op := binary.BigEndian.Uint16(pkt[0:2])
	if op != opRRQ && op != opWRQ {
		return
	}
	name, off, ok := parseCString(pkt, 2)
	if !ok {
		return
	}
	mode, off, ok := parseCString(pkt, off)
	if !ok {
		return
	}
	_ = mode
	blksize := share.BlksizeDefault
	wantBlksize := false
	// options: name NUL value NUL ...
	for off < len(pkt) {
		k, n1, ok1 := parseCString(pkt, off)
		if !ok1 {
			break
		}
		v, n2, ok2 := parseCString(pkt, n1)
		if !ok2 {
			break
		}
		off = n2
		if strings.EqualFold(k, "blksize") {
			wantBlksize = true
			if n, err := strconv.Atoi(v); err == nil {
				if n < 8 {
					n = 8
				}
				if n > share.BlksizeMax {
					n = share.BlksizeMax
				}
				blksize = n
			}
		}
		// tsize/timeout 等选项按协议忽略（不报错）
	}
	local, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return
	}
	defer local.Close()
	sendErr := func(code uint16, msg string) {
		b := make([]byte, 4+len(msg)+1)
		binary.BigEndian.PutUint16(b[0:2], opERROR)
		binary.BigEndian.PutUint16(b[2:4], code)
		copy(b[4:], msg)
		_, _ = local.Write(b)
	}
	if fs == nil {
		sendErr(0, "share root not configured")
		return
	}
	full, rerr := fs.Resolve(name, false)
	if rerr != nil {
		sendErr(1, "invalid path")
		return
	}
	limit := blksize * 65535
	if op == opRRQ {
		fd, err := os.Open(full)
		if err != nil {
			if os.IsNotExist(err) {
				sendErr(1, "file not found")
			} else {
				sendErr(0, "open failed")
			}
			return
		}
		defer fd.Close()
		st, err := fd.Stat()
		if err != nil || st.IsDir() {
			sendErr(1, "not a file")
			return
		}
		if st.Size() > int64(limit) {
			sendErr(3, "file too large: "+share.LimitHint)
			s.recordXfer("rrq", name, 0, blksize, false, "file too large")
			return
		}
		if wantBlksize {
			oack := make([]byte, 0, 32)
			var hdr [2]byte
			binary.BigEndian.PutUint16(hdr[:], opOACK)
			oack = append(oack, hdr[:]...)
			oack = append(oack, []byte("blksize\x00"+strconv.Itoa(blksize)+"\x00")...)
			if _, err := local.Write(oack); err != nil {
				return
			}
			if a, ok := waitAck(local, 0, 4); !ok || a != 0 {
				s.recordXfer("rrq", name, 0, blksize, false, "oack ack timeout")
				return
			}
		}
		buf := make([]byte, blksize)
		block := uint16(1)
		var sent int64
		for {
			n, er := fd.Read(buf)
			if n == 0 && er != nil {
				// 恰好整块倍数时发送 0 字节结束块
				pkt := make([]byte, 4)
				binary.BigEndian.PutUint16(pkt[0:2], opDATA)
				binary.BigEndian.PutUint16(pkt[2:4], block)
				if !sendAndWaitAck(local, pkt, block, 4) {
					s.recordXfer("rrq", name, sent, blksize, false, "ack timeout")
					return
				}
				break
			}
			pkt := make([]byte, 4+n)
			binary.BigEndian.PutUint16(pkt[0:2], opDATA)
			binary.BigEndian.PutUint16(pkt[2:4], block)
			copy(pkt[4:], buf[:n])
			if !sendAndWaitAck(local, pkt, block, 4+n*0) {
				s.recordXfer("rrq", name, sent, blksize, false, "ack timeout")
				return
			}
			sent += int64(n)
			block++
			if n < blksize {
				break
			}
			if er != nil {
				break
			}
		}
		s.recordXfer("rrq", name, sent, blksize, true, "")
		return
	}
	// WRQ
	if !fs.AllowWrite {
		sendErr(2, "write not allowed")
		return
	}
	if st, err := os.Stat(full); err == nil && st.IsDir() {
		sendErr(1, "is a directory")
		return
	}
	if err := os.MkdirAll(dirOf(full), 0o755); err != nil {
		sendErr(0, "write failed")
		return
	}
	fd, err := os.CreateTemp(dirOf(full), ".tftp-*.tmp")
	if err != nil {
		sendErr(0, "write failed")
		return
	}
	tmpName := fd.Name()
	committed := false
	defer func() {
		if !committed {
			_ = fd.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if wantBlksize {
		oack := make([]byte, 2)
		binary.BigEndian.PutUint16(oack[0:2], opOACK)
		oack = append(oack, []byte("blksize\x00"+strconv.Itoa(blksize)+"\x00")...)
		if _, err := local.Write(oack); err != nil {
			return
		}
	} else {
		if !sendAck(local, 0) {
			return
		}
	}
	expect := uint16(1)
	var total int64
	buf := make([]byte, 65535)
	for {
		n, src, err := readWithTimeout(local, buf, time.Second)
		if err != nil || !src.IP.Equal(addr.IP) {
			s.recordXfer("wrq", name, total, blksize, false, "data timeout")
			return
		}
		if n < 4 {
			continue
		}
		op2 := binary.BigEndian.Uint16(buf[0:2])
		if op2 == opERROR {
			s.recordXfer("wrq", name, total, blksize, false, "client cancel")
			return
		}
		if op2 != opDATA {
			continue
		}
		block := binary.BigEndian.Uint16(buf[2:4])
		if block == expect-1 { // 重复块重发 ACK
			sendAck(local, block)
			continue
		}
		if block != expect {
			sendErr(0, "unexpected block")
			return
		}
		payload := buf[4:n]
		if total+int64(len(payload)) > int64(limit) {
			sendErr(3, "file too large: "+share.LimitHint)
			s.recordXfer("wrq", name, total, blksize, false, "file too large")
			return
		}
		if len(payload) > 0 {
			if _, err := fd.Write(payload); err != nil {
				sendErr(0, "write failed")
				s.recordXfer("wrq", name, total, blksize, false, "write failed")
				return
			}
		}
		total += int64(len(payload))
		if !sendAck(local, block) {
			s.recordXfer("wrq", name, total, blksize, false, "ack send failed")
			return
		}
		if len(payload) < blksize {
			if err := fd.Close(); err != nil {
				sendErr(0, "write failed")
				s.recordXfer("wrq", name, total, blksize, false, "write failed")
				return
			}
			_ = os.Remove(full)
			if err := os.Rename(tmpName, full); err != nil {
				sendErr(0, "write failed")
				s.recordXfer("wrq", name, total, blksize, false, "write failed")
				return
			}
			committed = true
			s.recordXfer("wrq", name, total, blksize, true, "")
			return
		}
		expect++
	}
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == os.PathSeparator || p[i] == '/' || p[i] == '\\' {
			return p[:i]
		}
	}
	return "."
}

func readWithTimeout(c *net.UDPConn, buf []byte, d time.Duration) (int, *net.UDPAddr, error) {
	_ = c.SetReadDeadline(time.Now().Add(d))
	n, a, err := c.ReadFromUDP(buf)
	return n, a, err
}

func sendAck(c *net.UDPConn, block uint16) bool {
	var b [4]byte
	binary.BigEndian.PutUint16(b[0:2], opACK)
	binary.BigEndian.PutUint16(b[2:4], block)
	_, err := c.Write(b[:])
	return err == nil
}

func waitAck(c *net.UDPConn, want uint16, _ int) (uint16, bool) {
	buf := make([]byte, 1024)
	for i := 0; i < 10; i++ {
		n, _, err := readWithTimeout(c, buf, time.Second)
		if err != nil {
			continue
		}
		if n >= 4 && binary.BigEndian.Uint16(buf[0:2]) == opACK {
			b := binary.BigEndian.Uint16(buf[2:4])
			if b == want {
				return b, true
			}
		}
		if n >= 4 && binary.BigEndian.Uint16(buf[0:2]) == opERROR {
			return 0, false
		}
	}
	return 0, false
}

func sendAndWaitAck(c *net.UDPConn, pkt []byte, block uint16, _ int) bool {
	buf := make([]byte, 1024)
	for attempt := 0; attempt < 11; attempt++ {
		if _, err := c.Write(pkt); err != nil {
			return false
		}
		n, _, err := readWithTimeout(c, buf, time.Second)
		if err != nil {
			continue
		}
		if n >= 4 {
			op := binary.BigEndian.Uint16(buf[0:2])
			if op == opACK && binary.BigEndian.Uint16(buf[2:4]) == block {
				return true
			}
			if op == opERROR {
				return false
			}
		}
	}
	return false
}

func (s *Server) recordXfer(op, path string, bytes int64, blksize int, ok bool, errMsg string) {
	s.mu.Lock()
	s.lastXfer = map[string]any{
		"last_xfer_at":      time.Now().UTC().Format(time.RFC3339Nano),
		"last_xfer_op":      op,
		"last_xfer_path":    path,
		"last_xfer_bytes":   bytes,
		"last_xfer_blksize": blksize,
		"last_xfer_ok":      ok,
	}
	if errMsg != "" {
		s.lastXfer["last_xfer_error"] = errMsg
	} else {
		s.lastXfer["last_xfer_error"] = ""
	}
	s.mu.Unlock()
}

// Status 返回 /tftp/status 字段。
func (s *Server) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	root := ""
	if s.fs != nil {
		root = s.fs.AbsRoot()
	}
	out := map[string]any{
		"running":                   s.running,
		"enable":                    s.cfg.Enable,
		"port":                      s.cfg.Port,
		"root":                      root,
		"bind_ip":                   s.cfg.BindIP,
		"blksize_default":           share.BlksizeDefault,
		"blksize_max":               share.BlksizeMax,
		"max_bytes_default_blksize": share.MaxBytesDefaultBlock,
		"limit_hint":                share.LimitHint,
		"error":                     s.lastErr,
		"last_xfer_at":              "",
		"last_xfer_op":              "",
		"last_xfer_path":            "",
		"last_xfer_bytes":           int64(0),
		"last_xfer_blksize":         share.BlksizeDefault,
		"last_xfer_ok":              false,
		"last_xfer_error":           "",
	}
	for k, v := range s.lastXfer {
		out[k] = v
	}
	return out
}

// Running 返回是否监听中。
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Close 停止监听。
func (s *Server) Close() {
	_ = s.Apply(nil, Config{})
}
