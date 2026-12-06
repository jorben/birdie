// Package e2e 编译并启动真实的 birdied，走运维子命令和管理 API 的完整流程
// （docs/m1/01-plan.md §10）。
package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// bin 是纯净版 birdied；fakeBin 是编进了测试插件的 birdied（test/fakeplugin/cmd/birdied-fake）。
var bin, fakeBin string

func TestMain(m *testing.M) {
	os.Exit(testenv.Run(&mainWrapper{m}))
}

// mainWrapper 在测试开始前编译 birdied。
type mainWrapper struct{ m *testing.M }

func (w *mainWrapper) Run() int {
	dir, err := os.MkdirTemp("", "birdied-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	bin = filepath.Join(dir, "birdied")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	fakeBin = filepath.Join(dir, "birdied-fake")
	if runtime.GOOS == "windows" {
		fakeBin += ".exe"
	}
	for out, pkg := range map[string]string{bin: "github.com/jorben/birdie/cmd/birdied", fakeBin: "github.com/jorben/birdie/test/fakeplugin/cmd/birdied-fake"} {
		cmd := exec.Command("go", "build", "-o", out, pkg)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "build", pkg+":", err)
			return 1
		}
	}
	return w.m.Run()
}

type daemon struct {
	t       *testing.T
	dir     string
	cmd     *exec.Cmd
	log     *syncBuffer
	exited  chan struct{} // Wait 返回后关闭
	exitErr error         // exited 关闭后可读
	rt      store.Runtime
}

// syncBuffer 是并发安全的 bytes.Buffer：exec 在自己的 goroutine 里写子进程的输出。
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// wait 等进程退出，最多 timeout；返回退出的错误和是否退出了。
func (d *daemon) wait(timeout time.Duration) (error, bool) {
	select {
	case <-d.exited:
		return d.exitErr, true
	case <-time.After(timeout):
		return nil, false
	}
}

