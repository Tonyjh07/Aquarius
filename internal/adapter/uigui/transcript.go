package uigui

import (
	"hash"
	"hash/fnv"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// transcript 转写区：两遍布局（量高 → 滚动定界 → 绘制），**底部锚定**——新消息贴着
// 输入栏出现（§15.1"提交后在胶囊上方出现"），旧消息上滚进顶部淡出带渐隐（§15.3）；
// 尾随贴底，用户上滚即停跟随。手工纵排（需要每行绝对矩形登记形状，D44）。
func (u *UI) transcript(gtx layout.Context, w, h int) {
	items := u.frameItems()
	if len(items) == 0 {
		// 空态不渲染任何元素（悬浮球只剩输入栏，区域全透；转写浮层"提交后出现"，§15.1）。
		u.contentH = 0
		u.scrollPx = 0
		u.scrollTarget = 0
		u.snapScroll()      // D333：空态没有内容可追，时间线归零
		u.pillTarget(false) // D334：没有溢出就不该有回底按钮
		u.transH = 0
		u.keyRects = u.keyRects[:0]       // 键清零 → 指针值（0）与任何选区指纹都不同，选区下帧自愈
		u.bubbleRects = u.bubbleRects[:0] // D92：气泡矩形随帧复位
		u.keyFp = 0
		return
	}
	u.transH = h // D102：贴边自动滚动判缘（消费者阶段读上一帧值）
	viewport := image.Rectangle{Max: image.Pt(w, h)}
	st := clip.Rect{Max: image.Pt(w, h)}.Push(gtx.Ops)
	defer st.Pop()
	u.transcriptScroll.Add(gtx.Ops) // 视口滚动手势
	// D91 ① 跨块拖选观察者热区：转写视口整片（clip 无平移 = 窗口系坐标，与行 keyRects
	// 同一坐标系；注册于同组内与滚动手势同一命中链——根级注册会被行组命中跳过）。
	event.Op(gtx.Ops, &u.sel)
	// D92 气泡右键手势：同组命中链（同 D91 ①——根级注册不可达）；坐标 = 窗口系。
	u.bubbleRight.add(gtx.Ops)

	gap := gtx.Dp(rowGapDp)
	// ① 量高（文本只排一次，录宏供绘制复用）；行选几何按（行,块）双键挂接（D63/D66/
	// D91 ②）：线性序号 base 随条目 selCount 累计，rowSel 消费于 measureRow 内
	//（note 记行盒、layout 画高亮）。跨度缓冲由 updateSel 在消费者阶段从上帧
	// keyRects 预算——此处量期只读。
	rows := make([]measuredRow, len(items))
	total, totalKeys := 0, 0
	for i := range items {
		items[i].keyBase = totalKeys // D92：整条复制按键区间取渲染文本
		rs := &rowSel{u: u, base: totalKeys, n: u.itemSelCount(items[i])}
		rows[i] = u.measureMemo(gtx, items[i], w, rs)
		total += rowShownH(items[i], rows[i].height())
		totalKeys += rs.n
	}
	total += gap * (len(rows) - 1)

	// D74 顶部 headroom：滚动内容头部垫一个**淡出带高**的空白（计入 total → 参与
	// overflow/钳制与 base）。滚到最上（scrollPx=0）时首行落在 y ≥ pad、完整在带下
	// 可读——否则首行困在带内而 scrollPx 不可为负，永远半透明（= 淡出遮挡内容）。
	// 空白随内容滚（非视口固定留白，否则渐隐作用于空白而失效）；短内容时 pad 一并
	// 制造 overflow，拥挤内容同样能往上滚出让出带外。
	pad, lowPad := u.bandHeightsClamped(gtx, h) // D90：与 layout 带写入同源（极矮窗夹取一致）
	total += pad

	// D79 尾部留白：滚动内容尾部垫一个**底部矮带高**的空白（等高、单源、随内容滚，
	// D74 同款）——贴底/尾随时末行底 = h − lowPad，正好停在底带**之外**（带里只剩
	// 空白，渐隐作用于内容而非留白）；上滚离底（scrollPx=0）时内容延伸进带内 → 底缘
	// 渐隐而非硬切。计入 total → 同样参与 overflow/钳制与 base。
	total += lowPad

	// ② 滚动定界：手势 + 当帧真实内容高（无一帧滞后），尾随贴底。
	u.updateScroll(gtx, h, total)

	// ③ 绘制：底部锚定基线——内容矮时贴底（信息悬在输入栏上方），超出视口后
	// 顶出上沿、上滚进淡出带（base 归零后退化为标准滚动）。起点 +pad 抵消头部
	// 空白，底钉只整体上移一个尾部留白（base + pad + 行高总和 + lowPad == h →
	// 尾随时末行底 = h − lowPad，恰在底带之上，D79）。
	base := h - total
	if base < 0 {
		base = 0
	}
	// 键几何写入磁盘（D91 ②）：本帧量期记录 → 行原点定后译窗口系；复位[:0]保容量
	//（行盒缓冲逐帧复用），指纹流式喂哈希（行序 = 键序）。消费者阶段（下一帧
	// updateSel）读到的即上一帧整帧几何——一帧陈旧是既定规则。
	u.keyRects = u.keyRects[:0]
	u.bubbleRects = u.bubbleRects[:0] // D92：气泡矩形随帧复位（paint 期重登记）
	u.steerHot = u.steerHot[:0]       // D272：引导气泡的控件热区同一套规则随帧复位
	u.pruneSteerCtl(u.pendingSteers())
	fph := fnv.New64a()
	y := base - u.scrollPx + pad
	// 视口缓冲 1/3 屏：滚动一帧的位移通常只有几十像素，铺太宽等于白排。
	buf := h / 3
	for i := range rows {
		it := items[i]
		rh := rowShownH(it, rows[i].height())
		u.noteBlockOff(it, y-base+u.scrollPx) // TASKUI：记下工具块的定位偏移
		if !rowOnScreen(y, rh, h, buf) {
			// 视口外：只登记键几何与右键热区（选区、命中、指纹都要看到它），不进 ops。
			u.placeRow(gtx, it, rows[i], w, y, fph)
		} else {
			if rows[i].memo {
				// 记忆里没有宏（宏带录制时的选态，不能跨帧重放）：绘制前现录一次。
				rows[i] = u.measureRow(gtx, it, w, rows[i].sel)
			}
			u.paintRow(gtx, rows[i], it, w, y, viewport, fph)
		}
		y += rh + gap
	}
	u.keyRects = u.keyRects[:totalKeys] // 结构缩小时清尾（writeKeyRects 按 base 定位不越界）
	u.keyFp = fph.Sum64()
	u.contentH = total
	// D334 回底按钮：覆盖层，画在最后（压在所有行之上），不参与量高。
	u.scrollPill(gtx, w, h, viewport)
}

// selFor 行选状态 get-or-create（D63）：按行序缓存——跨帧持久（选中态/焦点不丢），
// 行文本变化由 LabelStyle.Layout 的 SetText 幂等更新并自动清选区（流式行、会话切换
// 同路径）。仅事件循环 goroutine 调用。
func (u *UI) selFor(i int) *widget.Selectable {
	for len(u.selRows) <= i {
		u.selRows = append(u.selRows, new(widget.Selectable))
	}
	return u.selRows[i]
}

// measuredRow 量高后的转写行（文本录宏 + 样式令牌；sel = 行选几何挂接件，
// D91 ②——paint 期译 keyRects）。memo = 尺寸与样式来自排版记忆、宏还没录：绘制前要
// 补一次真排版（见 rowmemo.go）。
type measuredRow struct {
	txt                op.CallOp
	dims               image.Point
	bg                 color.NRGBA
	radius, padX, padY int
	right              bool
	center             bool // 水平居中（D266：命令条——盒比容器窄时两侧均分）
	sel                *rowSel
	memo               bool
}

// height 行总高（含上下内边距，px）。
func (m measuredRow) height() int { return m.dims.Y + 2*m.padY }

// measureRow 量高 + 取样式（文本录入宏，不在本步落 ops；rs = 行选几何挂接件，
// D63/D66 双键：k 为复合行内块序，nil = 测试直通）。
func (u *UI) measureRow(gtx layout.Context, it blockView, w int, rs *rowSel) measuredRow {
	label, bg, radius, rightAlign, bubble := u.rowStyle(gtx, it, rs)
	padX, padY := gtx.Dp(cardPadXDp), gtx.Dp(cardPadYDp)
	if bubble {
		padX, padY = gtx.Dp(bubblePadXDp), gtx.Dp(bubblePadYDp)
	}
	// 折叠态命令条（D266）：贴合文案的窄条，左右内衬更松一档；展开态铺满容器，
	// 内衬回到常规——「收起来是一枚薄条，摊开是一块面板」。
	center := it.kind == blockCommand
	if center && !u.cmdIsOpen(it.bi) {
		padX = gtx.Dp(cmdPadXDp)
	}
	maxW := w - 2*gtx.Dp(sideMarginDp)
	if maxW < gtx.Dp(bubbleMinWDp) {
		maxW = gtx.Dp(bubbleMinWDp)
	}
	cs := gtx
	cs.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(maxW-2*padX, 1<<30)}
	m := op.Record(gtx.Ops)
	dims := label(cs)
	return measuredRow{
		txt: m.Stop(), dims: dims.Size, bg: bg, radius: radius,
		padX: padX, padY: padY, right: rightAlign, center: center, sel: rs,
	}
}

