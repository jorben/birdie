package account

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// tp 是可编程的测试插件。凭证的 Data 是 token；valid 是厂商现在认的 token。
type tp struct {
	mu        sync.Mutex
	authURL   string
	n         int
	valid     map[string]bool
	refreshes atomic.Int32
	// refreshGate 不为 nil 时 Refresh 等它关闭再回复
	refreshGate chan struct{}
	refreshFail error
	devices     chan string // device 方式：收到 subject 时完成
	host        plugin.Host
}

func newTP() *tp {
	return &tp{authURL: "https://vendor.example/authorize?state=S", valid: map[string]bool{}, devices: make(chan string, 1)}
}

func (p *tp) token() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	t := fmt.Sprintf("tok-%d", p.n)
	p.valid[t] = true
	return t
}

func (p *tp) expireAll() {
	p.mu.Lock()
	p.valid = map[string]bool{}
	p.mu.Unlock()
}

func (p *tp) Info() plugin.Info {
	return plugin.Info{Name: "Test", Protocol: decl.ProtocolChat,
		Auth: []decl.AuthMethod{{ID: "browser", Kind: decl.AuthPaste}, {ID: "device", Kind: decl.AuthDevice}},
		Settings: []decl.Setting{
			{Key: "region", Type: decl.SettingEnum, Options: []string{"us", "eu"}, Default: "us"},
			{Key: "note", Type: decl.SettingSecret},
		}}
}

func (p *tp) Authorize(ctx context.Context, method string) (plugin.AuthStart, error) {
	if method == "device" {
		return plugin.AuthStart{AuthID: "d1", URL: "https://vendor.example/device", UserCode: "UC-1"}, nil
	}
	return plugin.AuthStart{AuthID: "a1", URL: p.authURL}, nil
}

// Finish：paste 的输入是 subject:<s>（Display 是 <s>@example.com），bad 是 state 不匹配，empty 是空 Subject。
func (p *tp) Finish(ctx context.Context, authID, input string) (plugin.Credential, error) {
	var subject string
	switch {
	case authID == "d1":
		select {
		case subject = <-p.devices:
		case <-ctx.Done():
			return plugin.Credential{}, ctx.Err()
		}
	case input == "bad":
		return plugin.Credential{}, &plugin.Error{Code: decl.ErrStateMismatch, Message: "state differs"}
	case input == "empty":
		return plugin.Credential{Data: []byte(p.token())}, nil
	default:
		subject = strings.TrimPrefix(input, "subject:")
	}
	return plugin.Credential{Subject: subject, Display: subject + "@example.com", Data: []byte(p.token())}, nil
}

func (p *tp) Refresh(ctx context.Context, c plugin.Credential) (plugin.Credential, error) {
	if p.refreshGate != nil {
		// 像真实插件一样尊重 ctx：宿主若把调用方的 ctx 交给 Refresh，请求一取消刷新就丢了
		select {
		case <-p.refreshGate:
		case <-ctx.Done():
			return plugin.Credential{}, ctx.Err()
		}
	}
	if p.refreshFail != nil {
		return plugin.Credential{}, p.refreshFail
	}
	p.refreshes.Add(1)
	return plugin.Credential{Subject: c.Subject, Data: []byte(p.token())}, nil
}

func (p *tp) Models(ctx context.Context, c plugin.Credential) ([]plugin.Model, error) {
	return []plugin.Model{{ID: "m1"}, {ID: "m2"}}, nil
}

func (p *tp) Do(ctx context.Context, c plugin.Credential, r *plugin.Request) (*http.Response, error) {
	if string(r.Body) == "panic" {
		panic("boom")
	}
	if string(r.Body) == "quota" {
		return nil, plugin.QuotaExhausted("weekly limit", time.Hour)
	}
	p.mu.Lock()
	ok := p.valid[string(c.Data)]
	p.mu.Unlock()
	if !ok {
		return &http.Response{StatusCode: 401, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"expired"}`))}, nil
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"ok":"` + r.Model + `"}`))}, nil
}

const (
	mainMod   = "github.com/jorben/birdie"
	pluginMod = "github.com/example/birdie-plugin-test"
)

