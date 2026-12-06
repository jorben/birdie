// Package app 是桌面端的启动部分（docs/m2/01-plan.md §2、§4.1、§4.3）：按 mygo.IsDev() 区分正式版和
// dev 构建，把数据目录指到桌面端自己的目录，单实例和第二次启动时找回窗口，托盘，日志，界面偏好。
//
// 线程：MyGo 的事件回调（窗口、托盘、应用的生命周期）都在主线程上运行，app 的字段只在主线程上读写，
// 不需要锁。后台 goroutine 要改界面状态时用 mygo.RunOnMain，再 Invalidate 窗口。
package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/jorben/birdie/internal/desktop/locales"
	"github.com/jorben/birdie/internal/desktop/pages"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/internal/x/appdirs"
)

type app struct {
	id    Identity
	dirs  appdirs.Desktop
	log   *slog.Logger
	prefs prefs

	shell *pages.Shell
	win   *dui.Shell
	tray  *mygo.Tray
	ctl   *controller
	stop  context.CancelFunc
	// quitting 从退出开始（OnBeforeQuit）到退出被取消（OnQuitCanceled）为真：这期间关闭窗口不拦。
	quitting bool
}

// Run 启动桌面端，直到它退出，返回进程的退出码。要在 main goroutine 上调用。
func Run() int {
	id := Current()
	// 应用名决定单实例锁：正式版和 dev 构建各一把，互不影响。mygo dev 给的名字本来就是这个
	mygo.App.SetName(id.Name)
	if v := mygo.App.Version(); v == "" {
		mygo.App.SetVersion("0.0.0-dev") // go run、go build 没有配置；和 mygo.config.ts 的默认值一致
	}

	dirs, ok := appdirs.DesktopDirs(runtime.GOOS, os.Getenv, id.Dev)
	if !ok {
		fmt.Fprintln(os.Stderr, "birdie-desktop: cannot find the home directory")
		return 1
	}
	for _, d := range dirs.All() {
		if err := os.MkdirAll(d, 0o700); err != nil {
			fmt.Fprintln(os.Stderr, "birdie-desktop:", err)
			return 1
		}
	}
	// 不用 MyGo 的默认目录：<配置目录>/birdie 在 Linux、Windows 上正是 Daemon 的数据目录（§4.3）。
	// crash.log 写在 PathLogs，语言的选择（Windows、Linux）写在 PathUserData。
	mygo.App.SetPath(mygo.PathUserData, dirs.Data)
	mygo.App.SetPath(mygo.PathLogs, dirs.Logs)

	if !mygo.App.RequestSingleInstanceLock() {
		return 0 // 已经在运行的那个接手：它的 OnSecondInstance 把窗口带回来
	}

	logger, closer, err := openLog(dirs.Logs, id.Dev)
	if err != nil {
		fmt.Fprintln(os.Stderr, "birdie-desktop: log:", err)
		logger, closer = slog.New(slog.NewTextHandler(os.Stderr, nil)), io.NopCloser(nil)
	}
	defer closer.Close()
	slog.SetDefault(logger)

	a := &app{id: id, dirs: dirs, log: logger}
	a.prefs, err = loadPrefs(a.prefsPath())
	if err != nil {
		logger.Warn("prefs unreadable, using defaults", "err", err)
	}
	mygo.Theme.SetSource(themeSource(a.prefs.theme()))
	useUpdater(a.prefs.Prereleases)
	if registered, err := dui.EnsureCJKFont(); err != nil {
		logger.Error("register the fallback CJK font", "err", err)
	} else if registered {
		logger.Info("no CJK font found; registered the bundled one")
	}
	logger.Info("starting", "version", mygo.App.Version(), "dev", id.Dev, "data", dirs.Data)

	mygo.App.OnSecondInstance(func([]string, string) { a.showWindow() })
	// macOS：点 Dock 图标时窗口都藏起来了，就把它带回来
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			a.showWindow()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.quitting = true })
	mygo.App.OnQuitCanceled(func() { a.quitting = false })
	mygo.App.OnLocaleChanged(func(string) { a.updateTrayMenu() })
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if a.tray != nil {
			a.tray.Destroy()
		}
		if a.stop != nil {
			a.stop()
		}
	})
	mygo.App.WhenReady(a.ready)
	if err := mygo.App.Run(); err != nil {
		logger.Error("run", "err", err)
		return 1
	}
	logger.Info("quit")
	return 0
}

// invalidate 请窗口重画（主线程上调用）。
func (a *app) invalidate() {
	if a.win != nil {
		a.win.Window().Invalidate()
	}
}

func (a *app) prefsPath() string { return filepath.Join(a.dirs.Data, "prefs.json") }

func (a *app) savePrefs() {
	if err := savePrefs(a.prefsPath(), a.prefs); err != nil {
		a.log.Error("save prefs", "err", err)
	}
}

