package pages

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// routesPage 是路由页（§6.1）：实时的路由 trace 列表和详情（候选、冷却、谁回答的、耗时）；冷却中的 key
// 及清除；进行中的请求数。打开时拉一次最近的，之后 SSE 的 route 事件直接加在最前面。
type routesPage struct {
	traces loader[[]api.RouteTrace]
	rests  loader[[]api.Rest]
	conc   loader[api.Concurrency]
	act    action

	selected string
	live     []api.RouteTrace // 拉取之后 SSE 推来的，新的在前
}

const maxTraces = 200

func (p *routesPage) invalidate() { p.traces.invalidate(); p.rests.invalidate(); p.conc.invalidate() }

// onRoute 收到一条 route 事件：加在最前面，冷却和并发数跟着刷新。
func (p *routesPage) onRoute(t api.RouteTrace) {
	p.live = append([]api.RouteTrace{t}, p.live...)
	if len(p.live) > maxTraces {
		p.live = p.live[:maxTraces]
	}
	p.rests.invalidate()
	p.conc.invalidate()
}

func (p *routesPage) all() []api.RouteTrace {
	out := slices.Clone(p.live)
	for _, t := range p.traces.data {
		if !slices.ContainsFunc(out, func(x api.RouteTrace) bool { return x.RouteID == t.RouteID }) {
			out = append(out, t)
		}
	}
	if len(out) > maxTraces {
		out = out[:maxTraces]
	}
	return out
}

func (p *routesPage) view(c *ui.Context, m locales.Messages, b Backend) {
	ro := !online(b)
	p.traces.need(b, func(ctx context.Context, cl *client.Client) ([]api.RouteTrace, error) {
		t, err := cl.Routes(ctx, 100)
		if err == nil {
			b.Post(func() { p.live = nil })
		}
		return t, err
	})
	p.rests.need(b, func(ctx context.Context, cl *client.Client) ([]api.Rest, error) { return cl.Rests(ctx) })
	p.conc.need(b, func(ctx context.Context, cl *client.Client) (api.Concurrency, error) { return cl.Concurrency(ctx) })
	if p.conc.have {
		dui.Text(c, m.RoutesConcurrency(p.conc.data.InFlight, p.conc.data.Queued))
	}
	if p.act.err != nil {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	if p.rests.have && len(p.rests.data) > 0 {
		dui.Section(c, m.RoutesRests(), func() {
			for _, r := range p.rests.data {
				dui.Row(c, func() {
					dui.Mono(c, r.Key)
					dui.Muted(c, m.RoutesRestUntil(r.Why, r.Until.Local().Format(time.TimeOnly)))
					dui.Spacer(c)
					if dui.Button(c, "clear-"+r.Key, m.RoutesClearRest(), dui.Secondary, ro, m.ActionOn(m.RoutesClearRest(), r.Key)) {
						key := r.Key
						p.act.run(b, func(ctx context.Context, cl *client.Client) error { return cl.RemoveRest(ctx, key) }, func() { p.rests.invalidate() })
					}
				})
			}
		})
	}
	list := p.all()
	switch {
	case !p.traces.have && p.traces.err != nil:
		dui.Banner(c, errorText(m, c.Locale(), p.traces.err), dui.Bad)
	case !p.traces.have:
		dui.Loading(c, m.Loading())
	case len(list) == 0:
		dui.Muted(c, m.RoutesEmpty())
	default:
		dui.Table(c, "traces", []string{m.RoutesColTime(), m.RoutesColModel(), m.RoutesColServed(), m.RoutesColStatus(), m.RoutesColLatency(), ""}, len(list), func(r, col int) {
			t := list[r]
			switch col {
			case 0:
				dui.Text(c, t.T.Local().Format(time.TimeOnly))
			case 1:
				dui.Mono(c, t.Requested)
			case 2:
				if a := answered(t); a != nil {
					dui.Text(c, attemptTarget(*a))
				} else {
					dui.Muted(c, "—")
				}
			case 3:
				tone := dui.Good
				if t.Status >= 400 {
					tone = dui.Bad
				}
				dui.Badge(c, fmt.Sprint(t.Status), tone)
			case 4:
				dui.Text(c, fmt.Sprintf("%d ms", t.LatencyMs))
			case 5:
				if dui.Button(c, "detail-"+t.RouteID, m.RoutesDetail(), dui.Quiet, false, m.ActionOn(m.RoutesDetail(), t.RouteID)) {
					p.selected = t.RouteID
				}
			}
		})
	}
	if i := slices.IndexFunc(list, func(t api.RouteTrace) bool { return t.RouteID == p.selected }); i >= 0 {
		t := list[i]
		open := true
		dui.Dialog(c, "trace", &open, m.RoutesTraceTitle(t.Requested), func() {
			dui.Muted(c, m.RoutesTraceMeta(t.Protocol, t.Model, t.Routing, t.CallerKeyName))
			for _, n := range t.Notes {
				dui.Banner(c, n, dui.Neutral)
			}
			if t.Error != "" {
				dui.Banner(c, t.Error, dui.Bad)
			}
			dui.Table(c, "attempts", []string{m.RoutesColCandidate(), m.RoutesColStatus(), m.RoutesColLatency(), m.RoutesColWhy()}, len(t.Attempts), func(r, col int) {
				a := t.Attempts[r]
				switch col {
				case 0:
					dui.Mono(c, attemptTarget(a)+" ("+a.KeyName+")")
				case 1:
					if a.Resting {
						dui.Badge(c, m.RoutesResting(), dui.Warn)
					} else {
						dui.Text(c, fmt.Sprint(a.Status))
					}
				case 2:
					dui.Text(c, fmt.Sprintf("%d ms", a.LatencyMs))
				case 3:
					dui.Text(c, strings.TrimSpace(a.Why+" "+a.Error))
				}
			})
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "close", m.Done(), dui.Primary, false) {
					open = false
				}
			})
		})
		if !open {
			p.selected = ""
		}
	}
}

