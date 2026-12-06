// Package testdaemon 给桌面端的测试编译并启动真实的 birdied（docs/m2/01-plan.md §9）：
// 实例层、daemonctl、test/desktop 都用它。只在测试里用。
//
// 和 test/e2e 的做法一样，但不 import internal/daemon（桌面端的依赖规则）：runtime.json 自己解析。
package testdaemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
)

// Bin 编译当前代码的 birdied（每个测试进程一次），返回可执行文件的路径。
func Bin(t testing.TB) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "bdbin")
		if err != nil {
			buildErr = err
			return
		}
		binPath = filepath.Join(dir, "birdied")
		if runtime.GOOS == "windows" {
			binPath += ".exe"
		}
		cmd := exec.Command("go", "build", "-o", binPath, "github.com/jorben/birdie/cmd/birdied")
		if out, err := cmd.CombinedOutput(); err != nil {
			buildErr = fmt.Errorf("build birdied: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binPath
}

// Runtime 是 runtime.json 里测试要用的部分。
type Runtime struct {
	PID           int    `json:"pid"`
	Listen        string `json:"listen"`
	AdminListen   string `json:"adminListen"`
	ControlSocket string `json:"controlSocket"`
}

// ReadRuntime 读 dir 里的 runtime.json。
func ReadRuntime(dir string) (Runtime, error) {
	var rt Runtime
	b, err := os.ReadFile(filepath.Join(dir, "runtime.json"))
	if err != nil {
		return rt, err
	}
	return rt, json.Unmarshal(b, &rt)
}

// Daemon 是一个正在运行的 birdied。
type Daemon struct {
	t      testing.TB
	Dir    string // 数据目录
	Bin    string
	RT     Runtime
	cmd    *exec.Cmd
	log    *syncBuffer
	exited chan struct{}
}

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

// ShortDir 是一个短路径的临时目录：控制 socket 的路径有长度上限（macOS 103 字节）。
func ShortDir(t testing.TB) string {
	t.Helper()
	d, err := os.MkdirTemp("", "bd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// Start 在 dir 里启动 birdied（推理和管理端口由系统分配），等它就绪。测试结束时停掉。
func Start(t testing.TB, dir string, extra ...string) *Daemon {
	t.Helper()
	return StartOn(t, dir, "127.0.0.1:0", "127.0.0.1:0", extra...)
}

// StartOn 用指定的监听地址启动（重启后保持同一个端口时用）。
func StartOn(t testing.TB, dir, listen, admin string, extra ...string) *Daemon {
	t.Helper()
	d := &Daemon{t: t, Dir: dir, Bin: Bin(t), log: &syncBuffer{}, exited: make(chan struct{})}
	args := append([]string{"serve", "--data-dir", dir, "--listen", listen, "--admin-listen", admin, "--catalog-url", "off"}, extra...)
	d.cmd = exec.Command(d.Bin, args...)
	d.cmd.Stdout, d.cmd.Stderr = d.log, d.log
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = d.cmd.Wait(); close(d.exited) }()
	t.Cleanup(func() {
		d.Kill()
		if t.Failed() {
			t.Logf("birdied log:\n%s", d.log.String())
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if rt, err := ReadRuntime(dir); err == nil && rt.PID == d.cmd.Process.Pid {
			d.RT = rt
			break
		}
		select {
		case <-d.exited:
			t.Fatalf("birdied exited during start\n%s", d.log.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("no runtime.json\n%s", d.log.String())
		}
		time.Sleep(30 * time.Millisecond)
	}
	for {
		resp, err := http.Get("http://" + d.RT.AdminListen + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return d
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("healthz: %v\n%s", err, d.log.String())
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// AdminURL 是管理地址。
func (d *Daemon) AdminURL() string { return "http://" + d.RT.AdminListen }

// Log 是 birdied 到现在的输出。
func (d *Daemon) Log() string { return d.log.String() }

// Exited 报告进程是否已经退出。
func (d *Daemon) Exited() bool {
	select {
	case <-d.exited:
		return true
	default:
		return false
	}
}

// Kill 直接结束进程并等它退出。
func (d *Daemon) Kill() {
	if d.Exited() {
		return
	}
	_ = d.cmd.Process.Kill()
	<-d.exited
}

// Stop 用 birdied stop 优雅停止，等进程退出。
func (d *Daemon) Stop() {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, d.Bin, "stop", "--data-dir", d.Dir).CombinedOutput(); err != nil {
		d.t.Fatalf("birdied stop: %v\n%s", err, out)
	}
	select {
	case <-d.exited:
	case <-time.After(20 * time.Second):
		d.t.Fatal("birdied did not exit after stop")
	}
}

// Run 运行一个子命令（自动带上 --data-dir），返回标准输出。
func (d *Daemon) Run(args ...string) (string, error) {
	cmd := exec.Command(d.Bin, append(args, "--data-dir", d.Dir)...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%v: %s", err, errOut.String())
	}
	return out.String(), nil
}
