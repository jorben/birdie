// Package daemonctl 管理本地 Daemon（docs/m2/01-plan.md §5）：用户级服务（launchd、systemd --user、
// 任务计划）的安装、启动、停止、升级和回滚、卸载，端口冲突，出站代理，日志。
//
// 服务是否装上以系统的记录为准，不另存一份；是否在运行一律经控制 socket 和 /healthz 判断，
// 三个平台一样（Windows 任务计划的状态文字随系统语言变，不解析它）。停止一律用 birdied stop：
// Windows 上没法给别的进程发 SIGTERM，结束任务等于直接终止，进行中的流会断（§5.6）。
package daemonctl

import (
	"errors"
	"fmt"
	"strings"
)

// DefinitionVersion 是服务定义的格式版本，写进每份定义的标记里。改了定义的内容（参数、
// 重启策略、ProcessType……）就加一：桌面端启动时发现旧版本的定义就重写（docs/m2/02-lessons.md
// §2，magpie #2961：只改新写的定义，已经装上的没人管）。
const DefinitionVersion = 1

// marker 是服务定义里的版本标记（各平台写在注释或描述里）。
func marker(v int) string { return fmt.Sprintf("birdie-service-definition: %d", v) }

// Definition 是一个用户级服务要运行的东西。
type Definition struct {
	Name string   // 服务名：launchd 的 Label、systemd 的 unit 名（不带 .service）、任务计划的任务名
	Exe  string   // 可执行文件的绝对路径
	Args []string // 参数
	Env  []string // KEY=value，出站代理等（§5.7）
	// Description 是给人看的说明
	Description string
}

// ErrUnsupported：这个系统上没法安装用户级服务。Reason 是给用户看的原因（英文，界面另有翻译）。
type ErrUnsupported struct {
	Kind   string // "no-systemd"、"wsl-without-systemd"、"no-user-bus"
	Reason string
}

func (e *ErrUnsupported) Error() string { return e.Reason }

// ErrNotInstalled：服务没装。
var ErrNotInstalled = errors.New("the service is not installed")

// Manager 是一种用户级服务管理器。
type Manager interface {
	// Kind 是 "launchd"、"systemd"、"schtasks"。
	Kind() string
	// Check 报告这个系统能不能用它（Linux 上没有 systemd --user 时返回 *ErrUnsupported）。
	Check() error
	// Installed 报告服务装了没有，以及装上的定义的版本（没有标记时是 0）。
	Installed(name string) (installed bool, version int, err error)
	// Install 写入并注册服务定义，登录时自动启动。已经装上的被替换（正在运行的那个不受影响，
	// 下次启动才用新的定义）。不启动。
	Install(def Definition) error
	// Start 启动服务（已经在运行时什么都不做）。
	Start(name string) error
	// Uninstall 注销并删除服务定义。服务应该已经用 birdied stop 停掉；还在运行的会被结束。
	// 没装时不算错。
	Uninstall(name string) error
	// File 是服务定义所在的文件（任务计划没有文件，返回 ""）。
	File(name string) string
}

// quoteWindowsArg 按 Windows 命令行的规则给一个参数加引号（CommandLineToArgvW 的反向）。
func quoteWindowsArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\v\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, r := range s {
		switch r {
		case '\\':
			slashes++
			continue
		case '"':
			b.WriteString(strings.Repeat(`\`, 2*slashes+1))
			b.WriteByte('"')
		default:
			b.WriteString(strings.Repeat(`\`, slashes))
			b.WriteRune(r)
		}
		slashes = 0
	}
	b.WriteString(strings.Repeat(`\`, 2*slashes))
	b.WriteByte('"')
	return b.String()
}
