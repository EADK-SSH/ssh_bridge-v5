package httpapi

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"ssh-bridge-v5/api/schema"
	"ssh-bridge-v5/peripheral/share"
)

func jsonCloneMap(m map[string]any) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func (s *Server) ensurePeripheral() bool {
	if s.periph == nil {
		return false
	}
	return true
}

func (s *Server) applyPeripheral() {
	if s.periph != nil {
		s.periph.Apply()
	}
}

func (s *Server) saveAndApplyPeripheral(mut func(root map[string]any)) (int, map[string]any) {
	if s.opts.Store == nil {
		return http.StatusNotImplemented, map[string]any{"ok": false, "error": "store not configured"}
	}
	root := jsonCloneMap(s.opts.Store.Snapshot())
	mut(root)
	_, fe, err := s.opts.Store.ReplaceFull(root)
	if fe != nil {
		return http.StatusBadRequest, map[string]any{"ok": false, "error": fe.Message, "field": fe.Field}
	}
	if err != nil {
		return http.StatusInternalServerError, map[string]any{"ok": false, "error": "write failed"}
	}
	s.applyConfigToBridge()
	return 0, nil
}

func writeJSONOrError(w http.ResponseWriter, status int, body map[string]any) {
	if status != 0 {
		WriteJSON(w, status, body)
		return
	}
	WriteJSON(w, http.StatusOK, body)
}

func writeShareErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, share.ErrInvalidPath):
		WriteError(w, http.StatusBadRequest, "invalid path")
	case os.IsNotExist(err):
		WriteError(w, http.StatusNotFound, "not found")
	case err.Error() == "write not allowed":
		WriteError(w, http.StatusForbidden, "write not allowed")
	case err.Error() == "directory not empty":
		WriteError(w, http.StatusConflict, "directory not empty")
	case err.Error() == "not a directory" || err.Error() == "is a directory":
		WriteError(w, http.StatusBadRequest, err.Error())
	default:
		WriteError(w, http.StatusInternalServerError, "write failed")
	}
}

func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n != float64(int(n)) {
			return 0, false
		}
		return int(n), true
	case int:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

func periphErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	if strings.Contains(err.Error(), "invalid path") {
		WriteError(w, http.StatusBadRequest, "invalid path")
		return
	}
	WriteError(w, http.StatusBadRequest, err.Error())
}

// ---------- TFTP / Share 文件接口 ----------

func (s *Server) handleTFTPStatus(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	st := s.periph.TFTP().Status()
	st["ok"] = true
	if re := s.periph.RootError(); re != "" && st["error"] == "" {
		st["error"] = re
	}
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleTFTPIPs(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	details := s.periph.LocalIPs()
	ips := make([]string, 0, len(details))
	for _, d := range details {
		ips = append(ips, d["ip"].(string))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"ips":         ips,
		"interfaces":  details,
		"recommended": s.periph.HostIP(),
	})
}

func (s *Server) handleTFTPConfig(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	if r.Method == http.MethodGet {
		sec := mapOf(s.opts.Store.Snapshot(), "tftp")
		out := jsonCloneMap(sec)
		out["ok"] = true
		WriteJSON(w, http.StatusOK, out)
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	root := jsonCloneMap(s.opts.Store.Snapshot())
	tsec := mapOf(root, "tftp")
	apply := func(k string, v any) { tsec[k] = v }
	for _, k := range []string{"enable", "create_board_dirs", "allow_write"} {
		if v, has := m[k]; has {
			b, ok := v.(bool)
			if !ok {
				writeFieldError(w, &schema.FieldError{Field: "tftp." + k, Message: "tftp." + k + " 必须为布尔值"})
				return
			}
			apply(k, b)
		}
	}
	if v, has := m["port"]; has {
		n, ok := intFromAny(v)
		if !ok || n < 1 || n > 65535 {
			writeFieldError(w, &schema.FieldError{Field: "tftp.port", Message: "tftp.port 必须在 1–65535 之间"})
			return
		}
		apply("port", n)
	}
	if v, has := m["root"]; has {
		str, ok := v.(string)
		if !ok || strings.TrimSpace(str) == "" || strings.ContainsRune(str, 0) || strings.Contains(strings.ReplaceAll(str, "\\", "/"), "..") {
			writeFieldError(w, &schema.FieldError{Field: "tftp.root", Message: "tftp.root 不是合法目录路径"})
			return
		}
		apply("root", str)
		if ssec, ok := root["share"].(map[string]any); ok {
			ssec["root"] = str
		}
	}
	if v, has := m["bind_ip"]; has {
		str, ok := v.(string)
		if !ok || (str != "" && !validIPv4OrEmpty(str)) {
			writeFieldError(w, &schema.FieldError{Field: "tftp.bind_ip", Message: "tftp.bind_ip 不是合法的 IP 地址"})
			return
		}
		apply("bind_ip", str)
	}
	_, fe, err := s.opts.Store.ReplaceFull(root)
	if fe != nil {
		writeFieldError(w, fe)
		return
	}
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "write failed")
		return
	}
	s.applyConfigToBridge()
	// POST 返回运行态同时带上关键配置字段，避免调用方改完 allow_write 还要再 GET 才能确认。
	st := s.periph.TFTP().Status()
	allowWrite := false
	if v, ok := tsec["allow_write"].(bool); ok {
		allowWrite = v
	}
	st["allow_write"] = allowWrite
	createDirs := true
	if v, ok := tsec["create_board_dirs"].(bool); ok {
		createDirs = v
	}
	st["create_board_dirs"] = createDirs
	st["ok"] = true
	WriteJSON(w, http.StatusOK, st)
}

