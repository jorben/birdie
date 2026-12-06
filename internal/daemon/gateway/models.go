package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/auth"
	"github.com/jorben/birdie/internal/daemon/models"
	"github.com/jorben/birdie/internal/daemon/wire"
	"github.com/jorben/birdie/pkg/api"
)

// allowedModels 是调用方 key 允许使用的模型（§7.1：推理面的 /v1/models 只列这些，只列规范名）。
func (g *Gateway) allowedModels(k auth.Key) []api.Model {
	var out []api.Model
	ps := g.allProviders()
	for _, m := range models.WithGroups(models.List(ps, g.Catalog), ps, g.groupList(), g.Catalog) {
		if k.Allows(m.ID) {
			out = append(out, m)
		}
	}
	return out
}

// anthropicShape：带 anthropic-version 头的请求（Claude Code）返回 Anthropic 形状的列表。
func anthropicShape(r *http.Request) bool { return r.Header.Get("anthropic-version") != "" }

func openAIModel(m api.Model) map[string]any {
	return map[string]any{"id": m.ID, "object": "model", "created": 0, "owned_by": m.Provider}
}

func anthropicModel(m api.Model) map[string]any {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	return map[string]any{"type": "model", "id": m.ID, "display_name": name, "created_at": time.Unix(0, 0).UTC().Format(time.RFC3339)}
}

func geminiModel(m api.Model) map[string]any {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	out := map[string]any{"name": "models/" + m.ID, "displayName": name,
		"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent", "countTokens"}}
	if m.Context > 0 {
		out["inputTokenLimit"] = m.Context
	}
	if m.MaxOutput > 0 {
		out["outputTokenLimit"] = m.MaxOutput
	}
	return out
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (g *Gateway) listModels(w http.ResponseWriter, r *http.Request) {
	proto := wire.Chat
	if anthropicShape(r) {
		proto = wire.Anthropic
	}
	k, ok := g.authenticate(w, r, proto)
	if !ok {
		return
	}
	ms := g.allowedModels(k)
	if proto == wire.Anthropic {
		data := []any{}
		for _, m := range ms {
			data = append(data, anthropicModel(m))
		}
		first, last := "", ""
		if len(ms) > 0 {
			first, last = ms[0].ID, ms[len(ms)-1].ID
		}
		writeJSON(w, map[string]any{"data": data, "has_more": false, "first_id": first, "last_id": last})
		return
	}
	data := []any{}
	for _, m := range ms {
		data = append(data, openAIModel(m))
	}
	writeJSON(w, map[string]any{"object": "list", "data": data})
}

func (g *Gateway) getModel(w http.ResponseWriter, r *http.Request) {
	proto := wire.Chat
	if anthropicShape(r) {
		proto = wire.Anthropic
	}
	k, ok := g.authenticate(w, r, proto)
	if !ok {
		return
	}
	id := r.PathValue("id")
	for _, m := range g.allowedModels(k) {
		if m.ID == id {
			if proto == wire.Anthropic {
				writeJSON(w, anthropicModel(m))
			} else {
				writeJSON(w, openAIModel(m))
			}
			return
		}
	}
	fail(w, proto, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "model not found: " + id})
}

func (g *Gateway) listGeminiModels(w http.ResponseWriter, r *http.Request) {
	k, ok := g.authenticate(w, r, wire.Gemini)
	if !ok {
		return
	}
	out := []any{}
	for _, m := range g.allowedModels(k) {
		out = append(out, geminiModel(m))
	}
	writeJSON(w, map[string]any{"models": out})
}

func (g *Gateway) getGeminiModel(w http.ResponseWriter, r *http.Request) {
	k, ok := g.authenticate(w, r, wire.Gemini)
	if !ok {
		return
	}
	id := strings.TrimPrefix(r.PathValue("name"), "models/")
	for _, m := range g.allowedModels(k) {
		if m.ID == id {
			writeJSON(w, geminiModel(m))
			return
		}
	}
	fail(w, wire.Gemini, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "model not found: " + id})
}

// countTokens 处理 Anthropic 的 /v1/messages/count_tokens：上游是 Anthropic 协议时原样转发；
// 上游不支持（404、405、501）或不是 Anthropic 协议时返回估算值（§7.4 G1、G6）。
func (g *Gateway) countTokens(w http.ResponseWriter, r *http.Request) {
	k, ok := g.authenticate(w, r, wire.Anthropic)
	if !ok {
		return
	}
	body, e := readBody(w, r)
	if e != nil {
		fail(w, wire.Anthropic, e)
		return
	}
	var head struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &head)
	c := &call{proto: wire.Anthropic, key: k, body: body, requested: head.Model}
	if !g.prepare(w, c) {
		return
	}
	if c.rt.p.Endpoints.Anthropic != "" && c.rt.p.Plugin == "" {
		c.up = wire.Anthropic
		fwd := mergeModel(body, c.rt.model)
		req, err := g.newUpstream(r.Context(), r, c, c.rt.p.Endpoints.Anthropic+"/v1/messages/count_tokens", fwd)
		if err == nil {
			if resp, err := g.send(req, c); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
				resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
					// 兼容 Anthropic 协议的厂商大多没有这个接口：估算
				default:
					copyHeader(w.Header(), resp.Header, "Content-Type")
					w.WriteHeader(resp.StatusCode)
					_, _ = w.Write(b)
					return
				}
			}
		}
	}
	req, err := wire.For(wire.Anthropic).ParseRequest(body, nil)
	if err != nil {
		fail(w, wire.Anthropic, wire.Invalid(err.Error()))
		return
	}
	writeJSON(w, map[string]int{"input_tokens": wire.EstimateTokens(req)})
}

// geminiCountTokens 处理 Gemini 的 :countTokens：上游是 Gemini 协议时转发，否则估算。
func (g *Gateway) geminiCountTokens(w http.ResponseWriter, r *http.Request, c *call) {
	if !g.prepare(w, c) {
		return
	}
	if c.rt.p.Endpoints.Gemini != "" && c.rt.p.Plugin == "" {
		c.up = wire.Gemini
		req, err := g.newUpstream(r.Context(), r, c, upstreamURL(c.rt.p, wire.Gemini, c.rt.model, "countTokens"), c.body)
		if err == nil {
			if resp, err := g.send(req, c); err == nil {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
				resp.Body.Close()
				copyHeader(w.Header(), resp.Header, "Content-Type")
				w.WriteHeader(resp.StatusCode)
				_, _ = w.Write(b)
				return
			}
		}
	}
	// countTokens 的请求体是 {contents} 或 {generateContentRequest: {...}}
	body := c.body
	var wrapped struct {
		GenerateContentRequest json.RawMessage `json:"generateContentRequest"`
	}
	if json.Unmarshal(body, &wrapped) == nil && len(wrapped.GenerateContentRequest) > 0 {
		body = wrapped.GenerateContentRequest
	}
	req, err := wire.For(wire.Gemini).ParseRequest(body, nil)
	if err != nil {
		fail(w, wire.Gemini, wire.Invalid(err.Error()))
		return
	}
	writeJSON(w, map[string]int{"totalTokens": wire.EstimateTokens(req)})
}

// mergeModel 把请求体里的 model 换成 id。
func mergeModel(body []byte, id string) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	m["model"], _ = json.Marshal(id)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(m) != nil {
		return body
	}
	return bytes.TrimSpace(buf.Bytes())
}
