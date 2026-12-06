package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	mainModule   = "github.com/jorben/birdie"
	pluginModule = mainModule + "/pkg/plugin"
	birdiedPkg   = mainModule + "/pkg/birdied"
	pureMain     = mainModule + "/cmd/birdied"
	// buildModule 是生成的 go.mod 的 module 路径；birdied 据此认出自己是自定义构建（GET /info 的 build）
	buildModule = "birdie.build/birdied"
	// zeroVersion 是 replace 到本地目录的模块在 require 里写的版本
	zeroVersion = "v0.0.0-00010101000000-000000000000"
)

// risk 是构建时的安全提示（docs/architecture.md §2.5、D25）。
const risk = `Every plugin is a community plugin, whoever wrote it. A plugin is compiled
into birdied and runs with all of birdied's rights: it can read every request
and reply that passes through, every stored credential (provider keys and
subscription tokens) and any file in the data directory; it can reach any host
and start programs. Signing in to a vendor's subscription through a plugin may
break the vendor's terms and get the account suspended.
Build only plugins you trust. Each new plugin module still waits for the
owner's confirmation in birdied before it serves anything.`

// pluginSpec 是一个 --with。
type pluginSpec struct {
	Module  string
	Version string // 空表示 latest
	Path    string // 不为空时 replace 到这个本地目录
}

func (p pluginSpec) String() string {
	switch {
	case p.Path != "":
		return p.Module + " => " + p.Path
	case p.Version != "":
		return p.Module + "@" + p.Version
	}
	return p.Module + "@latest"
}

// parseWith 解析 module、module@version 或 module=path。
func parseWith(s string) (pluginSpec, error) {
	s = strings.TrimSpace(s)
	var p pluginSpec
	if mod, path, ok := strings.Cut(s, "="); ok {
		p.Module, p.Path = mod, path
		if path == "" {
			return p, fmt.Errorf("--with %q: no path after =", s)
		}
	} else if mod, ver, ok := strings.Cut(s, "@"); ok {
		p.Module, p.Version = mod, ver
		if ver == "" {
			return p, fmt.Errorf("--with %q: no version after @", s)
		}
	} else {
		p.Module = s
	}
	if p.Module == "" || strings.ContainsAny(p.Module, " \t@=") || !strings.Contains(p.Module, ".") {
		return p, fmt.Errorf("--with %q: want module, module@version or module=path", s)
	}
	if p.Module == mainModule || strings.HasPrefix(p.Module, mainModule+"/pkg/") || strings.HasPrefix(p.Module, mainModule+"/cmd/") || strings.HasPrefix(p.Module, mainModule+"/internal/") {
		return p, fmt.Errorf("--with %q: that is part of birdie itself, not a plugin", s)
	}
	return p, nil
}

type options struct {
	birdie      string // 版本，或本地主仓库的路径
	plugins     []pluginSpec
	out         string
	accept      string
	interactive bool
	stdin       io.Reader
	stdout      io.Writer
	stderr      io.Writer
}

// localBirdie 报告 --birdie 是不是本地主仓库，是的话返回绝对路径。
func localBirdie(s string) (string, bool, error) {
	looksLikePath := strings.HasPrefix(s, ".") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~") || filepath.IsAbs(s) || strings.ContainsRune(s, os.PathSeparator)
	if !looksLikePath {
		if st, err := os.Stat(filepath.Join(s, "go.mod")); err != nil || st.IsDir() {
			return "", false, nil
		}
	}
	if strings.HasPrefix(s, "~/") {
		home, _ := os.UserHomeDir()
		s = filepath.Join(home, s[2:])
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return "", false, err
	}
	b, err := os.ReadFile(filepath.Join(abs, "go.mod"))
	if err != nil {
		return "", false, errUsage{fmt.Sprintf("--birdie %s: not a birdie checkout (%v)", s, err)}
	}
	if modulePath(b) != mainModule {
		return "", false, errUsage{fmt.Sprintf("--birdie %s: its go.mod is module %q, not %s", s, modulePath(b), mainModule)}
	}
	if _, err := os.Stat(filepath.Join(abs, "pkg", "plugin", "go.mod")); err != nil {
		return "", false, errUsage{fmt.Sprintf("--birdie %s: no pkg/plugin/go.mod in it", s)}
	}
	return abs, true, nil
}