// attemptTarget 是一次尝试的目标：Model 已经是 <provider>/<model>，旧记录没有时退回 provider。
func attemptTarget(a api.RouteAttempt) string {
	if a.Model != "" {
		return a.Model
	}
	return a.Provider
}

// answered 是回答了这个请求的那次尝试（最后一次成功的）。
func answered(t api.RouteTrace) *api.RouteAttempt {
	for i := len(t.Attempts) - 1; i >= 0; i-- {
		if t.Attempts[i].Status > 0 && t.Attempts[i].Status < 400 {
			return &t.Attempts[i]
		}
	}
	return nil
}

// usagePage 是用量页（§6.1）：按天、模型、provider、key 汇总，时区用本机的；明细表滚动加载
// （游标分页）；未计价的记录单独标出。新的用量记录（SSE usage）到来时汇总过期重拉。
type usagePage struct {
	byDay, byModel, byProvider, byKey loader[api.UsageSummary]
	records                           []api.UsageRecord
	cursor                            string
	recordsLoaded, more               bool
	act                               action
	days                              int // 0：7 天；1：30 天
	daysFrom                          int
}

func (p *usagePage) invalidate() {
	p.byDay.invalidate()
	p.byModel.invalidate()
	p.byProvider.invalidate()
	p.byKey.invalidate()
	p.recordsLoaded = false
}

// onUsage 收到一条新的用量记录：加在明细最前面，汇总过期。
func (p *usagePage) onUsage(r api.UsageRecord) {
	p.records = append([]api.UsageRecord{r}, p.records...)
	p.byDay.invalidate()
	p.byModel.invalidate()
	p.byProvider.invalidate()
	p.byKey.invalidate()
}

// LocalTZ 是本机的时区：IANA 名字（Daemon 用它按天汇总，§6.1“时区用本机的”），找不到名字时是现在的
// 偏移（+08:00）。
func LocalTZ() string {
	if tz := os.Getenv("TZ"); tz != "" {
		if _, err := time.LoadLocation(strings.TrimPrefix(tz, ":")); err == nil {
			return strings.TrimPrefix(tz, ":")
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return filepath.ToSlash(target[i+len("zoneinfo/"):])
		}
	}
	if name := time.Local.String(); name != "Local" && name != "" {
		return name
	}
	return time.Now().Format("-07:00")
}

func (p *usagePage) query(by ...string) client.UsageQuery {
	n := 7
	if p.days == 1 {
		n = 30
	}
	from := time.Now().AddDate(0, 0, -(n - 1)).Format(time.DateOnly)
	return client.UsageQuery{From: from, By: by, TZ: LocalTZ()}
}

