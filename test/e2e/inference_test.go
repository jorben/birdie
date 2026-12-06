package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// chatUpstream 是只有 Chat 协议的假厂商。模型叫 slow 时先发一段，停 1.5 秒再发完（测 birdied stop）；
// 收到第一个请求时把 started 关掉。
func chatUpstream(t *testing.T, started chan struct{}) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"data":[{"id":"fast"},{"id":"slow"}]}`)
			return
		}
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		usage := `"usage":{"prompt_tokens":11,"completion_tokens":2}`
		if !req.Stream {
			io.WriteString(w, `{"id":"c","model":"`+req.Model+`","choices":[{"index":0,"message":{"role":"assistant","content":"hello world"},"finish_reason":"stop"}],`+usage+`}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		fmt.Fprintf(w, "data: %s\n\n", `{"id":"c","model":"`+req.Model+`","choices":[{"index":0,"delta":{"content":"hello "}}]}`)
		fl.Flush()
		if req.Model == "slow" {
			if started != nil {
				close(started)
			}
			time.Sleep(1500 * time.Millisecond)
		}
		fmt.Fprintf(w, "data: %s\n\n", `{"id":"c","choices":[{"index":0,"delta":{"content":"world"},"finish_reason":"stop"}]}`)
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", `{"id":"c","choices":[],`+usage+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// post 发一个推理请求，返回状态码和整个响应体。
func (d *daemon) post(path, key string, hdr map[string]string, body string) (int, string) {
	d.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "http://"+d.rt.Listen+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// 计划 §10 的 e2e 全流程：生成管理 header → 添加 provider → 签发 key → 四种协议各发一次请求 →
// 查用量；GET /keys 的 lastUsedAt；birdied stop 时进行中的推理流正常结束（三个平台）。
func TestInferenceFullFlow(t *testing.T) {
	started := make(chan struct{})
	up := chatUpstream(t, started)
	d := start(t, shortDir(t))
	c := d.addHeader("laptop")
	ctx := context.Background()
	p, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "up", Endpoints: api.Endpoints{Chat: up.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-upstream-key"}}})
	if err != nil || len(p.Models) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	key, err := c.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	if k := findKey(t, c, key.ID); !k.LastUsedAt.IsZero() {
		t.Fatalf("lastUsedAt before any request: %v", k.LastUsedAt)
	}
	before := time.Now().Add(-time.Second)
	requests := []struct {
		path, body string
		hdr        map[string]string
	}{
		{"/v1/chat/completions", `{"model":"up/fast","stream":true,"messages":[{"role":"user","content":"hi"}]}`, nil},
		{"/v1/responses", `{"model":"up/fast","input":"hi"}`, nil},
		{"/v1/messages", `{"model":"up/fast","stream":true,"max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`, map[string]string{"anthropic-version": "2023-06-01"}},
		{"/v1beta/models/up/fast:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, nil},
	}
	for _, rq := range requests {
		status, body := d.post(rq.path, key.Secret, rq.hdr, rq.body)
		if status != 200 || !strings.Contains(body, "world") {
			t.Fatalf("%s: %d %s", rq.path, status, body)
		}
	}
	var recs api.UsageRecords
	for i := 0; i < 50; i++ {
		if recs, err = c.UsageRecords(ctx, client.UsageQuery{Limit: 10}); err == nil && len(recs.Records) == 4 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	protocols := map[string]bool{}
	for _, r := range recs.Records {
		protocols[r.Protocol] = true
		if r.In != 11 || r.Out != 2 || r.Status != 200 || r.Provider != "up" || r.CallerKeyID != key.ID {
			t.Fatalf("usage record %+v", r)
		}
	}
	if len(protocols) != 4 {
		t.Fatalf("usage %+v", recs.Records)
	}
	if strings.Contains(d.log.String(), "sk-upstream-key") || strings.Contains(d.log.String(), key.Secret) {
		t.Fatal("a key reached the log")
	}
	// GET /keys 的 lastUsedAt：用过的 key 有，没用过的没有（docs/m2/01-plan.md §5.8）
	if k := findKey(t, c, key.ID); k.LastUsedAt.Before(before) || k.LastUsedAt.After(time.Now().Add(time.Second)) {
		t.Fatalf("lastUsedAt after requests: %v", k.LastUsedAt)
	}
	idle, err := c.IssueKey(ctx, api.KeyCreate{Name: "idle"})
	if err != nil {
		t.Fatal(err)
	}
	if k := findKey(t, c, idle.ID); !k.LastUsedAt.IsZero() {
		t.Fatalf("an unused key has lastUsedAt %v", k.LastUsedAt)
	}

	// birdied stop 时进行中的推理流正常结束，三个平台一样（Windows 没有 SIGTERM，桌面端靠它停 Daemon）
	type result struct {
		status int
		body   string
	}
	done := make(chan result, 1)
	go func() {
		status, body := d.post("/v1/messages", key.Secret, map[string]string{"anthropic-version": "2023-06-01"},
			`{"model":"up/slow","stream":true,"max_tokens":50,"messages":[{"role":"user","content":"hi"}]}`)
		done <- result{status, body}
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow stream didn't start")
	}
	stopped := make(chan string, 1)
	go func() {
		code, out, errOut := birdied(t, "stop", "--json", "--data-dir", d.dir)
		stopped <- fmt.Sprintf("%d %s%s", code, out, errOut)
	}()
	res := <-done
	if res.status != 200 || !strings.Contains(res.body, "world") || !strings.Contains(res.body, "message_stop") {
		t.Fatalf("stream cut by birdied stop: %d %s", res.status, res.body)
	}
	if err, exited := d.wait(15 * time.Second); !exited || err != nil {
		t.Fatalf("birdied after stop: exited=%v err=%v\n%s", exited, err, d.log.String())
	}
	if got := <-stopped; !strings.HasPrefix(got, "0 ") || !strings.Contains(got, `"stopped": true`) {
		t.Fatalf("birdied stop: %s", got)
	}
}

func findKey(t *testing.T, c *client.Client, id string) api.Key {
	t.Helper()
	keys, err := c.Keys(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if k.ID == id {
			return k
		}
	}
	t.Fatalf("key %s not listed", id)
	return api.Key{}
}
