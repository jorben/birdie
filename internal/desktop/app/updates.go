package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/plugins/updater/native"
)

// 自动更新（docs/m2/01-plan.md §8）：MyGo 的更新窗口，用原生界面画（native.Plugin），Linux 上不需要
// WebKitGTK。启动 10 秒后在后台检查一次，之后每天一次；托盘菜单里有“检查更新…”。dev 构建和包管理器
// 装的应用不能自己更新，插件不在后台检查，手动检查时窗口说明原因。
//
// 更新只换桌面端（连同资源目录里的 birdied）；本地 Daemon 由桌面端发现安装包里的 birdied 变了之后
// 提示升级（§5.5）。

// updaterUsed：插件已经启用。updater.MenuItem 在插件没启用时 panic，测试里不启用。
var updaterUsed bool

// useUpdater 启用更新插件并按设置决定是否接收预发布版本。必须在 App.Run 之前调用。
func useUpdater(prereleases bool) {
	mygo.Use(native.Plugin)
	updaterUsed = true
	applyPrereleases(prereleases)
}

// applyPrereleases 打开或关掉接收预发布版本：打开后检查的是版本最高的非草稿 Release（GitHub API），
// 关掉不会降级，等有比当前预发布版更新的正式版再更新（MyGo docs/updates.md）。选择由 prefs.json 记住，
// 启动时重新设置。
func applyPrereleases(on bool) { mygo.Updater.SetPrereleases(on) }

// updateMenuItem 是托盘菜单的“检查更新…”；插件没启用时没有。
func updateMenuItem() *mygo.MenuItem {
	if !updaterUsed {
		return nil
	}
	return updater.MenuItem()
}

// checkForUpdates 是设置页的“检查更新…”：没有托盘的 Linux 桌面上这是唯一手动检查的地方。
func checkForUpdates() func() {
	if !updaterUsed {
		return nil
	}
	return updater.CheckForUpdates
}
