// Package pages 是桌面端的各个页面和首次运行向导（docs/m2/01-plan.md §6）。
//
// 页面只用 internal/desktop/ui 这一层，不直接 import 组件库；文字全部来自 internal/desktop/locales，
// 按这一帧的语言（c.Locale()）取，切换语言时下一帧就是新的语言。页面的状态只在主线程上读写；
// 改变应用的设置（主题、语言）经 Shell 的回调交给调用方，这样测试可以换成假的。
package pages

import (
	"encoding/json"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
)

// Page 是侧边栏里的一页。
type Page int

// 页面的顺序就是侧边栏里的顺序（§6.1）。
const (
	Agents Page = iota
	Providers
	Models
	Groups
	Routes
	Usage
	Keys
	Devices
	Settings
	pageCount
)

var pageIDs = [pageCount]string{"agents", "providers", "models", "groups", "routes", "usage", "keys", "devices", "settings"}

// ID 是页面的稳定名字，存在 prefs.json 里（上次打开的页面），也用作元素的 key。
func (p Page) ID() string {
	if p < 0 || p >= pageCount {
		return ""
	}
	return pageIDs[p]
}

// PageByID 是 ID 的反函数；不认识的名字返回 false。
func PageByID(id string) (Page, bool) {
	for i, s := range pageIDs {
		if s == id {
			return Page(i), true
		}
	}
	return 0, false
}

func (p Page) title(m locales.Messages) string {
	switch p {
	case Agents:
		return m.NavAgents()
	case Providers:
		return m.NavProviders()
	case Models:
		return m.NavModels()
	case Groups:
		return m.NavGroups()
	case Routes:
		return m.NavRoutes()
	case Usage:
		return m.NavUsage()
	case Keys:
		return m.NavKeys()
	case Devices:
		return m.NavDevices()
	default:
		return m.NavSettings()
	}
}

func (p Page) icon() dui.Icon {
	return [pageCount]dui.Icon{
		dui.IconAgents, dui.IconProviders, dui.IconModels, dui.IconGroups, dui.IconRoutes,
		dui.IconUsage, dui.IconKeys, dui.IconDevices, dui.IconSettings,
	}[p]
}

// Theme 是界面的明暗。
type Theme int

// 和设置页里分段控件的顺序一致。
const (
	ThemeSystem Theme = iota
	ThemeLight
	ThemeDark
)

// Shell 是主窗口里的内容：侧边栏和当前页面。只在主线程上使用。
type Shell struct {
	Page Page
	// Theme 是当前的明暗设置；Language 是选定的语言，"" 表示跟随系统；Languages 是可选的语言
	// （mygo.App.Languages()，按 BCP 47 标签）。
	Theme     Theme
	Language  string
	Languages []string
	// Version 是桌面端的版本；Dev 表示这是 dev 构建（D33）。
	Version string
	Dev     bool

	// OpenAtLogin、Prereleases 是设置页里桌面端的开关（开机启动桌面端，默认关；接收预发布版本，§8）
	OpenAtLogin, Prereleases bool

	// Backend 是访问实例的入口；nil 时（只看外壳的测试）页面只显示占位
	Backend Backend
	// Local 是本地 Daemon 的操作；nil 时设置页不显示那一节
	Local LocalDaemon
	// Agents 是本机 Agent 的操作；nil 时 Agents 页只显示占位
	Agents AgentService
	// Installer 是向导里安装本地 Daemon 的操作；ShowWizard 时窗口显示首次运行向导（§6.2）
	Installer    Installer
	ShowWizard   bool
	OnWizardDone func()

	// 回调在用户改了对应的东西之后调用（主线程上），Shell 自己的字段已经更新。可以为 nil。
	OnPage        func(Page)
	OnTheme       func(Theme)
	OnLanguage    func(tag string)
	OnOpenAtLogin func(bool)
	OnPrereleases func(bool)
	// OnCheckUpdates：设置页“关于”里的“检查更新…”（打开更新窗口，§8）。nil 时没有这个按钮
	OnCheckUpdates func()

	wizard        wizard
	agents        agentsPage
	providers     providersPage
	models        modelsPage
	keys          keysPage
	devices       devicesPage
	groups        groupsPage
	routes        routesPage
	usage         usagePage
	settingsState settingsPage
}