func validIPv4OrEmpty(s string) bool {
	if s == "" || s == "0.0.0.0" {
		return true
	}
	ip := parseIPv4(s)
	return ip != nil
}

func parseIPv4(s string) []byte {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 4 {
		return nil
	}
	out := make([]byte, 4)
	for i, p := range parts {
		if p == "" || len(p) > 3 {
			return nil
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return nil
		}
		out[i] = byte(n)
	}
	return out
}

func (s *Server) fsOrErr(w http.ResponseWriter) *share.FS {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return nil
	}
	fs := s.periph.FS()
	if fs == nil {
		msg := "share root not available"
		if re := s.periph.RootError(); re != "" {
			msg = re
		}
		WriteError(w, http.StatusInternalServerError, msg)
		return nil
	}
	return fs
}

func (s *Server) handleTFTPFiles(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	p := r.URL.Query().Get("path")
	ents, err := fs.List(p)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	rp, _ := fs.RelPath(fs.AbsRoot())
	if p != "" {
		if n, e := share.Normalize(p); e == nil {
			rp = n
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "path": rp, "root": fs.AbsRoot(), "entries": ents})
}

func (s *Server) handleTFTPAbspath(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	p := r.URL.Query().Get("path")
	if p == "" {
		WriteError(w, http.StatusBadRequest, "invalid path")
		return
	}
	abs, err := fs.Resolve(p, false)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	norm, _ := share.Normalize(p)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "path": norm, "abspath": abs, "root": fs.AbsRoot()})
}

func (s *Server) handleTFTPMkdir(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	p, _ := m["path"].(string)
	n, err := fs.Mkdir(p)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "path": n})
}

