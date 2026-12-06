package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/internal/daemon/wire"
	"github.com/jorben/birdie/internal/x/stall"
	"github.com/jorben/birdie/pkg/plugin"
)

// pluginHeaders 是交给插件的客户端请求头：只有插件可能用到的几个，不含客户端的 API Key。
func pluginHeaders(h http.Header) http.Header {
	out := http.Header{}
	for _, k := range append([]string{"anthropic-beta", "anthropic-version", "User-Agent"}, routing.SessionHeaders...) {
		if v := h.Values(k); len(v) > 0 {
			out[http.CanonicalHeaderKey(k)] = v
		}
	}
	return out
}

// maxReply 是非流式回复的上限。
const maxReply = 64 << 20

// streamIdle：流式回复开始后，上游这么久一个字节都不发就当作断了（上游自己一般 15 秒一个心跳）。
var streamIdle = 5 * time.Minute

// prepareBody 准备在候选之间不变的上游请求体（同一个 provider 的 key 之间只有认证不同）。
func (g *Gateway) prepareBody(c *call) (*prepared, *wire.Error) {
	pr := &prepared{}
	if c.up == c.proto {
		body, notes, e := g.passthroughBody(c)
		if e != nil {
			return nil, e
		}
		pr.body, pr.notes = body, notes
		pr.url = upstreamURL(c.rt.p, c.up, c.rt.model, c.geminiMethod)
		if c.proto == wire.Gemini && c.geminiSSE {
			pr.url += "?alt=sse"
		}
		return pr, nil
	}
	pr.client, pr.up = wire.For(c.proto), wire.For(c.up)
	req, err := pr.client.ParseRequest(c.body, g.Mem)
	if err != nil {
		var we *wire.Error
		if !errors.As(err, &we) {
			we = wire.Invalid(err.Error())
		}
		return nil, we
	}
	if c.proto == wire.Gemini {
		req.Stream = c.stream
	}
	if req.PreviousResponseID != "" {
		return nil, wire.Invalid("previous_response_id needs the conversation stored at the upstream, and " + c.rt.canonical +
			" is reached through another protocol (" + string(c.up) + "), so it can't be continued; send the whole conversation in input instead")
	}
	if c.rt.effort != "" {
		req.Effort = c.rt.effort
	}
	method := "generateContent"
	if req.Stream {
		method = "streamGenerateContent"
	}
	pr.url = upstreamURL(c.rt.p, c.up, c.rt.model, method)
	if c.up == wire.Gemini && req.Stream {
		pr.url += "?alt=sse"
	}
	pr.t = wire.Target{Provider: c.rt.p.ID, Model: c.rt.model, URL: pr.url, MaxOutput: g.maxOutput(c)}
	body, err := pr.up.BuildRequest(req, pr.t)
	if err != nil {
		return nil, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: "building the upstream request: " + err.Error()}
	}
	pr.body, pr.req, pr.notes = mergeExtra(body, c.rt.p.ExtraBody), req, req.Notes
	pr.cl = wire.Client{Model: c.requested, Mem: g.Mem}
	if c.proto == wire.Chat {
		pr.cl.IncludeUsage = wire.ChatIncludeUsage(c.body)
	}
	pr.cl.Tools = map[string]wire.Tool{}
	for _, tl := range req.Tools {
		pr.cl.Tools[tl.Name] = tl
	}
	return pr, nil
}

