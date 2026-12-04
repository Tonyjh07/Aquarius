package uigui

// mathimg.go 块级公式渲染（MATH-1a）：`$$…$$` 独占一段的那种，解析层出 mdMath 块，
// 这里把它画成一张图贴进气泡（D362）。
//
// 为什么自己光栅而不走库的 PNG/PDF 出口：那两条出口把 tdewolff/canvas 与 go-pdf/fpdf
// 一起链进来（另有 20 个模块、十几兆），而我们要的只是「一张 alpha 蒙版按主题色染」。
// 库的排版结果（layout.DisplayList）本身就是纯几何：字形码位 + 基线位置、横线、路径，
// 用 x/image 那套现成光栅器就够了，主题色也不用重排版一次。
//
// 缓存键是「公式源 + 每 em 像素数 + 可用宽 + 字色」四元组：前三项决定像素，第四项决定
// 上色。窗口缩放/换主题会让键变，旧的留在表里等淘汰（见 mathCacheLimit）。

import (
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget/material"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/Tonyjh07/Aquarius/internal/adapter/textmask"
	gtexfonts "github.com/luo-studio/go-tex/tex/fonts"
	gtexlayout "github.com/luo-studio/go-tex/tex/layout"
	"github.com/luo-studio/go-tex/tex/mathstyle"
	"github.com/luo-studio/go-tex/tex/parser"
	"github.com/luo-studio/go-tex/tex/path"
)

const (
	// mathPadEm 图四周留白（em）：字形会超出排版框（斜体右倾、上方重音），不留会被裁。
	mathPadEm = 0.12
	// mathMinScale 超宽时最小的等比缩放：缩到 0.6 为止，再超就裁（plan 的边界）。
	mathMinScale = 0.6
	// mathMaxPixels 单张图的光栅预算（宽×高）；超了不渲染，回落源码卡片——帧循环里
	// 一次几兆的分配不能有。
	mathMaxPixels = 1 << 22
	// mathMinThicknessPx 线宽下限（像素）：0.04em 在 16px 下不到一个像素，不托底会消失。
	mathMinThicknessPx = 0.5
	// mathCacheLimit 缓存条数上限；超出后按「最近使用」淘汰到 3/4。
	mathCacheLimit = 128
)

// mathKey 一张公式图的身份：源 + 像素字号 + 可用宽 + 字色 + 样式（display / inline）。
type mathKey struct {
	src    string
	em     int // 每 em 的像素数（已含 DPI 与主题字号，取整避免亚像素键抖动）
	maxW   int // 可用宽（像素）
	tint   uint32
	inline bool // 行内（mathstyle.Text）：同一条公式在两种样式下排版结果不同
}

// mathEntry 一张已光栅的公式图。ok=false 表示「这条渲染不出来」（解析失败/超预算），
// 一并缓存：坏公式不该每帧重试一次解析。
type mathEntry struct {
	op   paint.ImageOp
	size image.Point
	asc  int // 基线以上高度（行内对齐用；块级不看）
	desc int // 基线以下深度
	used uint64
	ok   bool
}

var mathCache struct {
	sync.Mutex
	m  map[mathKey]mathEntry
	tk uint64
}

// mathImage 公式源 → 可贴的图（ok=false 时调用方回落源码）。
// em = 每 em 的像素数；maxW = 可用宽（像素，≤0 表示不限制）。
func mathImage(src string, em, maxW float64, tint color.NRGBA) (paint.ImageOp, image.Point, bool) {
	op, size, _, _, ok := mathImageStyle(src, em, maxW, tint, false)
	return op, size, ok
}

// mathImageInline 行内公式：同样出图，另给基线上下沿（对齐文字基线用）。排版走
// mathstyle.Text——行内样式的上下限在右侧、字号小一档，与把 display 结果缩小不是一回事。
func mathImageInline(src string, em, maxW float64, tint color.NRGBA) (paint.ImageOp, image.Point, int, int, bool) {
	return mathImageStyle(src, em, maxW, tint, true)
}

// mathImageStyle 样式化的取图（缓存按样式分键）。
func mathImageStyle(src string, em, maxW float64, tint color.NRGBA, inline bool) (paint.ImageOp, image.Point, int, int, bool) {
	if strings.TrimSpace(src) == "" {
		return paint.ImageOp{}, image.Point{}, 0, 0, false
	}
	key := mathKey{src: src, em: int(em + 0.5), maxW: int(maxW), tint: mathTintKey(tint), inline: inline}
	if key.em <= 0 {
		return paint.ImageOp{}, image.Point{}, 0, 0, false
	}
	mathCache.Lock()
	if e, ok := mathCache.m[key]; ok {
		mathCache.tk++
		e.used = mathCache.tk
		mathCache.m[key] = e
		mathCache.Unlock()
		return e.op, e.size, e.asc, e.desc, e.ok
	}
	mathCache.Unlock()

	op, size, asc, desc, ok := mathRaster(src, float64(key.em), float64(key.maxW), tint, inline)
	mathCache.Lock()
	if mathCache.m == nil {
		mathCache.m = map[mathKey]mathEntry{}
	}
	mathCache.tk++
	mathCache.m[key] = mathEntry{op: op, size: size, asc: asc, desc: desc, used: mathCache.tk, ok: ok}
	mathCacheEvict()
	mathCache.Unlock()
	return op, size, asc, desc, ok
}

