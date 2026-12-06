package pages

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// modelsPage 是模型页（§6.1）：当前实例的全部模型，带目录元数据；模型目录的来源和更新。
type modelsPage struct {
	list    loader[[]api.Model]
	catalog loader[api.Catalog]
	act     action
}

func (p *modelsPage) invalidate() { p.list.invalidate(); p.catalog.invalidate() }

func (p *modelsPage) view(c *ui.Context, m locales.Messages, b Backend) {
	ro := !online(b)
	p.list.need(b, func(ctx context.Context, cl *client.Client) ([]api.Model, error) { return cl.Models(ctx) })
	p.catalog.need(b, func(ctx context.Context, cl *client.Client) (api.Catalog, error) { return cl.Catalog(ctx) })
	dui.Row(c, func() {
		if p.catalog.have {
			cat := p.catalog.data
			when := "—"
			if !cat.FetchedAt.IsZero() {
				when = cat.FetchedAt.Local().Format(time.DateTime)
			}
			dui.Muted(c, m.ModelsCatalog(cat.Source, cat.Models, when))
		}
		dui.Spacer(c)
		if dui.Button(c, "refresh-catalog", m.ModelsRefreshCatalog(), dui.Secondary, ro || p.act.busy) {
			p.act.run(b, func(ctx context.Context, cl *client.Client) error {
				_, err := cl.RefreshCatalog(ctx)
				return err
			}, func() { p.invalidate() })
		}
	})
	if p.catalog.have && p.catalog.data.LastError != "" {
		dui.Banner(c, m.ModelsCatalogError(p.catalog.data.LastError), dui.Warn)
	}
	if p.act.err != nil {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	switch {
	case !p.list.have && p.list.err != nil:
		dui.Banner(c, errorText(m, c.Locale(), p.list.err), dui.Bad)
	case !p.list.have:
		dui.Loading(c, m.Loading())
	case len(p.list.data) == 0:
		dui.Muted(c, m.ModelsEmpty())
	default:
		list := p.list.data
		dui.Table(c, "models", []string{m.ModelsColID(), m.ModelsColKind(), m.ModelsColContext(), m.ModelsColPrice(), m.ModelsColEfforts()}, len(list), func(r, col int) {
			x := list[r]
			switch col {
			case 0:
				dui.Mono(c, x.ID)
			case 1:
				dui.Text(c, x.Kind)
			case 2:
				dui.Text(c, tokens(x.Context))
			case 3:
				if x.Price != nil {
					dui.Text(c, fmt.Sprintf("$%g / $%g", x.Price.Input, x.Price.Output))
				} else {
					dui.Muted(c, "—")
				}
			case 4:
				dui.Text(c, strings.Join(x.Efforts, " "))
			}
		})
	}
}

// tokens 把 token 数写成 128K、1M。
func tokens(n int) string {
	switch {
	case n <= 0:
		return "—"
	case n >= 1_000_000 && n%1_000_000 == 0:
		return fmt.Sprintf("%dM", n/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%dK", n/1000)
	}
	return fmt.Sprint(n)
}

// keysPage 是 API Key 页（§6.1）：列表（设备/名字、限定的模型、签发设备已移除、最近一次使用）；
// 手动签发（明文只显示一次）；吊销。
type keysPage struct {
	list loader[[]api.Key]
	act  action

	issuing   bool
	name      string
	secret    string // 刚签发的明文：只在这里，关掉对话框就清掉
	copied    bool
	revoking  bool
	revokeKey api.Key
}

func (p *keysPage) invalidate() { p.list.invalidate() }

func (p *keysPage) view(c *ui.Context, m locales.Messages, b Backend) {
	ro := !online(b)
	p.list.need(b, func(ctx context.Context, cl *client.Client) ([]api.Key, error) { return cl.Keys(ctx) })
	dui.Row(c, func() {
		dui.Muted(c, m.KeysIntro())
		dui.Spacer(c)
		if dui.Button(c, "issue", m.KeysIssue(), dui.Primary, ro) {
			p.issuing, p.name, p.secret, p.copied, p.act = true, "", "", false, action{}
		}
	})
	if p.act.err != nil && !p.issuing {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	switch {
	case !p.list.have && p.list.err != nil:
		dui.Banner(c, errorText(m, c.Locale(), p.list.err), dui.Bad)
	case !p.list.have:
		dui.Loading(c, m.Loading())
	case len(p.list.data) == 0:
		dui.Muted(c, m.KeysEmpty())
	default:
		list := p.list.data
		dui.Table(c, "keys", []string{m.KeysColName(), m.KeysColPrefix(), m.KeysColModels(), m.KeysColLastUsed(), ""}, len(list), func(r, col int) {
			k := list[r]
			switch col {
			case 0:
				owner := k.OwnerName
				if k.OwnerRemoved {
					owner = m.KeysOwnerRemoved()
				}
				dui.Text(c, owner+"/"+k.Name)
			case 1:
				dui.Mono(c, k.Prefix+"…")
			case 2:
				if len(k.Models) == 0 {
					dui.Muted(c, m.KeysAllModels())
				} else {
					dui.Text(c, strings.Join(k.Models, ", "))
				}
			case 3:
				dui.Text(c, lastUsed(m, k.LastUsedAt))
			case 4:
				if dui.Button(c, "revoke-"+k.ID, m.KeysRevoke(), dui.Danger, ro, m.ActionOn(m.KeysRevoke(), k.OwnerName+"/"+k.Name)) {
					p.revoking, p.revokeKey = true, k
				}
			}
		})
	}
	if p.issuing {
		dui.Dialog(c, "issue-dialog", &p.issuing, m.KeysIssue(), func() {
			if p.secret != "" {
				dui.Secret(c, "secret", p.secret, m.Copy(), m.Copied(), m.SecretOnce(), &p.copied)
				dui.Row(c, func() {
					dui.Spacer(c)
					if dui.Button(c, "done", m.Done(), dui.Primary, false) {
						p.issuing = false
					}
				})
				return
			}
			dui.Field(c, "name", m.KeysName(), &p.name, "my-script", false)
			if p.act.err != nil {
				dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
			}
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
					p.issuing = false
				}
				if dui.Button(c, "create", m.Create(), dui.Primary, strings.TrimSpace(p.name) == "" || p.act.busy || ro) {
					name := strings.TrimSpace(p.name)
					p.act.run(b, func(ctx context.Context, cl *client.Client) error {
						k, err := cl.IssueKey(ctx, api.KeyCreate{Name: name})
						if err == nil {
							b.Post(func() { p.secret = k.Secret })
						}
						return err
					}, func() { p.list.invalidate() })
				}
			})
		})
		if !p.issuing {
			p.secret = "" // 明文不会再出现
		}
	}
	if dui.Confirm(c, "revoke-confirm", &p.revoking, m.KeysRevokeTitle(p.revokeKey.Name), m.KeysRevokeMessage(), m.KeysRevoke(), m.Cancel()) {
		id := p.revokeKey.ID
		p.act.run(b, func(ctx context.Context, cl *client.Client) error {
			_, err := cl.RevokeKey(ctx, id)
			return err
		}, func() { p.list.invalidate() })
	}
}

