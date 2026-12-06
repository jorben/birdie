// Package plugintest 是插件作者用的测试骨架（docs/m1/01-plan.md §9.1）：一个假的宿主、一个假的
// OAuth 厂商，和“授权 → 列模型 → 一次流式请求”这一条用例。完整的一致性测试在 M3。
package plugintest

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

// Host 是假的宿主。
type Host struct {
	Dir     string
	Log     *slog.Logger
	Client  *http.Client
	mu      sync.Mutex
	values  map[string]plugin.Settings
	updates []decl.Progress
}

// NewHost 新建假宿主：数据目录是 t.TempDir()，日志丢弃。
func NewHost(t testing.TB) *Host {
	return &Host{Dir: t.TempDir(), Log: slog.New(slog.DiscardHandler), Client: http.DefaultClient, values: map[string]plugin.Settings{}}
}

func (h *Host) DataDir() string          { return h.Dir }
func (h *Host) Logger() *slog.Logger     { return h.Log }
func (h *Host) HTTPClient() *http.Client { return h.Client }

// Settings 返回 SetSettings 设过的值。
func (h *Host) Settings(account string) plugin.Settings {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.values[account]
}

// SetSettings 设账号的设置。
func (h *Host) SetSettings(account string, s plugin.Settings) {
	h.mu.Lock()
	h.values[account] = s
	h.mu.Unlock()
}

func (h *Host) Progress(account string, p decl.Progress) {
	h.mu.Lock()
	h.updates = append(h.updates, p)
	h.mu.Unlock()
}

// Updates 返回收到的进度。
func (h *Host) Updates() []decl.Progress {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]decl.Progress(nil), h.updates...)
}

// Vendor 是假的厂商：OAuth（授权码 + PKCE、设备码、会轮换的 refresh token）和 Chat Completions 形状
// 的 /v1/models、/v1/chat/completions。
type Vendor struct {
	*httptest.Server
	// Issuer 是回调地址里的 iss
	Issuer string

	mu        sync.Mutex
	codes     map[string]grant  // 授权码 → 授权
	devices   map[string]*grant // device_code → 授权（批准前 subject 为空）
	userCodes map[string]string // user_code → device_code
	access    map[string]string // access token → subject
	refresh   map[string]string // refresh token → subject（用过即作废）
	n         int
	refreshes int
	// AccessTTL 是 access token 的有效期（expires_in），默认 1 小时
	AccessTTL time.Duration
}

type grant struct {
	subject, email, challenge string
}

// NewVendor 启动假厂商。
func NewVendor(t testing.TB) *Vendor {
	v := &Vendor{codes: map[string]grant{}, devices: map[string]*grant{}, userCodes: map[string]string{},
		access: map[string]string{}, refresh: map[string]string{}, AccessTTL: time.Hour}
	v.Server = httptest.NewServer(http.HandlerFunc(v.serve))
	v.Issuer = v.URL
	t.Cleanup(v.Close)
	return v
}

func (v *Vendor) next(prefix string) string {
	v.n++
	return fmt.Sprintf("%s-%d", prefix, v.n)
}

// Approve 模拟用户在浏览器里用 subject 登录：读授权地址里的 state、code_challenge、redirect_uri，
// 返回浏览器最后停留的回调地址（带 code、state、iss）。
func (v *Vendor) Approve(authURL, subject, email string) (string, error) {
	u, err := url.Parse(authURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	v.mu.Lock()
	code := v.next("code")
	v.codes[code] = grant{subject: subject, email: email, challenge: q.Get("code_challenge")}
	v.mu.Unlock()
	redirect := q.Get("redirect_uri")
	if redirect == "" {
		redirect = "http://localhost:1455/auth/callback"
	}
	return redirect + "?" + url.Values{"code": {code}, "state": {q.Get("state")}, "iss": {v.Issuer}}.Encode(), nil
}

// ApproveDevice 模拟用户在浏览器里输入设备码并用 subject 登录。
func (v *Vendor) ApproveDevice(userCode, subject, email string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	dc, ok := v.userCodes[userCode]
	if !ok {
		return false
	}
	v.devices[dc].subject, v.devices[dc].email = subject, email
	return true
}

// ExpireAccess 让所有 access token 失效（下一个请求得到 401）。
func (v *Vendor) ExpireAccess() {
	v.mu.Lock()
	v.access = map[string]string{}
	v.mu.Unlock()
}

// Refreshes 是成功的刷新次数。
func (v *Vendor) Refreshes() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.refreshes
}

func (v *Vendor) tokens(g grant) map[string]any {
	at, rt := v.next("at"), v.next("rt")
	v.access[at], v.refresh[rt] = g.subject, g.subject
	return map[string]any{"access_token": at, "refresh_token": rt, "expires_in": int(v.AccessTTL.Seconds()),
		"subject": g.subject, "email": g.email}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (v *Vendor) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/oauth/token":
		v.token(w, r)
	case "/oauth/device":
		v.mu.Lock()
		dc, uc := v.next("dc"), strings.ToUpper(v.next("uc"))
		v.devices[dc], v.userCodes[uc] = &grant{}, dc
		v.mu.Unlock()
		writeJSON(w, 200, map[string]any{"device_code": dc, "user_code": uc, "verification_uri": "https://vendor.example/device", "interval": 0})
	case "/v1/models", "/v1/chat/completions":
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		v.mu.Lock()
		subject, ok := v.access[auth]
		v.mu.Unlock()
		if !ok {
			writeJSON(w, 401, map[string]any{"error": map[string]string{"message": "token expired"}})
			return
		}
		if r.URL.Path == "/v1/models" {
			writeJSON(w, 200, map[string]any{"data": []any{map[string]string{"id": "fake-large"}, map[string]string{"id": "fake-small"}}})
			return
		}
		v.chat(w, r, subject)
	default:
		http.NotFound(w, r)
	}
}

