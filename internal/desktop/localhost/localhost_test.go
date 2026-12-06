package localhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
	"github.com/jorben/birdie/pkg/edit"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// fakeDecl 是测试专用的假 Agent：一个 JSONC 配置（地址、key、主模型和跟随它的次要字段、模型列表、固定值）
// 加一个 TOML 配置。只有声明，没有 Go 代码。
const fakeDecl = `{
  "schema": "birdie.agent/v0", "id": "fake-cli", "name": "Fake CLI", "protocol": "chat",
  "detect": {"bin": ["fake-cli"], "dir": ["~/.fake"]}, "connect": "config",
  "files": [
    {"path": "~/.fake/settings.json", "format": "jsonc", "dirEnv": ["FAKE_HOME"], "fields": [
      {"key": "env.BASE_URL", "kind": "endpoint", "value": "{{origin}}"},
      {"key": "env.TOKEN", "kind": "secret", "value": "{{apiKey}}"},
      {"key": "env.MODEL", "kind": "model", "value": "{{model}}"},
      {"key": "env.SMALL", "kind": "model", "value": "{{model}}", "follows": "env.MODEL"},
      {"key": "provider.birdie.models", "kind": "modelList", "shape": "map", "each": {"name": "{{model.name}}"}},
      {"key": "provider.birdie.npm", "kind": "fixed", "value": "@ai-sdk/openai-compatible"}
    ]},
    {"path": "~/.fake/config.toml", "format": "toml", "fields": [
      {"key": "model_providers.birdie.base_url", "kind": "endpoint", "value": "{{endpoint}}"},
      {"key": "model", "kind": "model", "value": "{{model}}", "follows": "env.MODEL"}
    ]}
  ],
  "notice": "restart"
}`

type fixture struct {
	t     *testing.T
	d     *testdaemon.Daemon
	dir   string
	cl    *client.Client
	m     *Manager
	a     *agentdecl.Agent
	env   agentdecl.Env
	json  string
	toml  string
	hname string
	hval  string
}

func setup(t *testing.T, builtin bool) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: testdaemon.ShortDir(t)}
	f.d = testdaemon.Start(t, f.dir)
	f.hname, f.hval = f.d.AdminHeader(t, "laptop")
	f.cl = client.New(f.d.AdminURL(), f.hname, f.hval)
	up := testdaemon.Upstream(t, "fast", "slow")
	if _, err := f.cl.CreateProvider(context.Background(), api.ProviderSpec{ID: "up", Endpoints: api.Endpoints{Chat: up.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-up-qwertyuiop"}}}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	vars := map[string]string{}
	f.env = agentdecl.Env{Home: home, GOOS: runtime.GOOS, Getenv: func(k string) string { return vars[k] }}
	agents, problems, err := agentdecl.Load(f.env, nil, "", nil)
	if err != nil || len(problems) > 0 || len(agents) != 0 {
		t.Fatal(err, problems)
	}
	if builtin {
		agents, _, err = agentdecl.Load(f.env, [][]byte{[]byte(fakeDecl)}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		dir := filepath.Join(home, "agents")
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "fake.agent.json"), []byte(fakeDecl), 0o600)
		conf, _ := agentdecl.OpenConfirmations(filepath.Join(dir, "confirmed.json"))
		agents, _, err = agentdecl.Load(f.env, nil, dir, conf)
		if err != nil {
			t.Fatal(err)
		}
		if agents[0].Confirmed {
			t.Fatal("confirmed before the owner confirmed it")
		}
		if _, err := New(f.env, t.TempDir()).Connect(context.Background(), f.cl, agents[0], "up/fast"); err == nil {
			t.Fatal("connected an unconfirmed declaration")
		}
		conf.Confirm("fake-cli", agents[0].Hash)
		agents, _, _ = agentdecl.Load(f.env, nil, dir, conf)
	}
	f.a = agents[0]
	f.m = New(f.env, filepath.Join(home, "desktop", "agents"))
	f.m.InstanceID = "in_test"
	f.json = filepath.Join(home, ".fake", "settings.json")
	f.toml = filepath.Join(home, ".fake", "config.toml")
	return f
}

func (f *fixture) read(p string) string {
	f.t.Helper()
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal(err)
	}
	return string(b)
}

