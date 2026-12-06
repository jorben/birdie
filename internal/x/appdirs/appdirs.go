// Package appdirs 算出 birdie 的目录：Daemon 的默认数据目录和桌面端自己的目录。
//
// 两边的规则放在一处，是为了能用一条测试守住“桌面端的目录不等于、也不在 Daemon 的数据目录里”
// （docs/m2/01-plan.md §4.3）：那个目录只有 Daemon 写（D34），卸载时“删除桌面端自己的数据”
// 也不能删到它。只依赖标准库，Daemon 和桌面端都能用。
//
// 函数都按传入的 goos 和环境变量计算，测试可以在一个平台上算出三个平台的结果。
package appdirs

import (
	"os"
	"path/filepath"
	"strings"
)

// 目录名。dev 构建的和正式版的分开（D33）。
const (
	DaemonName     = "birdie"
	DaemonDevName  = "birdie-dev"
	DesktopName    = "birdie-desktop"
	DesktopDevName = "birdie-desktop-dev"
)

// Getenv 读环境变量，测试里换成假的。
type Getenv func(string) string

// Daemon 是 Daemon 的默认数据目录：Windows 是 %APPDATA%\<名字>；其余平台（包括 macOS）是
// $XDG_CONFIG_HOME/<名字>（必须是绝对路径），未设置时 ~/.config/<名字>。名字正式版是 birdie，
// dev 构建是 birdie-dev。取不到主目录时返回 ""。
func Daemon(goos string, getenv Getenv, dev bool) string {
	name := DaemonName
	if dev {
		name = DaemonDevName
	}
	if goos == "windows" {
		if a := getenv("APPDATA"); a != "" {
			return join(goos, a, name)
		}
	}
	if x := getenv("XDG_CONFIG_HOME"); x != "" && isAbs(goos, x) {
		return join(goos, x, name)
	}
	h := home(goos, getenv)
	if h == "" {
		return ""
	}
	return join(goos, h, ".config", name)
}

// Desktop 是桌面端自己的目录（docs/m2/01-plan.md §4.3）。
type Desktop struct {
	Data string // 配置和状态：instances.json、prefs.json、agents/
	Bin  string // 本地 Daemon 实际运行的 birdied
	Logs string // desktop.log，以及 MyGo 的 crash.log
	// Local：Windows 上 Bin、Logs 的上一级 %LOCALAPPDATA%\birdie-desktop，也是桌面端自己的目录；
	// 其余平台 Bin、Logs 在 Data 下面，为空
	Local string
}

// DesktopDirs 算出桌面端的目录：
//
//	macOS    ~/Library/Application Support/birdie-desktop，bin、logs 在它下面
//	Linux    $XDG_CONFIG_HOME/birdie-desktop（必须是绝对路径），未设置时 ~/.config/birdie-desktop
//	Windows  配置和状态在 %APPDATA%\birdie-desktop；bin、logs 在 %LOCALAPPDATA%\birdie-desktop，
//	         可执行文件和日志不进漫游配置
//
// dev 构建的目录名加 -dev。取不到主目录时 ok 为 false。
func DesktopDirs(goos string, getenv Getenv, dev bool) (d Desktop, ok bool) {
	name := DesktopName
	if dev {
		name = DesktopDevName
	}
	h := home(goos, getenv)
	switch goos {
	case "windows":
		roaming, local := getenv("APPDATA"), getenv("LOCALAPPDATA")
		if roaming == "" && h != "" {
			roaming = join(goos, h, "AppData", "Roaming")
		}
		if local == "" && h != "" {
			local = join(goos, h, "AppData", "Local")
		}
		if roaming == "" || local == "" {
			return Desktop{}, false
		}
		return Desktop{
			Data:  join(goos, roaming, name),
			Bin:   join(goos, local, name, "bin"),
			Logs:  join(goos, local, name, "logs"),
			Local: join(goos, local, name),
		}, true
	case "darwin":
		if h == "" {
			return Desktop{}, false
		}
		data := join(goos, h, "Library", "Application Support", name)
		return Desktop{Data: data, Bin: join(goos, data, "bin"), Logs: join(goos, data, "logs")}, true
	default:
		base := getenv("XDG_CONFIG_HOME")
		if base == "" || !isAbs(goos, base) {
			if h == "" {
				return Desktop{}, false
			}
			base = join(goos, h, ".config")
		}
		data := join(goos, base, name)
		return Desktop{Data: data, Bin: join(goos, data, "bin"), Logs: join(goos, data, "logs")}, true
	}
}

// All 是 d 的全部目录。
func (d Desktop) All() []string { return []string{d.Data, d.Bin, d.Logs} }

// Roots 是桌面端独占的最上层目录，卸载时整个删掉（§5.6）。只删 All 会在 Windows 上留下
// %LOCALAPPDATA%\birdie-desktop 这个空目录（CI 的安装包检查发现的）。
func (d Desktop) Roots() []string {
	if d.Local != "" {
		return []string{d.Data, d.Local}
	}
	return []string{d.Data}
}

// Overlaps 报告 a、b 是否是同一个目录，或者一个在另一个里面。Windows 和 macOS 的文件系统
// 默认不分大小写，这两个平台上按不分大小写比较。
func Overlaps(goos, a, b string) bool {
	a, b = clean(goos, a), clean(goos, b)
	if goos == "windows" || goos == "darwin" {
		a, b = strings.ToLower(a), strings.ToLower(b)
	}
	sep := separator(goos)
	return a == b || strings.HasPrefix(a, b+sep) || strings.HasPrefix(b, a+sep)
}

func home(goos string, getenv Getenv) string {
	if h := getenv("HOME"); h != "" {
		return h
	}
	if goos == "windows" {
		if h := getenv("USERPROFILE"); h != "" {
			return h
		}
	}
	h, _ := os.UserHomeDir()
	return h
}

// join、isAbs、clean 按 goos 的路径规则处理：在 macOS 上也要能算出 Windows 的路径。
func join(goos string, elem ...string) string {
	if goos != "windows" {
		return filepath.ToSlash(filepath.Join(elem...))
	}
	return clean(goos, strings.Join(elem, `\`))
}

func isAbs(goos, p string) bool {
	if goos != "windows" {
		return strings.HasPrefix(p, "/")
	}
	p = strings.ReplaceAll(p, "/", `\`)
	return strings.HasPrefix(p, `\\`) || len(p) >= 3 && p[1] == ':' && p[2] == '\\'
}

func clean(goos, p string) string {
	if goos != "windows" {
		return strings.TrimSuffix(filepath.ToSlash(filepath.Clean(p)), "/")
	}
	p = strings.ReplaceAll(p, "/", `\`)
	for strings.Contains(p[min(2, len(p)):], `\\`) {
		p = p[:min(2, len(p))] + strings.ReplaceAll(p[min(2, len(p)):], `\\`, `\`)
	}
	return strings.TrimSuffix(p, `\`)
}

func separator(goos string) string {
	if goos == "windows" {
		return `\`
	}
	return "/"
}