// rowOnScreen 该行是否要真绘制：视口上下各留 buf 缓冲（见 transcript 调用点）。
func rowOnScreen(y, hgt, viewH, buf int) bool {
	if hgt <= 0 {
		return false
	}
	return y+hgt >= -buf && y <= viewH+buf
}

// rowBox 一行的窗口系底板矩形（动画中按揭示因子截短）、键几何写入与右键热区登记。
// 返回矩形与揭示因子；行被揭示截到零高时矩形为空。绘制与「只登记」两条路共用。
func (u *UI) rowBox(gtx layout.Context, it blockView, mr measuredRow, w, y int, fph hash.Hash64, geom bool) (image.Rectangle, float32) {
	x := gtx.Dp(sideMarginDp)
	switch {
	case mr.right:
		x = w - gtx.Dp(sideMarginDp) - mr.dims.X - 2*mr.padX
	case mr.center: // D266：盒宽随文案，两侧均分（极窄窗夹到 0，不让条跑出视口）
		x = (w - mr.dims.X - 2*mr.padX) / 2
		if x < 0 {
			x = 0
		}
	}
	bgRect := image.Rectangle{
		Min: image.Pt(x, y),
		Max: image.Pt(x+mr.dims.X+2*mr.padX, y+mr.height()),
	}
	// D332：行揭示（Turn 组开合）——行高按因子截短，底板跟着收；文字被底板圆角裁掉，
	// 与「卡片长出来」同一件事。行选键在半隐期不落（选区不落在看不见的字上）。
	rowFade := float32(1)
	if it.anim {
		h := rowShownH(it, mr.height())
		if h <= 0 {
			return image.Rectangle{}, 0
		}
		bgRect.Max.Y = y + h
		rowFade = revealAlpha(it.reveal)
	}
	if mr.sel != nil && rowFade >= 1 {
		u.writeKeyRects(mr.sel, image.Pt(bgRect.Min.X+mr.padX, bgRect.Min.Y+mr.padY), fph, geom)
	}
	if it.menuable() {
		u.bubbleRects = append(u.bubbleRects, bubbleHit{
			rect: bgRect, bi: it.bi, id: it.id, kind: it.kind,
			keyBase: it.keyBase, keyN: u.itemSelCount(it),
		})
	}
	return bgRect, rowFade
}

