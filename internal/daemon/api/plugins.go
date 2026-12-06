package api

import (
	"errors"
	"net/http"

	"github.com/jorben/birdie/internal/daemon/account"
	"github.com/jorben/birdie/pkg/api"
)

// writeAccountError 把插件宿主的错误写成管理 API 的错误。
func (s *Server) writeAccountError(w http.ResponseWriter, err error) {
	var ae *account.Error
	if errors.As(err, &ae) {
		writeError(w, ae.Status, ae.Code, ae.Message)
		return
	}
	s.Log.Error("plugin host operation failed", "err", err)
	writeError(w, http.StatusInternalServerError, api.CodeInternal, "internal error; see the birdied log")
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, s.Plugins.Plugins())
}

func (s *Server) getPlugin(w http.ResponseWriter, r *http.Request, c caller) {
	p, err := s.Plugins.Plugin(r.PathValue("id"))
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// updatePlugin 是 PUT /plugins/{id}：确认（带上要确认的模块和版本，D26）和打开 / 关掉。经控制 socket
// 时确认方式记为 cli，经管理端口时记为 desktop。
func (s *Server) updatePlugin(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.PluginUpdate
	if !decode(w, r, &req) {
		return
	}
	if req.Confirm == nil && req.Enabled == nil {
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "nothing to change: send confirm and/or enabled")
		return
	}
	id := r.PathValue("id")
	var (
		p   api.Plugin
		err error
	)
	if req.Confirm != nil {
		by := account.ByDesktop
		if c.local {
			by = account.ByCLI
		}
		if p, err = s.Plugins.Confirm(id, *req.Confirm, by); err != nil {
			s.writeAccountError(w, err)
			return
		}
		s.Log.Info("plugin confirmation recorded", "plugin", id, "by", c.String())
	}
	if req.Enabled != nil {
		if p, err = s.Plugins.SetEnabled(id, *req.Enabled); err != nil {
			s.writeAccountError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request, c caller) {
	writeJSON(w, http.StatusOK, s.Plugins.Accounts())
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request, c caller) {
	a, err := s.Plugins.Account(r.PathValue("id"))
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.AuthorizeRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Plugin == "" || req.Method == "" {
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, "plugin and method are required")
		return
	}
	st, err := s.Plugins.Authorize(r.Context(), req)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) pasteAuth(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.AuthPaste
	if !decode(w, r, &req) {
		return
	}
	res, err := s.Plugins.Paste(r.Context(), r.PathValue("authId"), req.Input)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, res)
}

func (s *Server) cancelAuth(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("authId")
	if err := s.Plugins.CancelAuth(id); err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"authId": id})
}

func (s *Server) setAccountSettings(w http.ResponseWriter, r *http.Request, c caller) {
	var req api.AccountSettings
	if !decode(w, r, &req) {
		return
	}
	a, err := s.Plugins.SetSettings(r.PathValue("id"), req)
	if err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("id")
	if err := s.Plugins.DeleteAccount(id); err != nil {
		s.writeAccountError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": id})
}
