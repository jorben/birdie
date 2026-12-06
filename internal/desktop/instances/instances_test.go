package instances

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/desktop/daemonctl"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instances.json")
	s, err := Open(path)
	if err != nil || len(s.List()) != 0 {
		t.Fatalf("empty: %v %v", s.List(), err)
	}
	in, err := s.Put(Instance{Name: "local", Kind: KindLocal, AdminURL: "http://127.0.0.1:3526", Header: "X-Birdie-Admin-Key", Device: "laptop"})
	if err != nil || !strings.HasPrefix(in.ID, "in_") {
		t.Fatalf("put: %+v %v", in, err)
	}
	if _, err := s.Put(Instance{Name: "again", Kind: KindLocal}); err == nil {
		t.Fatal("a second local instance")
	}
	if _, err := s.Put(Instance{Name: "x", Kind: "nope"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	in.AdminURL = "http://127.0.0.1:4000"
	if _, err := s.Put(in); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi.Mode(), err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s2.Local(); !ok || got != in {
		t.Fatalf("reread: %+v", got)
	}
	if err := s2.Remove(in.ID); err != nil || len(s2.List()) != 0 {
		t.Fatalf("remove: %v", err)
	}
	// 读不出来时报错，不当作“没有实例”；比桌面端新的格式也一样
	bad := filepath.Join(t.TempDir(), "instances.json")
	os.WriteFile(bad, []byte("{garbage"), 0o600)
	if _, err := Open(bad); err == nil {
		t.Fatal("unreadable file opened as empty")
	}
	os.WriteFile(bad, []byte(`{"version": 99, "instances": []}`), 0o600)
	if _, err := Open(bad); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("newer format: %v", err)
	}
}

func TestFileSecrets(t *testing.T) {
	f := &FileSecrets{Path: filepath.Join(t.TempDir(), "secrets")}
	if _, err := f.Get("a/admin-header"); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("empty: %v", err)
	}
	value := []byte("v-ewqxcsjpanzirbclvgagxd = \n ünïcode")
	if err := f.Set("a/admin-header", value); err != nil {
		t.Fatal(err)
	}
	if err := f.Set("b/admin-header", []byte("other")); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Get("a/admin-header"); err != nil || string(got) != string(value) {
		t.Fatalf("get: %q %v", got, err)
	}
	if fi, err := os.Stat(f.Path); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi.Mode(), err)
	}
	if b, _ := os.ReadFile(f.Path); strings.Contains(string(b), "ewqxcsjpanzirbclvgagxd") {
		t.Fatal("stored in the clear")
	}
	if err := f.Delete("a/admin-header"); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete("a/admin-header"); err != nil {
		t.Fatal("deleting twice")
	}
	if _, err := f.Get("a/admin-header"); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("after delete: %v", err)
	}
	if got, _ := f.Get("b/admin-header"); string(got) != "other" {
		t.Fatalf("the other entry: %q", got)
	}
	if err := f.Set("bad=key", nil); err == nil {
		t.Fatal("key with =")
	}
}

// recorder 收集 Conn 的状态和事件（在 Conn 的 goroutine 上调用）。
type recorder struct {
	mu     sync.Mutex
	states []State
	events []api.Event
}

func (r *recorder) state(s State)     { r.mu.Lock(); r.states = append(r.states, s); r.mu.Unlock() }
func (r *recorder) event(e api.Event) { r.mu.Lock(); r.events = append(r.events, e); r.mu.Unlock() }

