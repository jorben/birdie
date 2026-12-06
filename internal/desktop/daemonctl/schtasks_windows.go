package daemonctl

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
)

// Schtasks 把服务装成任务计划里当前用户登录时运行的任务（§5.2），用 XML 定义（schtasks /Create /XML），
// 路径里的空格不用另外转义（W14 发现第 7 条）。
type Schtasks struct {
	// TempDir 放注册时用的 XML 文件，注册完删掉
	TempDir string
	r       runner
}

// NewManager 是这个平台的服务管理器。
func NewManager(home, logFile string) Manager { return &Schtasks{TempDir: os.TempDir()} }

func (s *Schtasks) Kind() string            { return "schtasks" }
func (s *Schtasks) Check() error            { return nil }
func (s *Schtasks) File(name string) string { return "" }
func taskName(name string) string           { return `\` + name }
func (s *Schtasks) query(name string) (string, error) {
	return s.r.run("schtasks", "/Query", "/TN", taskName(name), "/XML")
}

func (s *Schtasks) Installed(name string) (bool, int, error) {
	out, err := s.query(name)
	if err != nil {
		// 不存在时 schtasks 报错（文字随系统语言变），按没装处理
		return false, 0, nil
	}
	return true, definitionVersion(out), nil
}

func (s *Schtasks) Install(def Definition) error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.TempDir, "birdie-task-*.xml")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	if _, err := f.Write(utf16File(taskXML(def, u.Username))); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if _, err := s.r.run("schtasks", "/Create", "/TN", taskName(def.Name), "/XML", filepath.Clean(path), "/F"); err != nil {
		return err
	}
	return s.Start(def.Name)
}

func (s *Schtasks) Start(name string) error {
	if _, err := s.query(name); err != nil {
		return ErrNotInstalled
	}
	_, err := s.r.run("schtasks", "/Run", "/TN", taskName(name))
	return err
}

func (s *Schtasks) Uninstall(name string) error {
	if _, err := s.query(name); err != nil {
		return nil
	}
	_, _ = s.r.run("schtasks", "/End", "/TN", taskName(name))
	_, err := s.r.run("schtasks", "/Delete", "/TN", taskName(name), "/F")
	if err != nil && strings.Contains(err.Error(), "cannot find") {
		return nil
	}
	return err
}
