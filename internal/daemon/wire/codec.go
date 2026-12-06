package wire

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Target 是要发往的上游：转换时需要知道的信息。
type Target struct {
	Provider string // provider id，推理状态的来源
	Model    string // 发给上游的模型 id
	URL      string // 上游请求地址（个别字段按上游选写法）
	// MaxOutput 是目录里的输出上限，0 表示不知道；Anthropic 要求 max_tokens，客户端没给时用它
	MaxOutput int
}

// Client 是渲染给客户端时需要的信息。
type Client struct {
	Model string  // 回复里写的模型名：客户端请求的原样
	Mem   *Memory // Chat 客户端暂存推理状态
	// IncludeUsage：Chat 客户端要了 stream_options.include_usage
	IncludeUsage bool
	// Tools：Responses 客户端的工具，按发给上游的名字：上游对自由格式工具的调用写回 custom_tool_call，
	// 对 namespace 里的工具的调用还原名字和 namespace
	Tools map[string]Tool
}

// Decoder 把上游的流式响应（SSE 事件）转成 IR 事件。
type Decoder interface {
	// Feed 处理一个 SSE 事件；done 报告上游已经结束（Chat 的 [DONE]）。
	Feed(ev SSE) (out []Event, done bool, err error)
	// End 在流结束时调用，补上没关闭的内容段和 EvDone。
	End() []Event
}

// Encoder 把 IR 事件写成客户端协议的流式响应。
type Encoder interface {
	Write(ev Event) error
}

// Codec 是一种协议的全部转换。
type Codec interface {
	// ParseRequest 读客户端请求。
	ParseRequest(body []byte, mem *Memory) (*Request, error)
	// BuildRequest 写发给上游的请求体。
	BuildRequest(req *Request, t Target) ([]byte, error)
	// ParseResponse 读上游的非流式响应。
	ParseResponse(body []byte, t Target) (*Response, error)
	// RenderResponse 写给客户端的非流式响应。
	RenderResponse(resp *Response, c Client) []byte
	NewDecoder(t Target) Decoder
	NewEncoder(w *SSEWriter, c Client) Encoder
	// RenderError 写客户端协议形状的错误体。
	RenderError(e *Error) []byte
	// StreamError 写流式响应中途的错误事件。
	StreamError(w *SSEWriter, e *Error)
}

// For 返回协议 p 的 Codec。
func For(p Proto) Codec {
	switch p {
	case Chat:
		return chatCodec{}
	case Responses:
		return responsesCodec{}
	case Anthropic:
		return anthropicCodec{}
	case Gemini:
		return geminiCodec{}
	}
	panic("wire: unknown protocol " + string(p))
}

// newID 生成带前缀的随机 id。
func newID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s%x", prefix, b)
}

func nowUnix() int64 { return time.Now().Unix() }

