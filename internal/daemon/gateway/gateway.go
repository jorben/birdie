// Package gateway 是推理面（docs/m1/01-plan.md §7）：四种协议的路由、API Key 认证、模型名解析，
// 然后原样转发（客户端和上游同一种协议）或经 wire 转换后转发，记用量。
//
// 现在每个请求只有一个候选（provider 的第一个可用 key）；多 key 候选、回退、冷却、路由策略、
// 并发和排队、心跳、首字节前的等待上限是 W6（G4–G6）。
package gateway

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/auth"
	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/provider"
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
	// Now 是时钟（测试用），nil 时用 time.Now
	Now func() time.Time
}

// New 用默认的暂存上限（1 万条、6 小时）新建 Gateway。
func New(a *auth.Auth, providers *provider.Store, cat *catalog.Catalog, usage Recorder, log *slog.Logger) *Gateway {
	return &Gateway{Auth: a, Providers: providers, Catalog: cat, Usage: usage, Log: log, Mem: wire.NewMemory(10000, 6*time.Hour)}
}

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

// readBody 读请求体：限长，解 gzip。zstd 要第三方库（主 module 不引第三方依赖），返回 415。
func readBody(r *http.Request) ([]byte, *wire.Error) {
	var rd io.Reader = r.Body
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
	case "gzip":
		zr, err := gzip.NewReader(r.Body)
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
	rt        route
	pkey      provider.Key
	start     time.Time
	ttft      time.Duration
	// Gemini 客户端：路径里的方法、是否带 alt=sse
	geminiMethod string
	geminiSSE    bool
	// 记用量
	routeID string
}

func (g *Gateway) protocol(proto wire.Proto) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := g.authenticate(w, r, proto)
		if !ok {
			return
		}
		body, e := readBody(r)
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
	body, e := readBody(r)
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

// prepare 解析模型名、检查 key 的模型限制、选上游协议和 provider key。失败时已经写好错误。
func (g *Gateway) prepare(w http.ResponseWriter, c *call) bool {
	rt, e := resolve(g.Providers.List(), c.requested)
	if e != nil {
		fail(w, c.proto, e)
		return false
	}
	if !c.key.Allows(rt.canonical) {
		fail(w, c.proto, &wire.Error{Status: 403, Type: wire.ErrPermission, Message: "this API key may not use " + rt.canonical})
		return false
	}
	c.rt = rt
	c.up = upstreamProto(rt.p, c.proto)
	if c.up == "" {
		fail(w, c.proto, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: "provider " + rt.p.ID + " has no endpoint"})
		return false
	}
	keys := rt.p.UsableKeys()
	if len(keys) == 0 && len(rt.p.Keys) > 0 {
		fail(w, c.proto, &wire.Error{Status: 503, Type: wire.ErrOverloaded, Message: "provider " + rt.p.ID + " has no usable key (all disabled or undecryptable)"})
		return false
	}
	if len(keys) > 0 {
		c.pkey = keys[0]
	}
	return true
}

func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, c *call) {
	c.start = g.now()
	c.routeID = "rt_" + store.RandomID(16)
	if !g.prepare(w, c) {
		return
	}
	if c.up == c.proto {
		g.passthrough(w, r, c)
	} else {
		g.convert(w, r, c)
	}
}

// newUpstream 造发给上游的请求：provider 的自定义 header、认证、Anthropic 的版本头。
func (g *Gateway) newUpstream(r *http.Request, c *call, url string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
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

// send 发请求。连不上上游时返回 502 形状的错误。
func (g *Gateway) send(req *http.Request, c *call) (*http.Response, *wire.Error) {
	hc, err := c.rt.p.HTTPClient()
	if err != nil {
		return nil, &wire.Error{Status: 502, Type: wire.ErrUpstream, Message: err.Error()}
	}
	resp, err := hc.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, &wire.Error{Status: 499, Type: wire.ErrUpstream, Message: "client went away"}
		}
		return nil, &wire.Error{Status: 502, Type: wire.ErrUpstream, Message: "upstream unreachable: " + err.Error()}
	}
	return resp, nil
}

// maxErrorBody 是读上游错误体的上限。
const maxErrorBody = 1 << 20

// record 记一条用量。
func (g *Gateway) record(c *call, status int, u wire.Usage, served string, errMsg string) {
	if g.Usage == nil {
		return
	}
	rec := api.UsageRecord{
		T: c.start.UTC(), RouteID: c.routeID, CallerKeyID: c.key.ID, CallerKeyName: c.key.Name,
		Protocol: string(c.proto), UpstreamProtocol: string(c.up), Stream: c.stream,
		Provider: c.rt.p.ID, ProviderKeyID: c.pkey.ID, Requested: c.requested, Model: c.rt.model, Served: served,
		In: u.Input, Out: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Reasoning: u.Reasoning,
		LatencyMs: g.now().Sub(c.start).Milliseconds(), Status: status, Error: errMsg,
	}
	if c.ttft > 0 {
		rec.TTFTMs = c.ttft.Milliseconds()
	}
	if status < 400 {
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
