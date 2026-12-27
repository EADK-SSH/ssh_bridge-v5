package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"runtime"
	"strings"
	"time"

	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/core/bridge"
	"ssh-bridge-v5/core/version"
	"ssh-bridge-v5/service/sendfile"
)

// ---- 过期停用 ----

func expiredExemptPath(p string) bool {
	if p == "/health" || p == "/version" || p == "/system/update" || p == "/system/update/status" {
		return true
	}
	if strings.HasPrefix(p, "/webui/") || isWebPagePath(p) {
		return true
	}
	return false
}

func (s *Server) writeAPIDisabled(w http.ResponseWriter, r *http.Request) {
	drainBody(r)
	WriteJSON(w, http.StatusForbidden, map[string]any{
		"error":        "api_disabled",
		"api_enabled":  false,
		"expired":      true,
		"display_name": version.DisplayName,
		"version":      version.Version,
		"build_utc":    version.BuildUTCString(),
		"expire_utc":   version.ExpireUTCString(),
		"expire_days":  version.ExpireDays,
		"releases":     version.Releases,
		"contact":      version.Contact,
		"upgrade_url":  version.Releases,
		"message":      "当前版本已超过有效期，业务 API 已停用；请通过 /system/update 自助升级，或访问发布站点手动下载完整安装包。",
	})
}

// ---- /send_file ----

func safeTransferFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "\\", "/")
	base := path.Base(name)
	if base == "." || base == "/" || base == ".." {
		return ""
	}
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, base)
	if len(base) > 120 {
		base = base[:120]
	}
	return base
}

func (s *Server) handleSendFile(w http.ResponseWriter, r *http.Request) {
	if s.opts.Bridge == nil {
		drainBody(r)
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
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
	// 载荷：hex 优先于 base64；缺载荷固定错误文案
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
	default:
		WriteError(w, http.StatusBadRequest, "hex or base64 file payload required")
		return
	}
	protoRaw := "xmodem"
	if v, has := m["protocol"]; has && v != nil {
		ps, isStr := v.(string)
		if !isStr {
			WriteError(w, http.StatusBadRequest, "unsupported protocol")
			return
		}
		protoRaw = ps
	}
	proto, valid := sendfile.CanonicalProtocol(protoRaw)
	if !valid {
		WriteError(w, http.StatusBadRequest, "unsupported protocol")
		return
	}
	if proto == sendfile.ProtoZmodem && runtime.GOOS != "windows" {
		WriteError(w, http.StatusNotImplemented, "zmodem is only supported on Windows")
		return
	}
	filename := safeTransferFilename(strOf(m, "filename", ""))
	if proto == sendfile.ProtoZmodem && filename == "" {
		WriteError(w, http.StatusBadRequest, "filename is required for zmodem")
		return
	}
	timeout := 300 * time.Second
	if v, has := m["timeout_ms"]; has && v != nil {
		n, ok := intFromAny(v)
		if !ok {
			WriteError(w, http.StatusBadRequest, "invalid timeout_ms")
			return
		}
		if n < 5000 {
			n = 5000
		}
		if n > 1800000 {
			n = 1800000
		}
		timeout = time.Duration(n) * time.Millisecond
	}
	// 传输阻塞到结束；使用独立上下文，客户端轮询进度期间连接断开不丢状态。
	if err := s.sendfile.Run(context.Background(), ch, payload, filename, proto, timeout); err != nil {
		if err == sendfile.ErrZmodemUnsupported {
			WriteError(w, http.StatusNotImplemented, "zmodem is only supported on Windows")
			return
		}
		WriteError(w, http.StatusGatewayTimeout, "file transfer failed or timed out")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"board":    name,
		"protocol": proto,
		"filename": filename,
		"bytes":    len(payload),
	})
}

func (s *Server) handleSendFileProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		drainBody(r)
		WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	WriteJSON(w, http.StatusOK, s.sendfile.Progress())
}

// ---- /link/configure ----

