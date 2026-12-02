package uigui

// paratext.go 自绘段落（MATH-1b）：把一段文字排成「行盒 + 原子」的横向流。
//
// 为什么要自己排：行内公式是一张图，它必须作为一个**不可断的原子**插在句子中间，而
// material.Label 只接受一个字符串、折行在它内部完成，没有插原子的入口。形状借用浏览器
// 的 inline formatting context：段落是行盒容器，文本 run 与公式原子各自报告「宽度 +
// 基线上沿 + 下沿」，组装器按剩余宽逐个消费。折行规则仍是 go-text 的 UAX #14（shaper
// 自己算），所以中文避头尾与逐字换行都不变；原子的宽度不经过 shaper，也就不存在占位符
// 宽度对不上的问题。
//
// 与 shaper 的多行排版对齐的三条口径（照 gotext.calculateYOffsets）：
//   1. 行距 = PxPerEm（Params.LineHeight 为 0 时 shaper 用 max run size）；
//   2. 首行基线 = 该行 ascent 向上取整；
//   3. 之后每行基线 = 首行基线 + 行距。
// 逐行整形（MaxLines=1）拿到的字形 Y 恒等于本行 ascent，所以画的时候要减掉它、换成
// 组装器算出的基线。
//
// 选择几何也在这里产出（逐 rune 盒 + 视觉行带），不再经 widget.Selectable——它把排版
// 焊在自己内部。行内公式在文本里占**一个** U+FFFC，复制时换回 LaTeX 源。

