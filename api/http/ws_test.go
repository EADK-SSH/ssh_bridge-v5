package httpapi

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"ssh-bridge-v5/core/bridge"
)

type wsTestClient struct {
	conn net.Conn
	br   *bufio.Reader
}

// dialWS 手工完成 WebSocket 握手并返回客户端（status!=101 时 respBody 为响应体）。
func dialWS(t *testing.T, srvURL, path string) (*wsTestClient, int, http.Header, []byte) {
	t.Helper()
	u, err := url.Parse(srvURL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", u.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	key := "dGhlIHNhbXBsZSBub25jZQ=="
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\n"+
		"Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", path, u.Host, key)
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("write handshake: %v", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read status: %v", err)
	}
	parts := strings.Fields(statusLine)
	code := 0
	if len(parts) >= 2 {
		fmt.Sscanf(parts[1], "%d", &code)
	}
	hdr := http.Header{}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read header: %v", err)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
		k, v, _ := strings.Cut(line, ":")
		hdr.Add(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	var body []byte
	if code != http.StatusSwitchingProtocols {
		if cl := hdr.Get("Content-Length"); cl != "" {
			n := 0
			fmt.Sscanf(cl, "%d", &n)
			body = make([]byte, n)
			_, _ = io.ReadFull(br, body)
		}
		_ = conn.Close()
		return nil, code, hdr, body
	}
	_ = conn.SetDeadline(time.Time{})
	return &wsTestClient{conn: conn, br: br}, code, hdr, body
}

func (c *wsTestClient) close() { _ = c.conn.Close() }

// wsSettle 等握手后的订阅游标在服务端落定（无 since 连接钉住当前 total 的时刻），
// 避免测试在服务端取快照前就追加数据导致数据被钉进初始 total。
func wsSettle() { time.Sleep(80 * time.Millisecond) }

func (c *wsTestClient) readFrame(timeout time.Duration) (byte, []byte, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return 0, nil, err
	}
	op := hdr[0] & 0x0F
	masked := hdr[1]&0x80 != 0
	ln := uint64(hdr[1] & 0x7F)
	if ln == 126 {
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return 0, nil, err
		}
		ln = uint64(binary.BigEndian.Uint16(ext[:]))
	} else if ln == 127 {
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return 0, nil, err
		}
		ln = binary.BigEndian.Uint64(ext[:])
	}
	payload := make([]byte, int(ln))
	if ln > 0 {
		if _, err := io.ReadFull(c.br, payload); err != nil {
			return 0, nil, err
		}
	}
	if masked {
		var mask [4]byte
		_ = mask
	}
	return op, payload, nil
}

func (c *wsTestClient) writeRawFrame(fin bool, op byte, payload []byte) error {
	var b bytes.Buffer
	b0 := op & 0x0F
	if fin {
		b0 |= 0x80
	}
	b.WriteByte(b0)
	n := len(payload)
	switch {
	case n < 126:
		b.WriteByte(0x80 | byte(n))
	case n <= 0xFFFF:
		b.WriteByte(0x80 | 126)
		var ext [2]byte
		binary.BigEndian.PutUint16(ext[:], uint16(n))
		b.Write(ext[:])
	default:
		b.WriteByte(0x80 | 127)
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		b.Write(ext[:])
	}
	mask := [4]byte{0x11, 0x22, 0x33, 0x44}
	b.Write(mask[:])
	for i, ch := range payload {
		b.WriteByte(ch ^ mask[i%4])
	}
	_, err := c.conn.Write(b.Bytes())
	return err
}

func (c *wsTestClient) writeFrame(op byte, payload []byte) error {
	return c.writeRawFrame(true, op, payload)
}

func closeCodeOf(t *testing.T, payload []byte) (uint16, string) {
	t.Helper()
	if len(payload) < 2 {
		t.Fatalf("close 帧载荷不足 2 字节: %q", payload)
	}
	return binary.BigEndian.Uint16(payload[:2]), string(payload[2:])
}

