package daemonctl

import (
	"context"
	"crypto/sha256"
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
	"strconv"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/x/steady"
	"github.com/jorben/birdie/pkg/api"
)

// Local 是本机的 Daemon：服务定义、它运行的二进制、数据目录（docs/m2/01-plan.md §5）。
type Local struct {
	Manager Manager
	// Service 是服务名（正式版 io.github.jorben.birdie.daemon，dev 构建 ….dev.daemon，D33）
	Service string
	// DataDir 是 Daemon 的数据目录（只有 Daemon 写，D34）
	DataDir string
	// BinDir 是桌面端放 Daemon 实际运行的二进制的目录（§5.1）
	BinDir string
	// Bundled 是安装包资源目录里的那份 birdied（Windows 上是 birdiedw.exe）
	Bundled string
	// Ports 是默认端口：正式版 3525/3526，dev 构建 3535/3536（D33）
	Listen, AdminListen int
	// ShutdownTimeout 传给 serve：birdied stop 等进行中的请求最多这么久
	ShutdownTimeout time.Duration
	// Ready 是等 Daemon 就绪的上限；默认 30 秒
	Ready time.Duration
}

// 二进制的文件名。Windows 上服务运行 GUI 子系统的 birdiedw.exe（不弹窗口，§5.2）。
func binName() string {
	if runtime.GOOS == "windows" {
		return "birdiedw.exe"
	}
	return "birdied"
}

// Bin 是服务运行的那份二进制；Prev 是升级前的那份（回滚用）。
func (l *Local) Bin() string  { return filepath.Join(l.BinDir, binName()) }
func (l *Local) Prev() string { return l.Bin() + ".prev" }

// LogFile 是 Daemon 的日志（在它的数据目录里，桌面端只读，§5.7）。
func (l *Local) LogFile() string { return filepath.Join(l.DataDir, "logs", "birdied.log") }

// EnvFile 是出站代理的变量（只在 Windows 上用：任务计划不能带环境变量）。
func (l *Local) EnvFile() string { return filepath.Join(l.BinDir, "birdied.env") }

func (l *Local) cli() Birdied { return Birdied{Bin: l.Bin(), DataDir: l.DataDir} }

func (l *Local) readyTimeout() time.Duration {
	if l.Ready > 0 {
		return l.Ready
	}
	return 30 * time.Second
}

// Ports 是写进服务参数的两个端口。
type Ports struct{ Listen, Admin int }

// definition 是服务定义：serve 加上数据目录、端口、日志，以及出站代理（§5.2、§5.7）。
func (l *Local) definition(p Ports, proxy []string) Definition {
	args := []string{"serve",
		"--data-dir", l.DataDir,
		"--listen", "127.0.0.1:" + strconv.Itoa(p.Listen),
		"--admin-listen", "127.0.0.1:" + strconv.Itoa(p.Admin),
		"--log-file", l.LogFile(),
	}
	if l.ShutdownTimeout > 0 {
		args = append(args, "--shutdown-timeout", l.ShutdownTimeout.String())
	}
	def := Definition{Name: l.Service, Exe: l.Bin(), Description: "birdie local daemon (LLM gateway)"}
	if runtime.GOOS == "windows" {
		args = append(args, "--env-file", l.EnvFile())
	} else {
		def.Env = proxy
	}
	def.Args = args
	return def
}

// Status 是本地 Daemon 现在的状态（§5.4）。
type Status struct {
	Installed bool
	// DefinitionVersion 是装上的服务定义的版本；比 DefinitionVersion 旧时要重写
	DefinitionVersion int
	Running           bool
	// AdminListen、Listen 来自 runtime.json（Daemon 每次启动时写入实际的地址）
	AdminListen, Listen string
	// Version 是正在运行的 Daemon 的版本（经控制 socket）
	Version *api.ControlVersion
	// Err 是没在运行的原因（启动失败、连不上）
	Err error
}

// Probe 判断服务装了没有、是否在运行（§5.4 前两行）。在运行以控制 socket 能应答、而且 runtime.json
// 是那个进程写的为准；不看系统服务管理器的状态文字（任务计划的随系统语言变）。
func (l *Local) Probe(ctx context.Context) Status {
	var st Status
	inst, ver, err := l.Manager.Installed(l.Service)
	if err != nil {
		st.Err = err
		return st
	}
	st.Installed, st.DefinitionVersion = inst, ver
	if _, err := os.Stat(l.Bin()); err != nil {
		st.Err = err
		return st
	}
	v, err := l.cli().ServerVersion(ctx)
	if err != nil {
		st.Err = err
		return st
	}
	st.Running, st.Version = true, &v
	st.Listen, st.AdminListen = v.Listen, v.AdminListen
	return st
}

// ErrPortsTaken：从默认端口往上找了一圈，都被占了。
var ErrPortsTaken = errors.New("no free ports for the local daemon")

