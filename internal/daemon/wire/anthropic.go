package wire

import (
	"encoding/json"
	"strings"
)

// Anthropic Messages。
//
// 推理状态放在 thinking 块的 signature 里：上游不是 Anthropic 时，signature 是 Seal 封装的状态；
// redacted_thinking 只有 Anthropic 上游会给，原样存进 State.Data。

type anthropicCodec struct{}

type anthBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
	Source    struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
		URL       string `json:"url"`
	} `json:"source"`
}

type anthRequest struct {
	Model    string          `json:"model"`
	System   json.RawMessage `json:"system"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	} `json:"tools"`
	ToolChoice *struct {
		Type                   string `json:"type"`
		Name                   string `json:"name"`
		DisableParallelToolUse bool   `json:"disable_parallel_tool_use"`
	} `json:"tool_choice"`
	MaxTokens     int      `json:"max_tokens"`
	Temperature   *float64 `json:"temperature"`
	TopP          *float64 `json:"top_p"`
	StopSequences []string `json:"stop_sequences"`
	Stream        bool     `json:"stream"`
	Thinking      *struct {
		Type         string `json:"type"`
		BudgetTokens int    `json:"budget_tokens"`
	} `json:"thinking"`
	OutputConfig *struct {
		Effort string `json:"effort"`
	} `json:"output_config"`
}

// anthBlocks 读 content：字符串或块数组。
func anthBlocks(raw json.RawMessage) []anthBlock {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []anthBlock{{Type: "text", Text: s}}
	}
	var out []anthBlock
	_ = json.Unmarshal(raw, &out)
	return out
}

func anthImage(b anthBlock) (Part, bool) {
	switch b.Source.Type {
	case "base64":
		return Part{Kind: Image, MediaType: b.Source.MediaType, Data: b.Source.Data}, true
	case "url":
		return Part{Kind: Image, URL: b.Source.URL}, true
	}
	return Part{}, false
}

// anthThinkingState 是客户端带回的 thinking 块的状态：封装过的拆开，Anthropic 自己的签名来源未知。
func anthThinkingState(b anthBlock) *State {
	if b.Type == "redacted_thinking" {
		if st := Unseal(b.Data); st != nil {
			return st
		}
		return &State{Proto: Anthropic, Data: mustJSON(map[string]string{"redacted": b.Data})}
	}
	if st := Unseal(b.Signature); st != nil {
		return st
	}
	return &State{Proto: Anthropic, Data: mustJSON(map[string]string{"thinking": b.Thinking, "signature": b.Signature})}
}

func (anthropicCodec) ParseRequest(body []byte, _ *Memory) (*Request, error) {
	var in anthRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, Invalid("request body is not valid JSON: " + err.Error())
	}
	req := &Request{Model: in.Model, MaxTokens: in.MaxTokens, Temp: in.Temperature, TopP: in.TopP, Stop: in.StopSequences, Stream: in.Stream}
	var system []string
	for _, b := range anthBlocks(in.System) {
		if b.Type == "text" && b.Text != "" {
			system = append(system, b.Text)
		}
	}
	req.System = strings.Join(system, "\n\n")
	for _, m := range in.Messages {
		msg := Message{Role: m.Role}
		if msg.Role != "assistant" {
			msg.Role = "user"
		}
		for _, b := range anthBlocks(m.Content) {
			switch b.Type {
			case "text":
				if b.Text != "" {
					msg.Parts = append(msg.Parts, Part{Kind: Text, Text: b.Text})
				}
			case "image":
				if p, ok := anthImage(b); ok {
					msg.Parts = append(msg.Parts, p)
				}
			case "tool_use":
				msg.Parts = append(msg.Parts, Part{Kind: ToolCall, ID: b.ID, Name: b.Name, Args: argsOrEmpty(b.Input)})
			case "tool_result":
				r := Part{Kind: ToolResult, CallID: b.ToolUseID, IsError: b.IsError}
				for _, c := range anthBlocks(b.Content) {
					switch c.Type {
					case "text":
						if r.Text != "" {
							r.Text += "\n"
						}
						r.Text += c.Text
					case "image":
						if p, ok := anthImage(c); ok {
							r.Images = append(r.Images, p)
						}
					}
				}
				msg.Parts = append(msg.Parts, r)
			case "thinking", "redacted_thinking":
				msg.Parts = append(msg.Parts, Part{Kind: Thinking, Text: b.Thinking, State: anthThinkingState(b)})
			}
		}
		req.Messages = append(req.Messages, msg)
	}
	req.Messages = normalize(req.Messages)
	for _, t := range in.Tools {
		// 带 type 的是 Anthropic 的服务端工具（web_search、bash……），别的上游跑不了
		if t.Type != "" && t.Type != "custom" {
			continue
		}
		req.Tools = append(req.Tools, Tool{Name: t.Name, Description: t.Description, Schema: t.InputSchema})
	}
	if tc := in.ToolChoice; tc != nil {
		switch tc.Type {
		case "auto":
			req.ToolChoice = "auto"
		case "any":
			req.ToolChoice = "required"
		case "none":
			req.ToolChoice = "none"
		case "tool":
			req.ToolChoice = "tool:" + tc.Name
		}
		if tc.DisableParallelToolUse {
			f := false
			req.Parallel = &f
		}
	}
	if th := in.Thinking; th != nil {
		switch th.Type {
		case "enabled":
			req.Effort = effortForBudget(th.BudgetTokens)
		case "adaptive":
			req.Effort = "medium"
		case "disabled":
			req.Effort = "none"
		}
	}
	if oc := in.OutputConfig; oc != nil && oc.Effort != "" && req.Effort != "none" {
		if e := NormalizeEffort(oc.Effort); e != "" {
			req.Effort = e
		}
	}
	return req, nil
}

// anthToolID：Anthropic 要求工具调用的 id 只含字母、数字、_ 和 -（Kimi 的是 functions.Bash:0 这样的）。
func anthToolID(id string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, id)
}

func anthImageOut(p Part) map[string]any {
	if p.Data != "" {
		return map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": p.MediaType, "data": p.Data}}
	}
	return map[string]any{"type": "image", "source": map[string]any{"type": "url", "url": p.URL}}
}

// anthThinkingOut 把推理还给 Anthropic 上游：只还来源是它的，其余丢掉（§7.8）。
func anthThinkingOut(p Part, provider string) map[string]any {
	if !p.State.Matches(Anthropic, provider) {
		return nil
	}
	var d struct {
		Thinking  string `json:"thinking"`
		Signature string `json:"signature"`
		Redacted  string `json:"redacted"`
	}
	if json.Unmarshal(p.State.Data, &d) != nil {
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

// DefaultMaxTokens 是 Anthropic 上游要求 max_tokens、客户端又没给、目录里也查不到时用的值。
const DefaultMaxTokens = 16384

func (anthropicCodec) BuildRequest(req *Request, t Target) ([]byte, error) {
	out := map[string]any{"model": t.Model, "stream": req.Stream}
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = DefaultMaxTokens
		if t.MaxOutput > 0 {
			maxTokens = min(t.MaxOutput, 32000)
		}
	}
	out["max_tokens"] = maxTokens
	if req.System != "" {
		out["system"] = req.System
	}
	var msgs []map[string]any
	lastAssistantNeedsThinking := false
	for _, m := range req.Messages {
		var content []map[string]any
		hasThinking, hasCall := false, false
		for _, p := range m.Parts {
			switch p.Kind {
			case Text:
				if p.Text != "" {
					content = append(content, map[string]any{"type": "text", "text": p.Text})
				}
			case Image:
				content = append(content, anthImageOut(p))
			case Thinking:
				if m.Role == "assistant" {
					if b := anthThinkingOut(p, t.Provider); b != nil {
						content = append(content, b)
						hasThinking = true
					}
				}
			case ToolCall:
				hasCall = true
				content = append(content, map[string]any{"type": "tool_use", "id": anthToolID(p.ID), "name": p.Name, "input": argsOrEmpty(p.Args)})
			case ToolResult:
				r := map[string]any{"type": "tool_result", "tool_use_id": anthToolID(p.CallID)}
				if len(p.Images) == 0 {
					r["content"] = p.Text
				} else {
					var blocks []map[string]any
					if p.Text != "" {
						blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
					}
					for _, img := range p.Images {
						blocks = append(blocks, anthImageOut(img))
					}
					r["content"] = blocks
				}
				if p.IsError {
					r["is_error"] = true
				}
				content = append(content, r)
			}
		}
		if len(content) == 0 {
			continue
		}
		if m.Role == "assistant" {
			lastAssistantNeedsThinking = hasCall && !hasThinking
		}
		msgs = append(msgs, map[string]any{"role": m.Role, "content": content})
	}
	out["messages"] = msgs
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, tl := range req.Tools {
			schema := emptySchema(tl.Schema)
			if tl.Custom {
				schema = customSchema
			}
			tool := map[string]any{"name": tl.Name, "input_schema": schema}
			if tl.Description != "" {
				tool["description"] = tl.Description
			}
			tools = append(tools, tool)
		}
		out["tools"] = tools
	}
	var choice map[string]any
	switch tc := req.ToolChoice; {
	case tc == "auto":
		choice = map[string]any{"type": "auto"}
	case tc == "required":
		choice = map[string]any{"type": "any"}
	case tc == "none":
		choice = map[string]any{"type": "none"}
	case strings.HasPrefix(tc, "tool:"):
		choice = map[string]any{"type": "tool", "name": strings.TrimPrefix(tc, "tool:")}
	}
	if req.Parallel != nil && !*req.Parallel && len(req.Tools) > 0 {
		if choice == nil {
			choice = map[string]any{"type": "auto"}
		}
		choice["disable_parallel_tool_use"] = true
	}
	if choice != nil && len(req.Tools) > 0 {
		out["tool_choice"] = choice
	}
	if len(req.Stop) > 0 {
		out["stop_sequences"] = req.Stop
	}
	thinking := false
	if budget := budgetFor(req.Effort); budget > 0 {
		// 降级（§7.8 第 4 条）：上一轮的推理带不回来时，开着推理的请求会被 Anthropic 拒绝
		// （带工具调用的 assistant 消息必须以 thinking 块开头）；强制调用工具时也不能开推理
		forced := choice != nil && (choice["type"] == "any" || choice["type"] == "tool")
		if lastAssistantNeedsThinking {
			req.Notes = append(req.Notes, "thinking off for this request: the last tool-calling turn's reasoning couldn't be carried back to "+t.Provider)
		}
		if !lastAssistantNeedsThinking && !forced {
			budget = min(budget, maxTokens-1024)
			if budget >= 1024 {
				out["thinking"] = map[string]any{"type": "enabled", "budget_tokens": budget}
				thinking = true
			}
		}
	}
	if !thinking {
		// 开着推理时 Anthropic 不接受 temperature、top_p 的自定义值
		if req.Temp != nil {
			out["temperature"] = *req.Temp
		}
		if req.TopP != nil {
			out["top_p"] = *req.TopP
		}
	}
	return json.Marshal(out)
}

type anthUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

func (u anthUsage) ir() Usage {
	return Usage{Input: u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens, Output: u.OutputTokens,
		CacheRead: u.CacheReadInputTokens, CacheWrite: u.CacheCreationInputTokens}
}

func anthUsageOut(u Usage) map[string]any {
	return map[string]any{"input_tokens": max(u.Input-u.CacheRead-u.CacheWrite, 0), "output_tokens": u.Output,
		"cache_read_input_tokens": u.CacheRead, "cache_creation_input_tokens": u.CacheWrite}
}

func anthStop(s string) string {
	switch s {
	case "max_tokens":
		return StopLength
	case "tool_use":
		return StopTool
	case "refusal":
		return StopFilter
	}
	return StopEnd
}

func anthStopOut(s string) string {
	switch s {
	case StopLength:
		return "max_tokens"
	case StopTool:
		return "tool_use"
	case StopFilter:
		return "refusal"
	}
	return "end_turn"
}

func anthThinkingPart(b anthBlock, provider string) Part {
	if b.Type == "redacted_thinking" {
		return Part{Kind: Thinking, State: &State{Proto: Anthropic, Provider: provider, Data: mustJSON(map[string]string{"redacted": b.Data})}}
	}
	return Part{Kind: Thinking, Text: b.Thinking, State: &State{Proto: Anthropic, Provider: provider,
		Data: mustJSON(map[string]string{"thinking": b.Thinking, "signature": b.Signature})}}
}

func (anthropicCodec) ParseResponse(body []byte, t Target) (*Response, error) {
	var v struct {
		ID         string      `json:"id"`
		Model      string      `json:"model"`
		Content    []anthBlock `json:"content"`
		StopReason string      `json:"stop_reason"`
		Usage      anthUsage   `json:"usage"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, &Error{Status: 502, Type: ErrUpstream, Message: "upstream reply is not valid JSON"}
	}
	resp := &Response{ID: v.ID, Model: v.Model, Usage: v.Usage.ir()}
	for _, b := range v.Content {
		switch b.Type {
		case "text":
			resp.Parts = append(resp.Parts, Part{Kind: Text, Text: b.Text})
		case "thinking", "redacted_thinking":
			resp.Parts = append(resp.Parts, anthThinkingPart(b, t.Provider))
		case "tool_use":
			resp.Parts = append(resp.Parts, Part{Kind: ToolCall, ID: b.ID, Name: b.Name, Args: argsOrEmpty(b.Input)})
		}
	}
	resp.Stop = fixStop(anthStop(v.StopReason), resp.Parts)
	return resp, nil
}