func (s *Server) handleTFTPUpload(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	q := r.URL.Query()
	p := q.Get("path")
	if _, err := share.Normalize(p); err != nil {
		drainBody(r)
		WriteError(w, http.StatusBadRequest, "invalid path")
		return
	}
	if !fs.AllowWrite {
		drainBody(r)
		WriteError(w, http.StatusForbidden, "write not allowed")
		return
	}
	offset := int64(0)
	_, hasOffset := q["offset"]
	if hasOffset {
		ov := q.Get("offset")
		n, err := strconv.ParseInt(ov, 10, 64)
		if err != nil || n < 0 {
			drainBody(r)
			WriteError(w, http.StatusBadRequest, "invalid offset")
			return
		}
		offset = n
	}
	limit := int64(share.MaxBytesDefaultBlock)
	if offset > limit || (r.ContentLength > 0 && offset+r.ContentLength > limit) {
		drainBody(r)
		WriteJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "file too large", "limit_hint": share.LimitHint, "limit": limit})
		return
	}
	// md5 参数：1/true 强制；0/false 跳过；非法 400
	md5Mode := -1
	if _, hasMd5 := q["md5"]; hasMd5 {
		switch strings.ToLower(q.Get("md5")) {
		case "1", "true", "yes":
			md5Mode = 1
		case "0", "false", "no":
			md5Mode = 0
		default:
			drainBody(r)
			WriteError(w, http.StatusBadRequest, "invalid md5 option")
			return
		}
	}
	n, size, full, err := fs.WriteChunk(p, offset, r.Body, limit)
	if err != nil {
		drainBody(r)
		if errors.Is(err, share.ErrInvalidPath) {
			writeShareErr(w, err)
			return
		}
		if err.Error() == "file too large" {
			_ = fs.Delete(p)
			WriteJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "file too large", "limit_hint": share.LimitHint, "limit": limit})
			return
		}
		if err.Error() == "write not allowed" {
			writeShareErr(w, err)
			return
		}
		WriteError(w, http.StatusInternalServerError, "write failed")
		return
	}
	norm, _ := share.Normalize(p)
	out := map[string]any{"ok": true, "path": norm, "offset": offset, "chunk": n, "size": size}
	needMD5 := md5Mode == 1 || (md5Mode == -1 && !hasOffset)
	if needMD5 {
		sum, _, e := fs.MD5File(p)
		if e == nil {
			out["md5"] = sum
		}
	}
	_ = full
	if md5Mode != 1 && hasOffset {
		delete(out, "md5")
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleTFTPDownload(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	p := r.URL.Query().Get("path")
	full, err := fs.Resolve(p, false)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	fd, err := os.Open(full)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	defer fd.Close()
	st, err := fd.Stat()
	if err != nil || st.IsDir() {
		WriteError(w, http.StatusBadRequest, "invalid path")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", contentDisposition(filepath.Base(full)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), fd)
}

func safeHeaderName(s string) string {
	s = strings.ReplaceAll(s, `"`, "")
	s = strings.ReplaceAll(s, `\`, "_")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	if s == "" {
		return "download.bin"
	}
	return s
}

// contentDisposition 生成兼容 ASCII 与 RFC 5987 非 ASCII 文件名的下载头；
// ASCII 文件名保持原有 filename="..." 形式，非 ASCII 追加 filename*=UTF-8”...。
func contentDisposition(name string) string {
	safe := safeHeaderName(name)
	ascii := true
	for _, r := range safe {
		if r > 127 || r < 32 {
			ascii = false
			break
		}
	}
	if ascii {
		return `attachment; filename="` + safe + `"`
	}
	ext := filepath.Ext(safe)
	if len(ext) > 16 || strings.ContainsAny(ext, `"\\`) {
		ext = ""
	}
	return `attachment; filename="download` + ext + `"; filename*=UTF-8''` + url.PathEscape(safe)
}

func (s *Server) handleTFTPMD5(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	p := r.URL.Query().Get("path")
	sum, size, err := fs.MD5File(p)
	if err != nil {
		if errors.Is(err, share.ErrInvalidPath) {
			writeShareErr(w, err)
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			WriteError(w, http.StatusNotFound, "not found")
			return
		}
		if err.Error() == "is a directory" || err.Error() == "write failed" {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeShareErr(w, err)
		return
	}
	norm, _ := share.Normalize(p)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "path": norm, "md5": sum, "size": size})
}

func (s *Server) handleTFTPDelete(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	p, _ := m["path"].(string)
	if err := fs.Delete(p); err != nil {
		writeShareErr(w, err)
		return
	}
	norm, _ := share.Normalize(p)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "path": norm})
}

func (s *Server) handleTFTPRename(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	from, _ := m["from"].(string)
	to, _ := m["to"].(string)
	if err := fs.Rename(from, to); err != nil {
		writeShareErr(w, err)
		return
	}
	fn, _ := share.Normalize(from)
	tn, _ := share.Normalize(to)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "from": fn, "to": tn})
}

