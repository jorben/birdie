package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/pkg/api"
)

// keyedVendor 是 Chat 协议的假厂商，按请求里的 key 决定怎么回答。key 写成 sk-<名字>，
// 行为在 behave 里按名字查，测试中途可以改。
type keyedVendor struct {
	mu      sync.Mutex
	behave  map[string]string
	used    []string // 依次用到的 key 名字
	models  []string // 依次收到的模型（和 used 对应）
	release chan struct{}
	srv     *httptest.Server
}

func newKeyedVendor(t *testing.T) *keyedVendor {
	v := &keyedVendor{behave: map[string]string{}, release: make(chan struct{})}
	v.srv = httptest.NewServer(http.HandlerFunc(v.serve))
	t.Cleanup(func() {
		v.mu.Lock()
		select {
		case <-v.release:
		default:
			close(v.release)
		}
		v.mu.Unlock()
		v.srv.Close()
	})
	return v
}

func (v *keyedVendor) set(name, behavior string) {
	v.mu.Lock()
	v.behave[name] = behavior
	v.mu.Unlock()
}

func (v *keyedVendor) usedKeys() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.used...)
}

func (v *keyedVendor) unblock() {
	v.mu.Lock()
	defer v.mu.Unlock()
	select {
	case <-v.release:
	default:
		close(v.release)
	}
}

const okChunk = `{"id":"c","model":"m","choices":[{"index":0,"delta":{"content":"hello"}}]}`

func (v *keyedVendor) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer sk-")
	var req struct {
		Stream bool   `json:"stream"`
		Model  string `json:"model"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	v.mu.Lock()
	v.used = append(v.used, name)
	v.models = append(v.models, req.Model)
	b := v.behave[name]
	release := v.release
	v.mu.Unlock()
	fl := w.(http.Flusher)
	switch b {
	case "429":
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"Rate limit reached for requests per minute"}}`)
	case "500":
		w.WriteHeader(500)
		io.WriteString(w, `{"error":{"message":"internal"}}`)
	case "401":
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	case "402":
		w.WriteHeader(402)
		io.WriteString(w, `{"error":{"message":"Insufficient Balance"}}`)
	case "400":
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"bad request: messages is empty"}}`)
	case "hang":
		<-r.Context().Done()
	case "block":
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		writeOK(w, req.Stream)
	case "slowheaders":
		time.Sleep(400 * time.Millisecond)
		writeOK(w, req.Stream)
	case "cut-before":
		// 200 和流式头都给了，一个数据事件都没有就结束
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		io.WriteString(w, ": keep-alive\n\n")
		fl.Flush()
	case "error-event":
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"error":{"type":"overloaded_error","message":"busy now"}}`+"\n\n")
	case "cut-after":
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+okChunk+"\n\n")
		fl.Flush()
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	case "untyped":
		// 流式回复不带 text/event-stream（ChatGPT 的 Codex 后端就是这样）
		w.Header()["Content-Type"] = nil
		writeOKBody(w)
	case "slow":
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+okChunk+"\n\n")
		fl.Flush()
		time.Sleep(350 * time.Millisecond)
		io.WriteString(w, `data: {"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`+"\n\ndata: [DONE]\n\n")
	default:
		writeOK(w, req.Stream)
	}
}

func writeOKBody(w http.ResponseWriter) {
	io.WriteString(w, "data: "+okChunk+"\n\n")
	io.WriteString(w, `data: {"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`+"\n\ndata: [DONE]\n\n")
}

func writeOK(w http.ResponseWriter, stream bool) {
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, "data: "+okChunk+"\n\n")
	io.WriteString(w, `data: {"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`+"\n\ndata: [DONE]\n\n")
}

// addKeyed 加一个只有 Chat 端点的 provider，keys 是 key 的名字（按顺序）。
func (e *env) addKeyed(t *testing.T, v *keyedVendor, id string, spec api.ProviderSpec, keys ...string) {
	t.Helper()
	spec.ID, spec.Preset, spec.Endpoints = id, "custom", api.Endpoints{Chat: v.srv.URL + "/v1"}
	for _, k := range keys {
		spec.Keys = append(spec.Keys, api.ProviderKeySpec{Name: k, Secret: "sk-" + k})
	}
	if _, err := e.ps.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
}

