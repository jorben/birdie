package proc

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000 // CREATE_NO_WINDOW

var getConsoleWindow = syscall.NewLazyDLL("kernel32.dll").NewProc("GetConsoleWindow")

// hasConsole 报告桌面端有没有可以和子进程共享的控制台：从资源管理器启动的 GUI 程序没有，
// 从终端启动的有。每次都问：控制台可能是运行中途才附上的。
var hasConsole = func() bool {
	h, _, _ := getConsoleWindow.Call()
	return h != 0
}

// hide 在没有控制台可以共享时，让 cmd 带着一个没有窗口的控制台启动。保留 cmd 已有的标志。
func hide(cmd *exec.Cmd) {
	if hasConsole() {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