// handleShareUpload 处理 multipart/form-data 上传（流式写盘 + 临时文件原子替换）。
func (s *Server) handleShareUpload(w http.ResponseWriter, r *http.Request) {
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	if !fs.AllowWrite {
		drainBody(r)
		WriteError(w, http.StatusForbidden, "write not allowed")
		return
	}
	// 失败响应前先把未读完的请求体排空，避免服务端直接关连接让客户端收到 RST。
	fail := func(code int, msg string) {
		drainBody(r)
		WriteError(w, code, msg)
	}
	mr, err := r.MultipartReader()
	if err != nil {
		fail(http.StatusBadRequest, "invalid multipart")
		return
	}
	dir := ""
	type upItem struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Size int64  `json:"size"`
		MD5  string `json:"md5"`
	}
	items := []upItem{}
	dirResolved := false
	dirNorm := ""
	ensureDir := func(d string) error {
		if d == "" {
			dirNorm = ""
			return nil
		}
		abs, e := fs.Resolve(d, true)
		if e != nil {
			return e
		}
		if e := os.MkdirAll(abs, 0o755); e != nil {
			return e
		}
		dirNorm, _ = share.Normalize(d)
		return nil
	}
	for {
		part, perr := mr.NextPart()
		if perr == io.EOF {
			break
		}
		if perr != nil {
			fail(http.StatusBadRequest, "invalid multipart")
			return
		}
		if part.FormName() == "dir" && part.FileName() == "" {
			b, _ := io.ReadAll(io.LimitReader(part, 4097))
			_ = part.Close()
			if len(b) > 4096 {
				fail(http.StatusBadRequest, "invalid path")
				return
			}
			dir = strings.TrimSpace(string(b))
			if e := ensureDir(dir); e != nil {
				drainBody(r)
				writeShareErr(w, e)
				return
			}
			dirResolved = true
			continue
		}
		if part.FileName() == "" {
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<20))
			_ = part.Close()
			continue
		}
		if !dirResolved {
			if e := ensureDir(dir); e != nil {
				_ = part.Close()
				drainBody(r)
				writeShareErr(w, e)
				return
			}
			dirResolved = true
		}
		rawName := part.FileName()
		if cd := part.Header.Get("Content-Disposition"); cd != "" {
			if _, params, pe := mime.ParseMediaType(cd); pe == nil {
				if v, ok := params["filename"]; ok {
					rawName = v
				}
			}
		}
		name, e := share.SafeUploadName(rawName)
		if e != nil {
			_ = part.Close()
			fail(http.StatusBadRequest, "invalid path")
			return
		}
		rel := name
		if dirNorm != "" {
			rel = dirNorm + "/" + name
		}
		// 防 dir 内已有同名符号链接逃逸
		dst, e := fs.Resolve(rel, false)
		if e != nil {
			_ = part.Close()
			fail(http.StatusBadRequest, "invalid path")
			return
		}
		tmp, e := os.CreateTemp(filepath.Dir(dst), ".upload-*.tmp")
		if e != nil {
			_ = part.Close()
			fail(http.StatusInternalServerError, "write failed")
			return
		}
		tmpName := tmp.Name()
		h := md5.New()
		n, cErr := io.Copy(io.MultiWriter(tmp, h), part)
		_ = part.Close()
		clErr := tmp.Close()
		if cErr != nil || clErr != nil {
			_ = os.Remove(tmpName)
			fail(http.StatusInternalServerError, "write failed")
			return
		}
		if e := os.Rename(tmpName, dst); e != nil {
			_ = os.Remove(tmpName)
			fail(http.StatusInternalServerError, "write failed")
			return
		}
		items = append(items, upItem{Name: name, Path: rel, Size: n, MD5: hex.EncodeToString(h.Sum(nil))})
	}
	if len(items) == 0 {
		WriteError(w, http.StatusBadRequest, "no files")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "dir": dirNorm, "files": items, "uploaded": items, "count": len(items),
	})
}

