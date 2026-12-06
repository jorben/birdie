package deptest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot 从当前目录向上找主 module 的 go.mod。
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if isMainModule(filepath.Join(dir, "go.mod")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("找不到主 module 的 go.mod")
		}
		dir = parent
	}
}

// isMainModule 报告 path 是不是主 module 的 go.mod。逐行比较并去掉空白：
// Windows 上签出的文件可能是 CRLF 换行。
func isMainModule(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "module "+mainModule {
			return true
		}
	}
	return false
}

// goList 在 dir 下执行 `go list -deps -json ./...`。
func goList(t *testing.T, dir string, env ...string) Graph {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-json", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list 在 %s 失败：%v\n%s", dir, err, stderr.String())
	}
	var pkgs []Package
	dec := json.NewDecoder(&stdout)
	for {
		var p Package
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		t.Fatalf("go list 在 %s 没有返回任何包", dir)
	}
	return newGraph(pkgs)
}

func report(t *testing.T, bad []string) {
	t.Helper()
	for _, b := range bad {
		t.Error(b)
	}
}

func TestMainModule(t *testing.T) {
	report(t, MainModuleRules(goList(t, repoRoot(t))))
}

func TestPluginModule(t *testing.T) {
	// GOWORK=off：确认 pkg/plugin 脱离 go.work 也是独立的
	report(t, PluginModuleRules(goList(t, filepath.Join(repoRoot(t), "pkg", "plugin"), "GOWORK=off")))
}

// 下面用构造的依赖图确认每条规则真的能报出违规。

func mod(path string) *struct{ Path string } { return &struct{ Path string }{path} }

func pkg(path, module string, deps ...string) Package {
	return Package{ImportPath: path, Module: mod(module), Deps: deps}
}

// imp 是直接 import 了 deps 的包（Imports 和 Deps 都是 deps）。
func imp(path, module string, deps ...string) Package {
	return Package{ImportPath: path, Module: mod(module), Imports: deps, Deps: deps}
}

func std(path string) Package { return Package{ImportPath: path, Standard: true} }

func TestRulesCatchViolations(t *testing.T) {
	cases := []struct {
		name string
		pkgs []Package
		want string
	}{
		{"daemon imports desktop", []Package{
			pkg(daemonPkgs+"/gateway", mainModule, desktopPkgs+"/localhost"),
			pkg(desktopPkgs+"/localhost", mainModule),
		}, "internal/daemon/gateway 依赖了"},
		{"x imports daemon", []Package{
			pkg(xPkgs+"/steady", mainModule, daemonPkgs+"/store"),
			pkg(daemonPkgs+"/store", mainModule),
		}, "internal/x/steady 依赖了"},
		{"desktop imports daemon", []Package{
			pkg(desktopPkgs+"/pages", mainModule, daemonPkgs+"/api"),
			pkg(daemonPkgs+"/api", mainModule),
		}, "internal/desktop/pages 依赖了"},
		{"desktop imports pkg/plugin", []Package{
			pkg(desktopPkgs+"/pages", mainModule, pluginModule),
			pkg(pluginModule, pluginModule),
		}, "internal/desktop/pages 依赖了 " + pluginModule},
		{"birdied links mygo", []Package{
			pkg(birdiedCmd, mainModule, "github.com/egoist/mygo/ui"),
			pkg("github.com/egoist/mygo/ui", "github.com/egoist/mygo"),
		}, "cmd/birdied 依赖了 github.com/egoist/mygo/ui"},
		{"pkg/api imports non-decl", []Package{
			pkg(apiPkg, mainModule, "fmt", pluginModule),
			std("fmt"),
			pkg(pluginModule, pluginModule),
		}, "pkg/api 只能依赖标准库和 pkg/plugin/decl"},
		{"desktop entry imports daemon", []Package{
			pkg(desktopCmd, mainModule, daemonPkgs+"/api"),
			pkg(daemonPkgs+"/api", mainModule),
		}, "cmd/birdie-desktop 依赖了"},
		{"desktop test imports daemon", []Package{
			pkg(desktopTest, mainModule, daemonPkgs+"/server"),
			pkg(daemonPkgs+"/server", mainModule),
		}, "test/desktop 依赖了"},
		{"page imports onevra directly", []Package{
			imp(desktopPkgs+"/pages", mainModule, onevra+"/source/components"),
			pkg(onevra+"/source/components", onevra+"/source"),
		}, "internal/desktop/pages 直接 import 了 " + onevra},
		{"pkg/birdied links a third-party module", []Package{
			pkg(birdiedPkg, mainModule, "golang.org/x/text/language"),
			pkg("golang.org/x/text/language", "golang.org/x/text"),
		}, "pkg/birdied 依赖了 golang.org/x/text/language"},
		{"pkg/edit imports pkg/api", []Package{
			pkg(editPkg, mainModule, apiPkg),
			pkg(apiPkg, mainModule),
		}, "pkg/edit 只能依赖标准库、internal/x 和登记过的解析库"},
		{"pkg/edit imports an unlisted library", []Package{
			pkg(editPkg, mainModule, "github.com/someone/yaml"),
			pkg("github.com/someone/yaml", "github.com/someone/yaml"),
		}, "pkg/edit 依赖了 github.com/someone/yaml"},
		{"pkg/agentdecl imports pkg/api", []Package{
			pkg(agentdeclPkg, mainModule, apiPkg),
			pkg(apiPkg, mainModule),
		}, "pkg/agentdecl 是纯数据的声明类型"},
		{"pkg/client uses the desktop's strings", []Package{
			pkg(mainModule+"/pkg/client", mainModule, localesPkg),
			pkg(localesPkg, mainModule),
		}, "pkg/client 依赖了 " + localesPkg},
		{"main module imports a plugin", []Package{
			pkg(birdiedCmd, mainModule, "github.com/someone/birdie-plugin-codex"),
			pkg("github.com/someone/birdie-plugin-codex", "github.com/someone/birdie-plugin-codex"),
		}, "未登记的模块 github.com/someone/birdie-plugin-codex"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bad := MainModuleRules(newGraph(c.pkgs))
			if !containsSub(bad, c.want) {
				t.Errorf("没有报出 %q，实际：%q", c.want, bad)
			}
		})
	}
}

