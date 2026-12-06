// Command refresh-latency 测量“Daemon 推送事件到桌面端界面刷新”的延迟（docs/m2/01-plan.md §4.1、W1 的验收）。
//
// W14 观察到窗口不在前台时，后台的更新要过几秒才显示出来。这个工具走一遍和桌面端相同的路径：
// 启动一个真实的 birdied，用 pkg/client 订阅 SSE，收到 config.changed 后 mygo.RunOnMain 改状态、
// Invalidate 窗口，窗口重建这一帧时记下时间。触发方每次改一下实例设置（PUT /settings）。
//
// 分四段测：窗口在前台；别的应用在前台（macOS 上用 osascript 激活 Finder）；别的应用在前台、
// 先闲置 -idle 再测，触发间隔拉长到 2 秒（给 macOS 的 App Nap 机会介入）；窗口最小化后再还原。
// 每个样本记三个时间：写请求发出（t0）、SSE 事件到达（event）、这一帧开始构建（frame）。
//
//	go build -o /tmp/birdied ./cmd/birdied
//	go run ./test/manual/refresh-latency -birdied /tmp/birdied
//
// 会在桌面上打开一个窗口，跑完自己退出；结果打印到标准输出。只在开发时手动运行，CI 不跑。
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	dui "github.com/jorben/birdie/internal/desktop/ui"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

var phases = []string{"foreground", "background", "background-idle", "restored"}

type sample struct{ t0, event, frame time.Time }

// probe 的字段只在主线程上读写，除了 mu 保护的 t0。
type probe struct {
	win *dui.Shell

	seq     int
	pending bool
	event   time.Time
	frames  chan sample

	mu sync.Mutex
	t0 time.Time
}

func main() {
	bin := flag.String("birdied", "", "birdied 可执行文件")
	n := flag.Int("n", 20, "每一段的样本数")
	interval := flag.Duration("interval", 300*time.Millisecond, "两次触发之间的间隔")
	idle := flag.Duration("idle", 30*time.Second, "background-idle 一段开始前闲置多久")
	flag.Parse()
	if *bin == "" {
		fmt.Fprintln(os.Stderr, "need -birdied")
		os.Exit(64)
	}
	mygo.App.SetName("birdie refresh-latency")

	dir, err := os.MkdirTemp("", "bdlat")
	check(err)
	defer os.RemoveAll(dir)
	secret := make([]byte, 24)
	_, _ = rand.Read(secret)
	header, value := "X-Birdie-Admin-Key", hex.EncodeToString(secret)
	cmd := exec.Command(*bin, "serve", "--data-dir", dir, "--listen", "127.0.0.1:0", "--admin-listen", "127.0.0.1:0",
		"--catalog-url", "off", "--admin-header", header+": "+value, "--control-socket", filepath.Join(dir, "s.sock"))
	cmd.Stderr = nil
	check(cmd.Start())
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	admin := waitRuntime(dir)
	cl := client.New("http://"+admin, header, value)

	p := &probe{frames: make(chan sample, 1)}
	results := map[string][]sample{}
	mygo.App.WhenReady(func() {
		p.win = dui.NewShell(dui.ShellOptions{Title: "refresh-latency", Content: p.view})
		go func() {
			defer mygo.App.Quit()
			ctx := context.Background()
			go p.subscribe(ctx, cl)
			time.Sleep(time.Second) // 窗口画出来、SSE 连上
			for _, phase := range phases {
				every := *interval
				switch phase {
				case "foreground":
					p.win.Window().Show()
					p.win.Window().Focus()
				case "background":
					if runtime.GOOS == "darwin" {
						_ = exec.Command("osascript", "-e", `tell application "Finder" to activate`).Run()
					}
				case "background-idle":
					time.Sleep(*idle)
					every = 2 * time.Second
				case "restored":
					p.win.Window().Minimize()
					time.Sleep(500 * time.Millisecond)
					p.win.Window().Restore()
					p.win.Window().Focus()
				}
				time.Sleep(700 * time.Millisecond)
				results[phase] = p.run(ctx, cl, *n, every)
			}
		}()
	})
	check(mygo.App.Run())

	fmt.Printf("%s/%s, %d samples per phase, ms (min / p50 / p90 / max)\n", runtime.GOOS, runtime.GOARCH, *n)
	fmt.Printf("%-15s  %-28s  %-28s  %-28s\n", "phase", "write → event (SSE)", "event → frame (UI)", "write → frame (total)")
	for _, phase := range phases {
		s := results[phase]
		fmt.Printf("%-15s  %-28s  %-28s  %-28s  (%d/%d)\n", phase,
			stats(s, func(x sample) time.Duration { return x.event.Sub(x.t0) }),
			stats(s, func(x sample) time.Duration { return x.frame.Sub(x.event) }),
			stats(s, func(x sample) time.Duration { return x.frame.Sub(x.t0) }), len(s), *n)
	}
}

