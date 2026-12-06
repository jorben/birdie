package pages

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/locales"
	"github.com/jorben/birdie/internal/desktop/localhost"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// AgentService 是 Agents 页要的操作（*localhost.Service 实现它）。方法在后台 goroutine 上调用，
// Rows、Unconfirmed、Problems 除外：它们返回最近一次 Refresh 或 Reload 的结果。
type AgentService interface {
	Rows() []localhost.Row
	Unconfirmed() []*agentdecl.Agent
	Problems() []agentdecl.LoadError
	Refresh(ctx context.Context, cl *client.Client)
	Reload() error
	Confirm(id string) error
	DryRun(ctx context.Context, cl *client.Client, id string) ([]agentdecl.Change, error)
	SyncAll(ctx context.Context, cl *client.Client) (int, error)
	Connect(ctx context.Context, cl *client.Client, id, model string) (localhost.Result, error)
	ChangeModel(ctx context.Context, cl *client.Client, id, model string) (localhost.Result, error)
	Disconnect(ctx context.Context, cl *client.Client, id string) (localhost.DisconnectResult, error)
	EnvFile(id string) string
}

// agentsPage 是 Agents 页（§6.1、§7）：本机发现的 Agent、版本、接入状态、主模型、漂移、最近一次请求；
// 接入、换模型、修复漂移、断开；声明的来源，非内置的确认和重新确认。
type agentsPage struct {
	stale, refreshing, loaded bool
	models                    loader[[]api.Model]
	act                       action

	// 接入或换模型的对话框
	picking bool
	pickID  string
	change  bool // 换模型（不是接入）
	model   int
	// 结果：要提示的、启动命令
	notice     string
	launch     []string
	launchEnv  string
	copied     bool
	disconnect bool
	discID     string
	discName   string // 确认框里显示的名字（声明的 name，不是 id）
	// 确认非内置声明
	reviewing bool
	reviewID  string
	diff      []agentdecl.Change
	diffErr   error
}

func (p *agentsPage) invalidate() { p.stale = true; p.models.invalidate() }

func (p *agentsPage) refresh(b Backend, svc AgentService) {
	if p.refreshing {
		return
	}
	p.refreshing, p.stale = true, false
	cl := b.Client()
	if !online(b) {
		cl = nil
	}
	b.Go(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		svc.Refresh(ctx, cl)
		b.Post(func() { p.refreshing, p.loaded = false, true })
	})
}

// run 执行一个 Agent 操作，完成后刷新。
func (p *agentsPage) run(b Backend, svc AgentService, fn func(ctx context.Context, cl *client.Client) error) {
	if p.act.busy {
		return
	}
	cl := b.Client()
	if !online(b) {
		cl = nil
	}
	p.act.busy, p.act.err, p.act.done = true, nil, ""
	b.Go(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		err := fn(ctx, cl)
		svc.Refresh(ctx, cl)
		b.Post(func() { p.act.busy, p.act.err = false, err })
	})
}

