package daemonctl

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/pkg/api"
)

// 装服务的测试用真实的服务目录（~/Library/LaunchAgents、~/.config/systemd/user、任务计划）：
// systemd --user 只在固定的目录里找 unit，换个 HOME 它就看不见。服务名带随机后缀，结束时卸载并确认
// 没有残余（docs/m2/02-lessons.md §4）；数据目录和二进制都在临时目录里。
var realHome, _ = os.UserHomeDir()

func TestMain(m *testing.M) {
	// 不用 testenv：这里要装真实的用户级服务。数据目录、二进制都在临时目录里
	os.Exit(m.Run())
}

// serviceTests 决定是否运行真的安装服务的测试：CI 上总是（BIRDIE_SERVICE_TESTS=1），本机默认跳过，
// 免得在开发者的机器上装服务。
func serviceTests(t *testing.T) {
	t.Helper()
	if os.Getenv("BIRDIE_SERVICE_TESTS") != "1" {
		t.Skip("set BIRDIE_SERVICE_TESTS=1 to install a real user service")
	}
}

// buildVersion 编一个带版本号的 birdied（升级测试要两个不同的文件）。
func buildVersion(t *testing.T, dir, version string) string {
	t.Helper()
	out := filepath.Join(dir, "birdied-"+version+exeSuffix())
	cmd := exec.Command("go", "build", "-o", out, "-ldflags", "-X github.com/jorben/birdie/internal/daemon/buildinfo.Version="+version)
	if runtime.GOOS == "windows" {
		cmd.Args = append(cmd.Args[:len(cmd.Args)-2], "-ldflags", "-H windowsgui -X github.com/jorben/birdie/internal/daemon/buildinfo.Version="+version)
	}
	cmd.Args = append(cmd.Args, "github.com/jorben/birdie/cmd/birdied")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", version, err, b)
	}
	return out
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// brokenBin 是一个起不来的“新版本”：一个立刻失败退出的脚本 / 程序。
func brokenBin(t *testing.T, dir string) string {
	t.Helper()
	src := filepath.Join(dir, "broken.go")
	os.WriteFile(src, []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tfmt.Fprintln(os.Stderr, \"broken birdied: refusing to start\")\n\tos.Exit(3)\n}\n"), 0o644)
	out := filepath.Join(dir, "broken"+exeSuffix())
	args := []string{"build", "-o", out}
	if runtime.GOOS == "windows" {
		args = append(args, "-ldflags", "-H windowsgui")
	}
	cmd := exec.Command("go", append(args, src)...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build broken: %v\n%s", err, b)
	}
	return out
}

// localSeq 让同一个测试进程里的服务名各不相同。
var localSeq atomic.Int64

func newLocal(t *testing.T, bundled string) *Local {
	t.Helper()
	data := testdaemon.ShortDir(t)
	bin := t.TempDir()
	// 服务名和端口不能只靠时间：Windows 上连续两次 time.Now() 可能一样，两个服务就成了同一个任务
	// （TestTwoServicesSideBySide 在 CI 上因此失败过），加一个计数
	n := localSeq.Add(1)
	stamp := time.Now().UnixNano()
	name := fmt.Sprintf("io.github.jorben.birdie.test%d-%d.daemon", stamp%1e9, n)
	l := &Local{
		Manager: NewManager(realHome, filepath.Join(bin, "service.log")),
		Service: name, DataDir: data, BinDir: bin, Bundled: bundled,
		Listen: 41525 + int((stamp/1e3+n*37)%400)*2, ShutdownTimeout: 20 * time.Second,
	}
	l.AdminListen = l.Listen + 1
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := l.Uninstall(ctx, true); err != nil {
			// birdied stop 失败（比如测试换上了坏的二进制）也要把服务删掉，不留在开发者的机器上
			t.Errorf("cleanup: %v", err)
			_ = l.Manager.Uninstall(name)
		}
		if inst, _, _ := l.Manager.Installed(name); inst {
			t.Errorf("service %s left installed", name)
		}
		if f := l.Manager.File(name); f != "" {
			if _, err := os.Stat(f); err == nil {
				t.Errorf("service file %s left", f)
			}
		}
	})
	return l
}

