package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/outbound"
	"github.com/jorben/birdie/pkg/api"
)

// AnthropicVersion 是发给 Anthropic 协议上游的 anthropic-version。
const AnthropicVersion = "2023-06-01"

// maxListBody 是模型列表响应的上限。
const maxListBody = 8 << 20

// 协议名。
const (
	protoChat      = "chat"
	protoResponses = "responses"
	protoAnthropic = "anthropic"
	protoGemini    = "gemini"
)

// listProtocol 选拉模型列表用的协议。
func listProtocol(p *Provider) string {
	if pr, ok := FindPreset(p.Preset); ok && pr.List == protoGemini && p.Endpoints.Gemini != "" {
		return protoGemini
	}
	switch {
	case p.Endpoints.Chat != "":
		return protoChat
	case p.Endpoints.Responses != "":
		return protoResponses
	case p.Endpoints.Anthropic != "":
		return protoAnthropic
	default:
		return protoGemini
	}
}

// SetAuth 按协议给请求带上 key（W5 的转发也用它）。key 为空时不带（本地模型）。
func SetAuth(h http.Header, proto, key string) {
	if key == "" {
		return
	}
	switch proto {
	case protoAnthropic:
		// Anthropic 自己认 x-api-key；不少 Anthropic 兼容的厂商（OpenRouter 等）认 Bearer，两个都带
		h.Set("x-api-key", key)
		h.Set("Authorization", "Bearer "+key)
	case protoGemini:
		h.Set("x-goog-api-key", key)
	default:
		h.Set("Authorization", "Bearer "+key)
	}
}

func newRequest(ctx context.Context, p *Provider, proto, key, method, rawURL string, body any) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return nil, err
	}
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	SetAuth(req.Header, proto, key)
	if proto == protoAnthropic {
		req.Header.Set("anthropic-version", AnthropicVersion)
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// UpstreamError 是上游返回的错误：状态码和截断的原文。
type UpstreamError struct {
	Status int
	Body   string
}

func (e *UpstreamError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body)
}

func do(p *Provider, req *http.Request) ([]byte, error) {
	if p.proxyUndecryptable {
		return nil, errors.New("the provider's proxy can't be decrypted; enter it again")
	}
	hc, err := outbound.Client(p.proxy)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxListBody))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		msg := strings.Join(strings.Fields(string(b)), " ")
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return nil, &UpstreamError{Status: resp.StatusCode, Body: msg}
	}
	return b, nil
}

func firstKey(p *Provider) (string, error) {
	for _, k := range p.Keys {
		if k.Usable() {
			return k.plain, nil
		}
	}
	if len(p.Keys) > 0 {
		return "", errors.New("no usable key (all disabled or undecryptable)")
	}
	return "", nil
}

// listModels 拉模型列表。预设给定了列表的（厂商没有可用的 /models）直接用它。
func listModels(ctx context.Context, p *Provider) ([]string, error) {
	if fixed := p.presetModels(); len(fixed) > 0 {
		return fixed, nil
	}
	key, err := firstKey(p)
	if err != nil {
		return nil, err
	}
	ids, err := fetchList(ctx, p, listProtocol(p), key)
	if err != nil {
		return nil, err
	}
	return filterChatModels(ids), nil
}

func fetchList(ctx context.Context, p *Provider, proto, key string) ([]string, error) {
	switch proto {
	case protoAnthropic:
		return listAnthropic(ctx, p, key)
	case protoGemini:
		return listGemini(ctx, p, key)
	}
	base := p.Endpoints.Chat
	if proto == protoResponses {
		base = p.Endpoints.Responses
	}
	req, err := newRequest(ctx, p, proto, key, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	b, err := do(p, req)
	if err != nil {
		return nil, err
	}
	return parseOpenAIList(b)
}

// parseOpenAIList 读 OpenAI 形状的 /models：{"data":[{"id":…}]}；也接受 {"models":[…]}
// 和顶层数组（一些兼容端点这样返回），条目的名字在 id 或 name 里。
func parseOpenAIList(b []byte) ([]string, error) {
	type entry struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var top struct {
		Data   []entry `json:"data"`
		Models []entry `json:"models"`
	}
	var arr []entry
	if json.Unmarshal(b, &top) != nil {
		if err := json.Unmarshal(b, &arr); err != nil {
			return nil, fmt.Errorf("model list isn't JSON: %s", snippet(b))
		}
	}
	entries := append(append(top.Data, top.Models...), arr...)
	var ids []string
	for _, e := range entries {
		id := e.ID
		if id == "" {
			id = e.Name
		}
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 && len(entries) == 0 && !bytes.Contains(b, []byte(`"data"`)) && !bytes.Contains(b, []byte(`"models"`)) {
		return nil, fmt.Errorf("model list has no data: %s", snippet(b))
	}
	return ids, nil
}

func listAnthropic(ctx context.Context, p *Provider, key string) ([]string, error) {
	var ids []string
	after := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"limit": {"1000"}}
		if after != "" {
			q.Set("after_id", after)
		}
		req, err := newRequest(ctx, p, protoAnthropic, key, http.MethodGet, p.Endpoints.Anthropic+"/v1/models?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		b, err := do(p, req)
		if err != nil {
			return nil, err
		}
		var r struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("model list isn't JSON: %s", snippet(b))
		}
		for _, d := range r.Data {
			ids = append(ids, d.ID)
		}
		if !r.HasMore || r.LastID == "" || r.LastID == after {
			break
		}
		after = r.LastID
	}
	return ids, nil
}

