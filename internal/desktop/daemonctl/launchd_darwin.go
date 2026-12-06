package daemonctl

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// Launchd 把服务装成当前用户的 launchd 用户代理（~/Library/LaunchAgents/<Label>.plist）。
type Launchd struct {
	// Dir 是 plist 所在的目录，默认 ~/Library/LaunchAgents
	Dir string
	// LogFile 收 Daemon 的标准输出和错误（启动失败时的输出）
	LogFile string
	r       runner
}

// NewManager 是这个平台的服务管理器。home 是用户主目录；logFile 收服务的标准输出。
func NewManager(home, logFile string) Manager {
	return &Launchd{Dir: filepath.Join(home, "Library", "LaunchAgents"), LogFile: logFile}
}

func (l *Launchd) Kind() string { return "launchd" }
func (l *Launchd) Check() error { return nil }

func (l *Launchd) File(name string) string { return filepath.Join(l.Dir, name+".plist") }

func domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func (l *Launchd) Installed(name string) (bool, int, error) {
	b, err := os.ReadFile(l.File(name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	return true, definitionVersion(string(b)), nil
}

func (l *Launchd) loaded(name string) bool {
	_, err := l.r.run("launchctl", "print", domain()+"/"+name)
	return err == nil
}

// Install 写 plist 并载入（RunAtLoad：载入即启动）。已经载入的旧定义先卸下：launchd 只在载入时读文件。
func (l *Launchd) Install(def Definition) error {
	if l.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(l.LogFile), 0o700); err != nil {
			return err
		}
	}
	if err := private(l.File(def.Name), []byte(plistText(def, l.LogFile))); err != nil {
		return err
	}
	if l.loaded(def.Name) {
		_, _ = l.r.run("launchctl", "bootout", domain()+"/"+def.Name)
	}
	_, err := l.r.run("launchctl", "bootstrap", domain(), l.File(def.Name))
	return err
}

// Start：没载入（比如上次卸下了）就载入；载入了但没在运行（birdied stop 之后，KeepAlive 不会拉起正常退出的）
// 就 kickstart。
func (l *Launchd) Start(name string) error {
	if !l.loaded(name) {
		if _, err := os.Stat(l.File(name)); err != nil {
			return ErrNotInstalled
		}
		_, err := l.r.run("launchctl", "bootstrap", domain(), l.File(name))
		return err
	}
	_, err := l.r.run("launchctl", "kickstart", domain()+"/"+name)
	return err
}

func (l *Launchd) Uninstall(name string) error {
	if l.loaded(name) {
		_, _ = l.r.run("launchctl", "bootout", domain()+"/"+name)
	}
	if err := os.Remove(l.File(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