// OnEvent 处理实例推来的事件（主线程上）：config.changed 让对应页面的数据过期，resync 让全部过期
// （§4.1）。
func (s *Shell) OnEvent(ev api.Event) {
	switch ev.Type {
	case api.EventRoute:
		if t, ok := decode[api.RouteTrace](ev); ok {
			s.routes.onRoute(t)
		}
		s.agents.stale = true // 最近一次请求的时间可能变了
	case api.EventUsage:
		if r, ok := decode[api.UsageRecord](ev); ok {
			s.usage.onUsage(r)
		}
	case api.EventResync:
		s.agents.invalidate()
		s.groups.invalidate()
		s.routes.invalidate()
		s.usage.invalidate()
		s.providers.invalidate()
		s.models.invalidate()
		s.keys.invalidate()
		s.devices.invalidate()
		s.settingsState.invalidate()
	case api.EventConfigChanged:
		var cc api.ConfigChanged
		_ = json.Unmarshal(ev.Data, &cc)
		switch cc.Resource {
		case "providers":
			s.providers.invalidate()
			s.models.invalidate()
			s.groups.invalidate()
			s.agents.invalidate()
		case "keys":
			s.keys.invalidate()
			s.agents.invalidate()
		case "admin-headers":
			s.devices.invalidate()
			s.keys.invalidate()
		case "settings":
			s.settingsState.invalidate()
		case "groups", "catalog":
			s.models.invalidate()
			s.groups.invalidate()
		default:
			s.OnEvent(api.Event{Type: api.EventResync})
		}
	}
}

// Left 是侧边栏。向导期间是空的。
func (s *Shell) Left(c *ui.Context) {
	if s.ShowWizard && s.Installer != nil {
		return
	}
	m := locales.In(c.Locale())
	dui.Nav(c, m.NavSectionLocal(), func() {
		for p := Page(0); p < pageCount; p++ {
			if dui.NavItem(c, p.ID(), p.title(m), p.icon(), s.Page == p) && s.Page != p {
				s.Page = p
				if s.OnPage != nil {
					s.OnPage(p)
				}
			}
		}
	})
}

// Content 是右侧的当前页面；向导期间是向导。
func (s *Shell) Content(c *ui.Context) {
	if s.ShowWizard && s.Installer != nil {
		s.Wizard(c)
		return
	}
	m := locales.In(c.Locale())
	dui.Page(c, s.Page.title(m), func() {
		s.statusBanner(c, m)
		b := s.Backend
		switch {
		case s.Page == Settings:
			s.settings(c, m)
		case s.Page == Agents:
			s.agentsView(c, m)
		case b == nil:
			dui.Muted(c, m.PageComingSoon())
		case s.Page == Providers:
			s.providers.view(c, m, b)
		case s.Page == Models:
			s.models.view(c, m, b)
		case s.Page == Keys:
			s.keys.view(c, m, b)
		case s.Page == Devices:
			s.devices.view(c, m, b)
		case s.Page == Groups:
			s.groups.view(c, m, b)
		case s.Page == Routes:
			s.routes.view(c, m, b)
		case s.Page == Usage:
			s.usage.view(c, m, b)
		default:
			dui.Muted(c, m.PageComingSoon())
		}
	})
}

// statusBanner 是实例不在线时页面顶部的横幅（§6.3）：离线、未授权、需要升级。
func (s *Shell) statusBanner(c *ui.Context, m locales.Messages) {
	if s.Backend == nil {
		return
	}
	st := s.Backend.State()
	switch st.Status {
	case instances.StatusOnline:
	case instances.StatusConnecting:
		dui.Banner(c, m.StatusConnecting(), dui.Neutral)
	case instances.StatusUnauthorized:
		dui.Banner(c, m.StatusUnauthorized(), dui.Bad)
	case instances.StatusIncompatible:
		have := ""
		if st.Info != nil {
			have = st.Info.APIVersion
		}
		dui.Banner(c, m.StatusIncompatible(have, api.Version), dui.Bad)
	default:
		dui.Banner(c, m.StatusOffline(), dui.Warn)
	}
}

// Preview 在无窗口的测试里画出整个窗口的内容。
func (s *Shell) Preview(c *ui.Context) {
	dui.ApplyTheme(c)
	dui.Preview(c, s.Left, s.Content)
}
