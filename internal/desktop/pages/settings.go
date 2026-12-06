package pages

import (
	"context"
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// LocalDaemon 是设置页里“本地 Daemon”一节要的操作（§5、§6.1），由 app 经 daemonctl 实现。方法在后台
// goroutine 上调用（Info 除外，它在主线程上返回 app 缓存的状态）。
type LocalDaemon interface {
	Info() LocalInfo
	Start(ctx context.Context) error
	Restart(ctx context.Context) error
	// Upgrade 换成安装包里的 birdied；force 时不等进行中的请求
	Upgrade(ctx context.Context, force bool) error
	// SetProxy 写进服务定义并重启（§5.7）
	SetProxy(ctx context.Context, proxy string) error
	// LogTail 是 Daemon 日志的末尾
	LogTail() string
	// Uninstall 卸载本地 Daemon（§5.6）；keepData 时保留 Daemon 的数据目录
	Uninstall(ctx context.Context, keepData bool) error
}

// LocalInfo 是本地 Daemon 现在的状态。
type LocalInfo struct {
	Installed, Running bool
	Version            string
	Listen, Admin      string
	Proxy              string
	DataDir, LogFile   string
	// Custom：自定义构建（带插件），不用纯净版覆盖（§5.5）
	Custom bool
	// UpdateAvailable：安装包里的 birdied 和正在用的不是同一个文件
	UpdateAvailable bool
	// Unsupported 是这个系统装不了本地 Daemon 的原因（Linux 上没有 systemd --user，§5.2）
	Unsupported string
	// KeychainFallback：管理 header 存在文件里（钥匙串不可用，§4.3）
	KeychainFallback bool
	Err              string
}

// settingsPage 是设置页：实例设置、本地 Daemon、桌面端、关于（§6.1）。
type settingsPage struct {
	sets loader[api.Settings]
	info loader[api.Info]
	act  action

	fbt, retention string
	formFrom       int64 // 表单里的值来自哪个 revision
	formInit       bool
	conflict       bool

	proxy     string
	proxyInit bool
	logOpen   bool
	log       string
	uninstall bool
	keepData  bool
}

func (p *settingsPage) invalidate() { p.sets.invalidate(); p.info.invalidate() }

func (s *Shell) settings(c *ui.Context, m locales.Messages) {
	p := &s.settingsState
	b := s.Backend
	ro := !online(b)
	if b != nil {
		p.sets.need(b, func(ctx context.Context, cl *client.Client) (api.Settings, error) { return cl.Settings(ctx) })
		p.info.need(b, func(ctx context.Context, cl *client.Client) (api.Info, error) { return cl.Info(ctx) })
	}
	if p.act.err != nil && !isConflict(p.act.err) {
		dui.Banner(c, errorText(m, c.Locale(), p.act.err), dui.Bad)
	}
	if p.act.done != "" {
		dui.Banner(c, p.act.done, dui.Good)
	}
	// 实例设置
	if b != nil {
		dui.Section(c, m.SettingsInstance(), func() {
			if p.sets.have && (!p.formInit || p.formFrom != p.sets.data.Revision) {
				p.fbt, p.retention, p.formFrom, p.formInit = p.sets.data.FirstByteTimeout, strconv.Itoa(p.sets.data.UsageRetentionMonths), p.sets.data.Revision, true
			}
			if p.conflict {
				dui.Banner(c, m.ConflictReloaded(), dui.Warn)
			}
			dui.Field(c, "fbt", m.SettingsFirstByteTimeout(), &p.fbt, "55s", false)
			dui.Field(c, "retention", m.SettingsRetention(), &p.retention, "0", false)
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "save-instance", m.Save(), dui.Primary, ro || !p.sets.have || p.act.busy) {
					n, err := strconv.Atoi(strings.TrimSpace(p.retention))
					if err != nil {
						n = -1 // 交给 Daemon 报 invalid_argument
					}
					want := api.Settings{FirstByteTimeout: strings.TrimSpace(p.fbt), UsageRetentionMonths: n, Revision: p.sets.data.Revision}
					p.act.run(b, func(ctx context.Context, cl *client.Client) error {
						got, err := cl.UpdateSettings(ctx, want)
						if isConflict(err) {
							if fresh, ferr := cl.Settings(ctx); ferr == nil {
								b.Post(func() { p.sets.data, p.formInit, p.conflict = fresh, false, true })
							}
							return err
						}
						if err == nil {
							b.Post(func() { p.sets.data, p.conflict = got, false })
						}
						return err
					}, func() { p.act.done = m.Saved() })
				}
			})
		})
	}
	// 本地 Daemon
	if s.Local != nil {
		s.localSection(c, m)
	}
	dui.Section(c, m.SettingsAppearance(), func() {
		theme := int(s.Theme)
		if dui.Choice(c, m.SettingsTheme(), &theme, m.ThemeSystem(), m.ThemeLight(), m.ThemeDark()) {
			s.Theme = Theme(theme)
			if s.OnTheme != nil {
				s.OnTheme(s.Theme)
			}
		}
		// 语言用各自的语言写（“English”“简体中文”），不随界面语言变：看不懂当前语言的人也找得到
		options := []string{m.LanguageSystem()}
		chosen := 0
		for i, tag := range s.Languages {
			options = append(options, i18n.Autonym(tag))
			if tag == s.Language {
				chosen = i + 1
			}
		}
		if dui.Choice(c, m.SettingsLanguage(), &chosen, options...) {
			s.Language = ""
			if chosen > 0 {
				s.Language = s.Languages[chosen-1]
			}
			if s.OnLanguage != nil {
				s.OnLanguage(s.Language)
			}
		}
	})
	dui.Section(c, m.SettingsDesktop(), func() {
		if dui.Toggle(c, "login", m.SettingsOpenAtLogin(), &s.OpenAtLogin) && s.OnOpenAtLogin != nil {
			s.OnOpenAtLogin(s.OpenAtLogin)
		}
		if dui.Toggle(c, "prerelease", m.SettingsPrereleases(), &s.Prereleases) && s.OnPrereleases != nil {
			s.OnPrereleases(s.Prereleases)
		}
		dui.Muted(c, m.SettingsPrereleasesNote())
	})
	dui.Section(c, m.SettingsAbout(), func() {
		dui.Text(c, m.AboutVersion(s.Version))
		if s.Dev {
			dui.Muted(c, m.AboutDevBuild())
		}
		if s.OnCheckUpdates != nil && dui.Button(c, "check-updates", m.AboutCheckUpdates(), dui.Secondary, false) {
			s.OnCheckUpdates()
		}
		if p.info.have {
			in := p.info.data
			dui.Text(c, m.AboutDaemon(in.Version, in.APIVersion, in.Build))
			for _, pl := range in.Plugins {
				dui.Muted(c, m.AboutPlugin(pl.Module, pl.Version))
			}
		}
	})
}

