package localhost

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/proc"
	pubdecl "github.com/jorben/birdie/pkg/agentdecl"
)

// Detected 是本机有没有装这个 Agent。
type Detected struct {
	Installed bool
	// Bin 是在 PATH 里找到的可执行文件；Version 是它 --version 的第一行
	Bin, Version string
}

// LookPath 在 env 的 PATH 里找可执行文件（测试里换成临时的 PATH）。
func LookPath(env agentdecl.Env, name string) (string, error) {
	path := env.Getenv("PATH")
	if path == "" {
		return "", exec.ErrNotFound
	}
	exts := []string{""}
	if env.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat", ".com"}
	}
	for _, dir := range filepath.SplitList(path) {
		for _, ext := range exts {
			p := filepath.Join(dir, name+ext)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() && (env.GOOS == "windows" || fi.Mode()&0o111 != 0) {
				return p, nil
			}
		}
	}
	return "", exec.ErrNotFound
}

// Detect 判断本机装没装 a（§7.2 的 detect）：PATH 里有可执行文件，或者配置目录存在。查版本时用固定的
// --version 运行找到的可执行文件，声明不能给参数，最多等 5 秒。
func (m *Manager) Detect(ctx context.Context, a *agentdecl.Agent) Detected {
	var d Detected
	for _, b := range a.Decl.Detect.Bin {
		if p, err := LookPath(m.Env, b); err == nil {
			d.Installed, d.Bin = true, p
			break
		}
	}
	if !d.Installed {
		for _, dir := range a.Decl.Detect.Dir {
			p, err := m.Env.Resolve(pubdecl.File{Path: dir}, a.Builtin)
			if err != nil {
				continue
			}
			if fi, err := os.Stat(p); err == nil && fi.IsDir() {
				d.Installed = true
				break
			}
		}
	}
	if d.Bin != "" && (a.Decl.Detect.Version == nil || *a.Decl.Detect.Version) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if out, err := proc.CommandContext(ctx, d.Bin, "--version").Output(); err == nil {
			line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
			if len(line) > 120 {
				line = line[:120]
			}
			d.Version = line
		}
	}
	return d
}

// GoneError：Agent 自己的变量（CLAUDE_CONFIG_DIR、CODEX_HOME）指定的目录连同上一级都不在了，Agent 不会再读它。
type GoneError struct{ Var, Dir string }

func (e *GoneError) Error() string {
	return fmt.Sprintf("%s points at %s, which no longer exists with its parent; not making it again", e.Var, e.Dir)
}

// MissingDirHook 是给 pkg/edit 的 MissingDir 钩子（magpie 的 appdir.Gone）：写入时文件的目录不在，而那个
// 目录是某份声明的 dirEnv 变量指定的、上一级也不在时拒绝写入。Agent 的默认目录（~/.codex）照常新建。
func MissingDirHook(env agentdecl.Env, agents func() []*agentdecl.Agent) func(dir string) error {
	return func(dir string) error {
		dir = filepath.Clean(dir)
		for _, a := range agents() {
			for _, f := range a.Decl.Files {
				for _, name := range f.DirEnv {
					v := env.Getenv(name)
					if !filepath.IsAbs(v) {
						continue
					}
					v = filepath.Clean(v)
					if dir != v && !strings.HasPrefix(dir, v+string(filepath.Separator)) {
						continue
					}
					if _, err := os.Stat(v); !errors.Is(err, fs.ErrNotExist) {
						continue
					}
					if _, err := os.Stat(filepath.Dir(v)); errors.Is(err, fs.ErrNotExist) {
						return &GoneError{Var: name, Dir: v}
					}
				}
			}
		}
		return nil
	}
}
