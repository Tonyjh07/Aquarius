package uigui

// diagram.go mermaid 图渲染（MERMAID-1）：围栏标 mermaid 的代码块，解析层出 mdDiagram
// 块，这里把库给的 display list 光栅成两张图（底色 + 线稿）贴进气泡（D367）。
//
// 为什么自己光栅：go-mermaid 的 PNG/PDF 出口各自带一整套绘图器与字体嵌入，而我们要的
// 只是「几何 → 一张按主题色染的图」。库的 ParseAndLayout 输出的 display list 是纯几何
// （形状路径、折线、已换行的文本行），光栅这一层与公式（MATH-1）共用 textmask。
//
// 两张图而不是一张：节点底色要比框线淡。同一张掩码只能上一个颜色，底色与字/线同色会
// 把节点糊成实心块；拆成 wash（形状填充，低透明度）与 ink（框线、箭头、文字，正文色）
// 两层，先贴 wash 再贴 ink，观感与「线上图」一致，也不必为每种主题各算一套混合色。
//
// 度量必须用宿主字体（plan 的硬要求）：库默认用内嵌 Inter，没有 CJK 字形，中文标签按
// 它排出来的宽度会比实际窄，字直接溢出节点框。这里拿平台给的系统字体候选表（与正文
// 同一份，newTheme 记下来）经 sfnt 取宽高，排版与光栅同源同字号。
//
// 缓存键是「图源 + 像素字号 + 可用宽 + 两个颜色」五元组；换主题、缩放窗口都会换键。

import (
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"sync"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget/material"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/luo-studio/go-mermaid"
	"github.com/luo-studio/go-mermaid/displaylist"

	"github.com/Tonyjh07/Aquarius/internal/adapter/textmask"
)

const (
	// diagFontScale 图内文字字号相对正文的比例（与代码卡同档 13/16：图里的字是标注，
	// 不是正文）。
	diagFontScale = 13.0 / 16
	// diagUnitFont 排版字号（display list 单位）。库内部那些间距常量——序列图的角色框
	// 高与消息行距、类图分栏、状态图的起止点半径——都按「正文 4 单位」调过；直接用
	// 像素字号排名义上等价、比例上全错（框装不下字、行距压在字上）。所以排版一律在
	// 4 单位下做，光栅时整体乘一个比例：字与框同源缩放。
	diagUnitFont = 4.0
	// diagPadUnit / diagNodeGapUnit / diagLayerGapUnit 留白与间距（排版单位）。
	diagPadUnit      = 2.0
	diagNodeGapUnit  = 14.0
	diagLayerGapUnit = 22.0
	// diagMinScale 超宽时最小的等比缩放：缩到 0.6 为止，再超就裁（plan 的边界）。
	diagMinScale = 0.6
	// diagMaxPixels 单张图的光栅预算（宽×高）；两张掩码各一份，超了不渲染，回落代码卡。
	diagMaxPixels = 1 << 22
	// diagCacheLimit 缓存条数上限；超出后按最近使用淘汰到 3/4。
	diagCacheLimit = 48
	// diagWashAlpha 节点底色的不透明度（正文色乘这个 alpha）：再深会压住框线，
	// 再浅在浅色主题下看不见。
	diagWashAlpha = 0x1C
)

// diagramKey 一张渲染好的图的身份。
type diagramKey struct {
	src  string
	px   int    // 每 em 像素数（取整，避免亚像素键抖动）
	maxW int    // 可用宽（像素）
	ink  uint32 // 线稿色 + alpha
	wash uint32 // 底色
}

// diagramEntry 两张已光栅的图。ok=false 表示「这张图画不出来」（语法错/超预算），
// 一并缓存：坏图不该每帧重试一次解析。
type diagramEntry struct {
	ink, wash paint.ImageOp
	size      image.Point
	used      uint64
	ok        bool
}

var diagramCache struct {
	sync.Mutex
	m  map[diagramKey]diagramEntry
	tk uint64
}

// diagramImage 图源 → 两张可贴的图（先 wash 后 ink）。ok=false 时调用方回落代码卡。
func diagramImage(src string, px, maxW float64, ink, wash color.NRGBA) (inkOp, washOp paint.ImageOp, size image.Point, ok bool) {
	if strings.TrimSpace(src) == "" {
		return paint.ImageOp{}, paint.ImageOp{}, image.Point{}, false
	}
	key := diagramKey{src: src, px: int(px + 0.5), maxW: int(maxW),
		ink: mathTintKey(ink), wash: mathTintKey(wash)}
	if key.px <= 0 {
		return paint.ImageOp{}, paint.ImageOp{}, image.Point{}, false
	}
	diagramCache.Lock()
	if e, hit := diagramCache.m[key]; hit {
		diagramCache.tk++
		e.used = diagramCache.tk
		diagramCache.m[key] = e
		diagramCache.Unlock()
		return e.ink, e.wash, e.size, e.ok
	}
	diagramCache.Unlock()

	inkImg, washImg, ok := diagramDraw(src, float64(key.px), float64(key.maxW), ink, wash)
	var e diagramEntry
	if ok {
		e.ink = paint.NewImageOp(inkImg)
		e.wash = paint.NewImageOp(washImg)
		e.size = inkImg.Bounds().Size()
		e.ok = true
	}
	diagramCache.Lock()
	if diagramCache.m == nil {
		diagramCache.m = map[diagramKey]diagramEntry{}
	}
	diagramCache.tk++
	e.used = diagramCache.tk
	diagramCache.m[key] = e
	diagramCacheEvict()
	diagramCache.Unlock()
	return e.ink, e.wash, e.size, e.ok
}

