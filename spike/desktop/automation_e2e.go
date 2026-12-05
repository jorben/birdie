//go:build e2e

package main

// 只在 e2e 构建里链接 automation 插件：配合 MYGO_AUTOMATION 环境变量，
// 用 mygo-automation 驱动真实窗口、截图（见 README.md）。
import _ "github.com/egoist/mygo/plugins/automation"