// modulePath 读 go.mod 里的 module 行。
func modulePath(gomod []byte) string {
	sc := bufio.NewScanner(bytes.NewReader(gomod))
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`)
		}
	}
	return ""
}

// goCmd 在 dir 里执行 go：不用调用者的 go.work，按需改 go.mod，纯 Go。
func goCmd(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "CGO_ENABLED=0")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("go %s:\n%s", strings.Join(args, " "), msg)
	}
	return out.Bytes(), nil
}

func build(o options) error {
	local, isLocal, err := localBirdie(o.birdie)
	if err != nil {
		return err
	}
	for i, p := range o.plugins {
		if p.Path == "" {
			continue
		}
		abs, err := filepath.Abs(p.Path)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(filepath.Join(abs, "go.mod"))
		if err != nil {
			return errUsage{fmt.Sprintf("--with %s: %v", p, err)}
		}
		if got := modulePath(b); got != p.Module {
			return errUsage{fmt.Sprintf("--with %s: the go.mod there is module %q", p, got)}
		}
		o.plugins[i].Path = abs
	}
	work, err := os.MkdirTemp("", "birdie-build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	// go.mod、main.go
	if err := os.WriteFile(filepath.Join(work, "go.mod"), []byte("module "+buildModule+"\n\ngo 1.27.3\n"), 0o644); err != nil {
		return err
	}
	mainGo := generateMain(o.plugins)
	if err := os.WriteFile(filepath.Join(work, "main.go"), []byte(mainGo), 0o644); err != nil {
		return err
	}
	var edit []string
	var get []string
	if isLocal {
		edit = append(edit, "-replace="+mainModule+"="+local, "-replace="+pluginModule+"="+filepath.Join(local, "pkg", "plugin"), "-require="+mainModule+"@"+zeroVersion)
	} else {
		get = append(get, mainModule+"@"+o.birdie)
	}
	for _, p := range o.plugins {
		switch {
		case p.Path != "":
			edit = append(edit, "-replace="+p.Module+"="+p.Path, "-require="+p.Module+"@"+zeroVersion)
		case p.Version != "":
			get = append(get, p.Module+"@"+p.Version)
		default:
			get = append(get, p.Module+"@latest")
		}
	}
	fmt.Fprintf(o.stderr, "birdie-build: birdie %s, %d plugin(s); resolving modules\n", o.birdie, len(o.plugins))
	if len(edit) > 0 {
		if _, err := goCmd(work, append([]string{"mod", "edit"}, edit...)...); err != nil {
			return err
		}
	}
	if len(get) > 0 {
		if _, err := goCmd(work, append([]string{"get"}, get...)...); err != nil {
			return err
		}
	}
	if _, err := goCmd(work, "mod", "tidy"); err != nil {
		return err
	}

	listed := []string{mainModule}
	for _, p := range o.plugins {
		listed = append(listed, p.Module)
	}
	mods, err := listModules(work, listed...)
	if err != nil {
		return err
	}
	if err := checkBirdieVersion(work, o, isLocal, mods); err != nil {
		return err
	}
	if err := checkImports(work, o.plugins); err != nil {
		return err
	}
	if err := checkPluginAPI(work, o.plugins); err != nil {
		return err
	}
	if err := confirm(o, mods); err != nil {
		return err
	}

	out, err := filepath.Abs(o.out)
	if err != nil {
		return err
	}
	target := "."
	if len(o.plugins) == 0 {
		// 纯净版：直接编主仓库的 cmd/birdied，二进制和官方的一样（GET /info 报 official）
		target = pureMain
	}
	fmt.Fprintf(o.stderr, "birdie-build: building %s\n", out)
	if _, err := goCmd(work, "build", "-trimpath", "-o", out, target); err != nil {
		return err
	}
	keep := out + ".build"
	if err := os.MkdirAll(keep, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"go.mod", "go.sum", "main.go"} {
		b, err := os.ReadFile(filepath.Join(work, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue // 纯标准库的依赖没有 go.sum
			}
			return err
		}
		if err := os.WriteFile(filepath.Join(keep, name), b, 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(o.stdout, "built %s\n", out)
	fmt.Fprintf(o.stdout, "  go.mod, go.sum and main.go: %s\n", keep)
	fmt.Fprintf(o.stdout, "  check what is in it: go version -m %s\n", out)
	return nil
}

// generateMain 是生成的 main.go：只 import 插件，调用 birdied.Main()。
func generateMain(plugins []pluginSpec) string {
	var b strings.Builder
	b.WriteString("// Code generated by birdie-build. DO NOT EDIT.\n\npackage main\n\nimport (\n\t\"" + birdiedPkg + "\"\n")
	if len(plugins) > 0 {
		b.WriteString("\n")
	}
	for _, p := range plugins {
		b.WriteString("\t_ \"" + p.Module + "\"\n")
	}
	b.WriteString(")\n\nfunc main() { birdied.Main() }\n")
	return b.String()
}

// module 是 go list -m 的一项。
type module struct {
	Path    string
	Version string
	Sum     string
	Replace *module
	Main    bool
}

// listModules 列出 dir 的构建里这几个模块（主 module 和插件）选中的版本。只列用得到的，不列 all：
// all 包括主 module 里只给桌面端用的第三方模块（MyGo 等），列它们要下载这些模块的元数据，
// 而 birdied 一个都不链接（docs/m2/01-plan.md §3）。
func listModules(dir string, paths ...string) (map[string]module, error) {
	b, err := goCmd(dir, append([]string{"list", "-m", "-json"}, paths...)...)
	if err != nil {
		return nil, err
	}
	out := map[string]module{}
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var m module
		if err := dec.Decode(&m); err != nil {
			return nil, err
		}
		out[m.Path] = m
	}
	return out, nil
}

func (m module) String() string {
	if m.Replace != nil {
		if m.Replace.Version == "" {
			return m.Path + " => " + m.Replace.Path
		}
		return m.Path + " => " + m.Replace.Path + "@" + m.Replace.Version
	}
	return m.Path + "@" + m.Version
}

// confirm 列出插件和风险说明；终端里要用户输入 yes，非交互时要 --accept-community-plugins=yes（D25）。
func confirm(o options, mods map[string]module) error {
	if len(o.plugins) == 0 {
		return nil
	}
	var names []string
	for _, p := range o.plugins {
		if m, ok := mods[p.Module]; ok {
			names = append(names, m.String())
		} else {
			names = append(names, p.String())
		}
	}
	sort.Strings(names)
	w := o.stderr
	fmt.Fprintln(w, "\nThese plugins will be compiled into birdied:")
	for _, n := range names {
		fmt.Fprintln(w, "  "+n)
	}
	fmt.Fprint(w, "\n"+risk+"\n\n")
	if o.accept == "yes" {
		fmt.Fprintln(w, "Accepted with --accept-community-plugins=yes.")
		return nil
	}
	if !o.interactive {
		return fmt.Errorf("not run in a terminal: pass --accept-community-plugins=yes to build these plugins")
	}
	fmt.Fprint(w, "Type yes to build: ")
	line, _ := bufio.NewReader(o.stdin).ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		return fmt.Errorf("not confirmed; nothing was built")
	}
	return nil
}
