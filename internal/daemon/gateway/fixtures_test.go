package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// 假上游：四种协议各一份手写的原生回复（不用 wire 自己生成，免得转换代码的错误在两边对称地抵消）。
//
// 第一轮：推理 “Let me check.”（带各协议的推理状态）、文本 “Checking the weather.”、工具调用
// get_weather {"city":"Paris"}，用量 输入 100（其中缓存 30）、输出 20。
// 第二轮（请求里有工具结果时）：文本 “It is sunny.”。

const (
	sigAnthropic = "SIG-ANTH-1"
	encResponses = "ENC-RESP-1"
	sigGemini    = "SIG-GEM-1"
)

var chatTurn1 = `{"id":"chatcmpl-up","object":"chat.completion","model":"up-model-served","choices":[{"index":0,"message":{"role":"assistant","content":"Checking the weather.","reasoning_content":"Let me check.","tool_calls":[{"id":"call_up1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":30}}}`

var chatTurn1Stream = []string{
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"Let me "},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"reasoning_content":"check."},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"content":"Checking the weather."},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_up1","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\":"}}]},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"Paris\"}"}}]},"finish_reason":null}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
	`{"id":"c1","object":"chat.completion.chunk","model":"up-model-served","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":30}}}`,
	`[DONE]`,
}

var chatTurn2 = `{"id":"chatcmpl-up2","object":"chat.completion","model":"up-model-served","choices":[{"index":0,"message":{"role":"assistant","content":"It is sunny."},"finish_reason":"stop"}],"usage":{"prompt_tokens":150,"completion_tokens":5,"total_tokens":155}}`

