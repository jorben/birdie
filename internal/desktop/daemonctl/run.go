package daemonctl

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/desktop/proc"
)

// runner 运行系统工具（launchctl、systemctl、schtasks），返回合并后的输出。
type runner struct {
	// env 加在当前环境之后（测试里给 systemctl 指回真实的 XDG_RUNTIME_DIR）
	env []string
}

func (r runner) run(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := proc.CommandContext(ctx, name, args...)
	if len(r.env) > 0 {
		cmd.Env = append(os.Environ(), r.env...)
	}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return text, err
		}
		if text != "" {
			return text, fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), text)
		}
		return text, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return text, nil
}

// private 写服务定义：从第一个字节起就只有本人可读。里面有出站代理的地址，可能带用户名和密码
// （§5.2；参照 magpie 的 private）。
func private(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// definitionVersion 读一份定义里的版本标记；没有标记是 0。
func definitionVersion(text string) int {
	i := strings.Index(text, "birdie-service-definition: ")
	if i < 0 {
		return 0
	}
	n := 0
	for _, c := range text[i+len("birdie-service-definition: "):] {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}
