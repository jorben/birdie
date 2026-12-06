package api

import (
	"net/http"
	"strconv"

	"github.com/jorben/birdie/pkg/api"
)

func (s *Server) listRoutes(w http.ResponseWriter, r *http.Request, c caller) {
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "limit: want 1 to 1000")
			return
		}
		limit = n
	}
	writeJSON(w, http.StatusOK, s.Router.Traces.List(limit))
}

func (s *Server) listRests(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, s.Router.Rests.List())
}

// removeRest 立即结束一个 key 的冷却（用户补了余额、换了 key），阶梯位置也清零。
func (s *Server) removeRest(w http.ResponseWriter, r *http.Request, c caller) {
	key := r.PathValue("key")
	if !s.Router.Rests.Remove(key) {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "no rest for "+key)
		return
	}
	s.Log.Info("rest lifted", "key", key, "by", c.String())
	writeJSON(w, http.StatusOK, map[string]string{"key": key})
}

func (s *Server) concurrency(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, s.Router.Limiter.Snapshot())
}
