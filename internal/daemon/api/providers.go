package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/models"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/pkg/api"
)

// writeProviderError 把 provider 的错误映射成状态码和错误码。
func (s *Server) writeProviderError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, provider.ErrNotFound):
		writeError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
	case errors.Is(err, provider.ErrRevisionConflict):
		writeError(w, http.StatusConflict, api.CodeRevisionConflict, err.Error())
	case errors.Is(err, provider.ErrIDConflict):
		writeError(w, http.StatusConflict, api.CodeIDConflict, err.Error())
	case errors.Is(err, provider.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, err.Error())
	default:
		s.Log.Error("provider operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "internal error; see the birdied log")
	}
}

func (s *Server) listPresets(w http.ResponseWriter, r *http.Request, c caller) {
	out := []api.Preset{}
	for _, p := range provider.Presets() {
		out = append(out, p.Preset)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listProviders(w http.ResponseWriter, r *http.Request, c caller) {
	out := []api.Provider{}
	for _, p := range s.Providers.List() {
		out = append(out, p.View())
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getProvider(w http.ResponseWriter, r *http.Request, c caller) {
	p, ok := s.Providers.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "provider not found: "+r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, p.View())
}

func (s *Server) createProvider(w http.ResponseWriter, r *http.Request, c caller) {
	var spec api.ProviderSpec
	if !decode(w, r, &spec) {
		return
	}
	p, err := s.Providers.Create(r.Context(), spec)
	if err != nil {
		s.writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p.View())
}

func (s *Server) updateProvider(w http.ResponseWriter, r *http.Request, c caller) {
	var spec api.ProviderSpec
	if !decode(w, r, &spec) {
		return
	}
	p, err := s.Providers.Update(r.Context(), r.PathValue("id"), spec)
	if err != nil {
		s.writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p.View())
}

func (s *Server) deleteProvider(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("id")
	if err := s.Providers.Delete(id); err != nil {
		if !errors.Is(err, provider.ErrNotFound) && s.Providers.CanDelete != nil {
			// CanDelete 拒绝：被路由组引用
			writeError(w, http.StatusConflict, api.CodeInUse, err.Error())
			return
		}
		s.writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.ProviderDeleted{ID: id})
}

func (s *Server) testProvider(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.ProviderTest
	if r.ContentLength != 0 {
		if !decode(w, r, &req) {
			return
		}
	} else {
		io.Copy(io.Discard, r.Body)
	}
	res, err := s.Providers.Test(r.Context(), r.PathValue("id"), req.KeyID)
	if err != nil {
		s.writeProviderError(w, err)
		return
	}
	s.recordProbes(r.PathValue("id"), res)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) refreshProviderModels(w http.ResponseWriter, r *http.Request, c caller) {
	p, err := s.Providers.RefreshModels(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeProviderError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p.View())
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request, c caller) {
	ps := s.allProviders()
	writeJSON(w, http.StatusOK, models.WithGroups(models.List(ps, s.Catalog), ps, s.Groups.List(), s.Catalog))
}

func (s *Server) catalogStatus(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, catalogView(s.Catalog.Status()))
}

func (s *Server) refreshCatalog(w http.ResponseWriter, r *http.Request, c caller) {
	if err := s.Catalog.Refresh(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, api.CodeUpstream, "model catalog update failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, catalogView(s.Catalog.Status()))
}

func catalogView(st catalog.Status) api.Catalog {
	return api.Catalog{Source: st.Source, FetchedAt: st.FetchedAt, Providers: st.Providers, Models: st.Models, LastError: st.LastError}
}
