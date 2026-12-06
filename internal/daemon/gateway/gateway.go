// Package gateway 是推理面（docs/m1/01-plan.md §7）：四种协议的路由、API Key 认证、模型名解析，
// 然后原样转发（客户端和上游同一种协议）或经 wire 转换后转发，记用量。
//
// 候选、回退、冷却、亲和、并发和排队、心跳、首字节前的等待上限见 route.go 和 internal/daemon/routing
// （§7.4 G4–G6）；路由组和 auto/<model> 的解析见 resolve.go。
package gateway

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/account"
	"github.com/jorben/birdie/internal/daemon/auth"
	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/daemon/wire"
	"github.com/jorben/birdie/pkg/api"
)

// MaxBody 是请求体的上限（解压后）：贴了几张截图的长对话可能有几十 MB。
const MaxBody = 128 << 20

// Recorder 记一条用量（W9 的账本）。
type Recorder interface {
	Record(r api.UsageRecord)
}

// Gateway 是推理面的 handler。
type Gateway struct {
	Auth      *auth.Auth
	Providers *provider.Store
	Catalog   *catalog.Catalog // 可以为 nil
	Usage     Recorder         // 可以为 nil
	Log       *slog.Logger
	// Mem 给 Chat 客户端暂存推理状态（§7.8 第 3 条）
	Mem *wire.Memory
	// Router 是冷却、亲和、并发、策略和 trace
	Router *routing.Router
	// Plugins 是插件宿主：插件账号作为候选进入同一条链路（docs/m1/01-plan.md §9.2），可以为 nil
	Plugins *account.Manager
	// Groups 是路由组，可以为 nil
	Groups *group.Store
	// FirstByteTimeout 是流式请求开始输出前的上限（§7.6），0 表示不限
	FirstByteTimeout time.Duration
	// FirstByteTimeoutFunc 不为 nil 时取代 FirstByteTimeout（实例级设置，改了立即生效）
	FirstByteTimeoutFunc func() time.Duration
	// Now 是时钟（测试用），nil 时用 time.Now
	Now func() time.Time
}

// New 用默认的暂存上限（1 万条、6 小时）新建 Gateway。router 为 nil 时用不落盘的状态。
func New(a *auth.Auth, providers *provider.Store, cat *catalog.Catalog, usage Recorder, router *routing.Router, log *slog.Logger) *Gateway {
	if router == nil {
		router = routing.NewRouter(routing.LoadRests("", log), routing.LoadAffinity("", log))
	}
	return &Gateway{Auth: a, Providers: providers, Catalog: cat, Usage: usage, Router: router, Log: log, Mem: wire.NewMemory(10000, 6*time.Hour)}
}

func randomID() string { return store.RandomID(16) }

func (g *Gateway) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

// Register 把推理面的路由加到 mux 上。和 magpie 一样，路径也接受不带 /v1 的写法。
func (g *Gateway) Register(mux *http.ServeMux) {
	for _, prefix := range []string{"/v1", ""} {
		mux.HandleFunc("POST "+prefix+"/chat/completions", g.protocol(wire.Chat))
		mux.HandleFunc("POST "+prefix+"/responses", g.protocol(wire.Responses))
		mux.HandleFunc("POST "+prefix+"/messages", g.protocol(wire.Anthropic))
		mux.HandleFunc("POST "+prefix+"/messages/count_tokens", g.countTokens)
		mux.HandleFunc("GET "+prefix+"/models", g.listModels)
		mux.HandleFunc("GET "+prefix+"/models/{id...}", g.getModel)
	}
	mux.HandleFunc("POST /v1beta/models/{call...}", g.gemini)
	mux.HandleFunc("GET /v1beta/models", g.listGeminiModels)
	mux.HandleFunc("GET /v1beta/models/{name...}", g.getGeminiModel)
}

// fail 写协议 proto 形状的错误。
func fail(w http.ResponseWriter, proto wire.Proto, e *wire.Error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_, _ = w.Write(wire.For(proto).RenderError(e))
}

// authenticate 校验 API Key；失败时已经写好 401。
func (g *Gateway) authenticate(w http.ResponseWriter, r *http.Request, proto wire.Proto) (auth.Key, bool) {
	k, ok := g.Auth.Keys.Verify(auth.KeyFromRequest(r))
	if !ok {
		fail(w, proto, &wire.Error{Status: 401, Type: wire.ErrAuth, Message: "missing or invalid API key"})
	}
	return k, ok
}

