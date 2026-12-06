// Package models 汇总一个实例所有可选的模型（docs/m1/01-plan.md §6.3）：provider 的模型，
// 加上模型目录的元数据。管理 API 的 GET /api/v1/models 用它，W5 起推理面的 /v1/models 也用它；
// 插件账号的模型由插件宿主表示成 provider 传进来（Kind 是 plugin）；路由组和 auto/<model> 是 W7。
package models

import (
	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/pkg/api"
)

// 模型的种类。
const (
	KindProvider = "provider"
	KindPlugin   = "plugin" // 插件账号的模型（provider.Provider.Plugin 不为空）
)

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
