package gateway

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/wire"
	"github.com/jorben/birdie/pkg/api"
)

func prov(id string, enabled bool, models ...string) *provider.Provider {
	p := &provider.Provider{ID: id, Enabled: enabled}
	for _, m := range models {
		disabled := strings.HasPrefix(m, "-")
		p.Models = append(p.Models, provider.Model{ID: strings.TrimPrefix(m, "-"), Listed: true, Disabled: disabled})
	}
	return p
}

// §7.2 的解析顺序和拆分规则。
func TestResolve(t *testing.T) {
	ps := []*provider.Provider{
		prov("deepseek", true, "deepseek-v4-pro", "-deepseek-old"),
		prov("openrouter", true, "anthropic/claude-x"),
		prov("ollama", true, "qwen3:8b", "odd:low"),
		prov("second", true, "deepseek-v4-pro", "only-here"),
		prov("off", false, "m"),
	}
	cases := []struct {
		name, provider, model, effort string
		status                        int
	}{
		{"deepseek/deepseek-v4-pro", "deepseek", "deepseek-v4-pro", "", 0},
		{"deepseek/brand-new-model", "deepseek", "brand-new-model", "", 0}, // 列表里没有：原样交给上游
		{"deepseek/deepseek-old", "", "", "", 404},                         // 手动禁用
		{"openrouter/anthropic/claude-x", "openrouter", "anthropic/claude-x", "", 0},
		{"ollama/qwen3:8b", "ollama", "qwen3:8b", "", 0}, // : 后面不是档位，属于模型名
		{"ollama/odd:low", "ollama", "odd:low", "", 0},   // 完全匹配优先于档位后缀
		{"deepseek/deepseek-v4-pro:high", "deepseek", "deepseek-v4-pro", "high", 0},
		{"deepseek/deepseek-v4-pro:off", "deepseek", "deepseek-v4-pro", "none", 0},
		{"only-here", "second", "only-here", "", 0}, // 裸名：只有一个提供
		{"only-here:low", "second", "only-here", "low", 0},
		{"nobody-has-this", "", "", "", 404},
		{"off/m", "", "", "", 404},
		{"m", "", "", "", 404}, // 停用的 provider 不参与裸名查找
	}
	for _, c := range cases {
		res, e := resolve(ps, nil, c.name)
		if c.status != 0 {
			if e == nil || e.Status != c.status {
				t.Errorf("%s: want %d, got %+v %v", c.name, c.status, res, e)
			}
			continue
		}
		if e != nil || len(res.targets) != 1 || res.kind != kindProvider {
			t.Errorf("%s: got %+v %v", c.name, res, e)
			continue
		}
		r := res.targets[0]
		if r.p.ID != c.provider || r.model != c.model || r.effort != c.effort || r.canonical != c.provider+"/"+c.model || res.name != r.canonical {
			t.Errorf("%s: got %+v %v", c.name, r, e)
		}
	}
	// 裸名有多个 provider 提供：等同 auto/<model>，按 provider 的顺序
	for _, name := range []string{"deepseek-v4-pro", "auto/deepseek-v4-pro", "deepseek-v4-pro:high"} {
		res, e := resolve(ps, nil, name)
		if e != nil || res.kind != kindAuto || res.name != "auto/deepseek-v4-pro" || len(res.targets) != 2 ||
			res.targets[0].p.ID != "deepseek" || res.targets[1].p.ID != "second" {
			t.Errorf("%s: %+v %v", name, res, e)
		}
	}
	if res, _ := resolve(ps, nil, "deepseek-v4-pro:high"); res.targets[0].effort != "high" {
		t.Errorf("auto effort %+v", res.targets)
	}
	if _, e := resolve(ps, nil, "auto/nobody-has-this"); e == nil || e.Status != 404 {
		t.Errorf("auto unknown: %v", e)
	}
}

