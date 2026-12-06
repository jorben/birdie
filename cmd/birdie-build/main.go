// Command birdie-build 把社区插件编进 birdied（对应 Caddy 的 xcaddy，docs/architecture.md §2.4、
// docs/m1/01-plan.md §9.3）。
//
// 它在临时目录生成一个 go.mod 和只 import 插件、调用 birdied.Main() 的 main.go，执行 go mod tidy、
// 构建前检查、go build，再把生成的 go.mod / go.sum / main.go 留在 <out>.build/ 里，方便复现。
//
//	birdie-build --birdie v0.4.0 \
//	  --with github.com/org/birdie-plugin-codex@v0.3.1 \
//	  --with github.com/org/birdie-plugin-claude=../birdie-plugin-claude \
//	  --out ./birdied
//
// --birdie 也可以是主仓库的本地路径（发版前联调，§9.4）：这时主 module 和 pkg/plugin 都 replace 到本地。
// 没有 --with 时构建纯净版（和主仓库的 cmd/birdied 一样）。
//
// 只用标准库和 go 命令。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
)

// exitUsage 是参数错误的退出码（和 birdied 一致）。
const exitUsage = 64

const usage = `Usage: birdie-build [--birdie <version|path>] [--with <module>[@<version>|=<path>]]... [--out <file>]

Builds birdied with the given plugins compiled in.

  --birdie   the birdie version (a tag such as v0.4.0), or the path of a local birdie
             checkout to build against before a release; defaults to this tool's own version
  --with     a plugin module: module@version, module (latest), or module=<local path>;
             repeat for more plugins
  --out      the binary to write (default ./birdied, ./birdied.exe for Windows)
  --accept-community-plugins=yes
             required when not run in a terminal and --with is given

GOOS and GOARCH pick the target as for go build; the build is CGO_ENABLED=0.
The generated go.mod, go.sum and main.go are kept in <out>.build/.
`

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, " ") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// errUsage 是参数错误。
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("birdie-build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	var o options
	var with stringList
	fs.StringVar(&o.birdie, "birdie", "", "")
	fs.Var(&with, "with", "")
	fs.StringVar(&o.out, "out", "", "")
	fs.StringVar(&o.accept, "accept-community-plugins", "", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "birdie-build: unexpected argument %q\n\n%s", fs.Arg(0), usage)
		return exitUsage
	}
	if o.accept != "" && o.accept != "yes" {
		fmt.Fprintf(stderr, "birdie-build: --accept-community-plugins takes only yes (got %q)\n", o.accept)
		return exitUsage
	}
	for _, w := range with {
		p, err := parseWith(w)
		if err != nil {
			fmt.Fprintln(stderr, "birdie-build:", err)
			return exitUsage
		}
		o.plugins = append(o.plugins, p)
	}
	if o.birdie == "" {
		o.birdie = ownVersion()
		if o.birdie == "" {
			fmt.Fprintln(stderr, "birdie-build: this birdie-build has no version of its own (built from a checkout); pass --birdie <version> or --birdie <path of the checkout>")
			return exitUsage
		}
	}
	if o.out == "" {
		o.out = "birdied"
		goos := os.Getenv("GOOS")
		if goos == "" {
			goos = runtime.GOOS
		}
		if goos == "windows" {
			o.out += ".exe"
		}
	}
	o.stdin, o.stdout, o.stderr = stdin, stdout, stderr
	o.interactive = isTerminal(stdin)
	if err := build(o); err != nil {
		fmt.Fprintln(stderr, "birdie-build:", err)
		var u errUsage
		if errors.As(err, &u) {
			return exitUsage
		}
		return 1
	}
	return 0
}

// ownVersion 是 go install …/cmd/birdie-build@vX 装出来的版本；从检出的仓库编译时为空。
func ownVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok || bi.Main.Path != mainModule || bi.Main.Version == "" || bi.Main.Version == "(devel)" {
		return ""
	}
	return bi.Main.Version
}

// isTerminal 报告 r 是不是终端。不引第三方库，按“字符设备、又不是 /dev/null”判断：CI 和 Docker
// 里 stdin 常常是 /dev/null，它也是字符设备。
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}
