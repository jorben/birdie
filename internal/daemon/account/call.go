package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

var (
	// refreshWait 是一次刷新的上限。刷新不随触发它的请求取消（docs/m1/01-plan.md §9.2）
	refreshWait = 30 * time.Second
	// modelsEvery 是模型列表的更新间隔；maintainEvery 是后台检查的间隔
	modelsEvery   = 6 * time.Hour
	maintainEvery = 10 * time.Minute
	modelsWait    = 30 * time.Second
)

type flight struct {
	done chan struct{}
	err  error
}

// snapshot 返回账号现在的凭证、凭证代数和插件；调用方不持有锁。
func (m *Manager) snapshot(pluginID, accountID string) (plugin.Plugin, plugin.Credential, int64, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := m.usable(pluginID)
	if err != nil {
		return nil, plugin.Credential{}, 0, "", err
	}
	i := m.findAccount(accountID)
	if i < 0 || m.accounts[i].Plugin != pluginID {
		return nil, plugin.Credential{}, 0, "", errf(404, api.CodeNotFound, "plugin %s has no account %s", pluginID, accountID)
	}
	a := m.accounts[i]
	if a.Status == api.AccountNeedsReauth {
		return nil, plugin.Credential{}, 0, "", errf(401, decl.ErrNeedsReauth, "account %s needs to be authorized again: %s", accountID, a.StatusMessage)
	}
	return e.p, credential(a), a.gen, e.info.Protocol, nil
}

// refresh 刷新账号的凭证。同一账号同一时间只有一次刷新（single-flight）；seen 是调用方看到的凭证
// 代数，已经被别的请求刷新过时直接返回。刷新在独立的 context 里进行（最多 refreshWait），调用方的
// ctx 结束时调用方返回，刷新照样完成并落盘：refresh token 每次轮换时，丢掉一次回复账号就掉线了。
func (m *Manager) refresh(ctx context.Context, pluginID, accountID string, seen int64) error {
	m.mu.Lock()
	i := m.findAccount(accountID)
	if i < 0 {
		m.mu.Unlock()
		return errf(404, api.CodeNotFound, "account not found: %s", accountID)
	}
	a := m.accounts[i]
	if a.gen != seen {
		m.mu.Unlock()
		return nil
	}
	f, ok := m.flights[accountID]
	if !ok {
		e, err := m.usable(pluginID)
		if err != nil {
			m.mu.Unlock()
			return err
		}
		f = &flight{done: make(chan struct{})}
		m.flights[accountID] = f
		tracked := !m.closed // Close 之后（退出途中）的刷新不再登记，避免和 Wait 交错
		if tracked {
			m.bg.Add(1)
		}
		go func() {
			if tracked {
				defer m.bg.Done()
			}
			m.runRefresh(context.WithoutCancel(ctx), f, pluginID, e.p, credential(a))
		}()
	}
	m.mu.Unlock()
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) runRefresh(base context.Context, f *flight, pluginID string, p plugin.Plugin, cred plugin.Credential) {
	ctx, cancel := context.WithTimeout(base, refreshWait)
	defer cancel()
	var fresh plugin.Credential
	err := m.guard(pluginID, cred.Account, "Refresh", func() error {
		var rerr error
		fresh, rerr = p.Refresh(ctx, cred)
		return rerr
	})
	m.mu.Lock()
	if err == nil {
		if i := m.findAccount(cred.Account); i >= 0 {
			old := m.accounts[i]
			a := old.clone()
			a.gen = old.gen + 1
			a.data, a.Sealed, a.RefreshAfter = fresh.Data, m.o.Sealer.Seal(fresh.Data), fresh.RefreshAfter
			if fresh.Display != "" {
				a.Display = fresh.Display
			}
			if a.Status == api.AccountError {
				a.Status, a.StatusMessage = api.AccountReady, ""
			}
			a.UpdatedAt = m.o.Now().UTC().Truncate(time.Second)
			if serr := m.replace(a); serr != nil {
				// 旧的 refresh token 可能已经作废：写盘失败也要在内存里用新凭证，不然账号立刻掉线
				m.log.Error("accounts.json not written after a refresh; the new credential lives in memory only until the next write", "account", a.ID, "err", serr)
				m.accounts[i] = a
			}
		}
	}
	delete(m.flights, cred.Account)
	m.mu.Unlock()
	if err != nil {
		if code := plugin.CodeOf(err); code == decl.ErrNeedsReauth {
			m.markStatus(cred.Account, api.AccountNeedsReauth, "the vendor turned the credential away: "+err.Error())
		} else {
			m.log.Warn("account refresh failed; the old credential is kept", "account", cred.Account, "plugin", pluginID, "err", err)
		}
	} else {
		m.log.Debug("account refreshed", "account", cred.Account, "plugin", pluginID)
	}
	f.err = err
	close(f.done)
}

