// Package api 是管理面的 handler（docs/m1/01-plan.md §8）。
//
// 同一组 handler 挂在两个地方：管理端口的 /api/v1（要求管理 header），和本机控制 socket 的
// /control/v1（能连上 socket 就是授权，只开放运维子命令用的几条，§5.4）。两边调用同一组
// auth.Auth 方法，写入路径只有一条。
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/account"
	"github.com/jorben/birdie/internal/daemon/auth"
	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/events"
	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/internal/daemon/settings"
	"github.com/jorben/birdie/internal/daemon/usage"
	"github.com/jorben/birdie/pkg/api"
)

// pingEvery 是 SSE 心跳的间隔。
var pingEvery = 15 * time.Second

// maxBody 是管理 API 请求体的上限。
const maxBody = 1 << 20

// Server 是管理面。
type Server struct {
	Auth      *auth.Auth
	Providers *provider.Store
	Catalog   *catalog.Catalog
	Usage     *usage.Ledger
	Router    *routing.Router
	Plugins   *account.Manager // 插件宿主；纯净版里没有插件，仍然非 nil
	Groups    *group.Store
	Settings  *settings.Store
	Bus       *events.Bus
	Log       *slog.Logger
	// Info 生成 GET /info 的响应（AdminGroup 由 handler 填）。
	Info func() api.Info
	// Version 生成控制 socket 上 GET /control/v1/version 的响应。
	Version func() api.ControlVersion
	// Stop 请 Daemon 优雅退出（控制 socket 上的 POST /control/v1/stop），和收到 SIGTERM 一样。
	// 只发起，不等退出完成。
	Stop func()
	// InstanceID 用于 /healthz。
	InstanceID string
}

// caller 是发起请求的一方：管理 header 的一组，或经控制 socket 的本机（Group 为零值）。
type caller struct {
	group auth.Group
	local bool
}

func (c caller) String() string {
	if c.local {
		return "local"
	}
	return c.group.Name
}

type handlerFunc func(w http.ResponseWriter, r *http.Request, c caller)

// AdminHandler 是管理端口的 handler：/healthz 免认证，其余都要求管理 header。
func (s *Server) AdminHandler() http.Handler {
	inner := http.NewServeMux()
	route := func(pattern string, h handlerFunc) {
		inner.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			h(w, r, r.Context().Value(callerKey{}).(caller))
		})
	}
	p := api.Prefix
	route("GET "+p+"/info", s.info)
	route("GET "+p+"/events", s.events)
	route("GET "+p+"/admin-headers", s.listHeaders)
	route("POST "+p+"/admin-headers", s.addHeader)
	route("POST "+p+"/admin-headers/{name}/rotate", s.rotateHeader)
	route("DELETE "+p+"/admin-headers/{name}", s.removeHeader)
	route("GET "+p+"/keys", s.listKeys)
	route("POST "+p+"/keys", s.issueKey)
	route("DELETE "+p+"/keys", s.revokeKeysByName)
	route("DELETE "+p+"/keys/{id}", s.revokeKey)
	route("GET "+p+"/presets", s.listPresets)
	route("GET "+p+"/providers", s.listProviders)
	route("POST "+p+"/providers", s.createProvider)
	route("GET "+p+"/providers/{id}", s.getProvider)
	route("PUT "+p+"/providers/{id}", s.updateProvider)
	route("DELETE "+p+"/providers/{id}", s.deleteProvider)
	route("POST "+p+"/providers/{id}/test", s.testProvider)
	route("POST "+p+"/providers/{id}/models/refresh", s.refreshProviderModels)
	route("GET "+p+"/models", s.listModels)
	route("GET "+p+"/catalog", s.catalogStatus)
	route("POST "+p+"/catalog/refresh", s.refreshCatalog)
	route("GET "+p+"/usage/summary", s.usageSummary)
	route("GET "+p+"/usage/records", s.usageRecords)
	route("GET "+p+"/routes", s.listRoutes)
	route("GET "+p+"/rests", s.listRests)
	route("DELETE "+p+"/rests/{key...}", s.removeRest)
	route("GET "+p+"/concurrency", s.concurrency)
	route("GET "+p+"/groups", s.listGroups)
	route("POST "+p+"/groups", s.createGroup)
	route("GET "+p+"/groups/{id}", s.getGroup)
	route("PUT "+p+"/groups/{id}", s.updateGroup)
	route("DELETE "+p+"/groups/{id}", s.deleteGroup)
	route("GET "+p+"/settings", s.getSettings)
	route("PUT "+p+"/settings", s.putSettings)
	route("GET "+p+"/plugins", s.listPlugins)
	route("GET "+p+"/plugins/{id}", s.getPlugin)
	route("PUT "+p+"/plugins/{id}", s.updatePlugin)
	route("GET "+p+"/accounts", s.listAccounts)
	route("POST "+p+"/accounts/authorize", s.authorize)
	route("POST "+p+"/accounts/authorize/{authId}/paste", s.pasteAuth)
	route("DELETE "+p+"/accounts/authorize/{authId}", s.cancelAuth)
	route("GET "+p+"/accounts/{id}", s.getAccount)
	route("PUT "+p+"/accounts/{id}/settings", s.setAccountSettings)
	route("DELETE "+p+"/accounts/{id}", s.deleteAccount)
	inner.HandleFunc("/", notFound)

	outer := http.NewServeMux()
	outer.HandleFunc("GET /healthz", s.health(api.PlaneAdmin))
	outer.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		g, ok := s.Auth.Headers.Verify(r.Header)
		if !ok {
			// 不说明是名错还是值错，也不区分路径存不存在
			writeError(w, http.StatusUnauthorized, api.CodeUnauthorized, "missing or invalid admin header")
			return
		}
		ctx := r.Context()
		r = r.WithContext(contextWith(ctx, caller{group: g}))
		inner.ServeHTTP(w, r)
	})
	return s.logged(outer)
}

