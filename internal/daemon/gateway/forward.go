package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/jorben/birdie/internal/daemon/wire"
)

// maxReply 是非流式回复的上限。
const maxReply = 64 << 20

// passthrough：客户端和上游同一种协议，原样转发，只规整少数字段（模型名、流式用量、推理档位、
// 别的上游留下的推理状态），流式逐事件转发并顺带读出用量。
func (g *Gateway) passthrough(w http.ResponseWriter, r *http.Request, c *call) {
	body, e := g.passthroughBody(c)
	if e != nil {
		fail(w, c.proto, e)
		return
	}
	url := upstreamURL(c.rt.p, c.up, c.rt.model, c.geminiMethod)
	if c.proto == wire.Gemini && c.geminiSSE {
		url += "?alt=sse"
	}
	req, err := g.newUpstream(r, c, url, body)
	if err != nil {
		fail(w, c.proto, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: err.Error()})
		return
	}
	resp, e := g.send(req, c)
	if e != nil {
		g.record(c, e.Status, wire.Usage{}, "", e.Message)
		if e.Status != 499 {
			fail(w, c.proto, e)
		}
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		g.record(c, resp.StatusCode, wire.Usage{}, "", wire.UpstreamError(resp.StatusCode, b).Message)
		copyHeader(w.Header(), resp.Header, "Content-Type", "Retry-After")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(b)
		return
	}
	tap := newUsageTap(c.up)
	if isEventStream(resp) {
		wire.SetStreamHeaders(w.Header())
		w.WriteHeader(resp.StatusCode)
		c.ttft = g.now().Sub(c.start)
		err := copyEvents(w, resp.Body, tap)
		status := resp.StatusCode
		msg := ""
		if err != nil && r.Context().Err() == nil {
			status, msg = 502, "upstream stream broke: "+err.Error()
		}
		g.record(c, status, tap.usage, tap.model, msg)
		return
	}
	if c.stream {
		// Gemini 不带 alt=sse 的流式响应是 JSON 数组：边收边转发，结束后读用量
		copyHeader(w.Header(), resp.Header, "Content-Type")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(resp.StatusCode)
		c.ttft = g.now().Sub(c.start)
		var buf bytes.Buffer
		_, err := io.Copy(flushWriter{w}, io.TeeReader(resp.Body, &limitedBuffer{b: &buf, max: maxReply}))
		tap.whole(buf.Bytes())
		status, msg := resp.StatusCode, ""
		if err != nil && r.Context().Err() == nil {
			status, msg = 502, "upstream stream broke: "+err.Error()
		}
		g.record(c, status, tap.usage, tap.model, msg)
		return
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		g.record(c, 502, wire.Usage{}, "", "reading the upstream reply: "+err.Error())
		fail(w, c.proto, &wire.Error{Status: 502, Type: wire.ErrUpstream, Message: "reading the upstream reply: " + err.Error()})
		return
	}
	tap.whole(b)
	copyHeader(w.Header(), resp.Header, "Content-Type")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(b)
	g.record(c, resp.StatusCode, tap.usage, tap.model, "")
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

// copyEvents 把上游的 SSE 逐行转发给客户端，每个事件结束（空行）时 flush，并把 data 交给 tap。
func copyEvents(w http.ResponseWriter, body io.Reader, tap *usageTap) error {
	rd := wire.NewSSEReader(&teeLines{r: body, w: w})
	for {
		ev, err := rd.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		tap.event(ev)
	}
}

// teeLines 把读到的原始字节原样写给客户端：上游的事件（包括注释、心跳）一个字节都不改。
type teeLines struct {
	r io.Reader
	w http.ResponseWriter
}

func (t *teeLines) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		if _, werr := t.w.Write(p[:n]); werr != nil {
			return n, werr
		}
		wire.Flush(t.w)
	}
	return n, err
}

