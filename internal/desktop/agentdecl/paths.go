// Package agentdecl 是 Agent 声明的引擎（D37，docs/m2/01-plan.md §7.2）：加载和校验声明、解析并限制路径、
// 按格式读写声明里的键、渲染模板、试写差异、生成器。接入、断开、stash、applied、漂移在
// internal/desktop/localhost，它对每个 Agent 只经这里读写文件。
package agentdecl

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/jorben/birdie/pkg/agentdecl"
)

// Env 是引擎看到的环境：主目录、环境变量、平台。测试里换成临时目录。
type Env struct {
	Home   string
	Getenv func(string) string
	GOOS   string
	// Forbidden 是另外的禁区：birdie 自己的两个数据目录（Daemon 的、桌面端的）
	Forbidden []string
}

// SystemEnv 是真实的环境。
func SystemEnv(forbidden ...string) Env {
	h, _ := os.UserHomeDir()
	return Env{Home: h, Getenv: os.Getenv, GOOS: runtime.GOOS, Forbidden: forbidden}
}

func (e Env) getenv(k string) string {
	if e.Getenv == nil {
		return ""
	}
	return e.Getenv(k)
}

// PathError：声明里的路径不允许（越界、含 ..、落在禁区里）。
type PathError struct {
	Path, Why string
}

func (e *PathError) Error() string { return fmt.Sprintf("path %q: %s", e.Path, e.Why) }

