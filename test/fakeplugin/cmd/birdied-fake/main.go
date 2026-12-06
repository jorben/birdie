// birdied-fake 是测试专用的 main（docs/m1/01-plan.md §9.4）：和 birdie-build 生成的 main.go 一样，
// 只引入插件再调用 birdied.Main()。test/e2e 编译它来验证插件宿主。
package main

import (
	"github.com/jorben/birdie/pkg/birdied"

	_ "github.com/jorben/birdie/test/fakeplugin"
)

func main() { birdied.Main() }
