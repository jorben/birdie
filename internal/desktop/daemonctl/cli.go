package daemonctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/jorben/birdie/internal/desktop/proc"
	"github.com/jorben/birdie/pkg/api"
)

// Birdied 调用一个 birdied 可执行文件的运维子命令（docs/m2/01-plan.md §5.8），解析它们的 --json 输出。
// 子命令经数据目录里的控制 socket 和正在运行的 Daemon 通信。
type Birdied struct {
	// Bin 是 birdied 可执行文件（Windows 上是 birdiedw.exe，不弹窗口）。
	Bin string
	// DataDir 是 Daemon 的数据目录；ControlSocket 为空时用 <DataDir>/birdied.sock。
	DataDir, ControlSocket string
}

// 子命令的退出码（docs/subsystems/daemon-server.md）。
var (
	ErrNotRunning       = errors.New("birdied is not running")
	ErrPermission       = errors.New("no permission for the control socket")
	ErrProtocolMismatch = errors.New("control protocol mismatch")
	ErrStillStopping    = errors.New("birdied is still stopping")
)

// CommandError 是子命令失败：退出码和它在标准错误里说的。
type CommandError struct {
	Args   []string
	Code   int
	Stderr string
	Kind   error // 上面几个之一，其他退出码为 nil
}

func (e *CommandError) Error() string {
	return fmt.Sprintf("birdied %s: exit %d: %s", strings.Join(e.Args, " "), e.Code, strings.TrimSpace(e.Stderr))
}

func (e *CommandError) Unwrap() error { return e.Kind }

func (b Birdied) run(ctx context.Context, out any, args ...string) error {
	full := append([]string{}, args...)
	if b.DataDir != "" {
		full = append(full, "--data-dir", b.DataDir)
	}
	if b.ControlSocket != "" {
		full = append(full, "--control-socket", b.ControlSocket)
	}
	cmd := proc.CommandContext(ctx, b.Bin, full...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		ce := &CommandError{Args: args, Code: ee.ExitCode(), Stderr: stderr.String()}
		switch ce.Code {
		case 2:
			ce.Kind = ErrNotRunning
		case 3:
			ce.Kind = ErrPermission
		case 4:
			ce.Kind = ErrProtocolMismatch
		case 5:
			ce.Kind = ErrStillStopping
		}
		return ce
	}
	if err != nil {
		return fmt.Errorf("birdied %s: %w", strings.Join(args, " "), err)
	}
	if out != nil {
		if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
			return fmt.Errorf("birdied %s: unreadable output: %w", strings.Join(args, " "), err)
		}
	}
	return nil
}

// Version 是 birdied version --json 的输出。
type Version struct {
	Client struct {
		Version    string `json:"version"`
		APIVersion string `json:"apiVersion"`
		Build      string `json:"build"`
	} `json:"client"`
	Server      *api.ControlVersion `json:"server,omitempty"`
	ServerError string              `json:"serverError,omitempty"`
}

// ClientVersion 是这个可执行文件自己的版本（不需要 Daemon 在运行）。
func (b Birdied) ClientVersion(ctx context.Context) (Version, error) {
	var v Version
	err := b.run(ctx, &v, "version", "--client", "--json")
	return v, err
}

// ServerVersion 是正在运行的 Daemon 的版本；没在运行时返回 ErrNotRunning。
func (b Birdied) ServerVersion(ctx context.Context) (api.ControlVersion, error) {
	var v Version
	if err := b.run(ctx, &v, "version", "--json"); err != nil {
		return api.ControlVersion{}, err
	}
	if v.Server == nil {
		return api.ControlVersion{}, errors.New("birdied version: no server part")
	}
	return *v.Server, nil
}

// AdminHeaders 列出管理 header 的组（不含值）。
func (b Birdied) AdminHeaders(ctx context.Context) ([]api.AdminHeader, error) {
	var out []api.AdminHeader
	err := b.run(ctx, &out, "admin-header", "list", "--json")
	return out, err
}

// AddAdminHeader 新建一组，返回明文（只这一次）。
func (b Birdied) AddAdminHeader(ctx context.Context, name string) (api.AdminHeaderSecret, error) {
	var out api.AdminHeaderSecret
	err := b.run(ctx, &out, "admin-header", "add", name, "--json")
	return out, err
}

// RotateAdminHeader 换一组的值，组 id 不变（这台设备签发的 key 仍然归它），返回新的明文。
func (b Birdied) RotateAdminHeader(ctx context.Context, name string) (api.AdminHeaderSecret, error) {
	var out api.AdminHeaderSecret
	err := b.run(ctx, &out, "admin-header", "rotate", name, "--json")
	return out, err
}

// EnsureAdminHeader 给设备 name 一组可用的管理 header：没有这一组就 add，已经有就 rotate
// （卸载默认保留 Daemon 的数据，重装后这一组多半已经存在，docs/m2/01-plan.md §5.3 第 4 步）。
func (b Birdied) EnsureAdminHeader(ctx context.Context, name string) (api.AdminHeaderSecret, error) {
	list, err := b.AdminHeaders(ctx)
	if err != nil {
		return api.AdminHeaderSecret{}, err
	}
	for _, h := range list {
		if h.Name == name && !h.Env {
			return b.RotateAdminHeader(ctx, name)
		}
	}
	return b.AddAdminHeader(ctx, name)
}

// Stop 请 Daemon 优雅退出并等它退出完；没在运行时返回 ErrNotRunning。
func (b Birdied) Stop(ctx context.Context) error {
	return b.run(ctx, nil, "stop", "--json")
}
