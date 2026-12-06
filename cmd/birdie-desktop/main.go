// Command birdie-desktop 是 birdie 的桌面端（docs/m2/01-plan.md）。启动逻辑在 internal/desktop/app。
//
//	go run ./cmd/birdie-desktop      以 dev 构建的身份运行（birdie Dev，数据和正式版分开，D33）
//	go tool mygo dev                 同上，改了代码自动重启
//	go tool mygo build               正式版的安装包（W11）
//	birdie-desktop --check-agent F   校验一份 Agent 声明，打印路径和试写差异（docs/m2/01-plan.md §7.2）
//	birdie-desktop --uninstall-cleanup  不开界面卸载：还原 Agent、卸载本地 Daemon（保留它的数据）、删除桌面端的数据（§5.6）
package main

import (
	"fmt"
	"os"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/agents"
	"github.com/jorben/birdie/internal/desktop/app"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "--check-agent" {
		if err := agentdecl.CheckFile(agentdecl.SystemEnv(), os.Args[2], agents.Builtin(), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "birdie-desktop --check-agent:", err)
			os.Exit(1)
		}
		return
	}
	if app.IsCleanup(os.Args[1:]) {
		os.Exit(app.UninstallCleanup(os.Stdout, os.Stderr))
	}
	os.Exit(app.Run())
}
