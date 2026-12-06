// Package proc 生成桌面端运行的子进程：birdied 的子命令、系统工具（launchctl、systemctl、schtasks）。
// 一律经这里，不直接用 os/exec，这样 Windows 上它们都不弹窗口（docs/m2/01-plan.md §3、迁移清单 §4.2）。
//
// 参照 magpie internal/proc 的 proc.go、proc_windows.go，只取不弹窗口这一部分：桌面端在 Windows 上
// 是 GUI 程序，没有控制台；它启动的控制台程序（birdied.exe、schtasks.exe）会被系统分配一个新的
// 控制台，也就是一个窗口，每运行一次闪一下。没有控制台可以共享时带上 CREATE_NO_WINDOW，子进程得到
// 一个没有窗口的控制台。从终端启动的桌面端照常共享那个控制台。子进程的输出都经管道读回，
// 没有窗口的控制台不影响。
package proc

import (
	"context"
	"os/exec"
	"time"
)

// Command 是 exec.Command，Windows 上不弹窗口。
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	hide(cmd)
	return cmd
}

// CommandContext 是 exec.CommandContext，Windows 上不弹窗口。ctx 结束时进程被杀，
// 它的输出管道再过 2 秒关闭（magpie #123：子进程留下的孙进程会一直占着管道）。
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	hide(cmd)
	return cmd
}
