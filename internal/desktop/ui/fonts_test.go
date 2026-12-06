package ui

import (
	"encoding/json"
	"os"
	"runtime"
	"testing"

	mui "github.com/egoist/mygo/ui"
	"golang.org/x/image/font/sfnt"
)

// 兜底字体要覆盖中文文案里的每个字：Linux 上没有中文字体时，界面上的字全靠它。
// 文案里加了子集里没有的字时这里失败，按 fonts/README.md 重新生成子集。
func TestFallbackFontCoversCatalog(t *testing.T) {
	f, err := sfnt.Parse(fallbackCJK)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../locales/zh-Hans.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]any
	if err := json.Unmarshal(b, &catalog); err != nil {
		t.Fatal(err)
	}
	var buf sfnt.Buffer
	missing := map[rune]bool{}
	for _, v := range catalog {
		s, ok := v.(string)
		if !ok {
			continue
		}
		for _, r := range s {
			// 中日韩的部首和汉字从 U+2E80 起；在这之前的（•、·、—）是拉丁字体就有的，Linux 上没有中文字体时
			// 也画得出来（DejaVu 等）
			if r < 0x2E80 || missing[r] {
				continue
			}
			if g, err := f.GlyphIndex(&buf, r); err != nil || g == 0 {
				missing[r] = true
			}
		}
	}
	if len(missing) > 0 {
		var rs []rune
		for r := range missing {
			rs = append(rs, r)
		}
		t.Errorf("兜底字体里没有这些字：%q；按 fonts/README.md 重新生成子集", string(rs))
	}
	// 日常的字也在（GB 2312 一级汉字）
	for _, r := range "深度求索月之暗面路由组" {
		if g, err := f.GlyphIndex(&buf, r); err != nil || g == 0 {
			t.Errorf("兜底字体里没有常用字 %q", r)
		}
	}
}

// 没有中文字体的 Linux 上，注册兜底字体后中文确实画出来了，而不是空白（W14 发现第 1 条）。
// 系统有中文字体时跳过：CI 的 Linux job 在安装 fonts-noto-cjk 之前单独跑这一条。
func TestCJKFallbackRenders(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("只有 Linux 可能缺中文字体")
	}
	if systemHasCJK() {
		t.Skip("系统有中文字体；CI 在安装字体之前单独跑这一条")
	}
	registered, err := EnsureCJKFont()
	if err != nil || !registered {
		t.Fatalf("EnsureCJKFont = %v, %v", registered, err)
	}
	if inked := inkedPixels(t, "路由组设置"); inked < 200 {
		t.Fatalf("中文只画出 %d 个像素，兜底字体没有生效", inked)
	}
}

// inkedPixels 画一行字，数和背景不同的像素。
func inkedPixels(t *testing.T, text string) int {
	t.Helper()
	tt := mui.NewTester(func(c *mui.Context) {
		ApplyTheme(c)
		mui.Box(c).Fill().Background(c.Theme().Background).Padding(10).Children(func() {
			mui.Text(c, text).FontSize(32)
		})
	}, 400, 80)
	img := tt.Image()
	bg := img.RGBAAt(2, 2)
	n := 0
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			p := img.RGBAAt(x, y)
			if absDiff(p.R, bg.R)+absDiff(p.G, bg.G)+absDiff(p.B, bg.B) > 60 {
				n++
			}
		}
	}
	return n
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
