package birdied

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/control"
	"github.com/jorben/birdie/pkg/api"
)

// stopPoll 是等 Daemon 退出时探测控制 socket 的间隔。
const stopPoll = 100 * time.Millisecond

// runStop 经控制 socket 请正在运行的 Daemon 优雅退出（docs/m2/01-plan.md §5.8）：和 SIGTERM 一样，
// 停止接受新连接，等进行中的请求结束，最多 --shutdown-timeout。Windows 上没法给别的进程发 SIGTERM，
// 桌面端的停止、重启、升级、卸载都走这一条。
//
// 默认等到 Daemon 真的退出（控制 socket 不再应答）才返回，--wait 是最多等多久；--no-wait 发起就返回。
// 退出码：0 已退出（或 --no-wait 时已接受）；2 本来就没在运行；5 等超时，Daemon 还在退出；其余同其他运维子命令。
func runStop(args []string, stdout, stderr io.Writer) int {
	var cfg config.Config
	fs := flag.NewFlagSet("birdied stop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg.BindClient(fs, os.Getenv)
	wait := fs.Duration("wait", 2*time.Minute, "how long to wait for the daemon to exit")
	noWait := fs.Bool("no-wait", false, "return once the daemon accepted the request")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "birdied stop: unexpected argument %q\n", pos[0])
		return exitUsage
	}
	if err := cfg.Finish(); err != nil {
		fmt.Fprintln(stderr, "birdied stop:", err)
		return exitUsage
	}
	c := control.NewClient(cfg.ControlSocket)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	var out api.ControlStopping
	err := c.Do(ctx, http.MethodPost, "/stop", nil, &out)
	cancel()
	if err != nil {
		return reportControlError(stderr, err)
	}
	result := stopResult{ProcessID: out.ProcessID, InstanceID: out.InstanceID, Stopped: false}
	if !*noWait {
		result.Stopped = waitStopped(c, *wait)
	}
	if *asJSON {
		printJSON(stdout, result)
	} else if *noWait {
		fmt.Fprintf(stdout, "birdied (pid %d) is stopping\n", out.ProcessID)
	} else if result.Stopped {
		fmt.Fprintf(stdout, "birdied (pid %d) stopped\n", out.ProcessID)
	}
	if !*noWait && !result.Stopped {
		fmt.Fprintf(stderr, "birdied stop: pid %d is still stopping after %s\n", out.ProcessID, *wait)
		return 5
	}
	return 0
}

type stopResult struct {
	ProcessID  int    `json:"pid"`
	InstanceID string `json:"instanceId"`
	// Stopped：控制 socket 已经不再应答（--no-wait 时为 false）
	Stopped bool `json:"stopped"`
}

// waitStopped 等控制 socket 不再应答。Daemon 在所有请求结束、清理完 runtime.json 和 socket 之后
// 才退出，socket 不在了就是退出完成（runtime.json 和数据目录的锁此时也已释放）。
func waitStopped(c *control.Client, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var v api.ControlVersion
		err := c.Do(ctx, http.MethodGet, "/version", nil, &v)
		cancel()
		if errors.Is(err, control.ErrNotRunning) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(stopPoll)
	}
}
