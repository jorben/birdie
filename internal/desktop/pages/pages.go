// Package pages 是桌面端的各个页面和首次运行向导（docs/m2/01-plan.md §6）。
//
// 页面只用 internal/desktop/ui 这一层，不直接 import 组件库；文字全部来自 internal/desktop/locales，
// 按这一帧的语言（c.Locale()）取，切换语言时下一帧就是新的语言。页面的状态只在主线程上读写；
// 改变应用的设置（主题、语言）经 Shell 的回调交给调用方，这样测试可以换成假的。
package pages

import (
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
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

	// 回调在用户改了对应的东西之后调用（主线程上），Shell 自己的字段已经更新。可以为 nil。
	OnPage     func(Page)
	OnTheme    func(Theme)
	OnLanguage func(tag string)
}

// Left 是侧边栏。
func (s *Shell) Left(c *ui.Context) {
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

// Content 是右侧的当前页面。
func (s *Shell) Content(c *ui.Context) {
	m := locales.In(c.Locale())
	dui.Page(c, s.Page.title(m), func() {
		switch s.Page {
		case Settings:
			s.settings(c, m)
		default:
			// 其余页面在 W5、W6、W9 实现
			dui.Muted(c, m.PageComingSoon())
		}
	})
}

// Preview 在无窗口的测试里画出整个窗口的内容。
func (s *Shell) Preview(c *ui.Context) {
	dui.ApplyTheme(c)
	dui.Preview(c, s.Left, s.Content)
}

// settings 是设置页。M2 的设置页还有实例设置和本地 Daemon（W5、W4），这里先是桌面端自己的部分。
func (s *Shell) settings(c *ui.Context, m locales.Messages) {
	dui.Section(c, m.SettingsAppearance(), func() {
		theme := int(s.Theme)
		if dui.Choice(c, m.SettingsTheme(), &theme, m.ThemeSystem(), m.ThemeLight(), m.ThemeDark()) {
			s.Theme = Theme(theme)
			if s.OnTheme != nil {
				s.OnTheme(s.Theme)
			}
		}
		// 语言用各自的语言写（“English”“简体中文”），不随界面语言变：看不懂当前语言的人也找得到
		options := []string{m.LanguageSystem()}
		chosen := 0
		for i, tag := range s.Languages {
			options = append(options, i18n.Autonym(tag))
			if tag == s.Language {
				chosen = i + 1
			}
		}
		if dui.Choice(c, m.SettingsLanguage(), &chosen, options...) {
			s.Language = ""
			if chosen > 0 {
				s.Language = s.Languages[chosen-1]
			}
			if s.OnLanguage != nil {
				s.OnLanguage(s.Language)
			}
		}
	})
	dui.Section(c, m.SettingsAbout(), func() {
		dui.Text(c, m.AboutVersion(s.Version))
		if s.Dev {
			dui.Muted(c, m.AboutDevBuild())
		}
	})
}