func (a *app) ready() {
	a.shell = &pages.Shell{
		Page:      a.prefs.page(),
		Theme:     a.prefs.theme(),
		Language:  mygo.App.ChosenLocale(),
		Languages: mygo.App.Languages(),
		Version:   mygo.App.Version(),
		Dev:       a.id.Dev,
		OnPage: func(p pages.Page) {
			a.prefs.Page = p.ID()
			a.savePrefs()
		},
		OnTheme: func(t pages.Theme) {
			mygo.Theme.SetSource(themeSource(t))
			a.prefs.Theme = themeNames[t]
			a.savePrefs()
		},
		// MyGo 自己记住选择，并通知所有窗口重画、OnLocaleChanged 更新托盘菜单
		OnLanguage:  mygo.App.SetLocale,
		OpenAtLogin: mygo.App.OpenAtLogin(),
		OnOpenAtLogin: func(on bool) {
			if err := mygo.App.SetOpenAtLogin(on); err != nil {
				a.log.Warn("open at login", "err", err)
			}
		},
		Prereleases:    a.prefs.Prereleases,
		OnCheckUpdates: checkForUpdates(),
		OnPrereleases: func(on bool) {
			a.prefs.Prereleases = on
			a.savePrefs()
			applyPrereleases(on)
		},
		ShowWizard: !a.prefs.WizardDone,
		OnWizardDone: func() {
			a.prefs.WizardDone = true
			a.savePrefs()
		},
	}
	ctx, stop := context.WithCancel(context.Background())
	a.stop = stop
	ctl, err := newController(a, ctx)
	if err != nil {
		a.log.Error("start the controller", "err", err)
	} else {
		a.ctl = ctl
		a.shell.Backend, a.shell.Local, a.shell.Agents, a.shell.Installer = ctl, ctl, ctl.agents, ctl
		// 向导没走完，或者本地 Daemon 没装（卸载过）：显示向导，从没做完的那一步继续（§6.2）
		a.shell.ShowWizard = !a.prefs.WizardDone || !ctl.Registered()
	}
	a.win = dui.NewShell(dui.ShellOptions{
		Title:    a.id.Name,
		StateKey: "main",
		Hidden:   mygo.App.WasOpenedAtLogin(),
		Left:     a.shell.Left,
		Content:  a.shell.Content,
	})
	a.setupTray()
	a.win.Window().OnClose(func(e *mygo.CloseEvent) {
		if closeHides(a.tray != nil, a.quitting) {
			e.PreventDefault()
			a.win.Window().Hide()
		}
	})
}

// showWindow 把主窗口带到前面：隐藏的显示出来，最小化的还原。
func (a *app) showWindow() {
	if a.win == nil {
		return // 还没 ready：ready 会打开它
	}
	w := a.win.Window()
	w.Show()
	if w.IsMinimized() {
		w.Restore()
	}
	w.Focus()
}

// setupTray 在有托盘宿主时建托盘图标。建不了（Linux 上没有托盘宿主、没有 libayatana-appindicator3）
// 时 a.tray 是 nil，关闭窗口就是退出。
func (a *app) setupTray() {
	if !trayHostAvailable() {
		a.log.Info("no tray host; closing the window quits")
		return
	}
	t, err := mygo.NewTray(mygo.TrayOptions{
		ID: "main", Icon: trayIcon(), IconIsTemplate: true, ToolTip: a.id.Name,
		Menu: a.trayMenu(),
	})
	if err != nil {
		a.log.Warn("no tray; closing the window quits", "err", err)
		return
	}
	a.tray = t
	t.OnClick(a.showWindow) // Windows 上左键单击图标、Linux 上激活图标
}

// messages 是界面现在的语言的文案。
func (a *app) messages() locales.Messages { return locales.In(mygo.App.Locale()) }

func (a *app) trayMenu() *mygo.Menu {
	m := a.messages()
	status := m.TrayDaemonNotInstalled()
	if a.ctl != nil {
		switch li := a.ctl.localInfo; {
		case li.Running:
			status = m.TrayDaemonRunning(li.Listen)
		case li.Installed:
			status = m.TrayDaemonStopped()
		}
	}
	items := []*mygo.MenuItem{
		// 本地 Daemon 的状态（§W10）：只是显示
		{Label: status, Disabled: true},
		mygo.Separator(),
		{Label: m.TrayOpen(a.id.Name), Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
	}
	if u := updateMenuItem(); u != nil {
		items = append(items, u)
	}
	items = append(items, mygo.Separator(),
		// 退出桌面端不影响本地 Daemon：它是用户级服务（§11 第 9 条）
		&mygo.MenuItem{Label: m.TrayQuit(a.id.Name), Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }})
	return mygo.NewMenu(items)
}

func (a *app) updateTrayMenu() {
	if a.tray != nil {
		a.tray.SetMenu(a.trayMenu())
	}
}

func themeSource(t pages.Theme) mygo.ThemeSource {
	switch t {
	case pages.ThemeLight:
		return mygo.ThemeLight
	case pages.ThemeDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}
