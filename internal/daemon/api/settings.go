package api

import (
	"errors"
	"net/http"

	"github.com/jorben/birdie/internal/daemon/settings"
	"github.com/jorben/birdie/pkg/api"
)

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, s.Settings.Get())
}

// putSettings 是 PUT /settings：整体替换，带读到的 revision。
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, c caller) {
	var in api.Settings
	if !decode(w, r, &in) {
		return
	}
	out, err := s.Settings.Update(in)
	switch {
	case errors.Is(err, settings.ErrRevisionConflict):
		writeError(w, http.StatusConflict, api.CodeRevisionConflict, err.Error())
	case errors.Is(err, settings.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, err.Error())
	case err != nil:
		s.Log.Error("settings not saved", "err", err)
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "internal error; see the birdied log")
	default:
		writeJSON(w, http.StatusOK, out)
	}
}