// bodyIdle 是读请求体时允许多久收不到一个字节（客户端停在半路，§7.4 G4）。
var bodyIdle = 30 * time.Second

// idleReader 每读到数据就把连接的读截止时间往后推 bodyIdle：慢没关系，停住了才中止。
type idleReader struct {
	r  io.Reader
	rc *http.ResponseController
}

func (i idleReader) Read(p []byte) (int, error) {
	_ = i.rc.SetReadDeadline(time.Now().Add(bodyIdle))
	return i.r.Read(p)
}

// readBody 读请求体：限长，解 gzip，停滞时中止。zstd 要第三方库（主 module 不引第三方依赖），返回 415。
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, *wire.Error) {
	rc := http.NewResponseController(w)
	stalled := false
	defer func() {
		if !stalled {
			_ = rc.SetReadDeadline(time.Time{})
		}
	}()
	var rd io.Reader = idleReader{r: r.Body, rc: rc}
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(rd)
		if err != nil {
			return nil, wire.Invalid("request body is not valid gzip")
		}
		defer zr.Close()
		rd = zr
	default:
		return nil, &wire.Error{Status: 415, Type: wire.ErrUnsupported, Message: "unsupported Content-Encoding " + enc + "; send the body uncompressed or gzip-compressed"}
	}
	b, err := io.ReadAll(io.LimitReader(rd, MaxBody+1))
	if err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			// 不清截止时间、关掉连接：否则写响应前服务器会接着读剩下的请求体，永远等下去
			stalled = true
			w.Header().Set("Connection", "close")
			return nil, &wire.Error{Status: 408, Type: wire.ErrInvalid, Message: "the request body stopped arriving for " + bodyIdle.String()}
		}
		return nil, wire.Invalid("reading the request body: " + err.Error())
	}
	if len(b) > MaxBody {
		return nil, &wire.Error{Status: 413, Type: wire.ErrInvalid, Message: "request body is larger than 128 MB"}
	}
	return b, nil
}

// call 是一次推理请求在各步骤之间传递的东西。
type call struct {
	proto     wire.Proto // 客户端协议
	up        wire.Proto // 上游协议
	key       auth.Key
	body      []byte
	requested string // 客户端写的模型名
	stream    bool
	res       resolution // 模型名解析的结果
	rt        route      // 这次尝试的目标
	pkey      provider.Key
	start     time.Time
	ttft      time.Duration
	// Gemini 客户端：路径里的方法、是否带 alt=sse
	geminiMethod string
	geminiSSE    bool
	// 记用量
	routeID      string
	attemptStart time.Time
	// committed：已经向客户端写出了内容
	committed committedFlag
	// notes：写进路由 trace 的降级说明
	notes []string
}

func (g *Gateway) protocol(proto wire.Proto) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := g.authenticate(w, r, proto)
		if !ok {
			return
		}
		body, e := readBody(w, r)
		if e != nil {
			fail(w, proto, e)
			return
		}
		var head struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.Unmarshal(body, &head); err != nil {
			fail(w, proto, wire.Invalid("request body is not valid JSON: "+err.Error()))
			return
		}
		if head.Model == "" {
			fail(w, proto, wire.Invalid("model is required"))
			return
		}
		g.serve(w, r, &call{proto: proto, key: key, body: body, requested: head.Model, stream: head.Stream})
	}
}

// gemini 处理 POST /v1beta/models/{模型}:{方法}。
func (g *Gateway) gemini(w http.ResponseWriter, r *http.Request) {
	key, ok := g.authenticate(w, r, wire.Gemini)
	if !ok {
		return
	}
	model, method, ok := splitGeminiCall(r.PathValue("call"))
	if !ok {
		fail(w, wire.Gemini, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "unknown Gemini method in " + r.URL.Path})
		return
	}
	body, e := readBody(w, r)
	if e != nil {
		fail(w, wire.Gemini, e)
		return
	}
	c := &call{proto: wire.Gemini, key: key, body: body, requested: model, geminiMethod: method,
		stream: method == "streamGenerateContent", geminiSSE: r.URL.Query().Get("alt") == "sse"}
	if method == "countTokens" {
		g.geminiCountTokens(w, r, c)
		return
	}
	g.serve(w, r, c)
}