// diagramCacheEvict 超限后按最近使用淘汰到 3/4（调用方持锁）。图比公式大得多，整表清空
// 会让翻页时重新光栅好几张，淘汰更划算。
func diagramCacheEvict() {
	if len(diagramCache.m) <= diagCacheLimit {
		return
	}
	keep := diagCacheLimit * 3 / 4
	for len(diagramCache.m) > keep {
		var oldest diagramKey
		var min uint64
		first := true
		for k, e := range diagramCache.m {
			if first || e.used < min {
				oldest, min, first = k, e.used, false
			}
		}
		delete(diagramCache.m, oldest)
	}
}

// diagXf 排版坐标（display list 单位）→ 像素：先等比缩放，再加留白。
type diagXf struct{ s, pad float64 }

func (t diagXf) x(v float64) float32 { return float32(v*t.s + t.pad) }
func (t diagXf) d(v float64) float32 { return float32(v * t.s) }
func (t diagXf) p(p displaylist.Point) (float32, float32) {
	return t.x(p.X), t.x(p.Y)
}

// diagramDraw 解析 → 布局 → 两张掩码。失败返回 ok=false（语法错、空图、超预算）。
func diagramDraw(src string, px, maxW float64, ink, wash color.NRGBA) (inkImg, washImg *image.RGBA, ok bool) {
	defer func() {
		// 库的解析器对畸形输入有 panic 的先例（chart 包），帧循环不能挂。
		if recover() != nil {
			inkImg, washImg, ok = nil, nil, false
		}
	}()
	face, metrics := diagramFace(diagUnitFont)
	dl, err := mermaid.ParseAndLayout(src, mermaid.LayoutOptions{
		Measurer:     &diagMeasurer{face: face, px: diagUnitFont, lineH: metrics.lineH},
		FontSize:     diagUnitFont,
		Padding:      diagPadUnit,
		NodeSpacing:  diagNodeGapUnit,
		LayerSpacing: diagLayerGapUnit,
	})
	if err != nil || dl == nil || dl.Width <= 0 || dl.Height <= 0 || len(dl.Items) == 0 {
		return nil, nil, false
	}
	xf := diagFit(dl.Width, px/diagUnitFont, maxW, diagPadUnit)
	w, h := int(math.Ceil(dl.Width*xf.s+2*xf.pad)), int(math.Ceil(dl.Height*xf.s+2*xf.pad))
	if w <= 0 || h <= 0 || w*h > diagMaxPixels {
		return nil, nil, false
	}
	inkMask, washMask := textmask.New(w, h), textmask.New(w, h)
	diagPaint(inkMask, washMask, dl, xf, float32(diagUnitFont*xf.s), face)
	return inkMask.Image(ink), washMask.Image(wash), true
}

// diagFit 按可用宽决定缩放与留白：放不下就等比缩，缩到 diagMinScale 为止。
// s0 = 每个排版单位对应多少像素（正文目标字号 / diagUnitFont）。
func diagFit(w, s0, maxW, padUnits float64) (xf diagXf) {
	s := s0
	pad := padUnits * s
	if maxW > 0 && w*s+2*pad > maxW && w > 0 {
		s = maxW / (w + 2*padUnits) // 留白跟着缩，宽度刚好用满
		if s < s0*diagMinScale {
			s = s0 * diagMinScale // 再窄就不缩了，交给裁切
		}
		pad = padUnits * s
	}
	return diagXf{s: s, pad: pad}
}

// diagPaint 把 display list 逐项画进两张掩码：形状底色进 wash，其余（框线、箭头、文字）
// 进 ink。颜色与字体一律不取库里的样式：主题色在上色那一步定。
func diagPaint(ink, wash *textmask.Mask, dl *displaylist.DisplayList, xf diagXf, fs float32, face *sfnt.Font) {
	lw := float32(math.Max(1, float64(fs)*0.075))
	lift := diagLabelLift(dl.Items, diagUnitFont*1.35)
	for i, it := range dl.Items {
		switch v := it.(type) {
		case displaylist.Cluster:
			diagCluster(ink, wash, v, xf, lw, fs, face)
		case displaylist.Shape:
			diagShape(ink, wash, v, xf, lw, fs)
		case displaylist.Edge:
			diagEdge(ink, v, xf, lw, fs)
		case displaylist.Text:
			if lift != nil && lift[i] != 0 {
				v.Pos.Y += lift[i] // 同一锚点的多条标签拆开摆（见 diagLabelLift）
			}
			// 骑在连线上的边标签（库把锚点放在线中点、竖排居中）抬半行：文字压着
			// 线条时笔画互相侵占，抬起来以后线从字下面过，读起来干净。
			if v.Role == displaylist.RoleEdgeLabel && v.VAlign == displaylist.VAlignMiddle {
				v.Pos.Y -= diagUnitFont * 0.55
			}
			diagText(ink, v, xf, fs, face)
		case displaylist.Marker:
			// 库的五个图解器目前都不发独立箭头（只发 Edge 自带的 ArrowStart/End），
			// 这里留空：真出现了也不至画错位置。
		}
	}
}

