// Command birdied 是纯净版的 birdie Daemon：不含任何插件。
//
// 带插件的版本由 birdie-build 生成另一个 main 包，同样只调用 birdied.Main()
// （docs/architecture.md §2.4）。
package main

import "github.com/jorben/birdie/pkg/birdied"

func main() { birdied.Main() }
