package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/daemonctl"
	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/localhost"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/internal/x/appdirs"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

const cleanupAgent = `{
  "schema": "birdie.agent/v0", "id": "fake-cli", "name": "Fake CLI", "protocol": "chat",
  "detect": {"dir": ["~/.fake"]}, "connect": "config",
  "files": [{"path": "~/.fake/settings.json", "format": "json", "fields": [
    {"key": "baseUrl", "kind": "endpoint", "value": "{{endpoint}}"},
    {"key": "apiKey", "kind": "secret", "value": "{{apiKey}}"},
    {"key": "model", "kind": "model", "value": "{{model}}"}
  ]}]
}`

// --uninstall-cleanup（W10 的验收）：卸载后 Agent 配置全部还原、key 被吊销、服务和钥匙串条目被删、
// 桌面端自己的数据删掉，Daemon 的数据目录保留。
func TestUninstallCleanup(t *testing.T) {
	ctx := context.Background()
	daemonDir := testdaemon.ShortDir(t)
	d := testdaemon.Start(t, daemonDir)
	h, v := d.AdminHeader(t, "laptop")
	other, ov := d.AdminHeader(t, "other")
	admin := client.New(d.AdminURL(), other, ov)
	up := testdaemon.Upstream(t, "fast")
	if _, err := admin.CreateProvider(ctx, api.ProviderSpec{ID: "up", Endpoints: api.Endpoints{Chat: up.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-0123456789"}}}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	// 和 Windows 一样：bin、logs 在另一个目录（Local）下面，卸载后它也要删掉
	dirs := appdirs.Desktop{Data: filepath.Join(root, "data"), Bin: filepath.Join(root, "local", "bin"),
		Logs: filepath.Join(root, "local", "logs"), Local: filepath.Join(root, "local")}
	for _, dd := range dirs.All() {
		os.MkdirAll(dd, 0o700)
	}
	home := t.TempDir()
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	userCfg := filepath.Join(home, ".fake", "settings.json")
	os.MkdirAll(filepath.Dir(userCfg), 0o755)
	os.WriteFile(userCfg, []byte("{\"theme\": \"dark\"}\n"), 0o644)

	store, _ := instances.Open(filepath.Join(dirs.Data, "instances.json"))
	in, err := store.Put(instances.Instance{Kind: instances.KindLocal, Name: "local", Header: h, Device: "laptop", DataDir: daemonDir})
	if err != nil {
		t.Fatal(err)
	}
	secrets := &instances.FileSecrets{Path: filepath.Join(dirs.Data, "admin-headers.secret")}
	secrets.Set(instances.SecretKey(in.ID), []byte(v))
	env := agentdecl.Env{Home: home, GOOS: runtime.GOOS, Getenv: func(string) string { return "" }}
	m := localhost.New(env, filepath.Join(dirs.Data, "agents"))
	svc, err := localhost.NewService(m, [][]byte{[]byte(cleanupAgent)}, filepath.Join(dirs.Data, "agents"))
	if err != nil {
		t.Fatal(err)
	}
	cl := client.New(d.AdminURL(), h, v)
	if _, err := svc.Connect(ctx, cl, "fake-cli", "up/fast"); err != nil {
		t.Fatal(err)
	}
	// 服务管理器里什么都没装（真的装服务由 daemonctl 的测试覆盖）；Local 指向这个测试用的 Daemon
	local := &daemonctl.Local{Manager: daemonctl.NewManager(home, filepath.Join(dirs.Logs, "service.log")),
		Service: "io.github.jorben.birdie.cleanuptest.daemon", DataDir: daemonDir, BinDir: dirs.Bin}
	notRevoked, err := uninstallCleanup(ctx, cleanupDeps{dirs: dirs, store: store, secrets: secrets, local: local, agents: svc}, true)
	if err != nil || len(notRevoked) != 0 {
		t.Fatalf("cleanup: %v %v", notRevoked, err)
	}
	if b, _ := os.ReadFile(userCfg); string(b) != "{\"theme\": \"dark\"}\n" {
		t.Fatalf("agent config not restored: %s", b)
	}
	keys, _ := admin.Keys(ctx)
	for _, k := range keys {
		if k.Name == "fake-cli" {
			t.Fatal("the agent's key was not revoked")
		}
	}
	for _, dd := range append(dirs.All(), dirs.Local) {
		if _, err := os.Stat(dd); !os.IsNotExist(err) {
			t.Errorf("%s left", dd)
		}
	}
	if _, err := os.Stat(filepath.Join(daemonDir, "instance.json")); err != nil {
		t.Errorf("the daemon's data was not kept: %v", err)
	}
	if !IsCleanup([]string{"--uninstall-cleanup"}) || IsCleanup([]string{"--check-agent", "x"}) {
		t.Error("IsCleanup")
	}
}
