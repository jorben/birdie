package app

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jorben/birdie/internal/x/rotate"
)

// openLog 打开 logs/desktop.log，按大小轮转（5 MB，留 3 份）。dev 构建同时写到标准错误，
// 方便 go run 时看。日志里不写管理 header、API Key 和 Agent 配置里的值（docs/m2/01-plan.md §2）。
func openLog(dir string, dev bool) (*slog.Logger, io.Closer, error) {
	w, err := rotate.Open(filepath.Join(dir, "desktop.log"), 5<<20, 3)
	if err != nil {
		return nil, nil, err
	}
	var out io.Writer = w
	if dev {
		out = io.MultiWriter(w, os.Stderr)
	}
	return slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelInfo})), w, nil
}
