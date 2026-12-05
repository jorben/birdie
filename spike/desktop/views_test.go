package main

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/theme"
)

// 无窗口测试：用 MyGo 的 Tester 渲染每个页面、点击、输入，并模拟输入法组字。
// 设置了 SPIKE_SHOTS 时把每个页面的渲染结果存成 PNG（1x 和 2x），CI 上作为产物上传。

func newTester(s *state, scale float32, dark bool) *ui.Tester {
	view := func(c *ui.Context) {
		theme.Apply(c)
		s.testView(c)
	}
	tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	return tt
}

func shot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("SPIKE_SHOTS")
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

func TestPagesRender(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		for _, dark := range []bool{false, true} {
			s := newState()
			tt := newTester(s, scale, dark)
			suffix := map[float32]string{1: "1x", 2: "2x"}[scale]
			if dark {
				suffix += "-dark"
			}
			for i, p := range pages {
				if err := tt.Click(p.title); err != nil {
					t.Fatalf("点击导航 %q：%v", p.title, err)
				}
				tt.Frame()
				if s.page != i {
					t.Fatalf("点击 %q 后 page = %d，想要 %d", p.title, s.page, i)
				}
				shot(t, tt, []string{"providers", "usage", "settings", "diagnostics"}[i]+"-"+suffix)
			}
		}
	}
}

func TestProvidersTableShowsChinese(t *testing.T) {
	s := newState()
	tt := newTester(s, 1, false)
	for _, want := range []string{"DeepSeek 深度求索", "Kimi（月之暗面）", "冷却中"} {
		if !tt.HasText(want) {
			t.Errorf("表格里没有 %q；可见文字：%q", want, tt.Texts())
		}
	}
}

// 输入法：先组字（预编辑文本），再提交，过滤结果按提交后的中文生效。
func TestSearchWithIMEComposition(t *testing.T) {
	s := newState()
	tt := newTester(s, 1, false)
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("点击搜索框：%v", err)
	}
	tt.Compose("shen", 4) // 拼音组字中
	tt.Frame()
	if s.search != "" {
		t.Errorf("组字期间不应写入内容，search = %q", s.search)
	}
	tt.Compose("", 0)
	tt.Type("深度") // 提交
	tt.Frame()
	if s.search != "深度" {
		t.Fatalf("search = %q，想要 %q", s.search, "深度")
	}
	if !tt.HasText("DeepSeek 深度求索") || tt.HasText("OpenRouter") {
		t.Errorf("过滤结果不对；可见文字：%q", tt.Texts())
	}
	shot(t, tt, "providers-search")
}

func TestDiagnosticsWithoutActions(t *testing.T) {
	s := newState()
	tt := newTester(s, 1, false)
	if err := tt.Click("诊断"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("运行"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.results["keychain"] != "此环境不可用" {
		t.Errorf("results = %v", s.results)
	}
}
