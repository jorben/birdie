package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jorben/birdie/internal/daemon/auth"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/daemon/wire"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

var protos = []string{"chat", "responses", "anthropic", "gemini"}

type records struct {
	mu   sync.Mutex
	list []api.UsageRecord
}

func (r *records) Record(rec api.UsageRecord) {
	r.mu.Lock()
	r.list = append(r.list, rec)
	r.mu.Unlock()
}

func (r *records) last() api.UsageRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.list) == 0 {
		return api.UsageRecord{}
	}
	return r.list[len(r.list)-1]
}

type env struct {
	t     *testing.T
	gw    *Gateway
	srv   *httptest.Server
	up    *fakeUpstream
	upSrv *httptest.Server
	key   string
	rec   *records
	a     *auth.Auth
	ps    *provider.Store
}

// newEnv：一个 Gateway，四个 provider（up-chat、up-responses、up-anthropic、up-gemini）各只有一种协议的端点，
// 都指向同一个假上游。
func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	a, err := auth.Load(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := a.Keys.Issue("ah_test", "agent", nil)
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := store.NewSealer(bytes.Repeat([]byte{7}, store.KeySize))
	log := slog.New(slog.DiscardHandler)
	ps, err := provider.Load(filepath.Join(dir, provider.File), sealer, log)
	if err != nil {
		t.Fatal(err)
	}
	up := newFakeUpstream()
	upSrv := httptest.NewServer(up)
	t.Cleanup(upSrv.Close)
	for _, p := range protos {
		var ep api.Endpoints
		switch p {
		case "chat":
			ep.Chat = upSrv.URL + "/chat/v1"
		case "responses":
			ep.Responses = upSrv.URL + "/resp/v1"
		case "anthropic":
			ep.Anthropic = upSrv.URL + "/anth"
		case "gemini":
			ep.Gemini = upSrv.URL + "/gem/v1beta"
		}
		if _, err := ps.Create(context.Background(), api.ProviderSpec{ID: "up-" + p, Preset: "custom", Endpoints: ep,
			Keys: []api.ProviderKeySpec{{Secret: "sk-upstream-" + p}}}); err != nil {
			t.Fatal(err)
		}
	}
	rec := &records{}
	gw := New(a, ps, nil, rec, nil, log)
	mux := http.NewServeMux()
	gw.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{t: t, gw: gw, srv: srv, up: up, upSrv: upSrv, key: key, rec: rec, a: a, ps: ps}
}

