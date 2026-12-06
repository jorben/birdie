package pages

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"

	dui "github.com/jorben/birdie/internal/desktop/ui"
)

// 无窗口测试：用 MyGo 的 ui.Tester 渲染页面（docs/m2/01-plan.md §9）。设置了 BIRDIE_DESKTOP_SHOTS 时
// 把渲染结果存成 PNG（1x、2x，浅色、深色），CI 上作为产物上传，给人看，不做像素比较。

func render(t *testing.T, view func(*ui.Context), scale float32, dark bool) *ui.Tester {
	t.Helper()
	tt := ui.NewTesterWith(func(c *ui.Context) {
		dui.ApplyTheme(c)
		view(c)
	}, 1000, 700, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	return tt
}

func shot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("BIRDIE_DESKTOP_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, runtime.GOOS+"-"+name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestHomeRenders(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		for _, dark := range []bool{false, true} {
			tt := render(t, Home, scale, dark)
			if !tt.HasText("birdie") {
				t.Fatalf("scale %v dark %v: 没有渲染出应用名；可见文字：%q", scale, dark, tt.Texts())
			}
			name := map[float32]string{1: "1x", 2: "2x"}[scale]
			if dark {
				name += "-dark"
			}
			shot(t, tt, "home-"+name)
		}
	}
}