// subscribe 是桌面端实例层（W3）的最小版本：收到 config.changed 就在主线程上改状态、请求重画。
func (p *probe) subscribe(ctx context.Context, cl *client.Client) {
	es, err := cl.Events(ctx, 0)
	check(err)
	for {
		ev, err := es.Next()
		if err != nil {
			return
		}
		if ev.Type != api.EventConfigChanged {
			continue
		}
		at := time.Now()
		mygo.RunOnMain(func() {
			p.seq++
			p.pending, p.event = true, at
			p.win.Window().Invalidate()
		})
	}
}

// view 在这一帧里第一次看到新事件时记下时间。
func (p *probe) view(c *ui.Context) {
	if p.pending {
		p.pending = false
		p.mu.Lock()
		s := sample{t0: p.t0, event: p.event, frame: time.Now()}
		p.mu.Unlock()
		select {
		case p.frames <- s:
		default:
		}
	}
	ui.Column(c).Fill().Padding(dui.HeaderHeight(c), 24, 24, 24).Children(func() {
		dui.Title(c, fmt.Sprintf("event #%d", p.seq))
	})
}

// run 触发 n 次，每次等到这一帧画出来（最多 5 秒）再触发下一次。
func (p *probe) run(ctx context.Context, cl *client.Client, n int, interval time.Duration) []sample {
	var out []sample
	for i := 0; i < n; i++ {
		s, err := cl.Settings(ctx)
		check(err)
		s.UsageRetentionMonths = 1 + i%2*5
		p.mu.Lock()
		p.t0 = time.Now()
		p.mu.Unlock()
		if _, err := cl.UpdateSettings(ctx, s); err != nil {
			check(err)
		}
		select {
		case got := <-p.frames:
			out = append(out, got)
		case <-time.After(5 * time.Second):
		}
		time.Sleep(interval)
	}
	return out
}

func waitRuntime(dir string) string {
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var rt struct {
			AdminListen string `json:"adminListen"`
		}
		if b, err := os.ReadFile(filepath.Join(dir, "runtime.json")); err == nil && json.Unmarshal(b, &rt) == nil && rt.AdminListen != "" {
			return rt.AdminListen
		}
		time.Sleep(50 * time.Millisecond)
	}
	fmt.Fprintln(os.Stderr, "birdied did not write runtime.json")
	os.Exit(1)
	return ""
}

func stats(s []sample, f func(sample) time.Duration) string {
	if len(s) == 0 {
		return "-"
	}
	d := make([]time.Duration, len(s))
	for i, x := range s {
		d[i] = f(x)
	}
	slices.Sort(d)
	ms := func(v time.Duration) string { return fmt.Sprintf("%.1f", float64(v.Microseconds())/1000) }
	return strings.Join([]string{ms(d[0]), ms(d[len(d)/2]), ms(d[len(d)*9/10]), ms(d[len(d)-1])}, " / ")
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