// attempt 用 c.pkey 尝试一次。还没写出内容就失败时不向客户端写任何东西（holdWriter），由 serve 决定
// 换下一个候选还是把错误写给客户端。
func (g *Gateway) attempt(ctx context.Context, w http.ResponseWriter, r *http.Request, c *call, pr *prepared) outcome {
	c.attemptStart = g.now()
	// 流式回复停滞时中止（计时从现在开始，所以也管住等响应头；流式请求另有首字节的上限）
	actx := ctx
	var watch *stall.Watch
	if c.stream {
		actx, watch = stall.Start(ctx, streamIdle)
		defer watch.Stop()
	}
	var resp *http.Response
	var err error
	if c.rt.p.Plugin != "" {
		resp, err = g.Plugins.Do(actx, c.rt.p.Plugin, c.pkey.ID, &plugin.Request{Model: c.rt.model, Stream: c.stream, Body: pr.body, Header: pluginHeaders(r.Header)})
	} else {
		var req *http.Request
		req, err = g.newUpstream(actx, r, c, pr.url, pr.body)
		if err != nil {
			return failed(routing.Failure{Why: routing.WhyInvalid, Status: 500, Message: err.Error()}, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: err.Error()})
		}
		resp, err = g.send(req, c)
	}
	if err != nil {
		f, e := classifyErr(ctx, err, "upstream unreachable")
		g.record(c, f.Status, wire.Usage{}, "", f.Message)
		return failed(f, e)
	}
	defer resp.Body.Close()
	var body io.Reader = resp.Body
	if watch != nil {
		body = watch.Reader(resp.Body)
	}
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(body, maxErrorBody))
		f := routing.Classify(resp.StatusCode, b, resp.Header.Get("Retry-After"))
		ue := wire.UpstreamError(resp.StatusCode, b)
		f.Message = ue.Message
		g.record(c, resp.StatusCode, wire.Usage{}, "", ue.Message)
		o := failed(f, ue)
		if c.up == c.proto {
			o.raw, o.rawStatus, o.rawHeader = b, resp.StatusCode, resp.Header
		}
		return o
	}
	if c.stream && !isEventStream(resp) {
		// 有的上游（ChatGPT 的 Codex 后端）的流式回复不带 text/event-stream：看第一个字节，
		// 不是 JSON 就当作 SSE（W12 实测发现）
		br := bufio.NewReaderSize(body, 64<<10)
		body = br
		if looksLikeSSE(br) {
			resp.Header.Set("Content-Type", "text/event-stream")
		}
	}
	if c.up == c.proto {
		return g.passthroughReply(ctx, w, c, resp, body)
	}
	return g.convertReply(ctx, w, c, pr, resp, body)
}

// looksLikeSSE 看回复开头：第一个非空白字节是 { 或 [ 时是 JSON（Gemini 的数组流也是），否则当作 SSE
// （event:、data:、注释）。只等第一块数据，不会因为等更多字节卡住流。
func looksLikeSSE(br *bufio.Reader) bool {
	if _, err := br.Peek(1); err != nil {
		return false
	}
	b, _ := br.Peek(br.Buffered())
	b = bytes.TrimLeft(b, " \t\r\n")
	return len(b) > 0 && b[0] != '{' && b[0] != '['
}

// passthroughReply 原样写回上游的成功回复，顺带读出用量。
func (g *Gateway) passthroughReply(ctx context.Context, w http.ResponseWriter, c *call, resp *http.Response, body io.Reader) outcome {
	tap := newUsageTap(c.up)
	switch {
	case isEventStream(resp):
		return g.passStream(ctx, w, c, resp, body, tap)
	case c.stream:
		// Gemini 不带 alt=sse 的流式响应是 JSON 数组：边收边转发，结束后读用量
		copyHeader(w.Header(), resp.Header, "Content-Type")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(resp.StatusCode)
		c.commit(g.now())
		var buf bytes.Buffer
		_, err := io.Copy(flushWriter{w}, io.TeeReader(body, &limitedBuffer{b: &buf, max: maxReply}))
		tap.whole(buf.Bytes())
		status, msg := resp.StatusCode, ""
		if err != nil && ctx.Err() == nil {
			status, msg = 502, "upstream stream broke: "+err.Error()
		}
		g.record(c, status, tap.usage, tap.model, msg)
		return outcome{ok: status < 400, committed: true, failure: routing.Failure{Why: routing.WhyServer, Status: status, Message: msg}, ttft: c.ttft}
	}
	b, err := io.ReadAll(io.LimitReader(body, maxReply))
	if err != nil {
		f, e := classifyErr(ctx, err, "reading the upstream reply")
		g.record(c, f.Status, wire.Usage{}, "", f.Message)
		return failed(f, e)
	}
	tap.whole(b)
	copyHeader(w.Header(), resp.Header, "Content-Type")
	w.WriteHeader(resp.StatusCode)
	c.commit(g.now())
	_, _ = w.Write(b)
	g.record(c, resp.StatusCode, tap.usage, tap.model, "")
	return outcome{ok: true, committed: true, ttft: c.ttft}
}

