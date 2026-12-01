// Package textmask 把矢量轮廓光栅成一张单色图。
//
// 公式（MATH-1）与图表（MERMAID-1）的排版库都只给几何：字形码位 + 基线位置、多边形路径、
// 线段，不给像素。两处最终都要「按主题色染成一张图、paint.ImageOp 贴进气泡」，所以把光栅
// 这一层收在这里：调用方只管填路径，Image() 出图。
//
// 字形轮廓由 x/image/font/sfnt 取（该包给出的坐标 Y 轴向下，与这里的路径同一个方向），
// 因此字形与线条可以交替画进同一张掩码，不必两次上色再合成。
//
// 坐标系：像素，原点在左上，Y 向下。所有坐标都允许落在画布外（超出的部分被裁掉），
// 调用方不必自己算包围盒。
package textmask

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Mask 累积中的掩码：一个 rasterizer + 画布尺寸。
type Mask struct {
	w, h int
	ras  *vector.Rasterizer
}

// New 起一张 w×h 的空掩码（非正尺寸按 1×1 处理，避免调用方为退化尺寸另写分支）。
func New(w, h int) *Mask {
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	return &Mask{w: w, h: h, ras: vector.NewRasterizer(w, h)}
}

// Size 画布尺寸（像素）。
func (m *Mask) Size() image.Point { return image.Pt(m.w, m.h) }

// MoveTo 起一条新轮廓。
func (m *Mask) MoveTo(x, y float32) { m.ras.MoveTo(x, y) }

// LineTo 直线到 (x, y)。
func (m *Mask) LineTo(x, y float32) { m.ras.LineTo(x, y) }

// QuadTo 二次贝塞尔：(bx, by) 是控制点，(cx, cy) 是终点。
func (m *Mask) QuadTo(bx, by, cx, cy float32) { m.ras.QuadTo(bx, by, cx, cy) }

// CubeTo 三次贝塞尔：两个控制点 + 终点。
func (m *Mask) CubeTo(bx, by, cx, cy, dx, dy float32) { m.ras.CubeTo(bx, by, cx, cy, dx, dy) }

// ClosePath 闭合当前轮廓（填洞靠非零环绕规则，字形内孔即由此成立）。
func (m *Mask) ClosePath() { m.ras.ClosePath() }

// Rect 填一个轴对齐矩形（x0/y0 ≤ x1/y1，反序自动交换）。
func (m *Mask) Rect(x0, y0, x1, y1 float32) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x1-x0 <= 0 || y1-y0 <= 0 {
		return
	}
	m.MoveTo(x0, y0)
	m.LineTo(x1, y0)
	m.LineTo(x1, y1)
	m.LineTo(x0, y1)
	m.ClosePath()
}

// Segments 整段字形轮廓搬进掩码（segs 来自 sfnt.Font.LoadGlyph，26.6 定点、Y 轴向下）；
// (ox, oy) 是该字形的基线原点。
func (m *Mask) Segments(segs sfnt.Segments, ox, oy float32) {
	open := false
	pt := func(p fixed.Point26_6) (float32, float32) {
		return ox + float32(p.X)/64, oy + float32(p.Y)/64
	}
	for _, s := range segs {
		switch s.Op {
		case sfnt.SegmentOpMoveTo:
			if open {
				m.ClosePath()
			}
			x, y := pt(s.Args[0])
			m.MoveTo(x, y)
			open = true
		case sfnt.SegmentOpLineTo:
			x, y := pt(s.Args[0])
			m.LineTo(x, y)
		case sfnt.SegmentOpQuadTo:
			bx, by := pt(s.Args[0])
			x, y := pt(s.Args[1])
			m.QuadTo(bx, by, x, y)
		case sfnt.SegmentOpCubeTo:
			bx, by := pt(s.Args[0])
			cx, cy := pt(s.Args[1])
			x, y := pt(s.Args[2])
			m.CubeTo(bx, by, cx, cy, x, y)
		}
	}
	if open {
		m.ClosePath()
	}
}

// Stroke 画一条有宽度的线段（轴线近似：沿线段取法向 ±width/2 的四边形，两端各外延
// width/2 补角）。只用于公式里 \cancel 之类的一两条斜杠——不值得为圆头端点引一套描边器。
func (m *Mask) Stroke(ax, ay, bx, by, width float32) {
	if width <= 0 {
		return
	}
	dx, dy := bx-ax, by-ay
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l < 1e-4 {
		return
	}
	ux, uy := dx/l, dy/l
	nx, ny := -uy*width/2, ux*width/2
	ax, ay = ax-ux*width/2, ay-uy*width/2
	bx, by = bx+ux*width/2, by+uy*width/2
	m.MoveTo(ax+nx, ay+ny)
	m.LineTo(bx+nx, by+ny)
	m.LineTo(bx-nx, by-ny)
	m.LineTo(ax-nx, ay-ny)
	m.ClosePath()
}

// Image 上色出图：覆盖率作 alpha，RGB 全取 c。c.A 也参与（半透明字色照样跟主题走）。
func (m *Mask) Image(c color.NRGBA) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, m.w, m.h))
	m.ras.Draw(dst, dst.Bounds(), image.NewUniform(c), image.Point{})
	return dst
}
