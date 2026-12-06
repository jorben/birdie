package provider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/outbound"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/api"
)

// File 是数据目录里的文件名。
const File = "providers.json"

// 后台刷新模型列表的节奏；创建或修改时同步拉一次的上限。
var (
	refreshEvery   = 6 * time.Hour
	refreshCheck   = 10 * time.Minute
	refreshTimeout = 15 * time.Second
)

type file struct {
	Version   int         `json:"version"`
	Providers []*Provider `json:"providers"`
}

// Store 是 providers.json 里的全部 provider。并发安全。
type Store struct {
	path   string
	sealer *store.Sealer
	log    *slog.Logger

	mu        sync.RWMutex
	providers []*Provider

	// OnChange 在 provider 增删改、模型列表变化后调用（发 SSE），可以为 nil。
	OnChange func()
	// Reserved 报告 id 是否被别的东西占用（编进来的插件 id，account.Manager.Registered），可以为 nil。
	Reserved func(id string) bool
	// CanDelete 在删除前检查（路由组引用了它时拒绝），可以为 nil。
	CanDelete func(id string) error
	// OnRename 在改名写盘之后调用（路由组的成员跟着改），可以为 nil。
	OnRename func(old, new string)
}

// Load 读 providers.json（不存在时为空）。key 解不开时标为 undecryptable，原密文保留，
// 等用户重新填写时才覆盖（docs/m1/01-plan.md §4.4）。读不出时返回错误，Daemon 拒绝启动。
func Load(path string, sealer *store.Sealer, log *slog.Logger) (*Store, error) {
	var f file
	if _, err := store.ReadJSON(path, &f); err != nil {
		return nil, fmt.Errorf("providers: %w", err)
	}
	s := &Store{path: path, sealer: sealer, log: log}
	for _, p := range f.Providers {
		if p == nil || p.ID == "" {
			continue
		}
		if p.UID == "" {
			p.UID = "pv_" + store.RandomID(12)
		}
		for i := range p.Keys {
			k := &p.Keys[i]
			if k.Sealed == "" {
				continue
			}
			b, err := sealer.Open(k.Sealed)
			if err != nil {
				k.undecryptable = true
				log.Warn("provider key can't be decrypted (secret.key changed?); enter it again", "provider", p.ID, "key", k.Name)
				continue
			}
			k.plain = string(b)
		}
		if store.IsSealed(p.ProxySealed) {
			b, err := sealer.Open(p.ProxySealed)
			if err != nil {
				p.proxyUndecryptable = true
				log.Warn("provider proxy can't be decrypted (secret.key changed?); enter it again", "provider", p.ID)
			} else {
				p.proxy = string(b)
			}
		} else {
			p.proxy = p.ProxySealed
		}
		s.providers = append(s.providers, p)
	}
	return s, nil
}

// save 写 providers.json；调用方持有写锁。失败时调用方恢复内存状态。
func (s *Store) save(providers []*Provider) error {
	if err := store.WriteJSON(s.path, file{Version: store.FormatVersion, Providers: providers}, 0o600, atomicfile.Generational); err != nil {
		return err
	}
	s.providers = providers
	return nil
}

func (s *Store) changed() {
	if s.OnChange != nil {
		s.OnChange()
	}
}

func (s *Store) find(id string) int {
	return slices.IndexFunc(s.providers, func(p *Provider) bool { return p.ID == id })
}

// List 返回全部 provider 的副本。
func (s *Store) List() []*Provider {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Provider, len(s.providers))
	for i, p := range s.providers {
		out[i] = p.clone()
	}
	return out
}

// Get 按 id 返回副本。
func (s *Store) Get(id string) (*Provider, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if i := s.find(id); i >= 0 {
		return s.providers[i].clone(), true
	}
	return nil, false
}

