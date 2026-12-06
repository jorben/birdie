// Package pages 是桌面端的各个页面和首次运行向导（docs/m2/01-plan.md §6）。
// 页面只用 internal/desktop/ui 这一层，不直接 import 组件库。
package pages

import (
	"github.com/egoist/mygo/ui"

	dui "github.com/jorben/birdie/internal/desktop/ui"
)

// Home 是骨架阶段（W0）唯一的页面，只显示应用名，用来让窗口、测试和 CI 先跑起来。
// 页面的文字从 W1 起全部来自 internal/desktop/locales；应用名是专有名词，不翻译。
func Home(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Fill().Padding(t.Space(6)).Gap(t.Space(4)).Children(func() {
		dui.Title(c, "birdie")
	})
}
