package ui

import (
	"image"
	"image/color"
	"image/draw"
	"slices"

	"golang.org/x/image/vector"
)

// 应用图标和托盘图标共用的图形：一只朝右的小鸟（birdie），只用几何形状拼成，在 16 像素的托盘里也认得出。
// 坐标是 [0,1] 的单位方框；Mark 的眼睛是镂空的。
//
// resources/icon.png、icon-dev.png 由 AppIcon 画出（go run ./internal/desktop/ui/icongen），
// TestIconFilesUpToDate 确认仓库里的文件和代码一致。

type ellipse struct{ cx, cy, rx, ry float32 }

var (
	markBody  = ellipse{0.47, 0.60, 0.31, 0.25}
	markHead  = ellipse{0.66, 0.38, 0.17, 0.17}
	markEye   = ellipse{0.705, 0.345, 0.036, 0.036}
	markBeak  = [][2]float32{{0.79, 0.30}, {0.97, 0.38}, {0.80, 0.46}}
	markTail  = [][2]float32{{0.30, 0.50}, {0.03, 0.36}, {0.08, 0.46}, {0.22, 0.72}}
	markLegsL = [][2]float32{{0.42, 0.82}, {0.46, 0.82}, {0.45, 0.96}, {0.41, 0.96}}
	markLegsR = [][2]float32{{0.54, 0.82}, {0.58, 0.82}, {0.57, 0.96}, {0.53, 0.96}}
)

// 四段三次贝塞尔近似椭圆的控制点系数
const kappa = 0.5522848

func (e ellipse) add(z *vector.Rasterizer, x0, y0, s float32) {
	cx, cy, rx, ry := x0+e.cx*s, y0+e.cy*s, e.rx*s, e.ry*s
	kx, ky := rx*kappa, ry*kappa
	z.MoveTo(cx+rx, cy)
	z.CubeTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	z.CubeTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	z.CubeTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	z.CubeTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	z.ClosePath()
}

// addPoly 加一个多边形。Rasterizer 按有向面积累加，和椭圆方向相反的形状叠上去会互相抵消，
// 所以先统一成椭圆的方向（屏幕坐标里顺时针，有向面积为正）。
func addPoly(z *vector.Rasterizer, pts [][2]float32, x0, y0, s float32) {
	var area float32
	for i, p := range pts {
		q := pts[(i+1)%len(pts)]
		area += p[0]*q[1] - q[0]*p[1]
	}
	if area < 0 {
		pts = slices.Clone(pts)
		slices.Reverse(pts)
	}
	z.MoveTo(x0+pts[0][0]*s, y0+pts[0][1]*s)
	for _, p := range pts[1:] {
		z.LineTo(x0+p[0]*s, y0+p[1]*s)
	}
	z.ClosePath()
}

// markMask 是图形的覆盖率：画在 size×size 的画布上，图形占 (x0,y0) 起边长 s 的方框。
func markMask(size int, x0, y0, s float32) *image.Alpha {
	z := vector.NewRasterizer(size, size)
	markBody.add(z, x0, y0, s)
	markHead.add(z, x0, y0, s)
	addPoly(z, markBeak, x0, y0, s)
	addPoly(z, markTail, x0, y0, s)
	addPoly(z, markLegsL, x0, y0, s)
	addPoly(z, markLegsR, x0, y0, s)
	mask := image.NewAlpha(image.Rect(0, 0, size, size))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	eye := vector.NewRasterizer(size, size)
	markEye.add(eye, x0, y0, s)
	hole := image.NewAlpha(mask.Bounds())
	eye.Draw(hole, hole.Bounds(), image.Opaque, image.Point{})
	for i := range mask.Pix {
		mask.Pix[i] = uint8(uint16(mask.Pix[i]) * uint16(255-hole.Pix[i]) / 255)
	}
	return mask
}

// Mark 是 size×size 的图形，颜色是 ink，其余透明（托盘的模板图标用黑色）。
func Mark(size int, ink color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	pad := float32(size) * 0.04
	draw.DrawMask(img, img.Bounds(), image.NewUniform(ink), image.Point{}, markMask(size, pad, pad, float32(size)-2*pad), image.Point{}, draw.Over)
	return img
}

// AppIcon 是应用图标：圆角方块（按 macOS 的网格，1024 里留 100 的边）上一只白色的鸟。
// dev 构建用石板灰，和正式版在程序坞、任务栏里分得开（D33）。
func AppIcon(size int, dev bool) *image.NRGBA {
	top, bottom := color.NRGBA{0xEA, 0x58, 0x0C, 0xFF}, color.NRGBA{0x9A, 0x34, 0x12, 0xFF}
	if dev {
		top, bottom = color.NRGBA{0x64, 0x74, 0x8B, 0xFF}, color.NRGBA{0x1E, 0x29, 0x3B, 0xFF}
	}
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	f := float32(size) / 1024
	inset, side, radius := 100*f, 824*f, 185*f
	tile := roundedRect(size, inset, inset, side, side, radius)
	for y := 0; y < size; y++ {
		t := float32(y) / float32(size-1)
		c := color.NRGBA{lerp(top.R, bottom.R, t), lerp(top.G, bottom.G, t), lerp(top.B, bottom.B, t), 0xFF}
		for x := 0; x < size; x++ {
			if a := tile.AlphaAt(x, y).A; a > 0 {
				c.A = a
				img.SetNRGBA(x, y, c)
			}
		}
	}
	s := side * 0.66
	bird := markMask(size, inset+(side-s)/2, inset+(side-s)/2, s)
	draw.DrawMask(img, img.Bounds(), image.White, image.Point{}, bird, image.Point{}, draw.Over)
	return img
}

func lerp(a, b uint8, t float32) uint8 { return uint8(float32(a) + (float32(b)-float32(a))*t + 0.5) }

func roundedRect(size int, x, y, w, h, r float32) *image.Alpha {
	z := vector.NewRasterizer(size, size)
	k := r * (1 - kappa)
	z.MoveTo(x+r, y)
	z.LineTo(x+w-r, y)
	z.CubeTo(x+w-k, y, x+w, y+k, x+w, y+r)
	z.LineTo(x+w, y+h-r)
	z.CubeTo(x+w, y+h-k, x+w-k, y+h, x+w-r, y+h)
	z.LineTo(x+r, y+h)
	z.CubeTo(x+k, y+h, x, y+h-k, x, y+h-r)
	z.LineTo(x, y+r)
	z.CubeTo(x, y+k, x+k, y, x+r, y)
	z.ClosePath()
	mask := image.NewAlpha(image.Rect(0, 0, size, size))
	z.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	return mask
}