func (s *Shell) localSection(c *ui.Context, m locales.Messages) {
	p := &s.settingsState
	b := s.Backend
	li := s.Local.Info()
	dui.Section(c, m.SettingsLocal(), func() {
		switch {
		case li.Unsupported != "":
			dui.Banner(c, m.LocalUnsupported(li.Unsupported), dui.Warn)
			return
		case !li.Installed:
			dui.Muted(c, m.LocalNotInstalled())
			return
		case li.Running:
			dui.Row(c, func() {
				dui.Badge(c, m.LocalRunning(), dui.Good)
				dui.Text(c, m.LocalAddresses(li.Listen, li.Admin))
				if li.Version != "" {
					dui.Muted(c, li.Version)
				}
			})
		default:
			dui.Row(c, func() {
				dui.Badge(c, m.LocalStopped(), dui.Warn)
				dui.Spacer(c)
				if dui.Button(c, "start", m.LocalStart(), dui.Primary, p.act.busy) {
					p.localRun(b, func(ctx context.Context) error { return s.Local.Start(ctx) }, m.LocalStarted())
				}
			})
			if li.Err != "" {
				dui.Muted(c, li.Err)
			}
		}
		if li.KeychainFallback {
			dui.Banner(c, m.KeychainFallback(), dui.Warn)
		}
		if li.Custom {
			dui.Banner(c, m.LocalCustomBuild(), dui.Neutral)
		} else if li.UpdateAvailable {
			dui.Row(c, func() {
				dui.Banner(c, m.LocalUpdateAvailable(), dui.Accent)
				if dui.Button(c, "upgrade", m.LocalUpgrade(), dui.Primary, p.act.busy) {
					p.localRun(b, func(ctx context.Context) error { return s.Local.Upgrade(ctx, false) }, m.LocalUpgraded())
				}
			})
		}
		if !p.proxyInit {
			p.proxy, p.proxyInit = li.Proxy, true
		}
		dui.Field(c, "proxy", m.LocalProxy(), &p.proxy, "http://127.0.0.1:7890", false)
		dui.Muted(c, m.LocalProxyNote())
		dui.Row(c, func() {
			if dui.Button(c, "save-proxy", m.LocalSaveProxy(), dui.Secondary, p.act.busy || p.proxy == li.Proxy) {
				proxy := strings.TrimSpace(p.proxy)
				p.localRun(b, func(ctx context.Context) error { return s.Local.SetProxy(ctx, proxy) }, m.Saved())
			}
			if dui.Button(c, "restart", m.LocalRestart(), dui.Secondary, p.act.busy || !li.Running) {
				p.localRun(b, func(ctx context.Context) error { return s.Local.Restart(ctx) }, m.LocalRestarted())
			}
			if dui.Button(c, "logs", m.LocalViewLog(), dui.Secondary, false) {
				p.logOpen, p.log = true, s.Local.LogTail()
			}
			dui.Spacer(c)
			if dui.Button(c, "uninstall", m.LocalUninstall(), dui.Danger, p.act.busy) {
				p.uninstall, p.keepData = true, true
			}
		})
		dui.Muted(c, m.LocalLogoutNote())
	})
	if p.logOpen {
		dui.Dialog(c, "log", &p.logOpen, m.LocalLog(li.LogFile), func() {
			dui.Mono(c, p.log)
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "close", m.Done(), dui.Primary, false) {
					p.logOpen = false
				}
			})
		})
	}
	if p.uninstall {
		dui.Dialog(c, "uninstall-dialog", &p.uninstall, m.LocalUninstallTitle(), func() {
			dui.Text(c, m.LocalUninstallMessage())
			dui.Check(c, "keep", m.LocalKeepData(li.DataDir), &p.keepData)
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "cancel", m.Cancel(), dui.Secondary, false) {
					p.uninstall = false
				}
				if dui.Button(c, "confirm", m.LocalUninstall(), dui.Danger, p.act.busy) {
					keep := p.keepData
					p.localRun(b, func(ctx context.Context) error { return s.Local.Uninstall(ctx, keep) }, m.LocalUninstalled())
					p.uninstall = false
				}
			})
		})
	}
}

// localRun 在后台执行一个本地 Daemon 的操作（不经管理 API，离线时也能做）。
func (p *settingsPage) localRun(b Backend, fn func(ctx context.Context) error, done string) {
	if p.act.busy || b == nil {
		return
	}
	p.act.busy, p.act.err, p.act.done = true, nil, ""
	b.Go(func(ctx context.Context) {
		err := fn(ctx)
		b.Post(func() {
			p.act.busy, p.act.err = false, err
			if err == nil {
				p.act.done = done
			}
		})
	})
}
