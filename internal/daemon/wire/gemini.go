package wire

import (
	"encoding/json"
	"strings"
)

// Google Gemini（generateContent / streamGenerateContent）。
//
// 推理状态放在 thoughtSignature 里：上游不是 Gemini 时是 Seal 封装的状态，挂在这一轮的第一个
// functionCall 上（没有工具调用时挂在思考段上）。发往 Gemini 上游时，带不回签名的 functionCall
// 用 Google 文档给的 skip_thought_signature_validator（参照 magpie gemini_signature.go），
// 否则 Gemini 3 会拒绝请求（§7.8 第 4 条）。
//
// 工具的 schema 用 parametersJsonSchema 发：它接受完整的 JSON Schema，不用改写成 Gemini 的
// OpenAPI 子集（参照 magpie gemini_schema.go）。

type geminiCodec struct{}

// SkipSignature 是 Gemini 接受的“这个函数调用没有签名”的占位值。
const SkipSignature = "skip_thought_signature_validator"

type gemPart struct {
	Text             string `json:"text"`
	Thought          bool   `json:"thought"`
	ThoughtSignature string `json:"thoughtSignature"`
	InlineData       *struct {
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	} `json:"inlineData"`
	FileData *struct {
		MimeType string `json:"mimeType"`
		FileURI  string `json:"fileUri"`
	} `json:"fileData"`
	FunctionCall *struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall"`
	FunctionResponse *struct {
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Response json.RawMessage `json:"response"`
	} `json:"functionResponse"`
}

type gemContent struct {
	Role  string    `json:"role"`
	Parts []gemPart `json:"parts"`
}

type gemGenConfig struct {
	MaxOutputTokens int      `json:"maxOutputTokens"`
	Temperature     *float64 `json:"temperature"`
	TopP            *float64 `json:"topP"`
	StopSequences   []string `json:"stopSequences"`
	ThinkingConfig  *struct {
		ThinkingBudget *int   `json:"thinkingBudget"`
		ThinkingLevel  string `json:"thinkingLevel"`
	} `json:"thinkingConfig"`
}

type gemRequest struct {
	Contents          []gemContent  `json:"contents"`
	SystemInstruction *gemContent   `json:"systemInstruction"`
	SystemSnake       *gemContent   `json:"system_instruction"`
	GenerationConfig  *gemGenConfig `json:"generationConfig"`
	GenSnake          *gemGenConfig `json:"generation_config"`
	Tools             []struct {
		FunctionDeclarations []struct {
			Name                 string          `json:"name"`
			Description          string          `json:"description"`
			Parameters           json.RawMessage `json:"parameters"`
			ParametersJSONSchema json.RawMessage `json:"parametersJsonSchema"`
		} `json:"functionDeclarations"`
	} `json:"tools"`
	ToolConfig *struct {
		FunctionCallingConfig struct {
			Mode                 string   `json:"mode"`
			AllowedFunctionNames []string `json:"allowedFunctionNames"`
		} `json:"functionCallingConfig"`
	} `json:"toolConfig"`
}

func gemImage(p gemPart) (Part, bool) {
	if d := p.InlineData; d != nil && strings.HasPrefix(d.MimeType, "image/") {
		return Part{Kind: Image, MediaType: d.MimeType, Data: d.Data}, true
	}
	if f := p.FileData; f != nil && (f.MimeType == "" || strings.HasPrefix(f.MimeType, "image/")) {
		return Part{Kind: Image, URL: f.FileURI, MediaType: f.MimeType}, true
	}
	return Part{}, false
}

// gemResponseText 把 functionResponse.response 转成文本：只有一个 output / content / result
// 字符串字段时取它，否则用 JSON 原文。
func gemResponseText(raw json.RawMessage) (string, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) == nil && len(m) == 1 {
		for k, v := range m {
			var s string
			if json.Unmarshal(v, &s) == nil {
				switch k {
				case "output", "content", "result":
					return s, false
				case "error":
					return s, true
				}
			}
		}
	}
	return string(raw), false
}