// 每个请求的对话开头都不同：否则按开头的哈希认成同一个对话，亲和会把它们粘在同一个 key 上
var convo atomic.Int64

func chatBody(model string, stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%v,"messages":[{"role":"user","content":"hi %d"}]}`, model, stream, convo.Add(1))
}

func anthBody(model string, stream bool) string {
	return fmt.Sprintf(`{"model":%q,"stream":%v,"max_tokens":100,"messages":[{"role":"user","content":"hi %d"}]}`, model, stream, convo.Add(1))
}

func (e *env) lastTrace() api.RouteTrace {
	ts := e.gw.Router.Traces.List(1)
	if len(ts) == 0 {
		return api.RouteTrace{}
	}
	return ts[0]
}

func attemptsOf(tr api.RouteTrace) string {
	var parts []string
	for _, a := range tr.Attempts {
		s := fmt.Sprintf("%s:%d", a.KeyName, a.Status)
		if a.Why != "" {
			s += ":" + a.Why
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}

// G4：429 换下一个 key，按 Retry-After 冷却；下一个请求冷却中的 key 排在最后，不再先试它。
func TestFailoverOnRateLimit(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "429")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	for _, stream := range []bool{false, true} {
		status, body, _ := e.do("chat", "p/m", stream, chatBody("p/m", stream))
		if status != 200 || !strings.Contains(body, "hello") {
			t.Fatalf("stream=%v: %d %s", stream, status, body)
		}
	}
	if got := strings.Join(v.usedKeys(), ","); got != "a,b,b" {
		t.Fatalf("keys used %s (a rests after its 429)", got)
	}
	rest, ok := e.gw.Router.Rests.Resting("p/" + keyIDByName(t, e, "p", "a"))
	if !ok || rest.Why != routing.WhyRate || rest.Until.Sub(rest.Since) != 7*time.Second {
		t.Fatalf("rest %+v %v", rest, ok)
	}
	if tr := e.lastTrace(); attemptsOf(tr) != "b:200" {
		t.Fatalf("trace %s", attemptsOf(tr))
	}
	// 两次尝试各记一条用量，共用 routeId
	recs := e.rec.list
	if len(recs) < 3 || recs[0].RouteID != recs[1].RouteID || recs[0].Status != 429 || recs[1].Status != 200 {
		t.Fatalf("usage records %+v", recs)
	}
}

func keyIDByName(t *testing.T, e *env, provider, name string) string {
	p, _ := e.ps.Get(provider)
	for _, k := range p.Keys {
		if k.Name == name {
			return k.ID
		}
	}
	t.Fatalf("no key %s", name)
	return ""
}

// 5xx 先不记冷却：同一请求换了 key 成功了才记（是那个 key 的问题）；所有 key 都失败时一个都不记
// （是上游或请求的问题，docs/m1/03-lessons.md §6 第 5 条）。
func TestServerErrorsRestOnlyWhenAnotherKeyWorks(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "500")
	v.set("c", "500")
	v.set("d", "500")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	e.addKeyed(t, v, "q", api.ProviderSpec{}, "c", "d")
	if status, _, _ := e.do("chat", "p/m", false, chatBody("p/m", false)); status != 200 {
		t.Fatalf("p: %d", status)
	}
	if _, ok := e.gw.Router.Rests.Resting("p/" + keyIDByName(t, e, "p", "a")); !ok {
		t.Fatal("a not rested although b answered")
	}
	status, body, _ := e.do("chat", "q/m", false, chatBody("q/m", false))
	if status != 500 || !strings.Contains(body, "internal") {
		t.Fatalf("q: %d %s", status, body)
	}
	for _, k := range []string{"c", "d"} {
		if _, ok := e.gw.Router.Rests.Resting("q/" + keyIDByName(t, e, "q", k)); ok {
			t.Fatalf("%s rested although every key failed", k)
		}
	}
	if tr := e.lastTrace(); attemptsOf(tr) != "c:500:server d:500:server" || tr.Status != 500 {
		t.Fatalf("trace %s %d", attemptsOf(tr), tr.Status)
	}
}

// 认证失败、余额不足走冷却阶梯：30m → 2h → …；成功一次清零。冷却中的 key 在其他都失败时仍会尝试。
func TestRestLadder(t *testing.T) {
	e := newEnv(t)
	now := time.Now()
	e.gw.Router.Rests.SetClock(func() time.Time { return now })
	v := newKeyedVendor(t)
	v.set("a", "401")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	key := "p/" + keyIDByName(t, e, "p", "a")
	e.do("chat", "p/m", false, chatBody("p/m", false))
	r, _ := e.gw.Router.Rests.Resting(key)
	if r.Why != routing.WhyAuth || r.Rung != 0 || r.Until.Sub(now) != 30*time.Minute {
		t.Fatalf("first %+v", r)
	}
	now = now.Add(31 * time.Minute)
	e.do("chat", "p/m", false, chatBody("p/m", false))
	r, _ = e.gw.Router.Rests.Resting(key)
	if r.Rung != 1 || r.Until.Sub(now) != 2*time.Hour {
		t.Fatalf("second %+v", r)
	}
	// 冷却中还在其他都失败时被尝试：b 也失败了，a 排在最后
	v.set("b", "500")
	v.set("a", "402")
	e.do("chat", "p/m", false, chatBody("p/m", false))
	if tr := e.lastTrace(); attemptsOf(tr) != "b:500:server a:402:credit" || !tr.Attempts[1].Resting {
		t.Fatalf("trace %s", attemptsOf(tr))
	}
	r, _ = e.gw.Router.Rests.Resting(key)
	if r.Why != routing.WhyCredit || r.Rung != 1 {
		t.Fatalf("still resting, same rung: %+v", r)
	}
	v.set("a", "ok")
	v.set("b", "500")
	now = now.Add(3 * time.Hour)
	if status, _, _ := e.do("chat", "p/m", false, chatBody("p/m", false)); status != 200 {
		t.Fatal(status)
	}
	if _, ok := e.gw.Router.Rests.Resting(key); ok {
		t.Fatal("rest not cleared after an answer")
	}
	for _, x := range e.gw.Router.Rests.List() {
		if x.Key == key {
			t.Fatalf("rung kept after an answer: %+v", x)
		}
	}
}

// 请求本身的问题（400）不换候选、不冷却。
func TestInvalidRequestNoFailover(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "400")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	status, body, _ := e.do("anthropic", "p/m", false, anthBody("p/m", false))
	if status != 400 || !strings.Contains(body, "messages is empty") || !strings.Contains(body, `"type":"error"`) {
		t.Fatalf("%d %s", status, body)
	}
	if got := strings.Join(v.usedKeys(), ","); got != "a" {
		t.Fatalf("tried %s", got)
	}
	if len(e.gw.Router.Rests.List()) != 0 {
		t.Fatal("rested on a 400")
	}
}

// holdWriter：流式回复在出第一段内容之前断了、或第一个事件就是错误，都换下一个 key，客户端只看到
// 成功的那一个。原样转发（Chat → Chat）和转换（Anthropic → Chat）都是。
func TestStreamFailoverBeforeOutput(t *testing.T) {
	for _, bad := range []string{"cut-before", "error-event"} {
		for _, client := range []string{"chat", "anthropic"} {
			e := newEnv(t)
			v := newKeyedVendor(t)
			v.set("a", bad)
			e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
			body := chatBody("p/m", true)
			if client == "anthropic" {
				body = anthBody("p/m", true)
			}
			status, out, _ := e.do(client, "p/m", true, body)
			if status != 200 || !strings.Contains(out, "hello") || strings.Contains(out, "busy now") || strings.Contains(out, "error") {
				t.Fatalf("%s/%s: %d %s", bad, client, status, out)
			}
			if got := strings.Join(v.usedKeys(), ","); got != "a,b" {
				t.Fatalf("%s/%s: tried %s", bad, client, got)
			}
			if bad == "error-event" {
				if tr := e.lastTrace(); tr.Attempts[0].Why != routing.WhyOverloaded {
					t.Fatalf("overloaded_error classified as %s", tr.Attempts[0].Why)
				}
			}
		}
	}
}

// 已经开始输出后断流：不能换候选，按协议的错误事件结束流。
func TestStreamCutAfterOutput(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "cut-after")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	status, out, _ := e.do("anthropic", "p/m", true, anthBody("p/m", true))
	if status != 200 || !strings.Contains(out, "hello") || !strings.Contains(out, "event: error") {
		t.Fatalf("%d %s", status, out)
	}
	if got := strings.Join(v.usedKeys(), ","); got != "a" {
		t.Fatalf("tried %s after output had started", got)
	}
	if tr := e.lastTrace(); tr.Status != 502 {
		t.Fatalf("trace %+v", tr)
	}
}

// 首字节前的等待上限：流式请求超过上限返回 504，不再换候选；非流式请求不受它约束。
func TestFirstByteTimeout(t *testing.T) {
	e := newEnv(t)
	e.gw.FirstByteTimeout = 300 * time.Millisecond
	v := newKeyedVendor(t)
	v.set("a", "hang")
	v.set("c", "slowheaders")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	e.addKeyed(t, v, "q", api.ProviderSpec{}, "c")
	start := time.Now()
	status, body, _ := e.do("anthropic", "p/m", true, anthBody("p/m", true))
	if status != 504 || !strings.Contains(body, "first byte") || time.Since(start) > 3*time.Second {
		t.Fatalf("%d %s after %v", status, body, time.Since(start))
	}
	if got := strings.Join(v.usedKeys(), ","); got != "a" {
		t.Fatalf("tried %s after the deadline", got)
	}
	if tr := e.lastTrace(); tr.Status != 504 || tr.Attempts[0].Why != routing.WhyTimeout {
		t.Fatalf("trace %+v", tr)
	}
	if status, _, _ := e.do("chat", "q/m", false, chatBody("q/m", false)); status != 200 {
		t.Fatalf("non-stream limited: %d", status)
	}
}

// 开始输出后上游停顿超过心跳间隔：Chat 发 SSE 注释，Anthropic 发 event: ping；Gemini（alt=sse）
// 什么都不发，agy 碰到注释行会报错。
func TestHeartbeat(t *testing.T) {
	old := heartbeatEvery
	heartbeatEvery = 100 * time.Millisecond
	t.Cleanup(func() { heartbeatEvery = old })
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "slow")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a")
	_, out, hdr := e.do("chat", "p/m", true, chatBody("p/m", true))
	if !strings.Contains(out, ": ping\n\n") || hdr.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("chat: %q %v", out, hdr)
	}
	_, out, _ = e.do("anthropic", "p/m", true, anthBody("p/m", true))
	if !strings.Contains(out, "event: ping") || !strings.Contains(out, "message_stop") {
		t.Fatalf("anthropic: %q", out)
	}
	_, out, _ = e.do("gemini", "p/m", true, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	if strings.Contains(out, "ping") || !strings.Contains(out, "finishReason") {
		t.Fatalf("gemini: %q", out)
	}
}

// rotate 每个请求从下一个 key 开始；带会话标识的请求粘在同一个 key 上（亲和）。
func TestRotateAndAffinity(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	e.addKeyed(t, v, "p", api.ProviderSpec{Routing: "rotate"}, "a", "b", "c")
	for i := 0; i < 3; i++ {
		e.do("chat", "p/m", false, chatBody("p/m", false))
	}
	if got := strings.Join(v.usedKeys(), ","); got != "a,b,c" {
		t.Fatalf("rotate %s", got)
	}
	send := func(session string) string {
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/chat/completions", strings.NewReader(chatBody("p/m", false)))
		req.Header.Set("Authorization", "Bearer "+e.key)
		req.Header.Set("X-Birdie-Session", session)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		used := v.usedKeys()
		return used[len(used)-1]
	}
	first := send("s1")
	for i := 0; i < 4; i++ {
		if got := send("s1"); got != first {
			t.Fatalf("session s1 moved from %s to %s", first, got)
		}
	}
	if e.lastTrace().Affinity != "kept" {
		t.Fatal("trace doesn't say affinity kept it")
	}
	// 亲和的 key 冷却了：换别的，之后粘在新的上
	v.set(first, "429")
	second := send("s1")
	if second == first || send("s1") != second {
		t.Fatalf("after %s rested: %s", first, second)
	}
}

// 每个 key 的并发上限：满了在它上面排队，最多等 queueWait，等不到返回 429；smart 先选空闲的 key。
func TestConcurrencyAndQueue(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "block")
	e.addKeyed(t, v, "p", api.ProviderSpec{MaxConcurrency: 1, QueueWait: "200ms"}, "a")
	done := make(chan int, 1)
	go func() {
		status, _, _ := e.do("chat", "p/m", false, chatBody("p/m", false))
		done <- status
	}()
	waitFor(t, func() bool { return e.gw.Router.Limiter.Snapshot().InFlight == 1 })
	status, body, hdr := e.do("chat", "p/m", false, chatBody("p/m", false))
	if status != 429 || !strings.Contains(body, "concurrency limit") || hdr.Get("Retry-After") == "" {
		t.Fatalf("queue timeout: %d %s", status, body)
	}
	// 排队等到了位置
	go func() {
		time.Sleep(50 * time.Millisecond)
		v.unblock()
	}()
	if status := <-done; status != 200 {
		t.Fatalf("first request %d", status)
	}

	// smart：a 上有一个进行中的请求，新请求先给 b
	e2 := newEnv(t)
	v2 := newKeyedVendor(t)
	v2.set("a", "block")
	e2.addKeyed(t, v2, "s", api.ProviderSpec{Routing: "smart"}, "a", "b")
	go e2.do("chat", "s/m", false, chatBody("s/m", false))
	waitFor(t, func() bool { return e2.gw.Router.Limiter.Snapshot().InFlight == 1 })
	v2.set("a", "ok")
	e2.do("chat", "s/m", false, chatBody("s/m", false))
	if used := v2.usedKeys(); used[len(used)-1] != "b" {
		t.Fatalf("smart picked %v", used)
	}
	snap := e2.gw.Router.Limiter.Snapshot()
	if snap.InFlight != 1 || len(snap.Keys) != 1 || snap.Keys[0].Provider != "s" {
		t.Fatalf("snapshot %+v", snap)
	}
	v2.unblock()
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

// 请求体停在半路：bodyIdle 内一个字节都没有就中止，返回 408。
func TestRequestBodyStall(t *testing.T) {
	old := bodyIdle
	bodyIdle = 200 * time.Millisecond
	t.Cleanup(func() { bodyIdle = old })
	e := newEnv(t)
	conn, err := net.Dial("tcp", strings.TrimPrefix(e.srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{\"model\":", e.key)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 408 || !strings.Contains(string(b), "stopped arriving") {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
}

func (v *keyedVendor) usedModels() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.models...)
}

// 上游的流式回复没有 text/event-stream：按开头认出 SSE，原样转发时读到用量，转换时照常转换。
func TestUntypedEventStream(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "untyped")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a")
	status, body, hdr := e.do("chat", "p/m", true, chatBody("p/m", true))
	if status != 200 || !strings.Contains(body, "hello") || !strings.HasPrefix(hdr.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("passthrough: %d %v %s", status, hdr, body)
	}
	if rec := e.rec.last(); rec.In != 3 || rec.Out != 1 {
		t.Fatalf("usage not read: %+v", rec)
	}
	status, body, _ = e.do("anthropic", "p/m", true, anthBody("p/m", true))
	if status != 200 || !strings.Contains(body, "hello") || !strings.Contains(body, "message_stop") {
		t.Fatalf("converted: %d %s", status, body)
	}
}

// 原样转发的流：结束标记之后上游不关连接（magpie 的 Responses 流就会挂着），客户端收完就断开；
// 这次请求按成功记，不是 499。
func TestPassthroughEndsAtEndMarker(t *testing.T) {
	e := newEnv(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	srv := httptestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"output\":[]}}\n\n")
		io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"status\":\"completed\",\"output\":[],\"usage\":{\"input_tokens\":4,\"output_tokens\":2}}}\n\n")
		w.(http.Flusher).Flush()
		select { // 上游不关连接
		case <-hold:
		case <-r.Context().Done():
		}
	})
	if _, err := e.ps.Create(context.Background(), api.ProviderSpec{ID: "hang", Preset: "custom", Endpoints: api.Endpoints{Responses: srv + "/v1"},
		Keys: []api.ProviderKeySpec{{Secret: "sk-x"}}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		e.do("responses", "hang/m", true, `{"model":"hang/m","stream":true,"input":"hi"}`)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("birdie kept the client waiting after response.completed")
	}
	waitFor(t, func() bool { return e.rec.last().Provider == "hang" })
	if rec := e.rec.last(); rec.Status != 200 || rec.In != 4 {
		t.Fatalf("usage %+v", rec)
	}
}