// Do 用插件账号发一次请求（gateway 调用）。凭证过了 RefreshAfter 时先刷新；插件返回 ErrUnauthorized
// 或 401 时刷新一次再重试（这时还没向客户端写出任何东西）。插件的统一错误转成对应状态码的回复
// （needs_reauth → 401、quota_exhausted → 429、refused → 403），panic 转成 502，gateway 按普通的
// 上游失败处理（换候选、冷却）。回复体的读取同样 recover。
func (m *Manager) Do(ctx context.Context, pluginID, accountID string, req *plugin.Request) (*http.Response, error) {
	if m == nil {
		return nil, errors.New("no plugin host")
	}
	p, cred, gen, proto, err := m.snapshot(pluginID, accountID)
	if err != nil {
		var ae *Error
		errors.As(err, &ae)
		return synth(proto, ae.Status, ae.Code, ae.Message, 0), nil
	}
	if !cred.RefreshAfter.IsZero() && m.o.Now().After(cred.RefreshAfter) {
		if err := m.refresh(ctx, pluginID, accountID, gen); err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if p, cred, gen, proto, err = m.snapshot(pluginID, accountID); err != nil {
			var ae *Error
			errors.As(err, &ae)
			return synth(proto, ae.Status, ae.Code, ae.Message, 0), nil
		}
	}
	for attempt := 0; ; attempt++ {
		var resp *http.Response
		err := m.guard(pluginID, accountID, "Do", func() error {
			var derr error
			resp, derr = p.Do(ctx, cred, req)
			if derr == nil && resp == nil {
				derr = errors.New("Do returned neither a response nor an error")
			}
			return derr
		})
		unauthorized := errors.Is(err, plugin.ErrUnauthorized) || (err == nil && resp.StatusCode == http.StatusUnauthorized)
		if unauthorized && attempt == 0 {
			if resp != nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
				resp.Body.Close()
			}
			if rerr := m.refresh(ctx, pluginID, accountID, gen); rerr != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return synth(proto, 401, decl.ErrNeedsReauth, "account "+accountID+" couldn't be refreshed: "+rerr.Error(), 0), nil
			}
			if p, cred, gen, proto, err = m.snapshot(pluginID, accountID); err != nil {
				var ae *Error
				errors.As(err, &ae)
				return synth(proto, ae.Status, ae.Code, ae.Message, 0), nil
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			var ae *Error // panic
			if errors.As(err, &ae) {
				return synth(proto, ae.Status, ae.Code, ae.Message, 0), nil
			}
			var pe *plugin.Error
			errors.As(err, &pe)
			switch plugin.CodeOf(err) {
			case decl.ErrNeedsReauth:
				m.markStatus(accountID, api.AccountNeedsReauth, err.Error())
				return synth(proto, 401, decl.ErrNeedsReauth, err.Error(), 0), nil
			case decl.ErrQuotaExhausted:
				return synth(proto, 429, decl.ErrQuotaExhausted, err.Error(), pe.RetryAfter), nil
			case decl.ErrRefused:
				return synth(proto, 403, decl.ErrRefused, err.Error(), 0), nil
			}
			return nil, fmt.Errorf("plugin %s: %w", pluginID, err)
		}
		if resp.StatusCode < 400 {
			m.clearError(accountID)
		}
		resp.Body = &guardedBody{rc: resp.Body, m: m, plugin: pluginID, account: accountID}
		return resp, nil
	}
}

// clearError：插件成功回答后，之前的 error 状态恢复成 ready。
func (m *Manager) clearError(accountID string) {
	m.mu.Lock()
	i := m.findAccount(accountID)
	isErr := i >= 0 && m.accounts[i].Status == api.AccountError
	m.mu.Unlock()
	if isErr {
		m.markStatus(accountID, api.AccountReady, "")
	}
}

// guardedBody 读插件给的回复体时 recover：插件自己实现的 Body 也可能 panic。
type guardedBody struct {
	rc              io.ReadCloser
	m               *Manager
	plugin, account string
}

func (g *guardedBody) Read(p []byte) (n int, err error) {
	err = g.m.guard(g.plugin, g.account, "reading the reply", func() error {
		var rerr error
		n, rerr = g.rc.Read(p)
		return rerr
	})
	return n, err
}

func (g *guardedBody) Close() error {
	return g.m.guard(g.plugin, g.account, "closing the reply", func() error { return g.rc.Close() })
}

// synth 造一个协议 proto 形状的错误回复。
func synth(proto string, status int, code, msg string, retryAfter time.Duration) *http.Response {
	var body any
	switch proto {
	case decl.ProtocolAnthropic:
		body = map[string]any{"type": "error", "error": map[string]string{"type": code, "message": msg}}
	case decl.ProtocolGemini:
		body = map[string]any{"error": map[string]any{"code": status, "message": msg, "status": strings.ToUpper(code)}}
	default:
		body = map[string]any{"error": map[string]string{"message": msg, "type": code, "code": code}}
	}
	b, _ := json.Marshal(body)
	h := http.Header{"Content-Type": {"application/json"}}
	if retryAfter > 0 {
		h.Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds()+0.999)))
	}
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Header: h,
		Body: io.NopCloser(strings.NewReader(string(b))), ContentLength: int64(len(b)), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1}
}

