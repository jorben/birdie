package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/internal/daemon/wire"
	"github.com/jorben/birdie/pkg/api"
)

// errFirstByte 是首字节前的等待上限到了（docs/m1/01-plan.md §7.6）。
var errFirstByte = errors.New("first byte timeout")

// outcome 是一次尝试的结果。
type outcome struct {
	ok bool
	// committed：已经向客户端写出了内容（之后的失败只能按协议的错误事件结束流，不能换候选）
	committed bool
	failure   routing.Failure
	// 失败时给客户端的回复：原样转发时是上游的状态码和原文（raw 不为 nil），否则是 err
	rawStatus int
	raw       []byte
	rawHeader http.Header
	err       *wire.Error
	ttft      time.Duration
}

// failed 造一个还没写出内容的失败结果。
func failed(f routing.Failure, e *wire.Error) outcome {
	return outcome{failure: f, err: e}
}

// prepared 是在候选之间不变的东西：上游请求体、地址、转换用的 codec。
type prepared struct {
	body   []byte
	url    string
	req    *wire.Request // 转换时
	t      wire.Target
	client wire.Codec
	up     wire.Codec
	cl     wire.Client
	notes  []string
}

// candidates 是每个目标的每个可用 key 一个候选（目标按顺序，key 按 provider 里的顺序）；本地模型
// 没有 key 时一个空 key 的候选。
func candidates(targets []route) []routing.Cand {
	var out []routing.Cand
	for ti, t := range targets {
		p := t.p
		n := 0
		for _, k := range p.Keys {
			if k.Usable() {
				out = append(out, routing.Cand{Key: routing.CandKey(p.ID, k.ID), Provider: p.ID, KeyID: k.ID, KeyName: k.Name,
					Index: len(out), Target: ti, Model: t.canonical})
				n++
			}
		}
		if n == 0 && len(p.Keys) == 0 && p.Plugin == "" {
			out = append(out, routing.Cand{Key: routing.CandKey(p.ID, ""), Provider: p.ID, Index: len(out), Target: ti, Model: t.canonical})
		}
	}
	return out
}

func keyOf(p *provider.Provider, id string) provider.Key {
	for _, k := range p.Keys {
		if k.ID == id {
			return k
		}
	}
	return provider.Key{}
}

func queueWait(p *provider.Provider) time.Duration {
	if d, err := time.ParseDuration(p.QueueWait); err == nil && d > 0 {
		return d
	}
	return routing.DefaultQueueWait
}

// noCandidates 是一个可用的 key 都没有时的错误。
func noCandidates(res resolution) *wire.Error {
	msg := "no member of " + res.name + " has a usable key or account"
	if res.kind == kindProvider {
		p := res.targets[0].p
		msg = "provider " + p.ID + " has no usable key (all disabled or undecryptable)"
		if p.Plugin != "" {
			msg = "plugin " + p.ID + " has no ready account; authorize one (POST /api/v1/accounts/authorize)"
		}
	}
	return &wire.Error{Status: 503, Type: wire.ErrOverloaded, Message: msg}
}