func (p *usagePage) view(c *ui.Context, m locales.Messages, b Backend) {
	if p.days != p.daysFrom {
		p.daysFrom = p.days
		p.invalidate()
	}
	for _, x := range []struct {
		l  *loader[api.UsageSummary]
		by string
	}{{&p.byDay, "day,provider"}, {&p.byModel, "model"}, {&p.byProvider, "provider"}, {&p.byKey, "key"}} {
		q := p.query(strings.Split(x.by, ",")...)
		x.l.need(b, func(ctx context.Context, cl *client.Client) (api.UsageSummary, error) { return cl.UsageSummary(ctx, q) })
	}
	if !p.recordsLoaded && online(b) && !p.act.busy {
		p.recordsLoaded = true
		p.records, p.cursor = nil, ""
		p.loadMore(b)
	}
	dui.Choice(c, m.UsageRange(), &p.days, m.UsageLast7(), m.UsageLast30())
	if p.byDay.err != nil {
		dui.Banner(c, errorText(m, c.Locale(), p.byDay.err), dui.Warn)
	}
	if !p.byDay.have {
		dui.Loading(c, m.Loading())
		return
	}
	tot := p.byDay.data.Total
	dui.Text(c, m.UsageTotals(tot.Requests, tokens64(tot.In), tokens64(tot.Out), fmt.Sprintf("$%.4f", tot.Cost)))
	if tot.Unpriced > 0 {
		dui.Banner(c, m.UsageUnpriced(tot.Unpriced), dui.Neutral)
	}
	labels, series := dailySeries(p.byDay.data, p.days)
	dui.StackedBar(c, "daily", m.UsageChart(), labels, series, func(v float64) string { return tokens64(int64(v)) })
	p.breakdown(c, m, m.UsageByModel(), &p.byModel, func(r api.UsageRow) string { return r.Model })
	p.breakdown(c, m, m.UsageByProvider(), &p.byProvider, func(r api.UsageRow) string { return r.Provider })
	p.breakdown(c, m, m.UsageByKey(), &p.byKey, func(r api.UsageRow) string { return r.KeyName })
	dui.Section(c, m.UsageRecords(), func() {
		recs := p.records
		dui.Table(c, "records", []string{m.RoutesColTime(), m.RoutesColModel(), m.UsageColTokens(), m.UsageColCost(), m.RoutesColStatus()}, len(recs), func(r, col int) {
			x := recs[r]
			switch col {
			case 0:
				dui.Text(c, x.T.Local().Format(time.DateTime))
			case 1:
				dui.Mono(c, x.Provider+"/"+x.Model)
			case 2:
				dui.Text(c, fmt.Sprintf("%s → %s", tokens64(int64(x.In)), tokens64(int64(x.Out))))
			case 3:
				if x.Cost == nil {
					dui.Badge(c, m.UsageNoPrice(), dui.Neutral)
				} else {
					dui.Text(c, fmt.Sprintf("$%.4f", *x.Cost))
				}
			case 4:
				dui.Text(c, fmt.Sprint(x.Status))
			}
		})
		if p.more {
			if dui.Button(c, "more", m.UsageMore(), dui.Secondary, p.act.busy || !online(b)) {
				p.loadMore(b)
			}
		}
	})
}

// loadMore 拉明细的下一页（游标分页，新的在前）。
func (p *usagePage) loadMore(b Backend) {
	q := client.UsageQuery{Cursor: p.cursor, Limit: 50}
	p.act.run(b, func(ctx context.Context, cl *client.Client) error {
		page, err := cl.UsageRecords(ctx, q)
		if err == nil {
			b.Post(func() {
				for _, r := range page.Records {
					if !slices.ContainsFunc(p.records, func(x api.UsageRecord) bool { return x.RouteID == r.RouteID && x.T.Equal(r.T) }) {
						p.records = append(p.records, r)
					}
				}
				p.cursor, p.more = page.NextCursor, page.NextCursor != ""
			})
		}
		return err
	}, nil)
}

func (p *usagePage) breakdown(c *ui.Context, m locales.Messages, title string, l *loader[api.UsageSummary], name func(api.UsageRow) string) {
	if !l.have || len(l.data.Rows) == 0 {
		return
	}
	rows := slices.Clone(l.data.Rows)
	slices.SortFunc(rows, func(a, b api.UsageRow) int { return int(b.In + b.Out - a.In - a.Out) })
	dui.Section(c, title, func() {
		dui.Table(c, "by-"+title, []string{"", m.UsageColRequests(), m.UsageColTokens(), m.UsageColCost()}, len(rows), func(r, col int) {
			x := rows[r]
			switch col {
			case 0:
				dui.Mono(c, name(x))
			case 1:
				dui.Text(c, fmt.Sprint(x.Requests))
			case 2:
				dui.Text(c, fmt.Sprintf("%s → %s", tokens64(x.In), tokens64(x.Out)))
			case 3:
				dui.Text(c, fmt.Sprintf("$%.4f", x.Cost))
			}
		})
	})
}

// dailySeries 把按天、provider 的汇总变成堆叠图：每天一根柱，每个 provider 一层（token 数）。
func dailySeries(s api.UsageSummary, days int) ([]string, []dui.Series) {
	n := 7
	if days == 1 {
		n = 30
	}
	loc := time.Local
	if l, err := time.LoadLocation(s.TZ); err == nil {
		loc = l
	}
	var labels []string
	index := map[string]int{}
	start := time.Now().In(loc).AddDate(0, 0, -(n - 1))
	for i := 0; i < n; i++ {
		d := start.AddDate(0, 0, i).Format(time.DateOnly)
		index[d] = i
		labels = append(labels, d[5:])
	}
	byProvider := map[string][]float64{}
	var order []string
	for _, r := range s.Rows {
		i, ok := index[r.Day]
		if !ok {
			continue
		}
		if _, ok := byProvider[r.Provider]; !ok {
			byProvider[r.Provider] = make([]float64, n)
			order = append(order, r.Provider)
		}
		byProvider[r.Provider][i] += float64(r.In + r.Out)
	}
	slices.Sort(order)
	var series []dui.Series
	for _, pv := range order {
		series = append(series, dui.Series{ID: pv, Label: pv, Values: byProvider[pv]})
	}
	return labels, series
}

func tokens64(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

// decode 把事件的 data 解码成 T。
func decode[T any](ev api.Event) (T, bool) {
	var v T
	err := json.Unmarshal(ev.Data, &v)
	return v, err == nil
}