// 认证、模型限制、找不到模型：错误按请求的协议返回对应的形状。
func TestErrorsInClientShape(t *testing.T) {
	e := newEnv(t)
	shapes := map[string]func(map[string]any) bool{
		"chat": func(m map[string]any) bool {
			return get(m, "error", "message") != nil && get(m, "error", "type") != nil
		},
		"responses": func(m map[string]any) bool { return get(m, "error", "message") != nil },
		"anthropic": func(m map[string]any) bool { return m["type"] == "error" && get(m, "error", "type") != nil },
		"gemini":    func(m map[string]any) bool { return get(m, "error", "status") != nil && get(m, "error", "code") != nil },
	}
	key := e.key
	for _, proto := range protos {
		e.key = "bk-wrong"
		status, body, _ := e.do(proto, "up-chat/up-model", false, firstRequest(proto, "up-chat/up-model", false))
		if status != 401 || !shapes[proto](mustMap(t, body)) {
			t.Errorf("%s 401: %d %s", proto, status, body)
		}
		e.key = key
		status, body, _ = e.do(proto, "nope/none", false, firstRequest(proto, "nope/none", false))
		if status != 404 || !shapes[proto](mustMap(t, body)) || !strings.Contains(body, "nope/none") {
			t.Errorf("%s 404: %d %s", proto, status, body)
		}
	}
	// 上游的错误：状态码不变，消息取上游的原文；转换时按客户端协议的形状
	e.up.failStatus, e.up.failBody = 429, `{"error":{"message":"slow down","type":"rate_limit"}}`
	for _, proto := range protos {
		status, body, hdr := e.do(proto, "up-anthropic/up-model", false, firstRequest(proto, "up-anthropic/up-model", false))
		// Anthropic 客户端直连 Anthropic 上游是原样转发，错误体是上游的原文
		if status != 429 || !strings.Contains(body, "slow down") || (proto != "anthropic" && !shapes[proto](mustMap(t, body))) {
			t.Errorf("%s upstream 429: %d %s %v", proto, status, body, hdr)
		}
		if rec := e.rec.last(); rec.Status != 429 || !strings.Contains(rec.Error, "slow down") {
			t.Errorf("%s: usage record of the failure %+v", proto, rec)
		}
	}
	e.up.failStatus = 0

	// key 的模型限制按解析后的规范名检查
	_, limited, _ := e.a.Keys.Issue("ah_test", "limited", []string{"up-chat/up-model"})
	e.key = limited
	if status, body, _ := e.do("chat", "up-chat/up-model", false, firstRequest("chat", "up-chat/up-model", false)); status != 200 {
		t.Errorf("allowed model: %d %s", status, body)
	}
	if status, _, _ := e.do("chat", "up-model", false, firstRequest("chat", "up-model", false)); status != 403 && status != 404 {
		t.Errorf("bare name resolving elsewhere: %d", status)
	}
	if status, body, _ := e.do("chat", "up-gemini/up-model", false, firstRequest("chat", "up-gemini/up-model", false)); status != 403 {
		t.Errorf("model outside the key's list: %d %s", status, body)
	}
}

func TestModelsEndpoints(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _ := e.ps.Get("up-chat")
	spec := api.ProviderSpec{ID: "up-chat", Preset: "custom", Endpoints: p.Endpoints, Revision: p.Revision,
		Keys: []api.ProviderKeySpec{{ID: p.Keys[0].ID}}, Models: []api.ProviderModel{{ID: "m-one"}, {ID: "m-two"}}}
	if _, err := e.ps.Update(ctx, "up-chat", spec); err != nil {
		t.Fatal(err)
	}
	_, limited, _ := e.a.Keys.Issue("ah_test", "limited", []string{"up-chat/m-two"})
	get := func(path, key string, hdr map[string]string) map[string]any {
		req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
		return mustMap(t, string(b))
	}
	m := get("/v1/models", e.key, nil)
	if m["object"] != "list" || len(m["data"].([]any)) != 2 || s(get_(m, "data", 0, "id")) != "up-chat/m-one" {
		t.Fatalf("openai shape %v", m)
	}
	if m := get("/models", limited, nil); len(m["data"].([]any)) != 1 || s(get_(m, "data", 0, "id")) != "up-chat/m-two" {
		t.Fatalf("filtered by the key: %v", m)
	}
	if m := get("/v1/models", e.key, map[string]string{"anthropic-version": "2023-06-01"}); get_(m, "data", 0, "type") != "model" || m["has_more"] != false {
		t.Fatalf("anthropic shape %v", m)
	}
	if m := get("/v1beta/models", e.key, nil); s(get_(m, "models", 0, "name")) != "models/up-chat/m-one" {
		t.Fatalf("gemini shape %v", m)
	}
	if m := get("/v1/models/up-chat/m-two", e.key, nil); m["id"] != "up-chat/m-two" {
		t.Fatalf("one model %v", m)
	}
}