// passStream 原样转发上游的 SSE：先攒着，等到第一个不是错误的数据事件才开始写给客户端（之前失败
// 可以换候选）；之后逐个事件写出，空闲时插心跳。
func (g *Gateway) passStream(ctx context.Context, w http.ResponseWriter, c *call, resp *http.Response, body io.Reader, tap *usageTap) outcome {
	rd := newRawEvents(body)
	var held [][]byte
	var out *pulse
	defer func() {
		if out != nil {
			out.Close()
		}
	}()
	for {
		block, data, err := rd.next()
		if err != nil && out != nil && tap.completed {
			// 回复已经完整（看到了结束标记）：客户端收完就断开、或上游迟迟不关连接，都算成功
			g.record(c, resp.StatusCode, tap.usage, tap.model, "")
			return outcome{ok: true, committed: true, ttft: c.ttft}
		}
		if err != nil {
			if errors.Is(err, io.EOF) && out != nil {
				g.record(c, resp.StatusCode, tap.usage, tap.model, "")
				return outcome{ok: true, committed: true, ttft: c.ttft}
			}
			if errors.Is(err, io.EOF) {
				err = errors.New("the stream ended before any data")
			}
			f, e := classifyErr(ctx, err, "upstream stream broke")
			g.record(c, f.Status, tap.usage, tap.model, f.Message)
			if out != nil {
				// 已经开始输出：只能结束流（原样转发时没有转换器，客户端看到流中断）
				return outcome{committed: true, failure: f}
			}
			return failed(f, e)
		}
		if data != nil {
			tap.event(wire.SSE{Data: data})
			if out == nil {
				if e := streamErrorIn(c.up, data); e != nil {
					f := failureOf(e)
					g.record(c, f.Status, tap.usage, tap.model, f.Message)
					return failed(f, e)
				}
			}
		}
		if data == nil && c.proto == wire.Gemini {
			// Gemini 的流不转上游的注释（: keepalive 之类）：agy 碰到注释行会报错（见 pulse.go）
			continue
		}
		if out == nil {
			held = append(held, block)
			if data == nil {
				continue
			}
			wire.SetStreamHeaders(w.Header())
			w.WriteHeader(resp.StatusCode)
			c.commit(g.now())
			out = newPulse(w, c.proto)
			for _, b := range held {
				if _, err := out.Write(b); err != nil {
					return outcome{committed: true, failure: routing.Failure{Why: routing.WhyCanceled, Status: 499, Message: "client went away"}}
				}
			}
			held = nil
			continue
		}
		if _, err := out.Write(block); err != nil {
			g.record(c, 499, tap.usage, tap.model, "client went away")
			return outcome{committed: true, failure: routing.Failure{Why: routing.WhyCanceled, Status: 499, Message: "client went away"}}
		}
		if tap.completed {
			// 结束标记已经写给客户端：不再等上游关连接（有的上游在 response.completed 之后还挂着），
			// 否则客户端收完就断开时会被记成 499
			g.record(c, resp.StatusCode, tap.usage, tap.model, "")
			return outcome{ok: true, committed: true, ttft: c.ttft}
		}
	}
}

