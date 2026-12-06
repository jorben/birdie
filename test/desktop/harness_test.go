package desktop

import (
	"context"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/daemonctl"
	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/pages"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

func TestMain(m *testing.M) {
	if _, err := dui.EnsureCJKFont(); err != nil {
		panic(err)
	}
	testenv.Main(m)
}

// backend 是测试里的 pages.Backend：连接真实的 birdied（instances.Conn），后台工作在 goroutine 上，
// 写回界面的函数排进队列，由 settle 在“主线程”（测试 goroutine）上执行。
type backend struct {
	conn *instances.Conn
	mu   sync.Mutex
	post []func()
	// busy 是进行中的后台工作数。不用 WaitGroup：Add 和另一个 goroutine 里的 Wait 同时发生是误用
	// （Windows 上 -race 报了出来）
	busy  atomic.Int64
	shell *pages.Shell
	// mute 时不把事件交给 Shell（模拟事件还没到：另一台设备的修改还没推过来）
	mute bool
}

func (b *backend) Client() *client.Client { return b.conn.Client() }
func (b *backend) State() instances.State { return b.conn.State() }
func (b *backend) Go(fn func(ctx context.Context)) {
	b.busy.Add(1)
	go func() { defer b.busy.Add(-1); fn(context.Background()) }()
}
func (b *backend) Post(fn func()) {
	b.mu.Lock()
	b.post = append(b.post, fn)
	b.mu.Unlock()
}

func (b *backend) drain() int {
	b.mu.Lock()
	fns := b.post
	b.post = nil
	b.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
	return len(fns)
}

// world 是一个真实的 birdied，桌面端经实例层连上它，ui.Tester 渲染整个窗口。
type world struct {
	t     *testing.T
	d     *testdaemon.Daemon
	b     *backend
	shell *pages.Shell
	tt    *ui.Tester
	admin *client.Client // 测试自己的管理客户端（相当于另一台设备）
}

func newWorld(t *testing.T, lang string) *world {
	t.Helper()
	dir := testdaemon.ShortDir(t)
	d := testdaemon.Start(t, dir)
	h, v := d.AdminHeader(t, "other-device")
	w := &world{t: t, d: d, admin: client.New(d.AdminURL(), h, v)}
	bd := daemonctl.Birdied{Bin: testdaemon.Bin(t), DataDir: dir}
	w.b = &backend{}
	w.shell = &pages.Shell{Page: pages.Providers, Languages: []string{"en", "zh-Hans"}, Version: "1.2.3", Backend: w.b}
	w.b.shell = w.shell
	w.b.conn = instances.NewConn(instances.Options{
		Instance: instances.Instance{ID: "in_local", Kind: instances.KindLocal, Header: "X-Birdie-Admin-Key", Device: "laptop"},
		Secrets:  &instances.FileSecrets{Path: filepath.Join(t.TempDir(), "secrets")}, APIVersion: api.Version,
		AdminURL: func() (string, error) {
			rt, err := testdaemon.ReadRuntime(dir)
			if err != nil {
				return "", err
			}
			return "http://" + rt.AdminListen, nil
		},
		Rotate: func(ctx context.Context) (api.AdminHeaderSecret, error) { return bd.EnsureAdminHeader(ctx, "laptop") },
		OnEvent: func(ev api.Event) {
			w.b.Post(func() {
				if !w.b.mute {
					w.shell.OnEvent(ev)
				}
			})
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go w.b.conn.Run(ctx)
	w.tt = ui.NewTesterWith(w.shell.Preview, 1100, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	w.tt.SetLocale(lang)
	w.waitFor("online", func() bool { return w.b.State().Status == instances.StatusOnline })
	return w
}

// settle 执行排队的界面更新、画帧，直到后台没有进行中的工作。
func (w *world) settle() {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		w.tt.Frame()
		for i := 0; i < 10 && w.b.busy.Load() > 0; i++ {
			time.Sleep(5 * time.Millisecond)
		}
		if w.b.drain() == 0 {
			w.tt.Frame()
			if w.b.drain() == 0 && w.b.busy.Load() == 0 {
				return
			}
		}
	}
	w.t.Fatal("the UI never settled")
}

// waitFor 一边 settle 一边等 cond。
func (w *world) waitFor(what string, cond func() bool) {
	w.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			w.t.Fatalf("waiting for %s; visible: %q", what, w.tt.Texts())
		}
		w.b.drain()
		w.tt.Frame()
		time.Sleep(20 * time.Millisecond)
	}
	w.settle()
}

func (w *world) click(label string) {
	w.t.Helper()
	w.settle()
	w.reveal(label)
	if err := w.tt.Click(label); err != nil {
		w.t.Fatalf("click %q: %v; visible: %q", label, err, w.tt.Texts())
	}
	w.settle()
}

// reveal 把页面滚到 label 看得见为止（长页面下面的按钮）。
func (w *world) reveal(label string) {
	for i := 0; i < 40; i++ {
		r, ok := w.tt.Find(label)
		if !ok {
			return
		}
		_, h := 1100, 800
		switch {
		case r.Y+r.H > float32(h):
			w.tt.Scroll(600, 400, 0, 300)
		case r.Y < 0:
			w.tt.Scroll(600, 400, 0, -300)
		default:
			return
		}
		w.tt.Frame()
	}
}

func (w *world) fill(label, text string) {
	w.t.Helper()
	w.settle()
	// 输入框上面有一行同名的标签：点最下面那个（输入框）
	clickLast(w.t, w, label)
	w.tt.Type(text)
	w.settle()
}

// replace 把输入框里原有的内容换成 text。
func (w *world) replace(label, text string) {
	w.t.Helper()
	w.settle()
	clickLast(w.t, w, label)
	w.tt.Key(ui.Cmd, ui.KeyA)
	w.tt.Type(text)
	w.settle()
}

func (w *world) choose(trigger, item string) {
	w.t.Helper()
	w.settle()
	// 选择框前面有一行同名的标签：点最下面那个（触发按钮）
	clickLast(w.t, w, trigger)
	if err := w.tt.ChooseMenuItem(item); err != nil {
		w.t.Fatalf("choose %q: %v; menu %q", item, err, w.tt.Menu())
	}
	w.settle()
}

func (w *world) has(texts ...string) {
	w.t.Helper()
	for _, s := range texts {
		if !w.contains(s) {
			w.t.Fatalf("no %q on screen; visible: %q", s, w.tt.Texts())
		}
	}
}

func (w *world) contains(s string) bool {
	for _, v := range w.tt.Texts() {
		if strings.Contains(v, s) {
			return true
		}
	}
	return false
}

func (w *world) shot(name string) {
	dir := os.Getenv("BIRDIE_DESKTOP_SHOTS")
	if dir == "" {
		return
	}
	os.MkdirAll(dir, 0o755)
	// Tester 的时钟不走：对话框淡入的动画要推一下才画出来
	w.tt.Advance(time.Second)
	w.tt.Frame()
	f, err := os.Create(filepath.Join(dir, runtime.GOOS+"-"+name+".png"))
	if err != nil {
		w.t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, w.tt.Image())
}

func (w *world) page(p pages.Page) {
	w.shell.Page = p
	w.settle()
}
