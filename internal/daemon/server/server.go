// Package server 装配并运行 birdied：数据目录、两套凭证、推理端口、管理端口和本机控制
// socket，以及启动和优雅退出（docs/m1/01-plan.md §4.5）。
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/account"
	"github.com/jorben/birdie/internal/daemon/api"
	"github.com/jorben/birdie/internal/daemon/auth"
	"github.com/jorben/birdie/internal/daemon/buildinfo"
	"github.com/jorben/birdie/internal/daemon/catalog"
	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/control"
	"github.com/jorben/birdie/internal/daemon/events"
	"github.com/jorben/birdie/internal/daemon/gateway"
	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/outbound"
	"github.com/jorben/birdie/internal/daemon/provider"
	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/internal/daemon/settings"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/daemon/usage"
	pubapi "github.com/jorben/birdie/pkg/api"
)

// Options 是 Run 的可选项。
type Options struct {
	// Ready 在三个监听都就绪、runtime.json 写好之后调用（测试用）。
	Ready func(Runtime)
	// InferenceRoutes 往推理端口加路由（测试用）。
	InferenceRoutes func(mux *http.ServeMux)
}

// Runtime 是启动后实际的监听地址。
type Runtime struct {
	Listen, AdminListen, ControlSocket string
	InstanceID                         string
}