// mathCacheEvict 超限后按最近使用淘汰到 3/4（调用方持锁）。整表清空的写法更短，但会把
// 屏幕上还在画的其它公式一起赶走，翻页时看得见重新光栅的停顿。
func mathCacheEvict() {
	if len(mathCache.m) <= mathCacheLimit {
		return
	}
	keep := mathCacheLimit * 3 / 4
	for len(mathCache.m) > keep {
		var oldest mathKey
		var min uint64
		first := true
		for k, e := range mathCache.m {
			if first || e.used < min {
				oldest, min, first = k, e.used, false
			}
		}
		delete(mathCache.m, oldest)
	}
}

// mathRaster 解析 → 排版 → 光栅 → 建纹理。失败返回 ok=false，由调用方显示源码——
// 公式排不出来不该让气泡空一块。
func mathRaster(src string, em, maxW float64, tint color.NRGBA, inline bool) (op paint.ImageOp, size image.Point, asc, desc int, ok bool) {
	img, asc, desc, ok := mathDrawStyle(src, em, maxW, tint, inline)
	if !ok {
		return paint.ImageOp{}, image.Point{}, 0, 0, false
	}
	return paint.NewImageOp(img), img.Bounds().Size(), asc, desc, true
}

// mathDraw 光栅出图（还没建纹理）。拆出来是为了测试能直接看像素——paint.ImageOp 读不回来。
func mathDraw(src string, em, maxW float64, tint color.NRGBA) (img *image.RGBA, ok bool) {
	img, _, _, ok = mathDrawStyle(src, em, maxW, tint, false)
	return img, ok
}

// mathDrawStyle 光栅出图并回报基线上下沿。inline 决定 display 还是 text 样式。
func mathDrawStyle(src string, em, maxW float64, tint color.NRGBA, inline bool) (img *image.RGBA, asc, desc int, ok bool) {
	defer func() {
		// 库自带 recover 的地方不多（排版遇到没实现的节点可能直接崩），帧循环不能挂。
		if recover() != nil {
			img, ok = nil, false
		}
	}()
	nodes, err := parser.Parse(src)
	if err != nil {
		return nil, 0, 0, false
	}
	opts := gtexlayout.DefaultOptions()
	if inline {
		opts.Style = mathstyle.Text
	}
	dl := gtexlayout.ToDisplayList(gtexlayout.Layout(nodes, opts))
	if len(dl.Items) == 0 || dl.Width <= 0 {
		return nil, 0, 0, false
	}
	em, pad := mathFit(dl.Width, em, maxW)
	w := int(math.Ceil(dl.Width*em + 2*pad))
	h := int(math.Ceil((dl.Height+dl.Depth)*em + 2*pad))
	if w <= 0 || h <= 0 || w*h > mathMaxPixels {
		return nil, 0, 0, false
	}
	m := textmask.New(w, h)
	mathPaint(m, dl, em, pad)
	return m.Image(tint), int(math.Ceil(dl.Height*em + pad)), int(math.Ceil(dl.Depth*em + pad)), true
}

// mathFit 按可用宽决定每 em 像素数与留白：放不下就等比缩，缩到 mathMinScale 为止。
func mathFit(naturalW, em, maxW float64) (fit, pad float64) {
	pad = em * mathPadEm
	if maxW <= 0 || naturalW*em+2*pad <= maxW {
		return em, pad
	}
	scale := (maxW - 2*pad) / (naturalW * em)
	if scale < mathMinScale {
		scale = mathMinScale // 再窄就不缩了，交给裁切
	}
	em *= scale
	return em, em * mathPadEm
}

// mathPaint 把排版结果逐图元画进掩码。颜色一律交给上色那一步（字形自带 Color 也不用，
// 否则深色主题下会是硬编码的黑色）。
func mathPaint(m *textmask.Mask, dl gtexlayout.DisplayList, em, pad float64) {
	for _, it := range dl.Items {
		switch v := it.(type) {
		case gtexlayout.GlyphPath:
			mathGlyph(m, v, em, pad)
		case gtexlayout.Rect:
			m.Rect(float32(v.X*em+pad), float32(v.Y*em+pad),
				float32((v.X+v.Width)*em+pad), float32((v.Y+v.Height)*em+pad))
		case gtexlayout.Line:
			// 分数线、根号横线：Y 是线中心，厚度即高度。
			t := math.Max(v.Thickness*em, mathMinThicknessPx)
			y := float32(v.Y*em + pad)
			m.Rect(float32(v.X*em+pad), y-float32(t)/2, float32((v.X+v.Width)*em+pad), y+float32(t)/2)
		case gtexlayout.PathItem:
			mathPath(m, v, em, pad)
		}
	}
}