func (s *Server) handleLinkConfigure(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		drainBody(r)
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	linkName, _ := m["link"].(string)
	linkName = strings.TrimSpace(linkName)
	if linkName == "" {
		WriteError(w, http.StatusBadRequest, "ssh link required")
		return
	}
	snap := s.opts.Store.Snapshot()
	sshSec := mapOf(snap, "ssh")
	raw, exists := sshSec[linkName]
	ent, isMap := raw.(map[string]any)
	if !exists || !isMap {
		WriteError(w, http.StatusBadRequest, "ssh link required")
		return
	}
	if !s.guardLock(w, r, m, linkName) {
		return
	}
	// 复制一份条目并逐键校验
	cp := map[string]any{}
	for k, v := range ent {
		cp[k] = v
	}
	applyInt := func(keys []string) bool {
		for _, k := range keys {
			if v, has := m[k]; has && v != nil {
				n, ok := intFromAny(v)
				if !ok || n < 1 || n > 65535 {
					writeFieldError(w, &schema.FieldError{Field: "link." + k, Message: "link." + k + " 必须在 1–65535 之间"})
					return false
				}
				cp[k] = float64(n)
				return true
			}
		}
		return true
	}
	if !applyInt([]string{"target_port"}) || !applyInt([]string{"port", "ssh_port"}) {
		return
	}
	if v, has := m["target_host"]; has && v != nil {
		str, ok := v.(string)
		if !ok {
			writeFieldError(w, &schema.FieldError{Field: "link.target_host", Message: "link.target_host 必须为字符串"})
			return
		}
		if strings.TrimSpace(str) != "" {
			cp["target_host"] = strings.TrimSpace(str)
		}
	}
	if v, has := m["target_username"]; has && v != nil {
		str, ok := v.(string)
		if !ok {
			writeFieldError(w, &schema.FieldError{Field: "link.target_username", Message: "link.target_username 必须为字符串"})
			return
		}
		cp["target_username"] = str
	}
	if v, has := m["target_password"]; has && v != nil {
		str, ok := v.(string)
		if !ok {
			writeFieldError(w, &schema.FieldError{Field: "link.target_password", Message: "link.target_password 必须为字符串"})
			return
		}
		if str != "" { // 空串不改
			cp["target_password"] = str
		}
	}
	for _, k := range []string{"timestamp", "discoverable"} {
		if v, has := m[k]; has && v != nil {
			b, ok := v.(bool)
			if !ok {
				writeFieldError(w, &schema.FieldError{Field: "link." + k, Message: "link." + k + " 必须为布尔值"})
				return
			}
			cp[k] = b
		}
	}
	_, fe, err := s.opts.Store.UpdateSection("ssh", map[string]any{linkName: cp})
	if fe != nil {
		writeFieldError(w, fe)
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "save config failed")
		return
	}
	// 总是写盘并标记需热应用：连接目标/凭据变化会重建 Link（新环空、epoch+1），
	// 仅 timestamp/discoverable 变化则原地生效不清环。
	s.applyConfigToBridge()
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "reload": false, "applied": "surgical"})
}

// ---- /tunnel/* ----

var tunnelConfigKeys = map[string]bool{
	"enable": true, "server_addr": true, "server_port": true, "token": true,
	"dashboard_user": true, "dashboard_password": true, "dashboard_port": true,
	"exe_path": true, "local_host": true, "local_port": true, "http_port": true,
	"remote_port": true, "proxy_name": true, "map_http": true, "map_inbound_ssh": true,
	"inbound_ssh_remote_port": true,
}

func (s *Server) handleTunnelConfig(w http.ResponseWriter, r *http.Request) {
	if s.opts.Store == nil {
		drainBody(r)
		WriteError(w, http.StatusNotImplemented, "not implemented")
		return
	}
	if r.Method == http.MethodGet {
		out := s.tunnel.Config()
		out["ok"] = true
		WriteJSON(w, http.StatusOK, out)
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	patch := map[string]any{}
	for k, v := range m {
		if k == "ok" {
			continue
		}
		if !tunnelConfigKeys[k] {
			writeFieldError(w, &schema.FieldError{Field: "tunnel." + k, Message: "tunnel." + k + " 未知字段"})
			return
		}
		patch[k] = v
	}
	_, fe, err := s.opts.Store.UpdateSection("tunnel", patch)
	if fe != nil {
		writeFieldError(w, fe)
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "save config failed")
		return
	}
	out := s.tunnel.Config()
	out["ok"] = true
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleTunnelStatus(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.tunnel.Status())
}

func (s *Server) handleTunnelStart(w http.ResponseWriter, r *http.Request) {
	drainBody(r)
	st, err := s.tunnel.Start()
	if err != nil {
		st["ok"] = false
		st["error"] = err.Error()
		WriteJSON(w, http.StatusServiceUnavailable, st)
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleTunnelStop(w http.ResponseWriter, r *http.Request) {
	drainBody(r)
	WriteJSON(w, http.StatusOK, s.tunnel.Stop())
}

// ---- /system/update* ----

func (s *Server) handleSystemUpdateStart(w http.ResponseWriter, r *http.Request) {
	data, ok := readBodyLimited(w, r, MaxBodyBytes)
	if !ok {
		return
	}
	force := false
	channel := ""
	if len(strings.TrimSpace(string(data))) > 0 {
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil || m == nil {
			WriteError(w, http.StatusBadRequest, "invalid json")
			return
		}
		if v, has := m["force"]; has && v != nil {
			b, ok := v.(bool)
			if !ok {
				writeFieldError(w, &schema.FieldError{Field: "system_update.force", Message: "system_update.force 必须为布尔值"})
				return
			}
			force = b
		}
		if v, has := m["channel"]; has && v != nil {
			str, ok := v.(string)
			if !ok {
				writeFieldError(w, &schema.FieldError{Field: "system_update.channel", Message: "system_update.channel 必须为字符串"})
				return
			}
			channel = strings.TrimSpace(str)
			if !validUpdateChannel(channel) {
				writeFieldError(w, &schema.FieldError{Field: "system_update.channel", Message: "system_update.channel 只能是字母、数字、连字符或下划线（≤64 字符）"})
				return
			}
		}
	}
	st, err := s.updater.Start(force, channel)
	if err != nil {
		if err.Error() == "update in progress" {
			WriteJSON(w, http.StatusConflict, map[string]any{"error": "update in progress", "phase": st.Phase, "percent": st.Percent})
			return
		}
		WriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	res := structToMap(st)
	res["ok"] = true
	WriteJSON(w, http.StatusOK, res)
}

func validUpdateChannel(s string) bool {
	if len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func structToMap(st any) map[string]any {
	b, _ := json.Marshal(st)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

func (s *Server) handleSystemUpdateStatus(w http.ResponseWriter, r *http.Request) {
	res := structToMap(s.updater.Status())
	res["ok"] = true
	WriteJSON(w, http.StatusOK, res)
}

var _ = io.Discard