// serve 是一个推理请求的主链路（§7.3）：排候选 → 依次尝试（并发满时排队）→ 记冷却、亲和、trace。
// 路由组和 auto/<model> 的候选是所有成员的所有 key，策略作用在它们全体上；每个成员的上游请求体
// 按需准备一次（不同成员的上游协议可能不同）。
func (g *Gateway) serve(w http.ResponseWriter, r *http.Request, c *call) {
	c.start = g.now()
	c.routeID = "rt_" + randomID()
	if !g.prepare(w, c) {
		return
	}
	res := c.res
	trace := api.RouteTrace{RouteID: c.routeID, T: c.start.UTC(), CallerKeyID: c.key.ID, CallerKeyName: c.key.Name,
		Protocol: string(c.proto), Stream: c.stream, Requested: c.requested,
		Model: res.name, Routing: res.routing, Attempts: []api.RouteAttempt{}}
	if len(res.notes) > 0 {
		trace.Notes = append(trace.Notes, "members skipped: "+strings.Join(res.notes, "; "))
	}
	// 单个目标时先准备请求体：请求本身的问题（JSON 不对等）在尝试之前就报出来
	prepared := map[int]*prepared{}
	if len(res.targets) == 1 {
		pr, e := g.prepareBody(c)
		if e != nil {
			fail(w, c.proto, e)
			return
		}
		prepared[0] = pr
	}

	// 流式请求从收到到开始输出最多等 firstByteTimeout：到了就中止当前的尝试，不再换候选
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	if c.stream && g.FirstByteTimeout > 0 {
		t := time.AfterFunc(g.FirstByteTimeout, func() {
			if !c.committed.Load() {
				cancel(errFirstByte)
			}
		})
		defer t.Stop()
	}

	cands := candidates(res.targets)
	if len(cands) == 0 {
		fail(w, c.proto, noCandidates(res))
		return
	}
	session := routing.SessionID(r.Header, c.body)
	var pinp *routing.Pin
	if pin, ok := g.Router.Affinity.Get(c.key.ID, session); ok {
		pinp = &pin
	}
	ordered, kept := g.Router.Plan(res.pool, res.routing, cands, pinp)
	if kept {
		trace.Affinity = "kept"
	}

	type deferredFail struct {
		cand routing.Cand
		f    routing.Failure
	}
	var deferred []deferredFail
	var last *outcome
	bad := map[int]bool{}   // 请求体准备不了的目标
	noted := map[int]bool{} // 降级说明已经写进 trace 的目标
	remaining := ordered
	for len(remaining) > 0 {
		remaining = slices.DeleteFunc(remaining, func(cd routing.Cand) bool { return bad[cd.Target] })
		if len(remaining) == 0 {
			break
		}
		// 先找有空位的候选；都满时在排第一的那个上排队
		idx, release := -1, func() {}
		for i, cand := range remaining {
			if rel, ok := g.Router.Limiter.TryAcquire(cand.Key, res.targets[cand.Target].p.MaxConcurrency); ok {
				idx, release = i, rel
				break
			}
		}
		var queued time.Duration
		if idx < 0 {
			first := remaining[0]
			fp := res.targets[first.Target].p
			qs := g.now()
			rel, err := g.Router.Limiter.Acquire(ctx, first.Key, fp.MaxConcurrency, fp.QueueLimit, queueWait(fp))
			queued = g.now().Sub(qs)
			if err != nil {
				if ctx.Err() == nil {
					o := failed(routing.Failure{Why: routing.WhyBusy, Status: 429},
						&wire.Error{Status: 429, Type: wire.ErrRateLimit, Message: "every key of " + res.name + " is at its concurrency limit; retry shortly"})
					last = &o
					trace.Attempts = append(trace.Attempts, api.RouteAttempt{Provider: fp.ID, KeyID: first.KeyID, KeyName: first.KeyName,
						Model: first.Model, QueuedMs: queued.Milliseconds(), Status: 429, Why: routing.WhyBusy})
				}
				break
			}
			idx, release = 0, rel
		}
		cand := remaining[idx]
		remaining = append(remaining[:idx:idx], remaining[idx+1:]...)
		c.use(res.targets[cand.Target])
		p := c.rt.p
		pr, ok := prepared[cand.Target]
		if !ok {
			var e *wire.Error
			if pr, e = g.prepareBody(c); e != nil {
				// 这个成员接不了这个请求（例如 previous_response_id 要原样转发到 Responses 上游）：跳过它
				release()
				bad[cand.Target] = true
				o := failed(routing.Failure{Why: routing.WhyInvalid, Status: e.Status, Message: e.Message}, e)
				last = &o
				trace.Attempts = append(trace.Attempts, api.RouteAttempt{Provider: p.ID, Model: cand.Model, Status: e.Status, Why: routing.WhyInvalid, Error: e.Message})
				continue
			}
			prepared[cand.Target] = pr
		}
		if !noted[cand.Target] {
			noted[cand.Target] = true
			trace.Notes = append(trace.Notes, pr.notes...)
		}
		trace.UpstreamProtocol = string(c.up)
		c.pkey = keyOf(p, cand.KeyID)
		as := g.now()
		o := g.attempt(ctx, w, r, c, pr)
		release()
		att := api.RouteAttempt{Provider: p.ID, KeyID: cand.KeyID, KeyName: cand.KeyName, Model: cand.Model, Resting: cand.Resting,
			QueuedMs: queued.Milliseconds(), LatencyMs: g.now().Sub(as).Milliseconds()}
		if o.ok {
			att.Status = http.StatusOK
			trace.Attempts = append(trace.Attempts, att)
			g.Router.Rests.Clear(cand.Key)
			g.Router.Done(cand.Key, true, o.ttft)
			g.Router.Affinity.Set(c.key.ID, session, p.ID, cand.KeyID, cand.Model)
			// 先失败的候选在这个请求里换了 key 就成功了：是它们自己的问题，记冷却
			for _, d := range deferred {
				g.Router.Rests.Fail(d.cand.Key, d.cand.Provider, d.cand.KeyID, d.f)
			}
			trace.Status, trace.TTFTMs = http.StatusOK, o.ttft.Milliseconds()
			g.finishTrace(c, &trace)
			return
		}
		att.Status, att.Why, att.Error = o.failure.Status, o.failure.Why, o.failure.Message
		trace.Attempts = append(trace.Attempts, att)
		if o.failure.Why != routing.WhyCanceled && o.failure.Why != routing.WhyTimeout {
			g.Router.Done(cand.Key, false, 0)
		}
		if o.committed {
			trace.Status, trace.Error = o.failure.Status, o.failure.Message
			g.finishTrace(c, &trace)
			return
		}
		switch {
		case o.failure.KeySpecific():
			g.Router.Rests.Fail(cand.Key, cand.Provider, cand.KeyID, o.failure)
		case o.failure.Deferred():
			deferred = append(deferred, deferredFail{cand, o.failure})
		}
		last = &o
		if !o.failure.Failover() || ctx.Err() != nil {
			break
		}
	}

	// 全部失败
	switch {
	case context.Cause(ctx) == errFirstByte:
		e := &wire.Error{Status: 504, Type: wire.ErrTimeout, Message: "no reply started within " + g.FirstByteTimeout.String() + " (first byte timeout)"}
		fail(w, c.proto, e)
		trace.Status, trace.Error = e.Status, e.Message
	case r.Context().Err() != nil:
		trace.Status, trace.Error = 499, "client went away"
	case last == nil:
		fail(w, c.proto, &wire.Error{Status: 502, Type: wire.ErrUpstream, Message: "no candidate was tried"})
		trace.Status = 502
	default:
		writeFailure(w, c.proto, last)
		trace.Status, trace.Error = last.failure.Status, last.failure.Message
	}
	g.finishTrace(c, &trace)
}