// mathGlyph 一个字形：按 display list 给的字体 ID 与缩放取轮廓，落在基线原点。
func mathGlyph(m *textmask.Mask, g gtexlayout.GlyphPath, em, pad float64) {
	f := mathFace(g.Font)
	if f == nil {
		return // 未知字体（库里有 CJK 回退名）：跳过比画错位置好
	}
	ppem := fixed.Int26_6(em * g.Scale * 64)
	var buf sfnt.Buffer
	idx, err := f.GlyphIndex(&buf, g.CharCode)
	if err != nil || idx == 0 {
		return
	}
	segs, err := f.LoadGlyph(&buf, idx, ppem, nil)
	if err != nil {
		return
	}
	m.Segments(segs, float32(g.X*em+pad), float32(g.Y*em+pad))
}

// mathPath 任意路径：填充的（根号、大括号）直接闭合填，描边的（\cancel 斜杠）按线段
// 展开成有宽度的四边形——不引描边器，公式里这类路径只有一两条直线。
func mathPath(m *textmask.Mask, p gtexlayout.PathItem, em, pad float64) {
	ox, oy := float32(p.X*em+pad), float32(p.Y*em+pad)
	if p.Fill {
		mathFill(m, p.Commands, ox, oy, em)
		return
	}
	mathStroke(m, p.Commands, ox, oy, em)
}

// mathFill 填一条闭合路径。
func mathFill(m *textmask.Mask, cmds []path.Command, ox, oy float32, em float64) {
	f := func(v float64) float32 { return float32(v * em) }
	for _, c := range cmds {
		switch c.Kind {
		case path.KindMoveTo:
			m.MoveTo(ox+f(c.X), oy+f(c.Y))
		case path.KindLineTo:
			m.LineTo(ox+f(c.X), oy+f(c.Y))
		case path.KindQuadTo:
			m.QuadTo(ox+f(c.X1), oy+f(c.Y1), ox+f(c.X), oy+f(c.Y))
		case path.KindCubicTo:
			m.CubeTo(ox+f(c.X1), oy+f(c.Y1), ox+f(c.X2), oy+f(c.Y2), ox+f(c.X), oy+f(c.Y))
		case path.KindClose:
			m.ClosePath()
		}
	}
	m.ClosePath()
}

// mathStroke 描边路径：曲线按 8 段折线采样，逐段画粗线。
func mathStroke(m *textmask.Mask, cmds []path.Command, ox, oy float32, em float64) {
	width := float32(math.Max(1, em/12))
	f := func(v float64) float32 { return float32(v * em) }
	var px, py float32
	var sx, sy float32 // 子路径起点（Close 回到这里）
	for _, c := range cmds {
		switch c.Kind {
		case path.KindMoveTo:
			px, py = ox+f(c.X), oy+f(c.Y)
			sx, sy = px, py
		case path.KindLineTo:
			nx, ny := ox+f(c.X), oy+f(c.Y)
			m.Stroke(px, py, nx, ny, width)
			px, py = nx, ny
		case path.KindQuadTo:
			cx, cy := ox+f(c.X1), oy+f(c.Y1)
			nx, ny := ox+f(c.X), oy+f(c.Y)
			px, py = mathStrokeCurve(m, px, py, cx, cy, cx, cy, nx, ny, width)
		case path.KindCubicTo:
			c1x, c1y := ox+f(c.X1), oy+f(c.Y1)
			c2x, c2y := ox+f(c.X2), oy+f(c.Y2)
			nx, ny := ox+f(c.X), oy+f(c.Y)
			px, py = mathStrokeCurve(m, px, py, c1x, c1y, c2x, c2y, nx, ny, width)
		case path.KindClose:
			if px != sx || py != sy {
				m.Stroke(px, py, sx, sy, width)
			}
			px, py = sx, sy
		}
	}
}

// mathStrokeCurve 三次贝塞尔按固定步数采样成折线，返回新的笔位。
func mathStrokeCurve(m *textmask.Mask, px, py, c1x, c1y, c2x, c2y, ex, ey, width float32) (float32, float32) {
	const steps = 8
	lx, ly := px, py
	for i := 1; i <= steps; i++ {
		t := float32(i) / steps
		u := 1 - t
		x := u*u*u*px + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*ex
		y := u*u*u*py + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*ey
		m.Stroke(lx, ly, x, y, width)
		lx, ly = x, y
	}
	return ex, ey
}

