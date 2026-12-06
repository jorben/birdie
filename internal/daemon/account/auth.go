package account

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

// 授权的时限。
var (
	authTTL       = 15 * time.Minute // 插件没给 ExpiresAt 时
	authorizeWait = 30 * time.Second // Authorize 本身
	finishWait    = time.Minute      // paste 方式的 Finish（换 token）
)

type pendingAuth struct {
	id, plugin, pluginAuthID, mode, account string
	expires                                 time.Time
	cancel                                  context.CancelFunc // device 方式的后台等待
	busy                                    bool               // paste 的 Finish 正在进行
}

// usable 检查插件能不能用来授权或请求；调用方持有锁。
func (m *Manager) usable(id string) (*entry, error) {
	e, ok := m.entries[id]
	if !ok {
		return nil, errf(404, api.CodeNotFound, "plugin not found: %s", id)
	}
	switch m.status(e) {
	case api.PluginUnconfirmed:
		return nil, errf(403, api.CodePluginUnconfirmed, "plugin %s (%s@%s) hasn't been confirmed by the owner", id, e.module.Path, e.module.Version)
	case api.PluginDisabled:
		return nil, errf(404, api.CodePluginDisabled, "plugin %s is turned off", id)
	case api.PluginConflict:
		return nil, errf(409, api.CodePluginIDConflict, "a provider has the id %s; rename it to use this plugin", id)
	case api.PluginError:
		return nil, errf(503, api.CodePluginError, "plugin %s failed to load: %s", id, e.loadErr)
	}
	return e, nil
}

// pluginErr 把插件返回的错误转成管理 API 的错误：统一错误码原样带出。
func pluginErr(id string, err error) error {
	var ae *Error
	if errors.As(err, &ae) {
		return ae
	}
	switch code := plugin.CodeOf(err); code {
	case decl.ErrStateMismatch, decl.ErrInvalidInput, decl.ErrAuthExpired:
		return errf(400, code, "%v", err)
	case "":
		return errf(502, api.CodePluginError, "plugin %s: %v", id, err)
	default:
		return errf(502, code, "plugin %s: %v", id, err)
	}
}

// Authorize 开始一次新授权（docs/architecture.md §5.2）。account 是要重新授权的账号，可以为空。
// 插件给的地址不是 https:// 时按插件错误处理，不交给客户端（D35）。device 方式在后台等待完成，
// 结果经 SSE account.changed 推送。
func (m *Manager) Authorize(ctx context.Context, req api.AuthorizeRequest) (api.AuthStart, error) {
	if m == nil {
		return api.AuthStart{}, errf(404, api.CodeNotFound, "plugin not found: %s", req.Plugin)
	}
	m.mu.Lock()
	e, err := m.usable(req.Plugin)
	if err != nil {
		m.mu.Unlock()
		return api.AuthStart{}, err
	}
	kind := ""
	for _, a := range e.info.Auth {
		if a.ID == req.Method {
			kind = a.Kind
		}
	}
	if kind == "" {
		m.mu.Unlock()
		return api.AuthStart{}, errf(400, api.CodeInvalidArgument, "plugin %s has no sign-in method %q", req.Plugin, req.Method)
	}
	if req.Account != "" {
		if i := m.findAccount(req.Account); i < 0 || m.accounts[i].Plugin != req.Plugin {
			m.mu.Unlock()
			return api.AuthStart{}, errf(404, api.CodeNotFound, "plugin %s has no account %s", req.Plugin, req.Account)
		}
	}
	p := e.p
	m.mu.Unlock()

	actx, cancel := context.WithTimeout(ctx, authorizeWait)
	defer cancel()
	var start plugin.AuthStart
	if err := m.guard(req.Plugin, "", "Authorize", func() error {
		var aerr error
		start, aerr = p.Authorize(actx, req.Method)
		return aerr
	}); err != nil {
		return api.AuthStart{}, pluginErr(req.Plugin, err)
	}
	if u, perr := url.Parse(start.URL); perr != nil || u.Scheme != "https" || u.Host == "" {
		m.log.Warn("plugin gave a sign-in address that isn't https://; refused", "plugin", req.Plugin, "scheme", schemeOf(start.URL))
		return api.AuthStart{}, errf(502, api.CodePluginError, "plugin %s gave a sign-in address that isn't https://; it's not passed on", req.Plugin)
	}
	if kind == decl.AuthDevice && start.UserCode == "" {
		return api.AuthStart{}, errf(502, api.CodePluginError, "plugin %s started a device sign-in without a user code", req.Plugin)
	}
	now := m.o.Now()
	expires := start.ExpiresAt
	if expires.IsZero() || expires.Before(now) {
		expires = now.Add(authTTL)
	}
	pa := &pendingAuth{id: "au_" + store.RandomID(16), plugin: req.Plugin, pluginAuthID: start.AuthID, mode: kind, account: req.Account, expires: expires}
	m.mu.Lock()
	m.dropExpired(now)
	m.pending[pa.id] = pa
	var dctx context.Context
	if kind == decl.AuthDevice {
		dctx, pa.cancel = context.WithDeadline(context.Background(), expires)
	}
	m.mu.Unlock()
	if dctx != nil {
		m.goBG(func() { m.waitDevice(dctx, pa, p) })
	}
	m.log.Info("sign-in started", "plugin", req.Plugin, "method", req.Method, "mode", kind, "auth", pa.id, "reauth", req.Account)
	return api.AuthStart{AuthID: pa.id, URL: start.URL, Mode: kind, UserCode: start.UserCode, Instructions: start.Instructions, ExpiresAt: expires.UTC()}, nil
}

