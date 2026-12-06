package gateway

import (
	"net/http"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/wire"
)

// heartbeatEvery：开始输出后，这么久没有新内容就发一次心跳（docs/m1/01-plan.md §7.6）。
var heartbeatEvery = 15 * time.Second

// pulse 包着给客户端的 ResponseWriter：开始输出后，heartbeatEvery 内没有写入就插一个心跳
// （Anthropic 是 event: ping，Chat、Responses 是 SSE 注释 : ping）。每次 Write 都是完整的事件，心跳只会落在
// 事件之间。Gemini 的流不发心跳：JSON 数组流插不了注释；alt=sse 的流里，Antigravity CLI（agy 1.5）
// 碰到注释行就报错结束这一轮（2026-12-06 实测，magpie #934 同样的结论），Google 自己也不发。
type pulse struct {
	w      http.ResponseWriter
	rc     *http.ResponseController
	ping   []byte
	mu     sync.Mutex
	t      *time.Timer
	closed bool
}

func newPulse(w http.ResponseWriter, proto wire.Proto) *pulse {
	p := &pulse{w: w, rc: http.NewResponseController(w)}
	switch {
	case proto == wire.Gemini:
	case proto == wire.Anthropic:
		p.ping = []byte("event: ping\ndata: {\"type\": \"ping\"}\n\n")
	default:
		p.ping = []byte(": ping\n\n")
	}
	return p
}

func (p *pulse) Header() http.Header { return p.w.Header() }

func (p *pulse) WriteHeader(status int) { p.w.WriteHeader(status) }

func (p *pulse) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, err := p.w.Write(b)
	_ = p.rc.Flush()
	p.arm()
	return n, err
}

// Flush 给 http.ResponseController 用（wire.Flush 经它调到这里）。
func (p *pulse) Flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.rc.Flush()
}

func (p *pulse) arm() {
	if p.ping == nil || p.closed {
		return
	}
	if p.t == nil {
		p.t = time.AfterFunc(heartbeatEvery, p.beat)
		return
	}
	p.t.Reset(heartbeatEvery)
}

func (p *pulse) beat() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if _, err := p.w.Write(p.ping); err != nil {
		return
	}
	_ = p.rc.Flush()
	p.t.Reset(heartbeatEvery)
}

// Close 停掉心跳；handler 返回之前必须调用（之后不能再写 ResponseWriter）。
func (p *pulse) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.t != nil {
		p.t.Stop()
	}
}