import (
	"image"
	"image/color"
	"math"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// mathAtomRune 行内公式在段落文本里的占位（复制时换回 LaTeX 源）。
const mathAtomRune = '\uFFFC'

// paraStyle 段落样式：与 material.LabelStyle 同源（同 shaper、同字号、同字重、同颜色）。
// face 留空 = 主题正文字面；代码块传等宽面（D365 起代码正文也走这套组装器，D366）。
type paraStyle struct {
	size   unit.Sp
	weight font.Weight
	col    color.NRGBA
	face   font.Typeface
}

// flowItem 行内一项：一段字形，或一枚公式图。x/w 是段落系横向位置与宽度。
type flowItem struct {
	glyphs []text.Glyph
	col    color.NRGBA   // 字形颜色（代码高亮逐段不同；公式图自己带色）
	runes  []image.Point // 逐 rune 的横向范围（x0,x1），与 txt 的 rune 顺序一一对应
	img    paint.ImageOp
	sz     image.Point
	src    string
	x, w   int
	asc    int
	desc   int
}

// paraFlow 一次段落排版的过程状态。几何在排的同时落盘，所以只需要一遍。
type paraFlow struct {
	gtx   layout.Context
	sh    *text.Shaper
	base  text.Parameters
	col   color.NRGBA
	em    float64
	maxW  int
	pitch int

	x, nline, firstAsc int
	items              []flowItem
	lines              []widget.Region
	boxes              []image.Rectangle
	txt                strings.Builder
	atoms              map[int]string
	nrune              int
	width, bottom      int
}

// newParaFlow 起一段排版（样式里的字号同时决定行距，见文件头的三条口径）。
func newParaFlow(gtx layout.Context, th *material.Theme, st paraStyle) *paraFlow {
	px := gtx.Sp(st.size)
	f := &paraFlow{
		gtx: gtx,
		sh:  th.Shaper,
		base: text.Parameters{
			Font:      font.Font{Typeface: faceOf(th, st), Weight: st.weight},
			PxPerEm:   fixed.I(px),
			Alignment: text.Start,
			Locale:    gtx.Locale,
			MaxLines:  1,
		},
		col:   st.col,
		em:    float64(px),
		maxW:  gtx.Constraints.Max.X,
		pitch: px,
		atoms: map[int]string{},
	}
	f.probePitch()
	return f
}

// faceOf 样式里的字面（空 = 主题正文）。
func faceOf(th *material.Theme, st paraStyle) font.Typeface {
	if st.face != "" {
		return st.face
	}
	return th.Face
}

// probePitch 量行距：shaper 的行距 = 整段最大字面高 × 1.2，两项都不在 glyph 上直接暴露，
// 所以排两行 `x` 读基线差。一次整形、shaper 自带缓存，代价可以忽略；比按 em 估准得多
// （实测 14sp 下是 17px，不是 1.2×14=16.8 取整那么简单，CJK 面还会再高一点）。
func (f *paraFlow) probePitch() {
	p := f.base
	p.MaxLines = 0
	f.sh.LayoutString(p, "x"+string(rune(10))+"x")
	first, second := int32(-1), int32(-1)
	for g, ok := f.sh.NextGlyph(); ok; g, ok = f.sh.NextGlyph() {
		if g.Flags&text.FlagParagraphBreak != 0 {
			continue
		}
		if first < 0 {
			first = g.Y
			continue
		}
		second = g.Y
		break
	}
	if first > 0 && second > first {
		f.pitch = int(second - first)
	}
}

// run 排完整段并返回尺寸。runs 为空时按整块一条文本处理（与 TEXT-1 之前一致）。
func (f *paraFlow) run(runs []mdRun, text string) layout.Dimensions {
	if len(runs) == 0 {
		runs = []mdRun{{text: text}}
	}
	for _, r := range runs {
		if r.math {
			f.math(r.text)
			continue
		}
		f.textRun(r.text)
	}
	f.flush()
	return layout.Dimensions{Size: image.Pt(f.width, f.bottom)}
}

// textRun 一段普通文本：`\n` 是强制换行（列表/引用的软换行在解析期已转成它）。
func (f *paraFlow) textRun(s string) {
	for i, seg := range strings.Split(s, "\n") {
		if i > 0 {
			f.flush()
			// 换行符占一个 rune（复制要还原），盒子贴在上行末尾，1px 宽——caret 落在
			// 行尾时仍然指向换行前的位置。
			f.txt.WriteByte('\n')
			f.nrune++
			if n := len(f.lines); n > 0 {
				ln := f.lines[n-1].Bounds
				f.boxes = append(f.boxes, image.Rect(ln.Max.X-1, ln.Min.Y, ln.Max.X, ln.Max.Y))
			}
		}
		f.segment(seg)
	}
}

// segment 一段不含换行的文本：按剩余宽逐行填。shaper 负责断行（UAX #14），这里只做
// 「这一行还能放多少」与「放不下就换行重试」。
func (f *paraFlow) segment(s string) {
	rs := []rune(s)
	for len(rs) > 0 {
		remain := f.maxW - f.x
		if remain <= 0 {
			if len(f.items) > 0 {
				f.flush()
				continue
			}
			remain = max(f.maxW, 1) // 空行且宽为 0：给一个像素，别死循环
		}
		p := f.base
		p.MaxWidth = remain
		glyphs, consumed := f.shapeLine(p, string(rs), true)
		if consumed == 0 && len(f.items) > 0 {
			f.flush()
			continue
		}
		if consumed == 0 {
			// 行上什么都没有还排不下：多半是「整词都超过行宽」，关掉截断让它溢出这一行
			// （与 Label 同一行为），否则会卡在这一处反复重排。
			glyphs, consumed = f.shapeLine(p, string(rs), false)
		}
		if consumed == 0 {
			consumed = 1 // 一个 rune 都没有：强行吞一个，宁可溢出也不卡帧
		}
		if consumed > len(rs) {
			consumed = len(rs)
		}
		f.addText(glyphs, string(rs[:consumed]), rs[:consumed], f.col)
		rs = rs[consumed:]
		if len(rs) > 0 {
			f.flush() // shaper 已在这一行断过（或被我们吃掉一个 rune）：收行
		}
	}
}

// shapeLine 按给定宽度整一次形，取回一行（到 FlagLineBreak 为止）与它消费的 rune 数。
// truncate = 只要一行：用零宽截断符收尾，被截掉的 rune 由一个 FlagTruncator 字形报数，
// 这里跳过它——它既不该画，也不算「已排」。
func (f *paraFlow) shapeLine(p text.Parameters, s string, truncate bool) ([]text.Glyph, int) {
	p.MaxLines = 0
	if truncate {
		p.MaxLines = 1
	}
	p.Truncator = "\u200b"
	f.sh.LayoutString(p, s)
	var glyphs []text.Glyph
	consumed := 0
	for g, ok := f.sh.NextGlyph(); ok; g, ok = f.sh.NextGlyph() {
		if g.Flags&text.FlagTruncator != 0 {
			continue
		}
		if g.Flags&text.FlagClusterBreak != 0 {
			consumed += int(g.Runes)
		}
		glyphs = append(glyphs, g)
		if truncate && g.Flags&text.FlagLineBreak != 0 {
			break
		}
		if !truncate && g.Flags&text.FlagLineBreak != 0 {
			break
		}
	}
	return glyphs, consumed
}

// addText 把一行里的一段字形记成一项：宽度来自末字形右缘，逐 rune 盒来自字形簇。
// col 是这一段的颜色（代码高亮逐记号不同；普通段落整段同色）。
func (f *paraFlow) addText(glyphs []text.Glyph, s string, rs []rune, col color.NRGBA) {
	item := flowItem{x: f.x, col: col}
	if len(glyphs) > 0 {
		base := glyphs[0].X
		start := 0.0
		for _, g := range glyphs {
			if g.Flags&text.FlagClusterBreak == 0 {
				continue
			}
			end := float64(g.X-base)/64 + float64(g.Advance)/64
			n := int(g.Runes)
			if n <= 0 {
				n = 1
			}
			for i := 0; i < n; i++ {
				item.runes = append(item.runes, image.Pt(f.x+int(math.Round(start)), f.x+int(math.Round(end))))
			}
			start = end
			if a := int(g.Ascent.Ceil()); a > item.asc {
				item.asc = a
			}
			if d := int(g.Descent.Ceil()); d > item.desc {
				item.desc = d
			}
		}
		item.w = int(math.Round(start))
		item.glyphs = glyphs
	}
	// 盒子数必须与 rune 数严格对齐（caret 按下标取盒）：字形簇少给了就补在末尾，
	// 多给了就截断——两种情况都只该出现在异常的字体/输入上。
	for len(item.runes) < len(rs) {
		item.runes = append(item.runes, image.Pt(f.x+item.w-1, f.x+item.w))
	}
	if len(item.runes) > len(rs) {
		item.runes = item.runes[:len(rs)]
	}
	if item.asc == 0 {
		item.asc, item.desc = int(f.em*0.8), int(f.em*0.2)
	}
	f.items = append(f.items, item)
	f.txt.WriteString(s)
	f.nrune += len(rs)
	f.x += item.w
}

// math 排一枚行内公式原子：宽度直接占位（不经 shaper），基线按它自己的上下沿对齐。
// 排不出来就退回字面 `$…$`，不打断句子（行内换代码卡片会把段落切成三截）。
func (f *paraFlow) math(src string) {
	op, sz, asc, desc, ok := mathImageInline(src, f.em, float64(f.maxW), f.col)
	if !ok {
		f.textRun("$" + src + "$")
		return
	}
	if len(f.items) > 0 && f.x+sz.X > f.maxW {
		f.flush() // 整体落下一行，不拆公式
	}
	f.items = append(f.items, flowItem{img: op, sz: sz, src: src, x: f.x, w: sz.X, asc: asc, desc: desc})
	f.atoms[f.nrune] = src
	f.txt.WriteRune(mathAtomRune)
	f.nrune++
	f.x += sz.X
}

// flush 收一行：定基线（首行用本行 ascent，其后加行距）、画字形与图、落几何。
func (f *paraFlow) flush() {
	if len(f.items) == 0 {
		return
	}
	asc, desc := 0, 0
	for _, it := range f.items {
		asc = max(asc, it.asc)
		desc = max(desc, it.desc)
	}
	if f.nline == 0 {
		f.firstAsc = asc
	}
	baseline := f.firstAsc + f.nline*f.pitch
	top, bottom := baseline-asc, baseline+desc
	lineW := 0
	for _, it := range f.items {
		lineW = max(lineW, it.x+it.w)
		if it.img != (paint.ImageOp{}) {
			st := op.Offset(image.Pt(it.x, baseline-it.asc)).Push(f.gtx.Ops)
			it.img.Add(f.gtx.Ops)
			paint.PaintOp{}.Add(f.gtx.Ops)
			st.Pop()
			f.boxes = append(f.boxes, image.Rect(it.x, top, it.x+it.sz.X, bottom))
			continue
		}
		// 字形路径的坐标原点 = 本段首字形的基线上（Shape 减掉了首字形 X），所以平移
		// 到 (项起点, 本行基线) 即可；字形自己的 Y（=单行 ascent）由 Shape 忽略。
		st := op.Affine(f32.Affine2D{}.Offset(f32.Pt(float32(it.x), float32(baseline)))).Push(f.gtx.Ops)
		path := f.sh.Shape(it.glyphs)
		outline := clip.Outline{Path: path}.Op().Push(f.gtx.Ops)
		paint.ColorOp{Color: it.col}.Add(f.gtx.Ops)
		paint.PaintOp{}.Add(f.gtx.Ops)
		outline.Pop()
		if call := f.sh.Bitmaps(it.glyphs); call != (op.CallOp{}) {
			call.Add(f.gtx.Ops)
		}
		st.Pop()
		for _, r := range it.runes {
			f.boxes = append(f.boxes, image.Rect(r.X, top, r.Y, bottom))
		}
	}
	f.lines = append(f.lines, widget.Region{Bounds: image.Rect(0, top, lineW, bottom)})
	f.width = max(f.width, lineW)
	f.bottom = bottom
	f.nline++
	f.x = 0
	f.items = f.items[:0]
}

// mdParaLayout 一个段落块的排版入口：量期自排 → 记几何 → 画高亮（垫在字下）→ 重放，
// 与 mdCode 同序。半隐正文期不建键（与文本键的 sel() 返回 nil 同规则）。
func mdParaLayout(gtx layout.Context, th *material.Theme, b mdBlock, st paraStyle, rs *rowSel, k int, off image.Point) layout.Dimensions {
	var f *paraFlow
	draw := func(gtx layout.Context) layout.Dimensions {
		f = newParaFlow(gtx, th, st)
		return f.run(b.runs, b.text)
	}
	if rs == nil || rs.u.revealQuiet {
		return draw(gtx)
	}
	m := op.Record(gtx.Ops)
	d := draw(gtx)
	shot := m.Stop()
	rs.noteOwn(k, off, f.lines, f.boxes, f.txt.String(), f.atoms)
	rs.paint(gtx, k, image.Point{})
	shot.Add(gtx.Ops)
	return d
}

// —— 代码块（D366）：按行排、不折行，超宽的部分交给卡内横向滚动 ——

// codeLines 代码块排版入口：每行一段记号序列，行与行之间在 txt 里记一个 '\n'。
// 与段落共用同一套组装器——字形、颜色、复制文本都从这条路径出。
func (f *paraFlow) codeLines(lines [][]codeSpan) layout.Dimensions {
	for i, ln := range lines {
		if len(ln) == 0 {
			f.blankRow()
		} else {
			for _, sp := range ln {
				p := f.base
				p.MaxWidth = 1 << 20 // 不折行：宽窄由调用方按可视宽裁，超出靠横向滚动
				glyphs, _ := f.shapeLine(p, sp.text, false)
				f.addText(glyphs, sp.text, []rune(sp.text), codeTokColor(sp.tok, f.col))
			}
			f.flush()
		}
		if i < len(lines)-1 {
			// 换行符在文本里占一个 rune（复制要还原），盒子贴在行尾，1px 宽。
			f.txt.WriteByte('\n')
			f.nrune++
			if n := len(f.lines); n > 0 {
				b := f.lines[n-1].Bounds
				f.boxes = append(f.boxes, image.Rect(b.Max.X-1, b.Min.Y, b.Max.X, b.Max.Y))
			}
		}
	}
	return layout.Dimensions{Size: image.Pt(f.width, f.bottom)}
}

// blankRow 空行：没有字形也要占一行高（那个 '\n' 由 codeLines 记账）。
func (f *paraFlow) blankRow() {
	asc, desc := int(f.em*0.8), int(f.em*0.2)
	if f.nline == 0 {
		f.firstAsc = asc
	}
	baseline := f.firstAsc + f.nline*f.pitch
	top, bottom := baseline-asc, baseline+desc
	f.lines = append(f.lines, widget.Region{Bounds: image.Rect(0, top, 0, bottom)})
	f.bottom = bottom
	f.nline++
}