// placeRow 视口外的行：只登记几何（键区 + 右键热区），不产生绘制指令。
// 选区跨度、右键命中与结构指纹都靠它，所以不能整条跳过。
func (u *UI) placeRow(gtx layout.Context, it blockView, mr measuredRow, w, y int, fph hash.Hash64) {
	u.rowBox(gtx, it, mr, w, y, fph, false)
}

// paintRow 绘制底板 + 文本并登记形状；y 为视口内绝对坐标（可为负）。
// 顺带把本行量期记录译成窗口系键几何（D91 ②）并喂结构指纹；menuable 条目登记
// 气泡底板矩形（D92 右键命中）。返回行总高（px）。
func (u *UI) paintRow(gtx layout.Context, mr measuredRow, it blockView, w, y int, viewport image.Rectangle, fph hash.Hash64) int {
	bgRect, rowFade := u.rowBox(gtx, it, mr, w, y, fph, true)
	if bgRect.Empty() {
		return 0
	}
	// 待响应引导（D272）整块淡一档：气泡本体与旁边两枚控件一起算，该气泡还不是会话节点，
	// 同在转写区的两种「我说的话」得靠观感分开。控件在同一层里画——淡得一样多，才不会
	// 让人以为气泡是实心、按钮是贴上去的另一件东西。
	var fade paint.OpacityStack
	if it.pendID != "" {
		fade = paint.PushOpacity(gtx.Ops, steerBubbleAlpha)
	}
	var rowOp paint.OpacityStack
	rowOn := it.anim && rowFade < 1
	if rowOn {
		rowOp = paint.PushOpacity(gtx.Ops, rowFade)
	}
	st := clip.UniformRRect(bgRect, mr.radius).Push(gtx.Ops)
	paint.Fill(gtx.Ops, mr.bg)
	inner := op.Offset(image.Pt(bgRect.Min.X+mr.padX, bgRect.Min.Y+mr.padY)).Push(gtx.Ops)
	mr.txt.Add(gtx.Ops)
	inner.Pop()
	st.Pop()
	if rowOn {
		rowOp.Pop()
	}
	u.record(bgRect, mr.radius, mr.bg, viewport)
	if it.pendID != "" {
		u.steerActions(gtx, it.pendID, bgRect, viewport) // D272：引导气泡旁的两枚控件
		fade.Pop()
	}
	return bgRect.Dy()
}

