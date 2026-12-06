package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jorben/birdie/internal/daemon/wire"
)

// passthroughBody 规整原样转发的请求体，只动这几处：
//   - 模型名换成发给上游的模型 id（Gemini 的模型名在路径里）；
//   - Chat 的流式请求加上 stream_options.include_usage，否则上游不返回 token 数；
//   - 模型名后缀给的推理档位写进对应的字段；
//   - 对话里别的上游留下的推理状态（bd1. 封装的）：来源是这个上游就还原，不是就去掉（§7.8）；
//   - provider 的 extraBody。
//
// 改过的请求体重新编码（字段按名字排序，数字原样保留，不转义 HTML 字符）；内容不变，所以不影响
// 厂商按 token 前缀算的 prompt cache。Gemini 的请求不需要改时原样发出。
func (g *Gateway) passthroughBody(c *call) ([]byte, []string, *wire.Error) {
	needEdit := c.proto != wire.Gemini || c.rt.effort != "" || bytes.Contains(c.body, []byte("bd1."))
	if !needEdit {
		return mergeExtra(c.body, c.rt.p.ExtraBody), nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(c.body))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, nil, wire.Invalid("request body is not valid JSON: " + err.Error())
	}
	if c.proto != wire.Gemini {
		m["model"] = c.rt.model
	}
	if c.proto == wire.Chat && c.stream {
		so, _ := m["stream_options"].(map[string]any)
		if so == nil {
			so = map[string]any{}
		}
		so["include_usage"] = true
		m["stream_options"] = so
	}
	if e := c.rt.effort; e != "" {
		applyEffort(m, c.proto, e)
	}
	var notes []string
	if bytes.Contains(c.body, []byte("bd1.")) {
		notes = sanitize(m, c.proto, c.rt.p.ID)
	}
	if c.proto == wire.Responses && c.rt.p.Plugin == "" && fromLite(m) {
		notes = append(notes, "Codex Responses Lite request sent in the plain shape (tools lifted out of additional_tools)")
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, nil, wire.Invalid(err.Error())
	}
	return mergeExtra(bytes.TrimSpace(buf.Bytes()), c.rt.p.ExtraBody), notes, nil
}