func (geminiCodec) ParseRequest(body []byte, _ *Memory) (*Request, error) {
	var in gemRequest
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, Invalid("request body is not valid JSON: " + err.Error())
	}
	req := &Request{}
	sys := in.SystemInstruction
	if sys == nil {
		sys = in.SystemSnake
	}
	if sys != nil {
		var texts []string
		for _, p := range sys.Parts {
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		}
		req.System = strings.Join(texts, "\n\n")
	}
	// Gemini 的函数调用常常没有 id：按名字排队，functionResponse 按顺序配对
	pending := map[string][]string{}
	for _, c := range in.Contents {
		role := "user"
		if c.Role == "model" {
			role = "assistant"
		}
		msg := Message{Role: role}
		// functionResponse 不管在哪个 role 下都是用户这一侧：Antigravity CLI（agy）把工具结果放在
		// role "model" 的 content 里（参照 magpie #650），留在助手消息里时转到别的协议会丢掉
		turn := func(r string) {
			if msg.Role != r {
				if len(msg.Parts) > 0 {
					req.Messages = append(req.Messages, msg)
				}
				msg = Message{Role: r}
			}
		}
		lastSig := ""
		for _, p := range c.Parts {
			if p.FunctionResponse != nil {
				turn("user")
			} else {
				turn(role)
			}
			if p.ThoughtSignature != "" && p.ThoughtSignature != lastSig && !p.Thought {
				lastSig = p.ThoughtSignature
				msg.Parts = append(msg.Parts, Part{Kind: Thinking, State: gemState(p.ThoughtSignature, "")})
			}
			switch {
			case p.Thought:
				var st *State
				if p.ThoughtSignature != "" {
					lastSig = p.ThoughtSignature
					st = gemState(p.ThoughtSignature, "")
				}
				msg.Parts = append(msg.Parts, Part{Kind: Thinking, Text: p.Text, State: st})
			case p.FunctionCall != nil:
				id := p.FunctionCall.ID
				if id == "" {
					id = newID("call_")
				}
				pending[p.FunctionCall.Name] = append(pending[p.FunctionCall.Name], id)
				msg.Parts = append(msg.Parts, Part{Kind: ToolCall, ID: id, Name: p.FunctionCall.Name, Args: argsOrEmpty(p.FunctionCall.Args)})
			case p.FunctionResponse != nil:
				fr := p.FunctionResponse
				id := fr.ID
				if q := pending[fr.Name]; len(q) > 0 {
					if id == "" || id == q[0] {
						id = q[0]
					}
					pending[fr.Name] = q[1:]
				}
				if id == "" {
					id = newID("call_")
				}
				text, isErr := gemResponseText(fr.Response)
				msg.Parts = append(msg.Parts, Part{Kind: ToolResult, CallID: id, Name: fr.Name, Text: text, IsError: isErr})
			case p.InlineData != nil || p.FileData != nil:
				if img, ok := gemImage(p); ok {
					msg.Parts = append(msg.Parts, img)
				}
			case p.Text != "":
				msg.Parts = append(msg.Parts, Part{Kind: Text, Text: p.Text})
			}
		}
		req.Messages = append(req.Messages, msg)
	}
	req.Messages = normalize(req.Messages)
	for _, t := range in.Tools {
		for _, fd := range t.FunctionDeclarations {
			schema := fd.ParametersJSONSchema
			if len(schema) == 0 {
				schema = fd.Parameters
			}
			req.Tools = append(req.Tools, Tool{Name: fd.Name, Description: fd.Description, Schema: schema})
		}
	}
	if tc := in.ToolConfig; tc != nil {
		switch strings.ToUpper(tc.FunctionCallingConfig.Mode) {
		case "AUTO":
			req.ToolChoice = "auto"
		case "NONE":
			req.ToolChoice = "none"
		case "ANY", "VALIDATED":
			req.ToolChoice = "required"
			if names := tc.FunctionCallingConfig.AllowedFunctionNames; len(names) == 1 {
				req.ToolChoice = "tool:" + names[0]
			}
		}
	}
	gc := in.GenerationConfig
	if gc == nil {
		gc = in.GenSnake
	}
	if gc != nil {
		req.MaxTokens, req.Temp, req.TopP, req.Stop = gc.MaxOutputTokens, gc.Temperature, gc.TopP, gc.StopSequences
		if th := gc.ThinkingConfig; th != nil {
			switch {
			case th.ThinkingLevel != "":
				req.Effort = NormalizeEffort(th.ThinkingLevel)
			case th.ThinkingBudget != nil && *th.ThinkingBudget >= 0:
				req.Effort = effortForBudget(*th.ThinkingBudget)
			}
		}
	}
	return req, nil
}

