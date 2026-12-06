package pages

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	dui "github.com/jorben/birdie/internal/desktop/ui"
)

// 无窗口测试：用 MyGo 的 ui.Tester 渲染和操作页面（docs/m2/01-plan.md §9）。设置了 BIRDIE_DESKTOP_SHOTS 时
// 把渲染结果存成 PNG（中文、英文，1x、2x，浅色、深色），CI 上作为产物上传，给人看，不做像素比较。

var languages = []string{"en", "zh-Hans"}

// TestMain 和应用一样，系统没有中文字体时先注册兜底字体（只在 Linux 上可能发生）。
func TestMain(m *testing.M) {
	if _, err := dui.EnsureCJKFont(); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func render(t *testing.T, s *Shell, locale string, scale float32, dark bool) *ui.Tester {
	t.Helper()
	tt := ui.NewTesterWith(s.Preview, 1000, 700, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: true}})
	tt.SetLocale(locale)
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

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("点击 %q：%v；可见文字：%q", label, err, tt.Texts())
	}
}

// clickNth 点第 n 个（从 0 数，从上到下）名字是 label 的元素：主题和语言的“跟随系统”同名。
func clickNth(t *testing.T, tt *ui.Tester, label string, n int) {
	t.Helper()
	var found []ui.Rect
	for _, a := range tt.AccessAll() {
		if a.Name == label && a.Bounds.W > 0 && a.Bounds.H > 0 {
			found = append(found, a.Bounds)
		}
	}
	slices.SortFunc(found, func(a, b ui.Rect) int { return int(a.Y - b.Y) })
	if n >= len(found) {
		t.Fatalf("只有 %d 个 %q", len(found), label)
	}
	r := found[n]
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
}

func want(t *testing.T, tt *ui.Tester, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if !tt.HasText(s) {
			t.Fatalf("没有渲染出 %q；可见文字：%q", s, tt.Texts())
		}
	}
}

// 每种语言、缩放和明暗下，侧边栏、占位页面和设置页都渲染出来，文字是这种语言的。
func TestShellRenders(t *testing.T) {
	texts := map[string][]string{
		"en":      {"This computer", "Agents", "Routing groups", "API keys", "Settings"},
		"zh-Hans": {"本机", "Agents", "路由组", "API Key", "设置"},
	}
	settings := map[string][]string{
		"en":      {"Appearance", "Theme", "Match system", "Light", "Dark", "Language", "English", "简体中文", "About", "Version 1.2.3", "Development build"},
		"zh-Hans": {"外观", "主题", "跟随系统", "浅色", "深色", "语言", "English", "简体中文", "关于", "版本 1.2.3", "开发构建"},
	}
	for _, lang := range languages {
		for _, scale := range []float32{1, 2} {
			for _, dark := range []bool{false, true} {
				s := &Shell{Page: Agents, Languages: languages, Version: "1.2.3", Dev: true}
				tt := render(t, s, lang, scale, dark)
				name := lang + map[float32]string{1: "-1x", 2: "-2x"}[scale]
				if dark {
					name += "-dark"
				}
				want(t, tt, texts[lang]...)
				shot(t, tt, "agents-"+name)
				s.Page = Settings
				tt.Frame()
				for _, s := range settings[lang] {
					if !slices.ContainsFunc(tt.Texts(), func(v string) bool { return v == s || len(v) > len(s) && v[:len(s)] == s }) {
						t.Fatalf("%s：设置页没有 %q；可见文字：%q", name, s, tt.Texts())
					}
				}
				shot(t, tt, "settings-"+name)
			}
		}
	}
}

// 点侧边栏的每一项都切到那一页，并告诉调用方（存进 prefs.json）。
func TestNavigation(t *testing.T) {
	var got []Page
	s := &Shell{Languages: languages, OnPage: func(p Page) { got = append(got, p) }}
	tt := render(t, s, "en", 1, false)
	for _, c := range []struct {
		label string
		page  Page
	}{{"Providers", Providers}, {"Usage", Usage}, {"Settings", Settings}, {"Agents", Agents}} {
		click(t, tt, c.label)
		if s.Page != c.page {
			t.Fatalf("点 %q 后在 %v 页", c.label, s.Page)
		}
	}
	if !slices.Equal(got, []Page{Providers, Usage, Settings, Agents}) {
		t.Errorf("OnPage 收到 %v", got)
	}
	// 再点当前页不算切换
	click(t, tt, "Agents")
	if len(got) != 4 {
		t.Errorf("点当前页也调用了 OnPage：%v", got)
	}
}