var chatTurn2Stream = []string{
	`{"id":"c2","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{"role":"assistant","content":"It is sunny."},"finish_reason":null}]}`,
	`{"id":"c2","object":"chat.completion.chunk","model":"up-model-served","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	`{"id":"c2","object":"chat.completion.chunk","model":"up-model-served","choices":[],"usage":{"prompt_tokens":150,"completion_tokens":5,"total_tokens":155}}`,
	`[DONE]`,
}

var anthTurn1 = `{"id":"msg_up1","type":"message","role":"assistant","model":"up-model-served","content":[{"type":"thinking","thinking":"Let me check.","signature":"` + sigAnthropic + `"},{"type":"text","text":"Checking the weather."},{"type":"tool_use","id":"toolu_up1","name":"get_weather","input":{"city":"Paris"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":70,"cache_read_input_tokens":30,"cache_creation_input_tokens":0,"output_tokens":20}}`

var anthTurn1Stream = [][2]string{
	{"message_start", `{"type":"message_start","message":{"id":"msg_up1","type":"message","role":"assistant","model":"up-model-served","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":70,"cache_read_input_tokens":30,"cache_creation_input_tokens":0,"output_tokens":1}}}`},
	{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Let me "}}`},
	{"ping", `{"type":"ping"}`},
	{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"check."}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"` + sigAnthropic + `"}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":0}`},
	{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking the weather."}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":1}`},
	{"content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_up1","name":"get_weather","input":{}}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"Paris\"}"}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":2}`},
	{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":20}}`},
	{"message_stop", `{"type":"message_stop"}`},
}

var anthTurn2 = `{"id":"msg_up2","type":"message","role":"assistant","model":"up-model-served","content":[{"type":"text","text":"It is sunny."}],"stop_reason":"end_turn","usage":{"input_tokens":150,"output_tokens":5}}`

var anthTurn2Stream = [][2]string{
	{"message_start", `{"type":"message_start","message":{"id":"msg_up2","type":"message","role":"assistant","model":"up-model-served","content":[],"usage":{"input_tokens":150,"output_tokens":1}}}`},
	{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
	{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"It is sunny."}}`},
	{"content_block_stop", `{"type":"content_block_stop","index":0}`},
	{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`},
	{"message_stop", `{"type":"message_stop"}`},
}

var respUsage1 = `{"input_tokens":100,"input_tokens_details":{"cached_tokens":30},"output_tokens":20,"output_tokens_details":{"reasoning_tokens":5},"total_tokens":120}`

var respItems1 = []string{
	`{"type":"reasoning","id":"rs_up1","summary":[{"type":"summary_text","text":"Let me check."}],"encrypted_content":"` + encResponses + `"}`,
	`{"type":"message","id":"msg_up1","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Checking the weather.","annotations":[]}]}`,
	`{"type":"function_call","id":"fc_up1","call_id":"call_up1","name":"get_weather","arguments":"{\"city\":\"Paris\"}","status":"completed"}`,
}

var respTurn1 = `{"id":"resp_up1","object":"response","status":"completed","model":"up-model-served","output":[` + strings.Join(respItems1, ",") + `],"usage":` + respUsage1 + `}`

var respTurn1Stream = [][2]string{
	{"response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_up1","object":"response","status":"in_progress","model":"up-model-served","output":[]}}`},
	{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"type":"reasoning","id":"rs_up1","summary":[]}}`},
	{"response.reasoning_summary_part.added", `{"type":"response.reasoning_summary_part.added","sequence_number":2,"item_id":"rs_up1","output_index":0,"summary_index":0,"part":{"type":"summary_text","text":""}}`},
	{"response.reasoning_summary_text.delta", `{"type":"response.reasoning_summary_text.delta","sequence_number":3,"item_id":"rs_up1","output_index":0,"summary_index":0,"delta":"Let me "}`},
	{"response.reasoning_summary_text.delta", `{"type":"response.reasoning_summary_text.delta","sequence_number":4,"item_id":"rs_up1","output_index":0,"summary_index":0,"delta":"check."}`},
	{"response.output_item.done", `{"type":"response.output_item.done","sequence_number":5,"output_index":0,"item":` + respItems1[0] + `}`},
	{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":6,"output_index":1,"item":{"type":"message","id":"msg_up1","status":"in_progress","role":"assistant","content":[]}}`},
	{"response.content_part.added", `{"type":"response.content_part.added","sequence_number":7,"item_id":"msg_up1","output_index":1,"content_index":0,"part":{"type":"output_text","text":"","annotations":[]}}`},
	{"response.output_text.delta", `{"type":"response.output_text.delta","sequence_number":8,"item_id":"msg_up1","output_index":1,"content_index":0,"delta":"Checking the weather."}`},
	{"response.output_text.done", `{"type":"response.output_text.done","sequence_number":9,"item_id":"msg_up1","output_index":1,"content_index":0,"text":"Checking the weather."}`},
	{"response.output_item.done", `{"type":"response.output_item.done","sequence_number":10,"output_index":1,"item":` + respItems1[1] + `}`},
	{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":11,"output_index":2,"item":{"type":"function_call","id":"fc_up1","call_id":"call_up1","name":"get_weather","arguments":"","status":"in_progress"}}`},
	{"response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","sequence_number":12,"item_id":"fc_up1","output_index":2,"delta":"{\"city\":"}`},
	{"response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","sequence_number":13,"item_id":"fc_up1","output_index":2,"delta":"\"Paris\"}"}`},
	{"response.function_call_arguments.done", `{"type":"response.function_call_arguments.done","sequence_number":14,"item_id":"fc_up1","output_index":2,"arguments":"{\"city\":\"Paris\"}"}`},
	{"response.output_item.done", `{"type":"response.output_item.done","sequence_number":15,"output_index":2,"item":` + respItems1[2] + `}`},
	{"response.completed", `{"type":"response.completed","sequence_number":16,"response":` + respTurn1 + `}`},
}

var respTurn2 = `{"id":"resp_up2","object":"response","status":"completed","model":"up-model-served","output":[{"type":"message","id":"msg_up2","status":"completed","role":"assistant","content":[{"type":"output_text","text":"It is sunny.","annotations":[]}]}],"usage":{"input_tokens":150,"output_tokens":5,"total_tokens":155}}`

var respTurn2Stream = [][2]string{
	{"response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_up2","object":"response","status":"in_progress","model":"up-model-served","output":[]}}`},
	{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"type":"message","id":"msg_up2","status":"in_progress","role":"assistant","content":[]}}`},
	{"response.output_text.delta", `{"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_up2","output_index":0,"content_index":0,"delta":"It is sunny."}`},
	{"response.output_item.done", `{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":{"type":"message","id":"msg_up2","status":"completed","role":"assistant","content":[{"type":"output_text","text":"It is sunny.","annotations":[]}]}}`},
	{"response.completed", `{"type":"response.completed","sequence_number":4,"response":` + respTurn2 + `}`},
}

var gemTurn1 = `{"candidates":[{"content":{"role":"model","parts":[{"text":"Let me check.","thought":true},{"text":"Checking the weather."},{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + sigGemini + `"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":15,"thoughtsTokenCount":5,"cachedContentTokenCount":30,"totalTokenCount":120},"modelVersion":"up-model-served","responseId":"gr1"}`

var gemTurn1Stream = []string{
	`{"candidates":[{"content":{"role":"model","parts":[{"text":"Let me check.","thought":true}]},"index":0}],"usageMetadata":{"promptTokenCount":100,"totalTokenCount":100},"modelVersion":"up-model-served","responseId":"gr1"}`,
	`{"candidates":[{"content":{"role":"model","parts":[{"text":"Checking the weather."}]},"index":0}],"modelVersion":"up-model-served","responseId":"gr1"}`,
	`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Paris"}},"thoughtSignature":"` + sigGemini + `"}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":15,"thoughtsTokenCount":5,"cachedContentTokenCount":30,"totalTokenCount":120},"modelVersion":"up-model-served","responseId":"gr1"}`,
}

var gemTurn2 = `{"candidates":[{"content":{"role":"model","parts":[{"text":"It is sunny."}]},"finishReason":"STOP","index":0}],"usageMetadata":{"promptTokenCount":150,"candidatesTokenCount":5,"totalTokenCount":155},"modelVersion":"up-model-served"}`

// fakeUpstream 是四种协议的假上游，记下每次收到的请求体。
type fakeUpstream struct {
	mu       sync.Mutex
	requests map[string][]map[string]any // 协议 → 收到的请求体
	headers  map[string][]http.Header
	// fail 不为空时按它回错误（状态码、错误体）
	failStatus int
	failBody   string
}

func newFakeUpstream() *fakeUpstream {
	return &fakeUpstream{requests: map[string][]map[string]any{}, headers: map[string][]http.Header{}}
}

func (f *fakeUpstream) last(proto string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	rs := f.requests[proto]
	if len(rs) == 0 {
		return nil
	}
	return rs[len(rs)-1]
}

func (f *fakeUpstream) lastHeader(proto string) http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	hs := f.headers[proto]
	if len(hs) == 0 {
		return nil
	}
	return hs[len(hs)-1]
}

func writeSSE(w http.ResponseWriter, events [][2]string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range events {
		if ev[0] != "" {
			fmt.Fprintf(w, "event: %s\n", ev[0])
		}
		fmt.Fprintf(w, "data: %s\n\n", ev[1])
		w.(http.Flusher).Flush()
	}
}

func dataOnly(lines []string) [][2]string {
	var out [][2]string
	for _, l := range lines {
		out = append(out, [2]string{"", l})
	}
	return out
}

func (f *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var proto string
	switch {
	case r.Method == http.MethodGet:
		http.NotFound(w, r) // 模型列表：测试不需要
		return
	case strings.HasPrefix(r.URL.Path, "/chat/"):
		proto = "chat"
	case strings.HasPrefix(r.URL.Path, "/resp/"):
		proto = "responses"
	case strings.HasPrefix(r.URL.Path, "/anth/"):
		proto = "anthropic"
	case strings.HasPrefix(r.URL.Path, "/gem/"):
		proto = "gemini"
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad json", 400)
		return
	}
	body["__path"] = r.URL.Path
	body["__query"] = r.URL.RawQuery
	f.mu.Lock()
	f.requests[proto] = append(f.requests[proto], body)
	f.headers[proto] = append(f.headers[proto], r.Header.Clone())
	failStatus, failBody := f.failStatus, f.failBody
	f.mu.Unlock()
	if failStatus != 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(failStatus)
		w.Write([]byte(failBody))
		return
	}
	if proto == "responses" {
		// 和 ChatGPT 的后端一样拒绝 reasoning 项里的未知字段（W12 实测：summary 里多一个空的 image_url 就 400）
		if bad := unknownReasoningField(body); bad != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"error":{"message":"Unknown parameter: '%s'.","type":"invalid_request_error"}}`, bad)
			return
		}
	}
	raw, _ := json.Marshal(body)
	turn2 := strings.Contains(string(raw), "Sunny, 22C")
	stream := body["stream"] == true || strings.Contains(r.URL.Path, "streamGenerateContent")
	w.Header().Set("Content-Type", "application/json")
	switch proto {
	case "chat":
		switch {
		case stream && turn2:
			writeSSE(w, dataOnly(chatTurn2Stream))
		case stream:
			writeSSE(w, dataOnly(chatTurn1Stream))
		case turn2:
			w.Write([]byte(chatTurn2))
		default:
			w.Write([]byte(chatTurn1))
		}
	case "anthropic":
		switch {
		case stream && turn2:
			writeSSE(w, anthTurn2Stream)
		case stream:
			writeSSE(w, anthTurn1Stream)
		case turn2:
			w.Write([]byte(anthTurn2))
		default:
			w.Write([]byte(anthTurn1))
		}
	case "responses":
		switch {
		case stream && turn2:
			writeSSE(w, respTurn2Stream)
		case stream:
			writeSSE(w, respTurn1Stream)
		case turn2:
			w.Write([]byte(respTurn2))
		default:
			w.Write([]byte(respTurn1))
		}
	case "gemini":
		switch {
		case stream && turn2:
			writeSSE(w, dataOnly([]string{gemTurn2}))
		case stream:
			writeSSE(w, dataOnly(gemTurn1Stream))
		case turn2:
			w.Write([]byte(gemTurn2))
		default:
			w.Write([]byte(gemTurn1))
		}
	}
}