// refreshModels 更新账号的模型列表；凭证失效时刷新一次再试。
func (m *Manager) refreshModels(ctx context.Context, accountID string) {
	m.mu.Lock()
	i := m.findAccount(accountID)
	if i < 0 {
		m.mu.Unlock()
		return
	}
	pluginID := m.accounts[i].Plugin
	m.mu.Unlock()
	var models []plugin.Model
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		var (
			p    plugin.Plugin
			cred plugin.Credential
			gen  int64
		)
		p, cred, gen, _, err = m.snapshot(pluginID, accountID)
		if err != nil {
			return
		}
		mctx, cancel := context.WithTimeout(ctx, modelsWait)
		err = m.guard(pluginID, accountID, "Models", func() error {
			var merr error
			models, merr = p.Models(mctx, cred)
			return merr
		})
		cancel()
		if !errors.Is(err, plugin.ErrUnauthorized) || attempt > 0 {
			break
		}
		if rerr := m.refresh(ctx, pluginID, accountID, gen); rerr != nil {
			err = rerr
			break
		}
	}
	m.mu.Lock()
	if i = m.findAccount(accountID); i >= 0 {
		old := m.accounts[i]
		a := old.clone()
		a.data, a.gen = old.data, old.gen
		a.ModelsRefreshedAt = m.o.Now().UTC().Truncate(time.Second)
		if err != nil {
			a.ModelsError = err.Error()
		} else {
			a.ModelsError = ""
			a.Models = []string{}
			for _, md := range models {
				if md.ID != "" && !slices.Contains(a.Models, md.ID) {
					a.Models = append(a.Models, md.ID)
				}
			}
		}
		if serr := m.replace(a); serr != nil {
			m.log.Error("accounts.json not written after a model refresh", "err", serr)
		}
	}
	m.mu.Unlock()
	if err != nil {
		m.log.Warn("account model list not refreshed", "account", accountID, "plugin", pluginID, "err", err)
	}
	m.changed("accounts")
}

// maintain 是 Run 的一轮。
func (m *Manager) maintain(ctx context.Context) {
	type job struct {
		plugin, account string
		gen             int64
		refresh, models bool
	}
	now := m.o.Now()
	var jobs []job
	m.mu.Lock()
	for _, a := range m.accounts {
		if a.Status == api.AccountNeedsReauth {
			continue
		}
		if e, ok := m.entries[a.Plugin]; !ok || m.status(e) != api.PluginReady {
			continue
		}
		j := job{plugin: a.Plugin, account: a.ID, gen: a.gen,
			refresh: !a.RefreshAfter.IsZero() && now.After(a.RefreshAfter), models: now.Sub(a.ModelsRefreshedAt) >= modelsEvery}
		if j.refresh || j.models {
			jobs = append(jobs, j)
		}
	}
	m.mu.Unlock()
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		if j.refresh {
			_ = m.refresh(ctx, j.plugin, j.account, j.gen)
		}
		if j.models {
			m.refreshModels(ctx, j.account)
		}
	}
}

// Providers 把可用的插件表示成 provider 交给 gateway：每个账号是一个候选（key），模型是各账号模型的
// 并集，端点只有插件声明的那种协议（地址不会被访问，gateway 改由 Do 发请求）。需要重新授权的账号
// 不是候选。
func (m *Manager) Providers() []*provider.Provider {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*provider.Provider
	for _, id := range m.order {
		e := m.entries[id]
		if m.status(e) != api.PluginReady {
			continue
		}
		p := &provider.Provider{ID: id, Name: e.info.Name, Plugin: id, Enabled: true, Routing: "order", PriceRate: 1,
			Keys: []provider.Key{}, Models: []provider.Model{}}
		base := "plugin://" + id
		switch e.info.Protocol {
		case decl.ProtocolChat:
			p.Endpoints.Chat = base
		case decl.ProtocolResponses:
			p.Endpoints.Responses = base
		case decl.ProtocolAnthropic:
			p.Endpoints.Anthropic = base
		case decl.ProtocolGemini:
			p.Endpoints.Gemini = base
		}
		seen := map[string]bool{}
		for _, a := range m.accounts {
			if a.Plugin != id {
				continue
			}
			p.Keys = append(p.Keys, provider.Key{ID: a.ID, Name: a.Display, Enabled: a.Status != api.AccountNeedsReauth})
			for _, md := range a.Models {
				if !seen[md] {
					seen[md] = true
					p.Models = append(p.Models, provider.Model{ID: md, Listed: true})
				}
			}
		}
		out = append(out, p)
	}
	return out
}
