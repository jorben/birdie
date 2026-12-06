package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

// agyBody 是 Antigravity CLI（agy 1.5）发的 Gemini 请求形状（2026-12-06 抓包）：工具结果的
// functionResponse 放在 role "model" 的 content 里，紧跟在调用之后；thinkingBudget -1。
const agyBody = `{"contents":[
  {"role":"user","parts":[{"text":"Fix calc.js"}]},
  {"role":"model","parts":[
    {"functionCall":{"id":"c1","name":"update_steps","args":{"steps":[]}},"thoughtSignature":"c2tpcF90aG91Z2h0X3NpZ25hdHVyZV92YWxpZGF0b3I="},
    {"functionCall":{"id":"c2","name":"run_command","args":{"CommandLine":"node calc.js"}}}]},
  {"role":"model","parts":[
    {"functionResponse":{"id":"c1","name":"update_steps","response":{"output":"OK"}}},
    {"functionResponse":{"id":"c2","name":"run_command","response":{"output":"-1 5"}}}]}],
 "generationConfig":{"maxOutputTokens":1024,"thinkingConfig":{"includeThoughts":true,"thinkingBudget":-1}},
 "tools":[{"functionDeclarations":[
   {"name":"update_steps","parameters":{"type":"object"}},
   {"name":"run_command","parameters":{"type":"object","properties":{"CommandLine":{"type":"string"}}}}]}]}`

// agy 的工具结果转到别的协议时必须作为工具结果送到上游（之前留在助手消息里被丢掉，模型看不到
// 命令输出，一直重跑同一个命令）。
func TestAgyToolResultsCrossProtocols(t *testing.T) {
	e := newEnv(t)
	for _, up := range []string{"responses", "anthropic", "chat"} {
		model := "up-" + up + "/up-model"
		if status, out, _ := e.do("gemini", model, false, agyBody); status != 200 {
			t.Fatalf("%s: %d %s", up, status, out)
		}
		raw, _ := json.Marshal(e.up.last(up))
		s := string(raw)
		var want []string
		switch up {
		case "responses":
			want = []string{`"type":"function_call_output"`, `"call_id":"c2"`, `"output":"-1 5"`}
		case "anthropic":
			want = []string{`"type":"tool_result"`, `"tool_use_id":"c2"`, `-1 5`}
		case "chat":
			want = []string{`"role":"tool"`, `"tool_call_id":"c2"`, `-1 5`}
		}
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Fatalf("%s: tool result missing %s in %s", up, w, s)
			}
		}
		if up == "anthropic" { // 结果在 user 消息里，最后一条不是 assistant
			msgs := e.up.last(up)["messages"].([]any)
			if r := s2(msgs[len(msgs)-1], "role"); r != "user" {
				t.Fatalf("anthropic: last message is %s: %s", r, s)
			}
		}
	}
}

func s2(v any, k string) string { m, _ := v.(map[string]any); s, _ := m[k].(string); return s }