// normalize 合并相邻的同角色消息，去掉空消息。
func normalize(ms []Message) []Message {
	out := ms[:0:0]
	for _, m := range ms {
		if len(m.Parts) == 0 {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Role == m.Role {
			out[n-1].Parts = append(out[n-1].Parts, m.Parts...)
			continue
		}
		out = append(out, Message{Role: m.Role, Parts: append([]Part(nil), m.Parts...)})
	}
	return out
}

// fixStop：有工具调用时停止原因是 tool（Gemini 调用工具时也报 STOP）。
func fixStop(stop string, parts []Part) string {
	if stop == "" || stop == StopEnd {
		for _, p := range parts {
			if p.Kind == ToolCall {
				return StopTool
			}
		}
	}
	if stop == "" {
		return StopEnd
	}
	return stop
}

// textOf 拼接 parts 里的文本。
func textOf(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Kind == Text {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// collector 把 IR 事件攒成 Response：编码器用它记下完整的内容（工具参数、推理状态）。
type collector struct {
	parts []Part
	open  int // 打开的段在 parts 里的位置，-1 表示没有
	stop  string
	usage Usage
	model string
	id    string
}

func newCollector() *collector { return &collector{open: -1} }

func (c *collector) add(ev Event) {
	switch ev.Type {
	case EvStart:
		c.id, c.model = ev.ID, ev.Model
	case EvBlockStart:
		c.parts = append(c.parts, Part{Kind: ev.Kind, ID: ev.ID, Name: ev.Name, Custom: ev.Custom})
		c.open = len(c.parts) - 1
	case EvDelta:
		if c.open >= 0 {
			p := &c.parts[c.open]
			if p.Kind == ToolCall {
				p.Args = append(p.Args, ev.Text...)
			} else {
				p.Text += ev.Text
			}
		}
	case EvBlockStop:
		if c.open >= 0 {
			if ev.State != nil {
				c.parts[c.open].State = ev.State
			}
			if c.parts[c.open].Kind == ToolCall {
				c.parts[c.open].Args = argsOrEmpty(c.parts[c.open].Args)
			}
		}
		c.open = -1
	case EvDone:
		c.stop, c.usage = ev.Stop, ev.Usage
	}
}

// current 是打开的段，没有时为 nil。
func (c *collector) current() *Part {
	if c.open < 0 {
		return nil
	}
	return &c.parts[c.open]
}

// blocks 帮解码器维护“同一时间只有一段打开”：切换种类时关掉上一段。
type blocks struct {
	next int
	open int // 打开的段的 Index，-1 表示没有
	kind Kind
	// state 是打开的推理段结束时要带上的状态
	state *State
}

func newBlocks() *blocks { return &blocks{open: -1} }

// ensure 保证打开的是 kind 种类的段（不是工具调用），返回要先发的事件。
func (b *blocks) ensure(kind Kind) []Event {
	if b.open >= 0 && b.kind == kind {
		return nil
	}
	out := b.close()
	b.open, b.kind = b.next, kind
	b.next++
	return append(out, Event{Type: EvBlockStart, Index: b.open, Kind: kind})
}

// startTool 关掉打开的段，开一个工具调用段。
func (b *blocks) startTool(id, name string, custom bool) []Event {
	out := b.close()
	b.open, b.kind = b.next, ToolCall
	b.next++
	return append(out, Event{Type: EvBlockStart, Index: b.open, Kind: ToolCall, ID: id, Name: name, Custom: custom})
}

func (b *blocks) delta(text string) Event {
	return Event{Type: EvDelta, Index: b.open, Text: text}
}

func (b *blocks) close() []Event {
	if b.open < 0 {
		return nil
	}
	ev := Event{Type: EvBlockStop, Index: b.open, State: b.state}
	b.open, b.state = -1, nil
	return []Event{ev}
}

// upstreamMessage 从常见的错误体里取出给人看的消息。
func upstreamMessage(body []byte) string {
	var v struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal(body, &v) == nil {
		if len(v.Error) > 0 {
			var e struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(v.Error, &e) == nil && e.Message != "" {
				return e.Message
			}
			if s := rawString(v.Error); s != "" && s != "null" {
				return s
			}
		}
		if v.Message != "" {
			return v.Message
		}
		if v.Detail != "" {
			return v.Detail
		}
	}
	// Gemini 的错误是数组时（流式 JSON 数组）
	var arr []json.RawMessage
	if json.Unmarshal(body, &arr) == nil && len(arr) > 0 {
		return upstreamMessage(arr[0])
	}
	s := strings.Join(strings.Fields(string(body)), " ")
	if len(s) > 500 {
		s = s[:500] + "…"
	}
	return s
}

// UpstreamError 把上游的错误响应转成 Error：状态码不变，消息取上游的原文。
func UpstreamError(status int, body []byte) *Error {
	msg := upstreamMessage(body)
	if msg == "" {
		msg = fmt.Sprintf("upstream returned HTTP %d", status)
	}
	return &Error{Status: status, Type: TypeForStatus(status), Message: "upstream: " + msg}
}

// streamError 从流里的错误对象造 EvError：按错误里的 type / status / code 选状态码，gateway 据此
// 决定换不换候选（Anthropic 的 overloaded_error、rate_limit_error 等）。
func streamError(raw json.RawMessage) Event {
	var v struct {
		Type    string          `json:"type"`
		Status  json.RawMessage `json:"status"`
		Code    json.RawMessage `json:"code"`
		Message string          `json:"message"`
	}
	_ = json.Unmarshal(raw, &v)
	hint := strings.ToLower(v.Type + " " + rawString(v.Status) + " " + rawString(v.Code))
	status := 502
	switch {
	case strings.Contains(hint, "overload") || strings.Contains(hint, "unavailable"):
		status = 529
	case strings.Contains(hint, "rate") || strings.Contains(hint, "resource_exhausted") || strings.Contains(hint, "429"):
		status = 429
	case strings.Contains(hint, "auth") || strings.Contains(hint, "401"):
		status = 401
	case strings.Contains(hint, "permission") || strings.Contains(hint, "403"):
		status = 403
	case strings.Contains(hint, "invalid") || strings.Contains(hint, "400"):
		status = 400
	}
	msg := v.Message
	if msg == "" {
		msg = upstreamMessage(mustJSON(map[string]json.RawMessage{"error": raw}))
	}
	return Event{Type: EvError, Err: &Error{Status: status, Type: TypeForStatus(status), Message: "upstream: " + msg}}
}

// ChatIncludeUsage 报告 Chat 请求是否要了 stream_options.include_usage。
func ChatIncludeUsage(body []byte) bool {
	var v struct {
		StreamOptions struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}
	return json.Unmarshal(body, &v) == nil && v.StreamOptions.IncludeUsage
}

// EstimateTokens 粗估请求的输入 token 数（count_tokens 的上游不支持计数时用，docs/m1/01-plan.md
// §7.4 G6；需要时可以换成按模型的分词器）：文本按 3 字节一个 token（英文偏高、中文接近），图片按 1500 个。
// 宁可偏高：Agent 用它决定什么时候压缩上下文。
func EstimateTokens(req *Request) int {
	n := len(req.System)
	images := 0
	for _, m := range req.Messages {
		for _, p := range m.Parts {
			n += len(p.Text) + len(p.Args) + len(p.Name)
			if p.Kind == Image {
				images++
			}
			images += len(p.Images)
		}
	}
	for _, t := range req.Tools {
		n += len(t.Name) + len(t.Description) + len(t.Schema)
	}
	return n/3 + images*1500 + 1
}

// ResponseEvents 把一个完整的回复拆成事件（上游没按流式回复、客户端又要流式时用）。
func ResponseEvents(r *Response) []Event {
	out := []Event{{Type: EvStart, ID: r.ID, Model: r.Model}}
	for i, p := range r.Parts {
		out = append(out, Event{Type: EvBlockStart, Index: i, Kind: p.Kind, ID: p.ID, Name: p.Name, Custom: p.Custom})
		text := p.Text
		if p.Kind == ToolCall {
			text = string(argsOrEmpty(p.Args))
		}
		if text != "" {
			out = append(out, Event{Type: EvDelta, Index: i, Text: text})
		}
		out = append(out, Event{Type: EvBlockStop, Index: i, State: p.State})
	}
	return append(out, Event{Type: EvDone, Stop: fixStop(r.Stop, r.Parts), Usage: r.Usage})
}
