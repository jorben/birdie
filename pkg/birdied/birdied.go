// Package birdied 是 Daemon 的公开入口。
//
// 主仓库的 cmd/birdied 和 birdie-build 生成的 main 包都只调用 Main()，
// 所以参数解析、运维子命令和 serve 都在这里（docs/m1/01-plan.md §9.3）。
package birdied

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// mainModule 是主仓库的 module 路径。BuildInfo 里的 main module 是它时为纯净版，
// 否则是 birdie-build 生成的自定义构建。
const mainModule = "github.com/jorben/birdie"

// APIVersion 是管理 API 的版本。M1–M2 期间是 0.x，不承诺兼容（docs/m1/01-plan.md §8.4）。
const APIVersion = "0.1"

// Version 由发版构建用 -ldflags "-X github.com/jorben/birdie/pkg/birdied.Version=…" 写入；
// 没写时取 BuildInfo 里的模块版本，再没有就是 "dev"。
var Version = ""

// Main 解析命令行并执行，结束时退出进程。
func Main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "version":
		return runVersion(args, stdout, stderr)
	case "serve", "admin-header", "plugins":
		fmt.Fprintf(stderr, "birdied %s: 尚未实现\n", cmd)
		return 1
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "birdied: 未知的子命令 %q\n\n", cmd)
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `用法：birdied <子命令> [参数]

子命令：
  serve         启动 Daemon（默认）
  admin-header  管理各组管理 header
  plugins       列出、确认编进来的插件
  version       显示版本
`)
}

// buildInfo 是 birdied 二进制自身的构建信息，不需要 Daemon 在运行。
type buildInfo struct {
	Version    string
	APIVersion string
	Build      string // official：主仓库 cmd/birdied 直接编出的纯净版；custom：birdie-build 构建
	GoVersion  string
}

func readBuildInfo() buildInfo {
	b := buildInfo{Version: Version, APIVersion: APIVersion, Build: "official"}
	if bi, ok := debug.ReadBuildInfo(); ok {
		b.GoVersion = bi.GoVersion
		if bi.Main.Path != "" && bi.Main.Path != mainModule {
			b.Build = "custom"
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
	if bi.Main.Path == mainModule {
		if v := bi.Main.Version; v != "" && v != "(devel)" {
			return v
		}
		return ""
	}
	for _, d := range bi.Deps {
		if d.Path == mainModule {
			return d.Version
		}
	}
	return ""
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		fmt.Fprintf(stderr, "birdied version: 不接受参数 %q\n", args[0])
		return 2
	}
	b := readBuildInfo()
	fmt.Fprintln(stdout, "Client:")
	fmt.Fprintf(stdout, "  Version:     %s\n", b.Version)
	fmt.Fprintf(stdout, "  API version: %s\n", b.APIVersion)
	fmt.Fprintf(stdout, "  Build:       %s\n", b.Build)
	if b.GoVersion != "" {
		fmt.Fprintf(stdout, "  Go version:  %s\n", b.GoVersion)
	}
	// Server 部分要经控制 socket 询问正在运行的 Daemon，在 W3 实现。
	return 0
}
