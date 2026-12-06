package routing

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

var quiet = slog.New(slog.DiscardHandler)

func TestClassify(t *testing.T) {
	cases := []struct {
		status int
		body   string
		why    string
	}{
		{401, `{"error":"invalid api key"}`, WhyAuth},
		{403, `{"error":"forbidden"}`, WhyAuth},
		{403, `{"error":"account balance is insufficient"}`, WhyCredit},
		{402, `{}`, WhyCredit},
		{429, `{"error":"Rate limit reached for requests per minute"}`, WhyRate},
		{429, `{"error":"You exceeded your current quota, please check your plan"}`, WhyQuota},
		{429, `{"error":{"code":"insufficient_quota","message":"insufficient balance"}}`, WhyCredit},
		{429, `{}`, WhyRate},
		{529, `{"type":"error","error":{"type":"overloaded_error"}}`, WhyOverloaded},
		{503, `server overloaded`, WhyOverloaded},
		{503, `bad gateway`, WhyServer},
		{500, ``, WhyServer},
		{400, `{"error":"messages is empty"}`, WhyInvalid},
		{404, `{"error":"model not found"}`, WhyInvalid},
	}
	for _, c := range cases {
		if f := Classify(c.status, []byte(c.body), ""); f.Why != c.why {
			t.Errorf("%d %s: %s, want %s", c.status, c.body, f.Why, c.why)
		}
	}
	if f := Classify(429, nil, "12"); f.RetryAfter != 12*time.Second {
		t.Fatalf("retry-after %v", f.RetryAfter)
	}
	if f := Classify(429, nil, time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)); f.RetryAfter < 50*time.Second {
		t.Fatalf("retry-after date %v", f.RetryAfter)
	}
	if !(Failure{Why: WhyRate}).KeySpecific() || (Failure{Why: WhyServer}).KeySpecific() || !(Failure{Why: WhyServer}).Deferred() || (Failure{Why: WhyInvalid}).Failover() {
		t.Fatal("failure kinds")
	}
}

func TestBackoffAndPersistence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", RestsFile)
	r := LoadRests(path, quiet)
	now := time.Now().Truncate(time.Second)
	r.SetClock(func() time.Time { return now })
	// 限流没说 Retry-After：1m、2m、4m……，冷却结束 30 分钟后重新从 1 分钟算
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute}
	for _, w := range want {
		rest := r.Fail("p/k", "p", "k", Failure{Why: WhyRate, Status: 429})
		if d := rest.Until.Sub(now); d != w {
			t.Fatalf("rate backoff %v, want %v", d, w)
		}
		now = rest.Until.Add(time.Second)
	}
	now = now.Add(31 * time.Minute)
	if d := r.Fail("p/k", "p", "k", Failure{Why: WhyRate}).Until.Sub(now); d != time.Minute {
		t.Fatalf("after a quiet half hour %v", d)
	}
	// 5xx：30s 起翻倍，最多 10 分钟
	for i := 0; i < 8; i++ {
		rest := r.Fail("p/s", "p", "s", Failure{Why: WhyServer})
		now = rest.Until
	}
	if rest, _ := r.Resting("p/s"); rest.Key != "" {
		t.Fatal("rest should have just ended")
	}
	if d := r.Fail("p/s", "p", "s", Failure{Why: WhyServer}).Until.Sub(now); d != 10*time.Minute {
		t.Fatalf("server backoff capped at %v", d)
	}
	r.Fail("p/a", "p", "a", Failure{Why: WhyAuth, Status: 401, Message: strings.Repeat("x", 1000)})

	// 重新加载：冷却和阶梯位置都还在
	r2 := LoadRests(path, quiet)
	r2.SetClock(func() time.Time { return now })
	if rest, ok := r2.Resting("p/a"); !ok || rest.Why != WhyAuth || len(rest.Message) > 310 {
		t.Fatalf("after reload %+v %v", rest, ok)
	}
	if !r2.Remove("p/a") || r2.Remove("p/a") {
		t.Fatal("remove")
	}
	// 文件坏了：当作空，不阻止启动
	os.WriteFile(path, []byte("{not json"), 0o600)
	if r3 := LoadRests(path, quiet); len(r3.List()) != 0 {
		t.Fatal("broken file not read as empty")
	}
}