// diagLabelLift 同一锚点上的多条边标签要拆开：状态图里 `A --> B : send` 与
// `B --> A : commit` 是两条反向边，库把它们都摆在同一条直线上、同一个中点，两行字
// 直接叠成一团。按锚点分组、整组竖向摊开（组里只有一条时不动）。
//
// 返回值按 Items 下标给纵向偏移（排版单位）；同组偏移是关于中点对称的。
func diagLabelLift(items []displaylist.Item, lineH float64) []float64 {
	groups := map[[2]int][]int{}
	for i, it := range items {
		t, ok := it.(displaylist.Text)
		if !ok {
			continue
		}
		if t.Role != displaylist.RoleEdgeLabel && t.Role != displaylist.RoleMessageLabel {
			continue
		}
		k := [2]int{int(math.Round(t.Pos.X)), int(math.Round(t.Pos.Y))}
		groups[k] = append(groups[k], i)
	}
	var lift []float64
	for _, idx := range groups {
		if len(idx) < 2 {
			continue
		}
		if lift == nil {
			lift = make([]float64, len(items))
		}
		for j, i := range idx {
			lift[i] = (float64(j) - float64(len(idx)-1)/2) * lineH
		}
	}
	return lift
}

// dpt 像素坐标点。
type dpt struct{ x, y float32 }

// diagCluster 子图底板：浅底 + 细框 + 顶部居中标题。
func diagCluster(ink, wash *textmask.Mask, c displaylist.Cluster, xf diagXf, lw, fs float32, face *sfnt.Font) {
	x0, y0 := xf.x(c.BBox.X), xf.x(c.BBox.Y)
	x1, y1 := xf.x(c.BBox.X+c.BBox.W), xf.x(c.BBox.Y+c.BBox.H)
	wash.Rect(x0, y0, x1, y1)
	diagStrokePoly(ink, []dpt{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}, true, lw)
	if c.Title != "" && face != nil {
		diagTextRun(ink, []string{c.Title}, c.BBox.X+c.BBox.W/2, c.BBox.Y,
			displaylist.AlignCenter, displaylist.VAlignTop, xf, fs, face)
	}
}

// diagShape 一个节点形状。填充进 wash，轮廓进 ink（描边走折线，不引描边器）。
func diagShape(ink, wash *textmask.Mask, s displaylist.Shape, xf diagXf, lw, fs float32) {
	b := s.BBox
	x0, y0 := xf.x(b.X), xf.x(b.Y)
	x1, y1 := xf.x(b.X+b.W), xf.x(b.Y+b.H)
	w, h := x1-x0, y1-y0
	switch s.Kind {
	case displaylist.ShapeKindRect:
		wash.Rect(x0, y0, x1, y1)
		diagStrokePoly(ink, []dpt{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}, true, lw)
	case displaylist.ShapeKindRound:
		r := min32(min32(lw*4, w/2), h/2)
		diagRRect(wash, x0, y0, x1, y1, r)
		diagStrokePoly(ink, diagRRectPts(x0, y0, x1, y1, r), true, lw)
	case displaylist.ShapeKindStadium:
		diagRRect(wash, x0, y0, x1, y1, h/2)
		diagStrokePoly(ink, diagRRectPts(x0, y0, x1, y1, h/2), true, lw)
	case displaylist.ShapeKindCircle:
		diagEllipse(wash, x0, y0, x1, y1)
		diagStrokePoly(ink, diagEllipsePts(x0, y0, x1, y1), true, lw)
	case displaylist.ShapeKindDoubleCircle:
		diagEllipse(wash, x0, y0, x1, y1)
		diagStrokePoly(ink, diagEllipsePts(x0, y0, x1, y1), true, lw)
		g := min32(w, h) * 0.06
		diagStrokePoly(ink, diagEllipsePts(x0+g, y0+g, x1-g, y1-g), true, lw)
	case displaylist.ShapeKindEllipse:
		diagEllipse(wash, x0, y0, x1, y1)
		diagStrokePoly(ink, diagEllipsePts(x0, y0, x1, y1), true, lw)
	case displaylist.ShapeKindDiamond:
		pts := []dpt{{(x0 + x1) / 2, y0}, {x1, (y0 + y1) / 2}, {(x0 + x1) / 2, y1}, {x0, (y0 + y1) / 2}}
		diagFillPoly(wash, pts)
		diagStrokePoly(ink, pts, true, lw)
	case displaylist.ShapeKindHexagon:
		off := w * 0.18
		pts := []dpt{{x0 + off, y0}, {x1 - off, y0}, {x1, (y0 + y1) / 2},
			{x1 - off, y1}, {x0 + off, y1}, {x0, (y0 + y1) / 2}}
		diagFillPoly(wash, pts)
		diagStrokePoly(ink, pts, true, lw)
	case displaylist.ShapeKindCylinder:
		ry := h * 0.12
		wash.Rect(x0, y0+ry, x1, y1-ry)
		diagEllipse(wash, x0, y0, x1, y0+2*ry)
		diagEllipse(wash, x0, y1-2*ry, x1, y1)
		diagStrokePoly(ink, []dpt{{x0, y0 + ry}, {x0, y1 - ry}}, false, lw)
		diagStrokePoly(ink, []dpt{{x1, y0 + ry}, {x1, y1 - ry}}, false, lw)
		diagStrokePoly(ink, diagEllipsePts(x0, y0, x1, y0+2*ry), true, lw)
		// 底部只画前半圈：后半圈被柱身挡住，画全了会出现一条横杠。
		diagStrokePoly(ink, diagArcPts((x0+x1)/2, y1-ry, w/2, ry, 0, math.Pi), false, lw)
	case displaylist.ShapeKindSubroutine:
		wash.Rect(x0, y0, x1, y1)
		diagStrokePoly(ink, []dpt{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}, true, lw)
		in := min32(w*0.08, lw*4)
		diagStrokePoly(ink, []dpt{{x0 + in, y0}, {x0 + in, y1}}, false, lw)
		diagStrokePoly(ink, []dpt{{x1 - in, y0}, {x1 - in, y1}}, false, lw)
	case displaylist.ShapeKindStateBullet:
		diagEllipse(ink, (x0+x1)/2-w/6, (y0+y1)/2-h/6, (x0+x1)/2+w/6, (y0+y1)/2+h/6)
	case displaylist.ShapeKindStateBullseye:
		rOuter, rInner := min32(w, h)/2.2, min32(w, h)/4
		cx, cy := (x0+x1)/2, (y0+y1)/2
		diagStrokePoly(ink, diagEllipsePts(cx-rOuter, cy-rOuter, cx+rOuter, cy+rOuter), true, lw)
		diagEllipse(ink, cx-rInner, cy-rInner, cx+rInner, cy+rInner)
	case displaylist.ShapeKindCustom:
		if len(s.Path) < 3 {
			return
		}
		pts := make([]dpt, len(s.Path))
		for i, p := range s.Path {
			pts[i] = dpt{xf.x(p.X), xf.x(p.Y)}
		}
		diagFillPoly(wash, pts)
		diagStrokePoly(ink, pts, true, lw)
	}
}

