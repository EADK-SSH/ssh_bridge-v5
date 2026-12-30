package httpapi

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/platform/common"
	"ssh-bridge-v5/service/stats"
)

// applyConfigToBridge 把当前配置快照手术式应用到通道注册表（§9.6：
// 配置写入后的自动应用与 /reload 共用）。Bridge 为 nil 时无操作。
func (s *Server) applyConfigToBridge() {
	if s.opts.Store == nil {
		return
	}
	if s.opts.Bridge != nil {
		s.opts.Bridge.ApplyConfig(s.opts.Store.Snapshot())
	}
	if s.periph != nil {
		s.periph.Apply()
	}
}

// readJSONBody 读取受限 JSON 对象请求体；失败时已写出错误响应。
func (s *Server) readJSONBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	data, ok := readBodyLimited(w, r, MaxBodyBytes)
	if !ok {
		return nil, false
	}
	return decodeJSONObject(w, data)
}

// bodyAddr 从 JSON 体解析 board/link 寻址（二选一非空）。失败时已写出 400。
func bodyAddr(w http.ResponseWriter, m map[string]any) (name string, isLink bool, ok bool) {
	var board, link string
	if v, exists := m["board"]; exists && v != nil {
		str, isStr := v.(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "board or link required")
			return "", false, false
		}
		board = str
	}
	if v, exists := m["link"]; exists && v != nil {
		str, isStr := v.(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "board or link required")
			return "", false, false
		}
		link = str
	}
	if (board != "") == (link != "") {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return "", false, false
	}
	if link != "" {
		return link, true, true
	}
	return board, false, true
}

// respondBridgeErr 把 bridge 语义错误映射为 HTTP 状态码与固定错误文案。
func respondBridgeErr(w http.ResponseWriter, err error, configureCtx bool) {
	switch {
	case errors.Is(err, bridge.ErrNotFound):
		WriteError(w, http.StatusNotFound, "channel not found")
	case errors.Is(err, bridge.ErrNotSerial):
		WriteError(w, http.StatusBadRequest, "serial channel required")
	case errors.Is(err, bridge.ErrNotRunning):
		WriteError(w, http.StatusServiceUnavailable, "bridge is not running")
	case errors.Is(err, bridge.ErrQueueFull):
		WriteError(w, http.StatusServiceUnavailable, "send queue full")
	case errors.Is(err, bridge.ErrSerialControl):
		if configureCtx {
			WriteError(w, http.StatusServiceUnavailable, "channel configure failed")
		} else {
			WriteError(w, http.StatusServiceUnavailable, "serial control failed")
		}
	case errors.Is(err, bridge.ErrBadParam):
		msg := strings.TrimPrefix(err.Error(), bridge.ErrBadParam.Error()+": ")
		WriteError(w, http.StatusBadRequest, msg)
	default:
		WriteError(w, http.StatusInternalServerError, "internal error")
	}
}

// resolveSerialBody 解析请求体并定位串口通道：
// 非串口（link 寻址）→ 400 serial channel required；不存在 → 404 channel not found。
func (s *Server) resolveSerialBody(w http.ResponseWriter, m map[string]any) (*bridge.SerialChannel, string, bool) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return nil, "", false
	}
	name, isLink, ok := bodyAddr(w, m)
	if !ok {
		return nil, "", false
	}
	if isLink {
		WriteError(w, http.StatusBadRequest, "serial channel required")
		return nil, "", false
	}
	ch, err := s.opts.Bridge.SerialChannel(name)
	if err != nil {
		respondBridgeErr(w, err, false)
		return nil, "", false
	}
	return ch, name, true
}

// boolField 严格解析布尔字段：只有 JSON true/false 合法。
func boolField(w http.ResponseWriter, m map[string]any, key string, dst **bool) bool {
	v, exists := m[key]
	if !exists || v == nil {
		return true
	}
	b, ok := v.(bool)
	if !ok {
		WriteError(w, http.StatusBadRequest, "invalid "+key)
		return false
	}
	*dst = &b
	return true
}

