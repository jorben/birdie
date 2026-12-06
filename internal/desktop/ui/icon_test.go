package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 仓库里的 resources/icon.png、icon-dev.png 要和 AppIcon 画出来的一致（改了图形忘了重新生成时失败）。
// 比像素不比字节：PNG 的压缩随 Go 版本可能变。每个通道容许差几级：arm64 上编译器把乘加合成一条
// 指令（FMA），浮点结果和 amd64 差一点，边缘的覆盖率差一两级（CI 上 Linux、Windows 和 macOS 不一样）。
func TestIconFilesUpToDate(t *testing.T) {
	for name, dev := range map[string]bool{"icon.png": false, "icon-dev.png": true} {
		f, err := os.Open(filepath.Join("..", "..", "..", "resources", name))
		if err != nil {
			t.Fatal(err)
		}
		got, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		want := AppIcon(1024, dev)
		if got.Bounds() != want.Bounds() {
			t.Fatalf("%s: %v, want %v", name, got.Bounds(), want.Bounds())
		}
		for y := 0; y < 1024; y++ {
			for x := 0; x < 1024; x++ {
				r1, g1, b1, a1 := got.At(x, y).RGBA()
				r2, g2, b2, a2 := want.At(x, y).RGBA()
				if far(r1, r2) || far(g1, g2) || far(b1, b2) || far(a1, a2) {
					t.Fatalf("%s differs at (%d,%d): run go run ./internal/desktop/ui/icongen", name, x, y)
				}
			}
		}
	}
}

// 图形：眼睛是镂空的，四角在圆角外面是透明的，正式版和 dev 的颜色不同。
func TestAppIcon(t *testing.T) {
	m := Mark(256, image.Black.C)
	if _, _, _, a := m.At(int(256*0.04+markEye.cx*256*0.92), int(256*0.04+markEye.cy*256*0.92)).RGBA(); a != 0 {
		t.Error("the eye is not cut out")
	}
	if _, _, _, a := m.At(int(256*0.04+markBody.cx*256*0.92), int(256*0.04+markBody.cy*256*0.92)).RGBA(); a == 0 {
		t.Error("the body is empty")
	}
	rel, dev := AppIcon(256, false), AppIcon(256, true)
	if _, _, _, a := rel.At(2, 2).RGBA(); a != 0 {
		t.Error("the corner is not transparent")
	}
	if rel.At(40, 128) == dev.At(40, 128) {
		t.Error("the dev icon has the release icon's colours")
	}
}

// far：两个 16 位的通道值差了超过 4/255。图形改动会让整片像素变色，远超过这个量。
func far(a, b uint32) bool {
	d := int(a>>8) - int(b>>8)
	return d > 4 || d < -4
}