// diagEdge 一条边：折线/三次贝塞尔 + 两端箭头。虚线按 dash pattern 走弧长切段。
func diagEdge(m *textmask.Mask, e displaylist.Edge, xf diagXf, lw, fs float32) {
	pts := diagEdgePts(e.Points, xf)
	if len(pts) < 2 {
		return
	}
	width := lw
	var on, off float32
	switch e.LineStyle {
	case displaylist.LineStyleDashed:
		on, off = fs*0.3, fs*0.3
	case displaylist.LineStyleDotted:
		on, off = fs*0.12, fs*0.28
	case displaylist.LineStyleThick:
		width = max32(lw*2.2, lw+0.8)
	}
	if on > 0 {
		diagStrokeDashed(m, pts, width, on, off)
	} else {
		diagStrokePoly(m, pts, false, width)
	}
	// 箭头大小随字号走：太小看不出方向，太大盖住节点边框。
	asz := fs * 0.5
	if e.ArrowEnd != displaylist.MarkerNone {
		tip := pts[len(pts)-1]
		if behind, ok := diagBehind(pts, len(pts)-2, -1, tip); ok {
			diagArrow(m, tip, behind, e.ArrowEnd, asz, width)
		}
	}
	if e.ArrowStart != displaylist.MarkerNone {
		tip := pts[0]
		if behind, ok := diagBehind(pts, 1, 1, tip); ok {
			diagArrow(m, tip, behind, e.ArrowStart, asz, width)
		}
	}
}

// diagEdgePts display list 的点列 → 折线。库的样条路由给的是 4 点一组的三次贝塞尔
// （首点 + 两个控制点 + 终点），这里按 8 段采样成折线——1px 线宽下看不出折。
func diagEdgePts(in []displaylist.Point, xf diagXf) []dpt {
	if len(in) < 2 {
		return nil
	}
	if len(in) >= 4 && len(in)%4 == 0 {
		out := make([]dpt, 0, len(in)/4*8)
		x0, y0 := xf.p(in[0])
		out = append(out, dpt{x0, y0})
		for i := 0; i < len(in); i += 4 {
			c1x, c1y := xf.p(in[i+1])
			c2x, c2y := xf.p(in[i+2])
			ex, ey := xf.p(in[i+3])
			const steps = 8
			for k := 1; k <= steps; k++ {
				t := float32(k) / steps
				u := 1 - t
				x := u*u*u*x0 + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*ex
				y := u*u*u*y0 + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*ey
				out = append(out, dpt{x, y})
			}
			x0, y0 = ex, ey
		}
		return out
	}
	out := make([]dpt, len(in))
	for i, p := range in {
		out[i] = dpt{xf.x(p.X), xf.x(p.Y)}
	}
	return out
}