// splitGeminiCall 从末尾拆出 :generateContent / :streamGenerateContent / :countTokens（§7.2）。
func splitGeminiCall(s string) (model, method string, ok bool) {
	i := strings.LastIndexByte(s, ':')
	if i <= 0 {
		return "", "", false
	}
	model, method = strings.TrimPrefix(s[:i], "models/"), s[i+1:]
	switch method {
	case "generateContent", "streamGenerateContent", "countTokens":
		return model, method, true
	}
	return "", "", false
}

// prepare 解析模型名、检查 key 的模型限制、选上游协议。失败时已经写好错误。
func (g *Gateway) prepare(w http.ResponseWriter, c *call) bool {
	if e := g.pluginBlocked(c.requested); e != nil {
		fail(w, c.proto, e)
		return false
	}
	res, e := resolve(g.allProviders(), g.groupList(), c.requested)
	if e != nil {
		fail(w, c.proto, e)
		return false
	}
	// API Key 的模型限制（§5.2）：允许规范名（group/<id>、auto/<model>）就是全部成员；否则只留下允许的成员
	if !c.key.Allows(res.name) {
		var kept []route
		for _, t := range res.targets {
			if c.key.Allows(t.canonical) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			fail(w, c.proto, &wire.Error{Status: 403, Type: wire.ErrPermission, Message: "this API key may not use " + res.name})
			return false
		}
		res.targets = kept
	}
	// 没有端点的目标（不该出现）去掉
	res.targets = slices.DeleteFunc(res.targets, func(t route) bool { return upstreamProto(t.p, c.proto) == "" })
	if len(res.targets) == 0 {
		fail(w, c.proto, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: res.name + " has no endpoint"})
		return false
	}
	c.res = res
	c.use(res.targets[0])
	if keys := c.rt.p.UsableKeys(); len(keys) > 0 {
		c.pkey = keys[0] // count_tokens 用；推理请求在 serve 里按候选换
	}
	return true
}

// use 把 t 设为这次尝试的目标。
func (c *call) use(t route) {
	c.rt, c.up = t, upstreamProto(t.p, c.proto)
}

// groupList 是全部路由组（没有组存储时为空）。
func (g *Gateway) groupList() []*group.Group {
	if g.Groups == nil {
		return nil
	}
	return g.Groups.List()
}

// newUpstream 造发给上游的请求：provider 的自定义 header、认证、Anthropic 的版本头。
func (g *Gateway) newUpstream(ctx context.Context, r *http.Request, c *call, url string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if ua := agentUA(r.Header, c.up); ua != "" {
		req.Header.Set("User-Agent", ua) // 见 useragent.go；没设时 outbound 补 birdie/<版本>
	}
	for k, v := range c.rt.p.Headers {
		req.Header.Set(k, v)
	}
	provider.SetAuth(req.Header, string(c.up), c.pkey.Secret())
	req.Header.Set("Content-Type", "application/json")
	if c.up == wire.Anthropic {
		v := provider.AnthropicVersion
		if c.proto == wire.Anthropic {
			// 原样转发时带上客户端的版本和 beta 头（Claude Code 靠 beta 头开启部分功能）
			if cv := r.Header.Get("anthropic-version"); cv != "" {
				v = cv
			}
			if beta := r.Header.Get("anthropic-beta"); beta != "" {
				req.Header.Set("anthropic-beta", beta)
			}
		}
		req.Header.Set("anthropic-version", v)
	}
	if c.stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	return req, nil
}

// send 发请求。
func (g *Gateway) send(req *http.Request, c *call) (*http.Response, error) {
	hc, err := c.rt.p.HTTPClient()
	if err != nil {
		return nil, err
	}
	return hc.Do(req)
}

// maxErrorBody 是读上游错误体的上限。
const maxErrorBody = 1 << 20

