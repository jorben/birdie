package wire

import (
	"encoding/json"
	"strings"
)

// OpenAI Chat Completions。
//
// 推理内容：上游的 reasoning_content（DeepSeek、vLLM 等）或 reasoning（OpenRouter、Ollama）都读；
// 写给客户端时用 reasoning_content。Chat 没有字段带回推理状态，按工具调用 id 暂存在 Memory 里
// （§7.8 第 3 条）。

type chatCodec struct{}

type chatContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
}

type chatToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	Custom struct {
		Name  string `json:"name"`
		Input string `json:"input"`
	} `json:"custom"`
}

type chatMessage struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content"`
	ReasoningContent *string         `json:"reasoning_content"`
	Reasoning        *string         `json:"reasoning"`
	ToolCalls        []chatToolCall  `json:"tool_calls"`
	ToolCallID       string          `json:"tool_call_id"`
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
	Tools    []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
		Custom struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"custom"`
	} `json:"tools"`
	ToolChoice          json.RawMessage `json:"tool_choice"`
	MaxTokens           int             `json:"max_tokens"`
	MaxCompletionTokens int             `json:"max_completion_tokens"`
	Temperature         *float64        `json:"temperature"`
	TopP                *float64        `json:"top_p"`
	Stop                json.RawMessage `json:"stop"`
	Stream              bool            `json:"stream"`
	ReasoningEffort     string          `json:"reasoning_effort"`
	ParallelToolCalls   *bool           `json:"parallel_tool_calls"`
}

// chatParts 读 content：字符串或内容数组。
func chatParts(raw json.RawMessage) []Part {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []Part{{Kind: Text, Text: s}}
	}
	var arr []chatContentPart
	_ = json.Unmarshal(raw, &arr)
	var out []Part
	for _, c := range arr {
		switch c.Type {
		case "text", "input_text", "output_text":
			if c.Text != "" {
				out = append(out, Part{Kind: Text, Text: c.Text})
			}
		case "image_url":
			if c.ImageURL.URL != "" {
				out = append(out, imagePart(c.ImageURL.URL))
			}
		}
	}
	return out
}

func (chatCodec) ParseRequest(body []byte, mem *Memory) (*Request, error) {
	var in chatRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, Invalid("request body is not valid JSON: " + err.Error())
	}
	req := &Request{Model: in.Model, Temp: in.Temperature, TopP: in.TopP, Stop: stopList(in.Stop), Stream: in.Stream,
		Effort: NormalizeEffort(in.ReasoningEffort), Parallel: in.ParallelToolCalls, MaxTokens: in.MaxCompletionTokens}
	if req.MaxTokens == 0 {
		req.MaxTokens = in.MaxTokens
	}
	var system []string
	for _, m := range in.Messages {
		switch m.Role {
		case "system", "developer":
			if t := textOf(chatParts(m.Content)); t != "" {
				system = append(system, t)
			}
		case "user":
			req.Messages = append(req.Messages, Message{Role: "user", Parts: chatParts(m.Content)})
		case "assistant":
			var parts []Part
			reasoning := ""
			if m.ReasoningContent != nil {
				reasoning = *m.ReasoningContent
			} else if m.Reasoning != nil {
				reasoning = *m.Reasoning
			}
			var stored []Part
			if len(m.ToolCalls) > 0 {
				stored = mem.Get(m.ToolCalls[0].ID)
			}
			switch {
			case len(stored) > 0:
				parts = append(parts, stored...)
			case reasoning != "":
				parts = append(parts, Part{Kind: Thinking, Text: reasoning})
			}
			parts = append(parts, chatParts(m.Content)...)
			for _, tc := range m.ToolCalls {
				if tc.Type == "custom" {
					parts = append(parts, Part{Kind: ToolCall, ID: tc.ID, Name: tc.Custom.Name, Args: customArgs(tc.Custom.Input), Custom: true})
					continue
				}
				parts = append(parts, Part{Kind: ToolCall, ID: tc.ID, Name: tc.Function.Name, Args: argsOrEmpty(json.RawMessage(tc.Function.Arguments))})
			}
			req.Messages = append(req.Messages, Message{Role: "assistant", Parts: parts})
		case "tool", "function":
			content := chatParts(m.Content)
			r := Part{Kind: ToolResult, CallID: m.ToolCallID}
			for _, c := range content {
				if c.Kind == Image {
					r.Images = append(r.Images, c)
				} else {
					r.Text += c.Text
				}
			}
			req.Messages = append(req.Messages, Message{Role: "user", Parts: []Part{r}})
		}
	}
	req.System = strings.Join(system, "\n\n")
	req.Messages = normalize(req.Messages)
	for _, t := range in.Tools {
		switch t.Type {
		case "function", "":
			req.Tools = append(req.Tools, Tool{Name: t.Function.Name, Description: t.Function.Description, Schema: t.Function.Parameters})
		case "custom":
			req.Tools = append(req.Tools, Tool{Name: t.Custom.Name, Description: t.Custom.Description, Custom: true})
		}
	}
	req.ToolChoice = chatToolChoice(in.ToolChoice)
	return req, nil
}

func chatToolChoice(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var v struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &v) == nil && v.Function.Name != "" {
		return "tool:" + v.Function.Name
	}
	return ""
}

func emptySchema(s json.RawMessage) json.RawMessage {
	if len(s) == 0 || string(s) == "null" {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return s
}

func (chatCodec) BuildRequest(req *Request, t Target) ([]byte, error) {
	out := map[string]any{"model": t.Model, "stream": req.Stream}
	var msgs []map[string]any
	if req.System != "" {
		msgs = append(msgs, map[string]any{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		if m.Role == "assistant" {
			msg := map[string]any{"role": "assistant"}
			var calls []map[string]any
			var reasoning strings.Builder
			for _, p := range m.Parts {
				switch p.Kind {
				case ToolCall:
					calls = append(calls, map[string]any{"id": p.ID, "type": "function",
						"function": map[string]any{"name": p.Name, "arguments": string(argsOrEmpty(p.Args))}})
				case Thinking:
					// 客户端自己带回的（State 为 nil）或来自这个 provider 的 Chat 上游，才作为 reasoning_content 发回
					if p.State == nil || p.State.Matches(Chat, t.Provider) {
						reasoning.WriteString(p.Text)
					}
				}
			}
			text := textOf(m.Parts)
			if text != "" || len(calls) == 0 {
				msg["content"] = text
			} else {
				msg["content"] = nil
			}
			if len(calls) > 0 {
				msg["tool_calls"] = calls
			}
			if reasoning.Len() > 0 {
				msg["reasoning_content"] = reasoning.String()
			}
			msgs = append(msgs, msg)
			continue
		}
		// user：工具结果拆成 tool 消息放在前面；工具结果里的图片 Chat 的 tool 消息装不下，放进随后的 user 消息
		var rest []Part
		var images []Part
		for _, p := range m.Parts {
			if p.Kind == ToolResult {
				text := p.Text
				if p.IsError && text == "" {
					text = "error"
				}
				msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": p.CallID, "content": text})
				images = append(images, p.Images...)
				continue
			}
			rest = append(rest, p)
		}
		rest = append(images, rest...)
		if len(rest) > 0 {
			msgs = append(msgs, map[string]any{"role": "user", "content": chatContent(rest)})
		}
	}
	out["messages"] = msgs
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, tl := range req.Tools {
			schema := emptySchema(tl.Schema)
			if tl.Custom {
				schema = customSchema
			}
			fn := map[string]any{"name": tl.Name, "parameters": schema}
			if tl.Description != "" {
				fn["description"] = tl.Description
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		}
		out["tools"] = tools
		if req.Parallel != nil {
			out["parallel_tool_calls"] = *req.Parallel
		}
	}
	switch tc := req.ToolChoice; {
	case tc == "auto" || tc == "none" || tc == "required":
		out["tool_choice"] = tc
	case strings.HasPrefix(tc, "tool:"):
		out["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": strings.TrimPrefix(tc, "tool:")}}
	}
	if req.MaxTokens > 0 {
		// OpenAI 的推理模型不认 max_tokens；兼容端点大多只认 max_tokens
		if strings.Contains(t.URL, "api.openai.com") {
			out["max_completion_tokens"] = req.MaxTokens
		} else {
			out["max_tokens"] = req.MaxTokens
		}
	}
	if req.Temp != nil {
		out["temperature"] = *req.Temp
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if len(req.Stop) > 0 {
		out["stop"] = req.Stop
	}
	if req.Effort != "" {
		out["reasoning_effort"] = openAIEffort(req.Effort)
	}
	if req.Stream {
		// 不加的话 OpenAI 兼容的上游在流式模式下不返回 token 数（docs/m1/01-plan.md §7.4 G2）
		out["stream_options"] = map[string]bool{"include_usage": true}
	}
	return json.Marshal(out)
}

// chatContent 写 user 消息的 content：只有一段文本时用字符串。
func chatContent(parts []Part) any {
	if len(parts) == 1 && parts[0].Kind == Text {
		return parts[0].Text
	}
	var arr []map[string]any
	for _, p := range parts {
		switch p.Kind {
		case Text:
			arr = append(arr, map[string]any{"type": "text", "text": p.Text})
		case Image:
			arr = append(arr, map[string]any{"type": "image_url", "image_url": map[string]string{"url": imageURL(p)}})
		}
	}
	return arr
}

type chatUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	PromptCacheHitTokens int `json:"prompt_cache_hit_tokens"` // DeepSeek
}

func (u *chatUsage) ir() Usage {
	cached := u.PromptTokensDetails.CachedTokens
	if cached == 0 {
		cached = u.PromptCacheHitTokens
	}
	return Usage{Input: u.PromptTokens, Output: u.CompletionTokens, CacheRead: cached, Reasoning: u.CompletionTokensDetails.ReasoningTokens}
}

// ChatUsage 从 Chat 响应（或流式的最后一块）里读用量；原样转发时用。
func ChatUsage(raw []byte) (Usage, string, bool) {
	var v struct {
		Model string     `json:"model"`
		Usage *chatUsage `json:"usage"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Usage == nil {
		return Usage{}, v.Model, false
	}
	return v.Usage.ir(), v.Model, true
}

