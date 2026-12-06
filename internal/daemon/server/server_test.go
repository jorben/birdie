package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/control"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

func TestMain(m *testing.M) { testenv.Main(m) }

type daemon struct {
	rt      Runtime
	cfg     config.Config
	cancel  context.CancelFunc
	stopped chan struct{} // Run 返回后关闭
	err     error         // Run 的返回值，stopped 关闭后可读
}

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "bd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func start(t *testing.T, mut func(*config.Config), opts Options) *daemon {
	t.Helper()
	dir := shortDir(t)
	cfg := config.Config{
		Listen: "127.0.0.1:0", AdminListen: "127.0.0.1:0", DataDir: dir,
		ControlSocket: filepath.Join(dir, "birdied.sock"), CacheDir: filepath.Join(dir, "cache"), ShutdownTimeout: 5 * time.Second,
	}
	if mut != nil {
		mut(&cfg)
	}
	ready := make(chan Runtime, 1)
	opts.Ready = func(r Runtime) { ready <- r }
	ctx, cancel := context.WithCancel(context.Background())
	d := &daemon{cfg: cfg, cancel: cancel, stopped: make(chan struct{})}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() { d.err = Run(ctx, cfg, log, opts); close(d.stopped) }()
	select {
	case d.rt = <-ready:
	case <-d.stopped:
		t.Fatalf("Run: %v", d.err)
	case <-time.After(10 * time.Second):
		t.Fatal("not ready")
	}
	t.Cleanup(func() { d.stop(t) })
	return d
}

func (d *daemon) stop(t *testing.T) {
	t.Helper()
	d.cancel()
	select {
	case <-d.stopped:
		if d.err != nil {
			t.Errorf("Run returned %v", d.err)
		}
	case <-time.After(15 * time.Second):
		t.Error("Run didn't return")
	}
}

func (d *daemon) control() *control.Client { return control.NewClient(d.rt.ControlSocket) }

// addHeader 经控制 socket 生成一组管理 header，返回登录这组的客户端。
func (d *daemon) addHeader(t *testing.T, name string) (*client.Client, api.AdminHeaderSecret) {
	t.Helper()
	var s api.AdminHeaderSecret
	if err := d.control().Do(context.Background(), http.MethodPost, "/admin-headers", api.AdminHeaderCreate{Name: name}, &s); err != nil {
		t.Fatal(err)
	}
	return client.New("http://"+d.rt.AdminListen, s.Header, s.Value), s
}

func TestFirstHeaderThroughControlSocket(t *testing.T) {
	d := start(t, nil, Options{})
	ctx := context.Background()
	anon := client.New("http://"+d.rt.AdminListen, "", "")

	h, err := anon.Health(ctx)
	if err != nil || h.InstanceID != d.rt.InstanceID || h.Plane != api.PlaneAdmin {
		t.Fatalf("healthz %+v %v", h, err)
	}
	// 一组都没有时管理面一律 401，不存在的路径也一样
	for _, f := range []func() error{
		func() error { _, err := anon.Info(ctx); return err },
		func() error { _, err := anon.Keys(ctx); return err },
	} {
		if err := f(); !client.IsCode(err, api.CodeUnauthorized) {
			t.Fatalf("no header yet: %v", err)
		}
	}
	c, s := d.addHeader(t, "laptop")
	in, err := c.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if in.InstanceID != d.rt.InstanceID || in.AdminGroup.Name != "laptop" || in.AdminGroup.ID != s.ID ||
		in.APIVersion != api.Version || in.Build != api.BuildOfficial || in.InferenceURL != "http://"+d.rt.Listen {
		t.Fatalf("%+v", in)
	}
	wrong := client.New("http://"+d.rt.AdminListen, s.Header, s.Value+"x")
	if _, err := wrong.Info(ctx); !client.IsCode(err, api.CodeUnauthorized) {
		t.Fatalf("wrong value: %v", err)
	}
	// 推理面不认管理 header
	resp, err := http.Get("http://" + d.rt.Listen + api.Prefix + "/info")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/api on the inference port: %d", resp.StatusCode)
	}
}