// rowStyle 每种块的渲染样式：文本控件、底板色、圆角、是否右对齐、是否气泡。
// rs 行选几何挂接件（D63；D66 双键 k = 复合行内块序，D91 ② 记行盒/画高亮）——
// 除思考头部（元信息）外全部可选；nil 挂接件 = 测试直通。
func (u *UI) rowStyle(gtx layout.Context, it blockView, rs *rowSel) (layout.Widget, color.NRGBA, int, bool, bool) {
	radiusDp, cardR := gtx.Dp(radiusDp), gtx.Dp(cardRadiusDp)
	switch it.kind {
	case blockUser: // 用户气泡：品牌色底白字、右对齐（§15.3 双色气泡）
		// D207：正文 + 图片纵向组合（图片居正文下方；纯图消息只有图片格）。
		hasText := strings.TrimSpace(it.text) != ""
		imgs := it.imgs
		return func(gtx layout.Context) layout.Dimensions {
			vs := beginVStack(gtx)
			if hasText {
				vs.add(func(gtx layout.Context) layout.Dimensions {
					return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
						s := material.Body2(u.th, it.text)
						s.Color = tok().whiteText
						s.State = rs.sel(0)
						return s.Layout(gtx)
					}, 0, image.Point{}, image.Point{})
				})
			}
			if len(imgs) > 0 {
				if hasText {
					vs.gap(mdBlockGapDp)
				}
				vs.add(u.imgFlow(it.bi, imgs, imgCellDp))
			}
			return vs.dims()
		}, tok().brandColor, radiusDp, true, true
	case blockAssistant: // 助手气泡：浅白底、左对齐；markdown 复合行 = 垂直多块共底板（D66）
		blocks := it.md
		if len(blocks) == 0 && strings.TrimSpace(it.text) != "" {
			blocks = []mdBlock{{kind: mdPara, text: it.text}} // live 草稿/兜底：纯文本单块
		}
		// D91 ② 手排纵列：量期即知块偏移（Flex 的 Offset 回放期才施加，量期不可知
		// ——行盒/高亮定位须块内偏移）；尺寸规则与 Flex Rigid 逐像素一致。
		// D207：段内图片排在正文块之后（同一个气泡里，不另起一条）。
		imgs := it.imgs
		return func(gtx layout.Context) layout.Dimensions {
			vs := beginVStack(gtx)
			k := 0                          // 行选键游标：表格块占 行×列 枚键（D325），随 mdKeys 累计
			ords := diagramOrdinals(blocks) // 每块在本条消息里的图序号（1 起），重画钮定位用
			for i, b := range blocks {
				if i > 0 {
					vs.gap(mdBlockGapDp)
				}
				off := image.Pt(0, vs.y) // add 的 offY 即当前 y（先 gap 后取）
				var cc *codeCard
				if b.kind == mdCode {
					cc = u.codeCards.card(codeKey{bi: it.bi, i: i})
				}
				// 图块角上的重画钮（MERMAID-2 手动入口）：只对有节点 ID 的定稿消息给，
				// 流式草稿点了也不知道重画哪一条。序号取自 diagramOrdinals，与 app 侧
				// mermaidFences 同口径——不支持的图类型（落成源码卡）也占一个号，只是
				// 没有按钮；若这里只数 mdDiagram，混排时点击会重画到别块。
				var dc *diagCard
				if b.kind == mdDiagram && it.id != "" {
					n := ords[i]
					dc = &diagCard{btn: u.diagBtns.btn(codeKey{bi: it.bi, i: i}), onFix: func() {
						postCommand(u, uiCmdRedraw, string(it.id), strconv.Itoa(n))
					}}
				}
				vs.add(u.mdBlockWidget(b, rs, k, off, cc, dc))
				k += mdKeys(b)
			}
			if len(imgs) > 0 {
				if len(blocks) > 0 {
					vs.gap(mdBlockGapDp)
				}
				vs.add(u.imgFlow(it.bi, imgs, imgCellDp))
			}
			return vs.dims()
		}, tok().pillBg, radiusDp, false, true
	case blockThinking: // 思考行（D182）：折叠行（元信息，可点开）+ 正文（仅展开时铺）
		open := it.live || u.thinkIsOpen(it.bi)
		header := thinkHeaderText(it, open)
		// D332：定稿思考的正文按揭示因子铺（流式块不参与——每帧都在变）。
		v := 1.0
		if !it.live {
			v = u.revealFor(blockKey{blockThinking, it.bi}, open)
		}
		// 折叠行 = 一个点击件（与工具 chip 头部同法：热区 = 那行字的盒子）；展开态
		// 只让头部可点，正文要能拖选（点击件会抢走按下事件）。
		head := func(gtx layout.Context) layout.Dimensions {
			s := material.Caption(u.th, header)
			s.Color = tok().textDim
			return s.Layout(gtx)
		}
		if !it.live {
			cl := u.thinkClick(it.bi)
			plain := head
			head = func(gtx layout.Context) layout.Dimensions {
				return cl.Layout(gtx, plain)
			}
		}
		return func(gtx layout.Context) layout.Dimensions {
			vs := beginVStack(gtx)
			vs.add(head)
			u.revealBody(vs, v, 0, func(base image.Point) layout.Widget {
				return func(gtx layout.Context) layout.Dimensions {
					return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
						s := material.Body2(u.th, it.text)
						s.Color = tok().textDim
						s.State = rs.sel(0)
						return s.Layout(gtx)
					}, 0, base, image.Point{})
				}
			})
			return vs.dims()
		}, tok().cardThinking, cardR, false, false
	case blockInject: // 注入块：默认折成一行「类别 · 来源」，点开才铺触发状态与正文
		el := u.injectClick(it.bi)
		open := u.injectIsOpen(it.bi)
		v := u.revealFor(blockKey{blockInject, it.bi}, open)
		head := injectHeadline(it.source, open)
		return func(gtx layout.Context) layout.Dimensions {
			vs := beginVStack(gtx)
			vs.add(func(gtx layout.Context) layout.Dimensions {
				return el.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					s := material.Caption(u.th, head)
					s.Color = tok().textInject
					return s.Layout(gtx)
				})
			})
			u.revealBody(vs, v, mdBlockGapDp, func(base image.Point) layout.Widget {
				return func(gtx layout.Context) layout.Dimensions {
					body := beginVStack(gtx)
					state := injectBlockState(it)
					body.add(func(gtx layout.Context) layout.Dimensions {
						s := material.Caption(u.th, state)
						s.Color = injectStateColor()
						return s.Layout(gtx)
					})
					body.gap(mdBlockGapDp)
					off := base.Add(image.Pt(0, body.y))
					body.add(func(gtx layout.Context) layout.Dimensions {
						return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
							s := material.Body2(u.th, it.text)
							s.Color = tok().textInject
							s.State = rs.sel(0)
							return s.Layout(gtx)
						}, 0, off, image.Point{})
					})
					return body.dims()
				}
			})
			return vs.dims()
		}, tok().cardInject, cardR, false, false
	case blockTurn: // Turn 过程摘要行（D326）：左对齐窄条、工具 chip 同款底色，整条是
		// 点击件；键位由子块占用——折叠态子键不铺开但占位（selCount 恒 = 子块和，D265
		// 同规则）。摘要行常驻：展开态子块在本行之下铺回，再点收起。点击件槽取组自身的
		// slot（组尾 assistant 块序）——不用条目上的 bi，两态（折在正文前 / 铺在组首块
		// 前）就都点得回同一条。
		return func(gtx layout.Context) layout.Dimensions {
			tv := it.turn
			if tv == nil { // 防御：无数据的摘要行不渲染也不登记形状
				return layout.Dimensions{}
			}
			cl := u.turnClick(tv.slot)
			return cl.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				s := material.Caption(u.th, turnHeaderText(tv, u.turnIsOpen(tv)))
				s.Color = tok().textMuted
				return s.Layout(gtx)
			})
		}, tok().cardTool, cardR, false, false
	case blockCommand: // 命令折叠条：形状交给 commandRowStyle，与工具 chip、分叉条同法
		return u.commandRowStyle(gtx, it, rs, cardR)
	case blockConfirm: // 权限确认折叠条：同法，收起只报数与成败
		return u.confirmRowStyle(it, rs, cardR)
	case blockTool:
		if it.chip == nil { // 兜底：无 chip 的工具行（防御，正常路径都有 chip）
			return func(gtx layout.Context) layout.Dimensions {
				return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Caption(u.th, it.text)
					l.Color = tok().textMuted
					l.State = rs.sel(0)
					return l.Layout(gtx)
				}, 0, image.Point{}, image.Point{})
			}, tok().cardTool, cardR, false, false
		}
		return u.toolChipRow(it, rs, cardR)
	case blockBranch: // 分叉条（D81）：气泡下方 `◀ i/n ▶`，与气泡同向对齐
		if it.branch == nil { // 防御：无数据的空行不渲染也不登记形状
			return func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{}
			}, tok().cardTool, 0, false, false
		}
		return u.branchRow(it.branch, cardR)
	case blockNotice:
		return func(gtx layout.Context) layout.Dimensions {
			return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Caption(u.th, it.text)
				l.Color = tok().textNotice
				l.State = rs.sel(0)
				return l.Layout(gtx)
			}, 0, image.Point{}, image.Point{})
		}, tok().cardNotice, cardR, false, false
	case blockError:
		return func(gtx layout.Context) layout.Dimensions {
			return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(u.th, it.text)
				l.Color = tok().textError
				l.State = rs.sel(0)
				return l.Layout(gtx)
			}, 0, image.Point{}, image.Point{})
		}, tok().cardError, cardR, false, false
	case blockSystem:
		return func(gtx layout.Context) layout.Dimensions {
			return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(u.th, it.text)
				l.Color = tok().textSystem
				l.State = rs.sel(0)
				return l.Layout(gtx)
			}, 0, image.Point{}, image.Point{})
		}, tok().cardSystem, cardR, false, false
	default: // blockPlain（Say/命令输出/提示，D323）：运行痕迹退底板——命令条同款
		// 深色薄层 + 暗色文字，不再用助手气泡的白卡冒充发言。
		return func(gtx layout.Context) layout.Dimensions {
			return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
				s := material.Body2(u.th, it.text)
				s.Color = tok().textDim
				s.State = rs.sel(0)
				return s.Layout(gtx)
			}, 0, image.Point{}, image.Point{})
		}, tok().cardCmd, cardR, false, false
	}
}

