package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/models"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/pkg/api"
)

// allProviders 是 provider 加上可用插件的表示（和 gateway 解析模型名时用的一样）。
func (s *Server) allProviders() []*provider.Provider {
	return append(s.Providers.List(), s.Plugins.Providers()...)
}

// missingMembers 是组里现在解析不了的成员：provider 不在了或停用、模型被手动禁用、组不存在、
// 没有 provider 列出这个 auto/<model>。
func missingMembers(g *group.Group, groups []*group.Group, providers []*provider.Provider) []string {
	var out []string
	for _, m := range g.Members {
		base, _ := group.SplitEffort(m)
		ok := false
		switch {
		case strings.HasPrefix(base, group.Prefix):
			ok = slices.ContainsFunc(groups, func(x *group.Group) bool { return group.Prefix+x.ID == base })
		case strings.HasPrefix(base, group.AutoPrefix):
			model := strings.TrimPrefix(base, group.AutoPrefix)
			ok = slices.ContainsFunc(providers, func(p *provider.Provider) bool { return p.Enabled && slices.Contains(p.EnabledModels(), model) })
		default:
			pid, model, _ := strings.Cut(base, "/")
			for _, p := range providers {
				if p.ID == pid && p.Enabled {
					ok = !slices.ContainsFunc(p.Models, func(x provider.Model) bool { return x.ID == model && x.Disabled })
				}
			}
		}
		if !ok {
			out = append(out, m)
		}
	}
	return out
}

func (s *Server) writeGroupError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, group.ErrNotFound):
		writeError(w, http.StatusNotFound, api.CodeNotFound, err.Error())
	case errors.Is(err, group.ErrRevisionConflict):
		writeError(w, http.StatusConflict, api.CodeRevisionConflict, err.Error())
	case errors.Is(err, group.ErrIDConflict):
		writeError(w, http.StatusConflict, api.CodeIDConflict, err.Error())
	case errors.Is(err, group.ErrInUse):
		writeError(w, http.StatusConflict, api.CodeInUse, err.Error())
	case errors.Is(err, group.ErrInvalid):
		writeError(w, http.StatusBadRequest, api.CodeInvalidArgument, err.Error())
	default:
		s.Log.Error("group operation failed", "err", err)
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "internal error; see the birdied log")
	}
}

// listGroups 是 GET /groups：保存的路由组，加上现算的自动发现组（auto: true，只读）。
func (s *Server) listGroups(w http.ResponseWriter, r *http.Request, c caller) {
	providers, groups := s.allProviders(), s.Groups.List()
	out := []api.Group{}
	for _, g := range groups {
		out = append(out, g.View(missingMembers(g, groups, providers)))
	}
	for _, a := range models.Autos(providers) {
		members := make([]string, len(a.Providers))
		for i, p := range a.Providers {
			members[i] = p + "/" + a.Model
		}
		out = append(out, api.Group{ID: a.Model, Name: group.AutoPrefix + a.Model, Members: members, Routing: "order", Auto: true})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request, c caller) {
	g, ok := s.Groups.Get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, api.CodeNotFound, "group not found: "+r.PathValue("id"))
		return
	}
	writeJSON(w, http.StatusOK, g.View(missingMembers(g, s.Groups.List(), s.allProviders())))
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request, c caller) {
	var spec api.GroupSpec
	if !decode(w, r, &spec) {
		return
	}
	g, err := s.Groups.Create(spec)
	if err != nil {
		s.writeGroupError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, g.View(missingMembers(g, s.Groups.List(), s.allProviders())))
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request, c caller) {
	var spec api.GroupSpec
	if !decode(w, r, &spec) {
		return
	}
	g, err := s.Groups.Update(r.PathValue("id"), spec)
	if err != nil {
		s.writeGroupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g.View(missingMembers(g, s.Groups.List(), s.allProviders())))
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request, c caller) {
	id := r.PathValue("id")
	if err := s.Groups.Delete(id); err != nil {
		s.writeGroupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, api.GroupDeleted{ID: id})
}