// handleShareFile 处理 GET /share/<path> 静态直取（固定路由未命中时进入）。
func (s *Server) handleShareFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.opts.Store != nil && !boolOfMap(mapOf(s.opts.Store.Snapshot(), "share"), "enable", true) {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	fs := s.fsOrErr(w)
	if fs == nil {
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/share/")
	full, err := fs.Resolve(rel, false)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	fd, err := os.Open(full)
	if err != nil {
		writeShareErr(w, err)
		return
	}
	defer fd.Close()
	st, err := fd.Stat()
	if err != nil || st.IsDir() {
		WriteError(w, http.StatusNotFound, "not found")
		return
	}
	ct := mime.TypeByExtension(strings.ToLower(path.Ext(full)))
	lower := strings.ToLower(full)
	if ct == "" || strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") || strings.HasSuffix(lower, ".svg") || strings.HasSuffix(lower, ".xhtml") || strings.HasSuffix(lower, ".js") {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", contentDisposition(filepath.Base(full)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	http.ServeContent(w, r, filepath.Base(full), st.ModTime(), fd)
}

func boolOfMap(m map[string]any, key string, def bool) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return def
}

// ---------- NFS ----------

func (s *Server) handleNFSStatus(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	st := s.periph.NFS().Status()
	st["ok"] = true
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleNFSConfig(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	if r.Method == http.MethodGet {
		sec := mapOf(s.opts.Store.Snapshot(), "nfs")
		out := jsonCloneMap(sec)
		out["ok"] = true
		WriteJSON(w, http.StatusOK, out)
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	allowed := map[string]bool{"enable": true, "root": true, "export_alias": true, "uid": true, "gid": true}
	status, errBody := s.saveAndApplyPeripheral(func(root map[string]any) {
		sec := mapOf(root, "nfs")
		for k, v := range m {
			if allowed[k] {
				sec[k] = v
			}
		}
		root["nfs"] = sec
	})
	if status != 0 {
		WriteJSON(w, status, errBody)
		return
	}
	out := s.periph.NFS().Status()
	out["ok"] = true
	WriteJSON(w, http.StatusOK, out)
}

// ---------- TCP 转发 ----------

func (s *Server) handleTCPStatus(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	st := s.periph.TCP().Status()
	st["ok"] = true
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleTCPConfig(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	if r.Method == http.MethodGet {
		snap := s.opts.Store.Snapshot()
		bn := mapOf(snap, "board_net")
		tf := mapOf(snap, "tcp_forward")
		tfOut := jsonCloneMap(tf)
		if _, ok := tfOut["rules"]; !ok || tfOut["rules"] == nil {
			tfOut["rules"] = []any{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"board_net":   map[string]any{"cidr": bn["cidr"], "host_ip": bn["host_ip"]},
			"tcp_forward": tfOut,
		})
		return
	}
	m, ok := s.readJSONBody(w, r)
	if !ok {
		return
	}
	status, errBody := s.saveAndApplyPeripheral(func(root map[string]any) {
		bn := mapOf(root, "board_net")
		tf := mapOf(root, "tcp_forward")
		if sub, ok := m["board_net"].(map[string]any); ok {
			if v, has := sub["cidr"]; has {
				bn["cidr"] = v
			}
			if v, has := sub["host_ip"]; has {
				bn["host_ip"] = v
			}
		}
		if v, has := m["cidr"]; has { // 扁平形式
			bn["cidr"] = v
		}
		if v, has := m["host_ip"]; has {
			bn["host_ip"] = v
		}
		if sub, ok := m["tcp_forward"].(map[string]any); ok {
			for _, k := range []string{"enable", "listen_ip", "port_base", "target_port", "board_cidr", "rules"} {
				if v, has := sub[k]; has {
					tf[k] = v
				}
			}
		}
		for _, k := range []string{"enable", "listen_ip", "port_base", "target_port", "board_cidr"} {
			if v, has := m[k]; has {
				tf[k] = v
			}
		}
		if v, has := m["rules"]; has {
			tf["rules"] = v
		}
		if tf["rules"] != nil {
			if arr, ok := tf["rules"].([]any); ok {
				clean := make([]any, 0, len(arr))
				for _, rv := range arr {
					rm, ok := rv.(map[string]any)
					if !ok {
						clean = append(clean, rv)
						continue
					}
					cr := map[string]any{}
					for _, k := range []string{"cidr", "target_port", "port_base", "listen_ip", "enable"} {
						if v, has := rm[k]; has {
							cr[k] = v
						}
					}
					clean = append(clean, cr)
				}
				tf["rules"] = clean
			}
		}
		root["board_net"] = bn
		root["tcp_forward"] = tf
	})
	if status != 0 {
		WriteJSON(w, status, errBody)
		return
	}
	out := s.periph.TCP().Status()
	out["ok"] = true
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleTCPMap(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	if ip == "" {
		WriteError(w, http.StatusBadRequest, "ip required")
		return
	}
	port, target, err := s.periph.TCP().Lookup(ip)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "ip": ip, "listen_port": port, "target": target})
}

// ---------- 预置板卡 CLI 工具（/share/tools/*） ----------

func (s *Server) handleCLIWrapDoc(w http.ResponseWriter, r *http.Request) {
	md, _ := BoardCLIAssets()
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, md)
}

func (s *Server) handleCLIWrapPy(w http.ResponseWriter, r *http.Request) {
	_, py := BoardCLIAssets()
	w.Header().Set("Content-Type", "text/x-python; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="eadk_board.py"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, py)
}

// ---------- 发现 / agent scan ----------

func (s *Server) handleAgentScan(w http.ResponseWriter, r *http.Request) {
	if !s.ensurePeripheral() {
		WriteError(w, http.StatusNotImplemented, "peripheral not configured")
		return
	}
	out := s.periph.Scan()
	out["ok"] = true
	WriteJSON(w, http.StatusOK, out)
}
