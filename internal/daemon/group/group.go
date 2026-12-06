// Package group 是路由组（docs/m1/01-plan.md §7.2、docs/subsystems/groups.md）：groups.json 里的组，成员是
// <provider 或插件 id>/<model>[:<effort>] 或 group/<id>（嵌套）。组的解析和路由在 gateway；
// 这里只管存储和校验。自动发现组 auto/<model> 不存储，由 gateway 按 provider 的模型列表现算。
package group

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/api"
)

// File 是数据目录里的文件名。
const File = "groups.json"

// 前缀。
const (
	Prefix     = "group/"
	AutoPrefix = "auto/"
)

// MaxMembers 是一个组最多的成员数；MaxDepth 是嵌套的最大层数。
const (
	MaxMembers = 64
	MaxDepth   = 8
)

// 错误。
var (
	ErrNotFound         = errors.New("group not found")
	ErrRevisionConflict = errors.New("revision conflict")
	ErrIDConflict       = errors.New("id conflict")
	ErrInvalid          = errors.New("invalid group")
	ErrInUse            = errors.New("group in use")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

var idPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Routings 是组可用的策略（和 provider 的一样，作用在全部成员的全部 key 上）。
var Routings = []string{"order", "rotate", "smart"}

// Group 是一个路由组。
type Group struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Note      string    `json:"note,omitempty"`
	Members   []string  `json:"members"`
	Routing   string    `json:"routing"`
	Revision  int64     `json:"revision"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (g *Group) clone() *Group {
	c := *g
	c.Members = slices.Clone(g.Members)
	return &c
}

// View 是管理 API 的表示；missing 由调用方算好。
func (g *Group) View(missing []string) api.Group {
	return api.Group{ID: g.ID, Name: g.Name, Note: g.Note, Members: slices.Clone(g.Members), Routing: g.Routing,
		Missing: missing, Revision: g.Revision, CreatedAt: g.CreatedAt, UpdatedAt: g.UpdatedAt}
}

type file struct {
	Version int      `json:"version"`
	Groups  []*Group `json:"groups"`
}

// Store 是 groups.json 里的全部路由组。并发安全。
type Store struct {
	path string
	log  *slog.Logger

	mu     sync.RWMutex
	groups []*Group

	// ProviderExists 报告 id 是不是 provider 或插件的 id（成员的前缀要存在），可以为 nil（不检查）
	ProviderExists func(id string) bool
	// OnChange 在组变化后调用（发 SSE），可以为 nil
	OnChange func()
	// Now 是时钟（测试用）
	Now func() time.Time
}

// Load 读 groups.json（不存在时为空）。读不出时返回错误，Daemon 拒绝启动。
func Load(path string, log *slog.Logger) (*Store, error) {
	var f file
	if _, err := store.ReadJSON(path, &f); err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	s := &Store{path: path, log: log, Now: time.Now}
	for _, g := range f.Groups {
		if g != nil && g.ID != "" {
			if g.Members == nil {
				g.Members = []string{}
			}
			s.groups = append(s.groups, g)
		}
	}
	return s, nil
}

func (s *Store) save(groups []*Group) error {
	if err := store.WriteJSON(s.path, file{Version: store.FormatVersion, Groups: groups}, 0o600, atomicfile.Generational); err != nil {
		return err
	}
	s.groups = groups
	return nil
}

func (s *Store) changed() {
	if s.OnChange != nil {
		s.OnChange()
	}
}

func (s *Store) find(groups []*Group, id string) int {
	return slices.IndexFunc(groups, func(g *Group) bool { return g.ID == id })
}

// List 返回全部组的副本。
func (s *Store) List() []*Group {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Group, len(s.groups))
	for i, g := range s.groups {
		out[i] = g.clone()
	}
	return out
}

// Get 按 id 返回副本。
func (s *Store) Get(id string) (*Group, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if i := s.find(s.groups, id); i >= 0 {
		return s.groups[i].clone(), true
	}
	return nil, false
}

// SplitEffort 拆模型名末尾的推理档位后缀（:none / :low / :medium / :high / :off）。
func SplitEffort(name string) (base, effort string) {
	if i := strings.LastIndexByte(name, ':'); i > 0 {
		switch e := strings.ToLower(name[i+1:]); e {
		case "none", "low", "medium", "high", "off":
			if e == "off" {
				e = "none"
			}
			return name[:i], e
		}
	}
	return name, ""
}

// normalize 校验并规整 spec。
func (s *Store) normalize(spec *api.GroupSpec) error {
	spec.ID = strings.TrimSpace(spec.ID)
	if !idPattern.MatchString(spec.ID) {
		return invalid("id %q: want [a-z0-9-]{1,32}", spec.ID)
	}
	spec.Name, spec.Note = strings.TrimSpace(spec.Name), strings.TrimSpace(spec.Note)
	if spec.Name == "" {
		spec.Name = spec.ID
	}
	if strings.ContainsAny(spec.Note, "\r\n") || len(spec.Note) > 500 {
		return invalid("note: one line, at most 500 bytes")
	}
	if spec.Routing == "" {
		spec.Routing = "order"
	}
	if !slices.Contains(Routings, spec.Routing) {
		return invalid("routing %q: want order, rotate or smart", spec.Routing)
	}
	if len(spec.Members) == 0 || len(spec.Members) > MaxMembers {
		return invalid("a group has 1 to %d members", MaxMembers)
	}
	seen := map[string]bool{}
	for i, m := range spec.Members {
		m = strings.TrimSpace(m)
		spec.Members[i] = m
		if seen[m] {
			return invalid("member %q listed twice", m)
		}
		seen[m] = true
		if child, ok := strings.CutPrefix(m, Prefix); ok {
			if !idPattern.MatchString(child) {
				return invalid("member %q: not a group id", m)
			}
			continue
		}
		if strings.HasPrefix(m, AutoPrefix) {
			continue // 自动发现组：成员现算
		}
		pid, model, ok := strings.Cut(m, "/")
		base, _ := SplitEffort(model)
		if !ok || pid == "" || base == "" {
			return invalid("member %q: want <provider>/<model>[:effort], auto/<model> or group/<id>", m)
		}
		if s.ProviderExists != nil && !s.ProviderExists(pid) {
			return invalid("member %q: no provider or plugin %q", m, pid)
		}
	}
	return nil
}

// checkGraph 检查组引用的组都存在、没有环、嵌套不超过 MaxDepth；调用方持有锁。
func checkGraph(groups []*Group) error {
	byID := map[string]*Group{}
	for _, g := range groups {
		byID[g.ID] = g
	}
	var walk func(id string, path []string) error
	walk = func(id string, path []string) error {
		if slices.Contains(path, id) {
			return invalid("groups refer to each other in a loop: %s", strings.Join(append(path, id), " → "))
		}
		if len(path) >= MaxDepth {
			return invalid("groups are nested more than %d deep", MaxDepth)
		}
		g := byID[id]
		for _, m := range g.Members {
			if child, ok := strings.CutPrefix(m, Prefix); ok {
				if byID[child] == nil {
					return invalid("group %s: member %q: no such group", id, m)
				}
				if err := walk(child, append(path, id)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, g := range groups {
		if err := walk(g.ID, nil); err != nil {
			return err
		}
	}
	return nil
}

// Create 新建组。
func (s *Store) Create(spec api.GroupSpec) (*Group, error) {
	if err := s.normalize(&spec); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.find(s.groups, spec.ID) >= 0 {
		return nil, fmt.Errorf("%w: group %q exists", ErrIDConflict, spec.ID)
	}
	now := s.Now().UTC().Truncate(time.Second)
	g := &Group{ID: spec.ID, Name: spec.Name, Note: spec.Note, Members: spec.Members, Routing: spec.Routing, Revision: 1, CreatedAt: now, UpdatedAt: now}
	groups := append(slices.Clone(s.groups), g)
	if err := checkGraph(groups); err != nil {
		return nil, err
	}
	if err := s.save(groups); err != nil {
		return nil, err
	}
	s.log.Info("group created", "group", g.ID, "members", len(g.Members))
	defer s.changed()
	return g.clone(), nil
}

// Update 替换组 id（PUT）。spec.Revision 必须等于当前值；spec.ID 和 id 不同时改名，其他组里的
// group/<id> 一起改。
func (s *Store) Update(id string, spec api.GroupSpec) (*Group, error) {
	if spec.ID == "" {
		spec.ID = id
	}
	if err := s.normalize(&spec); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(s.groups, id)
	if i < 0 {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	old := s.groups[i]
	if spec.Revision != old.Revision {
		return nil, fmt.Errorf("%w (have revision %d, request has %d)", ErrRevisionConflict, old.Revision, spec.Revision)
	}
	if spec.ID != id && s.find(s.groups, spec.ID) >= 0 {
		return nil, fmt.Errorf("%w: group %q exists", ErrIDConflict, spec.ID)
	}
	now := s.Now().UTC().Truncate(time.Second)
	g := &Group{ID: spec.ID, Name: spec.Name, Note: spec.Note, Members: spec.Members, Routing: spec.Routing,
		Revision: old.Revision + 1, CreatedAt: old.CreatedAt, UpdatedAt: now}
	groups := slices.Clone(s.groups)
	groups[i] = g
	if spec.ID != id {
		groups = rewrite(groups, Prefix+id, Prefix+spec.ID, now)
	}
	if err := checkGraph(groups); err != nil {
		return nil, err
	}
	if err := s.save(groups); err != nil {
		return nil, err
	}
	s.log.Info("group updated", "group", spec.ID, "revision", g.Revision)
	defer s.changed()
	return g.clone(), nil
}

// rewrite 把各组成员里的 from（或 from/…，或带档位后缀的）换成 to，改过的组 revision 加一。
func rewrite(groups []*Group, from, to string, now time.Time) []*Group {
	out := make([]*Group, len(groups))
	for i, g := range groups {
		changed := false
		members := slices.Clone(g.Members)
		for j, m := range members {
			switch {
			case m == from:
				members[j], changed = to, true
			case strings.HasPrefix(m, from+"/") || strings.HasPrefix(m, from+":"):
				members[j], changed = to+m[len(from):], true
			}
		}
		if !changed {
			out[i] = g
			continue
		}
		c := g.clone()
		c.Members, c.Revision, c.UpdatedAt = members, g.Revision+1, now
		out[i] = c
	}
	return out
}

// Delete 删除组。被别的组引用时返回 ErrInUse，列出这些组。
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(s.groups, id)
	if i < 0 {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if users := referrers(s.groups, Prefix+id, ""); len(users) > 0 {
		return fmt.Errorf("%w: group %s is a member of %s", ErrInUse, id, strings.Join(users, ", "))
	}
	if err := s.save(slices.Delete(slices.Clone(s.groups), i, i+1)); err != nil {
		return err
	}
	s.log.Info("group deleted", "group", id)
	defer s.changed()
	return nil
}

// referrers 返回成员里引用 ref（ref 本身或 ref/…）的组，形如 group/<id>；skip 是不算的组。
func referrers(groups []*Group, ref, skip string) []string {
	var out []string
	for _, g := range groups {
		if g.ID == skip {
			continue
		}
		for _, m := range g.Members {
			base, _ := SplitEffort(m)
			if base == ref || strings.HasPrefix(m, ref+"/") {
				out = append(out, Prefix+g.ID)
				break
			}
		}
	}
	return out
}

// CanDeleteProvider 是 provider.Store.CanDelete：provider 被组引用时不能删除，错误里列出这些组
// （docs/m1/01-plan.md §8.2）。
func (s *Store) CanDeleteProvider(id string) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if users := referrers(s.groups, id, ""); len(users) > 0 {
		return fmt.Errorf("provider %s is used by %s; remove it from them first", id, strings.Join(users, ", "))
	}
	return nil
}

// RenameProvider 是 provider.Store.OnRename：provider 改名后，组成员里的 <old>/… 一起改。
func (s *Store) RenameProvider(old, new string) {
	s.mu.Lock()
	groups := rewrite(s.groups, old, new, s.Now().UTC().Truncate(time.Second))
	changed := !slices.Equal(groups, s.groups)
	if changed {
		if err := s.save(groups); err != nil {
			s.log.Error("groups.json not written after a provider rename; members still name the old id", "from", old, "to", new, "err", err)
			changed = false
		}
	}
	s.mu.Unlock()
	if changed {
		s.log.Info("group members follow a provider rename", "from", old, "to", new)
		s.changed()
	}
}