// writeFailure 把最后一次失败写给客户端：原样转发时是上游的原文，否则是客户端协议形状的错误。
func writeFailure(w http.ResponseWriter, proto wire.Proto, o *outcome) {
	if o.failure.Why == routing.WhyRate || o.failure.Why == routing.WhyBusy {
		ra := "1"
		if o.failure.RetryAfter > 0 {
			ra = strconv.Itoa(int(o.failure.RetryAfter.Seconds() + 0.999))
		}
		w.Header().Set("Retry-After", ra)
	}
	if o.raw != nil {
		copyHeader(w.Header(), o.rawHeader, "Content-Type")
		w.WriteHeader(o.rawStatus)
		_, _ = w.Write(o.raw)
		return
	}
	e := o.err
	if e == nil {
		e = &wire.Error{Status: o.failure.Status, Type: wire.TypeForStatus(o.failure.Status), Message: o.failure.Message}
	}
	fail(w, proto, e)
}

func (g *Gateway) finishTrace(c *call, t *api.RouteTrace) {
	t.LatencyMs = g.now().Sub(c.start).Milliseconds()
	t.Notes = append(t.Notes, c.notes...)
	if t.TTFTMs == 0 && c.ttft > 0 {
		t.TTFTMs = c.ttft.Milliseconds()
	}
	g.Router.Traces.Add(*t)
}

// classifyErr 给发请求、读回复时的错误分类：客户端走了、首字节超时、其余算上游失败。
func classifyErr(ctx context.Context, err error, msg string) (routing.Failure, *wire.Error) {
	switch {
	case context.Cause(ctx) == errFirstByte:
		return routing.Failure{Why: routing.WhyTimeout, Status: 504, Message: "first byte timeout"}, &wire.Error{Status: 504, Type: wire.ErrTimeout, Message: "first byte timeout"}
	case ctx.Err() != nil:
		return routing.Failure{Why: routing.WhyCanceled, Status: 499, Message: "client went away"}, &wire.Error{Status: 499, Type: wire.ErrUpstream, Message: "client went away"}
	}
	m := msg + ": " + err.Error()
	return routing.Failure{Why: routing.WhyServer, Status: 502, Message: m}, &wire.Error{Status: 502, Type: wire.ErrUpstream, Message: m}
}

// failureOf 把客户端协议形状的错误（流里的错误事件等）当作上游失败分类。
func failureOf(e *wire.Error) routing.Failure {
	f := routing.Classify(e.Status, []byte(e.Message), "")
	f.Message = e.Message
	return f
}

// committedFlag 是 call 里“已经向客户端写出内容”的标记：首字节计时器在另一个 goroutine 里读它。
type committedFlag = atomic.Bool