// streamErrorIn 认出流里第一个数据事件就是错误的情况（Anthropic 的 error 事件、Chat 的
// {"error": …}、Responses 的 response.failed、Gemini 的 {"error": …}）。
func streamErrorIn(proto wire.Proto, data []byte) *wire.Error {
	var v struct {
		Type     string          `json:"type"`
		Error    json.RawMessage `json:"error"`
		Response struct {
			Error json.RawMessage `json:"error"`
		} `json:"response"`
	}
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	raw := v.Error
	if v.Type == "response.failed" {
		raw = v.Response.Error
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	dec := wire.For(proto).NewDecoder(wire.Target{})
	evs, _, _ := dec.Feed(wire.SSE{Data: data})
	for _, ev := range evs {
		if ev.Type == wire.EvError {
			return ev.Err
		}
	}
	return wire.UpstreamError(502, data)
}

// convertReply 把上游的成功回复转换成客户端协议。
func (g *Gateway) convertReply(ctx context.Context, w http.ResponseWriter, c *call, pr *prepared, resp *http.Response, body io.Reader) outcome {
	if !pr.req.Stream || !isEventStream(resp) {
		b, err := io.ReadAll(io.LimitReader(body, maxReply))
		if err != nil {
			f, e := classifyErr(ctx, err, "reading the upstream reply")
			g.record(c, f.Status, wire.Usage{}, "", f.Message)
			return failed(f, e)
		}
		out, perr := pr.up.ParseResponse(b, pr.t)
		if perr != nil {
			var we *wire.Error
			errors.As(perr, &we)
			f := routing.Failure{Why: routing.WhyServer, Status: 502, Message: we.Message}
			g.record(c, 502, wire.Usage{}, "", we.Message)
			return failed(f, we)
		}
		if pr.req.Stream {
			// 要了流式、上游却回了整段 JSON：转成事件流写给客户端
			return g.convertEvents(ctx, w, c, pr, eventSource(wire.ResponseEvents(out)))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		c.commit(g.now())
		_, _ = w.Write(pr.client.RenderResponse(out, pr.cl))
		g.record(c, http.StatusOK, out.Usage, out.Model, "")
		return outcome{ok: true, committed: true, ttft: c.ttft}
	}
	dec := pr.up.NewDecoder(pr.t)
	rd := wire.NewSSEReader(body)
	done := false
	src := func() ([]wire.Event, error) {
		if done {
			return nil, io.EOF
		}
		ev, err := rd.Next()
		if errors.Is(err, io.EOF) {
			done = true
			if c.up != wire.Gemini {
				// Chat 的 [DONE]、Anthropic 的 message_stop、Responses 的 response.completed 都没来：
				// 流断在了半路（Gemini 没有结束标记，读完就是结束）
				return nil, errors.New("the stream ended before its end marker")
			}
			return dec.End(), nil
		}
		if err != nil {
			return nil, err
		}
		evs, finished, _ := dec.Feed(ev)
		if finished {
			done = true
			evs = append(evs, dec.End()...)
		}
		return evs, nil
	}
	return g.convertEvents(ctx, w, c, pr, src)
}

// eventSource 把一组现成的事件当作一次读完的来源。
func eventSource(evs []wire.Event) func() ([]wire.Event, error) {
	sent := false
	return func() ([]wire.Event, error) {
		if sent {
			return nil, io.EOF
		}
		sent = true
		return evs, nil
	}
}

// convertEvents 把 IR 事件写成客户端协议的流。先攒着，出现第一段内容（或回复结束）才开始写：
// 之前出错可以换候选。
func (g *Gateway) convertEvents(ctx context.Context, w http.ResponseWriter, c *call, pr *prepared, next func() ([]wire.Event, error)) outcome {
	out := newPulse(w, c.proto)
	defer out.Close()
	sw := wire.NewSSEWriter(out)
	sw.Array = c.proto == wire.Gemini && !c.geminiSSE
	sw.Wrote = func() { c.commit(g.now()) }
	enc := pr.client.NewEncoder(sw, pr.cl)
	var (
		held   []wire.Event
		usage  wire.Usage
		served string
		live   bool
	)
	gone := func() outcome {
		g.record(c, 499, usage, served, "client went away")
		return outcome{committed: true, failure: routing.Failure{Why: routing.WhyCanceled, Status: 499, Message: "client went away"}}
	}
	for {
		evs, err := next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			f, e := classifyErr(ctx, err, "upstream stream broke")
			g.record(c, f.Status, usage, served, f.Message)
			if live {
				pr.client.StreamError(sw, e)
				sw.Close()
				return outcome{committed: true, failure: f}
			}
			return failed(f, e)
		}
		for _, ev := range evs {
			switch ev.Type {
			case wire.EvStart:
				served = ev.Model
			case wire.EvDone:
				usage = ev.Usage
			case wire.EvError:
				f := failureOf(ev.Err)
				g.record(c, f.Status, usage, served, f.Message)
				if live {
					pr.client.StreamError(sw, ev.Err)
					sw.Close()
					return outcome{committed: true, failure: f}
				}
				return failed(f, ev.Err)
			}
			if !live {
				held = append(held, ev)
				if ev.Type == wire.EvStart {
					continue
				}
				live = true
				for _, h := range held {
					if enc.Write(h) != nil {
						return gone()
					}
				}
				held = nil
				continue
			}
			if enc.Write(ev) != nil {
				return gone()
			}
		}
	}
	if !live {
		for _, h := range held {
			if enc.Write(h) != nil {
				return gone()
			}
		}
	}
	sw.Close()
	g.record(c, http.StatusOK, usage, served, "")
	return outcome{ok: true, committed: true, ttft: c.ttft}
}

// commit 标记已经向客户端写出内容，记首字节耗时。
func (c *call) commit(now time.Time) {
	if c.committed.CompareAndSwap(false, true) {
		c.ttft = now.Sub(c.start)
	}
}

func isEventStream(resp *http.Response) bool {
	return strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
}

func copyHeader(dst, src http.Header, names ...string) {
	for _, n := range names {
		if v := src.Get(n); v != "" {
			dst.Set(n, v)
		}
	}
}

type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	wire.Flush(f.w)
	return n, err
}