// diagBehind 从 start 沿 step 方向找第一个与 tip 不重合的点（箭头方向用）：库的样条
// 末段控制点会与端点重合，直接取邻点会得到零向量。
func diagBehind(pts []dpt, start, step int, tip dpt) (dpt, bool) {
	for i := start; i >= 0 && i < len(pts); i += step {
		if pts[i] != tip {
			return pts[i], true
		}
	}
	return dpt{}, false
}

// diagArrow 箭头 + ER 基数记号。方向 = 由 behind 指向 tip。
func diagArrow(m *textmask.Mask, tip, behind dpt, kind displaylist.MarkerKind, size, lw float32) {
	dx, dy := tip.x-behind.x, tip.y-behind.y
	d := float32(math.Hypot(float64(dx), float64(dy)))
	if d < 1e-3 {
		return
	}
	ux, uy := dx/d, dy/d
	px, py := -uy, ux
	bx, by := tip.x-ux*size, tip.y-uy*size
	l := dpt{bx + px*size*0.5, by + py*size*0.5}
	r := dpt{bx - px*size*0.5, by - py*size*0.5}
	switch kind {
	case displaylist.MarkerArrow: // 实心三角
		diagFillPoly(m, []dpt{{tip.x, tip.y}, l, r})
	case displaylist.MarkerArrowOpen: // 开口 V（普通箭头的空心版）
		diagStrokePoly(m, []dpt{l, {tip.x, tip.y}, r}, false, lw)
	case displaylist.MarkerTriangleOpen: // 空心三角（UML 继承/实现）：三条边闭合
		diagStrokePoly(m, []dpt{l, {tip.x, tip.y}, r}, true, lw)
	case displaylist.MarkerDiamondFilled, displaylist.MarkerDiamondOpen:
		bx2, by2 := tip.x-ux*size*1.5, tip.y-uy*size*1.5
		mx, my := tip.x-ux*size*0.75, tip.y-uy*size*0.75
		pts := []dpt{{tip.x, tip.y}, {mx + px*size*0.5, my + py*size*0.5}, {bx2, by2}, {mx - px*size*0.5, my - py*size*0.5}}
		if kind == displaylist.MarkerDiamondFilled {
			diagFillPoly(m, pts)
		} else {
			diagStrokePoly(m, pts, true, lw)
		}
	case displaylist.MarkerCross:
		s := size * 0.5
		diagStrokePoly(m, []dpt{{tip.x - px*s - ux*s, tip.y - py*s - uy*s}, {tip.x + px*s + ux*s, tip.y + py*s + uy*s}}, false, lw)
		diagStrokePoly(m, []dpt{{tip.x + px*s - ux*s, tip.y + py*s - uy*s}, {tip.x - px*s + ux*s, tip.y - py*s + uy*s}}, false, lw)
	case displaylist.MarkerCircleOpen:
		cx, cy := tip.x-ux*size*0.5, tip.y-uy*size*0.5
		diagStrokePoly(m, diagEllipsePts(cx-size*0.4, cy-size*0.4, cx+size*0.4, cy+size*0.4), true, lw)
	case displaylist.MarkerCardinalityOne, displaylist.MarkerCardinalityZeroOrOne,
		displaylist.MarkerCardinalityOneOrMore, displaylist.MarkerCardinalityZeroOrMore:
		diagCardinality(m, tip, ux, uy, px, py, size, kind, lw)
	}
}

// diagCardinality ER 基数记号：一条竖杠 + （按种类）圆点与鸦爪。
func diagCardinality(m *textmask.Mask, tip dpt, ux, uy, px, py, size float32, kind displaylist.MarkerKind, lw float32) {
	bx, by := tip.x-ux*size*0.7, tip.y-uy*size*0.7
	tick := func(x, y float32) {
		diagStrokePoly(m, []dpt{{x + px*size*0.5, y + py*size*0.5}, {x - px*size*0.5, y - py*size*0.5}}, false, lw)
	}
	crow := func() {
		for _, off := range []float32{-0.55, 0, 0.55} {
			diagStrokePoly(m, []dpt{{tip.x, tip.y},
				{tip.x - ux*size + px*off*size, tip.y - uy*size + py*off*size}}, false, lw)
		}
	}
	if kind != displaylist.MarkerCardinalityZeroOrOne && kind != displaylist.MarkerCardinalityZeroOrMore {
		tick(bx, by)
	}
	if kind == displaylist.MarkerCardinalityZeroOrOne || kind == displaylist.MarkerCardinalityZeroOrMore {
		cx, cy := tip.x-ux*size*1.6, tip.y-uy*size*1.6
		diagStrokePoly(m, diagEllipsePts(cx-size*0.35, cy-size*0.35, cx+size*0.35, cy+size*0.35), true, lw)
	}
	if kind == displaylist.MarkerCardinalityOneOrMore || kind == displaylist.MarkerCardinalityZeroOrMore {
		crow()
	}
}

// diagText 一条已换行的文本：按锚点与对齐逐行摆放（库不再折行，这里只负责落位）。
func diagText(m *textmask.Mask, t displaylist.Text, xf diagXf, fs float32, face *sfnt.Font) {
	if face == nil || len(t.Lines) == 0 {
		return
	}
	diagTextRun(m, t.Lines, t.Pos.X, t.Pos.Y, t.Align, t.VAlign, xf, fs, face)
}

