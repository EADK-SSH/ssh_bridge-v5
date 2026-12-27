package httpapi

import (
	"encoding/json"
	"net/http"
)

// WriteJSON 写出 JSON 响应（不转义 HTML 字符，末尾带换行）。
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// WriteError 写出最小错误体：{"error":"<code>"}。错误体恒含非空 error 字段（设计文档 §4.5）。
func WriteError(w http.ResponseWriter, status int, code string) {
	WriteJSON(w, status, map[string]any{"error": code})
}

// WriteErrorFields 写出带附加字段的错误体（例如锁冲突 423 的 held/session_id 等）。
func WriteErrorFields(w http.ResponseWriter, status int, code string, fields map[string]any) {
	body := make(map[string]any, len(fields)+1)
	for k, v := range fields {
		body[k] = v
	}
	body["error"] = code
	WriteJSON(w, status, body)
}