// adminHeader 生成一组管理 header（第一次就是 add）。
func adminHeader(t *testing.T, l *Local) api.AdminHeaderSecret {
	t.Helper()
	sec, err := l.cli().EnsureAdminHeader(context.Background(), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	return sec
}

// W4 的验收，三个平台：安装、端口被占用时另选、stop 时进行中的流正常结束、升级时等空闲再替换、
// 新版本起不来时回滚、保留数据目录后重装（管理 header 走 rotate）、卸载后不留残余。
func TestLocalLifecycle(t *testing.T) {
	serviceTests(t)
	ctx := context.Background()
	dir := t.TempDir()
	v1 := buildVersion(t, dir, "0.0.1-test")
	v2 := buildVersion(t, dir, "0.0.2-test")
	l := newLocal(t, v1)

	// 默认的推理端口被别的程序占着：往上找
	block, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(l.Listen))
	if err != nil {
		t.Fatal(err)
	}
	ports, err := l.Install(ctx, []string{"HTTPS_PROXY=http://user:pw@127.0.0.1:9"})
	block.Close()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, Tail(l.LogFile(), 30))
	}
	if ports.Listen == l.Listen || ports.Admin != ports.Listen+1 {
		t.Fatalf("ports %+v with %d taken", ports, l.Listen)
	}
	st := l.Probe(ctx)
	if !st.Installed || !st.Running || st.DefinitionVersion != DefinitionVersion || st.Version.Version != "0.0.1-test" ||
		st.AdminListen != "127.0.0.1:"+strconv.Itoa(ports.Admin) {
		t.Fatalf("probe: %+v", st)
	}
	if f := l.Manager.File(l.Service); f != "" {
		if fi, err := os.Stat(f); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("service file mode: %v %v", fi.Mode(), err)
		}
	}
	sec := adminHeader(t, l)

	// stop 时进行中的 SSE 流（一个一直开着的请求）正常结束，Daemon 退出完才返回
	url := "http://" + st.AdminListen
	stream := openEvents(t, url, sec)
	if err := l.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := stream.wait(10 * time.Second); err != nil {
		t.Fatalf("event stream after stop: %v", err)
	}
	// 正常退出后服务管理器不会把它拉起来（launchd 的 KeepAlive.SuccessfulExit=false、systemd 的
	// Restart=on-failure、任务计划只在失败时重启）：等过 launchd 的 ThrottleInterval 再看
	time.Sleep(7 * time.Second)
	if st := l.Probe(ctx); st.Running || !st.Installed {
		t.Fatalf("after stop: %+v", st)
	}
	if err := l.Start(ctx); err != nil {
		t.Fatal(err)
	}

	// 升级：安装包里换成 v2。有进行中的请求时等它，超时返回 ErrBusy；空闲后替换
	if up, _ := l.UpdateAvailable(); up {
		t.Fatal("update available before the bundle changed")
	}
	l.Bundled = v2
	if up, err := l.UpdateAvailable(); !up || err != nil {
		t.Fatalf("update available: %v %v", up, err)
	}
	busyFor := time.Now().Add(1500 * time.Millisecond)
	busy := func(context.Context) (int, int, error) {
		if time.Now().Before(busyFor) {
			return 1, 0, nil
		}
		return 0, 0, nil
	}
	if err := l.Upgrade(ctx, busy, 300*time.Millisecond, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("upgrade while busy: %v", err)
	}
	if err := l.Upgrade(ctx, busy, 10*time.Second, false); err != nil {
		t.Fatalf("upgrade: %v\n%s", err, Tail(l.LogFile(), 30))
	}
	if st := l.Probe(ctx); !st.Running || st.Version.Version != "0.0.2-test" {
		t.Fatalf("after upgrade: %+v", st)
	}

	// 新版本起不来：回滚到 v2，再启动，报告新版本的错误
	l.Bundled = brokenBin(t, dir)
	l.Ready = 5 * time.Second
	err = l.Upgrade(ctx, nil, 0, false)
	var rb *RolledBackError
	if !errors.As(err, &rb) || !rb.Restarted {
		t.Fatalf("broken upgrade: %v", err)
	}
	if st := l.Probe(ctx); !st.Running || st.Version.Version != "0.0.2-test" {
		t.Fatalf("after rollback: %+v", st)
	}
	l.Ready = 0

	// 卸载但保留数据目录，再装：管理 header 的组还在，走 rotate；旧值失效
	l.Bundled = v2
	if err := l.Uninstall(ctx, false); err != nil {
		t.Fatal(err)
	}
	if inst, _, _ := l.Manager.Installed(l.Service); inst {
		t.Fatal("still installed")
	}
	if _, err := os.Stat(l.Bin()); err == nil {
		t.Fatal("bin left after uninstall")
	}
	if _, err := os.Stat(filepath.Join(l.DataDir, "instance.json")); err != nil {
		t.Fatalf("data dir not kept: %v", err)
	}
	if _, err := l.Install(ctx, nil); err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	again := adminHeader(t, l)
	if again.ID != sec.ID || again.Value == sec.Value {
		t.Fatalf("reinstall: group %s→%s, value changed %v", sec.ID, again.ID, again.Value != sec.Value)
	}
}

