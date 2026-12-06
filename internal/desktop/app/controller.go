package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/agents"
	"github.com/jorben/birdie/internal/desktop/daemonctl"
	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/localhost"
	"github.com/jorben/birdie/internal/desktop/pages"
	"github.com/jorben/birdie/internal/x/appdirs"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// controller 把实例层、本地 Daemon、Agent 管理接到页面上（pages.Backend、pages.LocalDaemon、
// pages.Installer）。字段只在主线程上读写，除了标明的。
type controller struct {
	a   *app
	ctx context.Context
	log *slog.Logger

	store    *instances.Store
	secrets  instances.Secrets
	fellBack bool
	local    *daemonctl.Local
	agents   *localhost.Service

	conn       *instances.Conn
	stopConn   context.CancelFunc
	localInfo  pages.LocalInfo
	probing    bool
	instanceID string
	// expectStop：桌面端自己在停、重启、升级、卸载本地 Daemon，这期间它没在运行不是“意外停止”
	expectStop int
}

func newController(a *app, ctx context.Context) (*controller, error) {
	c := &controller{a: a, ctx: ctx, log: a.log}
	var err error
	if c.store, err = instances.Open(filepath.Join(a.dirs.Data, "instances.json")); err != nil {
		return nil, err
	}
	c.secrets, c.fellBack = instances.OpenSecrets(a.id.BundleID, filepath.Join(a.dirs.Data, "admin-headers.secret"), a.id.Dev)
	home, _ := os.UserHomeDir()
	daemonData := appdirs.Daemon(runtime.GOOS, os.Getenv, a.id.Dev)
	c.local = &daemonctl.Local{
		Manager: daemonctl.NewManager(home, filepath.Join(a.dirs.Logs, "service.log")),
		Service: a.id.Service, DataDir: daemonData, BinDir: a.dirs.Bin, Bundled: bundledBirdied(),
		Listen: a.id.Listen, AdminListen: a.id.AdminListen, ShutdownTimeout: 30 * time.Second,
	}
	// Agent 管理：禁区里有 birdie 自己的两个数据目录（§7.2）
	env := agentdecl.SystemEnv(daemonData, a.dirs.Data)
	if d := os.Getenv("BIRDIE_AGENT_HOME"); d != "" {
		env.Home = d // 开发时把 Agent 的根目录指到沙箱（§2）
	}
	m := localhost.New(env, filepath.Join(a.dirs.Data, "agents"))
	m.KeySuffix, m.Log = a.id.KeySuffix, a.log
	if c.agents, err = localhost.NewService(m, agents.Builtin(), filepath.Join(a.dirs.Data, "agents")); err != nil {
		return nil, err
	}
	if in, ok := c.store.Local(); ok {
		c.startConn(in)
	}
	c.refreshLocal()
	// 每 30 秒探测一次：本地 Daemon 意外停止、安装包里有了新版本时通知（§W10）
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				c.Post(c.refreshLocal)
			}
		}
	}()
	return c, nil
}

// bundledBirdied 是安装包资源目录里的 birdied（§5.1）；Windows 上是不弹窗口的 birdiedw.exe。
// 开发时（go run）资源目录里没有，用 BIRDIE_DESKTOP_BIRDIED 指定一个。
func bundledBirdied() string {
	if p := os.Getenv("BIRDIE_DESKTOP_BIRDIED"); p != "" {
		return p
	}
	dir, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return ""
	}
	name := "birdied"
	if runtime.GOOS == "windows" {
		name = "birdiedw.exe"
	}
	return filepath.Join(dir, "bin", name)
}

// ---- pages.Backend

func (c *controller) Client() *client.Client {
	if c.conn == nil {
		return nil
	}
	return c.conn.Client()
}

func (c *controller) State() instances.State {
	if c.conn == nil {
		return instances.State{Status: instances.StatusOffline, Err: errors.New("the local daemon is not installed")}
	}
	return c.conn.State()
}

func (c *controller) Go(fn func(ctx context.Context)) { go fn(c.ctx) }

func (c *controller) Post(fn func()) {
	mygo.RunOnMain(func() {
		fn()
		c.a.invalidate()
	})
}

// startConn 开始连接本地实例：地址每次从 runtime.json 读，401 和钥匙串里没有值时经控制 socket 换一组
// （§4.4）。
func (c *controller) startConn(in instances.Instance) {
	if c.stopConn != nil {
		c.stopConn()
	}
	c.instanceID = in.ID
	c.agents.M.InstanceID, c.agents.M.InstanceName = in.ID, in.Name
	ctx, cancel := context.WithCancel(c.ctx)
	c.stopConn = cancel
	cli := daemonctl.Birdied{Bin: c.local.Bin(), DataDir: c.local.DataDir}
	device := in.Device
	c.conn = instances.NewConn(instances.Options{
		Instance: in, Secrets: c.secrets, APIVersion: api.Version,
		AdminURL: c.local.AdminURL,
		Rotate: func(ctx context.Context) (api.AdminHeaderSecret, error) {
			return cli.EnsureAdminHeader(ctx, device)
		},
		OnState: func(st instances.State) {
			c.Post(func() { c.refreshLocal() })
			if st.Status == instances.StatusOnline {
				go c.syncAgents()
			}
		},
		OnEvent: func(ev api.Event) {
			c.Post(func() { c.a.shell.OnEvent(ev) })
			if ev.Type == api.EventConfigChanged || ev.Type == api.EventResync {
				go c.syncAgents()
			}
		},
	})
	go c.conn.Run(ctx)
}

