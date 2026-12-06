package wire

import (
	"encoding/json"
	"strings"
)

// OpenAI Responses。
//
// 推理状态放在 reasoning 项的 encrypted_content 里（上游不是 Responses 时是 Seal 封装的状态）。
// 发往 Responses 上游时 store 设为 false：网关不依赖上游保存的历史，也不让上游保存对话；
// previous_response_id 依赖上游的历史，转到别的协议时还原不了，由 gateway 拒绝（§7.4 G3）。

type responsesCodec struct{}

type respContent struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	Refusal  string `json:"refusal"`
	ImageURL string `json:"image_url"`
}

type respItem struct {
	Type             string          `json:"type"`
	ID               string          `json:"id"`
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content"`
	CallID           string          `json:"call_id"`
	Name             string          `json:"name"`
	Arguments        string          `json:"arguments"`
	Input            string          `json:"input"`
	Output           json.RawMessage `json:"output"`
	Summary          []respContent   `json:"summary"`
	EncryptedContent string          `json:"encrypted_content"`
	Status           string          `json:"status"`
	Namespace        string          `json:"namespace"`
	Tools            []respTool      `json:"tools"` // additional_tools 项
}

// respTool 是 Responses 请求里的一个工具；namespace 里套着别的工具（Codex 0.174 起）。
type respTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	Tools       []respTool      `json:"tools"`
}

// respTools 把工具展开成 IR 的工具：function、custom 照收；namespace 里的工具展开成
// <namespace>__<name>，Codex 自己的 functions 这一组按没有 namespace 处理（参照 magpie
// additional_tools.go）。其余（web_search、local_shell、file_search……）是 OpenAI 的内置工具，
// 别的上游跑不了。
func respTools(ts []respTool, namespace string, out []Tool) []Tool {
	for _, t := range ts {
		name := t.Name
		if namespace != "" && namespace != liteNamespace {
			name = namespace + "__" + t.Name
		}
		switch t.Type {
		case "function":
			out = append(out, Tool{Name: name, Description: t.Description, Schema: t.Parameters, Namespace: namespace, Original: t.Name})
		case "custom":
			out = append(out, Tool{Name: name, Description: t.Description, Custom: true, Namespace: namespace, Original: t.Name})
		case "namespace":
			out = respTools(t.Tools, t.Name, out)
		}
	}
	return out
}

// flatName 是 namespace 里的工具发给别的协议时的名字：<namespace>__<name>；functions 这一组不加前缀。
func flatName(namespace, name string) string {
	if namespace == "" || namespace == liteNamespace {
		return name
	}
	return namespace + "__" + name
}

// liteNamespace 是 Codex 的 Responses Lite 把普通工具放进去的 namespace：Codex 读回调用时把它当作
// 没有 namespace。
const liteNamespace = "functions"

type respRequest struct {
	Model              string          `json:"model"`
	Instructions       string          `json:"instructions"`
	Input              json.RawMessage `json:"input"`
	Tools              []respTool      `json:"tools"`
	ToolChoice         json.RawMessage `json:"tool_choice"`
	MaxOutputTokens    int             `json:"max_output_tokens"`
	Temperature        *float64        `json:"temperature"`
	TopP               *float64        `json:"top_p"`
	Stream             bool            `json:"stream"`
	ParallelToolCalls  *bool           `json:"parallel_tool_calls"`
	PreviousResponseID string          `json:"previous_response_id"`
	Reasoning          *struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
}

// respContentParts 读消息的 content：字符串或内容数组。
func respContentParts(raw json.RawMessage) []Part {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil
		}
		return []Part{{Kind: Text, Text: s}}
	}
	var arr []respContent
	_ = json.Unmarshal(raw, &arr)
	var out []Part
	for _, c := range arr {
		switch c.Type {
		case "input_text", "output_text", "text":
			if c.Text != "" {
				out = append(out, Part{Kind: Text, Text: c.Text})
			}
		case "refusal":
			if c.Refusal != "" {
				out = append(out, Part{Kind: Text, Text: c.Refusal})
			}
		case "input_image":
			if c.ImageURL != "" {
				out = append(out, imagePart(c.ImageURL))
			}
		}
	}
	return out
}