// mathTintKey 字色 → 缓存键的一部分（RGBA 四字节）。
func mathTintKey(c color.NRGBA) uint32 {
	return uint32(c.R)<<24 | uint32(c.G)<<16 | uint32(c.B)<<8 | uint32(c.A)
}

// mathFace 按 go-tex 的字体 ID 取解析后的字体（一 ID 一份：19 套 KaTeX 字体里一次公式
// 通常只用三四套，按需加载）。解析失败留 nil，调用方跳过该字形。
var mathFaceCache sync.Map // string → *sfnt.Font

func mathFace(id string) *sfnt.Font {
	if v, ok := mathFaceCache.Load(id); ok {
		f, _ := v.(*sfnt.Font)
		return f
	}
	ttf, err := gtexfonts.TTF(id)
	if err != nil {
		mathFaceCache.Store(id, (*sfnt.Font)(nil))
		return nil
	}
	f, err := sfnt.Parse(ttf)
	if err != nil {
		mathFaceCache.Store(id, (*sfnt.Font)(nil))
		return nil
	}
	mathFaceCache.Store(id, f)
	return f
}

// mdMathLayout 块级公式的绘制：算图 → 居中 1:1 贴 → 排不出来就回落源码卡片（同 mdCode
// 观感，这样未知宏/超宽超预算时用户看到的是原始 LaTeX，而不是空气泡）。
//
// 居中而不是左对齐：块级公式是「一段显示数学」，与正文段落并列，左齐会让它看起来像多
// 出来的一张图；KaTeX/MathJax 的 display 模式与论文排版都是居中。参照系是**气泡可用宽**
// 而不是图宽——图宽恒等于内容宽，拿它居中等于不居中。图比可用宽还宽时（已按 mathFit 缩
// 到 0.6 再裁）左缘对齐，不再往左溢出。
//
// 公式图是一枚**原子行选键**：没有字形可框选，整块要么全选要么不选，复制出来是原始
// `$$…$$`（粘回文档还是公式）。它仍占一枚键——键序不能因块的种类漂移，否则跨块选择会错位。
func mdMathLayout(gtx layout.Context, th *material.Theme, src string, rs *rowSel, k int, off image.Point) layout.Dimensions {
	em := float64(gtx.Sp(th.TextSize))
	img, sz, ok := mathImage(src, em, float64(gtx.Constraints.Max.X), th.Palette.Fg)
	if !ok {
		return mdBlockWidgetTh(th, mdBlock{kind: mdCode, text: "$$" + src + "$$"}, rs, k, off, nil, nil)(gtx)
	}
	// 返回尺寸仍是图宽（块高度只由图决定），水平位置由偏移决定：外面那层 vstack
	// 按返回的 Size 推进纵向游标，横向它不看。
	//
	// 块**宽**却要按可用宽报（不是图宽）：气泡宽度 = 最宽的那块，若这里只报图宽，居中
	// 偏移就以「比气泡还宽的行宽」为参照系，把图推到气泡外面——一条只有公式的消息里
	// 公式整块看不见，就是这么来的。
	blockW := mdWide(sz.X, gtx.Constraints.Max.X)
	dx := mdMathCenter(blockW, sz.X)
	draw := func(gtx layout.Context) layout.Dimensions {
		o := op.Offset(image.Pt(dx, 0)).Push(gtx.Ops)
		defer o.Pop()
		defer clip.Rect{Max: sz}.Push(gtx.Ops).Pop()
		img.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		return layout.Dimensions{Size: image.Pt(blockW, sz.Y)}
	}
	if rs == nil || rs.u.revealQuiet {
		return draw(gtx) // 半隐正文期不建选键（与文本键的 sel() 返回 nil 同规则）
	}
	// 与 mdCode 同序：先录图 → 记几何 → 画高亮（垫在图下）→ 重放图。图是透明底，
	// 高亮色从字缝里透出来，观感与文本选区一致。
	m := op.Record(gtx.Ops)
	d := draw(gtx)
	shot := m.Stop()
	rs.noteAtom(k, off, image.Pt(dx, 0), sz, "$$"+src+"$$")
	rs.paint(gtx, k, image.Point{})
	shot.Add(gtx.Ops)
	return d
}

// mdMathCenter 居中偏移：可用宽未知（无界约束）或图比它宽时返回 0。
func mdMathCenter(avail, w int) int {
	if avail <= 0 || avail > 1<<20 || w >= avail {
		return 0
	}
	return (avail - w) / 2
}

// mdWide 块宽：图窄于可用宽时按可用宽报（图块/公式块要占满一行并在其中居中），
// 可用宽无界或不可信时退回图宽。
func mdWide(w, avail int) int {
	if avail <= 0 || avail > 1<<20 || w >= avail {
		return w
	}
	return avail
}
