package appdirs

import (
	"fmt"
	"testing"
)

func env(m map[string]string) Getenv { return func(k string) string { return m[k] } }

// 三个平台、各种环境变量组合下，桌面端（正式版和 dev 构建）的每个目录都不等于、也不在
// Daemon 的数据目录（正式版和 dev 构建）里，反过来也不包含它（docs/m2/01-plan.md §4.3）。
func TestDesktopDirsStayOutOfDaemonDirs(t *testing.T) {
	envs := map[string][]map[string]string{
		"darwin": {
			{"HOME": "/Users/u"},
			{"HOME": "/Users/u", "XDG_CONFIG_HOME": "/Users/u/.config"},
			// 有人把 XDG_CONFIG_HOME 指到 Application Support：两边成了兄弟目录，仍然不重叠
			{"HOME": "/Users/u", "XDG_CONFIG_HOME": "/Users/u/Library/Application Support"},
			{"HOME": "/Users/u", "XDG_CONFIG_HOME": "/users/U/library/application support"},
		},
		"linux": {
			{"HOME": "/home/u"},
			{"HOME": "/home/u", "XDG_CONFIG_HOME": "/home/u/.config"},
			{"HOME": "/home/u", "XDG_CONFIG_HOME": "/srv/cfg"},
			{"HOME": "/home/u", "XDG_CONFIG_HOME": "relative"}, // 相对路径不算，两边都忽略
		},
		"windows": {
			{"APPDATA": `C:\Users\u\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\u\AppData\Local`, "USERPROFILE": `C:\Users\u`},
			{"APPDATA": `C:\Users\u\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\u\AppData\Roaming`, "USERPROFILE": `C:\Users\u`},
			{"USERPROFILE": `C:\Users\u`},
			{"APPDATA": `c:\users\U\appdata\roaming`, "LOCALAPPDATA": `C:\Users\u\AppData\Local`},
		},
	}
	for goos, list := range envs {
		for i, m := range list {
			getenv := env(m)
			for _, desktopDev := range []bool{false, true} {
				d, ok := DesktopDirs(goos, getenv, desktopDev)
				if !ok {
					t.Fatalf("%s #%d dev=%v: 算不出桌面端的目录", goos, i, desktopDev)
				}
				for _, daemonDev := range []bool{false, true} {
					daemon := Daemon(goos, getenv, daemonDev)
					if daemon == "" {
						t.Fatalf("%s #%d: 算不出 Daemon 的目录", goos, i)
					}
					for _, dir := range d.All() {
						if Overlaps(goos, dir, daemon) {
							t.Errorf("%s #%d desktopDev=%v daemonDev=%v: 桌面端的 %s 和 Daemon 的 %s 重叠", goos, i, desktopDev, daemonDev, dir, daemon)
						}
					}
				}
			}
			// dev 构建和正式版的桌面端目录也互不重叠
			rel, _ := DesktopDirs(goos, getenv, false)
			dev, _ := DesktopDirs(goos, getenv, true)
			for _, a := range rel.All() {
				for _, b := range dev.All() {
					if Overlaps(goos, a, b) {
						t.Errorf("%s #%d: 正式版的 %s 和 dev 构建的 %s 重叠", goos, i, a, b)
					}
				}
			}
		}
	}
}

func TestDirs(t *testing.T) {
	cases := []struct {
		goos string
		env  map[string]string
		dev  bool
		want Desktop
		// Daemon 的默认数据目录：和 internal/daemon/config 原来的规则一致
		daemon string
	}{
		{"darwin", map[string]string{"HOME": "/Users/u"}, false,
			Desktop{"/Users/u/Library/Application Support/birdie-desktop", "/Users/u/Library/Application Support/birdie-desktop/bin", "/Users/u/Library/Application Support/birdie-desktop/logs", ""},
			"/Users/u/.config/birdie"},
		{"linux", map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": "/x"}, true,
			Desktop{"/x/birdie-desktop-dev", "/x/birdie-desktop-dev/bin", "/x/birdie-desktop-dev/logs", ""},
			"/x/birdie-dev"},
		{"windows", map[string]string{"APPDATA": `C:\Users\u\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\u\AppData\Local`}, false,
			Desktop{`C:\Users\u\AppData\Roaming\birdie-desktop`, `C:\Users\u\AppData\Local\birdie-desktop\bin`, `C:\Users\u\AppData\Local\birdie-desktop\logs`, `C:\Users\u\AppData\Local\birdie-desktop`},
			`C:\Users\u\AppData\Roaming\birdie`},
		{"windows", map[string]string{"USERPROFILE": `C:\Users\u`}, true,
			Desktop{`C:\Users\u\AppData\Roaming\birdie-desktop-dev`, `C:\Users\u\AppData\Local\birdie-desktop-dev\bin`, `C:\Users\u\AppData\Local\birdie-desktop-dev\logs`, `C:\Users\u\AppData\Local\birdie-desktop-dev`},
			`C:\Users\u\.config\birdie-dev`},
	}
	for _, c := range cases {
		name := fmt.Sprintf("%s dev=%v", c.goos, c.dev)
		got, ok := DesktopDirs(c.goos, env(c.env), c.dev)
		if !ok || got != c.want {
			t.Errorf("%s: DesktopDirs = %+v, %v; want %+v", name, got, ok, c.want)
		}
		// 卸载删的最上层目录要盖住全部目录
		for _, dir := range got.All() {
			covered := false
			for _, r := range got.Roots() {
				covered = covered || Overlaps(c.goos, dir, r) && len(r) <= len(dir)
			}
			if !covered {
				t.Errorf("%s: %s is not under any of Roots %v", name, dir, got.Roots())
			}
		}
		if got := Daemon(c.goos, env(c.env), c.dev); got != c.daemon {
			t.Errorf("%s: Daemon = %q; want %q", name, got, c.daemon)
		}
	}
}

func TestOverlaps(t *testing.T) {
	cases := []struct {
		goos, a, b string
		want       bool
	}{
		{"linux", "/a/birdie", "/a/birdie", true},
		{"linux", "/a/birdie/logs", "/a/birdie", true},
		{"linux", "/a/birdie", "/a/birdie/logs", true},
		{"linux", "/a/birdie-desktop", "/a/birdie", false}, // 前缀相同但不是子目录
		{"linux", "/a/Birdie", "/a/birdie", false},
		{"darwin", "/a/Birdie/x", "/a/birdie", true},
		{"windows", `C:\A\birdie\`, `c:\a\BIRDIE`, true},
		{"windows", `C:/A/birdie/bin`, `C:\A\birdie`, true},
		{"windows", `C:\A\birdie-desktop`, `C:\A\birdie`, false},
	}
	for _, c := range cases {
		if got := Overlaps(c.goos, c.a, c.b); got != c.want {
			t.Errorf("Overlaps(%s, %q, %q) = %v; want %v", c.goos, c.a, c.b, got, c.want)
		}
	}
}
