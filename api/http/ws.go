package httpapi

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/service/events"
)

// ---- 标准库自实现 RFC 6455 WebSocket（零第三方依赖，设计文档 §2.8） ----

const (
	wsGUID             = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	wsMaxMessage       = 1 << 20 // 单帧/重组消息上限 1MiB，超出 1009
	wsMaxPending       = 256 << 10
	wsCloseResync      = 4001 // 游标失配：reason = resync: epoch/since/truncated
	wsOpCont           = 0x0
	wsOpText           = 0x1
	wsOpBinary         = 0x2
	wsOpClose          = 0x8
	wsOpPing           = 0x9
	wsOpPong           = 0xA
	wsCloseNormal      = 1000
	wsCloseProtocolErr = 1002
	wsCloseBadPayload  = 1007
	wsCloseTooBig      = 1009
)

// headerContainsToken 判断逗号分隔的头值中是否含指定 token（大小写不敏感）。
func headerContainsToken(header, token string) bool {
	for _, part := range strings.Split(header, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}

type wsFrame struct {
	opcode  byte
	payload []byte
}

// wsWriter 是 WebSocket 连接的唯一写执行体：控制帧（Pong/Close）优先，数据帧走缓冲队列；
// 通过 pending 统计待发数据字节数实现 256KiB 背压阈值。
type wsWriter struct {
	conn     net.Conn
	br       *bufio.Reader
	ctrl     chan wsFrame
	data     chan wsFrame
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once

	pending   atomic.Int64 // 已入队尚未写完的数据帧字节数
	closeSent atomic.Bool
}

func newWSWriter(conn net.Conn, br *bufio.Reader) *wsWriter {
	w := &wsWriter{
		conn: conn,
		br:   br,
		ctrl: make(chan wsFrame, 16),
		data: make(chan wsFrame, 128),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go w.loop()
	return w
}

func (w *wsWriter) forceStop() {
	w.stopOnce.Do(func() { close(w.stop) })
}

// closeWith 发送 Close 帧（只需调用一次，CAS 保证只发第一帧）；writer 写完 Close 帧后退出。
func (w *wsWriter) closeWith(code uint16, reason string) {
	if !w.closeSent.CompareAndSwap(false, true) {
		return
	}
	payload := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(payload[:2], code)
	copy(payload[2:], reason)
	select {
	case w.ctrl <- wsFrame{opcode: wsOpClose, payload: payload}:
	case <-w.done:
	case <-time.After(150 * time.Millisecond):
	}
}

// sendData 尝试把一段 RX 字节作为 BINARY 帧入队；待发数据将超过 256KiB 时返回 false
// （调用方跳过本轮且不推进游标，实现 WS 背压）。
func (w *wsWriter) sendData(p []byte) bool {
	if len(p) == 0 {
		return true
	}
	n := int64(len(p))
	if w.pending.Load()+n > wsMaxPending {
		return false
	}
	w.pending.Add(n)
	select {
	case w.data <- wsFrame{opcode: wsOpBinary, payload: p}:
		return true
	case <-w.done:
		w.pending.Add(-n)
		return false
	case <-w.stop:
		w.pending.Add(-n)
		return false
	}
}

// sendBatch 原子地把一组按顺序排列的数据帧（BINARY/TEXT 混排）入队：
// 待发字节超过 256KiB 时整批拒绝，调用方跳过本轮且不推进游标，避免半批发送导致下一轮重复。
func (w *wsWriter) sendBatch(frames []wsFrame) bool {
	if len(frames) == 0 {
		return true
	}
	var total int64
	for _, f := range frames {
		total += int64(len(f.payload))
	}
	if w.pending.Load()+total > wsMaxPending {
		return false
	}
	w.pending.Add(total)
	for i, f := range frames {
		select {
		case w.data <- f:
		case <-w.done:
			w.pending.Add(-batchBytes(frames[i:]))
			return false
		case <-w.stop:
			w.pending.Add(-batchBytes(frames[i:]))
			return false
		}
	}
	return true
}

func batchBytes(frames []wsFrame) int64 {
	var n int64
	for _, f := range frames {
		n += int64(len(f.payload))
	}
	return n
}

func (w *wsWriter) enqueueCtrl(f wsFrame) bool {
	select {
	case w.ctrl <- f:
		return true
	case <-w.done:
		return false
	default:
		return false
	}
}

func (w *wsWriter) loop() {
	defer close(w.done)
	for {
		// 控制帧优先
		select {
		case f := <-w.ctrl:
			if !w.writeFrame(f) || f.opcode == wsOpClose {
				return
			}
			continue
		default:
		}
		select {
		case f := <-w.ctrl:
			if !w.writeFrame(f) || f.opcode == wsOpClose {
				return
			}
		case f := <-w.data:
			w.pending.Add(-int64(len(f.payload)))
			if !w.writeFrame(f) {
				return
			}
		case <-w.stop:
			return
		}
	}
}

// writeFrame 写出一帧（服务端帧不加掩码，FIN=1，不设 RSV）。
func (w *wsWriter) writeFrame(f wsFrame) bool {
	n := len(f.payload)
	hdr := make([]byte, 0, 10)
	hdr = append(hdr, 0x80|f.opcode)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, 127)
		hdr = append(hdr, ext[:]...)
	}
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := w.conn.Write(hdr); err != nil {
		return false
	}
	if n > 0 {
		if _, err := w.conn.Write(f.payload); err != nil {
			return false
		}
	}
	return true
}

