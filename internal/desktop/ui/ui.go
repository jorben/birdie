// Package ui 是桌面端对组件库 Onevra 的封装（desktop/ui，docs/desktop-ui.md §5）。
//
// 只有这个包可以 import Onevra，页面只调用这一层（internal/deptest 守住这条规则）：
// 组件库的 API 还不稳定，变化时只改这里。布局原语（ui.Column 这类）仍然直接用 MyGo 的 ui 包。
// W0 只有骨架需要的几个；外壳、表格、表单等在 W1 起按需加入（docs/m2/01-plan.md §4.2）。
package ui

import (
	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/shells/plain"
	"github.com/oneo-me/onevra/source/theme"
)

// Context 是 MyGo 的界面上下文，页面拿它构建界面。
type Context = mui.Context

// ApplyTheme 给这一帧装上桌面端的主题。窗口（MainWindow）每帧自动装；
// 不经窗口渲染的地方（测试里的 ui.Tester）要自己调用。
func ApplyTheme(c *Context) { theme.Apply(c) }

// Title 是页面的标题。
func Title(c *Context, text string) {
	components.Text(c, text).FontSize(c.Theme().Rem(1.5)).Bold()
}

// Text 是一段正文。
func Text(c *Context, text string) {
	components.Text(c, text)
}

// MainWindow 打开主窗口，content 构建窗口的内容。要在 mygo.App.WhenReady 里调用。
func MainWindow(title string, content func(*Context)) *mygo.Window {
	s := plain.NewShell(plain.ShellOptions{
		Title: title, Width: 1000, Height: 700, MinWidth: 760, MinHeight: 520,
		Theme:   theme.Onevra,
		Content: content,
	})
	return s.Window()
}
