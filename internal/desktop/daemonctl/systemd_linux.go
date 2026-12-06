package daemonctl

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Systemd 把服务装成 systemd 的用户服务（systemctl --user，不需要 root）。
type Systemd struct {
	// Dir 是 unit 文件所在的目录，默认 $XDG_CONFIG_HOME/systemd/user（未设置时 ~/.config/systemd/user）
	Dir string
	r   runner
}

// NewManager 是这个平台的服务管理器。
func NewManager(home, logFile string) Manager {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" || !filepath.IsAbs(base) {
		base = filepath.Join(home, ".config")
	}
	return &Systemd{Dir: filepath.Join(base, "systemd", "user")}
}

func (s *Systemd) Kind() string { return "systemd" }

func (s *Systemd) File(name string) string { return filepath.Join(s.Dir, name+".service") }

// Check 区分 systemctl --user 不能用的三种原因（docs/m2/02-lessons.md §2，参照 magpie 的 reachable）：
// 没有 systemd、WSL 没开 systemd、会话没有用户总线（经 su、sudo 进来的）。
func (s *Systemd) Check() error {
	_, err := s.r.run("systemctl", "--user", "is-system-running")
	if err == nil {
		return nil
	}
	if errors.Is(err, exec.ErrNotFound) {
		if wsl() {
			return &ErrUnsupported{Kind: "wsl-without-systemd", Reason: "WSL runs without systemd: turn it on with [boot] systemd=true in /etc/wsl.conf, then run wsl --shutdown"}
		}
		return &ErrUnsupported{Kind: "no-systemd", Reason: "this system has no systemd (systemctl is not on PATH), which installing the local daemon needs"}
	}
	msg := err.Error()
	if strings.Contains(msg, "bus") || strings.Contains(msg, "XDG_RUNTIME_DIR") {
		return &ErrUnsupported{Kind: "no-user-bus", Reason: fmt.Sprintf("systemctl --user cannot reach this session's service manager: log in as this user directly, not through su or sudo (%s)", msg)}
	}
	// is-system-running 在 degraded 时也非零退出，用户服务照样能跑
	return nil
}

func wsl() bool {
	b, _ := os.ReadFile("/proc/version")
	return strings.Contains(strings.ToLower(string(b)), "microsoft")
}

func (s *Systemd) Installed(name string) (bool, int, error) {
	b, err := os.ReadFile(s.File(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	return true, definitionVersion(string(b)), nil
}

func (s *Systemd) systemctl(args ...string) (string, error) {
	return s.r.run("systemctl", append([]string{"--user"}, args...)...)
}

// Install 写 unit 文件，enable（登录后启动），再 restart（装在一个正在运行的旧定义上时换成新的）。
func (s *Systemd) Install(def Definition) error {
	if err := s.Check(); err != nil {
		return err
	}
	if err := private(s.File(def.Name), []byte(unitText(def))); err != nil {
		return err
	}
	unit := def.Name + ".service"
	if _, err := s.systemctl("daemon-reload"); err != nil {
		return err
	}
	if _, err := s.systemctl("enable", unit); err != nil {
		return err
	}
	_, err := s.systemctl("restart", unit)
	return err
}

func (s *Systemd) Start(name string) error {
	if _, err := os.Stat(s.File(name)); err != nil {
		return ErrNotInstalled
	}
	_, err := s.systemctl("start", name+".service")
	return err
}

func (s *Systemd) Uninstall(name string) error {
	if _, err := os.Stat(s.File(name)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	unit := name + ".service"
	_, _ = s.systemctl("disable", "--now", unit)
	if err := os.Remove(s.File(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, _ = s.systemctl("daemon-reload")
	_, _ = s.systemctl("reset-failed", unit)
	return nil
}