func TestLimiterQueue(t *testing.T) {
	l := NewLimiter()
	rel, ok := l.TryAcquire("k", 1)
	if !ok {
		t.Fatal("first")
	}
	if _, ok := l.TryAcquire("k", 1); ok {
		t.Fatal("over the limit")
	}
	// 排队满了立即返回
	ctx := context.Background()
	got := make(chan error, 1)
	go func() {
		r, err := l.Acquire(ctx, "k", 1, 1, time.Second)
		if r != nil {
			r()
		}
		got <- err
	}()
	for l.Snapshot().Queued != 1 {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := l.Acquire(ctx, "k", 1, 1, time.Second); err != ErrBusy {
		t.Fatalf("queue full: %v", err)
	}
	rel()
	if err := <-got; err != nil {
		t.Fatalf("queued one: %v", err)
	}
	if s := l.Snapshot(); s.InFlight != 0 || s.Queued != 0 {
		t.Fatalf("%+v", s)
	}
	// 没有上限：只计数
	r1, _ := l.TryAcquire("u", 0)
	r2, _ := l.TryAcquire("u", 0)
	if l.InFlight("u") != 2 {
		t.Fatal("count")
	}
	r1()
	r1() // 释放两次只算一次
	r2()
	if l.InFlight("u") != 0 {
		t.Fatal("release")
	}
}

func TestSessionID(t *testing.T) {
	h := http.Header{}
	h.Set("x-claude-code-session-id", "abc")
	h.Set("X-Birdie-Session", "mine")
	if got := SessionID(h, nil); got != "h:abc" {
		t.Fatalf("%s", got)
	}
	turn1 := []byte(`{"system":"be terse","messages":[{"role":"user","content":"first"}]}`)
	turn2 := []byte(`{"system":"be terse","messages":[{"role":"user","content":"first"},{"role":"assistant","content":"ok"},{"role":"user","content":"second"}]}`)
	other := []byte(`{"system":"be terse","messages":[{"role":"user","content":"another"}]}`)
	a, b, c := SessionID(http.Header{}, turn1), SessionID(http.Header{}, turn2), SessionID(http.Header{}, other)
	if a == "" || a != b || a == c {
		t.Fatalf("%s %s %s", a, b, c)
	}
	// Chat 的 system 消息不算第一条用户消息；Responses 的 input 字符串
	chat1 := []byte(`{"messages":[{"role":"system","content":"s"},{"role":"user","content":"q"}]}`)
	chat2 := []byte(`{"messages":[{"role":"system","content":"s"},{"role":"user","content":"q"},{"role":"assistant","content":"a"}]}`)
	if SessionID(http.Header{}, chat1) != SessionID(http.Header{}, chat2) || SessionID(http.Header{}, []byte(`{"input":"x"}`)) == "" {
		t.Fatal("chat / responses")
	}
	if SessionID(http.Header{}, []byte(`{"model":"m"}`)) != "" {
		t.Fatal("no conversation")
	}
}

func TestPlanOrdersRestingLast(t *testing.T) {
	r := NewRouter(LoadRests("", quiet), LoadAffinity("", quiet))
	cands := []Cand{{Key: "p/a", Provider: "p", KeyID: "a"}, {Key: "p/b", Provider: "p", KeyID: "b", Index: 1}, {Key: "p/c", Provider: "p", KeyID: "c", Index: 2}}
	r.Rests.Fail("p/a", "p", "a", Failure{Why: WhyAuth})
	out, kept := r.Plan("p", Order, cands, &Pin{Provider: "p", KeyID: "a"})
	if kept || out[0].KeyID != "b" || out[2].KeyID != "a" || !out[2].Resting {
		t.Fatalf("%+v %v", out, kept) // 亲和的 key 在冷却：不排在最前
	}
	out, kept = r.Plan("p", Order, cands, &Pin{Provider: "p", KeyID: "c"})
	if !kept || out[0].KeyID != "c" {
		t.Fatalf("%+v", out)
	}
	// smart：最近失败多的排后面
	r.Done("p/b", false, 0)
	r.Done("p/c", true, 100*time.Millisecond)
	out, _ = r.Plan("p", Smart, cands, nil)
	if out[0].KeyID != "c" || out[1].KeyID != "b" {
		t.Fatalf("smart %+v", out)
	}
}

func TestTracesRing(t *testing.T) {
	tr := NewTraces(3)
	var seen []string
	tr.OnTrace = func(t api.RouteTrace) { seen = append(seen, t.RouteID) }
	for _, id := range []string{"1", "2", "3", "4"} {
		tr.Add(api.RouteTrace{RouteID: id})
	}
	got := tr.List(10)
	if len(got) != 3 || got[0].RouteID != "4" || got[2].RouteID != "2" || len(seen) != 4 {
		t.Fatalf("%+v", got)
	}
	if len(tr.List(1)) != 1 {
		t.Fatal("limit")
	}
}