// diagTextRun 多行文本按锚点摆放。x/y 用 display list 坐标；对齐与竖排锚点同库语义。
func diagTextRun(m *textmask.Mask, lines []string, posX, posY float64, align displaylist.Align, valign displaylist.VAlign, xf diagXf, fs float32, face *sfnt.Font) {
	if face == nil {
		return
	}
	ppem := fixed.Int26_6(fs * 64)
	var buf sfnt.Buffer
	mt, err := face.Metrics(&buf, ppem, font.HintingNone)
	if err != nil {
		return
	}
	asc := float32(mt.Ascent) / 64
	lineH := float32(mt.Ascent+mt.Descent) / 64
	n := float32(len(lines))
	ax, ay := xf.x(posX), xf.x(posY)
	var top float32
	switch valign {
	case displaylist.VAlignTop:
		top = ay
	case displaylist.VAlignBottom:
		top = ay - n*lineH
	case displaylist.VAlignBaseline:
		top = ay - asc
	default:
		top = ay - n*lineH/2
	}
	for i, ln := range lines {
		baseline := top + float32(i)*lineH + asc
		w := diagStringWidth(face, &buf, ln, ppem)
		var x float32
		switch align {
		case displaylist.AlignCenter:
			x = ax - w/2
		case displaylist.AlignRight:
			x = ax - w
		default:
			x = ax
		}
		diagGlyphs(m, face, &buf, ln, x, baseline, ppem)
	}
}

// diagGlyphs 一行字形的轮廓落进掩码，返回笔位没有用（调用方只要落位）。
func diagGlyphs(m *textmask.Mask, face *sfnt.Font, buf *sfnt.Buffer, s string, x, baseline float32, ppem fixed.Int26_6) {
	for _, r := range s {
		idx, err := face.GlyphIndex(buf, r)
		if err != nil {
			continue
		}
		if idx != 0 {
			segs, err := face.LoadGlyph(buf, idx, ppem, nil)
			if err == nil {
				m.Segments(segs, x, baseline)
			}
		}
		adv, err := face.GlyphAdvance(buf, idx, ppem, font.HintingNone)
		if err != nil {
			continue
		}
		x += float32(adv) / 64
	}
}

// diagStringWidth 一行字的宽（像素）。
func diagStringWidth(face *sfnt.Font, buf *sfnt.Buffer, s string, ppem fixed.Int26_6) float32 {
	var w float32
	for _, r := range s {
		idx, err := face.GlyphIndex(buf, r)
		if err != nil {
			continue
		}
		adv, err := face.GlyphAdvance(buf, idx, ppem, font.HintingNone)
		if err != nil {
			continue
		}
		w += float32(adv) / 64
	}
	return w
}

// diagMeasurer 布局期的度量（库的 Measurer 接口）：宿主字体 + 行高 = ascent+descent，
// 与光栅那一步同源同字号，所以量出来的框刚好装得下画出来的字。
type diagMeasurer struct {
	face  *sfnt.Font
	px    float64 // 字号（像素）
	lineH float64

	cache map[string]diagMeasure
}

type diagMeasure struct{ w, h float64 }

// Measure 返回 (宽, 行高)。
func (d *diagMeasurer) Measure(text string, role displaylist.Role) (w, h float64) {
	if d.face == nil {
		// 没有可用字体（无 CJK 的系统）：按字宽估一个能装下的框，字画不出来但版式不塌。
		// 生产路径不会走到这里——平台候选表里总有中文字体。
		var est float64
		for _, r := range text {
			if r < 0x2E80 {
				est += d.px * 0.55
			} else {
				est += d.px
			}
		}
		return est, d.lineH
	}
	key := string(role) + "\x00" + text
	if d.cache != nil {
		if m, ok := d.cache[key]; ok {
			return m.w, m.h
		}
	} else {
		d.cache = map[string]diagMeasure{}
	}
	var buf sfnt.Buffer
	ppem := fixed.Int26_6(d.px * 64)
	w = float64(diagStringWidth(d.face, &buf, text, ppem))
	d.cache[key] = diagMeasure{w: w, h: d.lineH}
	return w, d.lineH
}

// diagFont 图内文字用的字体与行高（按字号）。返回 nil = 没有可用字体。
type diagFontMetrics struct {
	face  *sfnt.Font
	lineH float64
}

var diagFontCache struct {
	sync.Mutex
	byKey map[string]diagFontMetrics
}

// diagramFaceCands 平台给的系统字体候选表（newTheme 记下；与正文同一份）。
var diagramFontPaths struct {
	sync.Mutex
	paths []string
}

// setDiagramFontPaths 主题组装时记下候选表（不解析：没有图就不读那份几十兆的字体）。
func setDiagramFontPaths(paths []string) {
	diagramFontPaths.Lock()
	diagramFontPaths.paths = append(diagramFontPaths.paths[:0], paths...)
	diagramFontPaths.Unlock()
}