// 客户端一侧：四种协议的第一轮请求（系统提示、文本 + 图片、一个工具），和读回复的辅助函数。

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

const weatherSchema = `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`

func firstRequest(proto, model string, stream bool) string {
	s := fmt.Sprint(stream)
	switch proto {
	case "chat":
		return `{"model":"` + model + `","stream":` + s + `,"stream_options":{"include_usage":true},"reasoning_effort":"high",
			"messages":[{"role":"system","content":"You are terse."},
			{"role":"user","content":[{"type":"text","text":"Weather in Paris?"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + tinyPNG + `"}}]}],
			"tools":[{"type":"function","function":{"name":"get_weather","description":"Get weather","parameters":` + weatherSchema + `}}]}`
	case "anthropic":
		return `{"model":"` + model + `","stream":` + s + `,"max_tokens":20000,"thinking":{"type":"enabled","budget_tokens":16000},
			"system":[{"type":"text","text":"You are terse."}],
			"messages":[{"role":"user","content":[{"type":"text","text":"Weather in Paris?"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + tinyPNG + `"}}]}],
			"tools":[{"name":"get_weather","description":"Get weather","input_schema":` + weatherSchema + `}]}`
	case "responses":
		return `{"model":"` + model + `","stream":` + s + `,"store":false,"include":["reasoning.encrypted_content"],"reasoning":{"effort":"high","summary":"auto"},
			"instructions":"You are terse.",
			"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Weather in Paris?"},{"type":"input_image","image_url":"data:image/png;base64,` + tinyPNG + `"}]}],
			"tools":[{"type":"function","name":"get_weather","description":"Get weather","parameters":` + weatherSchema + `}]}`
	case "gemini":
		return `{"systemInstruction":{"parts":[{"text":"You are terse."}]},
			"contents":[{"role":"user","parts":[{"text":"Weather in Paris?"},{"inlineData":{"mimeType":"image/png","data":"` + tinyPNG + `"}}]}],
			"tools":[{"functionDeclarations":[{"name":"get_weather","description":"Get weather","parametersJsonSchema":` + weatherSchema + `}]}],
			"generationConfig":{"thinkingConfig":{"thinkingBudget":16000,"includeThoughts":true}}}`
	}
	panic(proto)
}

// reply 是从客户端收到的回复里读出的内容。
type reply struct {
	text, thinking string
	toolID         string
	toolName       string
	toolArgs       map[string]any
	stop           string
	in, out        int
	// echo 是客户端下一轮要原样带回的 assistant 历史（各协议的形状）
	echo []any
}

func mustMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return m
}

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func get(m any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			mm, _ := m.(map[string]any)
			m = mm[k]
		case int:
			arr, _ := m.([]any)
			if k >= len(arr) {
				return nil
			}
			m = arr[k]
		}
	}
	return m
}

func s(v any) string { x, _ := v.(string); return x }

// parseSSE 把响应体拆成 (event, data) 对。
func parseSSE(body string) [][2]string {
	var out [][2]string
	for _, block := range strings.Split(body, "\n\n") {
		var ev, data string
		for _, line := range strings.Split(block, "\n") {
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				ev = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				data += v
			}
		}
		if data != "" {
			out = append(out, [2]string{ev, data})
		}
	}
	return out
}