func chatStop(s string) string {
	switch s {
	case "stop", "":
		return StopEnd
	case "length":
		return StopLength
	case "tool_calls", "function_call":
		return StopTool
	case "content_filter":
		return StopFilter
	}
	return StopEnd
}

func chatFinish(s string) string {
	switch s {
	case StopLength:
		return "length"
	case StopTool:
		return "tool_calls"
	case StopFilter:
		return "content_filter"
	}
	return "stop"
}

func (chatCodec) ParseResponse(body []byte, t Target) (*Response, error) {
	var v struct {
		ID      string `json:"id"`
		Model   string `json:"model"`
		Choices []struct {
			Message      chatMessage `json:"message"`
			FinishReason string      `json:"finish_reason"`
		} `json:"choices"`
		Usage chatUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, &Error{Status: 502, Type: ErrUpstream, Message: "upstream reply is not valid JSON"}
	}
	resp := &Response{ID: v.ID, Model: v.Model, Usage: v.Usage.ir()}
	if len(v.Choices) == 0 {
		resp.Stop = StopEnd
		return resp, nil
	}
	c := v.Choices[0]
	reasoning := ""
	if c.Message.ReasoningContent != nil {
		reasoning = *c.Message.ReasoningContent
	} else if c.Message.Reasoning != nil {
		reasoning = *c.Message.Reasoning
	}
	if reasoning != "" {
		resp.Parts = append(resp.Parts, Part{Kind: Thinking, Text: reasoning, State: &State{Proto: Chat, Provider: t.Provider}})
	}
	resp.Parts = append(resp.Parts, chatParts(c.Message.Content)...)
	for _, tc := range c.Message.ToolCalls {
		resp.Parts = append(resp.Parts, Part{Kind: ToolCall, ID: tc.ID, Name: tc.Function.Name, Args: argsOrEmpty(json.RawMessage(tc.Function.Arguments))})
	}
	resp.Stop = fixStop(chatStop(c.FinishReason), resp.Parts)
	return resp, nil
}