// Run 启动 birdied，直到 ctx 结束；然后停止接受新连接，等进行中的请求结束（最多
// cfg.ShutdownTimeout），清理 runtime.json 和 socket，释放锁。
func Run(ctx context.Context, cfg config.Config, log *slog.Logger, opts Options) error {
	// birdied stop（控制 socket 的 POST /control/v1/stop）和 SIGTERM 走同一条退出路径
	ctx, requestStop := context.WithCancel(ctx)
	defer requestStop()
	dir, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer dir.Close()

	inst, err := dir.Instance()
	if err != nil {
		return err
	}
	key, created, err := dir.SecretKey()
	if err != nil {
		return err
	} else if created {
		log.Info("generated secret.key for encrypting stored credentials", "path", dir.File(store.SecretFile))
	}
	sealer, err := store.NewSealer(key)
	if err != nil {
		return err
	}
	a, err := auth.Load(dir.Path(), cfg.AdminHeader)
	if err != nil {
		return err
	}
	providers, err := provider.Load(dir.File(provider.File), sealer, log)
	if err != nil {
		return err
	}
	bus := events.New()
	defer bus.Close()
	providers.OnChange = func() { bus.Publish(pubapi.EventConfigChanged, pubapi.ConfigChanged{Resource: "providers"}) }
	// 插件宿主（docs/m1/01-plan.md §9.2）：注册有问题、两个模块注册了同一个 id 时拒绝启动（D24）
	plugins, err := account.New(account.Options{
		DataDir: dir.Path(), Sealer: sealer, Log: log, Trusted: cfg.TrustedPlugins,
		ProviderExists: func(id string) bool { _, ok := providers.Get(id); return ok },
		Publish:        bus.Publish,
	})
	if err != nil {
		return err
	}
	defer plugins.Close()
	providers.Reserved = plugins.Registered
	groups, err := group.Load(dir.File(group.File), log)
	if err != nil {
		return err
	}
	groups.ProviderExists = func(id string) bool { _, ok := providers.Get(id); return ok || plugins.Registered(id) }
	groups.OnChange = func() { bus.Publish(pubapi.EventConfigChanged, pubapi.ConfigChanged{Resource: "groups"}) }
	sets, err := settings.Load(dir.File(settings.File), cfg.FirstByteTimeout, log)
	if err != nil {
		return err
	}
	sets.OnChange = func() { bus.Publish(pubapi.EventConfigChanged, pubapi.ConfigChanged{Resource: "settings"}) }
	providers.CanDelete = groups.CanDeleteProvider
	providers.OnRename = groups.RenameProvider
	catalogClient, err := outbound.Client("")
	if err != nil {
		return err
	}
	cat := catalog.New(catalog.Options{URL: catalogURL(cfg.CatalogURL), CacheDir: cfg.CacheDir, Client: catalogClient, Log: log})
	ledger, err := usage.Open(dir.File(usage.Dir), log)
	if err != nil {
		return err
	}
	defer ledger.Close() // 最后关：退出时进行中的请求结束后才写完最后的记录
	ledger.OnRecord = func(r pubapi.UsageRecord) { bus.Publish(pubapi.EventUsage, r) }
	// state/ 下的运行状态允许丢失：读不出时记日志、当作空（§4.3）
	router := routing.NewRouter(routing.LoadRests(dir.File("state", routing.RestsFile), log), routing.LoadAffinity(dir.File("state", routing.AffinityFile), log))
	router.Traces.OnTrace = func(t pubapi.RouteTrace) { bus.Publish(pubapi.EventRoute, t) }
	gw := gateway.New(a, providers, cat, ledger, router, log)
	gw.FirstByteTimeoutFunc = sets.FirstByteTimeout
	gw.Plugins = plugins
	gw.Groups = groups

	// 三个监听全部成功才开始服务，所以 /healthz 能答话时所有状态都已加载
	ctlLn, err := control.Listen(cfg.ControlSocket)
	if err != nil {
		return err
	}
	defer ctlLn.Close()
	infLn, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("inference plane: %w", err)
	}
	defer infLn.Close()
	admLn, err := net.Listen("tcp", cfg.AdminListen)
	if err != nil {
		return fmt.Errorf("admin plane: %w", err)
	}
	defer admLn.Close()

	bi := buildinfo.Read()
	started := time.Now().UTC().Truncate(time.Second)
	hostname, _ := os.Hostname()
	infAddr, admAddr := infLn.Addr().String(), admLn.Addr().String()
	srv := &api.Server{
		Auth:       a,
		Providers:  providers,
		Catalog:    cat,
		Usage:      ledger,
		Router:     router,
		Plugins:    plugins,
		Groups:     groups,
		Settings:   sets,
		Bus:        bus,
		Log:        log,
		InstanceID: inst.ID,
		Stop:       requestStop,
		Info: func() pubapi.Info {
			return pubapi.Info{
				Version: bi.Version, APIVersion: pubapi.Version,
				Capabilities: []string{pubapi.CapAdminHeaders, pubapi.CapKeys, pubapi.CapEvents, pubapi.CapProviders, pubapi.CapModels, pubapi.CapUsage, pubapi.CapRouting, pubapi.CapPlugins, pubapi.CapAccounts, pubapi.CapGroups, pubapi.CapSettings},
				InstanceID:   inst.ID, Hostname: hostname,
				InferenceURL: InferenceURL(cfg.PublicURL, infAddr), InferenceListen: infAddr,
				Build: bi.Build, Plugins: plugins.Builds(),
			}
		},
		Version: func() pubapi.ControlVersion {
			return pubapi.ControlVersion{
				Protocol: pubapi.ControlProtocol, Version: bi.Version, APIVersion: pubapi.Version, Build: bi.Build,
				InstanceID: inst.ID, Listen: infAddr, AdminListen: admAddr, StartedAt: started,
				AdminHeaders: a.Headers.Len(), GoVersion: bi.GoVersion, ProcessID: os.Getpid(), ControlSocket: cfg.ControlSocket,
			}
		},
	}

	infMux := http.NewServeMux()
	infMux.HandleFunc("GET /healthz", srv.HealthHandler())
	gw.Register(infMux)
	if opts.InferenceRoutes != nil {
		opts.InferenceRoutes(infMux)
	}
	infMux.Handle("/", inferenceFallback(a))

	servers := []*named{
		{name: "inference", ln: infLn, srv: newHTTPServer(infMux, log)},
		{name: "admin", ln: admLn, srv: newHTTPServer(srv.AdminHandler(), log)},
		{name: "control", ln: ctlLn, srv: newHTTPServer(srv.ControlHandler(), log)},
	}

	if err := dir.WriteRuntime(store.Runtime{
		PID: os.Getpid(), BirdieVersion: bi.Version, APIVersion: pubapi.Version,
		Listen: infAddr, AdminListen: admAddr, ControlSocket: cfg.ControlSocket, StartedAt: started,
	}); err != nil {
		return err
	}
	defer dir.RemoveRuntime()

	log.Info("birdied started",
		"version", bi.Version, "build", bi.Build, "instance", inst.ID,
		"inference", infAddr, "admin", admAddr, "control", cfg.ControlSocket, "data", dir.Path())
	plugins.LogStartup()
	if cfg.PublicURL == "" && InferenceURL("", infAddr) == "" {
		log.Info("the inference plane listens on all addresses and --public-url is not set; clients must be told the address to use")
	}
	if a.Headers.Len() == 0 {
		log.Warn("no admin header yet: every admin request gets 401. Run `birdied admin-header add <device name>` to create the first one")
	}

	// 后台任务：模型列表每 6 小时刷新，模型目录每天更新；Daemon 退出时停止
	bgCtx, stopBG := context.WithCancel(context.Background())
	var bg sync.WaitGroup
	bg.Add(6)
	go func() { defer bg.Done(); ledger.RunRetention(bgCtx, sets.RetentionMonths) }()
	go func() { defer bg.Done(); providers.Run(bgCtx) }()
	go func() { defer bg.Done(); plugins.Run(bgCtx) }()
	go func() { defer bg.Done(); router.Affinity.Run(bgCtx) }() // 退出时写完 affinity.json
	go func() { defer bg.Done(); cat.Run(bgCtx) }()
	go func() {
		defer bg.Done()
		if err := ledger.Index(bgCtx); err != nil && bgCtx.Err() == nil {
			log.Error("usage index not built; /usage/summary stays unavailable", "err", err)
		}
	}()
	defer func() { stopBG(); bg.Wait() }()

	errc := make(chan error, len(servers))
	for _, s := range servers {
		go func() {
			if err := s.srv.Serve(s.ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- fmt.Errorf("%s plane: %w", s.name, err)
			}
		}()
	}
	if opts.Ready != nil {
		opts.Ready(Runtime{Listen: infAddr, AdminListen: admAddr, ControlSocket: cfg.ControlSocket, InstanceID: inst.ID})
	}

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down", "timeout", cfg.ShutdownTimeout.String())
	case runErr = <-errc:
		log.Error("a listener failed; shutting down", "err", runErr)
	}
	shutdown(servers, bus, cfg.ShutdownTimeout, log)
	log.Info("birdied stopped")
	return runErr
}