func schemeOf(u string) string {
	if s, _, ok := strings.Cut(u, ":"); ok && len(s) < 16 {
		return s
	}
	return ""
}

// dropExpired 去掉过期的 paste 授权；调用方持有锁。
func (m *Manager) dropExpired(now time.Time) {
	for id, pa := range m.pending {
		if pa.mode == decl.AuthPaste && !pa.busy && now.After(pa.expires) {
			delete(m.pending, id)
		}
	}
}

func (m *Manager) waitDevice(ctx context.Context, pa *pendingAuth, p plugin.Plugin) {
	defer pa.cancel()
	var cred plugin.Credential
	err := m.guard(pa.plugin, "", "Finish", func() error {
		var ferr error
		cred, ferr = p.Finish(ctx, pa.pluginAuthID, "")
		return ferr
	})
	m.mu.Lock()
	_, still := m.pending[pa.id]
	delete(m.pending, pa.id)
	m.mu.Unlock()
	if !still {
		return // 已取消
	}
	ev := api.AccountChanged{Plugin: pa.plugin, AuthID: pa.id}
	if err == nil {
		var res api.AuthResult
		res, err = m.complete(pa, cred)
		if err == nil {
			ev.Account, ev.Status, ev.Created = res.Account.ID, res.Account.Status, res.Created
		}
	} else if ctx.Err() != nil && plugin.CodeOf(err) == "" {
		err = errf(400, api.CodeAuthExpired, "the device sign-in expired before it was completed")
	}
	if err != nil {
		ae, _ := pluginErr(pa.plugin, err).(*Error)
		ev.Code, ev.Error = ae.Code, ae.Message
		m.log.Warn("device sign-in failed", "plugin", pa.plugin, "auth", pa.id, "code", ae.Code, "err", ae.Message)
	}
	m.o.Publish(api.EventAccountChanged, ev)
}

// Paste 完成 paste 方式的授权：input 原样交给插件的 Finish。粘贴的内容不对（state 不匹配、找不到
// 授权码）时授权保留，可以重新粘贴；其他失败时结束这次授权。Finish 不随这次请求取消：授权码已经交给
// 厂商时，中途放弃就拿不到 token 了。
func (m *Manager) Paste(ctx context.Context, authID, input string) (api.AuthResult, error) {
	if m == nil {
		return api.AuthResult{}, errf(404, api.CodeNotFound, "no sign-in %s", authID)
	}
	m.mu.Lock()
	pa, ok := m.pending[authID]
	switch {
	case !ok:
		m.mu.Unlock()
		return api.AuthResult{}, errf(404, api.CodeNotFound, "no sign-in %s (finished, cancelled or expired); start again", authID)
	case pa.mode != decl.AuthPaste:
		m.mu.Unlock()
		return api.AuthResult{}, errf(400, api.CodeInvalidArgument, "sign-in %s is a device sign-in; nothing is pasted", authID)
	case pa.busy:
		m.mu.Unlock()
		return api.AuthResult{}, errf(409, api.CodeInvalidArgument, "sign-in %s is being completed", authID)
	case m.o.Now().After(pa.expires):
		delete(m.pending, authID)
		m.mu.Unlock()
		return api.AuthResult{}, errf(400, api.CodeAuthExpired, "sign-in %s expired; start again", authID)
	}
	e, err := m.usable(pa.plugin)
	if err != nil {
		m.mu.Unlock()
		return api.AuthResult{}, err
	}
	pa.busy = true
	p := e.p
	m.mu.Unlock()

	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
	defer cancel()
	var cred plugin.Credential
	err = m.guard(pa.plugin, "", "Finish", func() error {
		var ferr error
		cred, ferr = p.Finish(fctx, pa.pluginAuthID, input)
		return ferr
	})
	m.mu.Lock()
	pa.busy = false
	retry := false
	if err != nil {
		switch plugin.CodeOf(err) {
		case decl.ErrStateMismatch, decl.ErrInvalidInput:
			retry = true
		}
	}
	if !retry {
		delete(m.pending, authID)
	}
	m.mu.Unlock()
	if err != nil {
		return api.AuthResult{}, pluginErr(pa.plugin, err)
	}
	return m.complete(pa, cred)
}

