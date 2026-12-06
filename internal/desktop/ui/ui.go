// Package ui 是桌面端对组件库 Onevra 的封装（desktop/ui，docs/m2/01-plan.md §4.2、docs/desktop-ui.md §5）。
//
// 只有这个包可以 import Onevra，页面只调用这一层（internal/deptest 守住这条规则）：组件库的 API
// 还不稳定，变化时只改这里。布局原语（ui.Column 这类）仍然直接用 MyGo 的 ui 包。
//
// 这里的组件只暴露 birdie 用到的参数，文字一律由调用方传入（来自 internal/desktop/locales）。
// 已知的坑在这一层规避：可点击的元素的 Key 设在外层容器上（W14 发现第 4 条），
// 不在 Onevra 的控件上直接调用 Key。
package ui

import (
	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/icons/lucide"
	"github.com/oneo-me/onevra/source/shells/sidebar"
	"github.com/oneo-me/onevra/source/theme"
)

// Context 是 MyGo 的界面上下文，页面拿它构建界面。
type Context = mui.Context

// Icon 是一个图标。页面用下面这些具名的，不直接拿图标库。
type Icon func() *mui.SVG

// 侧边栏各页的图标。
var (
	IconAgents    Icon = lucide.Bot
	IconProviders Icon = lucide.Server
	IconModels    Icon = lucide.Boxes
	IconGroups    Icon = lucide.Network
	IconRoutes    Icon = lucide.Route
	IconUsage     Icon = lucide.ChartLine
	IconKeys      Icon = lucide.KeyRound
	IconDevices   Icon = lucide.MonitorSmartphone
	IconSettings  Icon = lucide.Settings
)

// ApplyTheme 给这一帧装上桌面端的主题（浅色、深色由 mygo.Theme.SetSource 决定）。窗口（Shell）
// 每帧自动装；不经窗口渲染的地方（测试里的 ui.Tester）要自己调用。
func ApplyTheme(c *Context) { theme.Apply(c) }

// HeaderHeight 是窗口顶部浮动标题栏的高度：页面内容从这下面开始，背景可以延伸上去。
func HeaderHeight(c *Context) float32 { return sidebar.HeaderHeight(c) }

// Title 是页面的标题。
func Title(c *Context, text string) {
	components.Text(c, text).FontSize(c.Theme().Rem(1.5)).Bold()
}

// Heading 是页面里一节的标题。
func Heading(c *Context, text string) {
	components.Text(c, text).FontSize(c.Theme().Rem(1.0625)).Bold()
}

// Text 是一段正文。
func Text(c *Context, text string) {
	components.Text(c, text)
}

// Muted 是次要的说明文字。
func Muted(c *Context, text string) {
	components.Text(c, text).TextColor(c.Theme().TextMuted)
}

// Page 是一个页面的骨架：可以滚动，顶部给标题栏留出空间，先是标题，再是 body。
func Page(c *Context, title string, body func()) {
	t := c.Theme()
	components.ScrollView(c, components.ScrollViewOptions{}).Fill().Children(func() {
		mui.Column(c).FillWidth().Padding(HeaderHeight(c), t.Space(6), t.Space(6), t.Space(6)).Gap(t.Space(4)).Children(func() {
			Title(c, title)
			body()
		})
	})
}

// Section 是页面里的一节：标题，下面是 body。
func Section(c *Context, title string, body func()) {
	t := c.Theme()
	mui.Column(c).FillWidth().Gap(t.Space(3)).Children(func() {
		Heading(c, title)
		body()
	})
}

// Nav 是侧边栏的导航：顶部给标题栏留出空间，section 是这一组的标题，items 里调用 NavItem。
func Nav(c *Context, section string, items func()) {
	mui.Column(c).Fill().Padding(HeaderHeight(c), 0, 0, 0).Children(func() {
		components.Sidebar(c).Children(func() {
			components.SidebarSection(c, section, items)
		})
	})
}

// NavItem 是侧边栏的一项，返回这一帧是否被点击。key 在同一个 Nav 里唯一，和显示的文字无关，
// 这样切换语言时元素的状态不丢。
func NavItem(c *Context, key, label string, icon Icon, selected bool) bool {
	clicked := false
	mui.Box(c).Key(key).FillWidth().Children(func() {
		clicked = components.SidebarItem(c, label, icon(), selected).Clicked()
	})
	return clicked
}

// Choice 是一组互斥的选项（分段控件），selected 是选中的下标，返回这一帧是否换了选项。
// label 显示在左侧，也是辅助技术读出的名字。
func Choice(c *Context, label string, selected *int, options ...string) bool {
	t := c.Theme()
	changed := false
	mui.Row(c).FillWidth().AlignItems(mui.Center).Gap(t.Space(4)).Children(func() {
		components.Text(c, label).Width(t.Rem(7)).Shrink(0)
		changed = mui.Segmented(c, selected, options...).Label(label).Changed()
	})
	return changed
}

// ShellOptions 描述主窗口。
type ShellOptions struct {
	Title string
	// StateKey 不为空时，MyGo 记住窗口的位置和大小，下次打开时恢复。
	StateKey string
	// Hidden 创建窗口但不显示（开机启动时用）。
	Hidden bool
	// Left 是侧边栏，Content 是右侧的页面。都要自己给顶部的标题栏留出 HeaderHeight。
	Left, Content func(*Context)
}

// Shell 是带侧边栏的主窗口。
type Shell struct{ s *sidebar.Shell }

// NewShell 打开主窗口。要在 mygo.App.WhenReady 之后、在主线程上调用。
func NewShell(o ShellOptions) *Shell {
	return &Shell{s: sidebar.NewShell(sidebar.ShellOptions{
		Title: o.Title, StateKey: o.StateKey, Hidden: o.Hidden,
		Width: 1000, Height: 700, MinWidth: 760, MinHeight: 520,
		Theme: theme.Onevra,
		Left:  o.Left, Content: o.Content,
	})}
}

// Window 是窗口本身：显示、隐藏、事件。
func (s *Shell) Window() *mygo.Window { return s.s.Window() }

// Preview 在无窗口的测试里画出和 Shell 一样的左右布局（Shell 要真实的窗口，ui.Tester 里建不了）。
// 调用前先 ApplyTheme。
func Preview(c *Context, left, content func(*Context)) {
	t := c.Theme()
	mui.Row(c).Fill().Background(t.Background).Children(func() {
		mui.Column(c).Width(220).Shrink(0).FillHeight().Background(t.Surface).Children(func() { left(c) })
		mui.Box(c).Width(1).FillHeight().Background(t.Border)
		mui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() { content(c) })
	})
}
