// Package account 是插件宿主（docs/m1/01-plan.md §9.2）：把编进来的插件绑定到模块（D24），
// 管确认和启用（D26），保管订阅账号的凭证（accounts.json，加密），走新授权（paste / device，D35），
// 串行刷新，把插件账号作为候选交给 gateway，并隔离插件的 panic。
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/outbound"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

// 文件名（数据目录下）。
const (
	PluginsFile  = "plugins.json"
	AccountsFile = "accounts.json"
	PluginsDir   = "plugins"
)

// 确认方式。
const (
	ByDesktop = "desktop" // 管理 API（桌面端）
	ByCLI     = "cli"     // birdied plugins confirm
	ByEnv     = "env"     // BIRDIE_TRUSTED_PLUGINS，只在内存里
)

// Module 是 BuildInfo 里的一个模块。
type Module struct {
	Path, Version, Sum string
}

// Error 是给管理 API 的错误：HTTP 状态码和稳定的错误码。
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errf(status int, code, format string, a ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, a...)}
}

// Options 是 New 的参数。
type Options struct {
	DataDir string
	Sealer  *store.Sealer
	Log     *slog.Logger
	// Registrations 默认是 plugin.Registrations()
	Registrations []plugin.Registration
	// Modules 默认取自本二进制的 BuildInfo（main module 和全部依赖）
	Modules []Module
	Trusted []config.TrustedPlugin
	// ProviderExists 报告 id 是否是已有 provider 的 id（id 冲突时 provider 优先），可以为 nil
	ProviderExists func(id string) bool
	// Publish 发 SSE 事件，可以为 nil
	Publish func(typ string, data any)
	// HTTPClient 是 Host.HTTPClient() 的来源，默认 outbound.Client("")（遵循代理环境变量）
	HTTPClient func() *http.Client
	// Now 是时钟（测试用）
	Now func() time.Time
}

type entry struct {
	id      string
	module  Module
	factory plugin.Factory

	confirmed   bool
	confirmedBy string
	confirmedAt time.Time
	prevVersion string

	p       plugin.Plugin // 确认后 Factory 成功才有
	info    plugin.Info
	loadErr string
	host    *host
}

