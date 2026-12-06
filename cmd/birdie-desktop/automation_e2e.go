//go:build e2e

package main

// 只在 e2e 构建里链接 automation 插件：配合 MYGO_AUTOMATION 环境变量，用 mygo-automation 驱动
// 真实窗口、读元素树、截图（docs/m2/01-plan.md §9 的“真实窗口”一行，docs/subsystems/desktop-shell.md）。
import _ "github.com/egoist/mygo/plugins/automation"