func chatUsageOut(u Usage) map[string]any {
	out := map[string]any{"prompt_tokens": u.Input, "completion_tokens": u.Output, "total_tokens": u.Input + u.Output}
	if u.CacheRead > 0 {
		out["prompt_tokens_details"] = map[string]int{"cached_tokens": u.CacheRead}
	}
	if u.Reasoning > 0 {
		out["completion_tokens_details"] = map[string]int{"reasoning_tokens": u.Reasoning}
	}
	return out
}

func (chatCodec) RenderResponse(resp *Response, c Client) []byte {
	rememberCalls(c.Mem, resp.Parts)
	msg := map[string]any{"role": "assistant"}
	var calls []map[string]any
	var reasoning strings.Builder
	for _, p := range resp.Parts {
		switch p.Kind {
		case Thinking:
			reasoning.WriteString(p.Text)
		case ToolCall:
			calls = append(calls, map[string]any{"id": p.ID, "type": "function",
				"function": map[string]any{"name": p.Name, "arguments": string(argsOrEmpty(p.Args))}})
		}
	}
	text := textOf(resp.Parts)
	if text != "" || len(calls) == 0 {
		msg["content"] = text
	} else {
		msg["content"] = nil
	}
	if reasoning.Len() > 0 {
		msg["reasoning_content"] = reasoning.String()
	}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
	}
	return mustJSON(map[string]any{
		"id": chatID(resp.ID), "object": "chat.completion", "created": nowUnix(), "model": c.Model,
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": chatFinish(fixStop(resp.Stop, resp.Parts))}},
		"usage":   chatUsageOut(resp.Usage),
	})
}

