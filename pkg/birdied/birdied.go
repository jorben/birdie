// Package birdied 是 Daemon 的公开入口。
//
// 主仓库的 cmd/birdied 和 birdie-build 生成的 main 包都只调用 Main()，
// 所以参数解析、运维子命令和 serve 都在这里（docs/m1/01-plan.md §9.3）。
package birdied

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// exitUsage 是参数错误的退出码（sysexits 的 EX_USAGE）。2、3、4 留给运维子命令连不上
// Daemon 的几种情况（docs/m1/01-plan.md §5.4）。
const exitUsage = 64

// Main 解析命令行并执行，结束时退出进程。
func Main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 && (len(args[0]) == 0 || args[0][0] != '-') {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		return runServe(args, stdout, stderr)
	case "admin-header":
		return runAdminHeader(args, stdout, stderr)
	case "version":
		return runVersion(args, stdout, stderr)
	case "stop":
		return runStop(args, stdout, stderr)
	case "plugins":
		return runPlugins(args, stdout, stderr)
	case "help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "birdied: unknown command %q\n\n", cmd)
		usage(stderr)
		return exitUsage
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage: birdied <command> [flags]

Commands:
  serve         run the daemon (default)
  admin-header  list, add, rotate or remove admin header groups
  plugins       list or confirm the plugins built in
  stop          ask the running daemon to exit gracefully, and wait for it
  version       show the version of this binary and of the running daemon

Run "birdied <command> -h" for a command's flags.
`)
}

// parseInterspersed 解析 flag 和位置参数混在一起的命令行（如 add laptop --json）。
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// parseFlags 解析参数；-h 时返回 0 和 done，参数错误时返回 exitUsage 和 done。
func parseFlags(fs *flag.FlagSet, args []string) (pos []string, code int, done bool) {
	pos, err := parseInterspersed(fs, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return nil, 0, true
	case err != nil:
		return nil, exitUsage, true
	}
	return pos, 0, false
}