// syncAgents 把已接入的 Agent 同步到实例现在的地址和模型列表（§7.3）。地址变了时不自动改：
// 页面提示，用户点了才改（改之前列出受影响的 Agent）；模型列表变了直接重新生成。
func (c *controller) syncAgents() {
	cl := c.conn.Client()
	if cl == nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, time.Minute)
	defer cancel()
	for _, a := range c.agents.Agents() {
		if rec, err := c.agents.M.Applied(a.ID()); err != nil || rec == nil || !a.Confirmed {
			continue
		}
		if _, err := c.agents.M.SyncModels(ctx, cl, a); errors.Is(err, localhost.ErrNotConnected) {
			// 刚被断开：断开时吊销 key 触发的 config.changed 让这次同步和断开撞在一起，不是问题
			continue
		} else if err != nil {
			c.log.Warn("sync the agent's model list", "agent", a.ID(), "err", err)
		}
	}
}

// ---- pages.Installer

func (c *controller) Registered() bool {
	_, ok := c.store.Local()
	return ok
}

func (c *controller) DefaultDevice() string {
	h, _ := os.Hostname()
	if h == "" {
		return "desktop"
	}
	return strings.TrimSuffix(h, ".local")
}

// Install 是 §5.3：装服务、等就绪、生成管理 header 存进钥匙串、登记本地实例。任何一步失败都停下；
// 已经装上的服务保留，下次从探测这一步继续。
func (c *controller) Install(ctx context.Context, device string) error {
	if c.local.Bundled == "" {
		return errors.New("this build carries no birdied (set BIRDIE_DESKTOP_BIRDIED when running from source)")
	}
	if _, err := os.Stat(c.local.Bundled); err != nil {
		return fmt.Errorf("the bundled birdied is missing: %w", err)
	}
	if _, err := c.local.Install(ctx, c.a.prefs.proxyEnv()); err != nil {
		return err
	}
	cli := daemonctl.Birdied{Bin: c.local.Bin(), DataDir: c.local.DataDir}
	sec, err := cli.EnsureAdminHeader(ctx, device)
	if err != nil {
		return err
	}
	admin, err := c.local.AdminURL()
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	mygo.RunOnMain(func() {
		in, err := c.store.Put(instances.Instance{Name: "local", Kind: instances.KindLocal, AdminURL: admin,
			Header: sec.Header, Device: device, DataDir: c.local.DataDir, Service: c.local.Service})
		if err == nil {
			err = c.secrets.Set(instances.SecretKey(in.ID), []byte(sec.Value))
		}
		if err == nil {
			c.startConn(in)
		}
		done <- err
	})
	return <-done
}

// ---- pages.LocalDaemon

func (c *controller) Info() pages.LocalInfo { return c.localInfo }

// refreshLocal 在后台探测本地 Daemon（§5.4），结果写回 localInfo。服务定义的版本比现在的旧时重写
// （docs/m2/02-lessons.md §5 第 1 条）。
func (c *controller) refreshLocal() {
	if c.probing {
		return
	}
	c.probing = true
	custom := false
	if st := c.State(); st.Info != nil {
		custom = st.Info.Build == api.BuildCustom
	}
	go func() {
		ctx, cancel := context.WithTimeout(c.ctx, 20*time.Second)
		defer cancel()
		info := pages.LocalInfo{LogFile: c.local.LogFile(), DataDir: c.local.DataDir, KeychainFallback: c.fellBack, Custom: custom}
		if err := c.local.Manager.Check(); err != nil {
			info.Unsupported = err.Error()
		}
		st := c.local.Probe(ctx)
		info.Installed, info.Running = st.Installed, st.Running
		info.Listen, info.Admin = st.Listen, st.AdminListen
		if st.Version != nil {
			info.Version = st.Version.Version
		}
		if st.Err != nil && st.Installed {
			info.Err = st.Err.Error()
		}
		if st.Installed && st.DefinitionVersion < daemonctl.DefinitionVersion && st.Running {
			if err := c.local.Rewrite(ctx, c.ports(st), c.a.prefs.proxyEnv()); err != nil {
				c.log.Warn("rewrite an old service definition", "err", err)
			}
		}
		if st.Installed {
			info.UpdateAvailable, _ = c.local.UpdateAvailable()
		}
		info.Proxy = c.a.prefs.Proxy
		c.Post(func() {
			prev := c.localInfo
			c.localInfo, c.probing = info, false
			c.notifyChanges(prev, info)
			c.a.updateTrayMenu()
		})
	}()
}

