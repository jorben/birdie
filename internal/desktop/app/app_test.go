package app

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"github.com/jorben/birdie/internal/desktop/pages"
)

// 正式版和 dev 构建的身份每一项都不同（D33）：应用名（单实例锁）、bundle id（钥匙串）、服务名、端口、key 名。
func TestIdentity(t *testing.T) {
	rel, dev := IdentityFor(false), IdentityFor(true)
	want := Identity{Name: "birdie", BundleID: "io.github.jorben.birdie", Service: "io.github.jorben.birdie.daemon", Listen: 3525, AdminListen: 3526}
	if rel != want {
		t.Errorf("正式版：%+v", rel)
	}
	if dev.Name != "birdie Dev" || dev.BundleID != "io.github.jorben.birdie.dev" || dev.Service != "io.github.jorben.birdie.dev.daemon" ||
		dev.Listen != 3535 || dev.AdminListen != 3536 || dev.KeySuffix != "-dev" || !dev.Dev {
		t.Errorf("dev 构建：%+v", dev)
	}
	if !Current().Dev {
		t.Error("go test 应该是 dev 构建（mygo.IsDev）")
	}
}

// 单实例锁按应用名区分：同名的第二个进程拿不到锁（把命令行交给第一个），dev 构建和正式版的名字
// 不同，各拿各的。用子进程跑 MyGo 真实的 RequestSingleInstanceLock；名字加了测试专用的后缀，
// 不会碰到本机正在运行的 birdie。
func TestSingleInstanceLockByName(t *testing.T) {
	if os.Getenv("BIRDIE_LOCK_CHILD") != "" {
		return // 子进程走 TestMain 之前的分支，见 lockChild
	}
	suffix := fmt.Sprintf(" locktest %d", os.Getpid())
	rel, dev := IdentityFor(false).Name+suffix, IdentityFor(true).Name+suffix
	holder := startLockChild(t, rel)
	defer holder.stop()
	if got := runLockChild(t, rel); got != "second" {
		t.Errorf("同名的第二个实例：%s", got)
	}
	// 正式版拿着锁时，dev 构建照样启动
	if got := runLockChild(t, dev); got != "first" {
		t.Errorf("正式版在运行时启动 dev 构建：%s", got)
	}
}

type lockProc struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
}

func (p *lockProc) stop() { p.cancel(); _ = p.cmd.Wait() }

// startLockChild 启动一个拿着锁不放的子进程，等它报告拿到了锁。
func startLockChild(t *testing.T, name string) *lockProc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "BIRDIE_LOCK_CHILD="+name, "BIRDIE_LOCK_HOLD=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line := make(chan string, 1)
	go func() {
		b := make([]byte, 64)
		n, _ := out.Read(b)
		line <- strings.TrimSpace(string(b[:n]))
	}()
	select {
	case got := <-line:
		if got != "first" {
			cancel()
			t.Fatalf("持锁的子进程 %q：%s", name, got)
		}
	case <-time.After(20 * time.Second):
		cancel()
		t.Fatal("持锁的子进程没有回应")
	}
	return &lockProc{cmd: cmd, cancel: cancel}
}

func runLockChild(t *testing.T, name string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "BIRDIE_LOCK_CHILD="+name)
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("子进程 %q：%v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func TestMain(m *testing.M) {
	if name := os.Getenv("BIRDIE_LOCK_CHILD"); name != "" {
		lockChild(name)
		return
	}
	os.Exit(m.Run())
}

// lockChild 是子进程：设应用名，请求单实例锁，输出 first 或 second；BIRDIE_LOCK_HOLD 时拿着锁等到被杀。
func lockChild(name string) {
	mygo.App.SetName(name)
	if !mygo.App.RequestSingleInstanceLock() {
		fmt.Println("second")
		os.Exit(0)
	}
	fmt.Println("first")
	if os.Getenv("BIRDIE_LOCK_HOLD") != "" {
		select {}
	}
	os.Exit(0)
}

func TestPrefs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	p, err := loadPrefs(path)
	if err != nil || p.theme() != pages.ThemeSystem || p.page() != pages.Agents {
		t.Fatalf("没有文件时：%+v, %v", p, err)
	}
	p.Theme, p.Page = themeNames[pages.ThemeDark], pages.Usage.ID()
	if err := savePrefs(path, p); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("权限：%v, %v", fi.Mode(), err)
	}
	q, err := loadPrefs(path)
	if err != nil || q.theme() != pages.ThemeDark || q.page() != pages.Usage {
		t.Fatalf("读回：%+v, %v", q, err)
	}
	// 不认识的值按默认值
	if (prefs{Theme: "sepia", Page: "nope"}).theme() != pages.ThemeSystem || (prefs{Page: "nope"}).page() != pages.Agents {
		t.Fatal("不认识的值没有退回默认值")
	}
	// 坏文件且没有可用的 .bak：默认值，同时报错让调用方记日志
	bad := filepath.Join(t.TempDir(), "prefs.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := loadPrefs(bad); err == nil || p.theme() != pages.ThemeSystem {
		t.Fatalf("坏文件：%+v, %v", p, err)
	}
}

func TestCloseHides(t *testing.T) {
	for _, c := range []struct{ tray, quitting, hides bool }{
		{true, false, true},   // 有托盘：隐藏
		{false, false, false}, // 没有托盘（GNOME 没有托盘宿主）：关掉，应用退出
		{true, true, false},   // 正在退出：不拦
		{false, true, false},
	} {
		if got := closeHides(c.tray, c.quitting); got != c.hides {
			t.Errorf("closeHides(tray=%v, quitting=%v) = %v", c.tray, c.quitting, got)
		}
	}
}

func TestParseHasOwner(t *testing.T) {
	for out, want := range map[string]bool{
		"(true,)\n":  true,
		"(false,)\n": false,
		"method return time=1.0 sender=org.freedesktop.DBus -> destination=:1.9 serial=3 reply_serial=2\n   boolean true\n": true,
		"   boolean false\n": false,
		"":                   false,
	} {
		if got := parseHasOwner(out); got != want {
			t.Errorf("parseHasOwner(%q) = %v", out, got)
		}
	}
}

func TestTrayIcon(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(trayIcon()))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("尺寸 %v", b)
	}
	inked := 0
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a != 0 {
				if r|g|bl != 0 {
					t.Fatalf("模板图标只能有黑色：(%d,%d)", x, y)
				}
				inked++
			}
		}
	}
	if inked < 100 || inked > 600 {
		t.Fatalf("图形的像素数 %d 不对", inked)
	}
}
