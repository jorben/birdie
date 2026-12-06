// Command birdie-desktop 是 birdie 的桌面端（docs/m2/01-plan.md）。
//
// 骨架阶段（W0）只打开一个窗口显示首页；应用名、正式版和 dev 构建的区分、托盘等在 W1 加入
// （internal/desktop/app）。
package main

import (
	"log"

	"github.com/egoist/mygo"

	"github.com/jorben/birdie/internal/desktop/pages"
	dui "github.com/jorben/birdie/internal/desktop/ui"
)

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.WhenReady(func() {
		dui.MainWindow("birdie", pages.Home)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
