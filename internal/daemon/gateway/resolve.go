package gateway

import (
	"slices"
	"strings"

	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/wire"
)

// route 是一个目标：某个 provider（或插件）的某个模型。
type route struct {
	p         *provider.Provider
	model     string // 发给上游的模型 id
	canonical string // <provider>/<model>
	effort    string // 推理档位：成员固定的，否则是模型名后缀给的；空表示没有
}

// 解析结果的种类。
const (
	kindProvider = "provider"
	kindGroup    = "group"
	kindAuto     = "auto"
)

// resolution 是模型名解析的结果：一个或多个目标，每个目标的每个可用 key 是一个候选。
type resolution struct {
	name    string // 规范名：<provider>/<model>、group/<id> 或 auto/<model>；API Key 的模型限制先按它检查
	kind    string
	routing string // 候选之间的策略
	pool    string // rotate 的计数键
	targets []route
	notes   []string // 跳过的成员
}

// resolve 按 docs/m1/01-plan.md §7.2 解析模型名：
//  1. group/<id>：路由组，成员按顺序展开（嵌套的组、auto/<model> 也展开），解析不了的成员跳过；
//  2. auto/<model>：所有启用的 provider 里列表中有这个模型的（按 provider 的顺序）；
//  3. 和模型列表里的某一项完全相同（<provider>/<model>）；
//  4. 第一个 / 之前是 provider id：/ 之后原样发给上游，即使不在列表里（手动禁用的除外）；
//  5. 裸模型名：只有一个 provider 提供时就是它，两个以上提供时等同 auto/<model>；
//  6. 都不是：404。
//
// 推理档位后缀（:none / :low / :medium / :high / :off）先按完整的名字找一遍，找不到再拆掉后缀找，
// 所以模型 id 本身以 :low 结尾时完全匹配优先。成员自己带的档位（ds/m:high）优先于请求的后缀。
// 插件以宿主给的 provider 表示参与解析（provider 优先）。
func resolve(providers []*provider.Provider, groups []*group.Group, name string) (resolution, *wire.Error) {
	notFound := &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "model not found: " + name}
	base, effort := group.SplitEffort(name)
	if id, ok := strings.CutPrefix(base, group.Prefix); ok {
		i := slices.IndexFunc(groups, func(gr *group.Group) bool { return gr.ID == id })
		if i < 0 {
			return resolution{}, notFound
		}
		gr := groups[i]
		res := resolution{name: group.Prefix + gr.ID, kind: kindGroup, routing: gr.Routing, pool: group.Prefix + gr.ID}
		res.targets, res.notes = expand(providers, groups, gr, effort, nil)
		if len(res.targets) == 0 {
			return resolution{}, &wire.Error{Status: 503, Type: wire.ErrOverloaded,
				Message: "no member of " + res.name + " can be reached now: " + strings.Join(res.notes, "; ")}
		}
		return res, nil
	}
	if model, ok := strings.CutPrefix(base, group.AutoPrefix); ok {
		res := autoResolution(providers, model, effort)
		if len(res.targets) == 0 {
			return resolution{}, notFound
		}
		return res, nil
	}
	one := func(r route) resolution {
		return resolution{name: r.canonical, kind: kindProvider, routing: r.p.Routing, pool: r.p.ID, targets: []route{r}}
	}
	// 3 和 5：列表里完全相同的；完全匹配优先于档位后缀
	try := func(n, e string) (resolution, bool) {
		if r, ok := listedPrefixed(providers, n); ok {
			r.effort = e
			return one(r), true
		}
		switch off := offering(providers, n); {
		case len(off) == 1:
			off[0].effort = e
			return one(off[0]), true
		case len(off) > 1:
			return autoResolution(providers, n, e), true
		}
		return resolution{}, false
	}
	if res, ok := try(name, ""); ok {
		return res, nil
	}
	if effort != "" {
		if res, ok := try(base, effort); ok {
			return res, nil
		}
	}
	// 4：已知的 provider 前缀，/ 之后原样发给上游
	n, e := name, ""
	if effort != "" {
		n, e = base, effort
	}
	if r, err := direct(providers, n); err != nil {
		return resolution{}, err
	} else if r != nil {
		r.effort = e
		return one(*r), nil
	}
	return resolution{}, notFound
}