func chatID(id string) string {
	if strings.HasPrefix(id, "chatcmpl-") {
		return id
	}
	return newID("chatcmpl-")
}

func chatErrorType(t string) string {
	switch t {
	case ErrInvalid, ErrUnsupported:
		return "invalid_request_error"
	case ErrAuth:
		return "authentication_error"
	case ErrPermission:
		return "permission_error"
	case ErrNotFound:
		return "not_found_error"
	case ErrRateLimit:
		return "rate_limit_error"
	case ErrTimeout:
		return "timeout"
	}
	return "server_error"
}

func (chatCodec) RenderError(e *Error) []byte {
	code := any(nil)
	switch {
	case e.Code != "":
		code = e.Code
	case e.Type == ErrNotFound:
		code = "model_not_found"
	}
	return mustJSON(map[string]any{"error": map[string]any{"message": e.Message, "type": chatErrorType(e.Type), "code": code}})
}

func (c chatCodec) StreamError(w *SSEWriter, e *Error) {
	_ = w.Event("", json.RawMessage(c.RenderError(e)))
	_ = w.Event("", "[DONE]")
}

// chatDecoder：上游 Chat 流 → IR 事件。
type chatDecoder struct {
	t       Target
	b       *blocks
	started bool
	tools   map[int]int // 上游 tool_calls 的 index → 段的 Index
	stop    string
	usage   Usage
	model   string
}

func (chatCodec) NewDecoder(t Target) Decoder {
	return &chatDecoder{t: t, b: newBlocks(), tools: map[int]int{}}
}

