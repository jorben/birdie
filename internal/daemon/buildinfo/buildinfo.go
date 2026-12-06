// Package buildinfo 是 birdied 二进制自身的构建信息：版本、纯净版还是自定义构建。
// 都从二进制里读（runtime/debug.ReadBuildInfo），不需要 Daemon 在运行。
package buildinfo

import (
	"runtime/debug"

	"github.com/jorben/birdie/pkg/api"
)

// MainModule 是主仓库的 module 路径。BuildInfo 里的 main module 是它时为纯净版，
// 否则是 birdie-build 生成的自定义构建。
const MainModule = "github.com/jorben/birdie"

// Version 由发版构建用
// -ldflags "-X github.com/jorben/birdie/internal/daemon/buildinfo.Version=…" 写入；
// 没写时取 BuildInfo 里的模块版本，再没有就是 "dev"。
var Version = ""

// Info 是构建信息。
type Info struct {
	Version   string
	Build     string // api.BuildOfficial 或 api.BuildCustom
	GoVersion string
	Plugins   []api.PluginBuild // M1 W10 起由插件注册表填写
}

// Read 读本二进制的构建信息。
func Read() Info {
	b := Info{Version: Version, Build: api.BuildOfficial, Plugins: []api.PluginBuild{}}
	if bi, ok := debug.ReadBuildInfo(); ok {
		b.GoVersion = bi.GoVersion
		if bi.Main.Path != "" && bi.Main.Path != MainModule {
			b.Build = api.BuildCustom
		}
		if b.Version == "" {
			b.Version = moduleVersion(bi)
		}
	}
	if b.Version == "" {
		b.Version = "dev"
	}
	return b
}

// moduleVersion 返回主仓库模块的版本：纯净版里它是 main module，自定义构建里它是依赖。
func moduleVersion(bi *debug.BuildInfo) string {
	if bi.Main.Path == MainModule {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return v
		}
		return ""
	}
	for _, d := range bi.Deps {
		if d.Path == MainModule {
			return d.Version
		}
	}
	return ""
}