// Create 新建 provider，然后同步拉一次模型列表（最多 refreshTimeout；失败不影响创建，原因
// 记在 ModelsError）。
func (s *Store) Create(ctx context.Context, spec api.ProviderSpec) (*Provider, error) {
	if err := validateSpec(&spec); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	p := &Provider{UID: "pv_" + store.RandomID(12), Revision: 1, CreatedAt: now}
	s.mu.Lock()
	if err := s.idFree(spec.ID, ""); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if err := s.apply(p, spec, nil); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	p.UpdatedAt = now
	if err := s.save(append(slices.Clone(s.providers), p)); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.mu.Unlock()
	s.changed()
	s.log.Info("provider created", "provider", p.ID, "preset", p.Preset)
	return s.refreshNow(ctx, p.UID)
}

// Update 按 spec 替换 provider id（PUT）。spec.Revision 必须等于当前值；spec.ID 和 id
// 不同时改名。端点、key、代理、预设变了的话同步重新拉模型列表。
func (s *Store) Update(ctx context.Context, id string, spec api.ProviderSpec) (*Provider, error) {
	if spec.ID == "" {
		spec.ID = id
	}
	if err := validateSpec(&spec); err != nil {
		return nil, err
	}
	s.mu.Lock()
	i := s.find(id)
	if i < 0 {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	old := s.providers[i]
	if spec.Revision != old.Revision {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w (have revision %d, request has %d)", ErrRevisionConflict, old.Revision, spec.Revision)
	}
	if spec.ID != id {
		if err := s.idFree(spec.ID, id); err != nil {
			s.mu.Unlock()
			return nil, err
		}
	}
	p := old.clone()
	if err := s.apply(p, spec, old); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	p.Revision++
	p.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	providers := slices.Clone(s.providers)
	providers[i] = p
	if err := s.save(providers); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	refetch := p.Endpoints != old.Endpoints || p.proxy != old.proxy || p.Preset != old.Preset || p.Region != old.Region || keysChanged(old.Keys, p.Keys)
	uid := p.UID
	s.mu.Unlock()
	s.changed()
	if spec.ID != id && s.OnRename != nil {
		s.OnRename(id, spec.ID)
	}
	s.log.Info("provider updated", "provider", spec.ID, "revision", p.Revision)
	if refetch {
		return s.refreshNow(ctx, uid)
	}
	out, _ := s.Get(spec.ID)
	return out, nil
}

func keysChanged(a, b []Key) bool {
	return !slices.EqualFunc(a, b, func(x, y Key) bool { return x.ID == y.ID && x.Sealed == y.Sealed && x.Enabled == y.Enabled })
}

// Delete 删除 provider。
func (s *Store) Delete(id string) error {
	if s.CanDelete != nil {
		if err := s.CanDelete(id); err != nil {
			return err
		}
	}
	s.mu.Lock()
	i := s.find(id)
	if i < 0 {
		s.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if err := s.save(slices.Delete(slices.Clone(s.providers), i, i+1)); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.changed()
	s.log.Info("provider deleted", "provider", id)
	return nil
}

// idFree 检查 id 能否使用；except 是改名前的 id。调用方持有锁。
func (s *Store) idFree(id, except string) error {
	if id != except && s.find(id) >= 0 {
		return fmt.Errorf("%w: %q is used by another provider", ErrIDConflict, id)
	}
	if s.Reserved != nil && s.Reserved(id) {
		return fmt.Errorf("%w: %q is a plugin id", ErrIDConflict, id)
	}
	return nil
}

// apply 把已校验的 spec 写进 p。old 是修改前的 provider（新建时为 nil），用来保留 key 原值、
// 列表来的模型和加密过的代理。
func (s *Store) apply(p *Provider, spec api.ProviderSpec, old *Provider) error {
	p.ID, p.Name, p.Preset, p.Region, p.Endpoints = spec.ID, spec.Name, spec.Preset, spec.Region, spec.Endpoints
	p.Routing, p.MaxConcurrency, p.QueueLimit, p.QueueWait = spec.Routing, spec.MaxConcurrency, spec.QueueLimit, spec.QueueWait
	p.Headers, p.ExtraBody, p.PriceRate = spec.Headers, spec.ExtraBody, spec.PriceRate
	p.Enabled = spec.Enabled == nil || *spec.Enabled

	// key：按 id 对应，不带 secret 的保留原值
	var oldKeys []Key
	if old != nil {
		oldKeys = old.Keys
	}
	p.Keys = nil
	for n, ks := range spec.Keys {
		k := Key{ID: ks.ID, Name: ks.Name, Enabled: ks.Enabled == nil || *ks.Enabled}
		if k.ID != "" {
			j := slices.IndexFunc(oldKeys, func(o Key) bool { return o.ID == ks.ID })
			if j < 0 {
				return invalid("key %q doesn't exist (new keys have no id)", ks.ID)
			}
			k.Sealed, k.plain, k.undecryptable = oldKeys[j].Sealed, oldKeys[j].plain, oldKeys[j].undecryptable
			if k.Name == "" {
				k.Name = oldKeys[j].Name
			}
		} else {
			if ks.Secret == "" {
				return invalid("new key #%d has no secret", n+1)
			}
			k.ID = "pk_" + store.RandomID(12)
		}
		if ks.Secret != "" {
			k.Sealed, k.plain, k.undecryptable = s.sealer.Seal([]byte(ks.Secret)), ks.Secret, false
		}
		if k.Name == "" {
			k.Name = fmt.Sprintf("key-%d", n+1)
		}
		if slices.ContainsFunc(p.Keys, func(o Key) bool { return o.ID == k.ID }) {
			return invalid("key %q listed twice", k.ID)
		}
		p.Keys = append(p.Keys, k)
	}
	if p.Keys == nil {
		p.Keys = []Key{}
	}
	if len(p.Keys) == 0 && !p.noKey() {
		return invalid("preset %s needs at least one key", p.Preset)
	}

	// 模型：列表来的保留，请求里的 disabled 决定启用；不在列表里的当作手动添加
	var oldModels []Model
	if old != nil {
		oldModels = old.Models
	}
	wanted := map[string]api.ProviderModel{}
	for _, m := range spec.Models {
		wanted[m.ID] = m
	}
	p.Models = nil
	for _, om := range oldModels {
		if !om.Listed {
			continue
		}
		m := Model{ID: om.ID, Listed: true, Disabled: om.Disabled}
		if w, ok := wanted[om.ID]; ok {
			m.Disabled, m.Manual = w.Disabled, w.Manual
			delete(wanted, om.ID)
		}
		p.Models = append(p.Models, m)
	}
	for _, m := range spec.Models {
		if _, ok := wanted[m.ID]; ok {
			p.Models = append(p.Models, Model{ID: m.ID, Manual: true, Disabled: m.Disabled})
		}
	}
	if p.Models == nil {
		p.Models = []Model{}
	}

	// 代理：原样带回打了码的值表示不变；带密码的加密存储
	proxy := strings.TrimSpace(spec.Proxy)
	if old != nil && proxy != "" && proxy == outbound.Redact(old.proxy) {
		p.proxy, p.ProxySealed, p.proxyUndecryptable = old.proxy, old.ProxySealed, old.proxyUndecryptable
	} else {
		u, err := outbound.ParseProxy(proxy)
		if err != nil {
			return invalid("%v", err)
		}
		p.proxy, p.proxyUndecryptable = proxy, false
		if u != nil && u.User != nil {
			p.ProxySealed = s.sealer.Seal([]byte(proxy))
		} else {
			p.ProxySealed = proxy
		}
	}
	return nil
}

// RefreshModels 立即从厂商拉一次模型列表（管理 API 的“刷新模型列表”）。
func (s *Store) RefreshModels(ctx context.Context, id string) (*Provider, error) {
	p, ok := s.Get(id)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return s.refreshNow(ctx, p.UID)
}

func (s *Store) refreshNow(ctx context.Context, uid string) (*Provider, error) {
	ctx, cancel := context.WithTimeout(ctx, refreshTimeout)
	defer cancel()
	s.refresh(ctx, uid)
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.providers {
		if p.UID == uid {
			return p.clone(), nil
		}
	}
	return nil, ErrNotFound
}

// refresh 拉 uid 的模型列表并合并：列表来的模型换成新列表（保留各自的 disabled），手动添加的
// 不动。失败时只记原因，原来的列表不变。不改 revision：这不是用户的修改。
func (s *Store) refresh(ctx context.Context, uid string) {
	s.mu.RLock()
	var snap *Provider
	for _, p := range s.providers {
		if p.UID == uid {
			snap = p.clone()
		}
	}
	s.mu.RUnlock()
	if snap == nil {
		return
	}
	ids, err := listModels(ctx, snap)
	s.mu.Lock()
	i := slices.IndexFunc(s.providers, func(p *Provider) bool { return p.UID == uid })
	if i < 0 {
		s.mu.Unlock()
		return
	}
	p := s.providers[i].clone()
	p.ModelsRefreshedAt = time.Now().UTC().Truncate(time.Second)
	if err != nil {
		p.ModelsError = err.Error()
	} else {
		p.ModelsError = ""
		p.Models = mergeListed(p.Models, ids)
	}
	providers := slices.Clone(s.providers)
	providers[i] = p
	if serr := s.save(providers); serr != nil {
		s.log.Error("providers.json not written after a model refresh", "err", serr)
	}
	s.mu.Unlock()
	if err != nil {
		s.log.Warn("model list refresh failed", "provider", p.ID, "err", err)
	} else {
		s.log.Debug("model list refreshed", "provider", p.ID, "models", len(ids))
	}
	s.changed()
}

func mergeListed(models []Model, listed []string) []Model {
	prev := map[string]Model{}
	for _, m := range models {
		prev[m.ID] = m
	}
	var out []Model
	inList := map[string]bool{}
	for _, id := range listed {
		if inList[id] {
			continue
		}
		inList[id] = true
		m := Model{ID: id, Listed: true}
		if o, ok := prev[id]; ok {
			m.Disabled, m.Manual = o.Disabled, o.Manual
		}
		out = append(out, m)
	}
	for _, m := range models {
		if m.Manual && !inList[m.ID] {
			out = append(out, Model{ID: m.ID, Manual: true, Disabled: m.Disabled})
		}
	}
	if out == nil {
		out = []Model{}
	}
	return out
}

// Run 在后台定期刷新模型列表，直到 ctx 结束：每个 provider 距上次刷新超过 6 小时就刷新一次。
func (s *Store) Run(ctx context.Context) {
	for {
		s.mu.RLock()
		var due []string
		for _, p := range s.providers {
			if p.Enabled && time.Since(p.ModelsRefreshedAt) >= refreshEvery {
				due = append(due, p.UID)
			}
		}
		s.mu.RUnlock()
		for _, uid := range due {
			if ctx.Err() != nil {
				return
			}
			rctx, cancel := context.WithTimeout(ctx, refreshTimeout)
			s.refresh(rctx, uid)
			cancel()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(refreshCheck):
		}
	}
}

// Test 测试连接（docs/m1/01-plan.md §6.4）：对每个启用的 key（或指定的 key）优先请求 /models，
// 厂商没有模型列表时发一条最短的对话。
func (s *Store) Test(ctx context.Context, id, keyID string) (api.ProviderTestResult, error) {
	p, ok := s.Get(id)
	if !ok {
		return api.ProviderTestResult{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	var keys []Key
	for _, k := range p.Keys {
		if (keyID == "" && k.Enabled) || k.ID == keyID {
			keys = append(keys, k)
		}
	}
	if keyID != "" && len(keys) == 0 {
		return api.ProviderTestResult{}, invalid("key %q doesn't exist", keyID)
	}
	out := api.ProviderTestResult{Results: []api.KeyTestResult{}}
	if len(keys) == 0 {
		if !p.noKey() {
			return out, invalid("the provider has no enabled key to test")
		}
		keys = []Key{{}} // 本地模型：不带 key
	}
	for _, k := range keys {
		r := testKey(ctx, p, k)
		r.KeyID, r.KeyName = k.ID, k.Name
		out.Results = append(out.Results, r)
	}
	return out, nil
}

// IsNotFound 等辅助函数给管理 API 映射错误码用。
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }
