// Command birdie-build 把社区插件编进 birdied（对应 Caddy 的 xcaddy）。
//
// 在 M1 的 W11 实现，见 docs/architecture.md §2.4、docs/m1/01-plan.md §9.3。
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "birdie-build: 尚未实现（M1 W11）")
	os.Exit(1)
}
