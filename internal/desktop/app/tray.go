package app

import (
	"bytes"
	"image/color"
	"image/png"
	"strings"

	"github.com/jorben/birdie/internal/desktop/ui"
)

// parseHasOwner 读 NameHasOwner 的回答：gdbus 输出 "(true,)"，dbus-send 输出 "boolean true"。
func parseHasOwner(out string) bool {
	out = strings.TrimSpace(out)
	return strings.Contains(out, "(true,)") || strings.Contains(out, "boolean true")
}

// closeHides 决定关闭主窗口时是隐藏还是关掉（docs/m2/01-plan.md §4.1、§11 第 9 条）：有托盘时只是隐藏，
// 从托盘、Dock 或再启动一次找回来；没有托盘时关掉，最后一个窗口关掉应用就退出。
// 正在退出时（托盘菜单的“退出”、Cmd+Q、注销）一律关掉，否则退出会被窗口拦下。
func closeHides(hasTray, quitting bool) bool { return hasTray && !quitting }

// trayIcon 是托盘图标：32×32 的模板图（黑色加透明），macOS 按菜单栏着色，Windows 的深色任务栏
// 和偏好深色的 Linux 桌面上 MyGo 把它画成白色。图形和应用图标是同一只鸟（ui.Mark）。
func trayIcon() []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, ui.Mark(32, color.Black)) // 写进内存不会失败
	return b.Bytes()
}
