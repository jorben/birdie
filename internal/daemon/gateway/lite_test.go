package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

// codexLiteBody 是 Codex 0.174 对 gpt-6 类模型发的 Responses Lite 形状（2026-12-06 抓包）：没有 tools，
// 工具在 input 第一项的 additional_tools 里，普通工具在 namespace "functions" 里（exec 是自由格式
// 工具），别的工具在各自的 namespace 里；reasoning 带 context；调用项带 namespace。
const codexLiteBody = `{"model":"%s","stream":false,"store":false,"reasoning":{"effort":"low","context":"all_turns"},
 "client_metadata":{"session_id":"s1","ws_request_header_x_openai_internal_codex_responses_lite":"true"},
 "input":[
  {"type":"additional_tools","role":"developer","tools":[
    {"type":"namespace","name":"functions","tools":[
      {"type":"custom","name":"exec","description":"Run JavaScript","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}},
      {"type":"function","name":"wait","description":"Wait","parameters":{"type":"object","properties":{"cell_id":{"type":"string"}}}}]},
    {"type":"namespace","name":"clock","tools":[
      {"type":"function","name":"sleep","description":"Sleep","parameters":{"type":"object","properties":{"ms":{"type":"number"}}}}]}]},
  {"type":"message","role":"developer","content":[{"type":"input_text","text":"You are Codex."}]},
  {"type":"message","role":"user","content":[{"type":"input_text","text":"Weather in Paris?"}]},
  {"type":"custom_tool_call","namespace":"functions","call_id":"c0","name":"exec","input":"await tools.wait({})"},
  {"type":"custom_tool_call_output","call_id":"c0","output":"done"},
  {"type":"function_call","namespace":"clock","call_id":"c1","name":"sleep","arguments":"{\"ms\":1}"},
  {"type":"function_call_output","call_id":"c1","output":"slept"}]}`

// 原样转发到 Responses 上游：工具挪进 tools（functions 展开，别的 namespace 原样），调用项去掉
// namespace "functions"，去掉 reasoning.context 和 Lite 标记。
func TestCodexLitePassthrough(t *testing.T) {
	e := newEnv(t)
	body := strings.Replace(codexLiteBody, "%s", "up-responses/up-model", 1)
	if status, out, _ := e.do("responses", "up-responses/up-model", false, body); status != 200 {
		t.Fatalf("%d %s", status, out)
	}
	req := e.up.last("responses")
	raw, _ := json.Marshal(req)
	tools, _ := req["tools"].([]any)
	names := []string{}
	for _, tv := range tools {
		tm := tv.(map[string]any)
		names = append(names, s(tm["type"])+":"+s(tm["name"]))
	}
	if strings.Join(names, ",") != "custom:exec,function:wait,namespace:clock" {
		t.Fatalf("tools %v", names)
	}
	if strings.Contains(string(raw), "additional_tools") || strings.Contains(string(raw), `"context"`) || strings.Contains(string(raw), "responses_lite") ||
		strings.Contains(string(raw), `"namespace":"functions"`) || !strings.Contains(string(raw), `"namespace":"clock"`) {
		t.Fatalf("lite leftovers: %s", raw)
	}
}

// 转换到别的协议：namespace 里的工具展开成 <namespace>__<name>（functions 不加前缀），自由格式工具
// 变成带 input 参数的函数；上游的调用写回 Codex 时还原名字和 namespace。
func TestCodexLiteConverted(t *testing.T) {
	e := newEnv(t)
	body := strings.Replace(codexLiteBody, "%s", "up-chat/up-model", 1)
	status, out, _ := e.do("responses", "up-chat/up-model", false, body)
	if status != 200 {
		t.Fatalf("%d %s", status, out)
	}
	req := e.up.last("chat")
	names := []string{}
	for _, tv := range req["tools"].([]any) {
		names = append(names, s(get(tv, "function", "name")))
	}
	if strings.Join(names, ",") != "exec,wait,clock__sleep" {
		t.Fatalf("tools sent to chat: %v", names)
	}
	if get(req["tools"].([]any)[0], "function", "parameters", "properties", "input") == nil {
		t.Fatal("custom tool not sent as a function with input")
	}
	var callNames []string
	for _, mv := range req["messages"].([]any) {
		for _, tc := range asList(get(mv, "tool_calls")) {
			callNames = append(callNames, s(get(tc, "function", "name")))
		}
	}
	if strings.Join(callNames, ",") != "exec,clock__sleep" {
		t.Fatalf("history calls %v", callNames)
	}
	// 假上游调用的是 get_weather（不在这次的工具里）：原样写回；换成 clock__sleep 时还原 namespace
	for _, it := range mustMap(t, out)["output"].([]any) {
		if m := it.(map[string]any); m["type"] == "function_call" && (m["name"] != "get_weather" || m["namespace"] != nil) {
			t.Fatalf("unknown tool call rewritten: %v", m)
		}
	}
}

func asList(v any) []any { l, _ := v.([]any); return l }
