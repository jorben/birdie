package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/agents"
	"github.com/jorben/birdie/internal/desktop/daemonctl"
	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/localhost"
	"github.com/jorben/birdie/internal/x/appdirs"
	"github.com/jorben/birdie/pkg/client"
)

// cleanupDeps 是不开界面卸载要用的东西（birdie-desktop --uninstall-cleanup，§5.6）。
type cleanupDeps struct {
	dirs    appdirs.Desktop
	store   *instances.Store
	secrets instances.Secrets
	local   *daemonctl.Local
	agents  *localhost.Service
}

// UninstallCleanup 是 birdie-desktop --uninstall-cleanup：和设置页里的卸载同一套步骤，不开界面，
// 保留 Daemon 的数据目录、不询问。Windows 的卸载程序在删文件之前调用它（NSIS 的 customUnInstall）。
// 返回进程的退出码。
func UninstallCleanup(stdout, stderr io.Writer) int {
	id := Current()
	dirs, ok := appdirs.DesktopDirs(runtime.GOOS, os.Getenv, id.Dev)
	if !ok {
		fmt.Fprintln(stderr, "birdie-desktop: cannot find the home directory")
		return 1
	}
	home, _ := os.UserHomeDir()
	daemonData := appdirs.Daemon(runtime.GOOS, os.Getenv, id.Dev)
	d := cleanupDeps{dirs: dirs}
	var err error
	if d.store, err = instances.Open(filepath.Join(dirs.Data, "instances.json")); err != nil {
		fmt.Fprintln(stderr, "birdie-desktop:", err)
		return 1
	}
	d.secrets, _ = instances.OpenSecrets(id.BundleID, filepath.Join(dirs.Data, "admin-headers.secret"), id.Dev)
	d.local = &daemonctl.Local{Manager: daemonctl.NewManager(home, filepath.Join(dirs.Logs, "service.log")),
		Service: id.Service, DataDir: daemonData, BinDir: dirs.Bin, Listen: id.Listen, AdminListen: id.AdminListen}
	m := localhost.New(agentdecl.SystemEnv(daemonData, dirs.Data), filepath.Join(dirs.Data, "agents"))
	if d.agents, err = localhost.NewService(m, agents.Builtin(), filepath.Join(dirs.Data, "agents")); err != nil {
		fmt.Fprintln(stderr, "birdie-desktop:", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	notRevoked, err := uninstallCleanup(ctx, d, true)
	for _, k := range notRevoked {
		fmt.Fprintf(stdout, "API key %s could not be revoked (the local daemon was offline)\n", k)
	}
	if err != nil {
		fmt.Fprintln(stderr, "birdie-desktop --uninstall-cleanup:", err)
		return 1
	}
	fmt.Fprintln(stdout, "birdie-desktop: agents restored, local daemon uninstalled, desktop data removed")
	return 0
}

// uninstallCleanup 是 §5.6 的四步：断开并还原所有接到本地实例的 Agent、吊销 key；停止并删除服务和
// bin/；按 keepData 保留或删除 Daemon 的数据目录；删除钥匙串条目和桌面端自己的数据。返回没能吊销的 key。
func uninstallCleanup(ctx context.Context, d cleanupDeps, keepData bool) ([]string, error) {
	var cl *client.Client
	in, registered := d.store.Local()
	if registered {
		if url, err := d.local.AdminURL(); err == nil {
			if v, err := d.secrets.Get(instances.SecretKey(in.ID)); err == nil {
				cl = client.New(url, in.Header, string(v))
				if _, err := cl.Info(ctx); err != nil {
					cl = nil // 连不上：只还原配置
				}
			}
		}
	}
	notRevoked, err := d.agents.DisconnectAll(ctx, cl)
	if err != nil {
		// 还原失败时停下：不能把 Agent 留在一个马上就不存在的网关上
		return notRevoked, fmt.Errorf("restore the agents: %w", err)
	}
	if err := d.local.Uninstall(ctx, !keepData); err != nil {
		return notRevoked, err
	}
	var errs []error
	if registered {
		errs = append(errs, d.secrets.Delete(instances.SecretKey(in.ID)))
	}
	for _, dir := range d.dirs.Roots() {
		if err := os.RemoveAll(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return notRevoked, errors.Join(errs...)
}

// isCleanupFlag 报告命令行是不是 --uninstall-cleanup。
func isCleanupFlag(args []string) bool {
	return len(args) == 1 && strings.TrimLeft(args[0], "-") == "uninstall-cleanup"
}

// IsCleanup 是 cmd/birdie-desktop 用的：命令行是 --uninstall-cleanup。
func IsCleanup(args []string) bool { return isCleanupFlag(args) }