// waitFor 等 cond 成立，最多 15 秒。
func (r *recorder) waitFor(t *testing.T, what string, cond func(states []State, events []api.Event) bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		r.mu.Lock()
		ok := cond(r.states, r.events)
		states := append([]State{}, r.states...)
		r.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			var got []string
			for _, s := range states {
				got = append(got, string(s.Status)+" "+errText(s.Err))
			}
			t.Fatalf("waiting for %s; states: %q", what, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func last(states []State) Status {
	if len(states) == 0 {
		return ""
	}
	return states[len(states)-1].Status
}

func countType(events []api.Event, typ string) int {
	n := 0
	for _, e := range events {
		if e.Type == typ {
			n++
		}
	}
	return n
}

// localSetup 是本地实例的连接方式：地址每次从 runtime.json 读，401 和钥匙串里没有值时
// 经控制 socket rotate。
func localSetup(t *testing.T, dir string, secrets Secrets, rec *recorder, apiVersion string) *Conn {
	t.Helper()
	bd := daemonctl.Birdied{Bin: testdaemon.Bin(t), DataDir: dir}
	in := Instance{ID: "in_test", Name: "local", Kind: KindLocal, Header: "X-Birdie-Admin-Key", Device: "laptop"}
	return NewConn(Options{
		Instance: in, Secrets: secrets, APIVersion: apiVersion,
		AdminURL: func() (string, error) {
			rt, err := testdaemon.ReadRuntime(dir)
			if err != nil {
				return "", err
			}
			return "http://" + rt.AdminListen, nil
		},
		Rotate: func(ctx context.Context) (api.AdminHeaderSecret, error) {
			return bd.EnsureAdminHeader(ctx, in.Device)
		},
		OnState: rec.state, OnEvent: rec.event,
	})
}

// W3 的验收：真实的 birdied 重启后 SSE 自动恢复并 resync；管理 header 在钥匙串里的值被删后
// 自动 rotate 并恢复；事件照常推过来。
func TestConnRealDaemon(t *testing.T) {
	dir := testdaemon.ShortDir(t)
	d := testdaemon.Start(t, dir)
	secrets := &FileSecrets{Path: filepath.Join(t.TempDir(), "secrets")}
	rec := &recorder{}
	conn := localSetup(t, dir, secrets, rec, api.Version)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go conn.Run(ctx)

	// 钥匙串里没有值：第一次连接就经控制 socket 生成一组（add），然后在线，并收到第一次的 resync
	rec.waitFor(t, "online", func(s []State, e []api.Event) bool {
		return last(s) == StatusOnline && countType(e, api.EventResync) == 1
	})
	if v, err := secrets.Get(SecretKey("in_test")); err != nil || len(v) < 16 {
		t.Fatalf("admin header not stored: %v", err)
	}
	if info := conn.State().Info; info == nil || info.APIVersion != api.Version || info.AdminGroup.Name != "laptop" {
		t.Fatalf("info: %+v", info)
	}

	// 管理 API 的改动推过来
	if _, err := conn.Client().IssueKey(ctx, api.KeyCreate{Name: "agent"}); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, "config.changed", func(s []State, e []api.Event) bool { return countType(e, api.EventConfigChanged) >= 1 })

	// Daemon 重启（换了端口）：离线，然后自动恢复，并 resync（上一个进程的事件补不上）
	d.Stop()
	rec.waitFor(t, "offline", func(s []State, e []api.Event) bool { return last(s) == StatusOffline })
	testdaemon.Start(t, dir)
	rec.waitFor(t, "online again with a resync", func(s []State, e []api.Event) bool {
		return last(s) == StatusOnline && countType(e, api.EventResync) == 2
	})

	// 钥匙串里的值被删：自动 rotate（这一组已经存在），恢复在线
	if err := secrets.Delete(SecretKey("in_test")); err != nil {
		t.Fatal(err)
	}
	old := conn.Client()
	cancel()
	rec2 := &recorder{}
	conn2 := localSetup(t, dir, secrets, rec2, api.Version)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go conn2.Run(ctx2)
	rec2.waitFor(t, "online after the stored value went missing", func(s []State, e []api.Event) bool { return last(s) == StatusOnline })
	if _, err := old.Info(ctx2); err == nil {
		t.Fatal("the old admin header still works after rotate")
	}

	// 值还在钥匙串里，但已经失效（另一个地方 rotate 了）：401，自动 rotate 后恢复
	other := daemonctl.Birdied{Bin: testdaemon.Bin(t), DataDir: dir}
	if _, err := other.RotateAdminHeader(ctx2, "laptop"); err != nil {
		t.Fatal(err)
	}
	cancel2()
	rec3 := &recorder{}
	conn3 := localSetup(t, dir, secrets, rec3, api.Version)
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	go conn3.Run(ctx3)
	rec3.waitFor(t, "online after a 401", func(s []State, e []api.Event) bool { return last(s) == StatusOnline })
	if _, err := conn3.Client().Keys(ctx3); err != nil {
		t.Fatalf("requests after rotate: %v", err)
	}
}

// apiVersion 和桌面端要求的不一致：incompatible，带上实例的信息（页面只显示升级提示）。
func TestConnIncompatible(t *testing.T) {
	dir := testdaemon.ShortDir(t)
	testdaemon.Start(t, dir)
	rec := &recorder{}
	conn := localSetup(t, dir, &FileSecrets{Path: filepath.Join(t.TempDir(), "s")}, rec, "9.0")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go conn.Run(ctx)
	rec.waitFor(t, "incompatible", func(s []State, e []api.Event) bool { return last(s) == StatusIncompatible })
	st := conn.State()
	var inc *ErrIncompatible
	if !errors.As(st.Err, &inc) || inc.Have != api.Version || inc.Want != "9.0" || st.Info == nil {
		t.Fatalf("state: %+v", st)
	}
	if conn.Client() != nil {
		t.Fatal("a client for an incompatible instance")
	}
}

// 远端实例（没有 Rotate）遇到 401：unauthorized，不会自己恢复。
func TestConnUnauthorizedWithoutRotate(t *testing.T) {
	dir := testdaemon.ShortDir(t)
	d := testdaemon.Start(t, dir)
	secrets := &FileSecrets{Path: filepath.Join(t.TempDir(), "s")}
	if err := secrets.Set(SecretKey("in_r"), []byte("not-the-right-value-at-all")); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	conn := NewConn(Options{
		Instance: Instance{ID: "in_r", Kind: KindRemote, AdminURL: d.AdminURL(), Header: "X-Birdie-Admin-Key"},
		Secrets:  secrets, APIVersion: api.Version,
		OnState: rec.state,
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go conn.Run(ctx)
	rec.waitFor(t, "unauthorized", func(s []State, e []api.Event) bool { return last(s) == StatusUnauthorized })
}

// 事件流一直没有数据（连 ping 也没有）超过 PingTimeout：当作断线并重连。
func TestConnPingTimeout(t *testing.T) {
	dir := testdaemon.ShortDir(t)
	testdaemon.Start(t, dir)
	rec := &recorder{}
	conn := localSetup(t, dir, &FileSecrets{Path: filepath.Join(t.TempDir(), "s")}, rec, api.Version)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go conn.Run(ctx)
	rec.waitFor(t, "online", func(s []State, e []api.Event) bool { return last(s) == StatusOnline })
	// Daemon 15 秒才 ping 一次：把上限改短，下一条事件之后 300 毫秒没有动静就超时
	conn.mu.Lock()
	conn.o.PingTimeout = 300 * time.Millisecond
	conn.mu.Unlock()
	// 先收到一条带 id 的事件，重连时才能请 Daemon 补发；一条都没收到过的话只能 resync
	if _, err := conn.Client().IssueKey(ctx, api.KeyCreate{Name: "agent"}); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, "offline after the ping timeout", func(s []State, e []api.Event) bool {
		return countType(e, api.EventConfigChanged) == 1 && slices.ContainsFunc(s, func(st State) bool { return st.Status == StatusOffline })
	})
	// 断线期间（重连前至少等 backoffMin）发生的事件，重连后补发
	conn.mu.Lock()
	conn.o.PingTimeout = 45 * time.Second
	conn.mu.Unlock()
	if _, err := conn.Client().IssueKey(ctx, api.KeyCreate{Name: "while-away"}); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, "online again", func(s []State, e []api.Event) bool { return last(s) == StatusOnline })
	// 同一个 Daemon 重连时带 Last-Event-ID，补发错过的事件，不再 resync
	rec.waitFor(t, "the event missed while away", func(s []State, e []api.Event) bool { return countType(e, api.EventConfigChanged) >= 2 })
	rec.mu.Lock()
	resyncs := countType(rec.events, api.EventResync)
	rec.mu.Unlock()
	if resyncs != 1 {
		t.Fatalf("%d resyncs after reconnecting to the same daemon", resyncs)
	}
}