// usageTap 从原样转发的响应里读出用量和上游自报的模型。
type usageTap struct {
	proto wire.Proto
	usage wire.Usage
	model string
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
		if ok && t.proto == wire.Anthropic {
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
	if len(ev.Data) == 0 || ev.Data[0] != '{' {
		return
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

// convert：客户端和上游的协议不同，parse → IR → build；回复 decode → IR → render，流式逐事件转换。
func (g *Gateway) convert(w http.ResponseWriter, r *http.Request, c *call) {
	client := wire.For(c.proto)
	req, err := client.ParseRequest(c.body, g.Mem)
	if err != nil {
		var we *wire.Error
		if !errors.As(err, &we) {
			we = wire.Invalid(err.Error())
		}
		fail(w, c.proto, we)
		return
	}
	if c.proto == wire.Gemini {
		req.Stream = c.stream
	}
	if req.PreviousResponseID != "" {
		fail(w, c.proto, wire.Invalid("previous_response_id needs the conversation stored at the upstream, and "+c.rt.canonical+
			" is reached through another protocol ("+string(c.up)+"), so it can't be continued; send the whole conversation in input instead"))
		return
	}
	if c.rt.effort != "" {
		req.Effort = c.rt.effort
	}
	method := "generateContent"
	if req.Stream {
		method = "streamGenerateContent"
	}
	url := upstreamURL(c.rt.p, c.up, c.rt.model, method)
	if c.up == wire.Gemini && req.Stream {
		url += "?alt=sse"
	}
	t := wire.Target{Provider: c.rt.p.ID, Model: c.rt.model, URL: url, MaxOutput: g.maxOutput(c)}
	up := wire.For(c.up)
	body, err := up.BuildRequest(req, t)
	if err != nil {
		fail(w, c.proto, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: "building the upstream request: " + err.Error()})
		return
	}
	body = mergeExtra(body, c.rt.p.ExtraBody)
	hreq, err := g.newUpstream(r, c, url, body)
	if err != nil {
		fail(w, c.proto, &wire.Error{Status: 500, Type: wire.ErrUpstream, Message: err.Error()})
		return
	}
	resp, e := g.send(hreq, c)
	if e != nil {
		g.record(c, e.Status, wire.Usage{}, "", e.Message)
		if e.Status != 499 {
			fail(w, c.proto, e)
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		ue := wire.UpstreamError(resp.StatusCode, b)
		g.record(c, resp.StatusCode, wire.Usage{}, "", ue.Message)
		if ra := resp.Header.Get("Retry-After"); ra != "" {
			w.Header().Set("Retry-After", ra)
		}
		fail(w, c.proto, ue)
		return
	}

	cl := wire.Client{Model: c.requested, Mem: g.Mem}
	if c.proto == wire.Chat {
		cl.IncludeUsage = wire.ChatIncludeUsage(c.body)
	}
	for _, tl := range req.Tools {
		if tl.Custom {
			cl.CustomTools = append(cl.CustomTools, tl.Name)
		}
	}

	if !req.Stream || !isEventStream(resp) {
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
		if err != nil {
			g.record(c, 502, wire.Usage{}, "", "reading the upstream reply: "+err.Error())
			fail(w, c.proto, &wire.Error{Status: 502, Type: wire.ErrUpstream, Message: "reading the upstream reply: " + err.Error()})
			return
		}
		out, perr := up.ParseResponse(b, t)
		if perr != nil {
			var we *wire.Error
			errors.As(perr, &we)
			g.record(c, 502, wire.Usage{}, "", we.Message)
			fail(w, c.proto, we)
			return
		}
		if req.Stream {
			// 要了流式、上游却回了整段 JSON：转成事件流写给客户端
			g.encode(w, r, c, client, cl, wire.ResponseEvents(out), out.Usage, out.Model)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(client.RenderResponse(out, cl))
		g.record(c, http.StatusOK, out.Usage, out.Model, "")
		return
	}
	g.stream(w, r, c, client, cl, up, t, resp.Body)
}

// stream 把上游的流逐事件转换后写给客户端。
func (g *Gateway) stream(w http.ResponseWriter, r *http.Request, c *call, client wire.Codec, cl wire.Client, up wire.Codec, t wire.Target, body io.Reader) {
	sw := wire.NewSSEWriter(w)
	sw.Array = c.proto == wire.Gemini && !c.geminiSSE
	sw.Wrote = func() { c.ttft = g.now().Sub(c.start) }
	enc := client.NewEncoder(sw, cl)
	dec := up.NewDecoder(t)
	rd := wire.NewSSEReader(body)
	var (
		usage  wire.Usage
		served string
	)
	finish := func(status int, msg string) {
		sw.Close()
		g.record(c, status, usage, served, msg)
	}
	write := func(evs []wire.Event) (*wire.Error, bool) {
		for _, ev := range evs {
			switch ev.Type {
			case wire.EvStart:
				served = ev.Model
			case wire.EvDone:
				usage = ev.Usage
			case wire.EvError:
				return ev.Err, false
			}
			if err := enc.Write(ev); err != nil {
				return nil, false // 客户端断开
			}
		}
		return nil, true
	}
	streamFail := func(e *wire.Error) {
		if sw.Started() {
			client.StreamError(sw, e)
		} else {
			fail(w, c.proto, e)
		}
		finish(e.Status, e.Message)
	}
	for {
		ev, err := rd.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if r.Context().Err() != nil {
				finish(499, "client went away")
				return
			}
			streamFail(&wire.Error{Status: 502, Type: wire.ErrUpstream, Message: "upstream stream broke: " + err.Error()})
			return
		}
		evs, done, _ := dec.Feed(ev)
		if e, ok := write(evs); !ok {
			if e != nil {
				streamFail(e)
			} else {
				finish(499, "client went away")
			}
			return
		}
		if done {
			break
		}
	}
	if e, ok := write(dec.End()); !ok {
		if e != nil {
			streamFail(e)
		} else {
			finish(499, "client went away")
		}
		return
	}
	finish(http.StatusOK, "")
}

// encode 把事件写成客户端协议的流（上游没按流式回复时用）。
func (g *Gateway) encode(w http.ResponseWriter, r *http.Request, c *call, client wire.Codec, cl wire.Client, evs []wire.Event, u wire.Usage, served string) {
	sw := wire.NewSSEWriter(w)
	sw.Array = c.proto == wire.Gemini && !c.geminiSSE
	sw.Wrote = func() { c.ttft = g.now().Sub(c.start) }
	enc := client.NewEncoder(sw, cl)
	for _, ev := range evs {
		if enc.Write(ev) != nil {
			break
		}
	}
	sw.Close()
	g.record(c, http.StatusOK, u, served, "")
}