func lastUsed(m locales.Messages, t time.Time) string {
	if t.IsZero() {
		return m.KeysNeverUsed()
	}
	return t.Local().Format(time.DateTime)
}

// devicesPage 是设备页（§6.1）：各组管理 header；为新设备生成一组（明文只显示一次）；轮换；移除时
// 默认一起吊销这台设备签发的 key（architecture.md §4.3）；不能移除或轮换当前设备自己的那一组
// （本地实例的那一组由桌面端经控制 socket 维护）。
type devicesPage struct {
	list loader[[]api.AdminHeader]
	info loader[api.Info]
	act  action

	adding   bool
	name     string
	secret   string
	header   string
	copied   bool
	rotating bool
	removing bool
	target   api.AdminHeader
	revoke   bool
}

func (p *devicesPage) invalidate() { p.list.invalidate() }

func (p *devicesPage) view(c *ui.Context, m locales.Messages, b Backend) {
	ro := !online(b)
	p.list.need(b, func(ctx context.Context, cl *client.Client) ([]api.AdminHeader, error) { return cl.AdminHeaders(ctx) })
	p.info.need(b, func(ctx context.Context, cl *client.Client) (api.Info, error) { return cl.Info(ctx) })
	self := ""
	if p.info.have {
		self = p.info.data.AdminGroup.ID
	}
	dui.Row(c, func() {
		dui.Muted(c, m.DevicesIntro())
		dui.Spacer(c)
		if dui.Button(c, "add", m.DevicesAdd(), dui.Primary, ro) {
			p.adding, p.name, p.secret, p.copied, p.act = true, "", "", false, action{}
		}
	})
	if p.act.err != nil && !p.adding {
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
	default:
		list := p.list.data
		dui.Table(c, "devices", []string{m.DevicesColName(), m.DevicesColHeader(), m.DevicesColCreated(), ""}, len(list), func(r, col int) {
			h := list[r]
			switch col {
			case 0:
				dui.Row(c, func() {
					dui.Text(c, h.Name)
					if h.ID == self {
						dui.Badge(c, m.DevicesThisDevice(), dui.Accent)
					}
					if h.Env {
						dui.Badge(c, m.DevicesFromFlag(), dui.Neutral)
					}
				})
			case 1:
				dui.Mono(c, h.Header)
			case 2:
				if h.CreatedAt.IsZero() {
					dui.Muted(c, "—")
				} else {
					dui.Text(c, h.CreatedAt.Local().Format(time.DateTime))
				}
			case 3:
				mine := h.ID == self || h.Env
				dui.Row(c, func() {
					if dui.Button(c, "rotate-"+h.ID, m.DevicesRotate(), dui.Secondary, ro || mine, m.ActionOn(m.DevicesRotate(), h.Name)) {
						p.rotating, p.target = true, h
					}
					if dui.Button(c, "remove-"+h.ID, m.DevicesRemove(), dui.Danger, ro || mine, m.ActionOn(m.DevicesRemove(), h.Name)) {
						p.removing, p.target, p.revoke = true, h, true
					}
				})
			}
		})
	}
	if p.adding {
		dui.Dialog(c, "add-dialog", &p.adding, m.DevicesAdd(), func() {
			if p.secret != "" {
				dui.Muted(c, m.DevicesUseHeader(p.header))
				dui.Secret(c, "secret", p.header+": "+p.secret, m.Copy(), m.Copied(), m.SecretOnce(), &p.copied)
				dui.Row(c, func() {
					dui.Spacer(c)
					if dui.Button(c, "done", m.Done(), dui.Primary, false) {
						p.adding = false
					}
				})
				return
			}
			dui.Field(c, "name", m.DevicesName(), &p.name, "phone", false)
			if p.act.err != nil {
				dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
			}
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
					p.adding = false
				}
				if dui.Button(c, "create", m.Create(), dui.Primary, strings.TrimSpace(p.name) == "" || p.act.busy || ro) {
					name := strings.TrimSpace(p.name)
					p.act.run(b, func(ctx context.Context, cl *client.Client) error {
						s, err := cl.AddAdminHeader(ctx, api.AdminHeaderCreate{Name: name})
						if err == nil {
							b.Post(func() { p.secret, p.header = s.Value, s.Header })
						}
						return err
					}, func() { p.list.invalidate() })
				}
			})
		})
		if !p.adding {
			p.secret = ""
		}
	}
	if dui.Confirm(c, "rotate-confirm", &p.rotating, m.DevicesRotateTitle(p.target.Name), m.DevicesRotateMessage(), m.DevicesRotate(), m.Cancel()) {
		name := p.target.Name
		p.act.run(b, func(ctx context.Context, cl *client.Client) error {
			s, err := cl.RotateAdminHeader(ctx, name)
			if err == nil {
				b.Post(func() { p.adding, p.secret, p.header, p.copied = true, s.Value, s.Header, false })
			}
			return err
		}, func() { p.list.invalidate() })
	}
	if p.removing {
		dui.Dialog(c, "remove-dialog", &p.removing, m.DevicesRemoveTitle(p.target.Name), func() {
			dui.Muted(c, m.DevicesRemoveMessage())
			dui.Check(c, "revoke", m.DevicesRevokeKeys(), &p.revoke)
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
					p.removing = false
				}
				if dui.Button(c, "remove", m.DevicesRemove(), dui.Danger, p.act.busy || ro) {
					name, revoke := p.target.Name, p.revoke
					p.act.run(b, func(ctx context.Context, cl *client.Client) error {
						r, err := cl.RemoveAdminHeader(ctx, name, revoke)
						if err == nil {
							b.Post(func() { p.act.done = m.DevicesRemoved(name, len(r.RevokedKeys)) })
						}
						return err
					}, func() { p.removing = false; p.list.invalidate() })
				}
			})
		})
	}
}