// diagramFace 取（必要时解析并缓存）图内文字字体 + 行高。解析按候选表路径缓存：
// 同一份字体只读一次，多窗复用。
func diagramFace(px float64) (*sfnt.Font, diagFontMetrics) {
	diagramFontPaths.Lock()
	paths := append([]string(nil), diagramFontPaths.paths...)
	diagramFontPaths.Unlock()
	key := strings.Join(paths, "\x00")
	diagFontCache.Lock()
	m, ok := diagFontCache.byKey[key]
	if !ok {
		if diagFontCache.byKey == nil {
			diagFontCache.byKey = map[string]diagFontMetrics{}
		}
		m.face = loadDiagramFace(paths)
		diagFontCache.byKey[key] = m
	}
	diagFontCache.Unlock()
	if m.face == nil {
		return nil, diagFontMetrics{lineH: px * 1.3}
	}
	var buf sfnt.Buffer
	if mt, err := m.face.Metrics(&buf, fixed.Int26_6(px*64), font.HintingNone); err == nil {
		m.lineH = float64(mt.Ascent+mt.Descent) / 64
	}
	return m.face, m
}

// loadDiagramFace 首个能解析的候选胜出（与正文同一条「默认家族优先级」，中文标签才有
// 字形可画）。取集合的第 0 面：msyh.ttc 里是雅黑常规。
func loadDiagramFace(paths []string) *sfnt.Font {
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		coll, err := sfnt.ParseCollection(b)
		if err != nil || coll.NumFonts() == 0 {
			continue
		}
		f, err := coll.Font(0)
		if err != nil {
			continue
		}
		return f
	}
	return nil
}

// —— 掩码绘制的小工具 ——

// diagFillPoly 多边形填充。
func diagFillPoly(m *textmask.Mask, pts []dpt) {
	if len(pts) < 3 {
		return
	}
	m.MoveTo(pts[0].x, pts[0].y)
	for _, p := range pts[1:] {
		m.LineTo(p.x, p.y)
	}
	m.ClosePath()
}

// diagStrokePoly 折线描边（closed 时补最后一条边）。逐段四边形，拐角在 1px 线宽下看不出。
//
// 横平竖直的段先对齐到像素中心：13px 字号下线宽约 1px，落在半像素边界上会被平摊成
// 两条 50% 的灰线，看着像虚线；对齐后是一条实线。斜线保持原样，交给抗锯齿。
func diagStrokePoly(m *textmask.Mask, pts []dpt, closed bool, width float32) {
	stroke := func(a, b dpt) {
		hw := width / 2
		if math.Abs(float64(a.x-b.x)) < 0.6 {
			x := float32(math.Floor(float64((a.x+b.x)/2))) + 0.5
			m.Rect(x-hw, min32(a.y, b.y), x+hw, max32(a.y, b.y))
			return
		}
		if math.Abs(float64(a.y-b.y)) < 0.6 {
			y := float32(math.Floor(float64((a.y+b.y)/2))) + 0.5
			m.Rect(min32(a.x, b.x), y-hw, max32(a.x, b.x), y+hw)
			return
		}
		m.Stroke(a.x, a.y, b.x, b.y, width)
	}
	for i := 1; i < len(pts); i++ {
		stroke(pts[i-1], pts[i])
	}
	if closed && len(pts) > 2 {
		stroke(pts[len(pts)-1], pts[0])
	}
}

// diagStrokeDashed 按弧长切段的描边：on 画、off 空。虚线框与虚箭头的观感全靠它。
func diagStrokeDashed(m *textmask.Mask, pts []dpt, width, on, off float32) {
	if on <= 0 || off < 0 {
		diagStrokePoly(m, pts, false, width)
		return
	}
	phase := float32(0) // 当前在 on/off 周期里的位置
	for i := 1; i < len(pts); i++ {
		d := dpt{pts[i].x - pts[i-1].x, pts[i].y - pts[i-1].y}
		l := float32(math.Hypot(float64(d.x), float64(d.y)))
		if l < 1e-4 {
			continue
		}
		dx, dy := d.x/l, d.y/l
		t := float32(0)
		for t < l {
			seg := on - phase
			if seg <= 0 {
				seg = off - (phase - on)
			}
			if seg <= 1e-4 {
				phase = 0
				continue
			}
			end := min32(t+seg, l)
			if phase < on {
				m.Stroke(pts[i-1].x+dx*t, pts[i-1].y+dy*t,
					pts[i-1].x+dx*end, pts[i-1].y+dy*end, width)
			}
			phase += end - t
			if phase >= on+off {
				phase = 0
			}
			t = end
		}
	}
}

// diagRRect 圆角矩形填充（四个角用二次贝塞尔近似圆弧）。
func diagRRect(m *textmask.Mask, x0, y0, x1, y1, r float32) {
	if r < 0.5 {
		m.Rect(x0, y0, x1, y1)
		return
	}
	m.MoveTo(x0+r, y0)
	m.LineTo(x1-r, y0)
	m.QuadTo(x1, y0, x1, y0+r)
	m.LineTo(x1, y1-r)
	m.QuadTo(x1, y1, x1-r, y1)
	m.LineTo(x0+r, y1)
	m.QuadTo(x0, y1, x0, y1-r)
	m.LineTo(x0, y0+r)
	m.QuadTo(x0, y0, x0+r, y0)
	m.ClosePath()
}

