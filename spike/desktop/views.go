package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/components/chart"
	"github.com/oneo-me/onevra/source/icons/lucide"
)

const (
	pageProviders = iota
	pageUsage
	pageSettings
	pageDiagnostics
)

// state 是界面的全部状态，只在 UI 线程上读写。
type state struct {
	page     int
	selected string
	search   string

	table     components.TableState
	chart     chart.State
	settings  components.SettingsState
	device    string
	adminURL  string
	autostart bool

	// 诊断页：每项检查的结果文字，由 probe 写入
	results map[string]string
	// actions 由 main 注入；测试里为 nil
	actions map[string]func() string
}

func newState() *state {
	return &state{
		chart:    chart.State{Index: -1},
		device:   "我的 MacBook",
		adminURL: "http://127.0.0.1:3526",
		results:  map[string]string{},
	}
}

var pages = []struct {
	title string
	icon  func() *ui.SVG
}{
	{"Providers", lucide.Server},
	{"用量", lucide.ChartLine},
	{"设置", lucide.Settings},
	{"诊断", lucide.Stethoscope},
}

// left 是侧边栏导航；top 是给窗口标题栏留的空间。
func (s *state) left(c *ui.Context, top float32) {
	ui.Column(c).Fill().Padding(top, 0, 0, 0).Children(func() {
		components.Sidebar(c).Children(func() {
			components.SidebarSection(c, "实例：本地", func() {
				for i, p := range pages {
					if components.SidebarItem(c, p.title, p.icon(), s.page == i).Key(p.title).Clicked() {
						s.page = i
					}
				}
			})
		})
	})
}

// content 是右侧的页面；top 同上。
func (s *state) content(c *ui.Context, top float32) {
	t := c.Theme()
	components.ScrollView(c, components.ScrollViewOptions{}).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(top, t.Space(6), t.Space(6), t.Space(6)).Gap(t.Space(4)).Children(func() {
			components.Text(c, pages[s.page].title).FontSize(t.Rem(1.5)).Bold()
			switch s.page {
			case pageProviders:
				s.providersPage(c)
			case pageUsage:
				s.usagePage(c)
			case pageSettings:
				s.settingsPage(c)
			case pageDiagnostics:
				s.diagnosticsPage(c)
			}
		})
	})
}

func (s *state) providersPage(c *ui.Context) {
	components.TextBox(c, &s.search, components.TextBoxOptions{}).
		Label("搜索").Placeholder("按名称或 id 过滤，例如 深度求索").FillWidth()
	columns := []ui.TableColumn{
		{Title: "ID", Width: 120},
		{Title: "名称"},
		{Title: "协议", Width: 160},
		{Title: "Key", Width: 60, Align: ui.End},
		{Title: "模型", Width: 70, Align: ui.End},
		{Title: "状态", Width: 80},
	}
	components.Table(c, &s.table, columns, func() {
		for _, p := range fakeProviders {
			q := strings.ToLower(strings.TrimSpace(s.search))
			if q != "" && !strings.Contains(strings.ToLower(p.ID+" "+p.Name), q) {
				continue
			}
			row := components.TableRow(c, p.ID, p.Name, s.selected == p.ID, func(col int) {
				switch col {
				case 0:
					components.Text(c, p.ID).SingleLine()
				case 1:
					components.Text(c, p.Name).SingleLine()
				case 2:
					components.Text(c, p.Protocols).SingleLine()
				case 3:
					components.Text(c, fmt.Sprint(p.Keys))
				case 4:
					components.Text(c, fmt.Sprint(p.Models))
				case 5:
					components.Badge(c, p.Status)
				}
			})
			if row.Clicked() {
				s.selected = p.ID
			}
		}
	})
}

func (s *state) usagePage(c *ui.Context) {
	labels, series := fakeUsage()
	data := chart.Data{Labels: labels}
	for _, id := range []string{"anthropic", "deepseek", "openai"} {
		data.Series = append(data.Series, chart.Series{ID: id, Label: id, Values: series[id]})
	}
	chart.StackedBar(c, &s.chart, data, chart.Options{
		Label: "最近 14 天的 token（百万）", Description: "按 provider 堆叠",
		FormatValue: func(v float64) string { return fmt.Sprintf("%.1fM", v) },
		PlotHeight:  260,
	})
}

func (s *state) settingsPage(c *ui.Context) {
	categories := []components.SettingsCategory{{
		ID: "instance", Title: "实例", Section: "通用", Icon: lucide.Server(),
		Groups: []components.SettingsGroup{{ID: "main", Items: []components.SettingsItem{
			{ID: "device", Title: "设备名", Description: "用于管理 header 的组名，可以输入中文", Build: func(c *ui.Context) {
				components.TextBox(c, &s.device, components.TextBoxOptions{}).Width(220)
			}},
			{ID: "admin", Title: "管理地址", Build: func(c *ui.Context) {
				components.TextBox(c, &s.adminURL, components.TextBoxOptions{}).Width(220)
			}},
			{ID: "autostart", Title: "登录时启动本地 Daemon", Build: func(c *ui.Context) {
				components.Switch(c, &s.autostart, "登录时启动", components.SwitchOptions{HideLabel: true})
			}},
		}}},
	}}
	ui.Column(c).FillWidth().Height(420).Children(func() {
		components.Settings(c, &s.settings, categories, components.SettingsOptions{})
	})
}

// diagnostics 列出 W14 要验证的桌面集成能力，每项一个按钮。
var diagnostics = []struct{ id, title, hint string }{
	{"keychain", "钥匙串读写", "写入、读回、删除一条测试凭证"},
	{"tray", "托盘图标", "创建托盘图标（菜单栏 / 通知区域）"},
	{"service", "用户级服务", "安装一个一次性的测试服务，确认它运行后卸载"},
}

func (s *state) diagnosticsPage(c *ui.Context) {
	t := c.Theme()
	for _, d := range diagnostics {
		ui.Row(c).Key(d.id).FillWidth().AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				components.Text(c, d.title).Bold()
				components.Text(c, d.hint).FontSize(12).TextColor(t.TextMuted)
				if r := s.results[d.id]; r != "" {
					components.Text(c, r).Wrap().FontSize(12)
				}
			})
			if components.Button(c, "运行", components.ButtonSecondary).Clicked() {
				if f := s.actions[d.id]; f != nil {
					s.results[d.id] = f()
				} else {
					s.results[d.id] = "此环境不可用"
				}
			}
		})
	}
}

// testView 把侧边栏和内容放在一起，给无窗口的测试用。
func (s *state) testView(c *ui.Context) {
	ui.Row(c).Fill().Children(func() {
		ui.Column(c).Width(220).FillHeight().Children(func() { s.left(c, 12) })
		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() { s.content(c, 12) })
	})
}