// CancelAuth 取消一次授权（device 方式的后台等待随之结束）。
func (m *Manager) CancelAuth(authID string) error {
	if m == nil {
		return errf(404, api.CodeNotFound, "no sign-in %s", authID)
	}
	m.mu.Lock()
	pa, ok := m.pending[authID]
	delete(m.pending, authID)
	m.mu.Unlock()
	if !ok {
		return errf(404, api.CodeNotFound, "no sign-in %s", authID)
	}
	if pa.cancel != nil {
		pa.cancel()
	}
	return nil
}

// complete 按（插件 id，Subject）保存授权得到的凭证：相同就更新原账号（设置保留），否则新建。
// 发起时带了 account 而 Subject 对不上时返回 account_mismatch，什么都不改（docs/m1/01-plan.md §8.2）。
func (m *Manager) complete(pa *pendingAuth, cred plugin.Credential) (api.AuthResult, error) {
	if cred.Subject == "" {
		return api.AuthResult{}, errf(502, api.CodePluginError, "plugin %s finished the sign-in without a Subject", pa.plugin)
	}
	m.mu.Lock()
	now := m.o.Now().UTC().Truncate(time.Second)
	i := slices.IndexFunc(m.accounts, func(a *Account) bool { return a.Plugin == pa.plugin && a.Subject == cred.Subject })
	if pa.account != "" && (i < 0 || m.accounts[i].ID != pa.account) {
		m.mu.Unlock()
		m.log.Warn("re-authorization signed in to another account; nothing changed", "plugin", pa.plugin, "account", pa.account)
		return api.AuthResult{}, errf(409, api.CodeAccountMismatch, "the browser signed in to another account than %s; sign in to the same account, or authorize without choosing an account to add a new one", pa.account)
	}
	var a *Account
	created := i < 0
	if created {
		a = &Account{ID: "ac_" + store.RandomID(12), Plugin: pa.plugin, Subject: cred.Subject, CreatedAt: now, Models: []string{}, Revision: 1}
	} else {
		old := m.accounts[i]
		a = old.clone()
		a.gen = old.gen
		a.Revision++
	}
	a.Display = cred.Display
	if a.Display == "" {
		a.Display = cred.Subject
	}
	a.data = cred.Data
	a.Sealed = m.o.Sealer.Seal(cred.Data)
	a.RefreshAfter = cred.RefreshAfter
	a.Status, a.StatusMessage = api.AccountReady, ""
	a.UpdatedAt = now
	a.gen++
	accounts := slices.Clone(m.accounts)
	if created {
		accounts = append(accounts, a)
	} else {
		accounts[i] = a
	}
	if err := m.save(accounts); err != nil {
		m.mu.Unlock()
		return api.AuthResult{}, err
	}
	view := m.accountView(a)
	m.mu.Unlock()
	m.log.Info("account authorized", "account", a.ID, "plugin", a.Plugin, "created", created)
	m.changed("accounts")
	if pa.mode == decl.AuthPaste {
		m.o.Publish(api.EventAccountChanged, api.AccountChanged{Account: a.ID, Plugin: a.Plugin, Status: a.Status, AuthID: pa.id, Created: created})
	}
	m.goBG(func() { m.refreshModels(context.Background(), a.ID) })
	return api.AuthResult{Account: view, Created: created}, nil
}
