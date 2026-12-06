// Package models 汇总一个实例所有可选的模型（docs/m1/01-plan.md §6.3）：provider 的模型，
// 加上模型目录的元数据。管理 API 的 GET /api/v1/models 用它，W5 起推理面的 /v1/models 也用它；
// 插件账号的模型由插件宿主表示成 provider 传进来（Kind 是 plugin）；路由组和自动发现组 auto/<model>
// 由 WithGroups 加上。
package models

import (
	"strings"

	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/pkg/api"
)

// 模型的种类。
const (
	KindProvider = "provider"
	KindPlugin   = "plugin" // 插件账号的模型（provider.Provider.Plugin 不为空）
	KindGroup    = "group"  // 路由组 group/<id>
	KindAuto     = "auto"   // 自动发现组 auto/<model>
)

// Auto 是一个自动发现组：两个以上启用的 provider（或插件）的列表里都有的同一个模型 id。
type Auto struct {
	Model     string
	Providers []string // 按 provider 的顺序
}

// Autos 返回全部自动发现组，按模型第一次出现的顺序。
func Autos(providers []*provider.Provider) []Auto {
	idx := map[string]int{}
	var all []Auto
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		for _, id := range p.EnabledModels() {
			i, ok := idx[id]
			if !ok {
				i = len(all)
				idx[id] = i
				all = append(all, Auto{Model: id})
			}
			all[i].Providers = append(all[i].Providers, p.ID)
		}
	}
	var out []Auto
	for _, a := range all {
		if len(a.Providers) >= 2 {
			out = append(out, a)
		}
	}
	return out
}

// WithGroups 在 list 后面加上路由组和自动发现组。组的元数据（上下文、推理……）取自第一个能解析的
// 成员，不带价格（成员之间可能不同）。
func WithGroups(list []api.Model, providers []*provider.Provider, groups []*group.Group, cat *catalog.Catalog) []api.Model {
	byID := map[string]*provider.Provider{}
	for _, p := range providers {
		if p.Enabled {
			byID[p.ID] = p
		}
	}
	meta := func(m api.Model, pid, model string) api.Model {
		if p := byID[pid]; p != nil {
			d := Describe(p, model, cat)
			m.Known, m.Context, m.MaxOutput, m.Reasoning, m.Efforts, m.ToolCall, m.Input = d.Known, d.Context, d.MaxOutput, d.Reasoning, d.Efforts, d.ToolCall, d.Input
			if m.Name == "" {
				m.Name = d.Name
			}
		}
		return m
	}
	for _, g := range groups {
		m := api.Model{ID: group.Prefix + g.ID, Kind: KindGroup, Name: g.Name}
		for _, mem := range g.Members {
			base, _ := group.SplitEffort(mem)
			if pid, model, ok := strings.Cut(base, "/"); ok && byID[pid] != nil {
				m = meta(m, pid, model)
				break
			}
		}
		list = append(list, m)
	}
	for _, a := range Autos(providers) {
		list = append(list, meta(api.Model{ID: group.AutoPrefix + a.Model, Kind: KindAuto, Upstream: a.Model}, a.Providers[0], a.Model))
	}
	return list
}

// List 返回启用的 provider 里启用的模型，按 provider 的顺序、再按各自列表的顺序。
// 价格已乘上 provider 的 priceRate。cat 为 nil 时不带元数据。
func List(providers []*provider.Provider, cat *catalog.Catalog) []api.Model {
	out := []api.Model{}
	for _, p := range providers {
		if !p.Enabled {
			continue
		}
		for _, id := range p.EnabledModels() {
			out = append(out, Describe(p, id, cat))
		}
	}
	return out
}

// Describe 是 provider p 的模型 id 的描述。
func Describe(p *provider.Provider, id string, cat *catalog.Catalog) api.Model {
	m := api.Model{ID: p.ID + "/" + id, Kind: KindProvider, Provider: p.ID, Upstream: id}
	if p.Plugin != "" {
		m.Kind = KindPlugin
	}
	if cat == nil {
		return m
	}
	meta, _, ok := cat.Lookup(id, p.CatalogPrefer())
	if !ok {
		return m
	}
	m.Known = true
	m.Name, m.Context, m.MaxOutput = meta.Name, meta.Context, meta.MaxOutput
	m.Reasoning, m.Efforts, m.ToolCall, m.Input = meta.Reasoning, meta.Efforts, meta.ToolCall, meta.Input
	if meta.Price != nil && p.Plugin == "" {
		r := p.PriceRate
		if r == 0 {
			r = 1
		}
		m.Price = &api.Price{Input: meta.Price.Input * r, Output: meta.Price.Output * r, CacheRead: meta.Price.CacheRead * r, CacheWrite: meta.Price.CacheWrite * r}
	}
	return m
}