func (d *daemon) kill() {
	d.cmd.Process.Kill()
	d.wait(10 * time.Second)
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

func start(t *testing.T, dir string) *daemon {
	t.Helper()
	return startWith(t, bin, dir, nil)
}

// startWith 用二进制 binPath 启动，env 加在当前环境之后。
func startWith(t *testing.T, binPath, dir string, env []string) *daemon {
	t.Helper()
	d := &daemon{t: t, dir: dir, log: &syncBuffer{}, exited: make(chan struct{})}
	d.cmd = exec.Command(binPath, "serve", "--data-dir", dir, "--listen", "127.0.0.1:0", "--admin-listen", "127.0.0.1:0", "--log-level", "debug", "--catalog-url", "off")
	d.cmd.Env = append(os.Environ(), env...)
	d.cmd.Stdout, d.cmd.Stderr = d.log, d.log
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { d.exitErr = d.cmd.Wait(); close(d.exited) }()
	t.Cleanup(func() {
		if _, done := d.wait(0); !done {
			d.kill()
		}
		if t.Failed() {
			t.Logf("birdied log:\n%s", d.log.String())
		}
	})
	// 等 runtime.json 出现（而且是这个进程写的），再等 /healthz
	deadline := time.Now().Add(15 * time.Second)
	for {
		if rt, err := store.ReadRuntime(dir); err == nil && rt.PID == d.cmd.Process.Pid {
			d.rt = rt
			break
		}
		if err, done := d.wait(0); done {
			t.Fatalf("birdied exited during start: %v\n%s", err, d.log.String())
		}
		if time.Now().After(deadline) {
			t.Fatalf("no runtime.json\n%s", d.log.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	h, err := client.New("http://"+d.rt.AdminListen, "", "").Health(context.Background())
	if err != nil || h.Plane != api.PlaneAdmin {
		t.Fatalf("healthz: %+v %v", h, err)
	}
	return d
}

// birdied 运行一个子命令，返回退出码和输出。
func birdied(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String(), errOut.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String(), errOut.String()
	}
	t.Fatal(err)
	return 0, "", ""
}

// addHeader 用 `birdied admin-header add` 生成一组，返回这组的客户端。
func (d *daemon) addHeader(name string) *client.Client {
	d.t.Helper()
	code, out, errOut := birdied(d.t, "admin-header", "add", name, "--data-dir", d.dir)
	if code != 0 {
		d.t.Fatalf("admin-header add: exit %d: %s", code, errOut)
	}
	h, v, ok := strings.Cut(strings.TrimSpace(out), ": ")
	if !ok || strings.Contains(v, "\n") {
		d.t.Fatalf("output is not one 'Name: value' line: %q", out)
	}
	return client.New("http://"+d.rt.AdminListen, h, v)
}

func (d *daemon) inferStatus(key string) int {
	d.t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://"+d.rt.Listen+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestFullFlow(t *testing.T) {
	dir := shortDir(t)
	d := start(t, dir)
	ctx := context.Background()

	if code, out, _ := birdied(t, "version", "--data-dir", dir); code != 0 || !strings.Contains(out, "Server:") || !strings.Contains(out, "no admin header yet") {
		t.Fatalf("version before any header: exit %d\n%s", code, out)
	}
	laptop := d.addHeader("laptop")
	in, err := laptop.Info(ctx)
	if err != nil || in.AdminGroup.Name != "laptop" {
		t.Fatalf("%+v %v", in, err)
	}
	if code, out, _ := birdied(t, "admin-header", "list", "--data-dir", dir); code != 0 || !strings.Contains(out, "laptop") || strings.Contains(out, "sha256") {
		t.Fatalf("list: exit %d\n%s", code, out)
	}
	if code, _, errOut := birdied(t, "admin-header", "add", "laptop", "--data-dir", dir); code != 1 || !strings.Contains(errOut, api.CodeNameExists) {
		t.Fatalf("duplicate add: exit %d %s", code, errOut)
	}

	lk, err := laptop.IssueKey(ctx, api.KeyCreate{Name: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.inferStatus(lk.Secret); got != http.StatusOK {
		t.Fatalf("valid key: %d", got)
	}
	phone := d.addHeader("phone")
	pk, err := phone.IssueKey(ctx, api.KeyCreate{Name: "claude-code"})
	if err != nil {
		t.Fatal(err)
	}
	code, out, errOut := birdied(t, "admin-header", "remove", "phone", "--revoke-keys", "--data-dir", dir)
	if code != 0 || !strings.Contains(out, "revoked API key claude-code") {
		t.Fatalf("remove --revoke-keys: exit %d %s %s", code, out, errOut)
	}
	if got := d.inferStatus(pk.Secret); got != http.StatusUnauthorized {
		t.Fatalf("phone's key after remove --revoke-keys: %d", got)
	}
	if got := d.inferStatus(lk.Secret); got != http.StatusOK {
		t.Fatalf("laptop's key after phone removal: %d", got)
	}
	if _, err := phone.Info(ctx); !client.IsCode(err, api.CodeUnauthorized) {
		t.Fatalf("removed group still works: %v", err)
	}

	// rotate：旧值立即失效，key 的归属不变
	code, out, _ = birdied(t, "admin-header", "rotate", "laptop", "--data-dir", dir)
	if code != 0 {
		t.Fatalf("rotate: exit %d", code)
	}
	if _, err := laptop.Info(ctx); !client.IsCode(err, api.CodeUnauthorized) {
		t.Fatalf("old value after rotate: %v", err)
	}
	h, v, _ := strings.Cut(strings.TrimSpace(out), ": ")
	rotated := client.New("http://"+d.rt.AdminListen, h, v)
	keys, err := rotated.Keys(ctx)
	if err != nil || len(keys) != 1 || keys[0].OwnerName != "laptop" {
		t.Fatalf("%+v %v", keys, err)
	}
	if got := d.inferStatus(lk.Secret); got != http.StatusOK {
		t.Fatalf("key after rotate: %d", got)
	}
	// 重启后凭证还在
	d.stop()
	d = start(t, dir)
	rotated = client.New("http://"+d.rt.AdminListen, h, v)
	if _, err := rotated.Info(ctx); err != nil {
		t.Fatalf("after restart: %v", err)
	}
	if got := d.inferStatus(lk.Secret); got != http.StatusOK {
		t.Fatalf("key after restart: %d", got)
	}
}

// stop 让 Daemon 退出：Unix 上发 SIGTERM 并确认它正常退出；Windows 不能给别的进程发信号，直接结束进程。
func (d *daemon) stop() {
	d.t.Helper()
	if runtime.GOOS == "windows" {
		d.kill()
		return
	}
	if err := d.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		d.t.Fatal(err)
	}
	err, done := d.wait(20 * time.Second)
	if !done {
		d.t.Fatal("birdied didn't exit on SIGTERM")
	}
	if err != nil {
		d.t.Fatalf("birdied exited with %v\n%s", err, d.log.String())
	}
	if _, err := os.Stat(filepath.Join(d.dir, store.RuntimeFile)); !errors.Is(err, os.ErrNotExist) {
		d.t.Errorf("runtime.json left after SIGTERM: %v", err)
	}
	if _, err := os.Stat(d.rt.ControlSocket); !errors.Is(err, os.ErrNotExist) {
		d.t.Errorf("control socket left after SIGTERM: %v", err)
	}
}

// Daemon 不在运行时子命令以 2 退出；被强杀后留下的旧 socket 也按“没在运行”处理，
// 下次启动时被清掉。
func TestNotRunning(t *testing.T) {
	dir := shortDir(t)
	if code, _, errOut := birdied(t, "admin-header", "list", "--data-dir", dir); code != 2 || !strings.Contains(errOut, "not running") {
		t.Fatalf("never started: exit %d %s", code, errOut)
	}
	d := start(t, dir)
	d.stop()
	if code, _, _ := birdied(t, "admin-header", "add", "x", "--data-dir", dir); code != 2 {
		t.Fatalf("after stop: exit %d", code)
	}
	d = start(t, dir)
	d.kill()
	if _, err := os.Stat(d.rt.ControlSocket); err != nil && runtime.GOOS != "windows" {
		t.Logf("no stale socket after kill: %v", err)
	}
	if code, _, errOut := birdied(t, "admin-header", "list", "--data-dir", dir); code != 2 {
		t.Fatalf("after kill: exit %d %s", code, errOut)
	}
	d = start(t, dir) // 旧 socket、旧 runtime.json 不挡启动
	if code, _, _ := birdied(t, "admin-header", "list", "--data-dir", dir); code != 0 {
		t.Fatalf("after restart: exit %d", code)
	}
}

// 没有权限连控制 socket 时以 3 退出（用 chmod 000 模拟“另一个系统用户”）。
func TestPermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上 socket 文件没有 Unix 权限位")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件权限限制")
	}
	dir := shortDir(t)
	d := start(t, dir)
	if err := os.Chmod(d.rt.ControlSocket, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(d.rt.ControlSocket, 0o600)
	code, _, errOut := birdied(t, "admin-header", "list", "--data-dir", dir)
	if code != 3 || !strings.Contains(errOut, "permission denied") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}

func TestSecondDaemonRefused(t *testing.T) {
	dir := shortDir(t)
	start(t, dir)
	cmd := exec.Command(bin, "serve", "--data-dir", dir, "--listen", "127.0.0.1:0", "--admin-listen", "127.0.0.1:0", "--catalog-url", "off", "--control-socket", filepath.Join(shortDir(t), "s.sock"))
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 || !strings.Contains(string(out), "already running") {
		t.Fatalf("%v\n%s", err, out)
	}
}