// eventStream 是一条打开着的 SSE 请求：Daemon 优雅退出时它应该正常结束（EOF），而不是被重置。
type eventStream struct {
	done chan error
}

func openEvents(t *testing.T, url string, sec api.AdminHeaderSecret) *eventStream {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, url+"/api/v1/events", nil)
	req.Header.Set(sec.Header, sec.Value)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("events: %v %v", resp, err)
	}
	s := &eventStream{done: make(chan error, 1)}
	go func() {
		defer resp.Body.Close()
		buf := make([]byte, 4096)
		for {
			_, err := resp.Body.Read(buf)
			if err != nil {
				if err.Error() == "EOF" {
					err = nil
				}
				s.done <- err
				return
			}
		}
	}()
	return s
}

func (s *eventStream) wait(d time.Duration) error {
	select {
	case err := <-s.done:
		return err
	case <-time.After(d):
		return errors.New("still open")
	}
}

// dev 构建和正式版两套服务同时运行，互不影响（D33）：各自的服务名、端口、数据目录。
func TestTwoServicesSideBySide(t *testing.T) {
	serviceTests(t)
	ctx := context.Background()
	bin := buildVersion(t, t.TempDir(), "0.0.1-test")
	a, b := newLocal(t, bin), newLocal(t, bin)
	b.Listen, b.AdminListen = a.Listen+10, a.AdminListen+10
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, l := range []*Local{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = l.Install(ctx, nil) }()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("install: %v / %v", notReady(errs[0]), notReady(errs[1]))
	}
	sa, sb := a.Probe(ctx), b.Probe(ctx)
	if !sa.Running || !sb.Running || sa.Version.InstanceID == sb.Version.InstanceID || sa.AdminListen == sb.AdminListen {
		t.Fatalf("a %+v / b %+v", sa, sb)
	}
	if err := a.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if st := b.Probe(ctx); !st.Running {
		t.Fatal("stopping one stopped the other")
	}
}