func (s *Shell) agentsView(c *ui.Context, m locales.Messages) {
	p := &s.agents
	b, svc := s.Backend, s.Agents
	if svc == nil {
		dui.Muted(c, m.PageComingSoon())
		return
	}
	ro := !online(b)
	if !p.loaded || p.stale {
		p.refresh(b, svc)
	}
	p.models.need(b, func(ctx context.Context, cl *client.Client) ([]api.Model, error) { return cl.Models(ctx) })
	rows := svc.Rows()
	dui.Row(c, func() {
		dui.Muted(c, m.AgentsIntro())
		dui.Spacer(c)
		if dui.Button(c, "reload", m.AgentsReload(), dui.Secondary, p.act.busy) {
			p.run(b, svc, func(ctx context.Context, cl *client.Client) error { return svc.Reload() })
		}
	})
	if s.Dev {
		dui.Banner(c, m.AgentsDevWarning(), dui.Warn)
	}
	if p.act.err != nil {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	if p.act.done != "" {
		dui.Banner(c, p.act.done, dui.Good)
	}
	if p.notice != "" {
		dui.Banner(c, p.notice, dui.Accent)
	}
	if p.launch != nil {
		dui.Card(c, "launch", func() {
			dui.Text(c, m.AgentsLaunchHint())
			shell := "posix"
			if runtime.GOOS == "windows" {
				shell = "powershell"
			}
			line := localhost.LaunchLine(p.launch, p.launchEnv, shell)
			dui.Row(c, func() {
				dui.Mono(c, line)
				label := m.Copy()
				if p.copied {
					label = m.Copied()
				}
				if dui.Button(c, "copy-launch", label, dui.Secondary, false) {
					c.WriteClipboard(line)
					p.copied = true
				}
			})
		})
	}
	// 推理地址变了：一次把接入的 Agent 改到新的（§7.3）
	moved := 0
	for _, r := range rows {
		if r.Status.Drift == localhost.DriftMoved {
			moved++
		}
	}
	if moved > 0 {
		dui.Row(c, func() {
			dui.Banner(c, m.AgentsMoved(moved), dui.Warn)
			if dui.Button(c, "sync", m.AgentsUpdateAddress(), dui.Primary, ro || p.act.busy) {
				p.run(b, svc, func(ctx context.Context, cl *client.Client) error {
					_, err := svc.SyncAll(ctx, cl)
					return err
				})
			}
		})
	}
	for _, a := range svc.Unconfirmed() {
		dui.Card(c, "unconfirmed-"+a.ID(), func() {
			dui.Row(c, func() {
				dui.Heading(c, a.Decl.Name)
				dui.Badge(c, m.AgentsFromUserDir(), dui.Warn)
				dui.Spacer(c)
				if dui.Button(c, "review-"+a.ID(), m.AgentsReview(), dui.Primary, false, m.ActionOn(m.AgentsReview(), a.Decl.Name)) {
					p.reviewing, p.reviewID, p.diff, p.diffErr = true, a.ID(), nil, nil
					id := a.ID()
					cl := b.Client()
					if !online(b) {
						cl = nil
					}
					b.Go(func(ctx context.Context) {
						d, err := svc.DryRun(ctx, cl, id)
						b.Post(func() { p.diff, p.diffErr = d, err })
					})
				}
			})
			dui.Muted(c, m.AgentsNeedsConfirm(a.Source))
		})
	}
	for _, pr := range svc.Problems() {
		dui.Banner(c, m.AgentsNotLoaded(pr.Source, pr.Err.Error()), dui.Bad)
	}
	if !p.loaded && len(rows) == 0 {
		dui.Loading(c, m.Loading())
	}
	for _, r := range rows {
		p.agentCard(c, m, b, svc, r, ro, s.Dev)
	}
	p.pickDialog(c, m, b, svc, rows)
	p.reviewDialog(c, m, b, svc)
	if dui.Confirm(c, "disconnect-confirm", &p.disconnect, m.AgentsDisconnectTitle(p.discName), m.AgentsDisconnectMessage(), m.AgentsDisconnect(), m.Cancel()) {
		id, name := p.discID, p.discName
		p.notice, p.launch = "", nil
		p.run(b, svc, func(ctx context.Context, cl *client.Client) error {
			res, err := svc.Disconnect(ctx, cl, id)
			if err == nil {
				b.Post(func() {
					msg := m.AgentsDisconnected(name)
					if !res.Restored {
						msg += " " + m.AgentsRestoredKeysOnly()
					}
					if res.KeyNotRevoked != "" {
						msg += " " + m.AgentsKeyNotRevoked(res.KeyNotRevoked)
					}
					if res.Notice == localhost.NoticeRestart {
						msg += " " + m.AgentsRestart()
					}
					p.act.done = msg
				})
			}
			return err
		})
	}
}

func (p *agentsPage) agentCard(c *ui.Context, m locales.Messages, b Backend, svc AgentService, r localhost.Row, ro, dev bool) {
	a, st := r.Agent, r.Status
	dui.Card(c, "agent-"+a.ID(), func() {
		dui.Row(c, func() {
			dui.Heading(c, a.Decl.Name)
			if a.Builtin {
				dui.Badge(c, m.AgentsBuiltin(), dui.Neutral)
			} else {
				dui.Badge(c, m.AgentsFromUserDir(), dui.Warn)
			}
			switch {
			case st.Connected && st.Drift == localhost.DriftNone:
				dui.Badge(c, m.AgentsConnected(), dui.Good)
			case st.Connected:
				dui.Badge(c, driftLabel(m, st.Drift), dui.Warn)
			case r.Detected.Installed:
				dui.Badge(c, m.AgentsInstalled(), dui.Neutral)
			default:
				dui.Badge(c, m.AgentsNotFound(), dui.Neutral)
			}
			dui.Spacer(c)
			name := a.Decl.Name
			if !st.Connected {
				if dui.Button(c, "connect-"+a.ID(), m.AgentsConnect(), dui.Primary, ro || p.act.busy, m.ActionOn(m.AgentsConnect(), name)) {
					p.picking, p.pickID, p.change, p.model = true, a.ID(), false, 0
				}
				return
			}
			if st.Drift == localhost.DriftReplaced || st.Drift == localhost.DriftUnwired {
				if dui.Button(c, "fix-"+a.ID(), m.AgentsFix(), dui.Primary, ro || p.act.busy, m.ActionOn(m.AgentsFix(), name)) {
					id, model := a.ID(), st.Model
					p.run(b, svc, func(ctx context.Context, cl *client.Client) error {
						_, err := svc.Connect(ctx, cl, id, model)
						return err
					})
				}
			}
			if dui.Button(c, "model-"+a.ID(), m.AgentsChangeModel(), dui.Secondary, ro || p.act.busy, m.ActionOn(m.AgentsChangeModel(), name)) {
				p.picking, p.pickID, p.change, p.model = true, a.ID(), true, 0
			}
			if dui.Button(c, "disconnect-"+a.ID(), m.AgentsDisconnect(), dui.Danger, p.act.busy, m.ActionOn(m.AgentsDisconnect(), name)) {
				p.disconnect, p.discID, p.discName = true, a.ID(), name
			}
		})
		if r.Detected.Version != "" {
			dui.Muted(c, r.Detected.Version)
		}
		if !st.Connected {
			if r.Current != "" {
				dui.Muted(c, m.AgentsPointsAt(r.Current))
			}
			return
		}
		dui.Text(c, m.AgentsModel(st.Model))
		if st.ModelMissing {
			dui.Banner(c, m.AgentsModelMissing(st.Model), dui.Warn)
		}
		if len(st.Keys) > 0 {
			dui.Muted(c, m.AgentsDriftKeys(fmt.Sprint(st.Keys)))
		}
		if st.Err != nil {
			dui.Muted(c, st.Err.Error())
		}
		if st.LastUsedAt.IsZero() {
			dui.Muted(c, m.AgentsNoRequestYet())
		} else {
			dui.Muted(c, m.AgentsLastRequest(st.LastUsedAt.Local().Format(time.DateTime)))
		}
		if st.Launch != nil {
			dui.Muted(c, m.AgentsLaunchRow())
		}
	})
}

func driftLabel(m locales.Messages, d localhost.DriftKind) string {
	switch d {
	case localhost.DriftUnwired:
		return m.AgentsDriftUnwired()
	case localhost.DriftReplaced:
		return m.AgentsDriftReplaced()
	case localhost.DriftUnreachable:
		return m.AgentsDriftUnreachable()
	case localhost.DriftMoved:
		return m.AgentsDriftMoved()
	}
	return m.AgentsDriftUnknown()
}

func (p *agentsPage) pickDialog(c *ui.Context, m locales.Messages, b Backend, svc AgentService, rows []localhost.Row) {
	if !p.picking {
		return
	}
	var row localhost.Row
	for _, r := range rows {
		if r.Agent.ID() == p.pickID {
			row = r
		}
	}
	if row.Agent == nil {
		p.picking = false
		return
	}
	title := m.AgentsConnectTitle(row.Agent.Decl.Name)
	if p.change {
		title = m.AgentsChangeModelTitle(row.Agent.Decl.Name)
	}
	dui.Dialog(c, "pick", &p.picking, title, func() {
		if !p.models.have {
			dui.Loading(c, m.Loading())
			return
		}
		var ids []string
		for _, x := range p.models.data {
			ids = append(ids, x.ID)
		}
		if len(ids) == 0 {
			dui.Muted(c, m.ModelsEmpty())
			return
		}
		p.model = min(p.model, len(ids)-1)
		dui.Choose(c, "model", m.AgentsPickModel(), &p.model, ids)
		if !p.change && row.Current != "" {
			dui.Banner(c, m.AgentsWillRestore(row.Current), dui.Neutral)
		}
		dui.Row(c, func() {
			dui.Spacer(c)
			if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
				p.picking = false
			}
			label := m.AgentsConnect()
			if p.change {
				label = m.Save()
			}
			if dui.Button(c, "go", label, dui.Primary, p.act.busy || !online(b)) {
				id, name, model, change := row.Agent.ID(), row.Agent.Decl.Name, ids[p.model], p.change
				p.picking, p.notice, p.launch, p.copied = false, "", nil, false
				p.run(b, svc, func(ctx context.Context, cl *client.Client) error {
					var res localhost.Result
					var err error
					if change {
						res, err = svc.ChangeModel(ctx, cl, id, model)
					} else {
						res, err = svc.Connect(ctx, cl, id, model)
					}
					if err == nil {
						env := svc.EnvFile(id)
						b.Post(func() {
							p.act.done = m.AgentsConnectedTo(name, model)
							if res.Notice == localhost.NoticeRestart {
								p.notice = m.AgentsRestart()
							}
							p.launch, p.launchEnv = res.Launch, env
						})
					}
					return err
				})
			}
		})
	})
}