func TestRulesAllowValidGraph(t *testing.T) {
	g := newGraph([]Package{
		pkg(apiPkg, mainModule, "fmt", declPkg),
		std("fmt"),
		pkg(declPkg, pluginModule),
		pkg(desktopPkgs+"/pages", mainModule, declPkg, mainModule+"/pkg/client"),
		pkg(mainModule+"/pkg/client", mainModule, apiPkg),
		pkg(daemonPkgs+"/gateway", mainModule, xPkgs+"/steady"),
		pkg(xPkgs+"/steady", mainModule),
		// 页面经 desktop/ui 间接用到 Onevra，desktop/ui 直接 import 它；页面和入口用文案
		imp(desktopCmd, mainModule, desktopPkgs+"/pages", localesPkg),
		imp(desktopPkgs+"/pages", mainModule, desktopUI, localesPkg, "github.com/egoist/mygo/ui"),
		imp(desktopUI, mainModule, onevra+"/source/components", "github.com/egoist/mygo/ui"),
		pkg(localesPkg, mainModule),
		pkg(onevra+"/source/components", onevra+"/source", "github.com/egoist/mygo/ui"),
		pkg("github.com/egoist/mygo/ui", "github.com/egoist/mygo"),
		pkg(editPkg, mainModule, xPkgs+"/steady", "fmt"),
		pkg(agentdeclPkg, mainModule, "fmt"),
		// birdied 只依赖主 module 和 pkg/plugin
		pkg(birdiedCmd, mainModule, birdiedPkg, pluginModule, "fmt"),
		pkg(birdiedPkg, mainModule, pluginModule),
		pkg(pluginModule, pluginModule),
	})
	if bad := MainModuleRules(g); len(bad) > 0 {
		t.Errorf("合法的依赖图报了违规：%q", bad)
	}
}

// pkg/edit 可以用 editModules 里的解析库（它们在 W2 引入时才登记进 thirdParty，所以这里只跑 editRules）。
func TestEditRulesAllowParsers(t *testing.T) {
	g := newGraph([]Package{
		pkg(editPkg, mainModule, "gopkg.in/yaml.v3", "github.com/tidwall/gjson", xPkgs+"/steady", "fmt"),
		pkg("gopkg.in/yaml.v3", "gopkg.in/yaml.v3"),
		pkg("github.com/tidwall/gjson", "github.com/tidwall/gjson"),
		pkg(xPkgs+"/steady", mainModule),
		std("fmt"),
	})
	if bad := g.editRules(); len(bad) > 0 {
		t.Errorf("pkg/edit 用登记过的解析库报了违规：%q", bad)
	}
}

func TestPluginRulesCatchMainModule(t *testing.T) {
	g := newGraph([]Package{
		pkg(pluginModule, pluginModule, mainModule+"/internal/x/steady"),
		pkg(mainModule+"/internal/x/steady", mainModule),
	})
	if bad := PluginModuleRules(g); !containsSub(bad, "依赖了模块 "+mainModule) {
		t.Errorf("没有报出依赖主 module，实际：%q", bad)
	}
}

func containsSub(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestIsMainModuleCRLF(t *testing.T) {
	p := filepath.Join(t.TempDir(), "go.mod")
	if err := os.WriteFile(p, []byte("module "+mainModule+"\r\n\r\ngo 1.27.3\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !isMainModule(p) {
		t.Error("CRLF 换行的 go.mod 没有被认出来")
	}
}