// diagRRectPts 圆角矩形边界折线（描边用）：四角各 5 段，13px 字号下看不出折。
func diagRRectPts(x0, y0, x1, y1, r float32) []dpt {
	r = max32(min32(r, min32((x1-x0)/2, (y1-y0)/2)), 0)
	if r < 0.5 {
		return []dpt{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}}
	}
	const steps = 5
	out := make([]dpt, 0, 4*(steps+1))
	corner := func(cx, cy float32, a0 float64) {
		for i := 0; i <= steps; i++ {
			a := a0 + math.Pi/2*float64(i)/steps
			out = append(out, dpt{cx + r*float32(math.Cos(a)), cy + r*float32(math.Sin(a))})
		}
	}
	corner(x1-r, y0+r, -math.Pi/2)
	corner(x1-r, y1-r, 0)
	corner(x0+r, y1-r, math.Pi/2)
	corner(x0+r, y0+r, math.Pi)
	return out
}

// diagEllipse 椭圆填充（64 段折线，13px 下足够圆）。
func diagEllipse(m *textmask.Mask, x0, y0, x1, y1 float32) {
	diagFillPoly(m, diagEllipsePts(x0, y0, x1, y1))
}

// diagEllipsePts 椭圆边界折线。
func diagEllipsePts(x0, y0, x1, y1 float32) []dpt {
	cx, cy := (x0+x1)/2, (y0+y1)/2
	rx, ry := (x1-x0)/2, (y1-y0)/2
	return diagArcPts(cx, cy, rx, ry, 0, 2*math.Pi)
}

// diagArcPts 圆弧折线（角度用弧度，0 = 右侧，顺时针为正在 y 向下的坐标里）。
func diagArcPts(cx, cy, rx, ry float32, a0, a1 float64) []dpt {
	n := int(math.Ceil((a1 - a0) / (math.Pi / 16)))
	if n < 8 {
		n = 8
	}
	out := make([]dpt, 0, n)
	for i := 0; i <= n; i++ {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		out = append(out, dpt{cx + rx*float32(math.Cos(a)), cy + ry*float32(math.Sin(a))})
	}
	return out
}

// min32 / max32 单精度版（float32 的 min/max 内建要 Go 1.21+ 的同型重载，
// 这里显式包一层，读起来比到处写转换清楚）。
func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func max32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

// mdDiagramLayout 图块的绘制：算图 → 居中 1:1 贴 → 画不出来就回落代码卡（同 mdCode
// 观感，用户看到的是源码而不是空气泡）。
//
// 居中而不左对齐：图是「一段图」而不是一段文本，与块级公式同一个理由（见 mdMathLayout）。
// 原子行选键同公式：整块全选或全不选，复制出来是带围栏的源码，粘回去还能重新渲染。
func mdDiagramLayout(gtx layout.Context, th *material.Theme, src string, rs *rowSel, k int, off image.Point, dc *diagCard) layout.Dimensions {
	// withFix 把内容与角上的重画钮叠成一层：两种情况（画成了图 / 回落代码卡）都要这枚
	// 按钮——恰恰是「画不出来」的时候用户最需要它。
	withFix := func(inner layout.Widget) layout.Dimensions {
		if dc == nil {
			return inner(gtx)
		}
		return layout.Stack{Alignment: layout.NE}.Layout(gtx,
			layout.Stacked(inner),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{
					Top: diagFixInsetDp, Right: diagFixInsetDp,
				}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return diagFixButton(gtx, th, dc)
				})
			}),
		)
	}
	fallback := func() layout.Dimensions {
		return withFix(mdBlockWidgetTh(th, mdBlock{kind: mdCode, lang: "mermaid", text: src}, rs, k, off, nil, nil))
	}
	px := float64(gtx.Sp(th.TextSize * 13.0 / 16))
	ink := th.Palette.Fg
	wash := ink
	wash.A = diagWashAlpha
	inkOp, washOp, sz, ok := diagramImage(src, px, float64(gtx.Constraints.Max.X), ink, wash)
	if !ok {
		return fallback()
	}
	// 块宽按可用宽算（不是图宽）：气泡宽度由最宽的那块决定，若这里只报图宽，居中偏移
	// 就会以「比气泡还宽的行宽」为参照系，把图推到气泡外面去（图注/公式在窄气泡里
	// 整块消失，就是这么来的）。
	avail := gtx.Constraints.Max.X
	blockW := mdWide(sz.X, avail)
	dx := mdMathCenter(blockW, sz.X)
	draw := func(gtx layout.Context) layout.Dimensions {
		o := op.Offset(image.Pt(dx, 0)).Push(gtx.Ops)
		defer o.Pop()
		defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
		washOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		inkOp.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(blockW, sz.Y)}
	}
	return withFix(func(gtx layout.Context) layout.Dimensions {
		m := op.Record(gtx.Ops)
		d := draw(gtx)
		shot := m.Stop()
		rs.noteAtom(k, off, image.Pt(dx, 0), sz, mdDiagramSource(src))
		rs.paint(gtx, k, image.Point{})
		shot.Add(gtx.Ops)
		return d
	})
}

// mdDiagramSource 图块复制出去的文本：带围栏的源码（粘回对话或另存都还是这张图）。
func mdDiagramSource(src string) string {
	return "```mermaid\n" + strings.TrimRight(src, "\n") + "\n```"
}
