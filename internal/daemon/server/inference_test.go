package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// chatVendor 是只有 Chat 协议的假厂商：流式回复一句话，带用量。
func chatVendor(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Write([]byte(`{"data":[{"id":"deepseek-v4-pro"}]}`))
			return
		}
		var req struct {
			Stream bool `json:"stream"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			w.Write([]byte(`{"id":"x","model":"deepseek-v4-pro","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, d := range []string{
			`{"id":"x","model":"deepseek-v4-pro","choices":[{"delta":{"content":"hi"}}]}`,
			`{"id":"x","model":"deepseek-v4-pro","choices":[{"delta":{},"finish_reason":"stop"}]}`,
			`{"id":"x","choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`,
			`[DONE]`,
		} {
			io.WriteString(w, "data: "+d+"\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// W5 + W9：管理 API 添加 provider、签发 key，四种协议各发一次请求（经转换的流式请求 token 不为 0），
// 每次尝试一条用量记录、推 SSE，花费按目录价格 × priceRate；汇总按 tz；重启后从账本重建。
func TestInferenceAndUsage(t *testing.T) {
	vendor := chatVendor(t)
	d := start(t, nil, Options{})
	c, _ := d.addHeader(t, "laptop")
	ctx := context.Background()
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "ds", Endpoints: api.Endpoints{Chat: vendor.URL + "/v1"},
		Keys: []api.ProviderKeySpec{{Secret: "sk-vendor-1"}}, PriceRate: 2}); err != nil {
		t.Fatal(err)
	}
	key, err := c.IssueKey(ctx, api.KeyCreate{Name: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	events, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()

	base := "http://" + d.rt.Listen
	requests := []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"ds/deepseek-v4-pro","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"ds/deepseek-v4-pro","stream":true,"max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"ds/deepseek-v4-pro","stream":true,"input":"hi"}`},
		{"/v1beta/models/ds/deepseek-v4-pro:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	}
	for _, rq := range requests {
		req, _ := http.NewRequest("POST", base+rq.path, strings.NewReader(rq.body))
		req.Header.Set("Authorization", "Bearer "+key.Secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(b), "hi") || resp.Header.Get("X-Accel-Buffering") != "no" {
			t.Fatalf("%s: %d %v\n%s", rq.path, resp.StatusCode, resp.Header, b)
		}
	}
	var got []api.UsageRecord
	for len(got) < 4 {
		ev := next(t, events)
		if ev.Type != api.EventUsage {
			continue
		}
		var r api.UsageRecord
		json.Unmarshal(ev.Data, &r)
		got = append(got, r)
	}
	protocols := map[string]bool{}
	for _, r := range got {
		protocols[r.Protocol] = true
		// 兜底目录里 deepseek-v4-pro 有价格；priceRate 2
		if r.In != 1000 || r.Out != 100 || r.Cost == nil || *r.Cost <= 0 || r.CallerKeyID != key.ID || !r.Stream || r.UpstreamProtocol != "chat" {
			t.Fatalf("record %+v", r)
		}
	}
	if len(protocols) != 4 {
		t.Fatalf("protocols %v", protocols)
	}

	// 汇总：按模型、按 key；tz 不认识时 400
	var sum api.UsageSummary
	for i := 0; i < 50; i++ {
		sum, err = c.UsageSummary(ctx, client.UsageQuery{By: []string{"model", "key"}, TZ: "Asia/Shanghai"})
		if !client.IsCode(err, api.CodeUsageIndexing) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || len(sum.Rows) != 1 || sum.Rows[0].Requests != 4 || sum.Rows[0].In != 4000 || sum.Rows[0].KeyName != "claude-code" || sum.Total.Cost <= 0 {
		t.Fatalf("%+v %v", sum, err)
	}
	if _, err := c.UsageSummary(ctx, client.UsageQuery{TZ: "Mars/Olympus"}); !client.IsCode(err, api.CodeInvalidArgument) {
		t.Fatalf("bad tz: %v", err)
	}
	// 偏移也认（本机找不到 IANA 名字的客户端，如 Windows 的桌面端）：和同偏移的 IANA 时区结果一样
	off, err := c.UsageSummary(ctx, client.UsageQuery{By: []string{"day"}, TZ: "+08:00"})
	named, _ := c.UsageSummary(ctx, client.UsageQuery{By: []string{"day"}, TZ: "Asia/Shanghai"})
	if err != nil || len(off.Rows) != len(named.Rows) || off.Rows[0].Day != named.Rows[0].Day || off.Total.Requests != named.Total.Requests {
		t.Fatalf("offset tz: %+v vs %+v (%v)", off, named, err)
	}
	recs, err := c.UsageRecords(ctx, client.UsageQuery{Limit: 3})
	if err != nil || len(recs.Records) != 3 || recs.NextCursor == "" {
		t.Fatalf("%+v %v", recs, err)
	}
	// 测试连接记为探测，不计入汇总
	if _, err := c.TestProvider(ctx, "ds", ""); err != nil {
		t.Fatal(err)
	}
	recs, _ = c.UsageRecords(ctx, client.UsageQuery{Limit: 1})
	if !recs.Records[0].Probe || recs.Records[0].Cost != nil {
		t.Fatalf("probe %+v", recs.Records[0])
	}

	// 重启：汇总从账本重建
	dataDir := d.cfg.DataDir
	d.stop(t)
	d2 := start(t, func(cfg *config.Config) {
		cfg.DataDir = dataDir
		cfg.ControlSocket = filepath.Join(dataDir, "birdied.sock")
	}, Options{})
	c2, _ := d2.addHeader(t, "laptop2")
	for i := 0; i < 50; i++ {
		sum, err = c2.UsageSummary(ctx, client.UsageQuery{})
		if !client.IsCode(err, api.CodeUsageIndexing) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || sum.Total.Requests != 4 {
		t.Fatalf("after restart %+v %v", sum.Total, err)
	}
}

// W6：第一个 key 被限流时换到第二个；冷却、trace、并发经管理 API 可见，SSE 推 route；
// 冷却写进 state/rests.json，重启后还在；DELETE /rests 立即结束冷却。
func TestRoutingThroughAdminAPI(t *testing.T) {
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") == "Bearer sk-limited" {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
			w.Write([]byte(`{"error":{"message":"rate limit per minute"}}`))
			return
		}
		w.Write([]byte(`{"id":"x","model":"m","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`))
	}))
	defer vendor.Close()
	d := start(t, nil, Options{})
	c, _ := d.addHeader(t, "laptop")
	ctx := context.Background()
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "p", Endpoints: api.Endpoints{Chat: vendor.URL + "/v1"},
		Keys: []api.ProviderKeySpec{{Name: "limited", Secret: "sk-limited"}, {Name: "good", Secret: "sk-good"}}}); err != nil {
		t.Fatal(err)
	}
	key, _ := c.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	events, _ := c.Events(ctx, 0)
	defer events.Close()
	req, _ := http.NewRequest("POST", "http://"+d.rt.Listen+"/v1/chat/completions", strings.NewReader(`{"model":"p/m","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key.Secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("%d", resp.StatusCode)
	}
	for {
		ev := next(t, events)
		if ev.Type != api.EventRoute {
			continue
		}
		var tr api.RouteTrace
		json.Unmarshal(ev.Data, &tr)
		if len(tr.Attempts) != 2 || tr.Attempts[0].Why != "rate" || tr.Attempts[1].KeyName != "good" || tr.Status != 200 {
			t.Fatalf("route event %+v", tr)
		}
		break
	}
	routes, err := c.Routes(ctx, 10)
	if err != nil || len(routes) != 1 || routes[0].Requested != "p/m" {
		t.Fatalf("%+v %v", routes, err)
	}
	rests, err := c.Rests(ctx)
	if err != nil || len(rests) != 1 || !rests[0].Active || rests[0].Why != "rate" || rests[0].Provider != "p" {
		t.Fatalf("%+v %v", rests, err)
	}
	if conc, err := c.Concurrency(ctx); err != nil || conc.InFlight != 0 {
		t.Fatalf("%+v %v", conc, err)
	}

	dataDir := d.cfg.DataDir
	d.stop(t)
	if _, err := os.Stat(filepath.Join(dataDir, "state", "rests.json")); err != nil {
		t.Fatal(err)
	}
	d2 := start(t, func(cfg *config.Config) {
		cfg.DataDir = dataDir
		cfg.ControlSocket = filepath.Join(dataDir, "birdied.sock")
	}, Options{})
	c2, _ := d2.addHeader(t, "laptop2")
	rests, _ = c2.Rests(ctx)
	if len(rests) != 1 || !rests[0].Active {
		t.Fatalf("after restart %+v", rests)
	}
	if err := c2.RemoveRest(ctx, rests[0].Key); err != nil {
		t.Fatal(err)
	}
	if rests, _ = c2.Rests(ctx); len(rests) != 0 {
		t.Fatalf("after remove %+v", rests)
	}
	if err := c2.RemoveRest(ctx, "p/none"); !client.IsCode(err, api.CodeNotFound) {
		t.Fatalf("remove unknown: %v", err)
	}
}