func readReply(t *testing.T, proto string, stream bool, body string) reply {
	t.Helper()
	var r reply
	args := func(raw string) map[string]any {
		var m map[string]any
		_ = json.Unmarshal([]byte(raw), &m)
		return m
	}
	switch proto {
	case "chat":
		if !stream {
			m := mustMap(t, body)
			msg := get(m, "choices", 0, "message")
			r.text, r.thinking = s(get(msg, "content")), s(get(msg, "reasoning_content"))
			r.toolID, r.toolName = s(get(msg, "tool_calls", 0, "id")), s(get(msg, "tool_calls", 0, "function", "name"))
			r.toolArgs = args(s(get(msg, "tool_calls", 0, "function", "arguments")))
			r.stop = s(get(m, "choices", 0, "finish_reason"))
			r.in, r.out = num(get(m, "usage", "prompt_tokens")), num(get(m, "usage", "completion_tokens"))
		} else {
			var argBuf strings.Builder
			for _, ev := range parseSSE(body) {
				if ev[1] == "[DONE]" {
					continue
				}
				m := mustMap(t, ev[1])
				if u := get(m, "usage"); u != nil {
					r.in, r.out = num(get(u, "prompt_tokens")), num(get(u, "completion_tokens"))
				}
				d := get(m, "choices", 0, "delta")
				r.text += s(get(d, "content"))
				r.thinking += s(get(d, "reasoning_content"))
				if id := s(get(d, "tool_calls", 0, "id")); id != "" {
					r.toolID, r.toolName = id, s(get(d, "tool_calls", 0, "function", "name"))
				}
				argBuf.WriteString(s(get(d, "tool_calls", 0, "function", "arguments")))
				if f := s(get(m, "choices", 0, "finish_reason")); f != "" {
					r.stop = f
				}
			}
			r.toolArgs = args(argBuf.String())
		}
		// Chat 客户端一般不带回 reasoning_content：靠 Daemon 按工具调用 id 暂存
		argsJSON, _ := json.Marshal(r.toolArgs)
		r.echo = []any{map[string]any{"role": "assistant", "content": r.text, "tool_calls": []any{map[string]any{
			"id": r.toolID, "type": "function", "function": map[string]any{"name": r.toolName, "arguments": string(argsJSON)}}}}}
	case "anthropic":
		var content []any
		if !stream {
			m := mustMap(t, body)
			content, _ = m["content"].([]any)
			r.stop = s(m["stop_reason"])
			r.in, r.out = num(get(m, "usage", "input_tokens"))+num(get(m, "usage", "cache_read_input_tokens")), num(get(m, "usage", "output_tokens"))
		} else {
			blocks := map[int]map[string]any{}
			partial := map[int]string{}
			n := 0
			for _, ev := range parseSSE(body) {
				m := mustMap(t, ev[1])
				idx := num(m["index"])
				switch ev[0] {
				case "message_start":
					r.in = num(get(m, "message", "usage", "input_tokens")) + num(get(m, "message", "usage", "cache_read_input_tokens"))
				case "content_block_start":
					b, _ := m["content_block"].(map[string]any)
					blocks[idx] = b
					n = max(n, idx+1)
				case "content_block_delta":
					d, _ := m["delta"].(map[string]any)
					b := blocks[idx]
					switch d["type"] {
					case "text_delta":
						b["text"] = s(b["text"]) + s(d["text"])
					case "thinking_delta":
						b["thinking"] = s(b["thinking"]) + s(d["thinking"])
					case "signature_delta":
						b["signature"] = s(b["signature"]) + s(d["signature"])
					case "input_json_delta":
						partial[idx] += s(d["partial_json"])
					}
				case "message_delta":
					r.stop = s(get(m, "delta", "stop_reason"))
					// message_delta 里的用量是累计值，可能只有 output_tokens
					if in := num(get(m, "usage", "input_tokens")) + num(get(m, "usage", "cache_read_input_tokens")); in > 0 {
						r.in = in
					}
					r.out = num(get(m, "usage", "output_tokens"))
				}
			}
			for i := 0; i < n; i++ {
				b := blocks[i]
				if p, ok := partial[i]; ok {
					b["input"] = args(p)
				}
				content = append(content, b)
			}
		}
		for _, bv := range content {
			b, _ := bv.(map[string]any)
			switch b["type"] {
			case "text":
				r.text += s(b["text"])
			case "thinking":
				r.thinking += s(b["thinking"])
			case "tool_use":
				r.toolID, r.toolName = s(b["id"]), s(b["name"])
				r.toolArgs, _ = b["input"].(map[string]any)
			}
		}
		r.echo = []any{map[string]any{"role": "assistant", "content": content}}
	case "responses":
		var items []any
		if !stream {
			m := mustMap(t, body)
			items, _ = m["output"].([]any)
			r.stop = s(m["status"])
			r.in, r.out = num(get(m, "usage", "input_tokens")), num(get(m, "usage", "output_tokens"))
		} else {
			for _, ev := range parseSSE(body) {
				m := mustMap(t, ev[1])
				switch ev[0] {
				case "response.output_item.done":
					items = append(items, m["item"])
				case "response.completed", "response.incomplete":
					r.stop = s(get(m, "response", "status"))
					r.in, r.out = num(get(m, "response", "usage", "input_tokens")), num(get(m, "response", "usage", "output_tokens"))
				}
			}
		}
		for _, iv := range items {
			it, _ := iv.(map[string]any)
			switch it["type"] {
			case "message":
				r.text += s(get(it, "content", 0, "text"))
			case "reasoning":
				r.thinking += s(get(it, "summary", 0, "text"))
			case "function_call":
				r.toolID, r.toolName = s(it["call_id"]), s(it["name"])
				r.toolArgs = args(s(it["arguments"]))
			}
		}
		r.echo = items
	case "gemini":
		var chunks []map[string]any
		if !stream {
			chunks = []map[string]any{mustMap(t, body)}
		} else {
			for _, ev := range parseSSE(body) {
				chunks = append(chunks, mustMap(t, ev[1]))
			}
		}
		var parts []any
		for _, m := range chunks {
			ps, _ := get(m, "candidates", 0, "content", "parts").([]any)
			for _, pv := range ps {
				p, _ := pv.(map[string]any)
				switch {
				case p["thought"] == true:
					r.thinking += s(p["text"])
				case p["functionCall"] != nil:
					r.toolID, r.toolName = s(get(p, "functionCall", "id")), s(get(p, "functionCall", "name"))
					r.toolArgs, _ = get(p, "functionCall", "args").(map[string]any)
				default:
					r.text += s(p["text"])
				}
				parts = append(parts, p)
			}
			if f := s(get(m, "candidates", 0, "finishReason")); f != "" {
				r.stop = f
			}
			if u := get(m, "usageMetadata"); u != nil {
				r.in = num(get(u, "promptTokenCount"))
				r.out = num(get(u, "candidatesTokenCount")) + num(get(u, "thoughtsTokenCount"))
			}
		}
		r.echo = []any{map[string]any{"role": "model", "parts": parts}}
	}
	return r
}