// do 按客户端协议发请求，返回状态码和响应体。
func (e *env) do(proto, model string, stream bool, body string) (int, string, http.Header) {
	e.t.Helper()
	var url string
	switch proto {
	case "chat":
		url = "/v1/chat/completions"
	case "responses":
		url = "/v1/responses"
	case "anthropic":
		url = "/v1/messages"
	case "gemini":
		if stream {
			url = "/v1beta/models/" + model + ":streamGenerateContent?alt=sse"
		} else {
			url = "/v1beta/models/" + model + ":generateContent"
		}
	}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+url, strings.NewReader(body))
	switch proto {
	case "anthropic":
		req.Header.Set("x-api-key", e.key)
		req.Header.Set("anthropic-version", "2023-06-01")
	case "gemini":
		req.Header.Set("x-goog-api-key", e.key)
	default:
		req.Header.Set("Authorization", "Bearer "+e.key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// checkUpstreamTurn1：上游收到的第一轮请求带着模型 id、系统提示、工具和图片。
func checkUpstreamTurn1(t *testing.T, proto string, req map[string]any, stream bool) {
	t.Helper()
	raw, _ := json.Marshal(req)
	if !strings.Contains(string(raw), tinyPNG) {
		t.Errorf("%s upstream: image lost: %s", proto, raw)
	}
	if !strings.Contains(string(raw), "You are terse.") {
		t.Errorf("%s upstream: system prompt lost", proto)
	}
	if !strings.Contains(string(raw), `"get_weather"`) {
		t.Errorf("%s upstream: tool lost", proto)
	}
	switch proto {
	case "chat":
		if req["model"] != "up-model" {
			t.Errorf("chat upstream model %v", req["model"])
		}
		if stream && get(req, "stream_options", "include_usage") != true {
			t.Errorf("chat upstream stream without include_usage: %s", raw)
		}
	case "responses", "anthropic":
		if req["model"] != "up-model" {
			t.Errorf("%s upstream model %v", proto, req["model"])
		}
	case "gemini":
		if !strings.Contains(s(req["__path"]), "/models/up-model:") {
			t.Errorf("gemini upstream path %v", req["__path"])
		}
		if stream && req["__query"] != "alt=sse" {
			t.Errorf("gemini upstream stream query %v", req["__query"])
		}
	}
}

// checkUpstreamTurn2：第二轮请求里上游自己的推理状态原样回来了，工具结果和调用对得上。
func checkUpstreamTurn2(t *testing.T, client, proto string, req map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), "bd1.") {
		t.Errorf("%s upstream got a sealed state it can't read: %s", proto, raw)
	}
	switch proto {
	case "chat":
		var callID, resultID, reasoning string
		for _, mv := range req["messages"].([]any) {
			m := mv.(map[string]any)
			if m["role"] == "assistant" {
				callID = s(get(m, "tool_calls", 0, "id"))
				reasoning = s(m["reasoning_content"])
			}
			if m["role"] == "tool" {
				resultID = s(m["tool_call_id"])
			}
		}
		if callID == "" || callID != resultID {
			t.Errorf("chat upstream: tool call %q, result %q", callID, resultID)
		}
		// Chat 客户端直连 Chat 上游是原样转发：客户端没带回 reasoning_content，就没有
		if client != "chat" && reasoning != "Let me check." {
			t.Errorf("chat upstream: reasoning_content %q not carried back: %s", reasoning, raw)
		}
	case "anthropic":
		var useID, resultID string
		thinkingOK := false
		for _, mv := range req["messages"].([]any) {
			m := mv.(map[string]any)
			blocks, _ := m["content"].([]any)
			for _, bv := range blocks {
				b := bv.(map[string]any)
				switch b["type"] {
				case "tool_use":
					useID = s(b["id"])
				case "tool_result":
					resultID = s(b["tool_use_id"])
				case "thinking":
					thinkingOK = b["signature"] == sigAnthropic && b["thinking"] == "Let me check."
				}
			}
		}
		if useID == "" || useID != resultID {
			t.Errorf("anthropic upstream: tool_use %q, tool_result %q", useID, resultID)
		}
		if !thinkingOK {
			t.Errorf("anthropic upstream: thinking block with the signature not carried back: %s", raw)
		}
		if req["thinking"] == nil {
			t.Errorf("anthropic upstream: thinking turned off although the state came back")
		}
	case "responses":
		var callID, outID string
		encOK := false
		for _, iv := range req["input"].([]any) {
			it := iv.(map[string]any)
			switch it["type"] {
			case "function_call":
				callID = s(it["call_id"])
			case "function_call_output":
				outID = s(it["call_id"])
			case "reasoning":
				encOK = it["encrypted_content"] == encResponses
			}
		}
		if callID == "" || callID != outID {
			t.Errorf("responses upstream: function_call %q, output %q", callID, outID)
		}
		if !encOK {
			t.Errorf("responses upstream: encrypted_content not carried back: %s", raw)
		}
	case "gemini":
		sigOK, respOK := false, false
		for _, cv := range req["contents"].([]any) {
			c := cv.(map[string]any)
			for _, pv := range c["parts"].([]any) {
				p := pv.(map[string]any)
				if p["functionCall"] != nil && p["thoughtSignature"] == sigGemini {
					sigOK = true
				}
				if get(p, "functionResponse", "name") == "get_weather" {
					respOK = true
				}
			}
		}
		if !sigOK {
			t.Errorf("gemini upstream: thoughtSignature not carried back: %s", raw)
		}
		if !respOK {
			t.Errorf("gemini upstream: functionResponse lost: %s", raw)
		}
	}
}

var stopFor = map[string][2]string{ // 客户端协议 → 第一轮（工具调用）、第二轮的停止原因
	"chat":      {"tool_calls", "stop"},
	"anthropic": {"tool_use", "end_turn"},
	"responses": {"completed", "completed"},
	"gemini":    {"STOP", "STOP"},
}