func (v *Vendor) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	v.mu.Lock()
	defer v.mu.Unlock()
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		g, ok := v.codes[r.PostForm.Get("code")]
		delete(v.codes, r.PostForm.Get("code"))
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || (g.challenge != "" && base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge) {
			writeJSON(w, 400, map[string]string{"error": "invalid_grant"})
			return
		}
		writeJSON(w, 200, v.tokens(g))
	case "refresh_token":
		rt := r.PostForm.Get("refresh_token")
		subject, ok := v.refresh[rt]
		delete(v.refresh, rt) // 轮换：旧的立即作废
		if !ok {
			writeJSON(w, 400, map[string]string{"error": "invalid_grant", "error_description": "refresh token already used"})
			return
		}
		v.refreshes++
		writeJSON(w, 200, v.tokens(grant{subject: subject}))
	case "device_code":
		g, ok := v.devices[r.PostForm.Get("device_code")]
		switch {
		case !ok:
			writeJSON(w, 400, map[string]string{"error": "expired_token"})
		case g.subject == "":
			writeJSON(w, 400, map[string]string{"error": "authorization_pending"})
		default:
			delete(v.devices, r.PostForm.Get("device_code"))
			writeJSON(w, 200, v.tokens(*g))
		}
	default:
		writeJSON(w, 400, map[string]string{"error": "unsupported_grant_type"})
	}
}

func (v *Vendor) chat(w http.ResponseWriter, r *http.Request, subject string) {
	var req struct {
		Model  string `json:"model"`
		Stream bool   `json:"stream"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	text := "hello from " + req.Model + " for " + subject
	if !req.Stream {
		writeJSON(w, 200, map[string]any{"id": "c1", "model": req.Model, "choices": []any{map[string]any{"index": 0,
			"message": map[string]string{"role": "assistant", "content": text}, "finish_reason": "stop"}},
			"usage": map[string]int{"prompt_tokens": 7, "completion_tokens": 5}})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range []string{
		fmt.Sprintf(`{"id":"c1","model":%q,"choices":[{"index":0,"delta":{"role":"assistant","content":%q}}]}`, req.Model, text),
		`{"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`{"id":"c1","choices":[],"usage":{"prompt_tokens":7,"completion_tokens":5}}`,
		`[DONE]`,
	} {
		fmt.Fprintf(w, "data: %s\n\n", c)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
}

// FlowOptions 是 Flow 的参数。
type FlowOptions struct {
	// Method 是 Info.Auth 里要测的授权方式
	Method string
	// Complete 模拟用户：paste 方式返回要粘贴的内容；device 方式在浏览器里完成登录，返回值忽略
	Complete func(start plugin.AuthStart) string
	// Body 是 Do 的请求体（插件协议的流式请求）；Model 是请求的模型，空时用 Models 的第一个
	Body  func(model string) []byte
	Model string
}

// Flow 跑“授权 → 列模型 → 一次流式请求”，检查宿主依赖的约定：授权地址是 https://、Subject 不为空、
// 模型列表不为空、流式回复是 200 的 text/event-stream。返回得到的凭证。
func Flow(t testing.TB, p plugin.Plugin, o FlowOptions) plugin.Credential {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info := p.Info()
	switch info.Protocol {
	case decl.ProtocolChat, decl.ProtocolResponses, decl.ProtocolAnthropic, decl.ProtocolGemini:
	default:
		t.Fatalf("Info().Protocol %q is not one of chat, responses, anthropic, gemini", info.Protocol)
	}
	kind := ""
	for _, m := range info.Auth {
		if m.ID == o.Method {
			kind = m.Kind
		}
	}
	if kind == "" {
		t.Fatalf("Info().Auth has no method %q", o.Method)
	}
	start, err := p.Authorize(ctx, o.Method)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if !strings.HasPrefix(start.URL, "https://") {
		t.Fatalf("Authorize URL %q is not https:// (the host refuses it)", start.URL)
	}
	if kind == decl.AuthDevice && start.UserCode == "" {
		t.Fatal("device method without a UserCode")
	}
	input := o.Complete(start)
	if kind == decl.AuthDevice {
		input = ""
	}
	cred, err := p.Finish(ctx, start.AuthID, input)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if cred.Subject == "" {
		t.Fatal("Finish returned an empty Subject (the host treats it as a failure)")
	}
	cred.Account = "ac_test"
	models, err := p.Models(ctx, cred)
	if err != nil || len(models) == 0 {
		t.Fatalf("Models: %v %v", models, err)
	}
	model := o.Model
	if model == "" {
		model = models[0].ID
	}
	resp, err := p.Do(ctx, cred, &plugin.Request{Model: model, Stream: true, Body: o.Body(model), Header: http.Header{}})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") || len(b) == 0 {
		t.Fatalf("Do: %d %s\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
	return cred
}
