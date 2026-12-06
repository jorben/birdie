package pages

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// providersPage 是 Providers 页（§6.1）：列表；从预设新建（区域、套餐）；编辑（key 只显示末尾 4 位，
// 不填的保留原值）；按 provider 的代理；测试连接；刷新模型；删除（被路由组引用时说明是哪些组）。
type providersPage struct {
	list    loader[[]api.Provider]
	presets loader[[]api.Preset]

	act action

	// 新建
	creating              bool
	preset, region        int
	newID, newKey, newURL string
	newProtocol           int
	// 编辑
	editing                  bool
	edit                     api.Provider
	editName, editKey, proxy string
	conflict                 bool
	// 测试结果，按 provider id
	tests map[string]api.ProviderTestResult
	// 删除确认
	deleting bool
	deleteID string
}

func (p *providersPage) invalidate() { p.list.invalidate() }

func (p *providersPage) view(c *ui.Context, m locales.Messages, b Backend) {
	ro := !online(b)
	p.list.need(b, func(ctx context.Context, cl *client.Client) ([]api.Provider, error) { return cl.Providers(ctx) })
	dui.Row(c, func() {
		dui.Muted(c, m.ProvidersIntro())
		dui.Spacer(c)
		if dui.Button(c, "new", m.ProvidersNew(), dui.Primary, ro) {
			p.creating, p.preset, p.region, p.newID, p.newKey, p.newURL = true, 0, 0, "", "", ""
			p.act = action{}
		}
	})
	if p.act.err != nil && !p.creating && !p.editing {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	if p.act.done != "" {
		dui.Banner(c, p.act.done, dui.Good)
	}
	switch {
	case !p.list.have && p.list.err != nil:
		dui.Banner(c, errorText(m, c.Locale(), p.list.err), dui.Bad)
	case !p.list.have:
		dui.Loading(c, m.Loading())
	case len(p.list.data) == 0:
		dui.Muted(c, m.ProvidersEmpty())
	default:
		for _, pv := range p.list.data {
			p.card(c, m, b, pv, ro)
		}
	}
	p.createDialog(c, m, b)
	p.editDialog(c, m, b)
	if dui.Confirm(c, "delete-confirm", &p.deleting, m.ProvidersDeleteTitle(p.deleteID), m.ProvidersDeleteMessage(), m.Delete(), m.Cancel()) {
		id := p.deleteID
		p.act.run(b, func(ctx context.Context, cl *client.Client) error { return cl.DeleteProvider(ctx, id) }, func() {
			p.act.done = m.ProvidersDeleted(id)
			p.list.invalidate()
		})
	}
}

func protocols(e api.Endpoints) string {
	var out []string
	for name, u := range map[string]string{"Chat": e.Chat, "Responses": e.Responses, "Anthropic": e.Anthropic, "Gemini": e.Gemini} {
		if u != "" {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " · ")
}

func (p *providersPage) card(c *ui.Context, m locales.Messages, b Backend, pv api.Provider, ro bool) {
	dui.Card(c, "provider-"+pv.ID, func() {
		dui.Row(c, func() {
			dui.Heading(c, pv.Name)
			dui.Mono(c, pv.ID)
			if !pv.Enabled {
				dui.Badge(c, m.Disabled(), dui.Warn)
			}
			dui.Spacer(c)
			if dui.Button(c, "test", m.ProvidersTest(), dui.Secondary, ro || p.act.busy, m.ActionOn(m.ProvidersTest(), pv.ID)) {
				id := pv.ID
				p.act.run(b, func(ctx context.Context, cl *client.Client) error {
					r, err := cl.TestProvider(ctx, id, "")
					if err == nil {
						b.Post(func() {
							if p.tests == nil {
								p.tests = map[string]api.ProviderTestResult{}
							}
							p.tests[id] = r
						})
					}
					return err
				}, nil)
			}
			if dui.Button(c, "refresh", m.ProvidersRefreshModels(), dui.Secondary, ro || p.act.busy, m.ActionOn(m.ProvidersRefreshModels(), pv.ID)) {
				id := pv.ID
				p.act.run(b, func(ctx context.Context, cl *client.Client) error {
					_, err := cl.RefreshProviderModels(ctx, id)
					return err
				}, func() { p.list.invalidate() })
			}
			if dui.Button(c, "edit", m.Edit(), dui.Secondary, ro, m.ActionOn(m.Edit(), pv.ID)) {
				p.editing, p.edit, p.editName, p.editKey, p.proxy, p.conflict = true, pv, pv.Name, "", pv.Proxy, false
				p.act = action{}
			}
			if dui.Button(c, "delete", m.Delete(), dui.Danger, ro, m.ActionOn(m.Delete(), pv.ID)) {
				p.deleting, p.deleteID = true, pv.ID
			}
		})
		dui.Muted(c, m.ProvidersSummary(protocols(pv.Endpoints), len(pv.Keys), len(pv.Models)))
		for _, k := range pv.Keys {
			line := m.ProvidersKey(k.Name, k.Last4)
			if k.Undecryptable {
				line += " — " + m.ProvidersKeyUndecryptable()
			}
			dui.Muted(c, line)
		}
		if pv.ModelsError != "" {
			dui.Banner(c, m.ProvidersModelsError(pv.ModelsError), dui.Warn)
		}
		if r, ok := p.tests[pv.ID]; ok {
			for _, kr := range r.Results {
				if kr.OK {
					dui.Badge(c, m.ProvidersTestOK(kr.KeyName, int(kr.LatencyMs)), dui.Good)
				} else {
					dui.Badge(c, m.ProvidersTestFailed(kr.KeyName, kr.Error), dui.Bad)
				}
			}
		}
	})
}

func (p *providersPage) createDialog(c *ui.Context, m locales.Messages, b Backend) {
	if !p.creating {
		return
	}
	p.presets.need(b, func(ctx context.Context, cl *client.Client) ([]api.Preset, error) { return cl.Presets(ctx) })
	dui.Dialog(c, "create", &p.creating, m.ProvidersNew(), func() {
		if !p.presets.have {
			dui.Loading(c, m.Loading())
			return
		}
		presets := p.presets.data
		names := make([]string, len(presets))
		for i, pr := range presets {
			names[i] = pr.Name
		}
		if dui.Choose(c, "preset", m.ProvidersPreset(), &p.preset, names) {
			p.region = 0
		}
		pr := presets[min(p.preset, len(presets)-1)]
		if pr.Note != "" {
			dui.Muted(c, pr.Note)
		}
		if len(pr.Regions) > 1 {
			regions := make([]string, len(pr.Regions))
			for i, r := range pr.Regions {
				regions[i] = r.Name
			}
			label := pr.RegionLabel
			if label == "" {
				label = m.ProvidersRegion()
			}
			dui.Choose(c, "region", label, &p.region, regions)
		}
		dui.Field(c, "id", m.ProvidersID(), &p.newID, pr.ID, false)
		if pr.Custom {
			dui.Choose(c, "protocol", m.ProvidersProtocol(), &p.newProtocol, []string{"Chat Completions", "Responses", "Anthropic Messages", "Gemini"})
			dui.Field(c, "url", m.ProvidersBaseURL(), &p.newURL, "https://api.example.com/v1", false)
		}
		if !pr.NoKey {
			dui.Field(c, "key", m.ProvidersAPIKey(), &p.newKey, "sk-…", true)
		}
		if pr.KeysURL != "" {
			dui.Muted(c, m.ProvidersKeysAt(pr.KeysURL))
		}
		if p.act.err != nil {
			dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
		}
		dui.Row(c, func() {
			dui.Spacer(c)
			if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
				p.creating = false
			}
			ok := (pr.NoKey || p.newKey != "") && (!pr.Custom || p.newURL != "")
			if dui.Button(c, "create", m.Create(), dui.Primary, !ok || p.act.busy || !online(b)) {
				spec := api.ProviderSpec{ID: strings.TrimSpace(p.newID), Preset: pr.ID}
				if spec.ID == "" {
					spec.ID = pr.ID
				}
				if len(pr.Regions) > 0 {
					spec.Region = pr.Regions[min(p.region, len(pr.Regions)-1)].ID
				}
				if pr.Custom {
					u := strings.TrimSpace(p.newURL)
					switch p.newProtocol {
					case 0:
						spec.Endpoints.Chat = u
					case 1:
						spec.Endpoints.Responses = u
					case 2:
						spec.Endpoints.Anthropic = u
					default:
						spec.Endpoints.Gemini = u
					}
				}
				if p.newKey != "" {
					spec.Keys = []api.ProviderKeySpec{{Secret: strings.TrimSpace(p.newKey)}}
				}
				p.act.run(b, func(ctx context.Context, cl *client.Client) error {
					pv, err := cl.CreateProvider(ctx, spec)
					if err == nil {
						b.Post(func() { p.act.done = m.ProvidersCreated(pv.ID, len(pv.Models)) })
					}
					return err
				}, func() {
					p.creating, p.newKey = false, ""
					p.list.invalidate()
				})
			}
		})
	})
	if !p.creating {
		p.newKey = "" // 关掉时不留着 key
	}
}

func (p *providersPage) editDialog(c *ui.Context, m locales.Messages, b Backend) {
	if !p.editing {
		return
	}
	dui.Dialog(c, "edit", &p.editing, m.ProvidersEditTitle(p.edit.ID), func() {
		if p.conflict {
			dui.Banner(c, m.ConflictReloaded(), dui.Warn)
		}
		dui.Field(c, "name", m.ProvidersName(), &p.editName, p.edit.ID, false)
		last4 := ""
		if len(p.edit.Keys) > 0 {
			last4 = p.edit.Keys[0].Last4
		}
		dui.Field(c, "key", m.ProvidersReplaceKey(last4), &p.editKey, m.ProvidersKeepKey(), true)
		dui.Field(c, "proxy", m.ProvidersProxy(), &p.proxy, "http://127.0.0.1:7890", false)
		if p.act.err != nil && !isConflict(p.act.err) {
			dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
		}
		dui.Row(c, func() {
			dui.Spacer(c)
			if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
				p.editing = false
			}
			if dui.Button(c, "save", m.Save(), dui.Primary, p.act.busy || !online(b)) {
				spec := specOf(p.edit)
				spec.Name, spec.Proxy = p.editName, strings.TrimSpace(p.proxy)
				if p.editKey != "" && len(spec.Keys) > 0 {
					spec.Keys[0].Secret = strings.TrimSpace(p.editKey)
				} else if p.editKey != "" {
					spec.Keys = []api.ProviderKeySpec{{Secret: strings.TrimSpace(p.editKey)}}
				}
				id := p.edit.ID
				p.act.run(b, func(ctx context.Context, cl *client.Client) error {
					_, err := cl.UpdateProvider(ctx, id, spec)
					if isConflict(err) {
						// 已被另一台设备修改：重新读取，让用户再改一次（§6.3）
						if fresh, ferr := cl.Provider(ctx, id); ferr == nil {
							b.Post(func() {
								p.edit, p.editName, p.proxy, p.conflict = fresh, fresh.Name, fresh.Proxy, true
							})
						}
					}
					return err
				}, func() {
					p.editing, p.editKey = false, ""
					p.act.done = m.Saved()
					p.list.invalidate()
				})
			}
		})
	})
	if !p.editing {
		p.editKey = ""
	}
}

// specOf 是 provider 原样写回的请求：key 不带 Secret（保留原值），模型按 Disabled 照旧。
func specOf(pv api.Provider) api.ProviderSpec {
	enabled := pv.Enabled
	spec := api.ProviderSpec{ID: pv.ID, Name: pv.Name, Preset: pv.Preset, Region: pv.Region, Endpoints: pv.Endpoints,
		Models: pv.Models, Routing: pv.Routing, MaxConcurrency: pv.MaxConcurrency, QueueLimit: pv.QueueLimit,
		QueueWait: pv.QueueWait, Headers: pv.Headers, ExtraBody: pv.ExtraBody, Proxy: pv.Proxy, PriceRate: pv.PriceRate,
		Enabled: &enabled, Revision: pv.Revision}
	for _, k := range pv.Keys {
		en := k.Enabled
		spec.Keys = append(spec.Keys, api.ProviderKeySpec{ID: k.ID, Name: k.Name, Enabled: &en})
	}
	return spec
}