func TestKeysAcrossDevices(t *testing.T) {
	d := start(t, nil, Options{})
	ctx := context.Background()
	laptop, lh := d.addHeader(t, "laptop")
	desk, _ := d.addHeader(t, "desktop")

	oldKey, err := laptop.IssueKey(ctx, api.KeyCreate{Name: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	if oldKey.Owner != lh.ID || oldKey.OwnerName != "laptop" || !strings.HasPrefix(oldKey.Secret, "bk-") {
		t.Fatalf("%+v", oldKey)
	}
	deskKey, _ := desk.IssueKey(ctx, api.KeyCreate{Name: "claude-code"})
	newKey, _ := laptop.IssueKey(ctx, api.KeyCreate{Name: "claude-code", Models: []string{"x/y"}})

	// 只签发不吊销：旧 key 在推理面上仍然通过认证（还没有路由，所以是 404 而不是 401）
	if got := inferStatus(t, d, oldKey.Secret); got != http.StatusNotFound {
		t.Fatalf("old key before cleanup: %d", got)
	}
	revoked, err := laptop.RevokeKeysByName(ctx, "claude-code", newKey.ID)
	if err != nil || len(revoked) != 1 || revoked[0].ID != oldKey.ID {
		t.Fatalf("%+v %v", revoked, err)
	}
	if got := inferStatus(t, d, oldKey.Secret); got != http.StatusUnauthorized {
		t.Fatalf("old key after cleanup: %d", got)
	}
	if got := inferStatus(t, d, deskKey.Secret); got != http.StatusNotFound {
		t.Fatalf("the other device's key: %d", got)
	}
	// 删除 desktop 并连带吊销
	removed, err := laptop.RemoveAdminHeader(ctx, "desktop", true)
	if err != nil || len(removed.RevokedKeys) != 1 || removed.RevokedKeys[0].ID != deskKey.ID {
		t.Fatalf("%+v %v", removed, err)
	}
	if got := inferStatus(t, d, deskKey.Secret); got != http.StatusUnauthorized {
		t.Fatalf("revoked with its group: %d", got)
	}
	if got := inferStatus(t, d, newKey.Secret); got != http.StatusNotFound {
		t.Fatalf("laptop's key after desktop removal: %d", got)
	}
	// 不能删自己用的那一组
	if _, err := laptop.RemoveAdminHeader(ctx, "laptop", false); !client.IsCode(err, api.CodeSelfRemoval) {
		t.Fatalf("self removal: %v", err)
	}
	if _, err := laptop.AddAdminHeader(ctx, api.AdminHeaderCreate{Name: "LAPTOP"}); !client.IsCode(err, api.CodeNameExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := laptop.IssueKey(ctx, api.KeyCreate{Name: "a/b"}); !client.IsCode(err, api.CodeInvalidArgument) {
		t.Fatalf("bad name: %v", err)
	}
	if _, err := laptop.RevokeKey(ctx, "key_missing"); !client.IsCode(err, api.CodeNotFound) {
		t.Fatalf("missing key: %v", err)
	}
	// 不带连带吊销地删组，key 标出签发设备已移除
	tmp, _ := d.addHeader(t, "tmp")
	tk, _ := tmp.IssueKey(ctx, api.KeyCreate{Name: "codex"})
	if _, err := laptop.RemoveAdminHeader(ctx, "tmp", false); err != nil {
		t.Fatal(err)
	}
	keys, _ := laptop.Keys(ctx)
	found := false
	for _, k := range keys {
		if k.ID == tk.ID {
			found = k.OwnerRemoved && k.OwnerName == ""
		}
	}
	if !found {
		t.Fatalf("ownerRemoved not set: %+v", keys)
	}
}

func inferStatus(t *testing.T, d *daemon, key string) int {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "http://"+d.rt.Listen+"/v1/messages", strings.NewReader("{}"))
	req.Header.Set("x-api-key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestInferenceHealthAndAuth(t *testing.T) {
	d := start(t, nil, Options{})
	resp, err := http.Get("http://" + d.rt.Listen + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var h api.Health
	json.NewDecoder(resp.Body).Decode(&h)
	resp.Body.Close()
	if h.Plane != api.PlaneInference || h.InstanceID != d.rt.InstanceID {
		t.Fatalf("%+v", h)
	}
	if got := inferStatus(t, d, ""); got != http.StatusUnauthorized {
		t.Fatalf("no key: %d", got)
	}
}

func TestEnvAdminHeader(t *testing.T) {
	d := start(t, func(c *config.Config) {
		c.AdminHeader = &config.Header{Name: "X-Ops", Value: "ops-0123456789abcdef"}
	}, Options{})
	c := client.New("http://"+d.rt.AdminListen, "X-Ops", "ops-0123456789abcdef")
	in, err := c.Info(context.Background())
	if err != nil || in.AdminGroup.ID != "env" {
		t.Fatalf("%+v %v", in, err)
	}
	if _, err := c.RotateAdminHeader(context.Background(), "env"); !client.IsCode(err, api.CodeEnvGroup) {
		t.Fatalf("rotate env: %v", err)
	}
	// 环境变量那一组签发的 key，owner 是 env
	k, err := c.IssueKey(context.Background(), api.KeyCreate{Name: "ci"})
	if err != nil || k.Owner != "env" {
		t.Fatalf("%+v %v", k, err)
	}
}

func TestEvents(t *testing.T) {
	d := start(t, nil, Options{})
	ctx := context.Background()
	c, _ := d.addHeader(t, "laptop")
	stream, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := c.IssueKey(ctx, api.KeyCreate{Name: "codex"}); err != nil {
		t.Fatal(err)
	}
	ev := next(t, stream)
	var cc api.ConfigChanged
	json.Unmarshal(ev.Data, &cc)
	if ev.Type != api.EventConfigChanged || cc.Resource != "keys" || ev.ID == 0 {
		t.Fatalf("%+v %s", ev, ev.Data)
	}
	// 断开后带 Last-Event-ID 重连，补发错过的事件
	stream.Close()
	last := ev.ID
	c.IssueKey(ctx, api.KeyCreate{Name: "a"})
	c.IssueKey(ctx, api.KeyCreate{Name: "b"})
	s2, err := c.Events(ctx, last)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	for i := 0; i < 2; i++ {
		if ev := next(t, s2); ev.Type != api.EventConfigChanged || ev.ID <= last {
			t.Fatalf("backlog %d: %+v", i, ev)
		}
	}
	// 上一次进程的 id：resync
	s3, err := c.Events(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	if ev := next(t, s3); ev.Type != api.EventResync {
		t.Fatalf("want resync, got %+v", ev)
	}
}

func next(t *testing.T, s *client.EventStream) api.Event {
	t.Helper()
	type res struct {
		ev  api.Event
		err error
	}
	ch := make(chan res, 1)
	go func() { ev, err := s.Next(); ch <- res{ev, err} }()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return api.Event{}
	}
}

// 退出时：进行中的流正常结束，SSE 立即结束，runtime.json 和 socket 被清理，锁被释放。
func TestGracefulShutdown(t *testing.T) {
	started := make(chan struct{})
	d := start(t, nil, Options{InferenceRoutes: func(mux *http.ServeMux) {
		mux.HandleFunc("GET /test/stream", func(w http.ResponseWriter, r *http.Request) {
			close(started)
			for i := 0; i < 5; i++ {
				fmt.Fprintf(w, "chunk %d\n", i)
				w.(http.Flusher).Flush()
				time.Sleep(200 * time.Millisecond)
			}
		})
	}})
	c, _ := d.addHeader(t, "laptop")
	events, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()

	body := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + d.rt.Listen + "/test/stream")
		if err != nil {
			body <- "error: " + err.Error()
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body <- string(b)
	}()
	<-started
	shutdownAt := time.Now()
	d.cancel()

	sseDone := make(chan error, 1)
	go func() {
		for {
			if _, err := events.Next(); err != nil {
				sseDone <- err
				return
			}
		}
	}()
	select {
	case err := <-sseDone:
		if !errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "closed") {
			t.Logf("SSE ended with %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("SSE still open after shutdown began")
	}
	select {
	case b := <-body:
		if !strings.Contains(b, "chunk 4") {
			t.Fatalf("stream cut short: %q", b)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stream never finished")
	}
	<-d.stopped
	if d.err != nil {
		t.Fatal(d.err)
	}
	if time.Since(shutdownAt) < 500*time.Millisecond {
		t.Error("returned before the stream finished")
	}
	if _, err := os.Stat(filepath.Join(d.cfg.DataDir, store.RuntimeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("runtime.json left behind: %v", err)
	}
	if _, err := os.Stat(d.rt.ControlSocket); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket left behind: %v", err)
	}
	dir, err := store.Open(d.cfg.DataDir)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	dir.Close()
	if err := d.control().Do(context.Background(), http.MethodGet, "/version", nil, nil); control.ExitCode(err) != 2 {
		t.Fatalf("control after shutdown: %v", err)
	}
}

func TestSecondDaemonRefused(t *testing.T) {
	d := start(t, nil, Options{})
	cfg := d.cfg
	err := Run(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Options{})
	if !errors.Is(err, store.ErrLocked) {
		t.Fatalf("second daemon: %v", err)
	}
}

func TestInferenceURL(t *testing.T) {
	cases := map[[2]string]string{
		{"", "127.0.0.1:3525"}:                      "http://127.0.0.1:3525",
		{"", "0.0.0.0:3525"}:                        "",
		{"", "[::]:3525"}:                           "",
		{"", ":3525"}:                               "",
		{"https://api.example.com", "0.0.0.0:3525"}: "https://api.example.com",
	}
	for in, want := range cases {
		if got := InferenceURL(in[0], in[1]); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
}

func TestControlProtocolMismatch(t *testing.T) {
	d := start(t, nil, Options{})
	req, _ := http.NewRequest(http.MethodGet, "http://birdied"+api.ControlPrefix+"/admin-headers", nil)
	req.Header.Set(api.ControlProtocolHeader, "999")
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (netConn, error) {
		return dialUnix(ctx, d.rt.ControlSocket)
	}}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var e api.ErrorResponse
	json.NewDecoder(resp.Body).Decode(&e)
	if e.Error.Code != api.CodeProtocolMismatch {
		t.Fatalf("%d %+v", resp.StatusCode, e)
	}
}
