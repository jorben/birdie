package birdied

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/server"
	"github.com/jorben/birdie/internal/x/rotate"
)

// 日志文件轮转：10 MB 一份，保留 3 份旧的（docs/m1/01-plan.md §4.1）。
const (
	logMaxSize = 10 << 20
	logKeep    = 3
)

func runServe(args []string, stdout, stderr io.Writer) int {
	// --env-file 先于其他参数生效：BindServe 按环境变量取默认值，出站代理也在启动时读
	if err := applyEnvFile(args); err != nil {
		fmt.Fprintln(stderr, "birdied serve:", err)
		return exitUsage
	}
	var cfg config.Config
	fs := flag.NewFlagSet("birdied serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.String("env-file", "", "file of proxy variables (HTTPS_PROXY=…) to set before starting; for services that cannot carry environment variables")
	cfg.BindServe(fs, os.Getenv)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		fmt.Fprintf(stderr, "birdied serve: unexpected argument %q\n", pos[0])
		return exitUsage
	}
	if err := cfg.FinishServe(); err != nil {
		fmt.Fprintln(stderr, "birdied serve:", err)
		return exitUsage
	}
	log, closeLog, err := setupLog(cfg, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "birdied serve:", err)
		return 1
	}
	defer closeLog()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := server.Run(ctx, cfg, log, server.Options{}); err != nil {
		log.Error("birdied failed", "err", err)
		if cfg.LogFile != "" {
			fmt.Fprintln(stderr, "birdied serve:", err)
		}
		return 1
	}
	return 0
}

// setupLog：默认写 stderr；带 --log-file 时写文件并按大小轮转。设成 slog 的默认 logger，
// 标准库 log 包的输出（移植来的 lastgood 等）也走它。
func setupLog(cfg config.Config, stderr io.Writer) (*slog.Logger, func(), error) {
	w, closeFn := stderr, func() {}
	if cfg.LogFile != "" {
		rw, err := rotate.Open(cfg.LogFile, logMaxSize, logKeep)
		if err != nil {
			return nil, nil, fmt.Errorf("open log file: %w", err)
		}
		w, closeFn = rw, func() { rw.Close() }
	}
	log := slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	return log, closeFn, nil
}