// commandRowStyle 命令折叠条的形状（D265/D266）。从 rowStyle 最大的一个 case 抽出：
// 主题令牌每次调用现取，不提到包级或初始化期，否则切换浅深主题后拿到的还是旧调色板。
func (u *UI) commandRowStyle(gtx layout.Context, it blockView, rs *rowSel, cardR int) (layout.Widget, color.NRGBA, int, bool, bool) {
	open := u.cmdIsOpen(it.bi)
	plain := func(gtx layout.Context) layout.Dimensions {
		head := func(gtx layout.Context) layout.Dimensions {
			nCmd, nNote, nErr := cmdCounts(it.cmds)
			s := material.Caption(u.th, cmdHeaderText(nCmd, nNote, nErr, open))
			s.Color = cmdHeadColor()
			if nErr > 0 { // D323：条里出过错，收起态也要一眼看到
				s.Color = tok().textError
			}
			return s.Layout(gtx)
		}
		// 折叠：条宽贴合文案（居中由 paintRow 摆整条）；展开：铺满容器、标题居中。
		if !open {
			return head(gtx)
		}
		return centerStrip(gtx, head)
	}
	// 折叠行 = 一个点击件（整条都是热区，与工具 chip 头部同法）；展开后的正文
	// 不挂点击件——那里要能拖选（与思考块同规则）。
	cl := u.cmdClick(it.bi)
	head := func(gtx layout.Context) layout.Dimensions { return cl.Layout(gtx, plain) }
	v := u.revealFor(blockKey{blockCommand, it.bi}, open) // D332：开合按揭示因子铺
	return func(gtx layout.Context) layout.Dimensions {
		vs := beginVStack(gtx)
		vs.add(head)
		u.revealBody(vs, v, 0, func(base image.Point) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				body := beginVStack(gtx)
				for k, e := range it.cmds {
					if k > 0 {
						body.gap(mdBlockGapDp)
					}
					// 键序恒 2k/2k+1（命令行 / 输出）：与 selCount 一致，开合不漂移后续行序号（D67 同规则）。
					if e.cmd != "" {
						off := base.Add(image.Pt(0, body.y))
						body.add(func(gtx layout.Context) layout.Dimensions {
							return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
								s := material.Body2(u.th, e.cmd)
								s.Color = tok().textDim
								s.State = rs.sel(2 * k)
								return s.Layout(gtx)
							}, 2*k, off, image.Point{})
						})
					}
					if e.out != "" {
						off := base.Add(image.Pt(0, body.y))
						body.add(func(gtx layout.Context) layout.Dimensions {
							return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
								// 输出用正文色（不给 Color）：输出是给人读的内容，
								// 只有命令行那行退到暗色——层次靠「谁更淡」表达。
								s := material.Body2(u.th, e.out)
								s.State = rs.sel(2*k + 1)
								return s.Layout(gtx)
							}, 2*k+1, off, image.Point{})
						})
					}
					if e.note != "" { // 操作回执（D267）：小字、更淡——操作回执是附注，不是内容
						off := base.Add(image.Pt(0, body.y))
						body.add(func(gtx layout.Context) layout.Dimensions {
							return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
								s := material.Caption(u.th, e.note)
								s.Color = tok().textDim
								s.State = rs.sel(2*k + 1)
								return s.Layout(gtx)
							}, 2*k+1, off, image.Point{})
						})
					}
					if e.err != "" { // 错误（D323）：错误色全文——排障时才读，读时要醒目
						off := base.Add(image.Pt(0, body.y))
						body.add(func(gtx layout.Context) layout.Dimensions {
							return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
								s := material.Body2(u.th, e.err)
								s.Color = tok().textError
								s.State = rs.sel(2*k + 1)
								return s.Layout(gtx)
							}, 2*k+1, off, image.Point{})
						})
					}
				}
				return body.dims()
			}
		})
		return vs.dims()
	}, tok().cardCmd, cardR, false, false
}

