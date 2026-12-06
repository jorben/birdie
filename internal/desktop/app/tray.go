package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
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
// 和偏好深色的 Linux 桌面上 MyGo 把它画成白色。图形是小写的 b；正式的图标随 W11 的应用图标一起做。
func trayIcon() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	ink := color.NRGBA{A: 255}
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			// 竖笔
			stem := x >= 8 && x < 12 && y >= 4 && y < 28
			// 碗：圆环，圆心 (17, 20)，内外半径 4.5、8.5，只取竖笔右边
			dx, dy := float64(x)+0.5-17, float64(y)+0.5-20
			d := dx*dx + dy*dy
			bowl := x >= 10 && d >= 4.5*4.5 && d <= 8.5*8.5
			if stem || bowl {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img) // 写进内存不会失败
	return b.Bytes()
}
