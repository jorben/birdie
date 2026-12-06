package gateway

import (
	"slices"
	"strings"

	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/wire"
)

// route 是模型名解析的结果。
type route struct {
	p         *provider.Provider
	model     string // 发给上游的模型 id
	canonical string // <provider>/<model>，API Key 的模型限制按它检查
	effort    string // 模型名后缀给的推理档位，空表示没有
}

// resolve 按 docs/m1/01-plan.md §7.2 解析模型名：
//  1. 和模型列表里的某一项完全相同；
//  2. 第一个 / 之前是 provider id：/ 之后原样发给上游，即使不在列表里（手动禁用的除外）；
//  3. 裸模型名：在所有启用的 provider 的模型列表里找完全相同的；
//  4. 都不是：404。
//
// 推理档位后缀（:none / :low / :medium / :high / :off）先按完整的名字找一遍，找不到再拆掉后缀找，
// 所以模型 id 本身以 :low 结尾时完全匹配优先。插件以宿主给的 provider 表示参与解析（provider 优先）；路由组、auto/<model> 是 W7；
// 现在裸模型名有多个 provider 提供时取顺序上的第一个。
func resolve(providers []*provider.Provider, name string) (route, *wire.Error) {
	base, effort := name, ""
	if i := strings.LastIndexByte(name, ':'); i > 0 {
		if suffix := strings.ToLower(name[i+1:]); slices.Contains(wire.Efforts, suffix) {
			base, effort = name[:i], wire.NormalizeEffort(suffix)
		}
	}
	// 1 和 3：列表里完全相同的（带前缀的规范名或裸名）；完全匹配优先于档位后缀
	if r, ok := listed(providers, name); ok {
		return r, nil
	}
	if effort != "" {
		if r, ok := listed(providers, base); ok {
			r.effort = effort
			return r, nil
		}
	}
	// 2：已知的 provider 前缀，/ 之后原样发给上游
	n, e := name, ""
	if effort != "" {
		n, e = base, effort
	}
	if pid, model, ok := strings.Cut(n, "/"); ok && model != "" {
		for _, p := range providers {
			if p.ID != pid {
				continue
			}
			if !p.Enabled {
				return route{}, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "provider " + pid + " is disabled"}
			}
			for _, m := range p.Models {
				if m.ID == model && m.Disabled {
					return route{}, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "model " + n + " is disabled"}
				}
			}
			return route{p: p, model: model, canonical: p.ID + "/" + model, effort: e}, nil
		}
	}
	return route{}, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "model not found: " + name}
}

// listed 在启用的 provider 的模型列表里找 name：先当作 <provider>/<model>，再当作裸名。
func listed(providers []*provider.Provider, name string) (route, bool) {
	if name == "" {
		return route{}, false
	}
	if pid, model, ok := strings.Cut(name, "/"); ok {
		for _, p := range providers {
			if p.ID == pid && p.Enabled && slices.Contains(p.EnabledModels(), model) {
				return route{p: p, model: model, canonical: p.ID + "/" + model}, true
			}
		}
	}
	for _, p := range providers {
		if p.Enabled && slices.Contains(p.EnabledModels(), name) {
			return route{p: p, model: name, canonical: p.ID + "/" + name}, true
		}
	}
	return route{}, false
}

// upstreamProto 选上游协议：provider 有和客户端相同的协议就原样转发；否则按
// Anthropic → Responses → Chat → Gemini 的顺序选第一个有端点的（前两种保留推理状态最完整）。
func upstreamProto(p *provider.Provider, client wire.Proto) wire.Proto {
	if endpoint(p, client) != "" {
		return client
	}
	for _, proto := range []wire.Proto{wire.Anthropic, wire.Responses, wire.Chat, wire.Gemini} {
		if endpoint(p, proto) != "" {
			return proto
		}
	}
	return ""
}

func endpoint(p *provider.Provider, proto wire.Proto) string {
	switch proto {
	case wire.Chat:
		return p.Endpoints.Chat
	case wire.Responses:
		return p.Endpoints.Responses
	case wire.Anthropic:
		return p.Endpoints.Anthropic
	case wire.Gemini:
		return p.Endpoints.Gemini
	}
	return ""
}

// upstreamURL 按 docs/subsystems/providers-catalog.md 的拼接规则拼上游地址。
func upstreamURL(p *provider.Provider, proto wire.Proto, model, geminiMethod string) string {
	base := endpoint(p, proto)
	switch proto {
	case wire.Chat:
		return base + "/chat/completions"
	case wire.Responses:
		return base + "/responses"
	case wire.Anthropic:
		return base + "/v1/messages"
	}
	return base + "/models/" + model + ":" + geminiMethod
}