// summaryOut 是写回上游的 reasoning 项的 summary：只有 type 和 text。respContent 是读各种内容用的
// 通用结构，直接序列化会多出空的 refusal、image_url，ChatGPT 的后端按未知参数拒绝（W12 实测）。
func summaryOut(s []respContent) []any {
	out := []any{}
	for _, c := range s {
		typ := c.Type
		if typ == "" {
			typ = "summary_text"
		}
		out = append(out, map[string]string{"type": typ, "text": c.Text})
	}
	return out
}

func summaryText(s []respContent) string {
	var texts []string
	for _, c := range s {
		if c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	return strings.Join(texts, "\n\n")
}

func (responsesCodec) ParseRequest(body []byte, _ *Memory) (*Request, error) {
	var extra []respTool // additional_tools 项里的工具
	var in respRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, Invalid("request body is not valid JSON: " + err.Error())
	}
	req := &Request{Model: in.Model, MaxTokens: in.MaxOutputTokens, Temp: in.Temperature, TopP: in.TopP, Stream: in.Stream,
		Parallel: in.ParallelToolCalls, PreviousResponseID: in.PreviousResponseID}
	if in.Reasoning != nil {
		req.Effort = NormalizeEffort(in.Reasoning.Effort)
	}
	system := []string{}
	if in.Instructions != "" {
		system = append(system, in.Instructions)
	}
	var s string
	if json.Unmarshal(in.Input, &s) == nil {
		req.Messages = []Message{{Role: "user", Parts: []Part{{Kind: Text, Text: s}}}}
	} else {
		var items []respItem
		if len(in.Input) > 0 {
			if err := json.Unmarshal(in.Input, &items); err != nil {
				return nil, Invalid("input is neither a string nor a list of items")
			}
		}
		for _, it := range items {
			typ := it.Type
			if typ == "" && it.Role != "" {
				typ = "message"
			}
			switch typ {
			case "message":
				parts := respContentParts(it.Content)
				switch it.Role {
				case "system", "developer":
					if t := textOf(parts); t != "" {
						system = append(system, t)
					}
				case "assistant":
					req.Messages = append(req.Messages, Message{Role: "assistant", Parts: parts})
				default:
					req.Messages = append(req.Messages, Message{Role: "user", Parts: parts})
				}
			case "additional_tools":
				// Codex 的 Responses Lite：工具放在 input 的第一项里，不在 tools（参照 magpie additional_tools.go）
				extra = append(extra, it.Tools...)
			case "function_call":
				req.Messages = append(req.Messages, Message{Role: "assistant", Parts: []Part{{Kind: ToolCall, ID: it.CallID, Name: flatName(it.Namespace, it.Name), Args: argsOrEmpty(json.RawMessage(it.Arguments))}}})
			case "custom_tool_call":
				req.Messages = append(req.Messages, Message{Role: "assistant", Parts: []Part{{Kind: ToolCall, ID: it.CallID, Name: flatName(it.Namespace, it.Name), Args: customArgs(it.Input), Custom: true}}})
			case "function_call_output", "custom_tool_call_output":
				r := Part{Kind: ToolResult, CallID: it.CallID}
				var out string
				if json.Unmarshal(it.Output, &out) == nil {
					r.Text = out
				} else {
					for _, c := range respContentParts(it.Output) {
						if c.Kind == Image {
							r.Images = append(r.Images, c)
						} else {
							r.Text += c.Text
						}
					}
				}
				req.Messages = append(req.Messages, Message{Role: "user", Parts: []Part{r}})
			case "reasoning":
				st := Unseal(it.EncryptedContent)
				if st == nil {
					raw := map[string]any{"type": "reasoning", "id": it.ID, "summary": summaryOut(it.Summary)}
					if it.EncryptedContent != "" {
						raw["encrypted_content"] = it.EncryptedContent
					}
					st = &State{Proto: Responses, Data: mustJSON(raw)}
				}
				req.Messages = append(req.Messages, Message{Role: "assistant", Parts: []Part{{Kind: Thinking, Text: summaryText(it.Summary), State: st}}})
			}
		}
	}
	req.System = strings.Join(system, "\n\n")
	req.Messages = normalize(req.Messages)
	req.Tools = respTools(append(in.Tools, extra...), "", req.Tools)
	if len(in.ToolChoice) > 0 {
		var s string
		if json.Unmarshal(in.ToolChoice, &s) == nil {
			req.ToolChoice = s
		} else {
			var v struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(in.ToolChoice, &v) == nil && v.Name != "" {
				req.ToolChoice = "tool:" + v.Name
			}
		}
	}
	return req, nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func respImageOut(p Part) map[string]any {
	return map[string]any{"type": "input_image", "image_url": imageURL(p)}
}

func (responsesCodec) BuildRequest(req *Request, t Target) ([]byte, error) {
	out := map[string]any{"model": t.Model, "stream": req.Stream, "store": false}
	if req.System != "" {
		out["instructions"] = req.System
	}
	input := []any{}
	for _, m := range req.Messages {
		if m.Role == "assistant" {
			var text strings.Builder
			flush := func() {
				if text.Len() > 0 {
					input = append(input, map[string]any{"type": "message", "role": "assistant",
						"content": []any{map[string]any{"type": "output_text", "text": text.String()}}})
					text.Reset()
				}
			}
			for _, p := range m.Parts {
				switch p.Kind {
				case Text:
					text.WriteString(p.Text)
				case Thinking:
					if p.State.Matches(Responses, t.Provider) && len(p.State.Data) > 0 {
						flush()
						input = append(input, p.State.Data)
					}
				case ToolCall:
					flush()
					input = append(input, map[string]any{"type": "function_call", "call_id": p.ID, "name": p.Name, "arguments": string(argsOrEmpty(p.Args))})
				}
			}
			flush()
			continue
		}
		var content []any
		flush := func() {
			if len(content) > 0 {
				input = append(input, map[string]any{"type": "message", "role": "user", "content": content})
				content = nil
			}
		}
		for _, p := range m.Parts {
			switch p.Kind {
			case Text:
				content = append(content, map[string]any{"type": "input_text", "text": p.Text})
			case Image:
				content = append(content, respImageOut(p))
			case ToolResult:
				flush()
				item := map[string]any{"type": "function_call_output", "call_id": p.CallID}
				if len(p.Images) == 0 {
					item["output"] = p.Text
				} else {
					arr := []any{}
					if p.Text != "" {
						arr = append(arr, map[string]any{"type": "input_text", "text": p.Text})
					}
					for _, img := range p.Images {
						arr = append(arr, respImageOut(img))
					}
					item["output"] = arr
				}
				input = append(input, item)
			}
		}
		flush()
	}
	out["input"] = input
	if len(req.Tools) > 0 {
		var tools []any
		for _, tl := range req.Tools {
			schema := emptySchema(tl.Schema)
			if tl.Custom {
				schema = customSchema
			}
			tool := map[string]any{"type": "function", "name": tl.Name, "parameters": schema}
			if tl.Description != "" {
				tool["description"] = tl.Description
			}
			tools = append(tools, tool)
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
		out["tool_choice"] = map[string]any{"type": "function", "name": strings.TrimPrefix(tc, "tool:")}
	}
	if req.MaxTokens > 0 {
		out["max_output_tokens"] = req.MaxTokens
	}
	if req.Temp != nil {
		out["temperature"] = *req.Temp
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if req.Effort != "" && req.Effort != "none" {
		// 要推理摘要和加密的推理状态，后者下一轮带回（store 是 false，上游不保存）
		out["reasoning"] = map[string]any{"effort": openAIEffort(req.Effort), "summary": "auto"}
		out["include"] = []string{"reasoning.encrypted_content"}
	}
	return json.Marshal(out)
}

type respUsage struct {
	InputTokens        int `json:"input_tokens"`
	OutputTokens       int `json:"output_tokens"`
	InputTokensDetails struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

func (u respUsage) ir() Usage {
	return Usage{Input: u.InputTokens, Output: u.OutputTokens, CacheRead: u.InputTokensDetails.CachedTokens, Reasoning: u.OutputTokensDetails.ReasoningTokens}
}

func respUsageOut(u Usage) map[string]any {
	return map[string]any{"input_tokens": u.Input, "input_tokens_details": map[string]int{"cached_tokens": u.CacheRead},
		"output_tokens": u.Output, "output_tokens_details": map[string]int{"reasoning_tokens": u.Reasoning}, "total_tokens": u.Input + u.Output}
}

type respObject struct {
	ID                string     `json:"id"`
	Model             string     `json:"model"`
	Status            string     `json:"status"`
	Output            []respItem `json:"output"`
	Usage             *respUsage `json:"usage"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Error json.RawMessage `json:"error"`
}

func (o respObject) stop() string {
	if o.Status == "incomplete" && o.IncompleteDetails != nil {
		switch o.IncompleteDetails.Reason {
		case "max_output_tokens":
			return StopLength
		case "content_filter":
			return StopFilter
		}
	}
	return StopEnd
}

// ResponsesUsage 从 Responses 的非流式响应或 response.completed 事件里读用量。
func ResponsesUsage(raw []byte) (Usage, string, bool) {
	var v struct {
		respObject
		Response *respObject `json:"response"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return Usage{}, "", false
	}
	o := v.respObject
	if v.Response != nil {
		o = *v.Response
	}
	if o.Usage == nil {
		return Usage{}, o.Model, false
	}
	return o.Usage.ir(), o.Model, true
}

func respReasoningState(it respItem, provider string) *State {
	raw := map[string]any{"type": "reasoning", "id": it.ID, "summary": summaryOut(it.Summary)}
	if it.EncryptedContent != "" {
		raw["encrypted_content"] = it.EncryptedContent
	}
	return &State{Proto: Responses, Provider: provider, Data: mustJSON(raw)}
}

func (responsesCodec) ParseResponse(body []byte, t Target) (*Response, error) {
	var o respObject
	if err := json.Unmarshal(body, &o); err != nil {
		return nil, &Error{Status: 502, Type: ErrUpstream, Message: "upstream reply is not valid JSON"}
	}
	resp := &Response{ID: o.ID, Model: o.Model, Stop: o.stop()}
	if o.Usage != nil {
		resp.Usage = o.Usage.ir()
	}
	for _, it := range o.Output {
		switch it.Type {
		case "message":
			resp.Parts = append(resp.Parts, respContentParts(it.Content)...)
		case "function_call":
			resp.Parts = append(resp.Parts, Part{Kind: ToolCall, ID: it.CallID, Name: it.Name, Args: argsOrEmpty(json.RawMessage(it.Arguments))})
		case "custom_tool_call":
			resp.Parts = append(resp.Parts, Part{Kind: ToolCall, ID: it.CallID, Name: it.Name, Args: customArgs(it.Input), Custom: true})
		case "reasoning":
			resp.Parts = append(resp.Parts, Part{Kind: Thinking, Text: summaryText(it.Summary), State: respReasoningState(it, t.Provider)})
		}
	}
	resp.Stop = fixStop(resp.Stop, resp.Parts)
	return resp, nil
}

// respOutItem 是 IR Part 写给 Responses 客户端的输出项（完整的，status completed）。
func respOutItem(p Part, id string, tools map[string]Tool) map[string]any {
	switch p.Kind {
	case Thinking:
		item := map[string]any{"type": "reasoning", "id": id, "summary": []any{}}
		if p.Text != "" {
			item["summary"] = []any{map[string]any{"type": "summary_text", "text": p.Text}}
		}
		if s := Seal(p.State); s != "" {
			item["encrypted_content"] = s
		}
		return item
	case ToolCall:
		name, ns := p.Name, ""
		if t, ok := tools[p.Name]; ok && t.Original != "" {
			name, ns = t.Original, t.Namespace
		}
		var item map[string]any
		if isCustom(p, tools) {
			item = map[string]any{"type": "custom_tool_call", "id": id, "call_id": p.ID, "name": name, "input": customInput(p.Args), "status": "completed"}
		} else {
			item = map[string]any{"type": "function_call", "id": id, "call_id": p.ID, "name": name, "arguments": string(argsOrEmpty(p.Args)), "status": "completed"}
		}
		if ns != "" {
			item["namespace"] = ns
		}
		return item
	}
	return map[string]any{"type": "message", "id": id, "status": "completed", "role": "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": p.Text, "annotations": []any{}}}}
}

func respItemID(p Part, tools map[string]Tool) string {
	switch p.Kind {
	case Thinking:
		return newID("rs_")
	case ToolCall:
		if isCustom(p, tools) {
			return newID("ctc_")
		}
		return newID("fc_")
	}
	return newID("msg_")
}

func respObjectOut(id, model, status string, output []any, u *Usage, stop string) map[string]any {
	o := map[string]any{"id": id, "object": "response", "created_at": nowUnix(), "status": status, "model": model,
		"output": output, "error": nil, "incomplete_details": nil}
	if u != nil {
		o["usage"] = respUsageOut(*u)
	}
	if status == "incomplete" {
		reason := "max_output_tokens"
		if stop == StopFilter {
			reason = "content_filter"
		}
		o["incomplete_details"] = map[string]string{"reason": reason}
	}
	return o
}

func respStatus(stop string) string {
	if stop == StopLength || stop == StopFilter {
		return "incomplete"
	}
	return "completed"
}

func (responsesCodec) RenderResponse(resp *Response, c Client) []byte {
	custom := c.Tools
	output := []any{}
	// 相邻的文本合成一个 message 项
	var merged []Part
	for _, p := range resp.Parts {
		if n := len(merged); n > 0 && p.Kind == Text && merged[n-1].Kind == Text {
			merged[n-1].Text += p.Text
			continue
		}
		merged = append(merged, p)
	}
	for _, p := range merged {
		output = append(output, respOutItem(p, respItemID(p, custom), custom))
	}
	stop := fixStop(resp.Stop, resp.Parts)
	return mustJSON(respObjectOut(respID(resp.ID), c.Model, respStatus(stop), output, &resp.Usage, stop))
}

func respID(id string) string {
	if strings.HasPrefix(id, "resp_") {
		return id
	}
	return newID("resp_")
}

func (responsesCodec) RenderError(e *Error) []byte {
	return chatCodec{}.RenderError(e)
}

func (responsesCodec) StreamError(w *SSEWriter, e *Error) {
	_ = w.Event("response.failed", map[string]any{"type": "response.failed", "response": map[string]any{
		"id": newID("resp_"), "object": "response", "status": "failed", "output": []any{},
		"error": map[string]any{"code": chatErrorType(e.Type), "message": e.Message}}})
}

// respDecoder：上游 Responses 流 → IR 事件。
type respDecoder struct {
	t         Target
	b         *blocks
	started   bool
	argsSeen  bool
	custom    bool
	sawTool   bool
	summaries int
	usage     Usage
	stop      string
	done      bool
}

func (responsesCodec) NewDecoder(t Target) Decoder { return &respDecoder{t: t, b: newBlocks()} }

func (d *respDecoder) Feed(ev SSE) ([]Event, bool, error) {
	var v struct {
		Type         string          `json:"type"`
		Response     respObject      `json:"response"`
		Item         respItem        `json:"item"`
		Delta        string          `json:"delta"`
		SummaryIndex int             `json:"summary_index"`
		Message      string          `json:"message"`
		Code         string          `json:"code"`
		Error        json.RawMessage `json:"error"`
	}
	if json.Unmarshal(ev.Data, &v) != nil {
		return nil, false, nil
	}
	typ := v.Type
	if typ == "" {
		typ = ev.Event
	}
	var out []Event
	if !d.started && typ != "error" {
		d.started = true
		out = append(out, Event{Type: EvStart, ID: v.Response.ID, Model: v.Response.Model})
	}
	switch typ {
	case "response.output_item.added":
		switch v.Item.Type {
		case "function_call":
			out = append(out, d.b.startTool(v.Item.CallID, v.Item.Name, false)...)
			d.argsSeen, d.custom, d.sawTool = false, false, true
		case "custom_tool_call":
			out = append(out, d.b.startTool(v.Item.CallID, v.Item.Name, true)...)
			d.argsSeen, d.custom, d.sawTool = false, true, true
		case "reasoning":
			out = append(out, d.b.ensure(Thinking)...)
			d.summaries = 0
		}
	case "response.output_text.delta", "response.refusal.delta":
		out = append(out, d.b.ensure(Text)...)
		out = append(out, d.b.delta(v.Delta))
	case "response.reasoning_summary_part.added":
		if v.SummaryIndex > 0 {
			out = append(out, d.b.ensure(Thinking)...)
			out = append(out, d.b.delta("\n\n"))
		}
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
		out = append(out, d.b.ensure(Thinking)...)
		out = append(out, d.b.delta(v.Delta))
	case "response.function_call_arguments.delta":
		if d.b.open >= 0 && d.b.kind == ToolCall {
			d.argsSeen = true
			out = append(out, d.b.delta(v.Delta))
		}
	case "response.output_item.done":
		switch v.Item.Type {
		case "reasoning":
			out = append(out, d.b.ensure(Thinking)...)
			d.b.state = respReasoningState(v.Item, d.t.Provider)
			out = append(out, d.b.close()...)
		case "function_call", "custom_tool_call":
			if d.b.open >= 0 && d.b.kind == ToolCall && !d.argsSeen {
				args := v.Item.Arguments
				if d.custom {
					args = string(customArgs(v.Item.Input))
				}
				out = append(out, d.b.delta(args))
			}
			out = append(out, d.b.close()...)
		case "message":
			out = append(out, d.b.close()...)
		}
	case "response.completed", "response.incomplete":
		if v.Response.Usage != nil {
			d.usage = v.Response.Usage.ir()
		}
		d.stop = v.Response.stop()
		d.done = true
		return out, true, nil
	case "response.failed":
		return append(out, streamError(v.Response.Error)), true, nil
	case "error":
		msg := v.Message
		if msg == "" {
			msg = upstreamMessage(ev.Data)
		}
		return append(out, Event{Type: EvError, Err: &Error{Status: 502, Type: ErrUpstream, Message: "upstream: " + msg}}), true, nil
	}
	return out, false, nil
}

func (d *respDecoder) End() []Event {
	out := d.b.close()
	if !d.started {
		out = append([]Event{{Type: EvStart}}, out...)
	}
	stop := d.stop
	if stop == "" || stop == StopEnd {
		stop = StopEnd
		if d.sawTool {
			stop = StopTool
		}
	}
	return append(out, Event{Type: EvDone, Stop: stop, Usage: d.usage})
}

// respEncoder：IR 事件 → 客户端的 Responses 流。每个 IR 段是一个输出项。
type respEncoder struct {
	w       *SSEWriter
	c       Client
	custom  map[string]Tool
	col     *collector
	seq     int
	id      string
	started bool
	items   []any // 已完成的输出项
	itemID  string
	outIdx  int
}

func (responsesCodec) NewEncoder(w *SSEWriter, c Client) Encoder {
	return &respEncoder{w: w, c: c, custom: c.Tools, col: newCollector(), id: newID("resp_")}
}

// isCustom 报告调用的是不是 Responses 客户端的自由格式工具。
func isCustom(p Part, tools map[string]Tool) bool {
	return p.Custom || tools[p.Name].Custom
}

func (e *respEncoder) emit(typ string, fields map[string]any) error {
	fields["type"] = typ
	fields["sequence_number"] = e.seq
	e.seq++
	return e.w.Event(typ, fields)
}

func (e *respEncoder) start() error {
	if e.started {
		return nil
	}
	e.started = true
	o := respObjectOut(e.id, e.c.Model, "in_progress", []any{}, nil, "")
	if err := e.emit("response.created", map[string]any{"response": o}); err != nil {
		return err
	}
	return e.emit("response.in_progress", map[string]any{"response": o})
}

func (e *respEncoder) Write(ev Event) error {
	e.col.add(ev)
	if err := e.start(); err != nil {
		return err
	}
	switch ev.Type {
	case EvBlockStart:
		p := Part{Kind: ev.Kind, ID: ev.ID, Name: ev.Name, Custom: ev.Custom}
		e.itemID = respItemID(p, e.custom)
		e.outIdx = len(e.items)
		var item map[string]any
		switch ev.Kind {
		case Thinking:
			item = map[string]any{"type": "reasoning", "id": e.itemID, "summary": []any{}}
		case ToolCall:
			item = respOutItem(p, e.itemID, e.custom)
			item["status"] = "in_progress"
			if item["type"] == "custom_tool_call" {
				item["input"] = ""
			} else {
				item["arguments"] = ""
			}
		default:
			item = map[string]any{"type": "message", "id": e.itemID, "status": "in_progress", "role": "assistant", "content": []any{}}
		}
		if err := e.emit("response.output_item.added", map[string]any{"output_index": e.outIdx, "item": item}); err != nil {
			return err
		}
		switch ev.Kind {
		case Thinking:
			return e.emit("response.reasoning_summary_part.added", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "summary_index": 0,
				"part": map[string]any{"type": "summary_text", "text": ""}})
		case Text:
			return e.emit("response.content_part.added", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "content_index": 0,
				"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
		}
	case EvDelta:
		p := e.col.current()
		if p == nil || ev.Text == "" {
			return nil
		}
		switch {
		case p.Kind == Thinking:
			return e.emit("response.reasoning_summary_text.delta", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "summary_index": 0, "delta": ev.Text})
		case p.Kind == ToolCall && !isCustom(*p, e.custom):
			return e.emit("response.function_call_arguments.delta", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "delta": ev.Text})
		case p.Kind == Text:
			return e.emit("response.output_text.delta", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "content_index": 0, "delta": ev.Text, "logprobs": []any{}})
		}
	case EvBlockStop:
		if len(e.col.parts) == 0 {
			return nil
		}
		p := e.col.parts[len(e.col.parts)-1]
		switch p.Kind {
		case Thinking:
			if err := e.emit("response.reasoning_summary_text.done", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "summary_index": 0, "text": p.Text}); err != nil {
				return err
			}
			if err := e.emit("response.reasoning_summary_part.done", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "summary_index": 0,
				"part": map[string]any{"type": "summary_text", "text": p.Text}}); err != nil {
				return err
			}
		case Text:
			if err := e.emit("response.output_text.done", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "content_index": 0, "text": p.Text}); err != nil {
				return err
			}
			if err := e.emit("response.content_part.done", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "content_index": 0,
				"part": map[string]any{"type": "output_text", "text": p.Text, "annotations": []any{}}}); err != nil {
				return err
			}
		case ToolCall:
			if !isCustom(p, e.custom) {
				if err := e.emit("response.function_call_arguments.done", map[string]any{"item_id": e.itemID, "output_index": e.outIdx, "arguments": string(argsOrEmpty(p.Args))}); err != nil {
					return err
				}
			}
		}
		item := respOutItem(p, e.itemID, e.custom)
		e.items = append(e.items, item)
		return e.emit("response.output_item.done", map[string]any{"output_index": e.outIdx, "item": item})
	case EvDone:
		stop := fixStop(ev.Stop, e.col.parts)
		status := respStatus(stop)
		u := ev.Usage
		return e.emit("response."+status, map[string]any{"response": respObjectOut(e.id, e.c.Model, status, nonNil(e.items), &u, stop)})
	}
	return nil
}