type events struct {
	mu   sync.Mutex
	list []any
}

func (e *events) publish(typ string, data any) {
	e.mu.Lock()
	e.list = append(e.list, data)
	e.mu.Unlock()
}

func (e *events) changes() []api.AccountChanged {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []api.AccountChanged
	for _, x := range e.list {
		if c, ok := x.(api.AccountChanged); ok {
			out = append(out, c)
		}
	}
	return out
}

type fixture struct {
	t         *testing.T
	dir       string
	p         *tp
	factories atomic.Int32
	version   string
	trusted   []config.TrustedPlugin
	providers map[string]bool
	ev        *events
	sealerKey byte
}

func newFixture(t *testing.T) *fixture {
	return &fixture{t: t, dir: t.TempDir(), p: newTP(), version: "v0.1.0", providers: map[string]bool{}, ev: &events{}, sealerKey: 1}
}

func (f *fixture) open() (*Manager, error) {
	sealer, _ := store.NewSealer(bytes.Repeat([]byte{f.sealerKey}, store.KeySize))
	return New(Options{
		DataDir: f.dir, Sealer: sealer, Log: slog.New(slog.DiscardHandler),
		Registrations: []plugin.Registration{{ID: "tp", Package: pluginMod + "/internal/impl", Factory: func(h plugin.Host) (plugin.Plugin, error) {
			f.factories.Add(1)
			f.p.host = h
			return f.p, nil
		}}},
		Modules:        []Module{{Path: mainMod, Version: "(devel)"}, {Path: pluginMod, Version: f.version, Sum: "h1:abc"}},
		Trusted:        f.trusted,
		ProviderExists: func(id string) bool { return f.providers[id] },
		Publish:        f.ev.publish,
	})
}

func (f *fixture) mustOpen() *Manager {
	f.t.Helper()
	m, err := f.open()
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(m.Close)
	return m
}

// confirmed 打开并确认插件。
func (f *fixture) confirmed() *Manager {
	f.t.Helper()
	m := f.mustOpen()
	if _, err := m.Confirm("tp", api.PluginConfirm{Module: pluginMod, Version: f.version}, ByDesktop); err != nil {
		f.t.Fatal(err)
	}
	return m
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func (f *fixture) authorize(m *Manager, account, input string) (api.AuthResult, error) {
	f.t.Helper()
	st, err := m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "browser", Account: account})
	if err != nil {
		f.t.Fatal(err)
	}
	return m.Paste(context.Background(), st.AuthID, input)
}

func TestBindModules(t *testing.T) {
	sealer, _ := store.NewSealer(bytes.Repeat([]byte{1}, store.KeySize))
	f := func(h plugin.Host) (plugin.Plugin, error) { return newTP(), nil }
	open := func(regs []plugin.Registration, mods []Module) error {
		_, err := New(Options{DataDir: t.TempDir(), Sealer: sealer, Log: slog.New(slog.DiscardHandler), Registrations: regs, Modules: mods})
		return err
	}
	mods := []Module{{Path: mainMod}, {Path: "github.com/a/one"}, {Path: "github.com/b/two"}}
	err := open([]plugin.Registration{{ID: "x", Package: "github.com/a/one", Factory: f}, {ID: "x", Package: "github.com/b/two/sub", Factory: f}}, mods)
	if err == nil || !strings.Contains(err.Error(), "github.com/a/one") || !strings.Contains(err.Error(), "github.com/b/two") {
		t.Fatalf("same id from two modules: %v", err)
	}
	if err := open([]plugin.Registration{{ID: "x", Package: "github.com/c/three", Factory: f}}, mods); err == nil {
		t.Fatal("package outside every module accepted")
	}
	if err := open([]plugin.Registration{{ID: "x", Package: "github.com/a/one", Err: errors.New("bad id")}}, mods); err == nil {
		t.Fatal("registration error ignored")
	}
	// 最长前缀：主仓库下面的插件模块归它自己，不归主仓库
	if mod, _ := moduleOf("github.com/jorben/birdie/test/fakeplugin", []Module{{Path: mainMod}, {Path: mainMod + "/test/fakeplugin"}}); mod.Path != mainMod+"/test/fakeplugin" {
		t.Fatalf("%+v", mod)
	}
}