type limitedBuffer struct {
	b   *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.b.Len()+len(p) <= l.max {
		l.b.Write(p)
	}
	return len(p), nil
}

// rawEvents 按空行切出 SSE 事件的原始字节（包括注释、心跳），给原样转发用：一个字节都不改。
type rawEvents struct {
	br *bufio.Reader
}

func newRawEvents(r io.Reader) *rawEvents { return &rawEvents{br: bufio.NewReaderSize(r, 64<<10)} }

// next 返回下一个事件块的原始字节，和其中 data 行的内容（没有 data 行时为 nil）。
func (e *rawEvents) next() (block, data []byte, err error) {
	var buf bytes.Buffer
	for {
		line, err := e.br.ReadBytes('\n')
		buf.Write(line)
		trimmed := bytes.TrimRight(line, "\r\n")
		if v, ok := bytes.CutPrefix(trimmed, []byte("data:")); ok {
			v = bytes.TrimPrefix(v, []byte(" "))
			if data != nil {
				data = append(data, '\n')
			}
			data = append(append(data, []byte{}...), v...)
		}
		if err != nil {
			if buf.Len() > 0 && errors.Is(err, io.EOF) {
				return buf.Bytes(), data, nil
			}
			return nil, nil, err
		}
		if len(trimmed) == 0 && buf.Len() > len(line) {
			return buf.Bytes(), data, nil
		}
		if len(trimmed) == 0 {
			buf.Reset() // 事件之间多余的空行
		}
		if buf.Len() > 64<<20 {
			return nil, nil, io.ErrShortBuffer
		}
	}
}

// usageTap 从原样转发的响应里读出用量和上游自报的模型，并记下是否看到了结束标记。
type usageTap struct {
	proto wire.Proto
	usage wire.Usage
	model string
	// completed：看到了协议的结束标记（Chat 的 [DONE]、Responses 的 response.completed /
	// response.incomplete、Anthropic 的 message_stop）。之后连接怎么断都不算失败
	completed bool
}

func newUsageTap(p wire.Proto) *usageTap { return &usageTap{proto: p} }

func (t *usageTap) parse(data []byte) {
	var (
		u     wire.Usage
		model string
		ok    bool
	)
	switch t.proto {
	case wire.Chat:
		u, model, ok = wire.ChatUsage(data)
	case wire.Responses:
		u, model, ok = wire.ResponsesUsage(data)
	case wire.Gemini:
		u, model, ok = wire.GeminiUsage(data)
	case wire.Anthropic:
		u, model, ok = wire.AnthropicUsage(data)
		if ok {
			// 流式时 message_start 给输入、message_delta 给累计的输出；只覆盖给出的字段
			if u.Input == 0 && u.CacheRead == 0 && u.CacheWrite == 0 {
				u.Input, u.CacheRead, u.CacheWrite = t.usage.Input, t.usage.CacheRead, t.usage.CacheWrite
			}
			if u.Output == 0 {
				u.Output = t.usage.Output
			}
		}
	}
	if model != "" && t.model == "" {
		t.model = model
	}
	if ok {
		t.usage = u
	}
}

func (t *usageTap) event(ev wire.SSE) {
	if bytes.Equal(bytes.TrimSpace(ev.Data), []byte("[DONE]")) {
		t.completed = true
		return
	}
	if len(ev.Data) == 0 || ev.Data[0] != '{' {
		return
	}
	var v struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(ev.Data, &v) == nil {
		switch v.Type {
		case "response.completed", "response.incomplete", "message_stop":
			t.completed = true
		}
	}
	t.parse(ev.Data)
}

// whole 读非流式的响应体；Gemini 的 JSON 数组流取最后一个有用量的元素。
func (t *usageTap) whole(b []byte) {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '[' {
		var arr []json.RawMessage
		if json.Unmarshal(b, &arr) == nil {
			for _, el := range arr {
				t.parse(el)
			}
		}
		return
	}
	t.parse(b)
}