func (d *chatDecoder) Feed(ev SSE) ([]Event, bool, error) {
	data := strings.TrimSpace(string(ev.Data))
	if data == "[DONE]" {
		return nil, true, nil
	}
	var chunk struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Delta        chatMessage `json:"delta"`
			FinishReason *string     `json:"finish_reason"`
		} `json:"choices"`
		Usage *chatUsage `json:"usage"`
	}
	if err := json.Unmarshal(ev.Data, &chunk); err != nil {
		return nil, false, nil // 不认识的行（个别上游的注释）跳过
	}
	var out []Event
	if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
		return []Event{streamError(chunk.Error)}, true, nil
	}
	if !d.started {
		d.started = true
		d.model = chunk.Model
		out = append(out, Event{Type: EvStart, ID: chunk.ID, Model: chunk.Model})
	}
	if chunk.Usage != nil {
		d.usage = chunk.Usage.ir()
	}
	if len(chunk.Choices) == 0 {
		return out, false, nil
	}
	c := chunk.Choices[0]
	reasoning := ""
	if c.Delta.ReasoningContent != nil {
		reasoning = *c.Delta.ReasoningContent
	} else if c.Delta.Reasoning != nil {
		reasoning = *c.Delta.Reasoning
	}
	if reasoning != "" {
		out = append(out, d.b.ensure(Thinking)...)
		d.b.state = &State{Proto: Chat, Provider: d.t.Provider}
		out = append(out, d.b.delta(reasoning))
	}
	if text := textOf(chatParts(c.Delta.Content)); text != "" {
		out = append(out, d.b.ensure(Text)...)
		out = append(out, d.b.delta(text))
	}
	for i, tc := range c.Delta.ToolCalls {
		idx := i
		if tc.Index != nil {
			idx = *tc.Index
		}
		blk, ok := d.tools[idx]
		if !ok {
			id := tc.ID
			if id == "" {
				id = newID("call_")
			}
			out = append(out, d.b.startTool(id, tc.Function.Name, false)...)
			blk = d.b.open
			d.tools[idx] = blk
		}
		if tc.Function.Arguments != "" {
			out = append(out, Event{Type: EvDelta, Index: blk, Text: tc.Function.Arguments})
		}
	}
	if c.FinishReason != nil && *c.FinishReason != "" {
		d.stop = chatStop(*c.FinishReason)
	}
	return out, false, nil
}

func (d *chatDecoder) End() []Event {
	out := d.b.close()
	if !d.started {
		out = append([]Event{{Type: EvStart, Model: d.model}}, out...)
	}
	stop := d.stop
	if len(d.tools) > 0 && (stop == "" || stop == StopEnd) {
		stop = StopTool
	}
	if stop == "" {
		stop = StopEnd
	}
	return append(out, Event{Type: EvDone, Stop: stop, Usage: d.usage})
}

// chatEncoder：IR 事件 → 客户端的 Chat 流。
type chatEncoder struct {
	w     *SSEWriter
	c     Client
	col   *collector
	id    string
	tools map[int]int // 段的 Index → tool_calls 的 index
	role  bool
}

func (chatCodec) NewEncoder(w *SSEWriter, c Client) Encoder {
	return &chatEncoder{w: w, c: c, col: newCollector(), id: newID("chatcmpl-"), tools: map[int]int{}}
}

func (e *chatEncoder) chunk(delta map[string]any, finish any) error {
	if !e.role {
		e.role = true
		delta["role"] = "assistant"
	}
	return e.w.Event("", map[string]any{"id": e.id, "object": "chat.completion.chunk", "created": nowUnix(), "model": e.c.Model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
}

func (e *chatEncoder) Write(ev Event) error {
	e.col.add(ev)
	switch ev.Type {
	case EvBlockStart:
		if ev.Kind == ToolCall {
			n := len(e.tools)
			e.tools[ev.Index] = n
			return e.chunk(map[string]any{"tool_calls": []any{map[string]any{"index": n, "id": ev.ID, "type": "function",
				"function": map[string]any{"name": ev.Name, "arguments": ""}}}}, nil)
		}
	case EvDelta:
		if ev.Text == "" {
			return nil
		}
		if n, ok := e.tools[ev.Index]; ok {
			return e.chunk(map[string]any{"tool_calls": []any{map[string]any{"index": n, "function": map[string]any{"arguments": ev.Text}}}}, nil)
		}
		if p := e.col.current(); p != nil && p.Kind == Thinking {
			return e.chunk(map[string]any{"reasoning_content": ev.Text}, nil)
		}
		return e.chunk(map[string]any{"content": ev.Text}, nil)
	case EvDone:
		rememberCalls(e.c.Mem, e.col.parts)
		if err := e.chunk(map[string]any{}, chatFinish(fixStop(ev.Stop, e.col.parts))); err != nil {
			return err
		}
		if e.c.IncludeUsage {
			if err := e.w.Event("", map[string]any{"id": e.id, "object": "chat.completion.chunk", "created": nowUnix(), "model": e.c.Model,
				"choices": []any{}, "usage": chatUsageOut(ev.Usage)}); err != nil {
				return err
			}
		}
		return e.w.Event("", "[DONE]")
	}
	return nil
}