// AnthropicUsage 从 Anthropic 的非流式响应或流式事件（message_start、message_delta）里读用量。
func AnthropicUsage(raw []byte) (Usage, string, bool) {
	var v struct {
		Model   string     `json:"model"`
		Usage   *anthUsage `json:"usage"`
		Message *struct {
			Model string     `json:"model"`
			Usage *anthUsage `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return Usage{}, "", false
	}
	if v.Message != nil && v.Message.Usage != nil {
		return v.Message.Usage.ir(), v.Message.Model, true
	}
	if v.Usage != nil {
		return v.Usage.ir(), v.Model, true
	}
	return Usage{}, "", false
}

func anthPartsOut(parts []Part, custom bool) []map[string]any {
	content := []map[string]any{}
	for _, p := range parts {
		switch p.Kind {
		case Text:
			content = append(content, map[string]any{"type": "text", "text": p.Text})
		case Thinking:
			content = append(content, map[string]any{"type": "thinking", "thinking": p.Text, "signature": Seal(p.State)})
		case ToolCall:
			content = append(content, map[string]any{"type": "tool_use", "id": p.ID, "name": p.Name, "input": argsOrEmpty(p.Args)})
		}
	}
	return content
}

func (anthropicCodec) RenderResponse(resp *Response, c Client) []byte {
	return mustJSON(map[string]any{
		"id": anthID(resp.ID), "type": "message", "role": "assistant", "model": c.Model,
		"content":     anthPartsOut(resp.Parts, false),
		"stop_reason": anthStopOut(fixStop(resp.Stop, resp.Parts)), "stop_sequence": nil,
		"usage": anthUsageOut(resp.Usage),
	})
}

func anthID(id string) string {
	if strings.HasPrefix(id, "msg_") {
		return id
	}
	return newID("msg_")
}

func anthErrorType(t string) string {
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
	case ErrOverloaded:
		return "overloaded_error"
	case ErrTimeout:
		return "timeout_error"
	}
	return "api_error"
}

func (anthropicCodec) RenderError(e *Error) []byte {
	return mustJSON(map[string]any{"type": "error", "error": map[string]any{"type": anthErrorType(e.Type), "message": e.Message}})
}

func (c anthropicCodec) StreamError(w *SSEWriter, e *Error) {
	_ = w.Event("error", json.RawMessage(c.RenderError(e)))
}

// anthDecoder：上游 Anthropic 流 → IR 事件。
type anthDecoder struct {
	t       Target
	index   map[int]int // 上游块的 index → IR 段的 Index；跳过的块不在里面
	next    int
	kinds   map[int]string
	think   map[int]*strings.Builder
	sig     map[int]string
	data    map[int]string
	usage   anthUsage
	stop    string
	started bool
	sawTool bool
}

func (anthropicCodec) NewDecoder(t Target) Decoder {
	return &anthDecoder{t: t, index: map[int]int{}, kinds: map[int]string{}, think: map[int]*strings.Builder{}, sig: map[int]string{}, data: map[int]string{}}
}

func (d *anthDecoder) Feed(ev SSE) ([]Event, bool, error) {
	var v struct {
		Type    string `json:"type"`
		Message struct {
			ID    string    `json:"id"`
			Model string    `json:"model"`
			Usage anthUsage `json:"usage"`
		} `json:"message"`
		Index        int       `json:"index"`
		ContentBlock anthBlock `json:"content_block"`
		Delta        struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			Signature   string `json:"signature"`
			PartialJSON string `json:"partial_json"`
			StopReason  string `json:"stop_reason"`
		} `json:"delta"`
		Usage *anthUsage      `json:"usage"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(ev.Data, &v) != nil {
		return nil, false, nil
	}
	switch v.Type {
	case "message_start":
		d.started = true
		d.usage = v.Message.Usage
		return []Event{{Type: EvStart, ID: v.Message.ID, Model: v.Message.Model}}, false, nil
	case "content_block_start":
		b := v.ContentBlock
		ev := Event{Type: EvBlockStart, Index: d.next}
		switch b.Type {
		case "text":
			ev.Kind = Text
		case "thinking", "redacted_thinking":
			ev.Kind = Thinking
			d.think[v.Index] = &strings.Builder{}
			d.data[v.Index] = b.Data
		case "tool_use":
			ev.Kind, ev.ID, ev.Name = ToolCall, b.ID, b.Name
			d.sawTool = true
		default:
			return nil, false, nil // 服务端工具等：别的协议表达不了
		}
		d.index[v.Index] = d.next
		d.kinds[v.Index] = b.Type
		d.next++
		out := []Event{ev}
		if b.Type == "text" && b.Text != "" {
			out = append(out, Event{Type: EvDelta, Index: ev.Index, Text: b.Text})
		}
		return out, false, nil
	case "content_block_delta":
		idx, ok := d.index[v.Index]
		if !ok {
			return nil, false, nil
		}
		switch v.Delta.Type {
		case "text_delta":
			return []Event{{Type: EvDelta, Index: idx, Text: v.Delta.Text}}, false, nil
		case "thinking_delta":
			d.think[v.Index].WriteString(v.Delta.Thinking)
			return []Event{{Type: EvDelta, Index: idx, Text: v.Delta.Thinking}}, false, nil
		case "signature_delta":
			d.sig[v.Index] += v.Delta.Signature
		case "input_json_delta":
			return []Event{{Type: EvDelta, Index: idx, Text: v.Delta.PartialJSON}}, false, nil
		}
		return nil, false, nil
	case "content_block_stop":
		idx, ok := d.index[v.Index]
		if !ok {
			return nil, false, nil
		}
		ev := Event{Type: EvBlockStop, Index: idx}
		switch d.kinds[v.Index] {
		case "thinking":
			ev.State = &State{Proto: Anthropic, Provider: d.t.Provider,
				Data: mustJSON(map[string]string{"thinking": d.think[v.Index].String(), "signature": d.sig[v.Index]})}
		case "redacted_thinking":
			ev.State = &State{Proto: Anthropic, Provider: d.t.Provider, Data: mustJSON(map[string]string{"redacted": d.data[v.Index]})}
		}
		return []Event{ev}, false, nil
	case "message_delta":
		if v.Delta.StopReason != "" {
			d.stop = anthStop(v.Delta.StopReason)
		}
		if u := v.Usage; u != nil {
			// message_delta 里的用量是累计值；只覆盖给出的字段
			if u.OutputTokens > 0 {
				d.usage.OutputTokens = u.OutputTokens
			}
			if u.InputTokens > 0 {
				d.usage.InputTokens = u.InputTokens
			}
			if u.CacheReadInputTokens > 0 {
				d.usage.CacheReadInputTokens = u.CacheReadInputTokens
			}
			if u.CacheCreationInputTokens > 0 {
				d.usage.CacheCreationInputTokens = u.CacheCreationInputTokens
			}
		}
	case "message_stop":
		return nil, true, nil
	case "error":
		return []Event{streamError(v.Error)}, true, nil
	}
	return nil, false, nil
}

func (d *anthDecoder) End() []Event {
	var out []Event
	if !d.started {
		out = append(out, Event{Type: EvStart})
	}
	stop := d.stop
	if stop == "" {
		stop = StopEnd
		if d.sawTool {
			stop = StopTool
		}
	}
	return append(out, Event{Type: EvDone, Stop: stop, Usage: d.usage.ir()})
}

// anthEncoder：IR 事件 → 客户端的 Anthropic 流。
type anthEncoder struct {
	w       *SSEWriter
	c       Client
	col     *collector
	started bool
}

func (anthropicCodec) NewEncoder(w *SSEWriter, c Client) Encoder {
	return &anthEncoder{w: w, c: c, col: newCollector()}
}

func (e *anthEncoder) start() error {
	if e.started {
		return nil
	}
	e.started = true
	return e.w.Event("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": newID("msg_"), "type": "message", "role": "assistant", "model": e.c.Model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": map[string]int{"input_tokens": 0, "output_tokens": 0}}})
}

func (e *anthEncoder) Write(ev Event) error {
	e.col.add(ev)
	if ev.Type != EvError {
		if err := e.start(); err != nil {
			return err
		}
	}
	switch ev.Type {
	case EvBlockStart:
		var block map[string]any
		switch ev.Kind {
		case Text:
			block = map[string]any{"type": "text", "text": ""}
		case Thinking:
			block = map[string]any{"type": "thinking", "thinking": "", "signature": ""}
		case ToolCall:
			block = map[string]any{"type": "tool_use", "id": ev.ID, "name": ev.Name, "input": map[string]any{}}
		}
		return e.w.Event("content_block_start", map[string]any{"type": "content_block_start", "index": ev.Index, "content_block": block})
	case EvDelta:
		if ev.Text == "" {
			return nil
		}
		var delta map[string]any
		switch p := e.col.current(); {
		case p == nil:
			return nil
		case p.Kind == ToolCall:
			delta = map[string]any{"type": "input_json_delta", "partial_json": ev.Text}
		case p.Kind == Thinking:
			delta = map[string]any{"type": "thinking_delta", "thinking": ev.Text}
		default:
			delta = map[string]any{"type": "text_delta", "text": ev.Text}
		}
		return e.w.Event("content_block_delta", map[string]any{"type": "content_block_delta", "index": ev.Index, "delta": delta})
	case EvBlockStop:
		if ev.State != nil {
			if err := e.w.Event("content_block_delta", map[string]any{"type": "content_block_delta", "index": ev.Index,
				"delta": map[string]any{"type": "signature_delta", "signature": Seal(ev.State)}}); err != nil {
				return err
			}
		}
		return e.w.Event("content_block_stop", map[string]any{"type": "content_block_stop", "index": ev.Index})
	case EvDone:
		if err := e.w.Event("message_delta", map[string]any{"type": "message_delta",
			"delta": map[string]any{"stop_reason": anthStopOut(fixStop(ev.Stop, e.col.parts)), "stop_sequence": nil},
			"usage": anthUsageOut(ev.Usage)}); err != nil {
			return err
		}
		return e.w.Event("message_stop", map[string]any{"type": "message_stop"})
	}
	return nil
}