// readLoop 解析客户端帧（必须掩码）：数据帧重组后经 channel.WriteBytes 入队（TEXT/BINARY 等价，
// 不经 Agent 锁）；Ping→Pong；Close→回 Close 并退出；协议错误/超大/非法 UTF-8 按标准关闭码关闭。
func (w *wsWriter) readLoop(ch *bridge.SerialChannel) {
	br := w.br
	var frag []byte
	var fragOp byte
	fragActive := false

	deliver := func(op byte, data []byte) bool {
		if op == wsOpText && !utf8.Valid(data) {
			w.closeWith(wsCloseBadPayload, "invalid utf-8")
			return false
		}
		if len(data) > 0 {
			// 网页键入/粘贴属于人工输入：恢复默认色并记输入边界。
			ch.RecordInput(bridge.InputKindHuman)
			// 大段粘贴可能瞬间超过 64KiB TX 队列；等待 TX 腾出空间后顺序入队，绝不静默丢弃。
			_ = ch.WriteBytesWait(data, w.stop)
		}
		return true
	}

	for {
		var hdr [2]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return
		}
		fin := hdr[0]&0x80 != 0
		rsv := hdr[0] & 0x70
		op := hdr[0] & 0x0F
		masked := hdr[1]&0x80 != 0
		ln := uint64(hdr[1] & 0x7F)
		if rsv != 0 || !masked {
			w.closeWith(wsCloseProtocolErr, "protocol error")
			return
		}
		if ln == 126 {
			var ext [2]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return
			}
			ln = uint64(binary.BigEndian.Uint16(ext[:]))
		} else if ln == 127 {
			var ext [8]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return
			}
			ln = binary.BigEndian.Uint64(ext[:])
			if ln>>63 != 0 {
				w.closeWith(wsCloseProtocolErr, "protocol error")
				return
			}
		}
		isControl := op >= 0x8
		if isControl && (!fin || ln > 125) {
			w.closeWith(wsCloseProtocolErr, "protocol error")
			return
		}
		if ln > wsMaxMessage {
			// 单帧/单条消息超 1MiB：不写入队列，发 1009 关闭。关闭前对 ≤4MiB 的帧做有界排空，
			// 否则 Windows 上带着未读接收数据 close 会发 RST，把已写出的 Close 帧吞掉。
			var mask [4]byte
			if _, err := io.ReadFull(br, mask[:]); err == nil && ln <= 4*wsMaxMessage {
				_ = w.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
				_, _ = io.CopyN(io.Discard, br, int64(ln))
				_ = w.conn.SetReadDeadline(time.Time{})
			}
			w.closeWith(wsCloseTooBig, "message too big")
			return
		}
		var mask [4]byte
		if _, err := io.ReadFull(br, mask[:]); err != nil {
			return
		}
		payload := make([]byte, int(ln))
		if ln > 0 {
			if _, err := io.ReadFull(br, payload); err != nil {
				return
			}
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}

		switch op {
		case wsOpClose:
			w.closeWith(wsCloseNormal, "")
			return
		case wsOpPing:
			p := make([]byte, len(payload))
			copy(p, payload)
			w.enqueueCtrl(wsFrame{opcode: wsOpPong, payload: p})
		case wsOpPong:
			// 忽略
		case wsOpText, wsOpBinary:
			if fragActive {
				w.closeWith(wsCloseProtocolErr, "protocol error")
				return
			}
			if fin {
				if !deliver(op, payload) {
					return
				}
			} else {
				frag = append(frag[:0], payload...)
				fragOp = op
				fragActive = true
			}
		case wsOpCont:
			if !fragActive {
				w.closeWith(wsCloseProtocolErr, "protocol error")
				return
			}
			if len(frag)+len(payload) > wsMaxMessage {
				w.closeWith(wsCloseTooBig, "message too big")
				return
			}
			frag = append(frag, payload...)
			if fin {
				data := frag
				frag = nil
				fragActive = false
				if !deliver(fragOp, data) {
					return
				}
			}
		default:
			w.closeWith(wsCloseProtocolErr, "protocol error")
			return
		}
	}
}