func TestWSLogTagsModeInterleavesInputTagFrames(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	if id := ch.RecordInput(bridge.InputKindAgent); id != 1 {
		t.Fatalf("agent id=%d", id)
	}
	ch.Ring().Append([]byte("hello"))
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	c, code, _, body := dialWS(t, srv.URL, "/ws/log?board=A&since=0&epoch=0&tags=1")
	if code != 101 {
		t.Fatalf("upgrade code=%d body=%s", code, body)
	}
	defer c.close()
	expectInputTag := func(wantKind string, wantID uint64, wantOffset uint64) {
		t.Helper()
		op, payload, err := c.readFrame(2 * time.Second)
		if err != nil || op != wsOpText {
			t.Fatalf("tag frame: op=%d err=%v payload=%q", op, err, payload)
		}
		var msg struct {
			Type   string `json:"type"`
			Kind   string `json:"kind"`
			ID     uint64 `json:"id"`
			Offset uint64 `json:"offset"`
		}
		if err := json.Unmarshal(payload, &msg); err != nil {
			t.Fatalf("tag JSON: %v (%q)", err, payload)
		}
		if msg.Type != "input_tag" || msg.Kind != wantKind || msg.ID != wantID || msg.Offset != wantOffset {
			t.Fatalf("tag msg=%+v want kind=%s id=%d off=%d", msg, wantKind, wantID, wantOffset)
		}
	}
	expectInputTag(bridge.InputKindAgent, 1, 0)
	op, payload, err := c.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "hello" {
		t.Fatalf("history data: op=%d err=%v payload=%q", op, err, payload)
	}

	// 人工输入边界后输出：先推 human 标签再推字节。
	ch.RecordInput(bridge.InputKindHuman)
	ch.Ring().Append([]byte("human\n"))
	expectInputTag(bridge.InputKindHuman, 0, 5)
	op, payload, err = c.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "human\n" {
		t.Fatalf("human data: op=%d err=%v payload=%q", op, err, payload)
	}

	// 第二次 Agent 输入：ID 递增，颜色种子不同。
	if id := ch.RecordInput(bridge.InputKindAgent); id != 2 {
		t.Fatalf("second agent id=%d", id)
	}
	ch.Ring().Append([]byte("out2"))
	expectInputTag(bridge.InputKindAgent, 2, 11)
	op, payload, err = c.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "out2" {
		t.Fatalf("second agent data: op=%d err=%v payload=%q", op, err, payload)
	}
}

func TestWSLogHandshakePushUplinkPingClose(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append([]byte("before\n"))
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	c, code, hdr, body := dialWS(t, srv.URL, "/ws/log?board=A")
	if code != 101 {
		t.Fatalf("握手应 101，实际 %d %s", code, body)
	}
	wantAccept := base64.StdEncoding.EncodeToString(sha1Sum("dGhlIHNhbXBsZSBub25jZQ==" + wsGUID))
	if got := hdr.Get("Sec-WebSocket-Accept"); got != wantAccept || got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("Sec-WebSocket-Accept=%q want %q", got, wantAccept)
	}
	defer c.close()
	wsSettle()

	// 无 since：不回放旧内容，只推新字节
	ch.Ring().Append([]byte("hello"))
	op, payload, err := c.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "hello" {
		t.Fatalf("首个推送帧不符: op=%d payload=%q err=%v", op, payload, err)
	}
	// 上行文本帧 → WriteBytes 入队（4 字节）
	if err := c.writeFrame(wsOpText, []byte("cmd\n")); err != nil {
		t.Fatalf("write text: %v", err)
	}
	// 上行二进制分片帧 "ab" + "cd" → 4 字节
	if err := c.writeRawFrame(false, wsOpBinary, []byte("ab")); err != nil {
		t.Fatal(err)
	}
	if err := c.writeRawFrame(true, wsOpCont, []byte("cd")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		rec := rawReq(t, s.Handler(), "GET", "/channel/stats?board=A", "")
		var st map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &st)
		if st["tx_queue_bytes"] == float64(8) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("上行帧应入队 8 字节，stats=%v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Ping → Pong 同载荷
	if err := c.writeFrame(wsOpPing, []byte("pp")); err != nil {
		t.Fatal(err)
	}
	op, payload, err = c.readFrame(2 * time.Second)
	if err != nil || op != wsOpPong || string(payload) != "pp" {
		t.Fatalf("Pong 不符: op=%d payload=%q err=%v", op, payload, err)
	}
	// Close → 回 Close(1000)
	if err := c.writeFrame(wsOpClose, []byte{0x03, 0xE8}); err != nil {
		t.Fatal(err)
	}
	op, payload, err = c.readFrame(2 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("应回 Close 帧: op=%d err=%v", op, err)
	}
	if cc, reason := closeCodeOf(t, payload); cc != 1000 || reason != "" {
		t.Fatalf("回 Close 码=%d reason=%q", cc, reason)
	}
}

