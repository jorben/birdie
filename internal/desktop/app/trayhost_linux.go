package app

import (
	"context"
	"os/exec"
	"time"
)

// statusNotifierWatcher 是托盘宿主在 D-Bus 上的名字：KDE、各种面板、装了 AppIndicator 扩展的
// GNOME 有它。没有它时，MyGo 的 NewTray 照样成功（libayatana-appindicator 退回到 GtkStatusIcon），
// 但 GNOME 上用户看不见图标（docs/m2/01-plan.md §4.1）。
const statusNotifierWatcher = "org.kde.StatusNotifierWatcher"

// trayHostAvailable 问会话总线有没有托盘宿主。MyGo 自己的检测不公开，桌面端不想为此引入 D-Bus 库，
// 所以调用 gdbus（GLib 自带，GTK 桌面都有）或 dbus-send。两个都没有、或者问不出结果时，
// 按没有托盘处理：关闭窗口就退出，窗口不会藏到一个看不见的图标后面。
func trayHostAvailable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "gdbus", "call", "--session",
		"--dest", "org.freedesktop.DBus", "--object-path", "/org/freedesktop/DBus",
		"--method", "org.freedesktop.DBus.NameHasOwner", statusNotifierWatcher).Output(); err == nil {
		return parseHasOwner(string(out))
	}
	if out, err := exec.CommandContext(ctx, "dbus-send", "--session", "--print-reply",
		"--dest=org.freedesktop.DBus", "/org/freedesktop/DBus",
		"org.freedesktop.DBus.NameHasOwner", "string:"+statusNotifierWatcher).Output(); err == nil {
		return parseHasOwner(string(out))
	}
	return false
}
