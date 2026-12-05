// Package deptest 用测试守住仓库的依赖规则（docs/m1/01-plan.md §3、docs/architecture.md §7）。
//
// 规则只看 `go list -deps -json` 的结果：目录还不存在的包自然不出现，规则照样通过，
// 所以骨架阶段就能跑。
package deptest

import (
	"fmt"
	"sort"
	"strings"
)

const (
	mainModule   = "github.com/jorben/birdie"
	pluginModule = mainModule + "/pkg/plugin"
	declPkg      = pluginModule + "/decl"

	daemonPkgs  = mainModule + "/internal/daemon"
	desktopPkgs = mainModule + "/internal/desktop"
	xPkgs       = mainModule + "/internal/x"
	apiPkg      = mainModule + "/pkg/api"
	birdiedCmd  = mainModule + "/cmd/birdied"
)

// uiModules 是桌面端用的界面库，birdied 二进制里不能出现（D5）。
var uiModules = []string{"github.com/egoist/mygo", "github.com/oneo-me/onevra"}

// thirdParty 是主 module 允许依赖的第三方模块。新增依赖时在这里登记，
// 这样插件或其他意外的模块被引进主 module 时测试会报出来（docs/m1/01-plan.md §2）。
var thirdParty = []string{}

// Package 是 `go list -json` 输出里规则用到的字段。
type Package struct {
	ImportPath string
	Standard   bool
	Deps       []string // 传递依赖的导入路径
	Module     *struct{ Path string }
}

func (p Package) modulePath() string {
	if p.Module == nil {
		return ""
	}
	return p.Module.Path
}

// under 报告导入路径 path 是不是 prefix 本身或它下面的包。
func under(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func underAny(path string, prefixes []string) bool {
	for _, p := range prefixes {
		if under(path, p) {
			return true
		}
	}
	return false
}

// Graph 是一次 `go list -deps` 的结果，按导入路径索引。
type Graph map[string]Package

func newGraph(pkgs []Package) Graph {
	g := Graph{}
	for _, p := range pkgs {
		g[p.ImportPath] = p
	}
	return g
}

func (g Graph) sorted() []Package {
	out := make([]Package, 0, len(g))
	for _, p := range g {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ImportPath < out[j].ImportPath })
	return out
}

// forbid 检查 from 下面的每个包都不（直接或间接）依赖 banned 下面的包，allowed 下面的除外。
func (g Graph) forbid(from string, banned, allowed []string) []string {
	var bad []string
	for _, p := range g.sorted() {
		if !under(p.ImportPath, from) {
			continue
		}
		for _, d := range p.Deps {
			if underAny(d, banned) && !underAny(d, allowed) {
				bad = append(bad, fmt.Sprintf("%s 依赖了 %s", p.ImportPath, d))
			}
		}
	}
	return bad
}

// MainModuleRules 检查主 module 的依赖图，g 是在主仓库根目录对 ./... 执行 `go list -deps` 的结果。
func MainModuleRules(g Graph) []string {
	var bad []string
	bad = append(bad, g.forbid(daemonPkgs, []string{desktopPkgs}, nil)...)
	bad = append(bad, g.forbid(xPkgs, []string{daemonPkgs, desktopPkgs}, nil)...)
	// 桌面端只经 pkg/client 访问 Daemon；插件相关只能用纯数据的 decl
	bad = append(bad, g.forbid(desktopPkgs, []string{daemonPkgs, pluginModule}, []string{declPkg})...)
	bad = append(bad, g.forbid(birdiedCmd, uiModules, nil)...)

	// pkg/api 是契约包：只依赖标准库和 decl
	for _, p := range g.sorted() {
		if !under(p.ImportPath, apiPkg) {
			continue
		}
		for _, d := range p.Deps {
			if dep, ok := g[d]; ok && dep.Standard {
				continue
			}
			if under(d, declPkg) || under(d, apiPkg) {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s 依赖了 %s（pkg/api 只能依赖标准库和 pkg/plugin/decl）", p.ImportPath, d))
		}
	}

	// 主 module 不 import 任何插件：依赖只能来自主 module、pkg/plugin 和登记过的第三方模块
	allowed := append([]string{mainModule, pluginModule}, thirdParty...)
	for _, p := range g.sorted() {
		if p.Standard {
			continue
		}
		m := p.modulePath()
		ok := false
		for _, a := range allowed {
			if m == a {
				ok = true
				break
			}
		}
		if !ok {
			bad = append(bad, fmt.Sprintf("主 module 依赖了未登记的模块 %s（包 %s）；第三方依赖要登记在 deptest.thirdParty", m, p.ImportPath))
		}
	}
	return bad
}

// PluginModuleRules 检查 pkg/plugin 模块：它不能依赖主 module 的任何包（D23）。
// g 是在 pkg/plugin 目录、GOWORK=off 时对 ./... 执行 `go list -deps` 的结果。
func PluginModuleRules(g Graph) []string {
	var bad []string
	for _, p := range g.sorted() {
		if p.Standard {
			continue
		}
		if p.modulePath() != pluginModule {
			bad = append(bad, fmt.Sprintf("pkg/plugin 依赖了模块 %s（包 %s）；它只能依赖标准库", p.modulePath(), p.ImportPath))
		}
	}
	return bad
}
