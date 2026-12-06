package birdied

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jorben/birdie/internal/daemon/buildinfo"
	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/control"
	"github.com/jorben/birdie/pkg/api"
)

// runVersion 类似 docker version：先输出本二进制自己的信息（不需要 Daemon），再经控制 socket
// 输出正在运行的 Daemon 的信息；连不上时这一部分显示原因，退出码按连不上的原因。
// --client 只输出本二进制的部分。
func runVersion(args []string, stdout, stderr io.Writer) int {
	var cfg config.Config
	fs := flag.NewFlagSet("birdied version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg.BindClient(fs, os.Getenv)
	clientOnly := fs.Bool("client", false, "only show this binary's version")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "birdied version: unexpected argument %q\n", pos[0])
		return exitUsage
	}
	b := buildinfo.Read()
	out := versionOutput{Client: clientVersion{Version: b.Version, APIVersion: api.Version, Build: b.Build, GoVersion: b.GoVersion}}
	if *clientOnly {
		if *asJSON {
			printJSON(stdout, out)
		} else {
			printClient(stdout, out.Client)
		}
		return 0
	}
	// 本二进制的部分先输出：控制 socket 的参数不对时，它照样有用
	if err := cfg.Finish(); err != nil {
		if *asJSON {
			out.ServerError = err.Error()
			printJSON(stdout, out)
		} else {
			printClient(stdout, out.Client)
		}
		fmt.Fprintln(stderr, "birdied version:", err)
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var v api.ControlVersion
	err := control.NewClient(cfg.ControlSocket).Do(ctx, http.MethodGet, "/version", nil, &v)
	code = 0
	switch {
	case err != nil:
		out.ServerError = err.Error()
		code = control.ExitCode(err)
	default:
		out.Server = &v
		if v.Protocol != api.ControlProtocol {
			code = 4
		}
	}
	if *asJSON {
		printJSON(stdout, out)
		return code
	}
	printClient(stdout, out.Client)
	fmt.Fprintln(stdout, "Server:")
	if err != nil {
		fmt.Fprintf(stdout, "  Error:       %v\n", err)
		return code
	}
	fmt.Fprintf(stdout, "  Version:     %s\n", v.Version)
	fmt.Fprintf(stdout, "  API version: %s\n", v.APIVersion)
	fmt.Fprintf(stdout, "  Build:       %s\n", v.Build)
	fmt.Fprintf(stdout, "  Instance:    %s\n", v.InstanceID)
	fmt.Fprintf(stdout, "  Inference:   %s\n", v.Listen)
	fmt.Fprintf(stdout, "  Admin:       %s\n", v.AdminListen)
	fmt.Fprintf(stdout, "  Started:     %s (pid %d)\n", v.StartedAt.Local().Format(time.DateTime), v.ProcessID)
	if v.AdminHeaders == 0 {
		fmt.Fprintln(stdout, "  Note:        no admin header yet; run `birdied admin-header add <device name>`")
	}
	if v.Protocol != api.ControlProtocol {
		fmt.Fprintf(stdout, "  Warning:     control protocol %s, this binary speaks %s\n", v.Protocol, api.ControlProtocol)
	}
	return code
}

// versionOutput 是 birdied version --json 的输出：桌面端据此比较本地 Daemon 和安装包里的版本
// （docs/m2/01-plan.md §5.5），不靠匹配人看的文字。
type versionOutput struct {
	Client clientVersion `json:"client"`
	// Server 是正在运行的 Daemon（--client 时没有）；连不上时为空，原因在 ServerError
	Server      *api.ControlVersion `json:"server,omitempty"`
	ServerError string              `json:"serverError,omitempty"`
}

type clientVersion struct {
	Version    string `json:"version"`
	APIVersion string `json:"apiVersion"`
	Build      string `json:"build"`
	GoVersion  string `json:"goVersion,omitempty"`
}

func printClient(w io.Writer, c clientVersion) {
	fmt.Fprintln(w, "Client:")
	fmt.Fprintf(w, "  Version:     %s\n", c.Version)
	fmt.Fprintf(w, "  API version: %s\n", c.APIVersion)
	fmt.Fprintf(w, "  Build:       %s\n", c.Build)
	if c.GoVersion != "" {
		fmt.Fprintf(w, "  Go version:  %s\n", c.GoVersion)
	}
}