func sha1Sum(s string) []byte {
	sum := sha1.Sum([]byte(s))
	return sum[:]
}

func TestWSLogResyncCloseCodes(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	ch.Ring().Append([]byte("abcdef"))
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	cases := []struct {
		name   string
		path   string
		code   uint16
		reason string
	}{
		{"since>total", "/ws/log?board=A&since=10&epoch=0", 4001, "resync: since"},
		{"epoch-mismatch", "/ws/log?board=A&since=2&epoch=9", 4001, "resync: epoch"},
	}
	for _, tc := range cases {
		c, code, _, _ := dialWS(t, srv.URL, tc.path)
		if code != 101 {
			t.Fatalf("%s 握手应 101，实际 %d", tc.name, code)
		}
		op, payload, err := c.readFrame(2 * time.Second)
		if err != nil || op != wsOpClose {
			t.Fatalf("%s 应收到 Close: op=%d err=%v", tc.name, op, err)
		}
		cc, reason := closeCodeOf(t, payload)
		if cc != tc.code || reason != tc.reason {
			t.Fatalf("%s Close=%d %q want %d %q", tc.name, cc, reason, tc.code, tc.reason)
		}
		c.close()
	}

	// truncated：覆盖后 since 早于 total-cap
	ch.Ring().Append(bytes.Repeat([]byte("z"), 65536))
	c, code, _, _ := dialWS(t, srv.URL, "/ws/log?board=A&since=0&epoch=0")
	if code != 101 {
		t.Fatalf("truncated 握手应 101: %d", code)
	}
	op, payload, err := c.readFrame(2 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("truncated 应 Close: %d %v", op, err)
	}
	if cc, reason := closeCodeOf(t, payload); cc != 4001 || reason != "resync: truncated" {
		t.Fatalf("truncated Close=%d %q", cc, reason)
	}
	c.close()

	// 合法 since/epoch：先补发 [since,total)，再接实时
	// 当前 total = 6+65536，cap=65536，环内有效起点=6
	from := uint64(6 + 65536 - 5)
	c, code, _, _ = dialWS(t, srv.URL, fmt.Sprintf("/ws/log?board=A&since=%d&epoch=0", from))
	if code != 101 {
		t.Fatalf("合法游标握手应 101: %d", code)
	}
	op, payload, err = c.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "zzzzz" {
		t.Fatalf("补发帧不符: op=%d payload=%q err=%v", op, payload, err)
	}
	ch.Ring().Append([]byte("tail"))
	op, payload, err = c.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "tail" {
		t.Fatalf("实时帧不符: op=%d payload=%q err=%v", op, payload, err)
	}
	c.close()

	// 参数/寻址错误（HTTP 400/404 JSON，非升级）
	h := s.Handler()
	for path, want := range map[string]int{
		"/ws/log?board=A&since=1":         400,
		"/ws/log?board=A&epoch=0":         400,
		"/ws/log?board=A&since=x&epoch=0": 400,
	} {
		rec := rawReq(t, h, "GET", path, "")
		if rec.Code != want {
			t.Fatalf("%s 应 %d: %d %q", path, want, rec.Code, rec.Body.String())
		}
	}
	if rec := rawReq(t, h, "GET", "/ws/log?board=A", ""); rec.Code != 400 || !strings.Contains(rec.Body.String(), "websocket upgrade required") {
		t.Fatalf("无 Upgrade 头应 400 websocket upgrade required: %d %q", rec.Code, rec.Body.String())
	}
	if rec := rawReq(t, h, "GET", "/ws/log?link=L", ""); rec.Code != 404 {
		t.Fatalf("link 应 404: %d", rec.Code)
	}
	if rec := rawReq(t, h, "GET", "/ws/log?board=NOPE", ""); rec.Code != 404 {
		t.Fatalf("未知 board 应 404: %d", rec.Code)
	}
	if rec := rawReq(t, h, "GET", "/ws/log", ""); rec.Code != 400 {
		t.Fatalf("缺 board 应 400: %d", rec.Code)
	}
}

