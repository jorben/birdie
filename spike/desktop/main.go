// Command desktop 是 birdie 桌面端的技术验证原型（M1 W14，docs/m1/01-plan.md §11）。
//
// 它验证 MyGo + Onevra 能否撑起桌面端：侧边栏外壳、表格、图表、设置页，
// 以及钥匙串、托盘、用户级服务这些桌面集成。数据都是假的，验证完可以删掉。
//
//	go run .               打开窗口
//	go run . --selftest    不开窗口，检查钥匙串和用户级服务，输出 JSON
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/shells/sidebar"
	"github.com/oneo-me/onevra/source/theme"
)

func main() {
	probeOut := flag.String("probe-run", "", "测试服务执行的内容：写入这个文件后退出")
	selftest := flag.Bool("selftest", false, "不开窗口，检查钥匙串和用户级服务")
	flag.Parse()
	switch {
	case *probeOut != "":
		os.Exit(probeRun(*probeOut))
	case *selftest:
		os.Exit(runSelftest())
	}
	runApp()
}

func runSelftest() int {
	result := map[string]string{
		"os":       runtime.GOOS + "/" + runtime.GOARCH,
		"keychain": probeKeychain(),
		"service":  probeService(),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(result)
	return 0
}

func runApp() {
	mygo.App.SetName("birdie spike")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	s := newState()
	var shell *sidebar.Shell
	var tray *mygo.Tray
	async := func(id string, f func() string) func() string {
		return func() string {
			go func() {
				r := f()
				mygo.RunOnMain(func() {
					s.results[id] = r
					if shell != nil {
						shell.Window().Invalidate()
					}
				})
			}()
			return "运行中…"
		}
	}
	s.actions = map[string]func() string{
		"keychain": async("keychain", probeKeychain),
		"service":  async("service", probeService),
		"tray": func() string {
			if tray != nil {
				return "通过：托盘图标已经存在"
			}
			var err error
			tray, err = mygo.NewTray(mygo.TrayOptions{
				ID: "main", Icon: trayIcon(), IconIsTemplate: runtime.GOOS == "darwin", ToolTip: "birdie spike",
			})
			if err != nil {
				return "失败：" + err.Error()
			}
			tray.OnClick(func() {
				if shell != nil {
					shell.Window().Show()
					shell.Window().Focus()
				}
			})
			return "通过：已创建托盘图标，点击它会把窗口带到前面"
		},
	}
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if tray != nil {
			tray.Destroy()
		}
	})
	mygo.App.WhenReady(func() {
		shell = sidebar.NewShell(sidebar.ShellOptions{
			Title: "birdie 技术验证", Width: 1000, Height: 700, MinWidth: 760, MinHeight: 520,
			Theme: theme.Onevra,
			Left: func(c *ui.Context) {
				s.left(c, sidebar.HeaderHeight(c))
			},
			Content: func(c *ui.Context) {
				c.OnShortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
				s.content(c, sidebar.HeaderHeight(c))
			},
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func trayIcon() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	ink := color.NRGBA{R: 79, G: 124, B: 255, A: 255}
	if runtime.GOOS == "darwin" {
		ink = color.NRGBA{A: 255} // 模板图标：系统按菜单栏的明暗着色
	}
	for _, r := range []image.Rectangle{image.Rect(8, 6, 24, 10), image.Rect(8, 14, 22, 18), image.Rect(8, 22, 24, 26), image.Rect(8, 6, 12, 26)} {
		draw.Draw(img, r, image.NewUniform(ink), image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(fmt.Sprint("trayIcon: ", err))
	}
	return b.Bytes()
}