// D26：未确认时不调用 Factory、不列声明、不能授权；确认要带正在运行的模块和版本；确认记在 plugins.json，
// 换版本照常服务并提示；BIRDIE_TRUSTED_PLUGINS 只在内存里；换了模块要重新确认。
func TestConfirmation(t *testing.T) {
	f := newFixture(t)
	m := f.mustOpen()
	if f.factories.Load() != 0 {
		t.Fatal("factory called for an unconfirmed plugin")
	}
	pl, _ := m.Plugin("tp")
	if pl.Status != api.PluginUnconfirmed || pl.Decl != nil || pl.Module != pluginMod || pl.Sum != "h1:abc" || !pl.Enabled {
		t.Fatalf("%+v", pl)
	}
	if _, err := m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "browser"}); code(err) != api.CodePluginUnconfirmed {
		t.Fatalf("authorize unconfirmed: %v", err)
	}
	if _, err := m.Confirm("tp", api.PluginConfirm{Module: pluginMod, Version: "v9"}, ByCLI); code(err) != api.CodeConfirmMismatch {
		t.Fatalf("wrong version: %v", err)
	}
	pl, err := m.Confirm("tp", api.PluginConfirm{Module: pluginMod, Version: "v0.1.0"}, ByCLI)
	if err != nil || pl.Status != api.PluginReady || pl.Decl == nil || pl.ConfirmedBy != ByCLI || f.factories.Load() != 1 {
		t.Fatalf("%+v %v", pl, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "plugins", "tp")); err != nil {
		t.Fatal("no data dir for the plugin")
	}

	// 换版本：仍然服务，记下上一个版本
	f.version = "v0.2.0"
	m = f.mustOpen()
	pl, _ = m.Plugin("tp")
	if pl.Status != api.PluginReady || pl.PreviousVersion != "v0.1.0" || pl.Version != "v0.2.0" {
		t.Fatalf("version change: %+v", pl)
	}
	// 关掉、打开
	if pl, _ = m.SetEnabled("tp", false); pl.Status != api.PluginDisabled {
		t.Fatalf("%+v", pl)
	}
	m = f.mustOpen()
	if pl, _ = m.Plugin("tp"); pl.Status != api.PluginDisabled || pl.PreviousVersion != "" {
		t.Fatalf("disabled not kept, or the version change noted twice: %+v", pl)
	}
	m.SetEnabled("tp", true)

	// BIRDIE_TRUSTED_PLUGINS：精确版本和 *；不写进 plugins.json
	g := newFixture(t)
	g.trusted = []config.TrustedPlugin{{Module: pluginMod, Version: "v0.1.0"}}
	if pl, _ := g.mustOpen().Plugin("tp"); pl.Status != api.PluginReady || pl.ConfirmedBy != ByEnv || g.factories.Load() != 1 {
		t.Fatalf("env exact: %+v", pl)
	}
	g.trusted = []config.TrustedPlugin{{Module: pluginMod, Version: "v0.0.9"}}
	if pl, _ := g.mustOpen().Plugin("tp"); pl.Status != api.PluginUnconfirmed {
		t.Fatalf("env other version: %+v", pl)
	}
	g.trusted = []config.TrustedPlugin{{Module: pluginMod, Version: "*"}}
	if pl, _ := g.mustOpen().Plugin("tp"); pl.Status != api.PluginReady {
		t.Fatalf("env any version: %+v", pl)
	}
	if b, _ := os.ReadFile(filepath.Join(g.dir, PluginsFile)); bytes.Contains(b, []byte(pluginMod)) {
		t.Fatalf("env confirmation written to plugins.json: %s", b)
	}
}

