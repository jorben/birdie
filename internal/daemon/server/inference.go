package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jorben/birdie/internal/daemon/auth"
)

// inferenceFallback 是推理端口上没有路由的路径（协议路由见 internal/daemon/gateway）：
// /api/* 一律 404；其他路径先认证 API Key，无效时 401，有效时 404。
// 认证放在路由之前，没有 key 的请求不会知道哪些路径存在。
func inferenceFallback(a *auth.Auth) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			inferenceError(w, http.StatusNotFound, "not_found", "the management API is not served on the inference port")
			return
		}
		if _, ok := a.Keys.Verify(auth.KeyFromRequest(r)); !ok {
			inferenceError(w, http.StatusUnauthorized, "authentication_error", "missing or invalid API key")
			return
		}
		inferenceError(w, http.StatusNotFound, "not_found", "no such endpoint: "+r.Method+" "+r.URL.Path)
	})
}

// inferenceError 用 OpenAI 形状的错误：路径不认识时也不知道是哪种协议。
func inferenceError(w http.ResponseWriter, status int, typ, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": typ, "message": msg}})
}
