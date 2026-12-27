package httpapi

import (
	"io"
	"net/http"
	"time"

	"ssh-bridge-v5/core/latency"
)

// latencyMiddleware 在 EADK_LAT=1 时记录 /status 请求耗时；未启用时零开销旁路。
func (s *Server) latencyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if latency.Enabled() && r.Method == http.MethodGet && r.URL.Path == "/status" {
			start := time.Now()
			next.ServeHTTP(w, r)
			latency.Add("status", time.Since(start), "/status")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handleLat GET /lat：仅 EADK_LAT=1 时返回 TSV 原始样本行；否则 200 text/plain 空 body。
func (s *Server) handleLat(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if !latency.Enabled() {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, latency.Dump())
}

// handleLatReset GET /lat/reset：启用时清空样本并返回 {ok:true}；未启用返回 200 空 body。
func (s *Server) handleLatReset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !latency.Enabled() {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		return
	}
	latency.Reset()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"ok":true}`)
}
