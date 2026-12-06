// Package wire 是四种推理协议（OpenAI Chat、OpenAI Responses、Anthropic Messages、Gemini）
// 的解析、渲染和流式转换（docs/m1/01-plan.md §7.4 G2、G3）。
//
// 客户端和上游说同一种协议时不经过这里（原样转发，只规整少数字段）；不同时：
// 客户端请求 → Parse → IR（Request）→ Build → 上游请求；上游响应 → Decode → IR（Response 或
// Event 流）→ Render / Encoder → 客户端响应。
//
// IR 只保留四种协议共有的部分。推理状态（Anthropic 的 signature、Responses 的
// encrypted_content、Gemini 的 thoughtSignature）对网关不透明，放在 Thinking Part 的 State 里，
// 带着来源（上游协议、provider）往返，见 seal.go 和 docs/m1/01-plan.md §7.8。
package wire

import (
	"encoding/json"
	"strings"
)

// Proto 是协议名。
type Proto string

const (
	Chat      Proto = "chat"
	Responses Proto = "responses"
	Anthropic Proto = "anthropic"
	Gemini    Proto = "gemini"
)

// Kind 是 Part 的种类。
type Kind string

const (
	Text       Kind = "text"
	Image      Kind = "image"
	ToolCall   Kind = "tool_call"
	ToolResult Kind = "tool_result"
	Thinking   Kind = "thinking"
)

// Part 是消息里的一段内容。
type Part struct {
	Kind Kind
	// Text：文本、推理内容，或工具结果的文本
	Text string

	// 图片：Data 是 base64（带 MediaType），或者 URL
	MediaType string
	Data      string
	URL       string

	// 工具调用：Args 是 JSON 对象。Custom 是 Responses 的自由格式工具（Codex 的 apply_patch），
	// 发给别的协议时当作只有一个字符串参数 input 的函数
	ID     string
	Name   string
	Args   json.RawMessage
	Custom bool

	// 工具结果：CallID 对应工具调用的 ID；Name 是调用的工具名（Gemini 要用，解析时按 CallID 补上）；
	// Images 是结果里的图片
	CallID  string
	IsError bool
	Images  []Part

	// 推理：上游给的不透明状态，可能为 nil（客户端自己带回的推理文本，来源未知）
	State *State
}

// State 是推理状态：来源和原始内容。只有来源和这次要发往的上游一致时才还给上游。
type State struct {
	Proto    Proto           `json:"p"`
	Provider string          `json:"v"`
	Data     json.RawMessage `json:"d,omitempty"`
}

// Matches 报告状态是否来自 proto 协议的 provider。
func (s *State) Matches(proto Proto, provider string) bool {
	return s != nil && s.Proto == proto && s.Provider == provider && provider != ""
}

// Message 是一轮对话。Role 是 user 或 assistant；工具结果放在 user 消息里（Anthropic 的形状）。
type Message struct {
	Role  string
	Parts []Part
}

// Tool 是模型可以调用的函数。
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
	Custom      bool // Responses 的自由格式工具
	// Namespace、Original：Responses 客户端 namespace 里的工具（Name 是展开后的 <namespace>__<name>），
	// 调用写回客户端时还原
	Namespace string
	Original  string
}

// Request 是一次模型调用，不管它是哪种协议发来的。
type Request struct {
	Model    string
	System   string
	Messages []Message
	Tools    []Tool
	// ToolChoice：""、auto、none、required，或 tool:<名字>
	ToolChoice string
	MaxTokens  int
	Temp       *float64
	TopP       *float64
	Stop       []string
	Stream     bool
	// Effort：""（客户端没说）、none、minimal、low、medium、high、xhigh、max
	Effort   string
	Parallel *bool
	// PreviousResponseID：Responses 的 previous_response_id。历史在上游，转到别的协议时还原不了
	PreviousResponseID string
	// Notes：Build 时的降级（推理状态带不回去、关掉了推理……），写进路由 trace
	Notes []string
}

// Usage 是 token 用量。Input 包含缓存读写的部分；Reasoning 包含在 Output 里。
type Usage struct {
	Input      int `json:"in"`
	Output     int `json:"out"`
	CacheRead  int `json:"cacheRead,omitempty"`
	CacheWrite int `json:"cacheWrite,omitempty"`
	Reasoning  int `json:"reasoning,omitempty"`
}

// 停止原因。
const (
	StopEnd    = "end"
	StopLength = "length"
	StopTool   = "tool"
	StopFilter = "filter"
)

// Response 是一次非流式的回复。
type Response struct {
	ID    string
	Model string // 上游自报的模型
	Parts []Part
	Stop  string
	Usage Usage
}

// EventType 是流式事件的种类。
type EventType int