// ControlHandler 是本机控制 socket 的 handler。只开放运维子命令用的几条；子命令带上控制协议
// 版本，和 Daemon 的不一致时返回 protocol_mismatch。
func (s *Server) ControlHandler() http.Handler {
	mux := http.NewServeMux()
	local := func(h handlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { h(w, r, caller{local: true}) }
	}
	p := api.ControlPrefix
	mux.HandleFunc("GET "+p+"/version", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.Version()) })
	mux.HandleFunc("POST "+p+"/stop", func(w http.ResponseWriter, r *http.Request) {
		v := s.Version()
		writeJSON(w, http.StatusAccepted, api.ControlStopping{ProcessID: v.ProcessID, InstanceID: v.InstanceID})
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if s.Stop != nil {
			s.Log.Info("stop requested over the control socket")
			s.Stop()
		}
	})
	mux.HandleFunc("GET "+p+"/admin-headers", local(s.listHeaders))
	mux.HandleFunc("POST "+p+"/admin-headers", local(s.addHeader))
	mux.HandleFunc("POST "+p+"/admin-headers/{name}/rotate", local(s.rotateHeader))
	mux.HandleFunc("DELETE "+p+"/admin-headers/{name}", local(s.removeHeader))
	mux.HandleFunc("GET "+p+"/plugins", local(s.listPlugins))
	mux.HandleFunc("PUT "+p+"/plugins/{id}", local(s.updatePlugin))
	mux.HandleFunc("/", notFound)
	return s.logged(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(api.ControlProtocolHeader, api.ControlProtocol)
		if got := r.Header.Get(api.ControlProtocolHeader); got != api.ControlProtocol && !strings.HasSuffix(r.URL.Path, "/version") {
			writeError(w, http.StatusBadRequest, api.CodeProtocolMismatch,
				fmt.Sprintf("control protocol %q, this birdied speaks %q; run the birdied binary of the running daemon's version", got, api.ControlProtocol))
			return
		}
		mux.ServeHTTP(w, r)
	}))
}

func (s *Server) health(plane string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, api.Health{InstanceID: s.InstanceID, Plane: plane})
	}
}

// HealthHandler 是推理端口上的 /healthz。
func (s *Server) HealthHandler() http.HandlerFunc { return s.health(api.PlaneInference) }

type callerKey struct{}

// statusWriter 记下状态码，用于日志；保留 Flush 给 SSE。
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// logged 在 debug 级别记每个请求：方法、路径（不含查询参数）、状态码、耗时。
func (s *Server) logged(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(sw, r)
		s.Log.Debug("admin request", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", time.Since(start).Milliseconds())
	})
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, api.CodeNotFound, "no such endpoint: "+r.Method+" "+r.URL.Path)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, api.ErrorResponse{Error: api.Error{Code: code, Message: msg}})
}

// writeAuthError 把 auth 的错误映射成状态码和错误码。
func (s *Server) writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrNotFound):
		writeError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
	case errors.Is(err, auth.ErrExists):
		writeError(w, http.StatusConflict, api.CodeNameExists, err.Error())
	case errors.Is(err, auth.ErrEnvGroup):
		writeError(w, http.StatusConflict, api.CodeEnvGroup, err.Error())
	case errors.Is(err, auth.ErrSelfRemoval):
		writeError(w, http.StatusConflict, api.CodeSelfRemoval, err.Error())
	case errors.Is(err, auth.ErrInvalidName), errors.Is(err, auth.ErrInvalidHeader), errors.Is(err, auth.ErrInvalidModels):
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, err.Error())
	default:
		s.Log.Error("admin operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "internal error; see the birdied log")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, api.CodeBadRequest, "request body: "+err.Error())
		return false
	}
	return true
}