func (p *agentsPage) reviewDialog(c *ui.Context, m locales.Messages, b Backend, svc AgentService) {
	if !p.reviewing {
		return
	}
	dui.WideDialog(c, "review", &p.reviewing, m.AgentsReviewTitle(p.reviewID), func() {
		dui.Banner(c, m.AgentsRisk(), dui.Bad)
		switch {
		case p.diffErr != nil:
			dui.Banner(c, p.diffErr.Error(), dui.Bad)
		case p.diff == nil:
			dui.Loading(c, m.Loading())
		default:
			// 每个文件一节：路径，下面是它的每个键现在的值和要写的值
			for start := 0; start < len(p.diff); {
				end := start
				for end < len(p.diff) && p.diff[end].Path == p.diff[start].Path {
					end++
				}
				d := p.diff[start:end]
				dui.Mono(c, d[0].Path)
				dui.Table(c, "diff-"+d[0].Path, []string{m.AgentsDiffKey(), m.AgentsDiffNow(), m.AgentsDiffWrite()}, len(d), func(r, col int) {
					x := d[r]
					switch col {
					case 0:
						dui.Mono(c, x.Key+" ["+x.Kind+"]")
					case 1:
						if x.Absent {
							dui.Muted(c, m.AgentsDiffAbsent())
						} else {
							dui.Mono(c, x.Before)
						}
					case 2:
						dui.Mono(c, x.After)
					}
				})
				start = end
			}
		}
		dui.Row(c, func() {
			dui.Spacer(c)
			if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
				p.reviewing = false
			}
			if dui.Button(c, "confirm", m.AgentsTrust(), dui.Danger, p.diff == nil || p.act.busy) {
				id := p.reviewID
				p.reviewing = false
				p.run(b, svc, func(ctx context.Context, cl *client.Client) error { return svc.Confirm(id) })
			}
		})
	})
}