type confirmRecord struct {
	Module  string    `json:"module"`
	Version string    `json:"version"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
}

type pluginsFile struct {
	Version   int                      `json:"version"`
	Disabled  []string                 `json:"disabled"`
	Confirmed map[string]confirmRecord `json:"confirmed"`
}

// Manager 是插件宿主。并发安全；调用插件时不持有锁。
type Manager struct {
	o   Options
	log *slog.Logger

	mu       sync.Mutex
	entries  map[string]*entry
	order    []string
	state    pluginsFile
	accounts []*Account
	pending  map[string]*pendingAuth
	flights  map[string]*flight

	bg     sync.WaitGroup // 后台任务：模型列表、设备码等待、刷新
	closed bool
}

// goBG 在后台运行 f；Close 等它结束。Close 之后不再启动。
func (m *Manager) goBG(f func()) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.bg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.bg.Done()
		f()
	}()
}

// Close 取消设备码的等待，等后台任务（包括进行中的刷新）结束；Daemon 退出时调用。
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	for _, pa := range m.pending {
		if pa.cancel != nil {
			pa.cancel()
		}
	}
	m.mu.Unlock()
	m.bg.Wait()
}

// New 绑定插件到模块、读 plugins.json 和 accounts.json，加载已确认的插件。注册有问题（id 不合法、
// 两个模块注册了同一个 id、找不到调用者所在的模块）或文件读不出时返回错误，Daemon 拒绝启动。
func New(o Options) (*Manager, error) {
	if o.Registrations == nil {
		o.Registrations = plugin.Registrations()
	}
	if o.Modules == nil {
		o.Modules = buildModules()
	}
	if o.Publish == nil {
		o.Publish = func(string, any) {}
	}
	if o.ProviderExists == nil {
		o.ProviderExists = func(string) bool { return false }
	}
	if o.HTTPClient == nil {
		o.HTTPClient = func() *http.Client { c, _ := outbound.Client(""); return c }
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	m := &Manager{o: o, log: o.Log, entries: map[string]*entry{}, pending: map[string]*pendingAuth{}, flights: map[string]*flight{}}
	if err := m.bind(); err != nil {
		return nil, err
	}
	if _, err := store.ReadJSON(m.path(PluginsFile), &m.state); err != nil {
		return nil, fmt.Errorf("plugins: %w", err)
	}
	if m.state.Confirmed == nil {
		m.state.Confirmed = map[string]confirmRecord{}
	}
	if err := m.loadAccounts(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	changed := false
	for _, id := range m.order {
		e := m.entries[id]
		if m.decideConfirmed(e) {
			changed = true
		}
	}
	if changed {
		if err := m.saveState(); err != nil {
			m.mu.Unlock()
			return nil, err
		}
	}
	m.mu.Unlock()
	for _, id := range m.order {
		if m.entries[id].confirmed {
			m.load(id)
		}
	}
	return m, nil
}

func (m *Manager) path(name ...string) string {
	return filepath.Join(append([]string{m.o.DataDir}, name...)...)
}

// buildModules 读本二进制的 BuildInfo。replace 到本地目录的模块版本是 (devel)。
func buildModules() []Module {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	out := []Module{{Path: bi.Main.Path, Version: bi.Main.Version, Sum: bi.Main.Sum}}
	for _, d := range bi.Deps {
		mod := Module{Path: d.Path, Version: d.Version, Sum: d.Sum}
		if d.Replace != nil {
			mod.Version, mod.Sum = d.Replace.Version, d.Replace.Sum
			if mod.Version == "" {
				mod.Version = "(devel)"
			}
		}
		out = append(out, mod)
	}
	return out
}

// moduleOf 按最长前缀把包路径对应到模块。
func moduleOf(pkg string, mods []Module) (Module, bool) {
	var best Module
	found := false
	for _, mod := range mods {
		if mod.Path == "" || !(pkg == mod.Path || strings.HasPrefix(pkg, mod.Path+"/")) {
			continue
		}
		if !found || len(mod.Path) > len(best.Path) {
			best, found = mod, true
		}
	}
	return best, found
}

// bind 把注册绑定到模块（D24）。
func (m *Manager) bind() error {
	var errs []error
	for _, r := range m.o.Registrations {
		if r.Err != nil {
			errs = append(errs, fmt.Errorf("plugin registered in %s: %w", r.Package, r.Err))
			continue
		}
		mod, ok := moduleOf(r.Package, m.o.Modules)
		if !ok {
			errs = append(errs, fmt.Errorf("plugin %q: package %s is in no module of this binary's build info", r.ID, r.Package))
			continue
		}
		if prev, dup := m.entries[r.ID]; dup {
			if prev.module.Path == mod.Path {
				errs = append(errs, fmt.Errorf("plugin %q is registered twice by module %s", r.ID, mod.Path))
			} else {
				errs = append(errs, fmt.Errorf("plugin id %q is registered by two modules: %s and %s; build birdied with only one of them", r.ID, prev.module.Path, mod.Path))
			}
			continue
		}
		m.entries[r.ID] = &entry{id: r.ID, module: mod, factory: r.Factory}
		m.order = append(m.order, r.ID)
	}
	sort.Strings(m.order)
	return errors.Join(errs...)
}

// decideConfirmed 定插件是否已确认（D26）；调用方持有锁。返回 plugins.json 是否要改写。
func (m *Manager) decideConfirmed(e *entry) bool {
	if rec, ok := m.state.Confirmed[e.id]; ok {
		if rec.Module == e.module.Path {
			e.confirmed, e.confirmedBy, e.confirmedAt = true, rec.By, rec.At
			if rec.Version != e.module.Version {
				// 同一模块换了版本：继续服务，只提示（init() 已经执行，重新确认挡不住什么）
				e.prevVersion = rec.Version
				m.log.Warn("plugin version changed; still serving", "plugin", e.id, "module", e.module.Path, "from", rec.Version, "to", e.module.Version)
				rec.Version = e.module.Version
				m.state.Confirmed[e.id] = rec
				return true
			}
			return false
		}
		m.log.Warn("plugin id is now provided by another module; it waits for confirmation", "plugin", e.id, "confirmed", rec.Module, "running", e.module.Path)
	}
	for _, t := range m.o.Trusted {
		if t.Module == e.module.Path && (t.Version == "*" || t.Version == e.module.Version) {
			e.confirmed, e.confirmedBy = true, ByEnv
			return false
		}
	}
	return false
}

func (m *Manager) saveState() error {
	slices.Sort(m.state.Disabled)
	m.state.Version = store.FormatVersion
	if m.state.Disabled == nil {
		m.state.Disabled = []string{}
	}
	return store.WriteJSON(m.path(PluginsFile), m.state, 0o600, atomicfile.Generational)
}

// load 调用已确认插件的 Factory，读 Info。Factory 出错或 panic 时插件的状态是 error。
func (m *Manager) load(id string) {
	m.mu.Lock()
	e := m.entries[id]
	if e.p != nil {
		m.mu.Unlock()
		return
	}
	h := &host{m: m, id: id, dir: m.path(PluginsDir, id), log: newRedactingLogger(m.log, id)}
	m.mu.Unlock()

	var (
		p    plugin.Plugin
		info plugin.Info
	)
	err := os.MkdirAll(h.dir, 0o700)
	if err == nil {
		err = m.guard(id, "", "Factory", func() error {
			var ferr error
			p, ferr = e.factory(h)
			if ferr == nil && p == nil {
				ferr = errors.New("factory returned no plugin")
			}
			return ferr
		})
	}
	if err == nil {
		err = m.guard(id, "", "Info", func() error { info = p.Info(); return validateInfo(info) })
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		e.loadErr = err.Error()
		m.log.Error("plugin failed to load", "plugin", id, "module", e.module.Path, "err", err)
		return
	}
	e.p, e.info, e.host, e.loadErr = p, info, h, ""
}

func validateInfo(i plugin.Info) error {
	switch i.Protocol {
	case decl.ProtocolChat, decl.ProtocolResponses, decl.ProtocolAnthropic, decl.ProtocolGemini:
	default:
		return fmt.Errorf("Info().Protocol %q is not chat, responses, anthropic or gemini", i.Protocol)
	}
	for _, a := range i.Auth {
		if a.ID == "" || (a.Kind != decl.AuthPaste && a.Kind != decl.AuthDevice) {
			return fmt.Errorf("auth method %q: kind %q is not paste or device", a.ID, a.Kind)
		}
	}
	if len(i.Icon) > 32<<10 {
		return errors.New("Info().Icon is larger than 32 KB")
	}
	return nil
}

// status 是插件现在的状态；调用方持有锁。
func (m *Manager) status(e *entry) string {
	switch {
	case m.o.ProviderExists(e.id):
		return api.PluginConflict
	case !e.confirmed:
		return api.PluginUnconfirmed
	case e.loadErr != "" || e.p == nil:
		return api.PluginError
	case slices.Contains(m.state.Disabled, e.id):
		return api.PluginDisabled
	}
	return api.PluginReady
}

// Registered 报告 id 是不是编进来的插件（provider 不能新建或改名成它）。
func (m *Manager) Registered(id string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.entries[id]
	return ok
}

// Status 返回插件 id 的状态；不是插件时 ok 为 false。
func (m *Manager) Status(id string) (string, bool) {
	if m == nil {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return "", false
	}
	return m.status(e), true
}

// Builds 是 GET /info 的 plugins：注册了插件的模块，取自 BuildInfo。
func (m *Manager) Builds() []api.PluginBuild {
	out := []api.PluginBuild{}
	if m == nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, id := range m.order {
		e := m.entries[id]
		if !seen[e.module.Path] {
			seen[e.module.Path] = true
			out = append(out, api.PluginBuild{Module: e.module.Path, Version: e.module.Version, Sum: e.module.Sum})
		}
	}
	return out
}

func (m *Manager) view(e *entry) api.Plugin {
	v := api.Plugin{ID: e.id, Module: e.module.Path, Version: e.module.Version, Sum: e.module.Sum, Status: m.status(e),
		Enabled: !slices.Contains(m.state.Disabled, e.id), Confirmed: e.confirmed, ConfirmedBy: e.confirmedBy,
		ConfirmedAt: e.confirmedAt, PreviousVersion: e.prevVersion, Error: e.loadErr}
	if v.Status == api.PluginConflict {
		v.Error = "a provider has the id " + e.id + "; rename the provider to serve this plugin"
	}
	for _, a := range m.accounts {
		if a.Plugin == e.id {
			v.Accounts++
		}
	}
	if e.p != nil {
		info := e.info
		v.Decl = &info
	}
	return v
}

// Plugins 列出编进来的插件。
func (m *Manager) Plugins() []api.Plugin {
	out := []api.Plugin{}
	if m == nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.order {
		out = append(out, m.view(m.entries[id]))
	}
	return out
}

// Plugin 返回一个插件。
func (m *Manager) Plugin(id string) (api.Plugin, error) {
	if m == nil {
		return api.Plugin{}, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.entries[id]
	if !ok {
		return api.Plugin{}, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	return m.view(e), nil
}

// Confirm 确认插件（D26）：module 和 version 必须和正在运行的一致，防止确认的和运行的不是同一个。
// 确认后立即调用 Factory。
func (m *Manager) Confirm(id string, c api.PluginConfirm, by string) (api.Plugin, error) {
	if m == nil {
		return api.Plugin{}, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return api.Plugin{}, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	if c.Module != e.module.Path || c.Version != e.module.Version {
		m.mu.Unlock()
		return api.Plugin{}, errf(409, api.CodeConfirmMismatch, "plugin %s is %s@%s in this birdied, not %s@%s", id, e.module.Path, e.module.Version, c.Module, c.Version)
	}
	now := m.o.Now().UTC().Truncate(time.Second)
	prev, had := m.state.Confirmed[id]
	m.state.Confirmed[id] = confirmRecord{Module: e.module.Path, Version: e.module.Version, By: by, At: now}
	if err := m.saveState(); err != nil {
		if had {
			m.state.Confirmed[id] = prev
		} else {
			delete(m.state.Confirmed, id)
		}
		m.mu.Unlock()
		return api.Plugin{}, err
	}
	wasConfirmed := e.confirmed
	e.confirmed, e.confirmedBy, e.confirmedAt = true, by, now
	m.mu.Unlock()
	if !wasConfirmed {
		m.log.Info("plugin confirmed", "plugin", id, "module", e.module.Path, "version", e.module.Version, "by", by)
	}
	m.load(id)
	m.changed("plugins")
	return m.Plugin(id)
}

// SetEnabled 打开或关掉插件。关掉后账号保留，模型不列出，请求返回 404。
func (m *Manager) SetEnabled(id string, enabled bool) (api.Plugin, error) {
	if m == nil {
		return api.Plugin{}, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	m.mu.Lock()
	if _, ok := m.entries[id]; !ok {
		m.mu.Unlock()
		return api.Plugin{}, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	old := slices.Clone(m.state.Disabled)
	m.state.Disabled = slices.DeleteFunc(m.state.Disabled, func(s string) bool { return s == id })
	if !enabled {
		m.state.Disabled = append(m.state.Disabled, id)
	}
	if err := m.saveState(); err != nil {
		m.state.Disabled = old
		m.mu.Unlock()
		return api.Plugin{}, err
	}
	m.mu.Unlock()
	m.changed("plugins")
	return m.Plugin(id)
}

func (m *Manager) changed(resource string) {
	m.o.Publish(api.EventConfigChanged, api.ConfigChanged{Resource: resource})
}

// LogStartup 在启动日志里逐个列出插件（D25）：模块、版本、校验和、状态。
func (m *Manager) LogStartup() {
	for _, p := range m.Plugins() {
		args := []any{"plugin", p.ID, "module", p.Module, "version", p.Version, "sum", p.Sum, "status", p.Status}
		if p.ConfirmedBy != "" {
			args = append(args, "confirmedBy", p.ConfirmedBy)
		}
		switch p.Status {
		case api.PluginUnconfirmed:
			m.log.Warn("plugin waits for confirmation: it gets no accounts and serves nothing until its owner confirms it (birdied plugins confirm "+p.Module+"@"+p.Version+")", args...)
		case api.PluginConflict:
			m.log.Warn("plugin id conflicts with a provider; the provider is served", append(args, "code", api.CodePluginIDConflict)...)
		default:
			m.log.Info("plugin built in", args...)
		}
	}
}

// guard 调用插件的一个入口，recover panic：记日志（带堆栈），有账号时把它标为 error。
func (m *Manager) guard(id, account, what string, f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			m.log.Error("plugin panicked", "plugin", id, "account", account, "call", what, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			msg := fmt.Sprintf("plugin %s panicked in %s: %v", id, what, r)
			if account != "" {
				m.markError(account, msg)
			}
			err = errf(502, api.CodePluginError, "%s", msg)
		}
	}()
	return f()
}

// Run 在后台维护账号：过了 RefreshAfter 的刷新凭证（refresh token 闲置太久会过期），模型列表每 6 小时
// 更新一次。ctx 结束时返回。
func (m *Manager) Run(ctx context.Context) {
	if m == nil {
		return
	}
	t := time.NewTicker(maintainEvery)
	defer t.Stop()
	for {
		m.maintain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