// intField 严格解析整数字段：只有 JSON 数字且为整数值合法。
func intField(w http.ResponseWriter, m map[string]any, key string, dst **int) bool {
	v, exists := m[key]
	if !exists || v == nil {
		return true
	}
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		WriteError(w, http.StatusBadRequest, "invalid "+key)
		return false
	}
	n := int(f)
	*dst = &n
	return true
}

// strField 严格解析字符串枚举字段。
func strField(w http.ResponseWriter, m map[string]any, key string, dst **string) bool {
	v, exists := m[key]
	if !exists || v == nil {
		return true
	}
	s, ok := v.(string)
	if !ok {
		WriteError(w, http.StatusBadRequest, "invalid "+key)
		return false
	}
	*dst = &s
	return true
}

// persistBool 解析 persist 字段（缺省 false；非布尔真值以外按 400 拒绝）。
func persistBool(w http.ResponseWriter, m map[string]any) (bool, bool) {
	v, exists := m["persist"]
	if !exists || v == nil {
		return false, true
	}
	b, ok := v.(bool)
	if !ok {
		WriteError(w, http.StatusBadRequest, "invalid persist")
		return false, false
	}
	return b, true
}

// persistBoardFields 把通道已应用的字段写回当前配置（不改其他通道与字段）。
func (s *Server) persistBoardFields(w http.ResponseWriter, name string, fields map[string]any) bool {
	if s.opts.Store == nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return false
	}
	snap := s.opts.Store.Snapshot()
	boards, _ := snap["boards"].(map[string]any)
	if boards == nil {
		boards = map[string]any{}
		snap["boards"] = boards
	}
	entry, _ := boards[name].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
		boards[name] = entry
	}
	for k, v := range fields {
		entry[k] = v
	}
	if _, fe, err := s.opts.Store.ReplaceFull(snap); fe != nil {
		writeFieldError(w, fe)
		return false
	} else if err != nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return false
	}
	// 写回的是已应用值：ApplyConfig 为原地无变化，不触发二次重建。
	s.applyConfigToBridge()
	return true
}

// persistLinkFields 把 SSH Link 已应用字段写回配置 ssh.<name>，并触发热应用。
func (s *Server) persistLinkFields(w http.ResponseWriter, name string, fields map[string]any) bool {
	if s.opts.Store == nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return false
	}
	snap := s.opts.Store.Snapshot()
	sshMap, _ := snap["ssh"].(map[string]any)
	if sshMap == nil {
		sshMap = map[string]any{}
		snap["ssh"] = sshMap
	}
	entry, _ := sshMap[name].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
		sshMap[name] = entry
	}
	for k, v := range fields {
		entry[k] = v
	}
	if _, fe, err := s.opts.Store.ReplaceFull(snap); fe != nil {
		writeFieldError(w, fe)
		return false
	} else if err != nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return false
	}
	s.applyConfigToBridge()
	return true
}

// handleSerialPorts 实现 GET /serial/ports：裸数组 [{device, path}]。
// 带 ?status=1 时额外附带 state（free/busy/unknown）与占用通道 channel，用于 Web 侧栏串口扫描标注占用/空闲；
// 默认请求保持原 {device, path} 字段契约不变（state/channel 为 omitempty）。
func (s *Server) handleSerialPorts(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	var ports []common.PortInfo
	if v := strings.TrimSpace(r.URL.Query().Get("status")); v == "1" || strings.EqualFold(v, "true") {
		ports = s.opts.Bridge.SerialPortsWithStatus()
	} else {
		ports = s.opts.Bridge.SerialPorts()
	}
	if ports == nil {
		ports = []common.PortInfo{}
	}
	WriteJSON(w, http.StatusOK, ports)
}

// handleSerialOpen 实现 POST /serial/open。
func (s *Server) handleSerialOpen(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveSerialBody(w, m)
	if !ok || !s.guardLock(w, r, m, name) {
		return
	}
	if err := ch.Open(); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleSerialClose 实现 POST /serial/close。
func (s *Server) handleSerialClose(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveSerialBody(w, m)
	if !ok || !s.guardLock(w, r, m, name) {
		return
	}
	if err := ch.Close(); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleSerialBreak 实现 POST /serial/break（ms 字段忽略）。
func (s *Server) handleSerialBreak(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveSerialBody(w, m)
	if !ok || !s.guardLock(w, r, m, name) {
		return
	}
	if err := ch.SendBreak(); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleSerialConfigure 实现 POST /serial/configure。
func (s *Server) handleSerialConfigure(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveSerialBody(w, m)
	if !ok || !s.guardLock(w, r, m, name) {
		return
	}
	var upd bridge.SerialUpdate
	if !intField(w, m, "baudrate", &upd.BaudRate) ||
		!intField(w, m, "databits", &upd.DataBits) ||
		!strField(w, m, "parity", &upd.Parity) ||
		!strField(w, m, "stopbits", &upd.StopBits) ||
		!strField(w, m, "flowcontrol", &upd.FlowControl) ||
		!boolField(w, m, "timestamp", &upd.Timestamp) ||
		!boolField(w, m, "dtr", &upd.DTR) ||
		!boolField(w, m, "rts", &upd.RTS) {
		return
	}
	persist, ok := persistBool(w, m)
	if !ok {
		return
	}
	if err := ch.ConfigureSerial(upd); err != nil {
		respondBridgeErr(w, err, true)
		return
	}
	if persist {
		spec := ch.Spec()
		if !s.persistBoardFields(w, name, map[string]any{
			"baudrate": spec.BaudRate, "databits": spec.DataBits, "parity": spec.Parity,
			"stopbits": spec.StopBits, "flowcontrol": spec.FlowControl,
			"timestamp": spec.Timestamp, "dtr": spec.DTR, "rts": spec.RTS,
		}) {
			return
		}
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleSerialLines 实现 POST /serial/lines：只改请求中给出的线。
func (s *Server) handleSerialLines(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	ch, name, ok := s.resolveSerialBody(w, m)
	if !ok || !s.guardLock(w, r, m, name) {
		return
	}
	var dtr, rts *bool
	if !boolField(w, m, "dtr", &dtr) || !boolField(w, m, "rts", &rts) {
		return
	}
	if dtr == nil && rts == nil {
		WriteError(w, http.StatusBadRequest, "dtr or rts required")
		return
	}
	if err := ch.SetLines(dtr, rts); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleChannelConfigure 实现 POST /channel/configure：
// 串口支持 timestamp/encoding/discoverable；SSH Link 另支持 term/width/height/
// connect_timeout/keepalive/target_username/target_password（设计文档 §4.2 #22）。
func (s *Server) handleChannelConfigure(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	name, isLink, ok := bodyAddr(w, m)
	if !ok {
		return
	}
	var ch *bridge.SerialChannel
	var err error
	if isLink {
		ch, err = s.opts.Bridge.LinkChannel(name)
	} else {
		ch, err = s.opts.Bridge.SerialChannel(name)
	}
	if err != nil {
		respondBridgeErr(w, err, true)
		return
	}
	if !s.guardLock(w, r, m, name) {
		return
	}
	persist, ok := persistBool(w, m)
	if !ok {
		return
	}
	if isLink {
		var upd bridge.LinkUpdate
		if !boolField(w, m, "timestamp", &upd.Timestamp) ||
			!strField(w, m, "encoding", &upd.Encoding) ||
			!boolField(w, m, "discoverable", &upd.Discoverable) ||
			!strField(w, m, "term", &upd.Term) ||
			!intField(w, m, "width", &upd.Width) ||
			!intField(w, m, "height", &upd.Height) ||
			!intField(w, m, "keepalive", &upd.Keepalive) ||
			!strField(w, m, "target_username", &upd.TargetUsername) ||
			!strField(w, m, "target_password", &upd.TargetPassword) {
			return
		}
		if v, exists := m["connect_timeout"]; exists && v != nil {
			f, isNum := v.(float64)
			if !isNum || math.IsNaN(f) || math.IsInf(f, 0) {
				WriteError(w, http.StatusBadRequest, "invalid connect_timeout")
				return
			}
			upd.ConnectTimeout = &f
		}
		if err := bridge.ValidateLinkUpdate(upd); err != nil {
			respondBridgeErr(w, err, true)
			return
		}
		oldSpec := ch.Spec()
		credChanged := (upd.TargetUsername != nil && *upd.TargetUsername != oldSpec.TargetUser) ||
			(upd.TargetPassword != nil && *upd.TargetPassword != oldSpec.TargetPassword)
		if credChanged {
			// 目标凭据变化：重建通道（日志环清空、世代号 +1）。
			spec := oldSpec
			bridge.ApplyLinkUpdate(&spec, upd)
			if err := s.opts.Bridge.RebuildLinkSpec(name, spec); err != nil {
				respondBridgeErr(w, err, true)
				return
			}
			if fresh, e := s.opts.Bridge.LinkChannel(name); e == nil {
				ch = fresh
			}
		} else if err := ch.ConfigureLink(upd); err != nil {
			respondBridgeErr(w, err, true)
			return
		}
		if persist {
			spec := ch.Spec()
			fields := map[string]any{
				"timestamp": spec.Timestamp, "encoding": spec.Encoding,
				"target_username": spec.TargetUser, "target_password": spec.TargetPassword,
			}
			if !s.persistLinkFields(w, name, fields) {
				return
			}
			if fresh, e := s.opts.Bridge.LinkChannel(name); e == nil {
				ch = fresh
			}
		}
		WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
		return
	}
	var upd bridge.RuntimeUpdate
	if !boolField(w, m, "timestamp", &upd.Timestamp) ||
		!strField(w, m, "encoding", &upd.Encoding) ||
		!boolField(w, m, "discoverable", &upd.Discoverable) {
		return
	}
	if err := ch.ConfigureRuntime(upd); err != nil {
		respondBridgeErr(w, err, true)
		return
	}
	if persist {
		// 只持久化 timestamp/encoding（discoverable 仅运行期，§4.4.4）。
		spec := ch.Spec()
		if !s.persistBoardFields(w, name, map[string]any{
			"timestamp": spec.Timestamp, "encoding": spec.Encoding,
		}) {
			return
		}
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// handleReconnect 实现 POST /reconnect。
func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	name, isLink, ok := bodyAddr(w, m)
	if !ok {
		return
	}
	var ch *bridge.SerialChannel
	var err error
	if isLink {
		ch, err = s.opts.Bridge.LinkChannel(name)
	} else {
		ch, err = s.opts.Bridge.SerialChannel(name)
	}
	if err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	if !s.guardLock(w, r, m, name) {
		return
	}
	if err := ch.Reconnect(); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, s.decorateStatus(ch.Status()))
}

// decodeHexPayload 去空白与 : , - 分隔符后按偶数位十六进制解码。
func decodeHexPayload(s string) ([]byte, bool) {
	var b strings.Builder
	b.Grow(len(s))
	for _, c := range s {
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ':' || c == ',' || c == '-':
			continue
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
			b.WriteRune(c)
		default:
			return nil, false
		}
	}
	clean := b.String()
	if clean == "" || len(clean)%2 != 0 {
		return nil, false
	}
	out, err := hex.DecodeString(clean)
	if err != nil {
		return nil, false
	}
	return out, true
}

// decodeBase64Payload 去空白后严格标准 base64 解码；空载荷或非法返回 false。
func decodeBase64Payload(s string) ([]byte, bool) {
	var b strings.Builder
	b.Grow(len(s))
	for _, c := range s {
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		b.WriteRune(c)
	}
	clean := b.String()
	if clean == "" {
		return nil, false
	}
	out, err := base64.StdEncoding.DecodeString(clean)
	if err != nil || len(out) == 0 {
		return nil, false
	}
	return out, true
}

// handleWrite 实现 POST /write：优先级 hex > base64 > data，原始字节直通不追加行尾。
func (s *Server) handleWrite(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	ch, _, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	// /write 仅带会话标识时受 Agent 锁检查；无 SID 的人类/网页写入永不拦截。
	if s.sessionID(r, m) != "" && !s.guardLock(w, r, m, ch.Name()) {
		return
	}
	var payload []byte
	switch {
	case m["hex"] != nil:
		hs, isStr := m["hex"].(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "invalid hex")
			return
		}
		b, valid := decodeHexPayload(hs)
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid hex")
			return
		}
		payload = b
	case m["base64"] != nil:
		bs, isStr := m["base64"].(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "invalid base64")
			return
		}
		b, valid := decodeBase64Payload(bs)
		if !valid {
			WriteError(w, http.StatusBadRequest, "invalid base64")
			return
		}
		payload = b
	case m["data"] != nil:
		ds, isStr := m["data"].(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "invalid data")
			return
		}
		if ds == "" {
			WriteError(w, http.StatusBadRequest, "data, hex or base64 required")
			return
		}
		payload = []byte(ds)
	default:
		WriteError(w, http.StatusBadRequest, "data, hex or base64 required")
		return
	}
	s.recordChannelInput(ch, r, m)
	if err := ch.WriteBytes(payload); err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"queued": true})
}