func (f *fixture) value(p, format, key string) string {
	f.t.Helper()
	raw, ok, err := agentdecl.Read(p, format, key)
	if err != nil {
		f.t.Fatal(err)
	}
	if !ok {
		return "<absent>"
	}
	return string(raw)
}

func (f *fixture) keys(name string) []api.Key {
	f.t.Helper()
	all, err := f.cl.Keys(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(k api.Key) bool { return k.Name != name })
}

func (f *fixture) status() Status {
	f.t.Helper()
	ctx := context.Background()
	info, err := f.cl.Info(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	list, _ := f.cl.Models(ctx)
	keys, _ := f.cl.Keys(ctx)
	return f.m.Check(f.a, true, &info, list, keys)
}

const userJSON = "\xef\xbb\xbf{\r\n  // my settings\r\n  \"env\": {\"TOKEN\": \"sk-vendor-own-0123456789\", \"OTHER\": \"1\"},\r\n  \"theme\": \"dark\",\r\n}\r\n"

// 期间没人动过：断开后逐字节等于接入前，接入前不存在的文件删掉；key 被吊销（§7.1、§9 的“还原”一行）。
func TestConnectDisconnectExact(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	os.MkdirAll(filepath.Dir(f.json), 0o755)
	os.WriteFile(f.json, []byte(userJSON), 0o644)
	// 已经有一个同名的旧 key（重装留下的孤儿）：接入后被清掉
	old, err := f.cl.IssueKey(ctx, api.KeyCreate{Name: "fake-cli"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.m.Connect(ctx, f.cl, f.a, "up/fast")
	if err != nil {
		t.Fatal(err)
	}
	if res.Notice != NoticeRestart {
		t.Errorf("notice %q", res.Notice)
	}
	if ks := f.keys("fake-cli"); len(ks) != 1 || ks[0].ID == old.ID || ks[0].ID != res.KeyID {
		t.Fatalf("keys after connect: %+v", ks)
	}
	got := f.read(f.json)
	for _, want := range []string{"// my settings", "\"theme\": \"dark\"", "\"OTHER\": \"1\"", "\r\n", f.d.InferenceURL(), "\"up/fast\"", "@ai-sdk/openai-compatible", "\"up/slow\""} {
		if !strings.Contains(got, want) {
			t.Errorf("settings.json lacks %q:\n%s", want, got)
		}
	}
	if !strings.HasPrefix(got, "\xef\xbb\xbf") || strings.Contains(got, "sk-vendor-own") {
		t.Errorf("BOM or the vendor key:\n%s", got)
	}
	if v := f.value(f.toml, "toml", "model_providers.birdie.base_url"); v != `"`+f.d.InferenceURL()+`/v1"` {
		t.Errorf("toml endpoint %s", v)
	}
	if st := f.status(); !st.Connected || st.Drift != DriftNone || st.Model != "up/fast" || !st.LastUsedAt.IsZero() {
		t.Fatalf("status after connect: %+v", st)
	}
	// 换模型：只动模型字段，key 不换
	if _, err := f.m.ChangeModel(ctx, f.cl, f.a, "up/slow"); err != nil {
		t.Fatal(err)
	}
	for p, k := range map[string][2]string{f.json: {"jsonc", "env.MODEL"}, f.toml: {"toml", "model"}} {
		if v := f.value(p, k[0], k[1]); v != `"up/slow"` {
			t.Errorf("%s %s after change: %s", filepath.Base(p), k[1], v)
		}
	}
	if v := f.value(f.json, "jsonc", "env.SMALL"); v != `"up/slow"` {
		t.Errorf("the following field: %s", v)
	}
	if ks := f.keys("fake-cli"); len(ks) != 1 || ks[0].ID != res.KeyID {
		t.Fatalf("key changed with the model: %+v", ks)
	}
	if _, err := f.m.ChangeModel(ctx, f.cl, f.a, "up/none"); !errors.Is(err, ErrUnknownModel) {
		t.Fatalf("unknown model: %v", err)
	}
	if st := f.status(); st.Drift != DriftNone || st.Model != "up/slow" {
		t.Fatalf("status after change: %+v", st)
	}
	dr, err := f.m.Disconnect(ctx, f.cl, f.a)
	if err != nil {
		t.Fatal(err)
	}
	if !dr.Restored || dr.KeyNotRevoked != "" {
		t.Fatalf("disconnect: %+v", dr)
	}
	if got := f.read(f.json); got != userJSON {
		t.Errorf("not byte for byte:\n%q\nwant\n%q", got, userJSON)
	}
	if _, err := os.Stat(f.toml); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("config.toml did not exist before, still there: %v", err)
	}
	if ks := f.keys("fake-cli"); len(ks) != 0 {
		t.Fatalf("key not revoked: %+v", ks)
	}
	if st := f.status(); st.Connected {
		t.Fatalf("still connected: %+v", st)
	}
	if _, err := f.m.Disconnect(ctx, f.cl, f.a); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("disconnecting twice: %v", err)
	}
}

// 期间被改过（加了别的键、改了格式）：断开后只少了 birdie 的键，别的改动都在，文件不删；
// 用户自己的密钥按 stash 放回去。
func TestDisconnectAfterChanges(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	os.MkdirAll(filepath.Dir(f.json), 0o755)
	os.WriteFile(f.json, []byte(userJSON), 0o644)
	if _, err := f.m.Connect(ctx, f.cl, f.a, "up/fast"); err != nil {
		t.Fatal(err)
	}
	if err := edit.SetJSON(f.json, edit.KV{Path: "added", Value: "by the user"}); err != nil {
		t.Fatal(err)
	}
	if err := edit.SetTOMLTop(f.toml, edit.KV{Path: "approval", Value: "never"}); err != nil {
		t.Fatal(err)
	}
	dr, err := f.m.Disconnect(ctx, f.cl, f.a)
	if err != nil {
		t.Fatal(err)
	}
	if dr.Restored {
		t.Fatal("reported an exact restore of a changed file")
	}
	for k, want := range map[string]string{"added": `"by the user"`, "theme": `"dark"`, "env.OTHER": `"1"`, "env.TOKEN": `"sk-vendor-own-0123456789"`,
		"env.BASE_URL": "<absent>", "env.MODEL": "<absent>", "env.SMALL": "<absent>", "provider": "<absent>"} {
		if got := f.value(f.json, "jsonc", k); got != want {
			t.Errorf("settings.json %s = %s, want %s", k, got, want)
		}
	}
	if got := f.read(f.json); !strings.Contains(got, "// my settings") {
		t.Errorf("comment lost:\n%s", got)
	}
	for k, want := range map[string]string{"approval": `"never"`, "model": "<absent>", "model_providers": "<absent>"} {
		if got := f.value(f.toml, "toml", k); got != want {
			t.Errorf("config.toml %s = %s, want %s", k, got, want)
		}
	}
}

// 漂移：没动过时没有；地址被换成别的是 replaced；key 被删是 unwired；key 被吊销是 unreachable。
func TestDrift(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	res, err := f.m.Connect(ctx, f.cl, f.a, "up/fast")
	if err != nil {
		t.Fatal(err)
	}
	snap := f.read(f.json)
	edit.SetJSON(f.json, edit.KV{Path: "env.BASE_URL", Value: "https://api.vendor.example"})
	if st := f.status(); st.Drift != DriftReplaced || !slices.Contains(st.Keys, "env.BASE_URL") {
		t.Fatalf("replaced: %+v", st)
	}
	os.WriteFile(f.json, []byte(snap), 0o644)
	edit.DelJSON(f.json, "env.TOKEN")
	if st := f.status(); st.Drift != DriftUnwired || !slices.Contains(st.Keys, "env.TOKEN") {
		t.Fatalf("unwired: %+v", st)
	}
	os.WriteFile(f.json, []byte(snap), 0o644)
	if st := f.status(); st.Drift != DriftNone {
		t.Fatalf("back: %+v", st)
	}
	// 一次推理请求之后 lastUsedAt 有值（接入生效了，§7.3）
	var token string
	json.Unmarshal([]byte(f.value(f.json, "jsonc", "env.TOKEN")), &token)
	req, _ := http.NewRequest(http.MethodPost, f.d.InferenceURL()+"/v1/chat/completions", strings.NewReader(`{"model":"up/fast","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+token)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 200 {
		t.Fatalf("inference with the agent's key: %v %v", resp, err)
	}
	if st := f.status(); st.LastUsedAt.IsZero() {
		t.Fatalf("lastUsedAt after a request: %+v", st)
	}
	if st := f.m.Check(f.a, false, nil, nil, nil); st.Drift != DriftUnreachable {
		t.Fatalf("instance offline: %+v", st)
	}
	if _, err := f.cl.RevokeKey(ctx, res.KeyID); err != nil {
		t.Fatal(err)
	}
	if st := f.status(); st.Drift != DriftUnreachable {
		t.Fatalf("key revoked: %+v", st)
	}
	os.WriteFile(f.json, []byte("{ broken"), 0o644)
	if st := f.status(); st.Drift != DriftUnknown || st.Err == nil {
		t.Fatalf("unreadable: %+v", st)
	}
	if _, err := f.m.Disconnect(ctx, f.cl, f.a); err == nil {
		t.Fatal("disconnect wrote into a broken file")
	}
	if f.read(f.json) != "{ broken" {
		t.Fatal("the broken file was changed")
	}
}

// 写配置失败时 Agent 配置保持不变，已签发的新 key 立即吊销（§7.3）。
func TestConnectFailureRevokesKey(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	os.MkdirAll(filepath.Dir(f.json), 0o755)
	os.WriteFile(f.json, []byte(userJSON), 0o644)
	// config.toml 的位置是一个目录：第二个文件写不进去
	os.MkdirAll(f.toml, 0o755)
	if _, err := f.m.Connect(ctx, f.cl, f.a, "up/fast"); err == nil {
		t.Fatal("connected with an unwritable file")
	}
	if got := f.read(f.json); got != userJSON {
		t.Errorf("settings.json changed by a failed connect:\n%s", got)
	}
	if ks := f.keys("fake-cli"); len(ks) != 0 {
		t.Fatalf("the new key survived a failed connect: %+v", ks)
	}
	if st := f.status(); st.Connected {
		t.Fatalf("connected after a failure: %+v", st)
	}
}

// stash.json 读不出来时拒绝断开，Agent 的配置不动（§4.3）。
func TestUnreadableStashRefusesDisconnect(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	if _, err := f.m.Connect(ctx, f.cl, f.a, "up/fast"); err != nil {
		t.Fatal(err)
	}
	before := f.read(f.json)
	for _, p := range []string{f.m.st.stashPath, f.m.st.stashPath + ".bak"} {
		os.WriteFile(p, []byte("garbage"), 0o600)
	}
	if err := f.m.StashReadable(); !errors.Is(err, ErrStateUnreadable) {
		t.Fatalf("StashReadable: %v", err)
	}
	if _, err := f.m.Disconnect(ctx, f.cl, f.a); !errors.Is(err, ErrStateUnreadable) {
		t.Fatalf("disconnect with an unreadable stash: %v", err)
	}
	if f.read(f.json) != before {
		t.Fatal("the config changed")
	}
	if fi, err := os.Stat(f.m.st.appliedPath); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("applied.json mode: %v", err)
	}
}

// 本地 Daemon 换端口后，已接入的 Agent 是 moved，同步后地址改到新的，key 和模型不动；
// 模型列表变了时重新生成，不算漂移。
func TestSyncEndpointAndModels(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	res, err := f.m.Connect(ctx, f.cl, f.a, "up/fast")
	if err != nil {
		t.Fatal(err)
	}
	oldURL := f.d.InferenceURL()
	f.d.Stop()
	f.d = testdaemon.Start(t, f.dir)
	f.cl = client.New(f.d.AdminURL(), f.hname, f.hval)
	if f.d.InferenceURL() == oldURL {
		t.Skip("the daemon came back on the same port")
	}
	if st := f.status(); st.Drift != DriftMoved {
		t.Fatalf("after the port changed: %+v", st)
	}
	if moved, err := f.m.SyncEndpoint(ctx, f.cl, f.a); err != nil || !moved {
		t.Fatalf("sync endpoint: %v %v", moved, err)
	}
	if v := f.value(f.json, "jsonc", "env.BASE_URL"); v != `"`+f.d.InferenceURL()+`"` {
		t.Errorf("endpoint after sync: %s", v)
	}
	if v := f.value(f.toml, "toml", "model_providers.birdie.base_url"); v != `"`+f.d.InferenceURL()+`/v1"` {
		t.Errorf("toml endpoint after sync: %s", v)
	}
	if st := f.status(); st.Drift != DriftNone || st.Model != "up/fast" {
		t.Fatalf("after sync: %+v", st)
	}
	if ks := f.keys("fake-cli"); len(ks) != 1 || ks[0].ID != res.KeyID {
		t.Fatalf("key changed by the sync: %+v", ks)
	}
	// 新加一个 provider：模型列表多了它的模型
	up2 := testdaemon.Upstream(t, "big")
	if _, err := f.cl.CreateProvider(ctx, api.ProviderSpec{ID: "two", Endpoints: api.Endpoints{Chat: up2.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-two-asdfghjkl"}}}); err != nil {
		t.Fatal(err)
	}
	if changed, err := f.m.SyncModels(ctx, f.cl, f.a); err != nil || !changed {
		t.Fatalf("sync models: %v %v", changed, err)
	}
	if v := f.value(f.json, "jsonc", "provider.birdie.models"); !strings.Contains(v, "two/big") {
		t.Errorf("model list after sync: %s", v)
	}
	if changed, _ := f.m.SyncModels(ctx, f.cl, f.a); changed {
		t.Error("synced again with nothing new")
	}
	if st := f.status(); st.Drift != DriftNone {
		t.Fatalf("a model list sync counted as drift: %+v", st)
	}
	// 主模型没了：标出来，不自动换
	if err := f.cl.DeleteProvider(ctx, "up"); err != nil {
		t.Fatal(err)
	}
	if st := f.status(); !st.ModelMissing || st.Model != "up/fast" {
		t.Fatalf("primary model gone: %+v", st)
	}
	// 断开仍然还原到接入前（同步写过的也算 birdie 写的）
	if dr, err := f.m.Disconnect(ctx, f.cl, f.a); err != nil || !dr.Restored {
		t.Fatalf("disconnect after syncs: %+v %v", dr, err)
	}
	if _, err := os.Stat(f.json); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("settings.json did not exist before: %v", err)
	}
}

// 用户目录里的第三方声明：确认后像内置的一样接入、换模型、断开，它签发的 key 名带 ext- 前缀（§9）。
func TestExternalDeclaration(t *testing.T) {
	f := setup(t, false)
	ctx := context.Background()
	if _, err := f.m.Connect(ctx, f.cl, f.a, "up/fast"); err != nil {
		t.Fatal(err)
	}
	if ks := f.keys("ext-fake-cli"); len(ks) != 1 {
		t.Fatalf("keys: %+v", ks)
	}
	if ks := f.keys("fake-cli"); len(ks) != 0 {
		t.Fatalf("an external declaration took the built-in key name: %+v", ks)
	}
	if _, err := f.m.ChangeModel(ctx, f.cl, f.a, "up/slow"); err != nil {
		t.Fatal(err)
	}
	if dr, err := f.m.Disconnect(ctx, f.cl, f.a); err != nil || !dr.Restored {
		t.Fatalf("disconnect: %+v %v", dr, err)
	}
	if ks := f.keys("ext-fake-cli"); len(ks) != 0 {
		t.Fatal("key not revoked")
	}
}

// Daemon 离线时断开：配置照常还原，提示之后去删那个 key。
func TestDisconnectOffline(t *testing.T) {
	f := setup(t, true)
	ctx := context.Background()
	if _, err := f.m.Connect(ctx, f.cl, f.a, "up/fast"); err != nil {
		t.Fatal(err)
	}
	f.d.Stop()
	dr, err := f.m.Disconnect(ctx, f.cl, f.a)
	if err != nil {
		t.Fatal(err)
	}
	if dr.KeyNotRevoked != "fake-cli" || !dr.Restored {
		t.Fatalf("%+v", dr)
	}
}

// Agent 自己的变量指定的目录连同上一级都没了：不建回来（magpie 的 appdir.Gone）；默认目录照常新建。
func TestMissingDirHook(t *testing.T) {
	home := t.TempDir()
	gone := filepath.Join(home, "data", "fake")
	vars := map[string]string{"FAKE_HOME": gone}
	env := agentdecl.Env{Home: home, GOOS: runtime.GOOS, Getenv: func(k string) string { return vars[k] }}
	agents, _, err := agentdecl.Load(env, [][]byte{[]byte(fakeDecl)}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	edit.MissingDir = MissingDirHook(env, func() []*agentdecl.Agent { return agents })
	defer func() { edit.MissingDir = nil }()
	err = agentdecl.Write(filepath.Join(gone, "settings.json"), "jsonc", false, []agentdecl.KV{{Key: "a", Value: []byte(`1`)}})
	var ge *GoneError
	if !errors.As(err, &ge) || ge.Var != "FAKE_HOME" {
		t.Fatalf("write into a gone folder: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(gone)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("made the folder again")
	}
	if err := agentdecl.Write(filepath.Join(home, ".fake", "settings.json"), "jsonc", false, []agentdecl.KV{{Key: "a", Value: []byte(`1`)}}); err != nil {
		t.Fatalf("default folder: %v", err)
	}
}

func TestDetect(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	env := agentdecl.Env{Home: home, GOOS: runtime.GOOS, Getenv: func(k string) string {
		if k == "PATH" {
			return bin
		}
		return ""
	}}
	agents, _, _ := agentdecl.Load(env, [][]byte{[]byte(fakeDecl)}, "", nil)
	m := New(env, t.TempDir())
	if d := m.Detect(context.Background(), agents[0]); d.Installed {
		t.Fatalf("detected nothing: %+v", d)
	}
	os.MkdirAll(filepath.Join(home, ".fake"), 0o755)
	if d := m.Detect(context.Background(), agents[0]); !d.Installed || d.Bin != "" {
		t.Fatalf("by folder: %+v", d)
	}
	if runtime.GOOS == "windows" {
		return
	}
	os.WriteFile(filepath.Join(bin, "fake-cli"), []byte("#!/bin/sh\necho 'fake-cli 1.2.3'\n"), 0o755)
	if d := m.Detect(context.Background(), agents[0]); !d.Installed || d.Version != "fake-cli 1.2.3" {
		t.Fatalf("by binary: %+v", d)
	}
}