// handleWSLog 实现 GET /ws/log（设计文档 §2.8）：
//   - 无 since/epoch：钉住当前 total/epoch，只收之后的新字节（BINARY 帧）；
//   - 带 since/epoch：握手后立即校验，epoch 不符→4001 resync: epoch、since>total→4001 resync: since、
//     since 早于 total-cap→4001 resync: truncated；合法则先补发 [since,total) 再实时；
//   - 上行 TEXT/BINARY 帧体直接 WriteBytes 入队；
//   - 背压：待发 >256KiB 跳过本轮且不推进游标；恢复时游标早于 total-cap 直接 4001 resync: truncated；
//   - 软清/重建/删除（epoch 变化或通道关闭）→ 4001 resync: epoch。
func (s *Server) handleWSLog(w http.ResponseWriter, r *http.Request) {
	ch, chName, ok := s.resolveLogChannel(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	hasSince := q.Has("since")
	hasEpoch := q.Has("epoch")
	tagsMode := truthyParam(q.Get("tags"))
	if hasSince != hasEpoch {
		WriteError(w, http.StatusBadRequest, "since and epoch required together")
		return
	}
	var since uint64
	var wantEpoch uint32
	if hasSince {
		var valid bool
		since, wantEpoch, valid = parseSinceEpoch(q.Get("since"), q.Get("epoch"))
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid since or epoch")
			return
		}
	}
	if !headerContainsToken(r.Header.Get("Upgrade"), "websocket") ||
		!headerContainsToken(r.Header.Get("Connection"), "upgrade") ||
		strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key")) == "" {
		WriteError(w, http.StatusBadRequest, "websocket upgrade required")
		return
	}
	if v := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")); v != "" && v != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		WriteError(w, http.StatusUpgradeRequired, "unsupported websocket version")
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	sum := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n")
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return
	}

	ring := ch.Ring()
	ws := newWSWriter(conn, rw.Reader)
	remoteHost := ""
	if rh, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		remoteHost = rh
	} else {
		remoteHost = r.RemoteAddr
	}
	var remotePtr *string
	if remoteHost != "" {
		remotePtr = events.StrPtr(remoteHost)
	}
	s.emit(events.Event{
		Kind:    "session",
		Op:      "session.open",
		Channel: events.StrPtr(chName),
		Actor:   events.Actor{Type: "human", Remote: remotePtr},
		OK:      true,
		Detail:  map[string]any{"protocol": "ws", "phase": "open"},
	})
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		ws.readLoop(ch)
	}()

	closeCode := uint16(0)
	closeReason := ""
	var cursor uint64
	var connEpoch uint32
	// sendChunk 在 tags=1 模式下把一段原始日志按输入来源标签切分：
	// 先发 TEXT 帧 {"type":"input_tag",...}，再发该段 BINARY 字节；默认模式原样发 BINARY。
	sendChunk := func(data []byte, start uint64) bool {
		if len(data) == 0 {
			return true
		}
		if !tagsMode {
			return ws.sendData(data)
		}
		end := start + uint64(len(data))
		tags := ch.InputTagsRange(start, end)
		frames := make([]wsFrame, 0, 1+len(tags)*2)
		pos := uint64(0)
		flush := func(upto uint64) {
			if upto <= pos {
				return
			}
			frames = append(frames, wsFrame{opcode: wsOpBinary, payload: data[pos:upto]})
			pos = upto
		}
		for _, tag := range tags {
			p := uint64(0)
			if tag.Offset > start {
				p = tag.Offset - start
			}
			if p > uint64(len(data)) {
				p = uint64(len(data))
			}
			if p > pos {
				flush(p)
			}
			raw, _ := json.Marshal(map[string]any{
				"type": "input_tag", "offset": tag.Offset, "id": tag.ID, "kind": tag.Kind,
			})
			frames = append(frames, wsFrame{opcode: wsOpText, payload: raw})
		}
		flush(uint64(len(data)))
		return ws.sendBatch(frames)
	}

	if hasSince {
		res, cerr := ch.LogCursor(since, wantEpoch)
		switch {
		case cerr != nil:
			closeCode, closeReason = wsCloseResync, "resync: since"
		case !res.EpochOK:
			closeCode, closeReason = wsCloseResync, "resync: epoch"
		case res.Truncated:
			closeCode, closeReason = wsCloseResync, "resync: truncated"
		default:
			cursor, connEpoch = res.Total, res.Epoch
			if len(res.Data) > 0 {
				_ = sendChunk(res.Data, since)
			}
		}
	} else {
		snap := ring.Snapshot(false)
		cursor, connEpoch = snap.Total, snap.Epoch
	}

	if closeCode == 0 {
		tick := time.NewTicker(2 * time.Millisecond)
	loop:
		for {
			select {
			case <-readerDone:
				break loop
			case <-ws.done:
				closeCode = wsCloseNormal
				break loop
			default:
			}
			if ch.Closed() || ring.Epoch() != connEpoch {
				closeCode, closeReason = wsCloseResync, "resync: epoch"
				break loop
			}
			res, cerr := ch.LogCursor(cursor, connEpoch)
			if cerr != nil || !res.EpochOK {
				closeCode, closeReason = wsCloseResync, "resync: epoch"
				break loop
			}
			if res.Truncated {
				closeCode, closeReason = wsCloseResync, "resync: truncated"
				break loop
			}
			if len(res.Data) > 0 {
				if sendChunk(res.Data, cursor) {
					cursor += uint64(len(res.Data))
				} else {
					// 背压：本轮跳过且不推进游标，稍候重试；期间若游标被覆盖，下一轮以 truncated 关闭。
					select {
					case <-time.After(2 * time.Millisecond):
					case <-readerDone:
						break loop
					case <-ws.done:
						closeCode = wsCloseNormal
						break loop
					}
					continue
				}
			}
			wait := ring.WaitChan()
			select {
			case <-wait:
			case <-tick.C:
			case <-readerDone:
				break loop
			case <-ws.done:
				closeCode = wsCloseNormal
				break loop
			}
		}
		tick.Stop()
	}
	if closeCode == wsCloseResync {
		ws.closeWith(closeCode, closeReason)
	} else if closeCode == wsCloseNormal && !ws.closeSent.Load() {
		ws.closeWith(wsCloseNormal, "")
	}
	select {
	case <-ws.done:
	case <-time.After(500 * time.Millisecond):
	}
	ws.forceStop()
	_ = conn.Close()
	<-readerDone
	// 把关闭码/原因补记到 session.close（defer 中读取局部变量）。
	s.emit(events.Event{
		Kind:    "session",
		Op:      "session.close",
		Channel: events.StrPtr(chName),
		Actor:   events.Actor{Type: "human", Remote: remotePtr},
		OK:      true,
		Detail: func() map[string]any {
			d := map[string]any{"protocol": "ws", "phase": "close"}
			if closeCode != 0 {
				d["close_code"] = closeCode
			}
			if closeReason != "" {
				d["reason"] = closeReason
			}
			return d
		}(),
	})
}