func get_(m any, path ...any) any { return get(m, path...) }

func TestCountTokens(t *testing.T) {
	e := newEnv(t)
	body := `{"model":"%s","messages":[{"role":"user","content":"` + strings.Repeat("hello world ", 300) + `"}]}`
	post := func(model string) (int, map[string]any) {
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/messages/count_tokens", strings.NewReader(strings.Replace(body, "%s", model, 1)))
		req.Header.Set("x-api-key", e.key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, mustMap(t, string(b))
	}
	// 上游不是 Anthropic 协议：估算
	status, m := post("up-chat/up-model")
	if n := num(m["input_tokens"]); status != 200 || n < 800 || n > 2000 {
		t.Fatalf("estimate: %d %v", status, m)
	}
	// Anthropic 协议的上游：转发（假上游的 /v1/messages/count_tokens 当成普通请求记下）
	status, _ = post("up-anthropic/up-model")
	if status != 200 || !strings.HasSuffix(s(e.up.last("anthropic")["__path"]), "/v1/messages/count_tokens") || e.up.last("anthropic")["model"] != "up-model" {
		t.Fatalf("forward: %d %v", status, e.up.last("anthropic"))
	}
	// Gemini 的 countTokens
	req, _ := http.NewRequest("POST", e.srv.URL+"/v1beta/models/up-chat/up-model:countTokens", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"hello there"}]}]}`))
	req.Header.Set("x-goog-api-key", e.key)
	resp, _ := http.DefaultClient.Do(req)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || num(mustMap(t, string(b))["totalTokens"]) < 1 {
		t.Fatalf("gemini countTokens %d %s", resp.StatusCode, b)
	}
}

// 模型名后缀的推理档位覆盖请求里的；原样转发时写进对应的字段。
func TestEffortSuffix(t *testing.T) {
	e := newEnv(t)
	e.do("chat", "up-chat/up-model:low", false, firstRequest("chat", "up-chat/up-model:low", false))
	if req := e.up.last("chat"); req["reasoning_effort"] != "low" || req["model"] != "up-model" {
		t.Fatalf("chat passthrough: %v %v", req["reasoning_effort"], req["model"])
	}
	e.do("chat", "up-anthropic/up-model:medium", false, firstRequest("chat", "up-anthropic/up-model:medium", false))
	if b := get(e.up.last("anthropic"), "thinking", "budget_tokens"); num(b) != 8192 {
		t.Fatalf("anthropic budget %v", b)
	}
	e.do("anthropic", "up-gemini/up-model:none", false, firstRequest("anthropic", "up-gemini/up-model:none", false))
	if b := get(e.up.last("gemini"), "generationConfig", "thinkingConfig", "thinkingBudget"); b == nil || num(b) != 0 {
		t.Fatalf("gemini budget %v", b)
	}
}

func TestPreviousResponseIDNeedsResponsesUpstream(t *testing.T) {
	e := newEnv(t)
	body := `{"model":"up-chat/up-model","previous_response_id":"resp_abc","input":"next"}`
	status, out, _ := e.do("responses", "up-chat/up-model", false, body)
	if status != 400 || !strings.Contains(out, "previous_response_id") {
		t.Fatalf("%d %s", status, out)
	}
	// Responses 上游：原样转发
	body = `{"model":"up-responses/up-model","previous_response_id":"resp_abc","input":"next"}`
	if status, out, _ := e.do("responses", "up-responses/up-model", false, body); status != 200 {
		t.Fatalf("passthrough %d %s", status, out)
	}
	if e.up.last("responses")["previous_response_id"] != "resp_abc" {
		t.Fatal("previous_response_id not forwarded")
	}
}

// Codex 的自由格式工具（apply_patch）：发给别的协议时是只有 input 参数的函数，调用写回
// custom_tool_call，下一轮的 custom_tool_call_output 变回工具结果。
func TestCustomToolRoundTrip(t *testing.T) {
	e := newEnv(t)
	req := map[string]any{"model": "up-chat/up-model", "input": "patch it",
		"tools": []any{map[string]any{"type": "custom", "name": "get_weather", "description": "freeform", "format": map[string]any{"type": "grammar"}}}}
	b, _ := json.Marshal(req)
	status, body, _ := e.do("responses", "up-chat/up-model", false, string(b))
	if status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	if schema := get(e.up.last("chat"), "tools", 0, "function", "parameters", "properties", "input"); schema == nil {
		t.Fatalf("custom tool not sent as a function with input: %v", e.up.last("chat")["tools"])
	}
	var call map[string]any
	for _, it := range mustMap(t, body)["output"].([]any) {
		if m := it.(map[string]any); m["type"] == "custom_tool_call" {
			call = m
		}
	}
	// 假上游的参数是 {"city":"Paris"}，不是 {"input":…}：原样作为 input 文本
	if call == nil || call["name"] != "get_weather" || !strings.Contains(s(call["input"]), "Paris") {
		t.Fatalf("no custom_tool_call: %s", body)
	}
	req["input"] = []any{map[string]any{"role": "user", "content": "patch it"}, call,
		map[string]any{"type": "custom_tool_call_output", "call_id": call["call_id"], "output": "Sunny, 22C"}}
	b, _ = json.Marshal(req)
	if status, body, _ := e.do("responses", "up-chat/up-model", false, string(b)); status != 200 {
		t.Fatalf("turn 2 %d %s", status, body)
	}
	up := e.up.last("chat")
	msgs := up["messages"].([]any)
	last := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "tool" || last["content"] != "Sunny, 22C" || last["tool_call_id"] != call["call_id"] {
		t.Fatalf("custom tool output: %v", msgs)
	}
}

// Gemini 的 streamGenerateContent 不带 alt=sse：回复是 JSON 数组流。
func TestGeminiArrayStream(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("POST", e.srv.URL+"/v1beta/models/up-anthropic/up-model:streamGenerateContent",
		strings.NewReader(firstRequest("gemini", "", true)))
	req.Header.Set("x-goog-api-key", e.key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var arr []map[string]any
	if err := json.Unmarshal(b, &arr); err != nil || len(arr) < 3 {
		t.Fatalf("not a JSON array: %v\n%s", err, b)
	}
	if get(arr[len(arr)-1], "candidates", 0, "finishReason") != "STOP" {
		t.Fatalf("%s", b)
	}
}

func TestCost(t *testing.T) {
	p := catalog.Price{Input: 2, Output: 10, CacheRead: 0.2}
	u := wire.Usage{Input: 1_000_000, Output: 100_000, CacheRead: 500_000}
	// 50 万普通输入 × 2 + 10 万输出 × 10 + 50 万缓存读 × 0.2 = 1 + 1 + 0.1
	if got := Cost(p, u); math.Abs(got-2.1) > 1e-9 {
		t.Fatalf("%v", got)
	}
	// 缓存价格没给时按输入价
	if got := Cost(catalog.Price{Input: 1}, wire.Usage{Input: 1_000_000, CacheWrite: 1_000_000}); math.Abs(got-1) > 1e-9 {
		t.Fatalf("%v", got)
	}
}

func TestRequestBody(t *testing.T) {
	e := newEnv(t)
	// zstd 不支持：415
	req, _ := http.NewRequest("POST", e.srv.URL+"/v1/chat/completions", strings.NewReader("x"))
	req.Header.Set("Authorization", "Bearer "+e.key)
	req.Header.Set("Content-Encoding", "zstd")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Fatalf("zstd: %d", resp.StatusCode)
	}
	if status, body, _ := e.do("chat", "", false, `{"messages":[]}`); status != 400 || !strings.Contains(body, "model") {
		t.Fatalf("no model: %d %s", status, body)
	}
}

// 模型限制覆盖每一种写法（docs/m1/03-lessons.md §6 第 3 条；auto/、group/ 等 W7）。
func TestKeyModelLimitEveryForm(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, _ := e.ps.Get("up-chat")
	spec := api.ProviderSpec{ID: "up-chat", Preset: "custom", Endpoints: p.Endpoints, Revision: p.Revision,
		Keys: []api.ProviderKeySpec{{ID: p.Keys[0].ID}}, Models: []api.ProviderModel{{ID: "listed-ok"}, {ID: "listed-no"}}}
	if _, err := e.ps.Update(ctx, "up-chat", spec); err != nil {
		t.Fatal(err)
	}
	_, limited, _ := e.a.Keys.Issue("ah_test", "limited", []string{"up-chat/listed-ok"})
	e.key = limited
	cases := map[string]int{
		"up-chat/listed-ok":      200, // 规范名
		"listed-ok":              200, // 裸名，解析成允许的规范名
		"up-chat/listed-ok:high": 200, // 带档位后缀
		"up-chat/listed-no":      403,
		"listed-no":              403,
		"up-chat/not-listed":     403, // 列表里没有、原样透传的模型
	}
	for model, want := range cases {
		if status, body, _ := e.do("chat", model, false, firstRequest("chat", model, false)); status != want {
			t.Errorf("%s: %d, want %d: %s", model, status, want, body)
		}
	}
	for model, want := range map[string]int{"up-chat/listed-ok": 200, "up-chat/listed-no": 403} {
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/messages/count_tokens", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("x-api-key", limited)
		resp, _ := http.DefaultClient.Do(req)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("count_tokens %s: %d", model, resp.StatusCode)
		}
		req, _ = http.NewRequest("POST", e.srv.URL+"/v1beta/models/"+model+":countTokens", strings.NewReader(`{"contents":[{"parts":[{"text":"hi"}]}]}`))
		req.Header.Set("x-goog-api-key", limited)
		resp, _ = http.DefaultClient.Do(req)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("countTokens %s: %d", model, resp.StatusCode)
		}
	}
}

// MB 级的回复，夹着 SSE 注释和心跳（docs/m1/03-lessons.md §6 第 4 条）：经转换的流式和非流式都完整。
func TestLargeReplyWithComments(t *testing.T) {
	big := strings.Repeat("0123456789abcdef", 1<<16) // 1 MB
	e := newEnv(t)
	vendor := httptestServer(t, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		if req["stream"] != true {
			w.Write([]byte(`{"choices":[{"message":{"content":"` + big + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, ": keep-alive\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\""+big[:len(big)/2]+"\"}}]}\n\n")
		io.WriteString(w, ": ping\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\""+big[len(big)/2:]+"\"},\"finish_reason\":\"stop\"}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n")
	})
	if _, err := e.ps.Create(context.Background(), api.ProviderSpec{ID: "big", Preset: "custom", Endpoints: api.Endpoints{Chat: vendor + "/v1"},
		Keys: []api.ProviderKeySpec{{Secret: "sk-big"}}}); err != nil {
		t.Fatal(err)
	}
	for _, stream := range []bool{false, true} {
		for _, client := range []string{"anthropic", "responses", "gemini"} {
			status, body, _ := e.do(client, "big/m", stream, firstRequest(client, "big/m", stream))
			if status != 200 {
				t.Fatalf("%s stream=%v: %d", client, stream, status)
			}
			if r := readReply(t, client, stream, body); r.text != big || r.out != 2 {
				t.Errorf("%s stream=%v: text %d bytes, out %d", client, stream, len(r.text), r.out)
			}
		}
	}
}