// configBases 是一个平台上标准的配置目录：主目录之外，路径只能落在这些下面。
func (e Env) configBases() []string {
	var out []string
	if x := e.getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		out = append(out, x)
	}
	if e.GOOS == "windows" {
		for _, k := range []string{"APPDATA", "LOCALAPPDATA"} {
			if v := e.getenv(k); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

// forbiddenZones 是禁区：birdie 自己的数据目录、shell 的启动文件、~/.ssh、各平台的自启动目录。
// 禁区只是兜底，列不全（§7.2）：非内置的声明按“等同代码”对待，靠的是确认。
func (e Env) forbiddenZones() (dirs, files []string) {
	h := e.Home
	dirs = append(dirs, e.Forbidden...)
	dirs = append(dirs,
		filepath.Join(h, ".ssh"),
		filepath.Join(h, ".gnupg"),
		filepath.Join(h, "Library", "LaunchAgents"),
		filepath.Join(h, ".config", "systemd"),
		filepath.Join(h, ".config", "autostart"),
		filepath.Join(h, ".local", "bin"),
		filepath.Join(h, "bin"),
	)
	if x := e.getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
		dirs = append(dirs, filepath.Join(x, "systemd"), filepath.Join(x, "autostart"))
	}
	if a := e.getenv("APPDATA"); a != "" {
		dirs = append(dirs, filepath.Join(a, "Microsoft", "Windows", "Start Menu"))
	}
	for _, f := range []string{".bashrc", ".bash_profile", ".bash_login", ".profile", ".zshrc", ".zshenv", ".zprofile", ".zlogin",
		".config/fish/config.fish", ".cshrc", ".tcshrc", ".kshrc", ".inputrc", ".gitconfig", ".netrc", ".npmrc", ".pypirc"} {
		files = append(files, filepath.Join(h, filepath.FromSlash(f)))
	}
	if z := e.getenv("ZDOTDIR"); filepath.IsAbs(z) {
		for _, f := range []string{".zshrc", ".zshenv", ".zprofile", ".zlogin"} {
			files = append(files, filepath.Join(z, f))
		}
	}
	files = append(files, filepath.Join(h, "Documents", "PowerShell"), filepath.Join(h, "Documents", "WindowsPowerShell"))
	return dirs, files
}

// within 报告 p 是不是 dir 本身或在它下面。Windows 和 macOS 上不分大小写。
func (e Env) within(p, dir string) bool {
	p, dir = filepath.Clean(p), filepath.Clean(dir)
	if e.GOOS == "windows" || e.GOOS == "darwin" {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// realpath 解析 p 的符号链接：p 还不存在时解析最近的存在的上级，再接上剩下的部分。
// macOS 的临时目录在 /var 下，而 /var 是 /private/var 的链接：比较的两边都要解析（docs/m2/02-lessons.md §4）。
func realpath(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for cur := p; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// Resolve 把文件的路径模板变成绝对路径并检查它（加载时一次，每次读写前再一次：环境变量和符号链接都会变）。
// builtin 为真时，目录来自 Agent 自己的变量（DirEnv）的可以在主目录之外：那是这些 Agent 的合法用法。
func (e Env) Resolve(f agentdecl.File, builtin bool) (string, error) {
	tmpl := f.Path
	if p, ok := f.Paths[e.GOOS]; ok {
		tmpl = p
	}
	if tmpl == "" {
		return "", &PathError{Path: tmpl, Why: "no path for " + e.GOOS}
	}
	if slices.Contains(strings.Split(filepath.ToSlash(tmpl), "/"), "..") {
		return "", &PathError{Path: tmpl, Why: "contains .."}
	}
	var p string
	switch {
	case tmpl == "~" || strings.HasPrefix(tmpl, "~/"):
		if e.Home == "" {
			return "", &PathError{Path: tmpl, Why: "no home directory"}
		}
		p = filepath.Join(e.Home, filepath.FromSlash(strings.TrimPrefix(tmpl, "~")))
	case strings.HasPrefix(tmpl, "${"):
		end := strings.Index(tmpl, "}")
		if end < 0 {
			return "", &PathError{Path: tmpl, Why: "unclosed ${"}
		}
		name, rest := tmpl[2:end], tmpl[end+1:]
		var base string
		switch {
		case name == "XDG_CONFIG_HOME":
			base = e.getenv(name)
			if !filepath.IsAbs(base) {
				base = filepath.Join(e.Home, ".config")
			}
		case name == "APPDATA" || name == "LOCALAPPDATA":
			base = e.getenv(name)
			if base == "" {
				return "", &PathError{Path: tmpl, Why: name + " is not set"}
			}
		case slices.Contains(f.DirEnv, name):
			base = e.getenv(name)
			if !filepath.IsAbs(base) {
				return "", &PathError{Path: tmpl, Why: name + " is not set to an absolute path"}
			}
		default:
			return "", &PathError{Path: tmpl, Why: "${" + name + "} is not ~, XDG_CONFIG_HOME, APPDATA, LOCALAPPDATA or one of dirEnv"}
		}
		p = filepath.Join(base, filepath.FromSlash(rest))
	default:
		return "", &PathError{Path: tmpl, Why: "must start with ~/, ${XDG_CONFIG_HOME}, ${APPDATA}, ${LOCALAPPDATA} or a dirEnv variable"}
	}
	// DirEnv：第一个设了的变量把文件放到那个目录下，文件名不变
	fromVar := false
	for _, v := range f.DirEnv {
		if d := e.getenv(v); d != "" {
			if !filepath.IsAbs(d) {
				return "", &PathError{Path: d, Why: v + " is not an absolute path"}
			}
			p = filepath.Join(d, filepath.Base(p))
			fromVar = true
			break
		}
	}
	return p, e.Check(p, builtin && fromVar)
}

// Check 检查一个解析好的路径：解析符号链接之后仍在主目录或标准配置目录下（anywhere 时不查这一条），
// 并且不在禁区里。
func (e Env) Check(p string, anywhere bool) error {
	real := realpath(p)
	dirs, files := e.forbiddenZones()
	for _, d := range dirs {
		if d != "" && (e.within(p, d) || e.within(real, realpath(d)) || e.within(realpath(d), real)) {
			return &PathError{Path: p, Why: "inside " + d + ", which agent declarations may not touch"}
		}
	}
	for _, f := range files {
		if e.within(p, f) || e.within(real, realpath(f)) {
			return &PathError{Path: p, Why: "a shell start-up or credentials file, which agent declarations may not touch"}
		}
	}
	if anywhere {
		return nil
	}
	bases := append([]string{e.Home}, e.configBases()...)
	for _, b := range bases {
		if b != "" && e.within(real, realpath(b)) && real != realpath(b) {
			return nil
		}
	}
	return &PathError{Path: p, Why: "not under the home directory or a standard config directory once links are followed"}
}

// ErrNotAllowed 包住所有路径错误，方便 errors.Is。
var ErrNotAllowed = errors.New("path not allowed")

func (e *PathError) Unwrap() error { return ErrNotAllowed }