// 服务定义的内容：不依赖系统，任何平台上都检查三种格式。
func TestDefinitions(t *testing.T) {
	def := Definition{Name: "io.github.jorben.birdie.daemon", Exe: "/Applications/birdie app/bin/birdied",
		Args:        []string{"serve", "--data-dir", `/Users/u/.config/birdie`, "--log-file", "/x/100% & <y>"},
		Env:         []string{"HTTPS_PROXY=http://u:p@h:1"},
		Description: "birdie local daemon"}
	pl := plistText(def, "/tmp/log")
	for _, want := range []string{"<key>Label</key><string>io.github.jorben.birdie.daemon</string>", "<string>/Applications/birdie app/bin/birdied</string>",
		"<string>/x/100% &amp; &lt;y&gt;</string>", "<key>ProcessType</key><string>Standard</string>", "<key>SuccessfulExit</key><false/>",
		"<key>HTTPS_PROXY</key><string>http://u:p@h:1</string>", marker(DefinitionVersion)} {
		if !strings.Contains(pl, want) {
			t.Errorf("plist lacks %q:\n%s", want, pl)
		}
	}
	if definitionVersion(pl) != DefinitionVersion {
		t.Error("plist marker")
	}
	u := unitText(def)
	for _, want := range []string{`ExecStart="/Applications/birdie app/bin/birdied" "serve"`, `"/x/100%% & <y>"`, "Restart=on-failure", `Environment="HTTPS_PROXY=http://u:p@h:1"`, "WantedBy=default.target", marker(DefinitionVersion)} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q:\n%s", want, u)
		}
	}
	x := taskXML(Definition{Name: "n", Exe: `C:\Users\Jo Ann\AppData\Local\birdie-desktop\bin\birdiedw.exe`, Args: []string{"serve", "--data-dir", `C:\Users\Jo Ann\AppData\Roaming\birdie`, "--log-file", `C:\x\a"b`}, Description: "d"}, `PC\Jo Ann`)
	for _, want := range []string{`<UserId>PC\Jo Ann</UserId>`, `<Command>C:\Users\Jo Ann\AppData\Local\birdie-desktop\bin\birdiedw.exe</Command>`,
		`<Arguments>serve --data-dir &#34;C:\Users\Jo Ann\AppData\Roaming\birdie&#34; --log-file &#34;C:\x\a\&#34;b&#34;</Arguments>`,
		"<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>", "<LogonType>InteractiveToken</LogonType>", "<RunLevel>LeastPrivilege</RunLevel>", marker(DefinitionVersion)} {
		if !strings.Contains(x, want) {
			t.Errorf("task XML lacks %q:\n%s", want, x)
		}
	}
	if b := utf16File("<a/>"); b[0] != 0xFF || b[1] != 0xFE || b[2] != '<' || b[3] != 0 {
		t.Errorf("utf16 %v", b[:4])
	}
	for in, want := range map[string]string{`plain`: `plain`, `a b`: `"a b"`, `a"b`: `"a\"b"`, `C:\x y\`: `"C:\x y\\"`, ``: `""`} {
		if got := quoteWindowsArg(in); got != want {
			t.Errorf("quoteWindowsArg(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestFreePortsAndTail(t *testing.T) {
	l := &Local{Listen: 42611, AdminListen: 42612}
	ln, err := net.Listen("tcp", "127.0.0.1:42612")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	p, err := l.FreePorts()
	if err != nil || p.Listen != 42613 || p.Admin != 42614 {
		t.Fatalf("%+v %v", p, err)
	}
	log := filepath.Join(t.TempDir(), "log")
	var b strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	os.WriteFile(log, []byte(b.String()), 0o600)
	if got := Tail(log, 3); got != "line 47\nline 48\nline 49" {
		t.Fatalf("tail %q", got)
	}
	if Tail(filepath.Join(t.TempDir(), "none"), 3) != "" {
		t.Fatal("tail of a missing file")
	}
}

// notReady 把 NotReadyError 的日志末尾也带上，CI 上失败时能看到 Daemon 自己说了什么。
func notReady(err error) string {
	var nr *NotReadyError
	if errors.As(err, &nr) {
		return fmt.Sprintf("%v\n--- log tail:\n%s", err, nr.LogTail)
	}
	return fmt.Sprint(err)
}