func TestWSLogSoftClearAndRebuildResync(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	ch, _ := mgr.SerialChannel("A")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	c, code, _, _ := dialWS(t, srv.URL, "/ws/log?board=A")
	if code != 101 {
		t.Fatalf("握手 %d", code)
	}
	wsSettle()
	ch.Ring().Append([]byte("x"))
	if op, payload, err := c.readFrame(2 * time.Second); err != nil || op != wsOpBinary || string(payload) != "x" {
		t.Fatalf("推送帧不符: %d %q %v", op, payload, err)
	}
	// 软清 → epoch+1 → 4001 resync: epoch
	rawReq(t, s.Handler(), "POST", "/log/clear", `{"board":"A"}`)
	op, payload, err := c.readFrame(2 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("软清后应 Close: %d %v", op, err)
	}
	if cc, reason := closeCodeOf(t, payload); cc != 4001 || reason != "resync: epoch" {
		t.Fatalf("软清 Close=%d %q", cc, reason)
	}
	c.close()

	// 通道重建（连接字段签名变化）→ 旧通道关闭 → 4001 resync: epoch
	c2, code, _, _ := dialWS(t, srv.URL, "/ws/log?board=A")
	if code != 101 {
		t.Fatalf("握手2 %d", code)
	}
	wsSettle()
	ch.Ring().Append([]byte("y"))
	op, payload, err = c2.readFrame(2 * time.Second)
	if err != nil || op != wsOpBinary || string(payload) != "y" {
		t.Fatalf("推送帧2不符: %d %q %v", op, payload, err)
	}
	mgr.ApplyConfig(map[string]any{
		"default": map[string]any{"buffer_size": float64(131072)},
		"boards": map[string]any{"A": map[string]any{
			"serial_device": "/dev/nonexistent", "auto_open": false, "enable": true,
			"log_enabled": false, "log_dir": "logs",
		}},
	})
	op, payload, err = c2.readFrame(2 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("重建后应 Close: %d %v", op, err)
	}
	if cc, reason := closeCodeOf(t, payload); cc != 4001 || reason != "resync: epoch" {
		t.Fatalf("重建 Close=%d %q", cc, reason)
	}
	c2.close()
}

func TestWSLogOversizeAndBadFrames(t *testing.T) {
	s, mgr := newLogTestServer(t, nil)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	// 单帧 >1MiB → 1009，且不写入
	c, code, _, _ := dialWS(t, srv.URL, "/ws/log?board=A")
	if code != 101 {
		t.Fatalf("握手 %d", code)
	}
	big := bytes.Repeat([]byte("x"), wsMaxMessage+1)
	if err := c.writeFrame(wsOpBinary, big); err != nil {
		t.Fatal(err)
	}
	op, payload, err := c.readFrame(3 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("超大帧应 Close: %d %v", op, err)
	}
	if cc, _ := closeCodeOf(t, payload); cc != wsCloseTooBig {
		t.Fatalf("超大帧 Close=%d want 1009", cc)
	}
	c.close()
	ch, _ := mgr.SerialChannel("A")
	if st, _ := json.Marshal(ch.Stats()); !strings.Contains(string(st), `"tx_queue_bytes":0`) {
		t.Fatalf("超大帧不应写入队列: %s", st)
	}

	// 未掩码客户端帧 → 1002
	c2, _, _, _ := dialWS(t, srv.URL, "/ws/log?board=A")
	// 手写一个未掩码 ping 帧
	_, _ = c2.conn.Write([]byte{0x89, 0x00})
	op, payload, err = c2.readFrame(2 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("未掩码应 Close: %d %v", op, err)
	}
	if cc, _ := closeCodeOf(t, payload); cc != wsCloseProtocolErr {
		t.Fatalf("未掩码 Close=%d want 1002", cc)
	}
	c2.close()

	// 非法 UTF-8 文本帧 → 1007
	c3, _, _, _ := dialWS(t, srv.URL, "/ws/log?board=A")
	if err := c3.writeFrame(wsOpText, []byte{0xff, 0xfe}); err != nil {
		t.Fatal(err)
	}
	op, payload, err = c3.readFrame(2 * time.Second)
	if err != nil || op != wsOpClose {
		t.Fatalf("非法 UTF-8 应 Close: %d %v", op, err)
	}
	if cc, _ := closeCodeOf(t, payload); cc != wsCloseBadPayload {
		t.Fatalf("非法 UTF-8 Close=%d want 1007", cc)
	}
	c3.close()
}
