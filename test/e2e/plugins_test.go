package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
	"github.com/jorben/birdie/pkg/plugin/plugintest"
)

const fakeModule = "github.com/jorben/birdie/test/fakeplugin"

// chat 用 Chat 协议发一次请求，返回状态码和响应体。
func (d *daemon) chat(key, model, content string, stream bool) (int, string) {
	d.t.Helper()
	body, _ := json.Marshal(map[string]any{"model": model, "stream": stream, "messages": []any{map[string]string{"role": "user", "content": content}}})
	req, _ := http.NewRequest(http.MethodPost, "http://"+d.rt.Listen+"/v1/chat/completions", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func fakePlugin(t *testing.T, c *client.Client) api.Plugin {
	t.Helper()
	p, err := c.Plugin(context.Background(), "fake")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// W10：编进测试插件的 birdied（和 birdie-build 生成的 main 一样）。未确认时不调用 Factory、请求返回
// plugin_unconfirmed；birdied plugins confirm 确认；paste 授权得到账号，经插件回答请求（含协议转换）；
// panic 只影响那一次请求；重新授权登录了别的账号返回 account_mismatch；设备码授权在后台完成。
func TestPluginHost(t *testing.T) {
	vendor := plugintest.NewVendor(t)
	dir := shortDir(t)
	d := startWith(t, fakeBin, dir, []string{"FAKEPLUGIN_VENDOR=" + vendor.URL})
	c := d.addHeader("laptop")
	ctx := context.Background()

	info, err := c.Info(ctx)
	if err != nil || info.Build != api.BuildCustom || len(info.Plugins) != 1 || info.Plugins[0].Module != fakeModule {
		t.Fatalf("info %+v %v", info, err)
	}
	p := fakePlugin(t, c)
	if p.Status != api.PluginUnconfirmed || p.Decl != nil || p.Module != fakeModule || p.Version == "" {
		t.Fatalf("%+v", p)
	}
	marker := filepath.Join(dir, "plugins", "fake", "factory-called")
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("Factory called for an unconfirmed plugin")
	}
	if !strings.Contains(d.log.String(), "plugin waits for confirmation") {
		t.Fatal("startup log doesn't say the plugin waits for confirmation")
	}
	key, _ := c.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	if status, body := d.chat(key.Secret, "fake/fake-large", "hi", false); status != 403 || !strings.Contains(body, api.CodePluginUnconfirmed) {
		t.Fatalf("unconfirmed: %d %s", status, body)
	}
	if _, err := c.Authorize(ctx, api.AuthorizeRequest{Plugin: "fake", Method: "browser"}); !client.IsCode(err, api.CodePluginUnconfirmed) {
		t.Fatalf("authorize unconfirmed: %v", err)
	}
	// 一个 provider 不能占用插件的 id
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "fake", Endpoints: api.Endpoints{Chat: vendor.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "x"}}}); !client.IsCode(err, api.CodeIDConflict) {
		t.Fatalf("provider with the plugin's id: %v", err)
	}

	// 确认方式一：birdied plugins confirm（经控制 socket，用纯净版的二进制也行）
	if code, out, errOut := birdied(t, "plugins", "list", "--data-dir", dir); code != 0 || !strings.Contains(out, "unconfirmed") {
		t.Fatalf("plugins list: %d %s %s", code, out, errOut)
	}
	if code, _, errOut := birdied(t, "plugins", "confirm", fakeModule+"@v9.9.9", "--data-dir", dir); code == 0 || !strings.Contains(errOut, api.CodeConfirmMismatch) {
		t.Fatalf("confirm a version that isn't running: %d %s", code, errOut)
	}
	if code, out, errOut := birdied(t, "plugins", "confirm", fakeModule+"@"+p.Version, "--data-dir", dir); code != 0 || !strings.Contains(out, "ready") {
		t.Fatalf("plugins confirm: %d %s %s", code, out, errOut)
	}
	if p = fakePlugin(t, c); p.Status != api.PluginReady || p.ConfirmedBy != "cli" || p.Decl == nil || p.Decl.Protocol != "chat" {
		t.Fatalf("%+v", p)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("Factory not called after confirmation")
	}
	if status, body := d.chat(key.Secret, "fake/fake-large", "hi", false); status != 503 || !strings.Contains(body, "no ready account") {
		t.Fatalf("no account yet: %d %s", status, body)
	}

	// paste 授权
	st, err := c.Authorize(ctx, api.AuthorizeRequest{Plugin: "fake", Method: "browser"})
	if err != nil || st.Mode != "paste" || !strings.HasPrefix(st.URL, "https://") {
		t.Fatalf("%+v %v", st, err)
	}
	callback, _ := vendor.Approve(st.URL, "user-1", "one@example.com")
	res, err := c.PasteAuth(ctx, st.AuthID, callback)
	if err != nil || !res.Created || res.Account.Display != "one@example.com" {
		t.Fatalf("%+v %v", res, err)
	}
	id := res.Account.ID
	waitFor(t, "the account's models", func() bool { a, _ := c.Account(ctx, id); return len(a.Models) == 2 })
	if raw, _ := os.ReadFile(filepath.Join(dir, "accounts.json")); strings.Contains(string(raw), `"at-`) || strings.Contains(string(raw), `"rt-`) {
		t.Fatalf("accounts.json holds tokens in plaintext: %s", raw)
	}

	// 请求：Chat 原样转发和 Anthropic → Chat 转换，模型列表里有插件的模型
	if status, body := d.chat(key.Secret, "fake/fake-large", "hi", true); status != 200 || !strings.Contains(body, "hello from fake-large for user-1") {
		t.Fatalf("chat: %d %s", status, body)
	}
	areq, _ := http.NewRequest(http.MethodPost, "http://"+d.rt.Listen+"/v1/messages",
		strings.NewReader(`{"model":"fake/fake-small","max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`))
	areq.Header.Set("x-api-key", key.Secret)
	aresp, err := http.DefaultClient.Do(areq)
	if err != nil {
		t.Fatal(err)
	}
	ab, _ := io.ReadAll(aresp.Body)
	aresp.Body.Close()
	if aresp.StatusCode != 200 || !strings.Contains(string(ab), "hello from fake-small") || !strings.Contains(string(ab), `"type":"message"`) {
		t.Fatalf("anthropic via plugin: %d %s", aresp.StatusCode, ab)
	}
	ms, _ := c.Models(ctx)
	kinds := map[string]string{}
	for _, m := range ms {
		kinds[m.ID] = m.Kind
	}
	if kinds["fake/fake-large"] != "plugin" {
		t.Fatalf("models %+v", ms)
	}
	recs, _ := c.UsageRecords(ctx, client.UsageQuery{Limit: 1})
	if len(recs.Records) != 1 || recs.Records[0].Provider != "fake" || recs.Records[0].Account != "one@example.com" || recs.Records[0].In != 7 || recs.Records[0].Cost != nil {
		t.Fatalf("usage %+v", recs.Records)
	}

	// panic 隔离：那一次请求失败，账号标为 error，Daemon 和下一次请求照常
	if status, body := d.chat(key.Secret, "fake/fake-large", "PANIC_PLEASE", false); status != 502 || !strings.Contains(body, "panicked") {
		t.Fatalf("panic: %d %s", status, body)
	}
	if a, _ := c.Account(ctx, id); a.Status != api.AccountError {
		t.Fatalf("after panic %+v", a)
	}
	if status, _ := d.chat(key.Secret, "fake/fake-large", "hi again", false); status != 200 {
		t.Fatalf("after panic: %d", status)
	}
	if a, _ := c.Account(ctx, id); a.Status != api.AccountReady {
		t.Fatalf("not recovered %+v", a)
	}
	if !strings.Contains(d.log.String(), "plugin panicked") {
		t.Fatal("panic not logged")
	}

	// 重新授权登录了别的账号
	st, _ = c.Authorize(ctx, api.AuthorizeRequest{Plugin: "fake", Method: "browser", Account: id})
	callback, _ = vendor.Approve(st.URL, "user-2", "two@example.com")
	if _, err := c.PasteAuth(ctx, st.AuthID, callback); !client.IsCode(err, api.CodeAccountMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	// 粘贴了另一次授权的地址：state 不匹配
	st, _ = c.Authorize(ctx, api.AuthorizeRequest{Plugin: "fake", Method: "browser", Account: id})
	if _, err := c.PasteAuth(ctx, st.AuthID, callback); !client.IsCode(err, api.CodeStateMismatch) {
		t.Fatalf("state: %v", err)
	}
	callback, _ = vendor.Approve(st.URL, "user-1", "one@example.com")
	if res, err := c.PasteAuth(ctx, st.AuthID, callback); err != nil || res.Created || res.Account.ID != id {
		t.Fatalf("reauth %+v %v", res, err)
	}

	// 设备码：Daemon 在后台等待，结果经 SSE account.changed 推送
	events, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	st, err = c.Authorize(ctx, api.AuthorizeRequest{Plugin: "fake", Method: "device"})
	if err != nil || st.Mode != "device" || st.UserCode == "" {
		t.Fatalf("%+v %v", st, err)
	}
	if !vendor.ApproveDevice(st.UserCode, "user-3", "three@example.com") {
		t.Fatal("unknown user code")
	}
	for {
		ev, err := events.Next()
		if err != nil {
			t.Fatal(err)
		}
		if ev.Type != api.EventAccountChanged {
			continue
		}
		var ch api.AccountChanged
		json.Unmarshal(ev.Data, &ch)
		if ch.AuthID != st.AuthID {
			continue
		}
		if !ch.Created || ch.Status != api.AccountReady || ch.Code != "" {
			t.Fatalf("%+v", ch)
		}
		break
	}
	if as, _ := c.Accounts(ctx); len(as) != 2 {
		t.Fatalf("accounts %+v", as)
	}
}