// FreePorts 从默认端口往上找两个都空闲的端口（§5.3 第 1 步）。推理端口和管理端口一起往上挪，
// 保持“管理端口 = 推理端口 + 1”的对应。
func (l *Local) FreePorts() (Ports, error) {
	for i := 0; i < 100; i += 2 {
		p := Ports{Listen: l.Listen + i, Admin: l.AdminListen + i}
		if portFree(p.Listen) && portFree(p.Admin) {
			return p, nil
		}
	}
	return Ports{}, ErrPortsTaken
}

func portFree(port int) bool {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

// copyBin 把 src 原子地复制到 dst（同目录的临时文件加 rename），可执行。
func copyBin(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return steady.Rename(name, dst)
}

// FileHash 是文件的 SHA-256。“有没有新版本”比的是文件，不是版本号：本机构建的版本都是 dev（§5.5）。
func FileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// writeEnvFile 写 Windows 用的代理变量文件（0600：代理地址可能带密码）。
func (l *Local) writeEnvFile(proxy []string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	var b strings.Builder
	b.WriteString("# Written by birdie: the local daemon's outbound proxy.\n")
	for _, kv := range proxy {
		b.WriteString(kv + "\n")
	}
	return private(l.EnvFile(), []byte(b.String()))
}

// Install 安装并启动本地 Daemon（§5.3 第 1–3 步）：找端口、复制二进制、写服务定义、启动，
// 等控制 socket 和 /healthz 就绪。管理 header 和实例登记是调用方的事（第 4、5 步）。
// 已经装上时，用新的端口和定义重装。
func (l *Local) Install(ctx context.Context, proxy []string) (Ports, error) {
	if err := l.Manager.Check(); err != nil {
		return Ports{}, err
	}
	p, err := l.FreePorts()
	if err != nil {
		return Ports{}, err
	}
	if err := copyBin(l.Bundled, l.Bin()); err != nil {
		return Ports{}, fmt.Errorf("copy birdied: %w", err)
	}
	if err := l.writeEnvFile(proxy); err != nil {
		return Ports{}, err
	}
	if err := l.Manager.Install(l.definition(p, proxy)); err != nil {
		return Ports{}, err
	}
	if err := l.Manager.Start(l.Service); err != nil {
		return Ports{}, err
	}
	return p, l.WaitReady(ctx)
}

// Rewrite 用现在的端口和代理重写服务定义并重启 Daemon（定义版本过旧、改了出站代理、换端口）。
// 先 birdied stop，进行中的请求做完（§5.6）。
func (l *Local) Rewrite(ctx context.Context, p Ports, proxy []string) error {
	if err := l.Stop(ctx); err != nil {
		return err
	}
	if err := l.writeEnvFile(proxy); err != nil {
		return err
	}
	if err := l.Manager.Install(l.definition(p, proxy)); err != nil {
		return err
	}
	if err := l.Manager.Start(l.Service); err != nil {
		return err
	}
	return l.WaitReady(ctx)
}

// Start 启动已经装上的服务并等它就绪。
func (l *Local) Start(ctx context.Context) error {
	if err := l.Manager.Start(l.Service); err != nil {
		return err
	}
	return l.WaitReady(ctx)
}

// Stop 用 birdied stop 让 Daemon 优雅退出，等它退出完；没在运行时不算错。
func (l *Local) Stop(ctx context.Context) error {
	err := l.cli().Stop(ctx)
	if errors.Is(err, ErrNotRunning) || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// WaitReady 等这一次启动的 Daemon 就绪：控制 socket 应答、runtime.json 是它写的、管理端口的 /healthz
// 返回 200（它在所有状态加载完之后才答话）。超时返回错误，附日志末尾。
func (l *Local) WaitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, l.readyTimeout())
	defer cancel()
	var last error
	for {
		v, err := l.cli().ServerVersion(ctx)
		if err == nil {
			rt, rerr := readRuntime(l.DataDir)
			if rerr == nil && rt.PID == v.ProcessID {
				if err := healthz(ctx, rt.AdminListen); err == nil {
					return nil
				} else {
					last = err
				}
			} else if rerr != nil {
				last = rerr
			}
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return &NotReadyError{Err: last, LogTail: Tail(l.LogFile(), 20)}
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// NotReadyError：Daemon 在时限内没有就绪。LogTail 是它日志的末尾，界面显示出来。
type NotReadyError struct {
	Err     error
	LogTail string
}

func (e *NotReadyError) Error() string {
	return fmt.Sprintf("the local daemon did not become ready: %v", e.Err)
}

func (e *NotReadyError) Unwrap() error { return e.Err }

type runtimeFile struct {
	PID         int    `json:"pid"`
	Listen      string `json:"listen"`
	AdminListen string `json:"adminListen"`
}

func readRuntime(dir string) (runtimeFile, error) {
	var rt runtimeFile
	b, err := os.ReadFile(filepath.Join(dir, "runtime.json"))
	if err != nil {
		return rt, err
	}
	return rt, json.Unmarshal(b, &rt)
}

// AdminURL 是本地 Daemon 现在的管理地址（来自 runtime.json）。
func (l *Local) AdminURL() (string, error) {
	rt, err := readRuntime(l.DataDir)
	if err != nil {
		return "", err
	}
	return "http://" + rt.AdminListen, nil
}

func healthz(ctx context.Context, addr string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("/healthz: %s", resp.Status)
	}
	return nil
}

// Tail 是文件最后 n 行（读不出来时为空）。日志里没有密钥（D16），可以给用户看。
func Tail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	size := st.Size()
	start := max(0, size-64<<10)
	b := make([]byte, size-start)
	if _, err := f.ReadAt(b, start); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// UpdateAvailable 报告安装包里的 birdied 和正在用的不是同一个文件（§5.4“有新版本”、§5.5）。
func (l *Local) UpdateAvailable() (bool, error) {
	a, err := FileHash(l.Bundled)
	if err != nil {
		return false, err
	}
	b, err := FileHash(l.Bin())
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return a != b, nil
}

// Busy 报告 Daemon 现在有没有进行中或排队的请求（升级前等它空闲，D32）。
type Busy func(ctx context.Context) (inFlight, queued int, err error)

// ErrBusy：等了 idleWait 还有进行中的请求；界面让用户选“立即重启”或“稍后”（§5.5）。
var ErrBusy = errors.New("the local daemon is still serving requests")

// RolledBackError：新版本起不来，已经放回旧的那份。LogTail 是新版本的日志末尾。
type RolledBackError struct {
	Err     error
	LogTail string
	// Restarted 为假时旧版本也没起来（比如新版本改了数据格式，旧版本读不了），界面如实报告，不再重试
	Restarted bool
}

func (e *RolledBackError) Error() string {
	if e.Restarted {
		return fmt.Sprintf("the new local daemon did not start (%v); the previous one runs again", e.Err)
	}
	return fmt.Sprintf("the new local daemon did not start (%v), nor did the previous one", e.Err)
}

func (e *RolledBackError) Unwrap() error { return e.Err }

// Upgrade 把安装包里的 birdied 换上去（§5.5）：busy 不为 nil 时先等 Daemon 空闲（最多 idleWait，
// force 时不等）；birdied stop；现有的留作 birdied.prev；原子替换；启动并等就绪。新的起不来就放回
// .prev 再启动，返回 *RolledBackError。
func (l *Local) Upgrade(ctx context.Context, busy Busy, idleWait time.Duration, force bool) error {
	if busy != nil && !force {
		deadline := time.Now().Add(idleWait)
		for {
			in, q, err := busy(ctx)
			if err == nil && in == 0 && q == 0 {
				break
			}
			if time.Now().After(deadline) {
				return ErrBusy
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	if err := l.Stop(ctx); err != nil {
		return err
	}
	if err := copyBin(l.Bin(), l.Prev()); err != nil {
		return fmt.Errorf("keep the previous birdied: %w", err)
	}
	if err := copyBin(l.Bundled, l.Bin()); err != nil {
		return fmt.Errorf("copy birdied: %w", err)
	}
	if err := l.Start(ctx); err == nil {
		return nil
	} else {
		tail := ""
		var nr *NotReadyError
		if errors.As(err, &nr) {
			tail = nr.LogTail
		}
		_ = l.Stop(ctx)
		if cerr := copyBin(l.Prev(), l.Bin()); cerr != nil {
			return &RolledBackError{Err: fmt.Errorf("%v; restoring the previous birdied: %v", err, cerr), LogTail: tail}
		}
		restarted := l.Start(ctx) == nil
		return &RolledBackError{Err: err, LogTail: tail, Restarted: restarted}
	}
}

// Uninstall 停止并删除服务、删除 bin/ 下的二进制和代理文件（§5.6 第 2、4 步）。
// 还原 Agent、吊销 key（第 1 步）、删除钥匙串条目和桌面端的数据（第 4 步）、是否删除 Daemon 的数据目录
// （第 3 步，默认不删）由调用方决定；removeData 为真时这里删掉数据目录。
func (l *Local) Uninstall(ctx context.Context, removeData bool) error {
	if err := l.Stop(ctx); err != nil {
		return err
	}
	if err := l.Manager.Uninstall(l.Service); err != nil {
		return err
	}
	for _, p := range []string{l.Bin(), l.Prev(), l.EnvFile()} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if removeData {
		if err := os.RemoveAll(l.DataDir); err != nil {
			return err
		}
	}
	return nil
}