// secondRequest 是第一轮的请求加上客户端带回的 assistant 历史和工具结果 “Sunny, 22C”。
func secondRequest(t *testing.T, proto, model string, stream bool, r reply) string {
	t.Helper()
	m := mustMap(t, firstRequest(proto, model, stream))
	switch proto {
	case "chat":
		msgs := m["messages"].([]any)
		msgs = append(msgs, r.echo...)
		msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": r.toolID, "content": "Sunny, 22C"})
		m["messages"] = msgs
	case "anthropic":
		msgs := m["messages"].([]any)
		msgs = append(msgs, r.echo...)
		msgs = append(msgs, map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": r.toolID, "content": "Sunny, 22C"}}})
		m["messages"] = msgs
	case "responses":
		input := m["input"].([]any)
		input = append(input, r.echo...)
		input = append(input, map[string]any{"type": "function_call_output", "call_id": r.toolID, "output": "Sunny, 22C"})
		m["input"] = input
	case "gemini":
		contents := m["contents"].([]any)
		contents = append(contents, r.echo...)
		contents = append(contents, map[string]any{"role": "user", "parts": []any{map[string]any{"functionResponse": map[string]any{
			"name": r.toolName, "response": map[string]any{"output": "Sunny, 22C"}}}}})
		m["contents"] = contents
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// unknownReasoningField 找 Responses 请求的 input 里 reasoning 项的未知字段，没有时返回空。
func unknownReasoningField(body map[string]any) string {
	items, _ := body["input"].([]any)
	itemKeys := map[string]bool{"type": true, "id": true, "summary": true, "encrypted_content": true, "content": true, "status": true}
	for i, iv := range items {
		it, _ := iv.(map[string]any)
		if it["type"] != "reasoning" {
			continue
		}
		for k := range it {
			if !itemKeys[k] {
				return fmt.Sprintf("input[%d].%s", i, k)
			}
		}
		sum, _ := it["summary"].([]any)
		for j, sv := range sum {
			for k := range sv.(map[string]any) {
				if k != "type" && k != "text" {
					return fmt.Sprintf("input[%d].summary[%d].%s", i, j, k)
				}
			}
		}
	}
	return ""
}
