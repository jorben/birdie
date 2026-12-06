// Command birdie-desktop 是 birdie 的桌面端（docs/m2/01-plan.md）。启动逻辑在 internal/desktop/app。
//
//	go run ./cmd/birdie-desktop      以 dev 构建的身份运行（birdie Dev，数据和正式版分开，D33）
//	go tool mygo dev                 同上，改了代码自动重启
//	go tool mygo build               正式版的安装包（W11）
package main

import (
	"os"

	"github.com/jorben/birdie/internal/desktop/app"
)

func main() {
	os.Exit(app.Run())
}
