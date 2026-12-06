// Package control 是本机控制 socket（docs/m1/01-plan.md §5.4，D34）：运维子命令经它请
// 正在运行的 Daemon 执行，自己从不读写数据文件。socket 的权限是 0600，能连上它的只有同一
// 系统用户和 root，所以能连上就是授权。socket 上跑 HTTP，handler 在 internal/daemon/api。
package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

// Listen 在 path 上监听 Unix socket。上一次异常退出留下的 socket 文件（连不上）先删掉；
// 能连上说明另一个 birdied 正在用它，报错。
func Listen(path string) (net.Listener, error) {
	if _, err := os.Lstat(path); err == nil {
		c, err := net.DialTimeout("unix", path, 500*time.Millisecond)
		if err == nil {
			c.Close()
			return nil, fmt.Errorf("control socket %s is in use by another birdied", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("remove stale control socket %s: %w", path, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen on control socket %s: %w", path, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o600); err != nil {
			l.Close()
			return nil, err
		}
	}
	if ul, ok := l.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(true)
	}
	return l, nil
}

// 子命令连不上 Daemon 的几种情况，对应的退出码见 ExitCode。
var (
	ErrNotRunning       = errors.New("birdied is not running")
	ErrPermission       = errors.New("permission denied on the control socket")
	ErrProtocolMismatch = errors.New("control protocol mismatch")
)

// Error 是 Daemon 拒绝了操作（例如同名的组已经存在）。
type Error struct {
	Status  int
	Code    string // 稳定的错误码，见 api.Code*
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// ConnError 包装连接失败的原因，带上 socket 路径。
type ConnError struct {
	Kind error // ErrNotRunning / ErrPermission / ErrProtocolMismatch
	Path string
	Err  error
}

func (e *ConnError) Error() string {
	switch e.Kind {
	case ErrNotRunning:
		return fmt.Sprintf("birdied is not running (no daemon on control socket %s).\n"+
			"Start it first (birdied serve, the system service or the container), and check that --data-dir / --control-socket point at the right place.", e.Path)
	case ErrPermission:
		return fmt.Sprintf("permission denied on control socket %s.\n"+
			"Run this as the system user that runs birdied (in a container: docker compose exec).", e.Path)
	default:
		return fmt.Sprintf("%v (%s): %v", e.Kind, e.Path, e.Err)
	}
}

func (e *ConnError) Unwrap() []error { return []error{e.Kind, e.Err} }

// ExitCode 是子命令遇到 err 时的退出码（docs/m1/01-plan.md §5.4）。
func ExitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, ErrNotRunning):
		return 2
	case errors.Is(err, ErrPermission):
		return 3
	case errors.Is(err, ErrProtocolMismatch):
		return 4
	default:
		return 1
	}
}

// Client 经控制 socket 调用 Daemon。
type Client struct {
	path string
	hc   *http.Client
}

// NewClient 建一个连 path 的客户端。
func NewClient(path string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
		DisableKeepAlives: true,
	}
	return &Client{path: path, hc: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
}

// Do 发一个请求；body 编码成 JSON，响应解码到 out（可以为 nil）。
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://birdied"+api.ControlPrefix+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set(api.ControlProtocolHeader, api.ControlProtocol)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return c.connError(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e api.ErrorResponse
		if json.Unmarshal(raw, &e) != nil || e.Error.Code == "" {
			e.Error = api.Error{Code: "http_" + fmt.Sprint(resp.StatusCode), Message: string(bytes.TrimSpace(raw))}
		}
		if e.Error.Code == api.CodeProtocolMismatch {
			return &ConnError{Kind: ErrProtocolMismatch, Path: c.path, Err: errors.New(e.Error.Message)}
		}
		return &Error{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (c *Client) connError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOENT), isRefused(err):
		return &ConnError{Kind: ErrNotRunning, Path: c.path, Err: err}
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return &ConnError{Kind: ErrPermission, Path: c.path, Err: err}
	}
	return fmt.Errorf("control socket %s: %w", c.path, err)
}
