package pages

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/locales"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// Installer 是首次运行向导里“安装本地 Daemon”一步要的操作（§5.3、§6.2），由 app 实现。
type Installer interface {
	// Registered 报告本地实例已经装好并登记在 instances.json 里（主线程上调用）
	Registered() bool
	// Install 安装并启动本地 Daemon、生成这台设备的管理 header、登记本地实例（在后台调用）
	Install(ctx context.Context, device string) error
	// DefaultDevice 是设备名的默认值（主机名）
	DefaultDevice() string
}

// wizard 是首次运行向导（§6.2）：欢迎、安装本地 Daemon、添加 provider、接入 Agent、完成。不存进度：
// 每一步做完的结果都已经落在 Daemon 或 Agent 配置里，下次打开从没做完的那一步继续（已经装好、已经有
// provider、已经接入 Agent 的步骤跳过）。跳过只在这次运行里有效。
type wizard struct {
	started       bool // 欢迎页点了开始
	device        string
	deviceInit    bool
	act           action
	skipProviders bool
	skipAgents    bool
	providers     loader[[]api.Provider]
	info          loader[api.Info]
}

type wizardStep int

const (
	stepWelcome wizardStep = iota
	stepInstall
	stepProvider
	stepAgent
	stepDone
)

func (w *wizard) step(s *Shell) wizardStep {
	if !s.Installer.Registered() {
		if !w.started {
			return stepWelcome
		}
		return stepInstall
	}
	have := (w.providers.have && len(w.providers.data) > 0) || (s.providers.list.have && len(s.providers.list.data) > 0)
	if !w.skipProviders && !have {
		return stepProvider
	}
	if !w.skipAgents && s.Agents != nil {
		connected := false
		for _, r := range s.Agents.Rows() {
			if r.Status.Connected {
				connected = true
			}
		}
		if !connected {
			return stepAgent
		}
	}
	return stepDone
}

// Wizard 画首次运行向导，占满整个窗口内容区（没有侧边栏）。
func (s *Shell) Wizard(c *ui.Context) {
	m := locales.In(c.Locale())
	w := &s.wizard
	b := s.Backend
	if s.Installer.Registered() && b != nil {
		w.providers.need(b, func(ctx context.Context, cl *client.Client) ([]api.Provider, error) { return cl.Providers(ctx) })
		w.info.need(b, func(ctx context.Context, cl *client.Client) (api.Info, error) { return cl.Info(ctx) })
	}
	step := w.step(s)
	titles := []string{m.WizardWelcome(), m.WizardInstall(), m.WizardProvider(), m.WizardAgent(), m.WizardDone()}
	dui.Page(c, titles[step], func() {
		dui.Muted(c, m.WizardStep(int(step)+1, len(titles)))
		switch step {
		case stepWelcome:
			dui.Text(c, m.WizardWelcomeText())
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "start", m.WizardStart(), dui.Primary, false) {
					w.started = true
				}
			})
		case stepInstall:
			if !w.deviceInit {
				w.device, w.deviceInit = s.Installer.DefaultDevice(), true
			}
			dui.Text(c, m.WizardInstallText())
			dui.Field(c, "device", m.WizardDevice(), &w.device, "laptop", false)
			if w.act.busy {
				dui.Loading(c, m.WizardInstalling())
			}
			if w.act.err != nil {
				dui.Banner(c, errorText(m, c.Locale(), w.act.err), dui.Bad)
				if s.Local != nil {
					if tail := s.Local.LogTail(); tail != "" {
						dui.Mono(c, tail)
					}
				}
			}
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "install", m.WizardInstallButton(), dui.Primary, w.act.busy || strings.TrimSpace(w.device) == "") {
					device := strings.TrimSpace(w.device)
					w.act.busy, w.act.err = true, nil
					b.Go(func(ctx context.Context) {
						err := s.Installer.Install(ctx, device)
						b.Post(func() { w.act.busy, w.act.err = false, err })
					})
				}
			})
		case stepProvider:
			dui.Text(c, m.WizardProviderText())
			s.providers.view(c, m, b) // 添加了以后 providers.list 有数据，下一帧进入下一步
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "skip-provider", m.WizardSkip(), dui.Secondary, false) {
					w.skipProviders = true
				}
			})
		case stepAgent:
			dui.Text(c, m.WizardAgentText())
			s.agentsView(c, m)
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "skip-agent", m.WizardSkip(), dui.Secondary, false) {
					w.skipAgents = true
				}
			})
		case stepDone:
			url := ""
			if w.info.have {
				url = w.info.data.InferenceURL
			}
			dui.Text(c, m.WizardDoneText())
			if url != "" {
				dui.Mono(c, url)
			}
			dui.Muted(c, m.WizardDoneHint())
			dui.Row(c, func() {
				dui.Spacer(c)
				if dui.Button(c, "finish", m.WizardFinish(), dui.Primary, false) {
					s.ShowWizard = false
					if s.OnWizardDone != nil {
						s.OnWizardDone()
					}
				}
			})
		}
	})
}
