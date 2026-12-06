package e2e

import (
	"bytes"
	"debug/pe"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jorben/birdie/pkg/api"
)

// PE 可选头里的子系统（winnt.h）。
const (
	subsystemGUI     = 2 // IMAGE_SUBSYSTEM_WINDOWS_GUI
	subsystemConsole = 3 // IMAGE_SUBSYSTEM_WINDOWS_CUI
)

// Windows 上有两个 birdied（docs/m2/01-plan.md §5.2、docs/subsystems/daemonctl.md）：
//   - birdied.exe 是控制台程序，终端里运行子命令时 cmd、PowerShell 会等它结束；
//   - birdiedw.exe 是同一份代码以 -H windowsgui 链接的 GUI 程序，任务计划在用户的登录会话里
//     运行它时不弹控制台窗口。本地 Daemon 的服务指向它。
//
// 两者都交叉编译出来看 PE 头的子系统；在 Windows 上再确认经管道读 birdiedw 的输出不受影响
// （桌面端就是这样调用它的）。
func TestWindowsGUISubsystem(t *testing.T) {
	dir := t.TempDir()
	build := func(name string, ldflags ...string) string {
		out := filepath.Join(dir, name)
		args := append([]string{"build", "-o", out}, ldflags...)
		cmd := exec.Command("go", append(args, "github.com/jorben/birdie/cmd/birdied")...)
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", name, err, b)
		}
		return out
	}
	console := build("birdied.exe")
	gui := build("birdiedw.exe", "-ldflags=-H windowsgui")
	for path, want := range map[string]uint16{console: subsystemConsole, gui: subsystemGUI} {
		f, err := pe.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		var got uint16
		switch h := f.OptionalHeader.(type) {
		case *pe.OptionalHeader64:
			got = h.Subsystem
		case *pe.OptionalHeader32:
			got = h.Subsystem
		}
		f.Close()
		if got != want {
			t.Errorf("%s: subsystem %d, want %d", filepath.Base(path), got, want)
		}
	}
	if runtime.GOOS != "windows" {
		return
	}
	var out bytes.Buffer
	cmd := exec.Command(gui, "version", "--client", "--json")
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("birdiedw version: %v", err)
	}
	var v struct {
		Client struct{ APIVersion string } `json:"client"`
	}
	if json.Unmarshal(out.Bytes(), &v) != nil || v.Client.APIVersion != api.Version {
		t.Fatalf("birdiedw's output through a pipe: %q", out.String())
	}
}