// listedPrefixed 在启用的 provider 的模型列表里找 <provider>/<model>。
func listedPrefixed(providers []*provider.Provider, name string) (route, bool) {
	pid, model, ok := strings.Cut(name, "/")
	if !ok {
		return route{}, false
	}
	for _, p := range providers {
		if p.ID == pid && p.Enabled && slices.Contains(p.EnabledModels(), model) {
			return route{p: p, model: model, canonical: p.ID + "/" + model}, true
		}
	}
	return route{}, false
}

// offering 是列表里有裸模型名 model 的启用的 provider（按 provider 的顺序）。
func offering(providers []*provider.Provider, model string) []route {
	var out []route
	if model == "" {
		return nil
	}
	for _, p := range providers {
		if p.Enabled && slices.Contains(p.EnabledModels(), model) {
			out = append(out, route{p: p, model: model, canonical: p.ID + "/" + model})
		}
	}
	return out
}

// autoResolution 是 auto/<model>：列表里有 model 的每个 provider 一个目标，按 provider 的顺序。
func autoResolution(providers []*provider.Provider, model, effort string) resolution {
	res := resolution{name: group.AutoPrefix + model, kind: kindAuto, routing: "order", pool: group.AutoPrefix + model}
	for _, r := range offering(providers, model) {
		r.effort = effort
		res.targets = append(res.targets, r)
	}
	return res
}

// direct 解析 <provider>/<model>：provider 存在就是它，模型不在列表里也行；provider 停用、模型被手动
// 禁用时返回 404；第一个 / 之前不是 provider 时返回 nil。
func direct(providers []*provider.Provider, name string) (*route, *wire.Error) {
	pid, model, ok := strings.Cut(name, "/")
	if !ok || model == "" {
		return nil, nil
	}
	for _, p := range providers {
		if p.ID != pid {
			continue
		}
		if !p.Enabled {
			return nil, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "provider " + pid + " is disabled"}
		}
		for _, m := range p.Models {
			if m.ID == model && m.Disabled {
				return nil, &wire.Error{Status: 404, Type: wire.ErrNotFound, Message: "model " + name + " is disabled"}
			}
		}
		return &route{p: p, model: model, canonical: p.ID + "/" + model}, nil
	}
	return nil, nil
}

// expand 按顺序展开组的成员；effort 是请求的档位后缀（成员自己带的优先）。visited 防止环
// （保存时已经检查过，这里再兜底）。返回目标和跳过的成员的说明。
func expand(providers []*provider.Provider, groups []*group.Group, gr *group.Group, effort string, visited []string) ([]route, []string) {
	if slices.Contains(visited, gr.ID) || len(visited) >= group.MaxDepth {
		return nil, []string{"group/" + gr.ID + " refers back to itself"}
	}
	visited = append(visited, gr.ID)
	var out []route
	var notes []string
	seen := map[string]bool{}
	add := func(r route) {
		if k := r.canonical + ":" + r.effort; !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	for _, m := range gr.Members {
		base, meff := group.SplitEffort(m)
		if meff == "" {
			meff = effort
		}
		switch {
		case strings.HasPrefix(base, group.Prefix):
			i := slices.IndexFunc(groups, func(x *group.Group) bool { return group.Prefix+x.ID == base })
			if i < 0 {
				notes = append(notes, m+": no such group")
				continue
			}
			rs, ns := expand(providers, groups, groups[i], meff, visited)
			for _, r := range rs {
				add(r)
			}
			notes = append(notes, ns...)
		case strings.HasPrefix(base, group.AutoPrefix):
			res := autoResolution(providers, strings.TrimPrefix(base, group.AutoPrefix), meff)
			if len(res.targets) == 0 {
				notes = append(notes, m+": no provider lists it")
			}
			for _, r := range res.targets {
				add(r)
			}
		default:
			r, err := direct(providers, base)
			switch {
			case err != nil:
				notes = append(notes, m+": "+err.Message)
			case r == nil:
				notes = append(notes, m+": no such provider or plugin")
			default:
				r.effort = meff
				add(*r)
			}
		}
	}
	return out, notes
}

// missing 是组里现在解析不了的成员（GET /groups 用）。
func missing(providers []*provider.Provider, groups []*group.Group, gr *group.Group) []string {
	var out []string
	for _, m := range gr.Members {
		one := &group.Group{ID: gr.ID, Members: []string{m}}
		if rs, _ := expand(providers, groups, one, "", nil); len(rs) == 0 {
			out = append(out, m)
		}
	}
	return out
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