// 同一个 id 换成了别的模块（fork）：要重新确认。
func TestOtherModuleNeedsConfirmation(t *testing.T) {
	f := newFixture(t)
	f.confirmed()
	sealer, _ := store.NewSealer(bytes.Repeat([]byte{1}, store.KeySize))
	m, err := New(Options{DataDir: f.dir, Sealer: sealer, Log: slog.New(slog.DiscardHandler),
		Registrations: []plugin.Registration{{ID: "tp", Package: "github.com/fork/plugin", Factory: func(plugin.Host) (plugin.Plugin, error) { t.Fatal("fork factory called"); return nil, nil }}},
		Modules:       []Module{{Path: "github.com/fork/plugin", Version: "v0.1.0"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if pl, _ := m.Plugin("tp"); pl.Status != api.PluginUnconfirmed {
		t.Fatalf("%+v", pl)
	}
}

// paste 授权、重新授权（Subject 相同时更新原账号，对不上时 account_mismatch）。
func TestPasteAuthAndReauth(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	st, err := m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "browser"})
	if err != nil || st.Mode != decl.AuthPaste || !strings.HasPrefix(st.AuthID, "au_") || st.URL != f.p.authURL || st.ExpiresAt.IsZero() {
		t.Fatalf("%+v %v", st, err)
	}
	// 粘贴错了：state 不匹配，可以重新粘贴
	if _, err := m.Paste(context.Background(), st.AuthID, "bad"); code(err) != decl.ErrStateMismatch {
		t.Fatalf("bad paste: %v", err)
	}
	res, err := m.Paste(context.Background(), st.AuthID, "subject:u1")
	if err != nil || !res.Created || res.Account.Status != api.AccountReady || res.Account.Display != "u1@example.com" {
		t.Fatalf("%+v %v", res, err)
	}
	id := res.Account.ID
	if _, err := m.Paste(context.Background(), st.AuthID, "subject:u1"); code(err) != api.CodeNotFound {
		t.Fatalf("pasted twice: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, AccountsFile)); bytes.Contains(b, []byte("tok-")) || !bytes.Contains(b, []byte("enc:v1:")) {
		t.Fatalf("accounts.json holds the credential in plaintext: %s", b)
	}
	m.SetSettings(id, api.AccountSettings{Revision: 1, Settings: map[string]any{"region": "eu"}})

	// 重新授权时登录了别的账号：什么都不改
	if _, err := f.authorize(m, id, "subject:u2"); code(err) != api.CodeAccountMismatch {
		t.Fatalf("mismatch: %v", err)
	}
	if len(m.Accounts()) != 1 {
		t.Fatal("mismatch created an account")
	}
	// 同一个账号：更新凭证，设置保留
	m.markStatus(id, api.AccountNeedsReauth, "expired")
	res, err = f.authorize(m, id, "subject:u1")
	if err != nil || res.Created || res.Account.ID != id || res.Account.Status != api.AccountReady || res.Account.Settings["region"] != "eu" {
		t.Fatalf("reauth %+v %v", res, err)
	}
	// 不带 account、Subject 相同：也是更新，不新建
	if res, err = f.authorize(m, "", "subject:u1"); err != nil || res.Created || len(m.Accounts()) != 1 {
		t.Fatalf("same subject without account: %+v %v", res, err)
	}
	if res, err = f.authorize(m, "", "subject:u2"); err != nil || !res.Created || len(m.Accounts()) != 2 {
		t.Fatalf("second account: %+v %v", res, err)
	}
	if _, err := f.authorize(m, "", "empty"); code(err) != api.CodePluginError {
		t.Fatalf("empty subject: %v", err)
	}
	if _, err := m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "browser", Account: "ac_none"}); code(err) != api.CodeNotFound {
		t.Fatalf("unknown account: %v", err)
	}
}

// device 授权：后台等待，结果经 account.changed 推送；取消后后台等待结束。
func TestDeviceAuth(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	st, err := m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "device"})
	if err != nil || st.Mode != decl.AuthDevice || st.UserCode != "UC-1" {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := m.Paste(context.Background(), st.AuthID, "x"); code(err) != api.CodeInvalidArgument {
		t.Fatalf("paste into a device sign-in: %v", err)
	}
	f.p.devices <- "dev-user"
	ch := waitChange(t, f.ev, st.AuthID)
	if ch.Account == "" || ch.Status != api.AccountReady || !ch.Created || ch.Code != "" {
		t.Fatalf("%+v", ch)
	}
	st, _ = m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "device"})
	if err := m.CancelAuth(st.AuthID); err != nil {
		t.Fatal(err)
	}
	if err := m.CancelAuth(st.AuthID); code(err) != api.CodeNotFound {
		t.Fatalf("cancel twice: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	for _, c := range f.ev.changes() {
		if c.AuthID == st.AuthID {
			t.Fatalf("cancelled sign-in reported %+v", c)
		}
	}
}