// 确认方式二：BIRDIE_TRUSTED_PLUGINS，启动后直接服务；方式三：管理 API（桌面端）。插件给 http:// 的
// 授权地址时不交给客户端。
func TestPluginConfirmByEnvAndAPI(t *testing.T) {
	vendor := plugintest.NewVendor(t)
	d := startWith(t, fakeBin, shortDir(t), []string{"FAKEPLUGIN_VENDOR=" + vendor.URL, "BIRDIE_TRUSTED_PLUGINS=" + fakeModule + "@*"})
	c := d.addHeader("laptop")
	if p := fakePlugin(t, c); p.Status != api.PluginReady || p.ConfirmedBy != "env" {
		t.Fatalf("env: %+v", p)
	}

	d2 := startWith(t, fakeBin, shortDir(t), []string{"FAKEPLUGIN_VENDOR=" + vendor.URL, "FAKEPLUGIN_INSECURE=1"})
	c2 := d2.addHeader("laptop")
	ctx := context.Background()
	p := fakePlugin(t, c2)
	if _, err := c2.UpdatePlugin(ctx, "fake", api.PluginUpdate{Confirm: &api.PluginConfirm{Module: "github.com/someone/else", Version: p.Version}}); !client.IsCode(err, api.CodeConfirmMismatch) {
		t.Fatalf("confirm another module: %v", err)
	}
	if p, err := c2.UpdatePlugin(ctx, "fake", api.PluginUpdate{Confirm: &api.PluginConfirm{Module: p.Module, Version: p.Version}}); err != nil || p.ConfirmedBy != "desktop" {
		t.Fatalf("api: %+v %v", p, err)
	}
	st, err := c2.Authorize(ctx, api.AuthorizeRequest{Plugin: "fake", Method: "browser"})
	if !client.IsCode(err, api.CodePluginError) || st.URL != "" {
		t.Fatalf("http:// sign-in address: %+v %v", st, err)
	}
	// 关掉后请求返回 404
	off := false
	if p, err := c2.UpdatePlugin(ctx, "fake", api.PluginUpdate{Enabled: &off}); err != nil || p.Status != api.PluginDisabled {
		t.Fatalf("%+v %v", p, err)
	}
	key, _ := c2.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	if status, _ := d2.chat(key.Secret, "fake/fake-large", "hi", false); status != 404 {
		t.Fatalf("disabled: %d", status)
	}
}