// gemState 是 thoughtSignature 的状态：封装过的拆开；Google 自己的签名来源是 provider。
func gemState(sig, provider string) *State {
	if st := Unseal(sig); st != nil {
		return st
	}
	return &State{Proto: Gemini, Provider: provider, Data: mustJSON(sig)}
}

func gemSignature(st *State, provider string) string {
	if !st.Matches(Gemini, provider) {
		return ""
	}
	var s string
	if json.Unmarshal(st.Data, &s) != nil {
		return ""
	}
	return s
}

func gemImageOut(p Part) map[string]any {
	if p.Data != "" {
		return map[string]any{"inlineData": map[string]string{"mimeType": p.MediaType, "data": p.Data}}
	}
	mt := p.MediaType
	if mt == "" {
		mt = "image/png"
	}
	return map[string]any{"fileData": map[string]string{"mimeType": mt, "fileUri": p.URL}}
}

func (geminiCodec) BuildRequest(req *Request, t Target) ([]byte, error) {
	out := map[string]any{}
	if req.System != "" {
		out["systemInstruction"] = map[string]any{"parts": []any{map[string]string{"text": req.System}}}
	}
	names := callNames(req.Messages)
	contents := []any{}
	for _, m := range req.Messages {
		var parts []map[string]any
		if m.Role == "assistant" {
			sig := ""
			firstCall := true
			for _, p := range m.Parts {
				switch p.Kind {
				case Thinking:
					if s := gemSignature(p.State, t.Provider); s != "" {
						sig = s
					}
				case Text:
					if p.Text != "" {
						parts = append(parts, map[string]any{"text": p.Text})
					}
				case ToolCall:
					part := map[string]any{"functionCall": map[string]any{"name": p.Name, "args": argsOrEmpty(p.Args)}}
					if firstCall {
						if sig == "" {
							sig = SkipSignature
							req.Notes = append(req.Notes, "a function call went to "+t.Provider+" with skip_thought_signature_validator: its thought signature couldn't be carried back")
						}
						part["thoughtSignature"] = sig
						sig, firstCall = "", false
					}
					parts = append(parts, part)
				}
			}
			if sig != "" && len(parts) > 0 {
				// 没有工具调用时，签名挂在最后一段上
				parts[len(parts)-1]["thoughtSignature"] = sig
			}
			if len(parts) > 0 {
				contents = append(contents, map[string]any{"role": "model", "parts": parts})
			}
			continue
		}
		for _, p := range m.Parts {
			switch p.Kind {
			case Text:
				if p.Text != "" {
					parts = append(parts, map[string]any{"text": p.Text})
				}
			case Image:
				parts = append(parts, gemImageOut(p))
			case ToolResult:
				name := p.Name
				if name == "" {
					name = names[p.CallID]
				}
				resp := map[string]string{"output": p.Text}
				if p.IsError {
					resp = map[string]string{"error": p.Text}
				}
				parts = append(parts, map[string]any{"functionResponse": map[string]any{"name": name, "response": resp}})
				for _, img := range p.Images {
					parts = append(parts, gemImageOut(img))
				}
			}
		}
		if len(parts) > 0 {
			contents = append(contents, map[string]any{"role": "user", "parts": parts})
		}
	}
	out["contents"] = contents
	if len(req.Tools) > 0 {
		var decls []any
		for _, tl := range req.Tools {
			schema := emptySchema(tl.Schema)
			if tl.Custom {
				schema = customSchema
			}
			d := map[string]any{"name": tl.Name, "parametersJsonSchema": schema}
			if tl.Description != "" {
				d["description"] = tl.Description
			}
			decls = append(decls, d)
		}
		out["tools"] = []any{map[string]any{"functionDeclarations": decls}}
	}
	switch tc := req.ToolChoice; {
	case tc == "auto":
		out["toolConfig"] = map[string]any{"functionCallingConfig": map[string]any{"mode": "AUTO"}}
	case tc == "none":
		out["toolConfig"] = map[string]any{"functionCallingConfig": map[string]any{"mode": "NONE"}}
	case tc == "required":
		out["toolConfig"] = map[string]any{"functionCallingConfig": map[string]any{"mode": "ANY"}}
	case strings.HasPrefix(tc, "tool:"):
		out["toolConfig"] = map[string]any{"functionCallingConfig": map[string]any{"mode": "ANY", "allowedFunctionNames": []string{strings.TrimPrefix(tc, "tool:")}}}
	}
	gc := map[string]any{}
	if req.MaxTokens > 0 {
		gc["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temp != nil {
		gc["temperature"] = *req.Temp
	}
	if req.TopP != nil {
		gc["topP"] = *req.TopP
	}
	if len(req.Stop) > 0 {
		gc["stopSequences"] = req.Stop
	}
	switch req.Effort {
	case "":
	case "none":
		gc["thinkingConfig"] = map[string]any{"thinkingBudget": 0}
	default:
		gc["thinkingConfig"] = map[string]any{"thinkingBudget": budgetFor(req.Effort), "includeThoughts": true}
	}
	if len(gc) > 0 {
		out["generationConfig"] = gc
	}
	return json.Marshal(out)
}

type gemUsage struct {
	PromptTokenCount        int `json:"promptTokenCount"`
	CandidatesTokenCount    int `json:"candidatesTokenCount"`
	CachedContentTokenCount int `json:"cachedContentTokenCount"`
	ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
}

func (u gemUsage) ir() Usage {
	return Usage{Input: u.PromptTokenCount, Output: u.CandidatesTokenCount + u.ThoughtsTokenCount,
		CacheRead: u.CachedContentTokenCount, Reasoning: u.ThoughtsTokenCount}
}

func gemUsageOut(u Usage) map[string]any {
	out := map[string]any{"promptTokenCount": u.Input, "candidatesTokenCount": u.Output - u.Reasoning, "totalTokenCount": u.Input + u.Output}
	if u.Reasoning > 0 {
		out["thoughtsTokenCount"] = u.Reasoning
	}
	if u.CacheRead > 0 {
		out["cachedContentTokenCount"] = u.CacheRead
	}
	return out
}

type gemResponse struct {
	Candidates []struct {
		Content      gemContent `json:"content"`
		FinishReason string     `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *gemUsage       `json:"usageMetadata"`
	ModelVersion  string          `json:"modelVersion"`
	ResponseID    string          `json:"responseId"`
	Error         json.RawMessage `json:"error"`
}

// GeminiUsage 从 Gemini 的响应（或流式的一块）里读用量。
func GeminiUsage(raw []byte) (Usage, string, bool) {
	var v gemResponse
	if json.Unmarshal(raw, &v) != nil || v.UsageMetadata == nil {
		return Usage{}, v.ModelVersion, false
	}
	return v.UsageMetadata.ir(), v.ModelVersion, true
}

func gemStop(s string) string {
	switch s {
	case "MAX_TOKENS":
		return StopLength
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		return StopFilter
	}
	return StopEnd
}

func gemFinish(s string) string {
	switch s {
	case StopLength:
		return "MAX_TOKENS"
	case StopFilter:
		return "SAFETY"
	}
	return "STOP"
}

func (geminiCodec) ParseResponse(body []byte, t Target) (*Response, error) {
	var v gemResponse
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, &Error{Status: 502, Type: ErrUpstream, Message: "upstream reply is not valid JSON"}
	}
	resp := &Response{ID: v.ResponseID, Model: v.ModelVersion, Stop: StopEnd}
	if v.UsageMetadata != nil {
		resp.Usage = v.UsageMetadata.ir()
	}
	if len(v.Candidates) == 0 {
		return resp, nil
	}
	c := v.Candidates[0]
	for _, p := range c.Content.Parts {
		if p.ThoughtSignature != "" && !p.Thought {
			resp.Parts = append(resp.Parts, Part{Kind: Thinking, State: gemState(p.ThoughtSignature, t.Provider)})
		}
		switch {
		case p.Thought:
			var st *State
			if p.ThoughtSignature != "" {
				st = gemState(p.ThoughtSignature, t.Provider)
			}
			resp.Parts = append(resp.Parts, Part{Kind: Thinking, Text: p.Text, State: st})
		case p.FunctionCall != nil:
			id := p.FunctionCall.ID
			if id == "" {
				id = newID("call_")
			}
			resp.Parts = append(resp.Parts, Part{Kind: ToolCall, ID: id, Name: p.FunctionCall.Name, Args: argsOrEmpty(p.FunctionCall.Args)})
		case p.Text != "":
			resp.Parts = append(resp.Parts, Part{Kind: Text, Text: p.Text})
		}
	}
	resp.Stop = fixStop(gemStop(c.FinishReason), resp.Parts)
	return resp, nil
}

// gemPartsOut 写给 Gemini 客户端的 parts：推理状态封装后挂在随后的第一个 functionCall 上，
// 没有工具调用时挂在思考段上。
func gemPartsOut(parts []Part) []map[string]any {
	out := []map[string]any{}
	var pending *State
	for _, p := range parts {
		switch p.Kind {
		case Thinking:
			if p.State != nil {
				pending = p.State
			}
			if p.Text != "" {
				part := map[string]any{"text": p.Text, "thought": true}
				out = append(out, part)
			}
		case Text:
			out = append(out, map[string]any{"text": p.Text})
		case ToolCall:
			part := map[string]any{"functionCall": map[string]any{"id": p.ID, "name": p.Name, "args": argsOrEmpty(p.Args)}}
			if pending != nil {
				part["thoughtSignature"] = Seal(pending)
				pending = nil
			}
			out = append(out, part)
		}
	}
	if pending != nil {
		out = append(out, map[string]any{"text": "", "thoughtSignature": Seal(pending)})
	}
	return out
}

func (geminiCodec) RenderResponse(resp *Response, c Client) []byte {
	return mustJSON(map[string]any{
		"candidates": []any{map[string]any{"content": map[string]any{"role": "model", "parts": gemPartsOut(resp.Parts)},
			"finishReason": gemFinish(fixStop(resp.Stop, resp.Parts)), "index": 0}},
		"usageMetadata": gemUsageOut(resp.Usage), "modelVersion": c.Model, "responseId": newID(""),
	})
}

func gemStatus(t string) string {
	switch t {
	case ErrInvalid, ErrUnsupported:
		return "INVALID_ARGUMENT"
	case ErrAuth:
		return "UNAUTHENTICATED"
	case ErrPermission:
		return "PERMISSION_DENIED"
	case ErrNotFound:
		return "NOT_FOUND"
	case ErrRateLimit:
		return "RESOURCE_EXHAUSTED"
	case ErrOverloaded:
		return "UNAVAILABLE"
	case ErrTimeout:
		return "DEADLINE_EXCEEDED"
	}
	return "INTERNAL"
}

func (geminiCodec) RenderError(e *Error) []byte {
	return mustJSON(map[string]any{"error": map[string]any{"code": e.Status, "message": e.Message, "status": gemStatus(e.Type)}})
}

func (c geminiCodec) StreamError(w *SSEWriter, e *Error) {
	_ = w.Event("", json.RawMessage(c.RenderError(e)))
}

// gemDecoder：上游 Gemini 流（alt=sse）→ IR 事件。
type gemDecoder struct {
	t       Target
	b       *blocks
	started bool
	sawTool bool
	stop    string
	usage   Usage
}

func (geminiCodec) NewDecoder(t Target) Decoder { return &gemDecoder{t: t, b: newBlocks()} }

func (d *gemDecoder) Feed(ev SSE) ([]Event, bool, error) {
	var v gemResponse
	if json.Unmarshal(ev.Data, &v) != nil {
		return nil, false, nil
	}
	if len(v.Error) > 0 {
		return []Event{streamError(v.Error)}, true, nil
	}
	var out []Event
	if !d.started {
		d.started = true
		out = append(out, Event{Type: EvStart, ID: v.ResponseID, Model: v.ModelVersion})
	}
	if v.UsageMetadata != nil {
		d.usage = v.UsageMetadata.ir()
	}
	if len(v.Candidates) == 0 {
		return out, false, nil
	}
	c := v.Candidates[0]
	for _, p := range c.Content.Parts {
		var st *State
		if p.ThoughtSignature != "" {
			st = gemState(p.ThoughtSignature, d.t.Provider)
		}
		switch {
		case p.Thought:
			out = append(out, d.b.ensure(Thinking)...)
			if p.Text != "" {
				out = append(out, d.b.delta(p.Text))
			}
			if st != nil {
				d.b.state = st
			}
		case p.FunctionCall != nil:
			if st != nil {
				out = append(out, d.b.ensure(Thinking)...)
				d.b.state = st
			}
			id := p.FunctionCall.ID
			if id == "" {
				id = newID("call_")
			}
			out = append(out, d.b.startTool(id, p.FunctionCall.Name, false)...)
			out = append(out, d.b.delta(string(argsOrEmpty(p.FunctionCall.Args))))
			out = append(out, d.b.close()...)
			d.sawTool = true
		default:
			if st != nil {
				out = append(out, d.b.ensure(Thinking)...)
				d.b.state = st
				out = append(out, d.b.close()...)
			}
			if p.Text != "" {
				out = append(out, d.b.ensure(Text)...)
				out = append(out, d.b.delta(p.Text))
			}
		}
	}
	if c.FinishReason != "" {
		d.stop = gemStop(c.FinishReason)
	}
	return out, false, nil
}

func (d *gemDecoder) End() []Event {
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

// gemEncoder：IR 事件 → 客户端的 Gemini 流。SSE（alt=sse）或 JSON 数组（不带 alt=sse 时）。
type gemEncoder struct {
	w       *SSEWriter
	c       Client
	col     *collector
	pending *State
	n       int
}

func (geminiCodec) NewEncoder(w *SSEWriter, c Client) Encoder {
	return &gemEncoder{w: w, c: c, col: newCollector()}
}

func (e *gemEncoder) chunk(parts []map[string]any, extra map[string]any) error {
	cand := map[string]any{"content": map[string]any{"role": "model", "parts": parts}, "index": 0}
	out := map[string]any{"candidates": []any{cand}, "modelVersion": e.c.Model}
	for k, v := range extra {
		if k == "finishReason" {
			cand[k] = v
		} else {
			out[k] = v
		}
	}
	e.n++
	return e.w.Event("", out)
}

func (e *gemEncoder) Write(ev Event) error {
	e.col.add(ev)
	switch ev.Type {
	case EvDelta:
		p := e.col.current()
		if p == nil || ev.Text == "" || p.Kind == ToolCall {
			return nil
		}
		if p.Kind == Thinking {
			return e.chunk([]map[string]any{{"text": ev.Text, "thought": true}}, nil)
		}
		return e.chunk([]map[string]any{{"text": ev.Text}}, nil)
	case EvBlockStop:
		if len(e.col.parts) == 0 {
			return nil
		}
		p := e.col.parts[len(e.col.parts)-1]
		switch p.Kind {
		case Thinking:
			if p.State != nil {
				e.pending = p.State
			}
		case ToolCall:
			part := map[string]any{"functionCall": map[string]any{"id": p.ID, "name": p.Name, "args": argsOrEmpty(p.Args)}}
			if e.pending != nil {
				part["thoughtSignature"] = Seal(e.pending)
				e.pending = nil
			}
			return e.chunk([]map[string]any{part}, nil)
		}
	case EvDone:
		last := map[string]any{"text": ""}
		if e.pending != nil {
			last["thoughtSignature"] = Seal(e.pending)
		}
		return e.chunk([]map[string]any{last}, map[string]any{"finishReason": gemFinish(fixStop(ev.Stop, e.col.parts)), "usageMetadata": gemUsageOut(ev.Usage)})
	}
	return nil
}
