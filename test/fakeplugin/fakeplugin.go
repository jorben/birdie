// Package fakeplugin 是测试专用的插件（docs/m1/01-plan.md §9.4）：对接 plugintest.Vendor 那样的
// 假厂商，协议是 chat。只依赖 pkg/plugin，和真实插件一样在 init() 里注册。
//
// 环境变量（birdied 进程的）：
//   - FAKEPLUGIN_VENDOR：假厂商的地址（必填）
//   - FAKEPLUGIN_INSECURE=1：授权地址给 http://（检验宿主拒绝非 https 地址）
//
// 请求体里含 PANIC_PLEASE 时 Do 会 panic（检验宿主的隔离）。Factory 被调用时在数据目录里写
// factory-called（检验未确认的插件不调用 Factory）。
package fakeplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

// ID 是插件 id。
const ID = "fake"

func init() { plugin.Register(ID, New) }

// New 是 Factory。
func New(h plugin.Host) (plugin.Plugin, error) {
	_ = os.WriteFile(filepath.Join(h.DataDir(), "factory-called"), []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
	return &Plugin{h: h, vendor: strings.TrimRight(os.Getenv("FAKEPLUGIN_VENDOR"), "/"), insecure: os.Getenv("FAKEPLUGIN_INSECURE") == "1",
		pending: map[string]pending{}}, nil
}

// Plugin 是假插件。Vendor 为空时取 FAKEPLUGIN_VENDOR。
type Plugin struct {
	h        plugin.Host
	vendor   string
	insecure bool

	mu      sync.Mutex
	pending map[string]pending
}

type pending struct {
	state, verifier, deviceCode string
}

type tokens struct {
	Access  string `json:"access"`
	Refresh string `json:"refresh"`
}

func (p *Plugin) Info() plugin.Info {
	return plugin.Info{
		Name: "Fake vendor", Description: "A plugin for birdie's own tests.", Protocol: decl.ProtocolChat,
		Auth: []decl.AuthMethod{
			{ID: "browser", Kind: decl.AuthPaste, Label: "Sign in with a browser"},
			{ID: "device", Kind: decl.AuthDevice, Label: "Sign in with a code"},
		},
		Settings: []decl.Setting{
			{Key: "region", Label: "Region", Type: decl.SettingEnum, Options: []string{"us", "eu"}, Default: "us"},
			{Key: "note", Label: "A secret note", Type: decl.SettingSecret},
		},
	}
}

func (p *Plugin) Authorize(ctx context.Context, method string) (plugin.AuthStart, error) {
	id := plugin.RandomToken(9)
	switch method {
	case "browser":
		pk, state := plugin.NewPKCE(), plugin.RandomToken(16)
		p.mu.Lock()
		p.pending[id] = pending{state: state, verifier: pk.Verifier}
		p.mu.Unlock()
		scheme := "https"
		if p.insecure {
			scheme = "http"
		}
		u := scheme + "://vendor.example/authorize?" + url.Values{"state": {state}, "code_challenge": {pk.Challenge},
			"code_challenge_method": {"S256"}, "redirect_uri": {"http://localhost:1455/auth/callback"}}.Encode()
		return plugin.AuthStart{AuthID: id, URL: u, Instructions: "Paste the address the browser ends on."}, nil
	case "device":
		var r struct {
			DeviceCode string `json:"device_code"`
			UserCode   string `json:"user_code"`
			URI        string `json:"verification_uri"`
		}
		if err := p.post(ctx, "/oauth/device", url.Values{}, &r); err != nil {
			return plugin.AuthStart{}, err
		}
		p.mu.Lock()
		p.pending[id] = pending{deviceCode: r.DeviceCode}
		p.mu.Unlock()
		return plugin.AuthStart{AuthID: id, URL: r.URI, UserCode: r.UserCode}, nil
	}
	return plugin.AuthStart{}, fmt.Errorf("unknown method %q", method)
}

// tokenReply 是假厂商 /oauth/token 的回复。
type tokenReply struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	ExpiresIn int    `json:"expires_in"`
	Subject   string `json:"subject"`
	Email     string `json:"email"`
	Error     string `json:"error"`
}

func (p *Plugin) Finish(ctx context.Context, authID, input string) (plugin.Credential, error) {
	p.mu.Lock()
	pd, ok := p.pending[authID]
	p.mu.Unlock()
	if !ok {
		return plugin.Credential{}, plugin.AuthExpired("unknown sign-in; start again")
	}
	var tr tokenReply
	if pd.deviceCode == "" {
		cb, err := plugin.ParseCallback(input, pd.state, p.vendor)
		if err != nil {
			return plugin.Credential{}, err
		}
		if err := p.post(ctx, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {cb.Code}, "code_verifier": {pd.verifier}}, &tr); err != nil {
			return plugin.Credential{}, err
		}
	} else {
		for {
			err := p.post(ctx, "/oauth/token", url.Values{"grant_type": {"device_code"}, "device_code": {pd.deviceCode}}, &tr)
			if err == nil {
				break
			}
			if tr.Error != "authorization_pending" {
				return plugin.Credential{}, err
			}
			select {
			case <-ctx.Done():
				return plugin.Credential{}, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	p.mu.Lock()
	delete(p.pending, authID)
	p.mu.Unlock()
	return credential(tr), nil
}

func credential(tr tokenReply) plugin.Credential {
	data, _ := json.Marshal(tokens{Access: tr.Access, Refresh: tr.Refresh})
	c := plugin.Credential{Subject: tr.Subject, Display: tr.Email, Data: data}
	if tr.ExpiresIn > 0 {
		c.RefreshAfter = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second / 2)
	}
	return c
}

func (p *Plugin) Refresh(ctx context.Context, c plugin.Credential) (plugin.Credential, error) {
	var t tokens
	_ = json.Unmarshal(c.Data, &t)
	var tr tokenReply
	if err := p.post(ctx, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}}, &tr); err != nil {
		if tr.Error == "invalid_grant" {
			return plugin.Credential{}, plugin.NeedsReauth("the vendor turned the refresh token away")
		}
		return plugin.Credential{}, err
	}
	out := credential(tr)
	out.Subject, out.Display = c.Subject, c.Display
	return out, nil
}

func (p *Plugin) Models(ctx context.Context, c plugin.Credential) ([]plugin.Model, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.vendor+"/v1/models", nil)
	p.auth(req, c)
	resp, err := p.h.HTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, plugin.ErrUnauthorized
	}
	var r struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	var out []plugin.Model
	for _, m := range r.Data {
		out = append(out, plugin.Model{ID: m.ID})
	}
	return out, nil
}

func (p *Plugin) Do(ctx context.Context, c plugin.Credential, r *plugin.Request) (*http.Response, error) {
	if bytes.Contains(r.Body, []byte("PANIC_PLEASE")) {
		panic("fakeplugin: asked to panic")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.vendor+"/v1/chat/completions", bytes.NewReader(r.Body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	p.auth(req, c)
	return p.h.HTTPClient().Do(req)
}

func (p *Plugin) auth(req *http.Request, c plugin.Credential) {
	var t tokens
	_ = json.Unmarshal(c.Data, &t)
	req.Header.Set("Authorization", "Bearer "+t.Access)
}

// post 发表单，把回复解进 out；非 2xx 时 out 里仍有厂商的 error 字段。
func (p *Plugin) post(ctx context.Context, path string, form url.Values, out any) error {
	if p.vendor == "" {
		return errors.New("FAKEPLUGIN_VENDOR is not set")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.vendor+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.h.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%s: %d, reply isn't JSON", path, resp.StatusCode)
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}