func waitChange(t *testing.T, ev *events, authID string) api.AccountChanged {
	t.Helper()
	for i := 0; i < 200; i++ {
		for _, c := range ev.changes() {
			if c.AuthID == authID {
				return c
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no account.changed")
	return api.AccountChanged{}
}

// 插件给的授权地址不是 https:// 时不交给客户端（D35）。
func TestInsecureAuthURL(t *testing.T) {
	for _, u := range []string{"http://vendor.example/a", "javascript:alert(1)", "file:///etc/passwd", "https://", ""} {
		f := newFixture(t)
		f.p.authURL = u
		m := f.confirmed()
		st, err := m.Authorize(context.Background(), api.AuthorizeRequest{Plugin: "tp", Method: "browser"})
		if code(err) != api.CodePluginError || st.URL != "" {
			t.Errorf("%q: %+v %v", u, st, err)
		}
		if len(m.pending) != 0 {
			t.Errorf("%q: sign-in kept", u)
		}
	}
}

// 触发刷新的请求中途取消：刷新照样完成并落盘；同时触发的多个请求只刷新一次。
func TestRefreshSurvivesCancel(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	res, _ := f.authorize(m, "", "subject:u1")
	id := res.Account.ID
	m.mu.Lock()
	m.accounts[m.findAccount(id)].RefreshAfter = time.Now().Add(-time.Minute)
	m.mu.Unlock()
	f.p.refreshGate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 6)
	go func() {
		_, err := m.Do(ctx, "tp", id, &plugin.Request{Model: "m1"})
		done <- err
	}()
	// 刷新由这个会被取消的请求发起
	for i := 0; ; i++ {
		m.mu.Lock()
		_, flying := m.flights[id]
		m.mu.Unlock()
		if flying {
			break
		}
		if i > 500 {
			t.Fatal("no refresh started")
		}
		time.Sleep(2 * time.Millisecond)
	}
	for i := 0; i < 5; i++ {
		go func() {
			resp, err := m.Do(context.Background(), "tp", id, &plugin.Request{Model: "m1"})
			if err == nil && resp.StatusCode != 200 {
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
			done <- err
		}()
	}
	time.Sleep(50 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
	close(f.p.refreshGate) // 厂商这时才回复
	for i := 0; i < 5; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n := f.p.refreshes.Load(); n != 1 {
		t.Fatalf("%d refreshes, want 1 (single-flight)", n)
	}
	// 落盘：重新打开后用的是刷新后的凭证（旧的已经作废）
	f.p.refreshGate = nil
	f.p.mu.Lock()
	delete(f.p.valid, "tok-1")
	f.p.mu.Unlock()
	m2 := f.mustOpen()
	resp, err := m2.Do(context.Background(), "tp", id, &plugin.Request{Model: "m1"})
	if err != nil || resp.StatusCode != 200 || f.p.refreshes.Load() != 1 {
		t.Fatalf("after reopen: %v %v (%d refreshes)", resp, err, f.p.refreshes.Load())
	}
}

// Do 得到 401：刷新一次再重试；刷新被拒绝时账号变成 needs-reauth，不再是候选。
func TestUnauthorizedRefreshAndRetry(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	res, _ := f.authorize(m, "", "subject:u1")
	id := res.Account.ID
	f.p.expireAll()
	resp, err := m.Do(context.Background(), "tp", id, &plugin.Request{Model: "m1"})
	if err != nil || resp.StatusCode != 200 || f.p.refreshes.Load() != 1 {
		t.Fatalf("%v %v", resp, err)
	}
	f.p.expireAll()
	f.p.refreshFail = plugin.NeedsReauth("refresh token revoked")
	resp, _ = m.Do(context.Background(), "tp", id, &plugin.Request{Model: "m1"})
	if resp.StatusCode != 401 {
		t.Fatalf("%d", resp.StatusCode)
	}
	if a, _ := m.Account(id); a.Status != api.AccountNeedsReauth {
		t.Fatalf("%+v", a)
	}
	if ps := m.Providers(); len(ps) != 1 || ps[0].Keys[0].Usable() {
		t.Fatalf("needs-reauth account still a candidate: %+v", ps)
	}
	// 统一错误：额度用完 → 429 带 Retry-After
	f.p.refreshFail = nil
	f.authorize(m, id, "subject:u1")
	resp, _ = m.Do(context.Background(), "tp", id, &plugin.Request{Body: []byte("quota")})
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "3600" {
		t.Fatalf("quota: %d %v", resp.StatusCode, resp.Header)
	}
}

// panic 隔离：Do 里 panic 得到 502，账号标为 error，下一次成功后恢复；Factory panic 时插件是 error。
func TestPanicIsolation(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	res, _ := f.authorize(m, "", "subject:u1")
	id := res.Account.ID
	resp, err := m.Do(context.Background(), "tp", id, &plugin.Request{Body: []byte("panic")})
	if err != nil || resp.StatusCode != 502 {
		t.Fatalf("%v %v", resp, err)
	}
	b, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(b, []byte("panicked")) {
		t.Fatalf("%s", b)
	}
	if a, _ := m.Account(id); a.Status != api.AccountError || !strings.Contains(a.StatusMessage, "boom") {
		t.Fatalf("%+v", a)
	}
	if resp, _ := m.Do(context.Background(), "tp", id, &plugin.Request{Model: "m1"}); resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	if a, _ := m.Account(id); a.Status != api.AccountReady {
		t.Fatalf("not recovered: %+v", a)
	}
	// 回复体的 Read panic
	resp, _ = m.Do(context.Background(), "tp", id, &plugin.Request{Model: "m1"})
	resp.Body.(*guardedBody).rc = panicBody{}
	if _, err := io.ReadAll(resp.Body); code(err) != api.CodePluginError {
		t.Fatalf("body panic: %v", err)
	}

	g := newFixture(t)
	sealer, _ := store.NewSealer(bytes.Repeat([]byte{1}, store.KeySize))
	m2, err := New(Options{DataDir: g.dir, Sealer: sealer, Log: slog.New(slog.DiscardHandler),
		Registrations: []plugin.Registration{{ID: "bad", Package: pluginMod, Factory: func(plugin.Host) (plugin.Plugin, error) { panic("factory boom") }}},
		Modules:       []Module{{Path: pluginMod, Version: "v1"}}, Trusted: []config.TrustedPlugin{{Module: pluginMod, Version: "*"}}})
	if err != nil {
		t.Fatal(err)
	}
	if pl, _ := m2.Plugin("bad"); pl.Status != api.PluginError || !strings.Contains(pl.Error, "factory boom") {
		t.Fatalf("%+v", pl)
	}
}

type panicBody struct{}

func (panicBody) Read([]byte) (int, error) { panic("read boom") }
func (panicBody) Close() error             { return nil }

// 设置：按 schema 校验；密文加密存储、不回显，不出现时保留，null 时清除；Host.Settings 解开并补默认值。
func TestSettings(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	res, _ := f.authorize(m, "", "subject:u1")
	id := res.Account.ID
	a, err := m.SetSettings(id, api.AccountSettings{Revision: 1, Settings: map[string]any{"region": "eu", "note": "top-secret-note"}})
	if err != nil || a.Settings["region"] != "eu" || a.Settings["note"] != nil || len(a.SecretsSet) != 1 {
		t.Fatalf("%+v %v", a, err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.dir, AccountsFile)); bytes.Contains(b, []byte("top-secret-note")) {
		t.Fatal("secret setting in plaintext")
	}
	if s := f.p.host.Settings(id); s.String("note") != "top-secret-note" || s.String("region") != "eu" {
		t.Fatalf("%v", s)
	}
	// note 不出现：保留；region 不出现：回到默认值
	a, _ = m.SetSettings(id, api.AccountSettings{Revision: a.Revision, Settings: map[string]any{}})
	if s := f.p.host.Settings(id); s.String("note") != "top-secret-note" || s.String("region") != "us" || len(a.SecretsSet) != 1 {
		t.Fatalf("%v %+v", s, a)
	}
	a, _ = m.SetSettings(id, api.AccountSettings{Revision: a.Revision, Settings: map[string]any{"note": nil}})
	if len(a.SecretsSet) != 0 {
		t.Fatalf("null didn't clear: %+v", a)
	}
	for _, bad := range []map[string]any{{"region": "mars"}, {"nope": 1}, {"note": 5}} {
		if _, err := m.SetSettings(id, api.AccountSettings{Revision: a.Revision, Settings: bad}); code(err) != api.CodeInvalidArgument {
			t.Errorf("%v: %v", bad, err)
		}
	}
	if _, err := m.SetSettings(id, api.AccountSettings{Revision: a.Revision - 1}); code(err) != api.CodeRevisionConflict {
		t.Fatalf("stale revision: %v", err)
	}
	// 别的插件的账号读不到
	if s := f.p.host.Settings("ac_other"); len(s) != 0 {
		t.Fatal(s)
	}
}

// 给 gateway 的表示：账号是候选、模型是并集；id 和 provider 冲突或关掉时不出现。
func TestProvidersAndConflict(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	res, _ := f.authorize(m, "", "subject:u1")
	waitModels(t, m, res.Account.ID)
	ps := m.Providers()
	if len(ps) != 1 || ps[0].Plugin != "tp" || ps[0].Endpoints.Chat == "" || len(ps[0].Keys) != 1 || !ps[0].Keys[0].Usable() ||
		strings.Join(ps[0].EnabledModels(), ",") != "m1,m2" {
		t.Fatalf("%+v", ps)
	}
	f.providers["tp"] = true
	if pl, _ := m.Plugin("tp"); pl.Status != api.PluginConflict || len(m.Providers()) != 0 {
		t.Fatalf("conflict: %+v", pl)
	}
	f.providers["tp"] = false // provider 改名后自动恢复
	m.SetEnabled("tp", false)
	if len(m.Providers()) != 0 {
		t.Fatal("disabled plugin listed")
	}
	if !m.Registered("tp") || m.Registered("other") {
		t.Fatal("Registered")
	}
}

func waitModels(t *testing.T, m *Manager, id string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if a, _ := m.Account(id); len(a.Models) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("models not fetched")
}

// secret.key 换了：照常启动，账号变成 needs-reauth，原密文保留。
func TestUndecryptableCredential(t *testing.T) {
	f := newFixture(t)
	m := f.confirmed()
	res, _ := f.authorize(m, "", "subject:u1")
	f.sealerKey = 2
	m2 := f.mustOpen()
	a, _ := m2.Account(res.Account.ID)
	if a.Status != api.AccountNeedsReauth {
		t.Fatalf("%+v", a)
	}
	b, _ := os.ReadFile(filepath.Join(f.dir, AccountsFile))
	if !bytes.Contains(b, []byte("enc:v1:")) {
		t.Fatal("ciphertext dropped")
	}
}

func TestRedactingLogger(t *testing.T) {
	var buf bytes.Buffer
	log := newRedactingLogger(slog.New(slog.NewTextHandler(&buf, nil)), "tp")
	log.Info("calling with Bearer abc.def.ghi", "access_token", "sk-123456789", "url", "https://x/?a=1", "err", errors.New("got sk-abcdefghijkl back"),
		slog.Group("req", "Authorization", "Bearer zzz"))
	out := buf.String()
	for _, leak := range []string{"abc.def.ghi", "sk-123456789", "sk-abcdefghijkl", "zzz"} {
		if strings.Contains(out, leak) {
			t.Errorf("%q leaked: %s", leak, out)
		}
	}
	if !strings.Contains(out, "plugin=tp") || !strings.Contains(out, "https://x/?a=1") {
		t.Fatalf("%s", out)
	}
}