// §7.5 的矩阵：四种客户端协议 × 四种上游协议 × 非流式 / 流式。每个组合：带图片和工具的第一轮、
// 推理 + 工具调用的回复、用量；客户端把回复原样带回再发第二轮，上游收到自己的推理状态。
func TestMatrix(t *testing.T) {
	e := newEnv(t)
	for _, client := range protos {
		for _, upstream := range protos {
			for _, stream := range []bool{false, true} {
				name := client + "→" + upstream
				if stream {
					name += "/stream"
				}
				t.Run(name, func(t *testing.T) {
					model := "up-" + upstream + "/up-model"
					status, body, _ := e.do(client, model, stream, firstRequest(client, model, stream))
					if status != 200 {
						t.Fatalf("turn 1: %d %s", status, body)
					}
					checkUpstreamTurn1(t, upstream, e.up.last(upstream), stream)
					if ua := e.up.lastHeader(upstream).Get("User-Agent"); !strings.HasPrefix(ua, "birdie/") {
						t.Errorf("upstream User-Agent %q", ua)
					}
					r := readReply(t, client, stream, body)
					if r.text != "Checking the weather." || r.thinking != "Let me check." || r.toolName != "get_weather" || r.toolArgs["city"] != "Paris" || (r.toolID == "" && client != "gemini") {
						t.Fatalf("turn 1 reply: %+v\n%s", r, body)
					}
					if r.stop != stopFor[client][0] {
						t.Errorf("turn 1 stop %q", r.stop)
					}
					if r.in != 100 || r.out != 20 {
						t.Errorf("turn 1 usage in %d out %d", r.in, r.out)
					}
					rec := e.rec.last()
					if rec.In != 100 || rec.Out != 20 || rec.CacheRead != 30 || rec.Protocol != client || rec.UpstreamProtocol != upstream ||
						rec.Status != 200 || rec.Stream != stream || rec.Model != "up-model" || rec.Requested != model || rec.Served != "up-model-served" {
						t.Errorf("usage record %+v", rec)
					}

					status, body, _ = e.do(client, model, stream, secondRequest(t, client, model, stream, r))
					if status != 200 {
						t.Fatalf("turn 2: %d %s", status, body)
					}
					checkUpstreamTurn2(t, client, upstream, e.up.last(upstream))
					r2 := readReply(t, client, stream, body)
					if r2.text != "It is sunny." || r2.stop != stopFor[client][1] {
						t.Errorf("turn 2 reply %+v\n%s", r2, body)
					}
				})
			}
		}
	}
}

// 推理状态找不回来（Daemon 重启过，暂存丢了）：Anthropic 上游关掉这次的推理，Gemini 上游用
// skip_thought_signature_validator，请求仍然能被接受（§7.8 第 4 条）。
func TestReasoningStateLost(t *testing.T) {
	e := newEnv(t)
	for _, upstream := range []string{"anthropic", "gemini"} {
		model := "up-" + upstream + "/up-model"
		_, body, _ := e.do("chat", model, false, firstRequest("chat", model, false))
		r := readReply(t, "chat", false, body)
		e.gw.Mem = wire.NewMemory(10, 0) // 重启
		if status, body, _ := e.do("chat", model, false, secondRequest(t, "chat", model, false, r)); status != 200 {
			t.Fatalf("%s: %d %s", upstream, status, body)
		}
		req := e.up.last(upstream)
		raw, _ := json.Marshal(req)
		switch upstream {
		case "anthropic":
			if req["thinking"] != nil || strings.Contains(string(raw), `"type":"thinking"`) {
				t.Errorf("anthropic: thinking still on without the state: %s", raw)
			}
		case "gemini":
			if !strings.Contains(string(raw), `"thoughtSignature":"`+wire.SkipSignature+`"`) {
				t.Errorf("gemini: no skip signature: %s", raw)
			}
		}
	}
}

// 客户端换过模型：对话里有别的上游留下的推理状态，原样转发时去掉（这里 Anthropic 客户端先经
// Chat 上游、再直连 Anthropic 上游）。
func TestPassthroughDropsForeignState(t *testing.T) {
	e := newEnv(t)
	chatModel := "up-chat/up-model"
	_, body, _ := e.do("anthropic", chatModel, false, firstRequest("anthropic", chatModel, false))
	r := readReply(t, "anthropic", false, body)
	anthModel := "up-anthropic/up-model"
	if status, body, _ := e.do("anthropic", anthModel, false, secondRequest(t, "anthropic", anthModel, false, r)); status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	req := e.up.last("anthropic")
	raw, _ := json.Marshal(req)
	if strings.Contains(string(raw), "bd1.") || strings.Contains(string(raw), `"type":"thinking"`) {
		t.Fatalf("foreign thinking block passed through: %s", raw)
	}
	if req["thinking"] != nil {
		t.Fatalf("thinking left on with a tool call and no thinking block: %s", raw)
	}
}

func httptestServer(t *testing.T, h http.HandlerFunc) string {
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}