// confirmRowStyle 权限确认折叠条的形状：与命令条同款（收起贴合文案、展开铺满），
// 只是条内的每一项是「问句 → 应答」。问句在入条时压平空白、保留全文，这里按宽度折行。
func (u *UI) confirmRowStyle(it blockView, rs *rowSel, cardR int) (layout.Widget, color.NRGBA, int, bool, bool) {
	open := u.confirmIsOpen(it.bi)
	cl := u.confirmClick(it.bi)
	head := func(gtx layout.Context) layout.Dimensions {
		plain := func(gtx layout.Context) layout.Dimensions {
			s := material.Caption(u.th, confirmHeaderText(it.confirms, open))
			s.Color = cmdHeadColor()
			if _, _, deny, _, pending, _ := confirmCounts(it.confirms); deny > 0 && pending == 0 {
				// 有条被拒、且没有还在等的：收起态也要一眼看到（同命令条的错误着色）。
				s.Color = tok().textError
			}
			return s.Layout(gtx)
		}
		if !open {
			return cl.Layout(gtx, plain)
		}
		return cl.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return centerStrip(gtx, plain)
		})
	}
	v := u.revealFor(blockKey{blockConfirm, it.bi}, open) // D332：在问的那条自动展开也走动画
	return func(gtx layout.Context) layout.Dimensions {
		vs := beginVStack(gtx)
		vs.add(head)
		u.revealBody(vs, v, 0, func(base image.Point) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				body := beginVStack(gtx)
				for k, e := range it.confirms {
					if k > 0 {
						body.gap(mdBlockGapDp)
					}
					line := e.q
					if e.a != "" {
						line += " → " + e.a
					}
					off := base.Add(image.Pt(0, body.y))
					body.add(func(gtx layout.Context) layout.Dimensions {
						return rs.layout(gtx, func(gtx layout.Context) layout.Dimensions {
							s := material.Body2(u.th, line)
							s.Color = tok().textDim
							s.State = rs.sel(k)
							return s.Layout(gtx)
						}, k, off, image.Point{})
					})
				}
				return body.dims()
			}
		})
		return vs.dims()
	}, tok().cardCmd, cardR, false, false
}

// mdBlockGapDp 气泡内 markdown 块间距（D66 复合行）。
const mdBlockGapDp unit.Dp = 4

// injectHeadline 注入卡片头部（D166）：来源（友好化表） + 写入时是否触发了响应。
// 转写头部与遮罩来源行共用 injectState 一词，措辞不漂移。
// injectState 触发状态词（D166）：记录的是**实际发生**（Message.Trigger），不是来源默认表。
// injectBlockState 注入块展开体的状态行：轮内注入分片写随本轮请求送出，
// 独立注入节点仍写是否触发起轮（D166）。
func injectBlockState(it blockView) string {
	if it.inline {
		return i18n.T("ui.inject.part_state")
	}
	return injectState(it.trigger)
}

func injectState(trigger bool) string {
	if trigger {
		return i18n.T("ui.state.fired")
	}
	return i18n.T("ui.state.idle")
}

// mdCodeInsetDp 代码小卡内边距（D66：卡嵌气泡内）。
const mdCodeInsetDp unit.Dp = 6

// mdBlockWidget 单个 markdown 块的行内部件（D66 复合行分派；rs/k = 该块行选挂接
// 件与块序，off = 块原点相对行内容原点（vstack 量期已知，供 note；高亮坐标走
// ops 局部变换——vstack 的 Offset 已在变换内，D91 ②③）。**主题显式传入**：次窗各有
// 独立主题实例（§15.7 并发模型），遮罩层渲染（D139）不能用主窗的 u.th。
func (u *UI) mdBlockWidget(b mdBlock, rs *rowSel, k int, off image.Point, cc *codeCard, dc *diagCard) layout.Widget {
	return mdBlockWidgetTh(u.th, b, rs, k, off, cc, dc)
}