const (
	// EvStart：回复开始（ID、Model）
	EvStart EventType = iota
	// EvBlockStart：一段内容开始（Index、Kind；工具调用带 ID、Name、Custom）
	EvBlockStart
	// EvDelta：内容增量（Index、Text：文本、推理文本或参数 JSON 的片段）
	EvDelta
	// EvBlockStop：一段内容结束（Index；推理带 State）
	EvBlockStop
	// EvDone：回复结束（Stop、Usage）
	EvDone
	// EvError：上游中途出错（Err）
	EvError
)

// Event 是流式回复里的一个事件。内容段按 Index 依次出现，同一时间只有一段是打开的。
type Event struct {
	Type   EventType
	Index  int
	Kind   Kind
	ID     string
	Name   string
	Custom bool
	Text   string
	State  *State
	Stop   string
	Usage  Usage
	Model  string
	Err    *Error
}

// Error 是要按客户端协议的形状返回的错误。
type Error struct {
	Status  int
	Type    string // 见 Err* 常量
	Message string
	// Code 是 birdie 自己的错误码（plugin_unconfirmed 等），Chat / Responses 的错误体里写进 code
	Code string
}

func (e *Error) Error() string { return e.Message }

// 错误种类，各协议的错误形状里用对应的写法。
const (
	ErrInvalid     = "invalid_request"
	ErrAuth        = "authentication"
	ErrPermission  = "permission"
	ErrNotFound    = "not_found"
	ErrRateLimit   = "rate_limit"
	ErrOverloaded  = "overloaded"
	ErrUpstream    = "upstream"
	ErrTimeout     = "timeout"
	ErrUnsupported = "unsupported"
)

// TypeForStatus 按 HTTP 状态码选错误种类。
func TypeForStatus(status int) string {
	switch {
	case status == 400 || status == 413 || status == 422:
		return ErrInvalid
	case status == 401:
		return ErrAuth
	case status == 403:
		return ErrPermission
	case status == 404:
		return ErrNotFound
	case status == 429:
		return ErrRateLimit
	case status == 529 || status == 503:
		return ErrOverloaded
	case status == 504:
		return ErrTimeout
	}
	return ErrUpstream
}

// Invalid 是请求本身有问题（400）。
func Invalid(msg string) *Error {
	return &Error{Status: 400, Type: ErrInvalid, Message: msg}
}

// callNames 是 assistant 消息里工具调用 id → 名字，给需要名字的协议（Gemini）补工具结果的名字。
func callNames(ms []Message) map[string]string {
	out := map[string]string{}
	for _, m := range ms {
		for _, p := range m.Parts {
			if p.Kind == ToolCall {
				out[p.ID] = p.Name
			}
		}
	}
	return out
}

// argsOrEmpty 保证参数是 JSON 对象：空的、不合法的当作 {}。
func argsOrEmpty(a json.RawMessage) json.RawMessage {
	s := strings.TrimSpace(string(a))
	if s == "" || !json.Valid([]byte(s)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(s)
}

// customInput 取自由格式工具调用的 input 字符串（参数是 {"input": "…"}）。
func customInput(args json.RawMessage) string {
	var v struct {
		Input string `json:"input"`
	}
	if json.Unmarshal(args, &v) == nil && v.Input != "" {
		return v.Input
	}
	return string(args)
}

// customArgs 把自由格式工具的 input 包成 {"input": "…"}。
func customArgs(input string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"input": input})
	return b
}

// customSchema 是自由格式工具发给别的协议时的参数 schema。
var customSchema = json.RawMessage(`{"type":"object","properties":{"input":{"type":"string","description":"The raw input for the tool, in the format its description gives."}},"required":["input"]}`)

// dataURL 拼 data: URL；parseDataURL 拆开。
func dataURL(mediaType, data string) string { return "data:" + mediaType + ";base64," + data }

func parseDataURL(u string) (mediaType, data string, ok bool) {
	rest, found := strings.CutPrefix(u, "data:")
	if !found {
		return "", "", false
	}
	meta, data, found := strings.Cut(rest, ",")
	if !found {
		return "", "", false
	}
	meta, b64 := strings.CutSuffix(meta, ";base64")
	if !b64 {
		return "", "", false
	}
	return meta, data, true
}

// imagePart 从 URL（可能是 data: URL）造图片 Part。
func imagePart(u string) Part {
	if mt, data, ok := parseDataURL(u); ok {
		return Part{Kind: Image, MediaType: mt, Data: data}
	}
	return Part{Kind: Image, URL: u}
}

// imageURL 是图片 Part 的 URL 形式（base64 的转成 data: URL）。
func imageURL(p Part) string {
	if p.Data != "" {
		return dataURL(p.MediaType, p.Data)
	}
	return p.URL
}

// rawString 读 JSON 字符串，不是字符串时返回原文。
func rawString(r json.RawMessage) string {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	return string(r)
}

// stopList 读 string 或 []string。
func stopList(r json.RawMessage) []string {
	if len(r) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(r, &one) == nil {
		if one == "" {
			return nil
		}
		return []string{one}
	}
	var many []string
	_ = json.Unmarshal(r, &many)
	return many
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