// 中英文切换：设置页选了语言，调用方据此 SetLocale，下一帧整个窗口换成那种语言；选“跟随系统”是 ""。
func TestLanguageSwitch(t *testing.T) {
	var chosen []string
	s := &Shell{Page: Settings, Languages: languages, OnLanguage: func(tag string) { chosen = append(chosen, tag) }}
	tt := render(t, s, "en", 1, false)
	click(t, tt, "简体中文")
	if s.Language != "zh-Hans" || !slices.Equal(chosen, []string{"zh-Hans"}) {
		t.Fatalf("选了简体中文：Language %q，回调 %q", s.Language, chosen)
	}
	tt.SetLocale(s.Language) // 应用里是 mygo.App.SetLocale
	tt.Frame()
	want(t, tt, "设置", "语言", "路由组")
	if tt.HasText("Settings") {
		t.Fatal("换成中文后还有英文的 Settings")
	}
	shot(t, tt, "settings-switched-zh-Hans")
	clickNth(t, tt, "跟随系统", 1) // 第一个是主题的
	if s.Language != "" || !slices.Equal(chosen, []string{"zh-Hans", ""}) {
		t.Fatalf("选了跟随系统：Language %q，回调 %q", s.Language, chosen)
	}
	click(t, tt, "English")
	if s.Language != "en" {
		t.Fatalf("选了 English：Language %q", s.Language)
	}
}

// 浅色深色：设置页选了明暗，调用方据此 mygo.Theme.SetSource。
func TestThemeSwitch(t *testing.T) {
	var got []Theme
	s := &Shell{Page: Settings, Languages: languages, OnTheme: func(th Theme) { got = append(got, th) }}
	tt := render(t, s, "en", 1, false)
	click(t, tt, "Dark")
	click(t, tt, "Light")
	click(t, tt, "Match system")
	if !slices.Equal(got, []Theme{ThemeDark, ThemeLight, ThemeSystem}) || s.Theme != ThemeSystem {
		t.Fatalf("OnTheme 收到 %v，Theme %v", got, s.Theme)
	}
}

func TestPageIDs(t *testing.T) {
	seen := map[string]bool{}
	for p := Page(0); p < pageCount; p++ {
		id := p.ID()
		if id == "" || seen[id] {
			t.Fatalf("%d 的 ID %q 为空或重复", p, id)
		}
		seen[id] = true
		if q, ok := PageByID(id); !ok || q != p {
			t.Fatalf("PageByID(%q) = %v, %v", id, q, ok)
		}
	}
	if _, ok := PageByID("nope"); ok {
		t.Fatal("不认识的名字也认了")
	}
	if Page(-1).ID() != "" || pageCount.ID() != "" {
		t.Fatal("越界的页面有 ID")
	}
}

// 用伪语言 en-XA 渲染每一页：经过文案函数的文字都被加上方括号、拉长三分之一。没有方括号的就是
// 写死在代码里的字面文字（docs/m2/02-lessons.md §4）。例外只有各语言的自称（“English”“简体中文”）。
// 设置页的 en-XA 截图用来看拉长后的布局。从右到左（ar-XB）要在真实窗口里看：ui.Tester 的
// SetDirection 没有把这个布局镜像过来，真实窗口（MYGO_LOCALE=ar-XB）是镜像的。
func TestNoLiteralText(t *testing.T) {
	autonyms := map[string]bool{"English": true, "简体中文": true}
	for p := Page(0); p < pageCount; p++ {
		s := &Shell{Page: p, Languages: languages, Version: "1.2.3", Dev: true}
		tt := render(t, s, "en-XA", 1, false)
		for _, text := range tt.Texts() {
			if !autonyms[text] && !strings.HasPrefix(text, "[") {
				t.Errorf("%s 页的 %q 没有经过文案函数", p.ID(), text)
			}
		}
		if p == Settings {
			shot(t, tt, "settings-en-XA")
		}
	}
}