func listGemini(ctx context.Context, p *Provider, key string) ([]string, error) {
	var ids []string
	token := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"pageSize": {"1000"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		req, err := newRequest(ctx, p, protoGemini, key, http.MethodGet, p.Endpoints.Gemini+"/models?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		b, err := do(p, req)
		if err != nil {
			return nil, err
		}
		var r struct {
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			Next string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil, fmt.Errorf("model list isn't JSON: %s", snippet(b))
		}
		for _, m := range r.Models {
			if len(m.Methods) > 0 && !contains(m.Methods, "generateContent") {
				continue // embeddings 等
			}
			ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
		}
		if r.Next == "" || r.Next == token {
			break
		}
		token = r.Next
	}
	return ids, nil
}

// nonChat 是明显不是对话模型的 id 片段：厂商的 /models 常常把 embedding、语音、生图模型一起列出来。
var nonChat = []string{"embedding", "embed-", "tts", "whisper", "dall-e", "moderation", "rerank", "transcribe", "text-search", "-similarity"}

func filterChatModels(ids []string) []string {
	out := ids[:0:0]
	for _, id := range ids {
		lower := strings.ToLower(id)
		skip := false
		for _, n := range nonChat {
			if strings.Contains(lower, n) {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, id)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func snippet(b []byte) string {
	s := strings.Join(strings.Fields(string(b)), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// testKey 测一个 key：能拉模型列表就拉，否则发一条最短的对话。
func testKey(ctx context.Context, p *Provider, k Key) api.KeyTestResult {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	start := time.Now()
	r := api.KeyTestResult{}
	if k.undecryptable {
		r.Error = "the key can't be decrypted; enter it again"
		return r
	}
	var err error
	if len(p.presetModels()) > 0 {
		r.Method = "chat"
		err = tinyChat(ctx, p, k.plain)
	} else {
		r.Method = "models"
		_, err = fetchList(ctx, p, listProtocol(p), k.plain)
	}
	r.LatencyMs = time.Since(start).Milliseconds()
	var ue *UpstreamError
	switch {
	case err == nil:
		r.OK = true
		r.Status = http.StatusOK
	case errors.As(err, &ue):
		r.Status, r.Error = ue.Status, ue.Body
	default:
		r.Error = err.Error()
	}
	return r
}

// tinyChat 用第一个启用的模型发一条最短的对话（max tokens 1）。
func tinyChat(ctx context.Context, p *Provider, key string) error {
	models := p.EnabledModels()
	if len(models) == 0 {
		return errors.New("no enabled model to test with")
	}
	model := models[0]
	var (
		proto, u string
		body     any
	)
	msgs := []map[string]string{{"role": "user", "content": "hi"}}
	switch {
	case p.Endpoints.Chat != "":
		proto, u = protoChat, p.Endpoints.Chat+"/chat/completions"
		body = map[string]any{"model": model, "messages": msgs, "max_tokens": 1}
	case p.Endpoints.Anthropic != "":
		proto, u = protoAnthropic, p.Endpoints.Anthropic+"/v1/messages"
		body = map[string]any{"model": model, "messages": msgs, "max_tokens": 1}
	case p.Endpoints.Responses != "":
		proto, u = protoResponses, p.Endpoints.Responses+"/responses"
		body = map[string]any{"model": model, "input": "hi", "max_output_tokens": 16}
	default:
		proto, u = protoGemini, p.Endpoints.Gemini+"/models/"+url.PathEscape(model)+":generateContent"
		body = map[string]any{"contents": []any{map[string]any{"role": "user", "parts": []any{map[string]string{"text": "hi"}}}},
			"generationConfig": map[string]int{"maxOutputTokens": 1}}
	}
	req, err := newRequest(ctx, p, proto, key, http.MethodPost, u, body)
	if err != nil {
		return err
	}
	_, err = do(p, req)
	return err
}