func (s *Server) changed(resource string) {
	s.Bus.Publish(api.EventConfigChanged, api.ConfigChanged{Resource: resource})
}

func (s *Server) info(w http.ResponseWriter, r *http.Request, c caller) {
	in := s.Info()
	in.AdminGroup = api.GroupRef{ID: c.group.ID, Name: c.group.Name}
	writeJSON(w, http.StatusOK, in)
}

func headerOut(g auth.Group) api.AdminHeader {
	return api.AdminHeader{ID: g.ID, Name: g.Name, Header: g.Header, CreatedAt: g.CreatedAt, Env: g.Env}
}

func (s *Server) listHeaders(w http.ResponseWriter, r *http.Request, c caller) {
	out := []api.AdminHeader{}
	for _, g := range s.Auth.Headers.List() {
		out = append(out, headerOut(g))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addHeader(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.AdminHeaderCreate
	if !decode(w, r, &req) {
		return
	}
	g, value, err := s.Auth.Headers.Add(req.Name, req.Header)
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	s.Log.Info("admin header added", "group", g.Name, "id", g.ID, "by", c.String())
	s.changed("admin-headers")
	writeJSON(w, http.StatusCreated, api.AdminHeaderSecret{AdminHeader: headerOut(g), Value: value})
}

func (s *Server) rotateHeader(w http.ResponseWriter, r *http.Request, c caller) {
	g, value, err := s.Auth.Headers.Rotate(r.PathValue("name"))
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	s.Log.Info("admin header rotated", "group", g.Name, "id", g.ID, "by", c.String())
	s.changed("admin-headers")
	writeJSON(w, http.StatusOK, api.AdminHeaderSecret{AdminHeader: headerOut(g), Value: value})
}

func (s *Server) removeHeader(w http.ResponseWriter, r *http.Request, c caller) {
	revoke, err := boolParam(r, "revokeKeys")
	if err != nil {
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, err.Error())
		return
	}
	g, revoked, err := s.Auth.RemoveHeader(r.PathValue("name"), revoke, c.group.ID)
	if len(revoked) > 0 {
		s.Log.Info("api keys revoked with their admin header group", "group", r.PathValue("name"), "count", len(revoked), "by", c.String())
		s.changed("keys")
	}
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	s.Log.Info("admin header removed", "group", g.Name, "id", g.ID, "by", c.String())
	s.changed("admin-headers")
	writeJSON(w, http.StatusOK, api.AdminHeaderRemoved{AdminHeader: headerOut(g), RevokedKeys: s.keysOut(revoked)})
}

func boolParam(r *http.Request, name string) (bool, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s=%q: want true or false", name, v)
	}
	return b, nil
}

func (s *Server) keyOut(k auth.Key) api.Key {
	out := api.Key{ID: k.ID, Owner: k.Owner, Name: k.Name, Prefix: k.Prefix, Models: k.Models, CreatedAt: k.CreatedAt,
		LastUsedAt: s.Auth.Keys.LastUsed(k.ID)}
	if name, ok := s.Auth.OwnerName(k.Owner); ok {
		out.OwnerName = name
	} else {
		out.OwnerRemoved = true
	}
	return out
}

func (s *Server) keysOut(keys []auth.Key) []api.Key {
	out := make([]api.Key, 0, len(keys))
	for _, k := range keys {
		out = append(out, s.keyOut(k))
	}
	return out
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, s.keysOut(s.Auth.Keys.List()))
}

func (s *Server) issueKey(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.KeyCreate
	if !decode(w, r, &req) {
		return
	}
	k, plain, err := s.Auth.Keys.Issue(c.group.ID, req.Name, req.Models)
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	s.Log.Info("api key issued", "key", c.group.Name+"/"+k.Name, "prefix", k.Prefix, "by", c.String())
	s.changed("keys")
	writeJSON(w, http.StatusCreated, api.KeySecret{Key: s.keyOut(k), Secret: plain})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request, c caller) {
	k, err := s.Auth.Keys.Revoke(r.PathValue("id"))
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	s.Log.Info("api key revoked", "id", k.ID, "prefix", k.Prefix, "by", c.String())
	s.changed("keys")
	writeJSON(w, http.StatusOK, s.keyOut(k))
}

// revokeKeysByName：DELETE /keys?name=&keep=，只在当前请求的那一组名下进行。
func (s *Server) revokeKeysByName(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "name is required")
		return
	}
	revoked, err := s.Auth.Keys.RevokeByName(c.group.ID, name, q.Get("keep"))
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	if len(revoked) > 0 {
		s.Log.Info("api keys revoked by name", "name", c.group.Name+"/"+name, "count", len(revoked), "by", c.String())
		s.changed("keys")
	}
	writeJSON(w, http.StatusOK, api.KeysRevoked{Revoked: s.keysOut(revoked)})
}