// mdBlockWidgetTh 同 mdBlockWidget，主题由调用方给（主窗传 u.th；遮罩层传本窗 th）。
// cc = 代码卡顶栏的交互态（非代码块传 nil）。
func mdBlockWidgetTh(th *material.Theme, b mdBlock, rs *rowSel, k int, off image.Point, cc *codeCard, dc *diagCard) layout.Widget {
	switch b.kind {
	case mdHeading: // 大字求粗（D65 阶梯；粗体由系统字面提供，见 D147）
		// SemiBold 在 CJK 字体族里吸附到 Bold（无 Medium 面）——层级主要靠字号阶梯，
		// 字重只做「正文/强调」的二元区分（D147）。
		st := paraStyle{size: mdHeadingSp(th, b.level), weight: font.SemiBold, col: th.Palette.Fg}
		return func(gtx layout.Context) layout.Dimensions {
			return mdParaLayout(gtx, th, b, st, rs, k, off)
		}
	case mdCode: // 等宽小卡 + 顶栏（D365：语言标签与复制钮，正文在分隔线之下）
		return func(gtx layout.Context) layout.Dimensions {
			return mdCodeCard(gtx, th, b, rs, k, off, cc)
		}
	case mdQuote: // 引用：暗色正文（前缀已在文本）
		st := paraStyle{size: th.TextSize * 14.0 / 16.0, col: tok().textDim}
		return func(gtx layout.Context) layout.Dimensions {
			return mdParaLayout(gtx, th, b, st, rs, k, off)
		}
	case mdRule: // 分隔线：暗点行
		st := paraStyle{size: th.TextSize * 12.0 / 16.0, col: tok().textDim}
		return func(gtx layout.Context) layout.Dimensions {
			return mdParaLayout(gtx, th, mdBlock{text: "· · · · · ·"}, st, rs, k, off)
		}
	case mdTable: // D325：网格（表头加粗 + 横竖细线、列宽按内容权重；键 = 每单元格一枚）
		return func(gtx layout.Context) layout.Dimensions {
			return mdTableLayout(gtx, th, b.grid, rs, k, off)
		}
	case mdMath: // MATH-1a：块级公式按目标像素现画一张图，1:1 贴（不做二次仿射，125% 下不发虚）
		return func(gtx layout.Context) layout.Dimensions {
			return mdMathLayout(gtx, th, b.text, rs, k, off)
		}
	case mdDiagram: // MERMAID-1：同理，图也按目标像素现画（矢量 → 掩码，无二次缩放）
		return func(gtx layout.Context) layout.Dimensions {
			return mdDiagramLayout(gtx, th, b.text, rs, k, off, dc)
		}
	default: // mdPara / mdListItem：正文（列表前缀已在文本）
		st := paraStyle{size: th.TextSize * 14.0 / 16.0, col: th.Palette.Fg}
		return func(gtx layout.Context) layout.Dimensions {
			return mdParaLayout(gtx, th, b, st, rs, k, off)
		}
	}
}

// 表格网格渲染（D325）。列宽 = 各列最长单元格的字符权重 × 可用宽（窄列保底）；
// 不逐列像素测量（决策否决）。文本先整体录宏（note 须在对应 label Layout 之后调用
// ——Regions 此刻才有效，同 mdCode 模式），细线与表头底线后画、文本最后重放，
// 与 paintRow 的「底 → 高亮 → 文本」次序一致。
const (
	mdTableCellInsetXdp unit.Dp = 6
	mdTableCellInsetYdp unit.Dp = 3
	mdTableColMinDp     unit.Dp = 48
)

func mdTableLayout(gtx layout.Context, th *material.Theme, t *mdGrid, rs *rowSel, kBase int, off image.Point) layout.Dimensions {
	cols := 0
	if t != nil {
		cols = t.cols()
	}
	if cols == 0 {
		return layout.Dimensions{}
	}
	avail := gtx.Constraints.Max.X

	// 列宽：各列最长单元格字符数作权重（限幅防长单元格吞表），窄列保底。
	const weightCap = 40
	weights := make([]float64, cols)
	capRow := func(cells []string) {
		for j := 0; j < cols && j < len(cells); j++ {
			n := utf8.RuneCountInString(cells[j])
			if n > weightCap {
				n = weightCap
			}
			if weights[j] < float64(n) {
				weights[j] = float64(n)
			}
		}
	}
	capRow(t.head)
	for _, r := range t.rows {
		capRow(r)
	}
	widths := mdTableColWidths(avail, weights, gtx.Dp(mdTableColMinDp))

	rows := append([][]string{t.head}, t.rows...)
	txt, rowH := mdTableRecord(gtx, th, rows, widths, rs, kBase, off)

	// 细线与表头底线（宏外画 → 文本重放在线之上）。
	tableH := rowHSum(rowH)
	for i := 1; i <= len(rows); i++ {
		y := rowHSum(rowH[:i])
		h := 1
		c := paperOf().hairline
		if i == 1 {
			h = gtx.Dp(2) // 表头底线加重
			c = tok().textMuted
		}
		st := op.Offset(image.Pt(0, y-h)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, c,
			clip.Rect(image.Rectangle{Max: image.Pt(avail, h)}).Op())
		st.Pop()
	}
	x := 0
	for j := 1; j < cols; j++ { // 列间细线（列宽已知，逐列累加左缘）
		x += widths[j-1]
		st := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, paperOf().hairline,
			clip.Rect(image.Rectangle{Max: image.Pt(1, tableH)}).Op())
		st.Pop()
	}
	txt.Add(gtx.Ops)
	return layout.Dimensions{Size: image.Pt(avail, tableH)}
}