// applyEffort 把模型名后缀的推理档位写进原样转发的请求（覆盖客户端自己写的）。
func applyEffort(m map[string]any, proto wire.Proto, effort string) {
	switch proto {
	case wire.Chat:
		m["reasoning_effort"] = effort
	case wire.Responses:
		r, _ := m["reasoning"].(map[string]any)
		if r == nil {
			r = map[string]any{}
		}
		r["effort"] = effort
		m["reasoning"] = r
	case wire.Anthropic:
		if effort == "none" {
			m["thinking"] = map[string]any{"type": "disabled"}
			return
		}
		budget := map[string]int{"low": 2048, "medium": 8192, "high": 16384}[effort]
		maxTokens, _ := m["max_tokens"].(json.Number)
		if n, err := maxTokens.Int64(); err == nil && int(n) <= budget {
			budget = int(n) - 1024
		}
		if budget >= 1024 {
			m["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
			delete(m, "temperature")
			delete(m, "top_p")
		}
	case wire.Gemini:
		gc, _ := m["generationConfig"].(map[string]any)
		if gc == nil {
			gc = map[string]any{}
		}
		if effort == "none" {
			gc["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
		} else {
			gc["thinkingConfig"] = map[string]any{"thinkingLevel": effort, "includeThoughts": true}
		}
		m["generationConfig"] = gc
	}
}

// sanitize 处理原样转发的对话里 bd1. 封装的推理状态：客户端换过模型时，对话里会有别的上游留下的
// 状态，原样发给这个上游会被拒绝。来源一致的还原成上游原来的样子，否则去掉，再按上游的要求降级。
func sanitize(m map[string]any, proto wire.Proto, provider string) (notes []string) {
	dropped := 0
	defer func() {
		if dropped > 0 {
			notes = append(notes, fmt.Sprintf("%d reasoning block(s) from another upstream left out", dropped))
		}
	}()
	switch proto {
	case wire.Anthropic:
		msgs, _ := m["messages"].([]any)
		lastNeedsThinking := false
		for _, mv := range msgs {
			msg, _ := mv.(map[string]any)
			blocks, ok := msg["content"].([]any)
			if !ok {
				continue
			}
			out := blocks[:0]
			hasThinking, hasCall := false, false
			for _, bv := range blocks {
				b, _ := bv.(map[string]any)
				typ, _ := b["type"].(string)
				if typ == "thinking" || typ == "redacted_thinking" {
					sealed, _ := b["signature"].(string)
					if typ == "redacted_thinking" {
						sealed, _ = b["data"].(string)
					}
					if st := wire.Unseal(sealed); st != nil {
						restored := restoreAnthropic(st, provider)
						if restored == nil {
							dropped++
							continue
						}
						b = restored
					}
					hasThinking = true
				}
				if typ == "tool_use" {
					hasCall = true
				}
				out = append(out, b)
			}
			msg["content"] = out
			if msg["role"] == "assistant" {
				lastNeedsThinking = hasCall && !hasThinking
			}
		}
		if th, _ := m["thinking"].(map[string]any); th != nil && th["type"] != "disabled" && lastNeedsThinking {
			// 降级：带工具调用的上一轮没有推理块，开着推理会被拒绝
			notes = append(notes, "thinking off for this request: the last tool-calling turn has no reasoning block")
			delete(m, "thinking")
			if oc, _ := m["output_config"].(map[string]any); oc != nil {
				delete(oc, "effort")
			}
		}
	case wire.Responses:
		items, ok := m["input"].([]any)
		if !ok {
			return
		}
		out := items[:0]
		for _, iv := range items {
			it, _ := iv.(map[string]any)
			if it["type"] == "reasoning" {
				if st := wire.Unseal(str(it["encrypted_content"])); st != nil {
					if !st.Matches(wire.Responses, provider) {
						dropped++
						continue
					}
					var orig map[string]any
					if json.Unmarshal(st.Data, &orig) != nil {
						continue
					}
					it = orig
				}
			}
			out = append(out, it)
		}
		m["input"] = out
	case wire.Gemini:
		contents, _ := m["contents"].([]any)
		for _, cv := range contents {
			c, _ := cv.(map[string]any)
			parts, _ := c["parts"].([]any)
			for _, pv := range parts {
				p, _ := pv.(map[string]any)
				st := wire.Unseal(str(p["thoughtSignature"]))
				if st == nil {
					continue
				}
				var sig string
				if st.Matches(wire.Gemini, provider) && json.Unmarshal(st.Data, &sig) == nil && sig != "" {
					p["thoughtSignature"] = sig
				} else if p["functionCall"] != nil {
					dropped++
					p["thoughtSignature"] = wire.SkipSignature
				} else {
					delete(p, "thoughtSignature")
				}
			}
		}
	}
	return notes
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func restoreAnthropic(st *wire.State, provider string) map[string]any {
	if !st.Matches(wire.Anthropic, provider) {
		return nil
	}
	var d struct {
		Thinking  string `json:"thinking"`
		Signature string `json:"signature"`
		Redacted  string `json:"redacted"`
	}
	if json.Unmarshal(st.Data, &d) != nil {
		return nil
	}
	if d.Redacted != "" {
		return map[string]any{"type": "redacted_thinking", "data": d.Redacted}
	}
	if d.Signature == "" {
		return nil
	}
	return map[string]any{"type": "thinking", "thinking": d.Thinking, "signature": d.Signature}
}

// fromLite 把 Codex 的 Responses Lite 请求改成普通的形状（参照 magpie additional_tools.go）：
// Codex 0.174 对 gpt-6 / gpt-5.6 这类模型不发 tools，把工具放在 input 第一项的 additional_tools 里，
// 还要求 reasoning.context。只有 ChatGPT 的后端认这些；别的 Responses 上游（中转站、别的网关）
// 不认识 additional_tools 时会直接丢掉工具，模型就以为自己没有工具。所以发往插件以外的 Responses
// 上游时：把 additional_tools 里的工具挪进 tools（functions 这一组展开，Codex 读回调用时把它当作
// 没有 namespace），去掉调用项上的 namespace "functions"，去掉 reasoning.context 和 client_metadata
// 里的 Lite 标记。不是 Lite 请求时什么都不改，返回 false。
func fromLite(m map[string]any) bool {
	items, _ := m["input"].([]any)
	var lifted []any
	kept := items[:0:0]
	lite := false
	for _, iv := range items {
		it, _ := iv.(map[string]any)
		if it != nil && it["type"] == "additional_tools" {
			lite = true
			ts, _ := it["tools"].([]any)
			for _, tv := range ts {
				t, _ := tv.(map[string]any)
				if t != nil && t["type"] == "namespace" && t["name"] == "functions" {
					inner, _ := t["tools"].([]any)
					lifted = append(lifted, inner...)
					continue
				}
				lifted = append(lifted, tv)
			}
			continue
		}
		if it != nil && it["namespace"] == "functions" {
			delete(it, "namespace")
		}
		kept = append(kept, iv)
	}
	if !lite {
		return false
	}
	m["input"] = kept
	if len(lifted) > 0 {
		tools, _ := m["tools"].([]any)
		m["tools"] = append(tools, lifted...)
	}
	if r, _ := m["reasoning"].(map[string]any); r != nil {
		delete(r, "context")
	}
	if cm, _ := m["client_metadata"].(map[string]any); cm != nil {
		for k := range cm {
			if strings.Contains(strings.ToLower(k), "responses_lite") {
				delete(cm, k)
			}
		}
	}
	return true
}
