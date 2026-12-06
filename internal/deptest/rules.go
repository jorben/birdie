// Package deptest 用测试守住仓库的依赖规则（docs/m1/01-plan.md §3、docs/m2/01-plan.md §3、
// docs/architecture.md §7）。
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
	birdiedPkg  = mainModule + "/pkg/birdied" // birdie-build 生成的自定义构建经它进入 Daemon

	desktopCmd   = mainModule + "/cmd/birdie-desktop"
	desktopTest  = mainModule + "/test/desktop"
	desktopUI    = desktopPkgs + "/ui"
	localesPkg   = desktopPkgs + "/locales"
	editPkg      = mainModule + "/pkg/edit"
	agentdeclPkg = mainModule + "/pkg/agentdecl"

	// onevra 是桌面端的组件库，只有 desktop/ui 可以直接 import（docs/desktop-ui.md §5）
	onevra = "github.com/oneo-me/onevra"
)

// desktopSide 是桌面端的代码：只经 pkg/client 访问 Daemon，插件相关只能用 decl。
var desktopSide = []string{desktopPkgs, desktopCmd, desktopTest}

// thirdParty 是主 module 允许依赖的第三方模块。新增依赖时在这里登记，THIRD_PARTY_NOTICES 同步补上，
// 这样插件或其他意外的模块被引进主 module 时测试会报出来（docs/m1/01-plan.md §2、docs/m2/01-plan.md §2）。
// 这些都只给桌面端用：birdied 的依赖里一个第三方模块都不能有（birdiedRules）。
var thirdParty = []string{
	// 桌面端：MyGo（D5）、Onevra，以及它们链接进来的模块
	"github.com/egoist/mygo",
	"github.com/oneo-me/onevra/source",
	"github.com/ebitengine/purego",
	"github.com/go-text/typesetting",
	"golang.org/x/image",
	"golang.org/x/net",
	"golang.org/x/text",
	// pkg/edit 和 internal/x/filememo 的解析库和文件监视（W2），见 editModules
	"gopkg.in/yaml.v3",
	"github.com/pelletier/go-toml/v2",
	"github.com/tidwall/gjson",
	"github.com/tidwall/match",
	"github.com/tidwall/pretty",
	"github.com/tidwall/jsonc",
	"github.com/fsnotify/fsnotify",
	"golang.org/x/sys",
}

// editModules 是 pkg/edit 可以依赖的第三方模块：解析库，以及 internal/x/filememo 用的 fsnotify
// （它在 Windows 上用 golang.org/x/sys）。每一个也都在 thirdParty 里。
var editModules = []string{
	"gopkg.in/yaml.v3",
	"github.com/pelletier/go-toml/v2",
	"github.com/tidwall/gjson",
	"github.com/tidwall/match",
	"github.com/tidwall/pretty",
	"github.com/tidwall/jsonc",
	"github.com/fsnotify/fsnotify",
	"golang.org/x/sys",
}

// Package 是 `go list -json` 输出里规则用到的字段。
type Package struct {
	ImportPath string
	Standard   bool
	Imports    []string // 直接 import 的包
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
	return g.forbidAny([]string{from}, banned, allowed)
}

// forbidAny 是 forbid，起点是 from 里任何一个前缀下面的包。
func (g Graph) forbidAny(from, banned, allowed []string) []string {
	var bad []string
	for _, p := range g.sorted() {
		if !underAny(p.ImportPath, from) {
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
	bad = append(bad, g.forbidAny(desktopSide, []string{daemonPkgs, pluginModule}, []string{declPkg})...)
	bad = append(bad, g.birdiedRules()...)
	bad = append(bad, g.onevraOnlyInUI()...)
	bad = append(bad, g.editRules()...)
	bad = append(bad, g.stdOnly(agentdeclPkg, "pkg/agentdecl 是纯数据的声明类型，只能依赖标准库")...)
	// 文案是桌面端的；Daemon 的日志和错误信息是英文
	for _, p := range g.sorted() {
		if p.modulePath() != mainModule || underAny(p.ImportPath, desktopSide) {
			continue
		}
		for _, d := range p.Deps {
			if under(d, localesPkg) {
				bad = append(bad, fmt.Sprintf("%s 依赖了 %s（文案只给桌面端用）", p.ImportPath, d))
			}
		}
	}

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

// birdiedRules：birdied 和它的公开入口 pkg/birdied 只依赖标准库、主 module 和 pkg/plugin。
// 第三方模块都是桌面端的（thirdParty），纯净版 Daemon 不因桌面端变大，也不带进插件用户的构建。
func (g Graph) birdiedRules() []string {
	var bad []string
	for _, p := range g.sorted() {
		if !under(p.ImportPath, birdiedCmd) && !under(p.ImportPath, birdiedPkg) {
			continue
		}
		for _, d := range p.Deps {
			dep, ok := g[d]
			if !ok || dep.Standard {
				continue
			}
			if m := dep.modulePath(); m != mainModule && m != pluginModule {
				bad = append(bad, fmt.Sprintf("%s 依赖了 %s（模块 %s）；birdied 不能有第三方依赖", p.ImportPath, d, m))
			}
		}
	}
	return bad
}

// onevraOnlyInUI：主 module 里只有 desktop/ui 可以直接 import Onevra，页面只用 desktop/ui。
// 间接依赖不算（页面经 desktop/ui 用到 Onevra 是正常的），所以看的是 Imports。
func (g Graph) onevraOnlyInUI() []string {
	var bad []string
	for _, p := range g.sorted() {
		if p.modulePath() != mainModule || under(p.ImportPath, desktopUI) {
			continue
		}
		for _, d := range p.Imports {
			if under(d, onevra) {
				bad = append(bad, fmt.Sprintf("%s 直接 import 了 %s；组件库只能经 internal/desktop/ui 使用", p.ImportPath, d))
			}
		}
	}
	return bad
}

// editRules：pkg/edit 只依赖标准库、internal/x 和登记过的解析库（editModules）。
func (g Graph) editRules() []string {
	var bad []string
	for _, p := range g.sorted() {
		if !under(p.ImportPath, editPkg) {
			continue
		}
		for _, d := range p.Deps {
			dep, ok := g[d]
			if ok && dep.Standard || under(d, editPkg) || under(d, xPkgs) {
				continue
			}
			if ok && dep.modulePath() != mainModule && contains(editModules, dep.modulePath()) {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s 依赖了 %s（pkg/edit 只能依赖标准库、internal/x 和登记过的解析库）", p.ImportPath, d))
		}
	}
	return bad
}

// stdOnly：pkg 下面的包只依赖标准库和它自己。
func (g Graph) stdOnly(pkg, why string) []string {
	var bad []string
	for _, p := range g.sorted() {
		if !under(p.ImportPath, pkg) {
			continue
		}
		for _, d := range p.Deps {
			if dep, ok := g[d]; ok && dep.Standard || under(d, pkg) {
				continue
			}
			bad = append(bad, fmt.Sprintf("%s 依赖了 %s（%s）", p.ImportPath, d, why))
		}
	}
	return bad
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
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