type named struct {
	name string
	ln   net.Listener
	srv  *http.Server
}

func newHTTPServer(h http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
}

// shutdown：先结束 SSE（它们不会自己结束），再停止接受新连接，等进行中的请求结束，
// 超时后中断剩下的连接。
func shutdown(servers []*named, bus *events.Bus, timeout time.Duration, log *slog.Logger) {
	bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.srv.Shutdown(ctx); err != nil {
				log.Warn("requests still running after the shutdown timeout; closing them", "plane", s.name)
				s.srv.Close()
			}
		}()
	}
	wg.Wait()
}

// catalogURL 把配置里的值转成 catalog 的 URL。空值（只有程序里直接构造 Config 时才会出现，
// 命令行总会给默认值）当作 off：测试忘了设也不会联网。
func catalogURL(u string) string {
	if u == "" || u == "off" {
		return catalog.Off
	}
	return u
}

// InferenceURL 是 GET /info 的 inferenceURL：设了 --public-url 就用它；没设时，监听的是
// 具体地址就返回它，监听通配地址（0.0.0.0、[::]）时没有可用的地址，返回空。
func InferenceURL(publicURL, listen string) string {
	if publicURL != "" {
		return publicURL
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	ip := net.ParseIP(host)
	if host == "" || (ip != nil && ip.IsUnspecified()) {
		return ""
	}
	return "http://" + net.JoinHostPort(host, port)
}