// mdTableRecord 整表录宏：逐行逐格排版（每格一枚行选键，行主序），返回文本宏与各
// 行高。单元格文本在固定列宽内换行；note 在每格 Layout 之后调用（Regions 此刻才有效，
// 同 mdCode 模式）。超长闸门（funcsize）把这段从 mdTableLayout 拆出。
func mdTableRecord(gtx layout.Context, th *material.Theme, rows [][]string, widths []int,
	rs *rowSel, kBase int, off image.Point,
) (op.CallOp, []int) {
	cols := len(widths)
	cellInX := gtx.Dp(mdTableCellInsetXdp)
	cellInY := gtx.Dp(mdTableCellInsetYdp)
	m := op.Record(gtx.Ops)
	rowH := make([]int, len(rows))
	inset := layout.Inset{
		Left: unit.Dp(cellInX), Right: unit.Dp(cellInX),
		Top: unit.Dp(cellInY), Bottom: unit.Dp(cellInY),
	}
	rowY := 0
	for i, cells := range rows {
		x := 0
		for j := 0; j < cols; j++ {
			cell := ""
			if j < len(cells) {
				cell = cells[j]
			}
			key := kBase + i*cols + j
			cgx := gtx
			cgx.Constraints.Min.X, cgx.Constraints.Max.X = widths[j], widths[j]
			cgx.Constraints.Min.Y = 0
			// 单元格与正文同一套自绘排版：表格里的 `$\sqrt{d_k}$` 也是行内公式
			// （MATH-1b），用 Label 只会把源码原样印出来。
			blk := mdBlock{text: cell, runs: mdInlineRuns(cell)}
			st := paraStyle{size: th.TextSize * 14.0 / 16.0, col: th.Palette.Fg}
			if i == 0 {
				st.weight = font.Bold
			}
			cellOff := off.Add(image.Pt(x+cellInX, rowY+cellInY))
			draw := func(cg layout.Context) layout.Dimensions {
				return inset.Layout(cg, func(cg layout.Context) layout.Dimensions {
					return mdParaLayout(cg, th, blk, st, rs, key, cellOff)
				})
			}
			// 格原点显式施加（Gio 不因手动累加 x/y 而挪笔——不施偏移全部文本
			// 会叠在块原点，2026-11-22 截图实测踩中）。
			pos := op.Offset(image.Pt(x, rowY)).Push(cgx.Ops)
			d := draw(cgx)
			pos.Pop()
			x += widths[j]
			if d.Size.Y > rowH[i] {
				rowH[i] = d.Size.Y
			}
		}
		rowY += rowH[i]
	}
	return m.Stop(), rowH
}

// rowHSum 行高前缀和。
func rowHSum(hs []int) int {
	n := 0
	for _, h := range hs {
		n += h
	}
	return n
}

// mdTableColWidths 内容权重 → 各列像素宽。先按占比分；占比不足保底的列拉到 minW，
// 剩余宽度在其余列按占比重分（保底列不吃掉别人的份额）；总余量为负（窄窗 + 列多）
// 时退回纯占比——优先放得下。
func mdTableColWidths(avail int, weights []float64, minW int) []int {
	cols := len(weights)
	widths := make([]int, cols)
	sum := 0.0
	for _, w := range weights {
		sum += w
	}
	if sum <= 0 {
		for j := range widths {
			widths[j] = avail / cols
		}
		return widths
	}
	for j, w := range weights {
		widths[j] = int(float64(avail) * w / sum)
	}
	fixed := make([]bool, cols)
	fixedW := 0
	restSum := 0.0
	for j, w := range weights {
		if widths[j] < minW {
			widths[j] = minW
			fixed[j] = true
			fixedW += minW
		} else {
			restSum += w
		}
	}
	if rem := avail - fixedW; rem < 0 {
		// 纯占比压回（保底让位于放得下）。
		for j := range widths {
			widths[j] = int(float64(avail) * weights[j] / sum)
			if widths[j] < 1 {
				widths[j] = 1
			}
		}
		return widths
	} else if restSum > 0 {
		for j := range widths {
			if !fixed[j] {
				widths[j] = int(float64(rem) * weights[j] / restSum)
			}
		}
	}
	return widths
}

// rowShownH 该行这一帧实际占的高度（D332）：Turn 组子行按揭示因子从 0 长到满，
// 量高的合计与绘制的推进用同一个函数，两处不会各算一套。
func rowShownH(it blockView, full int) int {
	if !it.anim {
		return full
	}
	h := int(math.Round(it.reveal * float64(full)))
	if h < 0 {
		return 0
	}
	return h
}

// itemSelCount 条目的行选键数（D326）：展开态的 Turn 摘要行让位——子块以独立条目
// 铺回并用自己的键，摘要行不再占键（否则子键被数两遍）；折叠态摘要仍按子块键数之和
// 占位（D265 同规则：不铺正文但键数恒定，开合不漂移后续行序号）。
func (u *UI) itemSelCount(it blockView) int {
	if it.kind == blockTurn && it.turn != nil && u.turnShown(it.turn.slot) {
		return 0
	}
	return it.selCount()
}