// record 记一条用量。
func (g *Gateway) record(c *call, status int, u wire.Usage, served string, errMsg string) {
	if g.Usage == nil {
		return
	}
	start := c.attemptStart
	if start.IsZero() {
		start = c.start
	}
	rec := api.UsageRecord{
		T: start.UTC(), RouteID: c.routeID, CallerKeyID: c.key.ID, CallerKeyName: c.key.Name,
		Protocol: string(c.proto), UpstreamProtocol: string(c.up), Stream: c.stream,
		Provider: c.rt.p.ID, ProviderKeyID: c.pkey.ID, Requested: c.requested, Model: c.rt.model, Served: served,
		In: u.Input, Out: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Reasoning: u.Reasoning,
		LatencyMs: g.now().Sub(start).Milliseconds(), Status: status, Error: errMsg,
	}
	if c.ttft > 0 {
		rec.TTFTMs = c.ttft.Milliseconds()
	}
	if c.rt.p.Plugin != "" {
		// 订阅账号：记 token 不计价（不是按 token 付费）
		rec.Account = c.pkey.Name
	} else if status < 400 {
		rec.Cost = g.cost(c, u)
	}
	g.Usage.Record(rec)
}

// cost 按目录价格 × priceRate 计价；价格未知时返回 nil（未计价）。
func (g *Gateway) cost(c *call, u wire.Usage) *float64 {
	if g.Catalog == nil {
		return nil
	}
	meta, _, ok := g.Catalog.Lookup(c.rt.model, c.rt.p.CatalogPrefer())
	if !ok || meta.Price == nil {
		return nil
	}
	rate := c.rt.p.PriceRate
	if rate == 0 {
		rate = 1
	}
	v := Cost(*meta.Price, u) * rate
	return &v
}

// Cost 是按每百万 token 的价格算出的美元花费。缓存读写的价格没给时按输入价计。
func Cost(p catalog.Price, u wire.Usage) float64 {
	cr, cw := p.CacheRead, p.CacheWrite
	if cr == 0 {
		cr = p.Input
	}
	if cw == 0 {
		cw = p.Input
	}
	plain := max(u.Input-u.CacheRead-u.CacheWrite, 0)
	return (float64(plain)*p.Input + float64(u.Output)*p.Output + float64(u.CacheRead)*cr + float64(u.CacheWrite)*cw) / 1e6
}

// maxOutput 是目录里的输出上限，查不到时为 0。
func (g *Gateway) maxOutput(c *call) int {
	if g.Catalog == nil {
		return 0
	}
	if meta, _, ok := g.Catalog.Lookup(c.rt.model, c.rt.p.CatalogPrefer()); ok {
		return meta.MaxOutput
	}
	return 0
}

// mergeExtra 把 provider 的 extraBody 合进上游请求体的顶层（同名字段以 extraBody 为准）。
func mergeExtra(body []byte, extra json.RawMessage) []byte {
	if len(extra) == 0 {
		return body
	}
	var m, x map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil || json.Unmarshal(extra, &x) != nil || len(x) == 0 {
		return body
	}
	for k, v := range x {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return b
}

// allProviders 是 provider 加上可用插件的表示（id 和 provider 冲突的插件不在其中，provider 优先）。
func (g *Gateway) allProviders() []*provider.Provider {
	ps := g.Providers.List()
	return append(ps, g.Plugins.Providers()...)
}

// pluginBlocked：模型名的前缀是插件 id、而插件还不能服务时，给出明确的错误（D26）：未确认返回
// plugin_unconfirmed，关掉了返回 404，加载失败返回 503。和 provider 冲突时 provider 优先，不拦。
func (g *Gateway) pluginBlocked(name string) *wire.Error {
	id, _, ok := strings.Cut(name, "/")
	if !ok {
		return nil
	}
	status, ok := g.Plugins.Status(id)
	if !ok {
		return nil
	}
	switch status {
	case api.PluginUnconfirmed:
		return &wire.Error{Status: 403, Type: wire.ErrPermission, Code: api.CodePluginUnconfirmed,
			Message: "plugin " + id + " hasn't been confirmed by the owner of this birdied (plugin_unconfirmed)"}
	case api.PluginDisabled:
		return &wire.Error{Status: 404, Type: wire.ErrNotFound, Code: api.CodePluginDisabled, Message: "plugin " + id + " is turned off"}
	case api.PluginError:
		return &wire.Error{Status: 503, Type: wire.ErrOverloaded, Code: api.CodePluginError, Message: "plugin " + id + " failed to load; see the birdied log"}
	}
	return nil
}

func (g *Gateway) firstByteTimeout() time.Duration {
	if g.FirstByteTimeoutFunc != nil {
		return g.FirstByteTimeoutFunc()
	}
	return g.FirstByteTimeout
}
