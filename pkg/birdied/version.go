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
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "birdied version: unexpected argument %q\n", pos[0])
		return exitUsage
	}
	b := buildinfo.Read()
	fmt.Fprintln(stdout, "Client:")
	fmt.Fprintf(stdout, "  Version:     %s\n", b.Version)
	fmt.Fprintf(stdout, "  API version: %s\n", api.Version)
	fmt.Fprintf(stdout, "  Build:       %s\n", b.Build)
	if b.GoVersion != "" {
		fmt.Fprintf(stdout, "  Go version:  %s\n", b.GoVersion)
	}
	if *clientOnly {
		return 0
	}
	if err := cfg.Finish(); err != nil {
		fmt.Fprintln(stderr, "birdied version:", err)
		return exitUsage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var v api.ControlVersion
	err := control.NewClient(cfg.ControlSocket).Do(ctx, http.MethodGet, "/version", nil, &v)
	fmt.Fprintln(stdout, "Server:")
	if err != nil {
		fmt.Fprintf(stdout, "  Error:       %v\n", err)
		return control.ExitCode(err)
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
		return 4
	}
	return 0
}