// commandField 解析 command 字段（非空字符串）；失败时已写出 400 command is required。
func commandField(w http.ResponseWriter, m map[string]any) (string, bool) {
	v, exists := m["command"]
	if !exists || v == nil {
		WriteError(w, http.StatusBadRequest, "command is required")
		return "", false
	}
	s, isStr := v.(string)
	if !isStr || s == "" {
		WriteError(w, http.StatusBadRequest, "command is required")
		return "", false
	}
	return s, true
}

// handleCommand 实现 POST /command：按行尾规则（或 raw 规则）追加后入队，成功 202。
func (s *Server) handleCommand(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if !s.guardLock(w, r, m, name) {
		return
	}
	cmd, ok := commandField(w, m)
	if !ok {
		return
	}
	var raw bool
	if rv, exists := m["raw"]; exists && rv != nil {
		b, isBool := rv.(bool)
		if !isBool {
			WriteError(w, http.StatusBadRequest, "invalid raw")
			return
		}
		raw = b
	}
	s.recordChannelInput(ch, r, m)
	pending, err := ch.SendCommand(cmd, raw)
	if err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{
		"queued":           true,
		"board":            name,
		"command":          cmd,
		"pending_commands": pending,
	})
}

// handleCommandBlock 实现 POST /command_block：入队 → 等 timeout（默认 2s，夹紧 0–60s）→ 读环增量。
func (s *Server) handleCommandBlock(w http.ResponseWriter, r *http.Request) {
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	ch, name, ok := s.resolveAnyChannelBody(w, m)
	if !ok {
		return
	}
	if !s.guardLock(w, r, m, name) {
		return
	}
	cmd, ok := commandField(w, m)
	if !ok {
		return
	}
	timeoutSec := 2.0
	if tv, exists := m["timeout"]; exists && tv != nil {
		f, isNum := tv.(float64)
		if !isNum || math.IsNaN(f) || math.IsInf(f, 0) {
			WriteError(w, http.StatusBadRequest, "invalid timeout")
			return
		}
		timeoutSec = f
	}
	if timeoutSec < 0 {
		timeoutSec = 0
	}
	if timeoutSec > 60 {
		timeoutSec = 60
	}
	s.recordChannelInput(ch, r, m)
	out, err := ch.CommandBlock(cmd, time.Duration(timeoutSec*float64(time.Second)))
	if err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"board":   name,
		"command": cmd,
		"timeout": timeoutSec,
		"output":  out,
	})
}

// handleChannelStats 实现 GET /channel/stats?board=|link=：只读健康快照（不产生任何副作用）。
func (s *Server) handleChannelStats(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	q := r.URL.Query()
	var board, link string
	for _, v := range q["board"] {
		if v != "" {
			if board != "" && board != v {
				WriteError(w, http.StatusBadRequest, "board or link required")
				return
			}
			board = v
		}
	}
	for _, v := range q["link"] {
		if v != "" {
			if link != "" && link != v {
				WriteError(w, http.StatusBadRequest, "board or link required")
				return
			}
			link = v
		}
	}
	if (board != "") == (link != "") {
		WriteError(w, http.StatusBadRequest, "board or link required")
		return
	}
	var (
		ch  *bridge.SerialChannel
		err error
	)
	if link != "" {
		ch, err = s.opts.Bridge.LinkChannel(link)
	} else {
		ch, err = s.opts.Bridge.SerialChannel(board)
	}
	if err != nil {
		respondBridgeErr(w, err, false)
		return
	}
	WriteJSON(w, http.StatusOK, stats.Snapshot(ch))
}