// ports 是本地 Daemon 现在用的端口（从探测到的地址里读；读不出来时用默认的）。
func (c *controller) ports(st daemonctl.Status) daemonctl.Ports {
	p := daemonctl.Ports{Listen: c.local.Listen, Admin: c.local.AdminListen}
	if _, port, err := net.SplitHostPort(st.Listen); err == nil {
		p.Listen, _ = strconv.Atoi(port)
	}
	if _, port, err := net.SplitHostPort(st.AdminListen); err == nil {
		p.Admin, _ = strconv.Atoi(port)
	}
	return p
}

// notifyChanges 在本地 Daemon 意外停止、安装包里有了新版本时发系统通知（主线程上）。
func (c *controller) notifyChanges(prev, now pages.LocalInfo) {
	m := c.a.messages()
	switch {
	case prev.Running && !now.Running && now.Installed && c.expectStop == 0:
		c.notify(m.NotifyStoppedTitle(), m.NotifyStoppedBody())
	case !prev.UpdateAvailable && now.UpdateAvailable && !now.Custom && prev.Installed:
		c.notify(m.NotifyUpdateTitle(), m.NotifyUpdateBody())
	}
}

func (c *controller) notify(title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body})
	n.OnClick(c.a.showWindow)
	go func() {
		if err := n.Show(); err != nil {
			c.log.Info("notification not shown", "err", err)
		}
	}()
}

// expecting 标明桌面端自己在停本地 Daemon（不算意外停止），fn 结束后撤掉。
func (c *controller) expecting(fn func() error) error {
	c.Post(func() { c.expectStop++ })
	err := fn()
	c.Post(func() {
		c.expectStop--
		c.refreshLocal()
	})
	return err
}

func (c *controller) after(err error) error {
	c.Post(func() { c.refreshLocal() })
	return err
}

func (c *controller) Start(ctx context.Context) error { return c.after(c.local.Start(ctx)) }

func (c *controller) Restart(ctx context.Context) error {
	return c.expecting(func() error {
		if err := c.local.Stop(ctx); err != nil {
			return err
		}
		return c.local.Start(ctx)
	})
}

// Upgrade 换成安装包里的 birdied：先等进行中的请求做完（最多 60 秒，D32）。
func (c *controller) Upgrade(ctx context.Context, force bool) error {
	cl := c.conn.Client()
	busy := func(ctx context.Context) (int, int, error) {
		if cl == nil {
			return 0, 0, nil
		}
		cc, err := cl.Concurrency(ctx)
		return cc.InFlight, cc.Queued, err
	}
	return c.expecting(func() error { return c.local.Upgrade(ctx, busy, 60*time.Second, force) })
}

// SetProxy 把出站代理写进服务定义并重启本地 Daemon（§5.7）。
func (c *controller) SetProxy(ctx context.Context, proxy string) error {
	done := make(chan struct{})
	mygo.RunOnMain(func() {
		c.a.prefs.Proxy = proxy
		c.a.savePrefs()
		close(done)
	})
	<-done
	st := c.local.Probe(ctx)
	return c.expecting(func() error { return c.local.Rewrite(ctx, c.ports(st), proxyEnv(proxy)) })
}

func (c *controller) LogTail() string { return daemonctl.Tail(c.local.LogFile(), 200) }

// Uninstall 是 §5.6：先断开并还原所有接到本地实例的 Agent、吊销它们的 key，再停止并删除服务、删除
// bin/，按选择保留或删除 Daemon 的数据目录，最后删除钥匙串条目和实例登记。
func (c *controller) Uninstall(ctx context.Context, keepData bool) error {
	if _, err := c.agents.DisconnectAll(ctx, c.conn.Client()); err != nil {
		return err
	}
	if err := c.expecting(func() error { return c.local.Uninstall(ctx, !keepData) }); err != nil {
		return err
	}
	done := make(chan error, 1)
	mygo.RunOnMain(func() {
		if c.stopConn != nil {
			c.stopConn()
		}
		var err error
		if in, ok := c.store.Local(); ok {
			err = errors.Join(c.secrets.Delete(instances.SecretKey(in.ID)), c.store.Remove(in.ID))
		}
		c.conn = nil
		c.a.shell.ShowWizard = true // 回到首次运行向导：可以重新安装
		done <- err
	})
	return c.after(<-done)
}

// proxyEnv 是出站代理的环境变量（§5.7）：HTTP_PROXY、HTTPS_PROXY 都设成它。空时没有。
func proxyEnv(proxy string) []string {
	if proxy == "" {
		return nil
	}
	return []string{"HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy}
}
