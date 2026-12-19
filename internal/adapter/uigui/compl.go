package uigui

import (
	"image"
	"unicode/utf8"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// complMaxRows 补全浮层最多显示的行数（D103：超出部分折叠为提示行）。
const complMaxRows = 8

// complWheelMax 浮层接受的单次滚动距离上限（逻辑像素）：只是把指针过滤器放开到这个
// 量级，真实滚轮一步远小于它；翻页本身按行折算，与这个数无关。
const complWheelMax = 1 << 12

const (
	complRowDp       = 24  // 行高
	complMaxWidthDp  = 440 // 卡片最大宽（随胶囊宽收缩）
	complTailGapDp   = 8   // 名称与尾段（usage+描述）间距
	complAnchorGapDp = 4   // 卡片与胶囊上沿间距
)

// complRowRect 一行的命中矩形 + 该行在 complList 里的下标（提示行不登记，下标才需要
// 单独记：否则行序与清单序会错位）。
type complRowRect struct {
	idx  int
	rect image.Rectangle
}

// complUpdate 补全浮层消费者（D103/D250）：每帧依编辑框文本重算目标与候选（命令清单
// 端口每帧拉取——动态命令可随插件启停变化）；开启期消费上一帧登记的 Tab/Esc 键过滤、
// 行点击，并在轮换期沿用锁定的候选表。须先于 updateEditor（Esc 在编辑态让渡）。
func (u *UI) updateCompl(gtx layout.Context) {
	u.complOpenNow = false
	u.complEsc = false
	if u.m.confirm != nil || u.m.ask != nil { // 确认态/提问态主编辑器不自由输入，浮层不参与
		u.complList = nil
		u.cycle.reset()
		return
	}
	text := u.editor.Text()
	if text != u.complText { // 用户改了字：搁置解除，轮换与翻页位置一并作废
		u.complText = text
		u.complDismissed = false
		u.complSel = 0
		u.complTop = 0
		u.complPinned = false
		u.complWheel = image.Point{}
		u.cycle.reset()
	}
	if u.complDismissed || !complPhase(text) || u.opts.Commands == nil {
		u.complList = nil
		u.cycle.reset() // 已不是命令行 / 已搁置：轮换作废，下次 Tab 重新起一轮
		return
	}
	if u.cycle.on {
		// 轮换期沿用锁定的候选表：每按一次 Tab 文本就变，重算会把候选缩成一项，
		// 轮换便退化成「一直填同一项」。
		u.complList = u.cycle.items
	} else {
		all := u.opts.Commands.Commands()
		t := complTargetOf(text, all)
		switch {
		case t.cmdPhase:
			u.complList = complFilter(t.prefix, all)
		case !t.known:
			u.complList = nil
		default:
			u.complList = complArgItems(t.ci, t.args, t.tok, u.modelComplItems)
		}
	}
	if len(u.complList) == 0 {
		return
	}
	u.complOpenNow = true
	if u.complSel >= len(u.complList) {
		u.complSel = len(u.complList) - 1
	}
	// 键面（Focus 限编辑器——浮层随编辑框起落；编辑器不认 Tab，↑↓ 归历史，故只剩这两个）。
	// 过滤器由上一帧 drawCompl 登记，Gio 一帧陈旧与手势同规则。
	//
	// Shift+Tab 与 Tab 同键名（key.NameTab + ModShift），故过滤器得把 ModShift 列进 Optional——不列
	// 的话带修饰键的事件直接不匹配，逆向轮换根本到不了这里。
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &u.editor, Name: key.NameTab, Optional: key.ModShift},
			key.Filter{Focus: &u.editor, Name: key.NameEscape},
		)
		if !ok {
			break
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameTab:
			u.complTab(e.Modifiers.Contain(key.ModShift))
		case key.NameEscape:
			u.complDismissed = true
			u.complEsc = true // 编辑态 Esc 让渡：本轮 updateEditor 不取消编辑
			u.complOpenNow = false
			u.cycle.reset()
		}
	}
	u.complClicks(gtx)
	// 窗口放在键与点击之后：本帧刚按的 Tab、刚点的行、刚滚的轮子都要在同一帧里反映到
	// 可见区上，否则高亮会先落到屏外、下一帧才翻过来。
	u.complWindow(gtx)
}

// complTab Tab / Shift+Tab 轮换落笔（D250）：没在轮换就先锁定候选，往这一步的方向填
// 第一项（Shift+Tab 从末项起——方向和 Tab 正好相反，首按就分开）；在轮换则移一项并替换
// 同一段 token。只轮可填的行（insert 为空的是提示行）。
func (u *UI) complTab(back bool) {
	text := u.editor.Text()
	if !u.cycle.on {
		start, _ := complToken(text)
		sel, ok := u.cycle.begin(u.complList, start)
		if !ok {
			return
		}
		if back { // 逆向首按落到末项：两个方向从第一步就分开，而不是先都撞第一项
			if sel, ok = u.cycle.step(true); !ok {
				return
			}
		}
		u.complSel = sel
		u.complPinned = false // 改选即恢复跟随：滚轮拨开的窗口回到高亮上
		u.complInsertAt(u.cycle.start, u.complList[sel].insert)
		return
	}
	sel, ok := u.cycle.step(back)
	if !ok {
		return
	}
	u.complSel = sel
	u.complPinned = false
	u.complInsertAt(u.cycle.start, u.complList[sel].insert)
}

// complInsertAt 把末尾 token（从字节位置 start 到行尾）换成 ins，光标留在行尾。
//
// 换算到 rune 坐标是必须的：SetCaret 收的是 rune 下标，而切分按字节算（中文参数名
// 在前面时两套下标对不上，光标会偏到半个字里）。
func (u *UI) complInsertAt(start int, ins string) {
	text := u.editor.Text()
	if start < 0 || start > len(text) {
		return
	}
	head := text[:start]
	next := head + ins
	u.editor.SetText(next)
	u.editor.SetCaret(utf8.RuneCountInString(next), utf8.RuneCountInString(next))
	// 与下一帧的文本比对对齐：这不是「用户改了字」，轮换要继续。
	u.complText = next
}

// complClicks 行点击消费（drawCompl 登记 Press/Release 于各行矩形）：武装-原位抬起
// （D72 规则）→ 命中行落笔一次，等价于按一下 Tab（D250：点击不再等于提交，Enter 才是
// 提交）。提示行没有登记矩形，自然点不到。滚轮不落笔，只把翻页残量记下来交给
// complWindow 折算成行。
func (u *UI) complClicks(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &u.complTag,
			// 滚动范围必须显式放开：零值 ScrollRange{0,0} 只放行「零距离」，滚轮事件
			// 会被路由直接滤掉（不是「不限」，与直觉相反）。
			Kinds:   pointer.Press | pointer.Release | pointer.Cancel | pointer.Scroll,
			ScrollY: pointer.ScrollRange{Min: -complWheelMax, Max: complWheelMax},
		})
		if !ok {
			return
		}
		switch pe := ev.(type) {
		case pointer.Event:
			switch pe.Kind {
			case pointer.Scroll:
				u.complWheel = u.complWheel.Add(pe.Scroll.Round())
			case pointer.Press:
				u.complPressPt = pe.Position.Round()
				u.complArmed = true
			case pointer.Release:
				if !u.complArmed {
					continue
				}
				u.complArmed = false
				pt := pe.Position.Round()
				for _, rr := range u.complRows {
					if pt.In(rr.rect) && u.complPressPt.In(rr.rect) {
						u.complClick(rr.idx)
						break
					}
				}
			case pointer.Cancel:
				u.complArmed = false
			}
		}
	}
}

// complClick 点某一行：插进编辑框（不是提交）。第一次点击先锁定候选表，之后点别的行
// 仍替换同一段 token。
func (u *UI) complClick(i int) {
	if i < 0 || i >= len(u.complList) {
		return
	}
	it := u.complList[i]
	if it.insert == "" {
		return // 提示行：没有可填内容
	}
	if !u.cycle.on {
		start, _ := complToken(u.editor.Text())
		if _, ok := u.cycle.begin(u.complList, start); !ok {
			return
		}
	}
	u.cycle.seek(i)
	u.complSel = i
	u.complPinned = false
	u.complInsertAt(u.cycle.start, it.insert)
}

// complWindow 决定可见窗口的首行（D103 的翻页）：候选多于一屏时，窗口跟着高亮走——
// Tab 轮换到第 9 项就翻下一页，而不是让高亮离开可见区、屏幕上只剩一个不动的高亮框。
//
// 滚轮可以临时把窗口拨开看别处（此时置 pinned，窗口只夹边界、不追高亮）；下一次改选
// （Tab / 点击）或改字就恢复跟随。滚轮按行折算，不足一行的残量留着下一帧接着攒——
// Gio 的 Scroll 是逻辑像素，小步滑动攒不出一行时不能直接丢掉。
func (u *UI) complWindow(gtx layout.Context) {
	n := min(len(u.complList), complMaxRows)
	if n <= 0 {
		u.complTop, u.complPinned, u.complWheel = 0, false, image.Point{}
		return
	}
	maxTop := len(u.complList) - n
	if row := gtx.Dp(complRowDp + 2); row > 0 && u.complWheel.Y != 0 && maxTop > 0 {
		before := u.complTop
		lines := u.complWheel.Y / row
		u.complTop += lines
		u.complWheel.Y -= lines * row
		if u.complTop != before {
			u.complPinned = true
		}
	}
	u.complWheel.X = 0
	if u.complTop > maxTop { // 爬到头：残量清零，免得往回滑时先空转一段
		u.complTop, u.complWheel.Y = maxTop, 0
	}
	if u.complTop < 0 {
		u.complTop, u.complWheel.Y = 0, 0
	}
	if !u.complPinned {
		if u.complSel < u.complTop {
			u.complTop = u.complSel
		}
		if u.complSel >= u.complTop+n {
			u.complTop = u.complSel - n + 1
		}
	}
	if u.complTop > maxTop {
		u.complTop = maxTop
	}
	if u.complTop < 0 {
		u.complTop = 0
	}
}

// drawCompl 补全浮层绘制（D103/D250）：hoverCard 同款深色卡（chrome 形状——整窗 clip
// 登记、不受 D79 淡化带作用），锚在胶囊上方左缘。行 = 左半（命令名带斜杠 / 参数名或
// 可选值，品牌色）+ 右半说明（暗色、按剩余宽二分截断）；键盘高亮与光标悬停（D85 直采）
// 都着底色。提示行（insert 为空）整行暗色、不登记命中矩形——看得见、点不动。
//
// 绘制与命中统一用窗口系坐标（绘制经 offset(-absY) 换到窗口系，热区注册同系）；动画期
// 不画（D54 tips 同规则），行矩形每帧重登记（fade pass 重渲同几何复登，与 bubbleRects
// 同构）。
func (u *UI) drawCompl(gtx layout.Context, absY int, pill image.Rectangle) {
	u.complRows = u.complRows[:0]
	if !u.complOpenNow || u.expandAn.active {
		return
	}
	padX, padY := gtx.Dp(8), gtx.Dp(6)
	rowH, gap := gtx.Dp(complRowDp), gtx.Dp(2)
	n := min(len(u.complList), complMaxRows)
	over := len(u.complList) - n
	top := u.complTop
	if top > len(u.complList)-n {
		top = len(u.complList) - n
	}
	if top < 0 {
		top = 0
	}
	cardW := min(pill.Dx(), gtx.Dp(complMaxWidthDp))
	cardH := 2*padY + n*rowH + (n-1)*gap
	if over > 0 {
		cardH += rowH + gap
	}
	// 卡片矩形（窗口系）：胶囊上方 complAnchorGapDp。
	bottom := pill.Min.Y + absY - gtx.Dp(complAnchorGapDp)
	card := image.Rect(pill.Min.X, bottom-cardH, pill.Min.X+cardW, bottom)

	// 换到窗口系绘制（输入栏局部 T=translate(0,absY) → offset(-absY) = 恒等）；
	// 热区注册在同一变换内 → pointer.Position 即窗口系，与 complRows 一致。
	wt := op.Offset(image.Pt(0, -absY)).Push(gtx.Ops)
	u.popCard(gtx, card, gtx.Dp(popRadiusDp), card)
	cur := u.cursorPos()
	y := card.Min.Y + padY
	for i := top; i < top+n; i++ {
		it := u.complList[i]
		fillable := it.insert != ""
		r := image.Rect(card.Min.X+padX, y, card.Max.X-padX, y+rowH)
		y += rowH + gap
		if fillable && (i == u.complSel || u.cursorHitsRect(r, cur)) {
			hs := clip.Rect(r).Push(gtx.Ops)
			paint.Fill(gtx.Ops, tok().popSel)
			hs.Pop()
		}
		labelColor := tok().popAccent // 命令名/参数名：品牌色的可读版本（白面上 4.98:1）
		if !fillable {
			labelColor = tok().popDim
		}
		nameOp, nameDims := complMeasure(gtx, func(gtx layout.Context) layout.Dimensions {
			s := material.Body2(u.th, it.label)
			s.Color = labelColor
			s.TextSize = unit.Sp(13)
			return s.Layout(gtx)
		})
		tail := u.complFitText(gtx, it.tail, r.Dx()-nameDims.Size.X-gtx.Dp(complTailGapDp))
		tailOp, tailDims := complMeasure(gtx, func(gtx layout.Context) layout.Dimensions {
			s := material.Body2(u.th, tail)
			s.Color = tok().popDim
			s.TextSize = unit.Sp(13)
			return s.Layout(gtx)
		})
		tr := op.Offset(image.Pt(r.Min.X, r.Min.Y+(rowH-nameDims.Size.Y)/2)).Push(gtx.Ops)
		nameOp.Add(gtx.Ops)
		tr.Pop()
		tr = op.Offset(image.Pt(r.Min.X+nameDims.Size.X+gtx.Dp(complTailGapDp),
			r.Min.Y+(rowH-tailDims.Size.Y)/2)).Push(gtx.Ops)
		tailOp.Add(gtx.Ops)
		tr.Pop()
		if fillable {
			u.complRows = append(u.complRows, complRowRect{idx: i, rect: r})
		}
	}
	if over > 0 {
		hr := image.Rect(card.Min.X+padX, y, card.Max.X-padX, y+rowH)
		// 提示行报窗口位置而不是「还有多少条」：窗口会翻页，只说剩余条数的话翻到中途
		// 就自相矛盾了。条数按 1 起数（第一行是「第 1 条」）。
		hint := u.complFitText(gtx, i18n.Tf("ui.cmd.page_hint",
			"from", top+1, "to", top+n, "total", len(u.complList)), hr.Dx())
		hintOp, hintDims := complMeasure(gtx, func(gtx layout.Context) layout.Dimensions {
			s := material.Body2(u.th, hint)
			s.Color = tok().popDim
			s.TextSize = unit.Sp(12)
			return s.Layout(gtx)
		})
		tr := op.Offset(image.Pt(hr.Min.X, hr.Min.Y+(rowH-hintDims.Size.Y)/2)).Push(gtx.Ops)
		hintOp.Add(gtx.Ops)
		tr.Pop()
	}
	cl := clip.Rect(card).Push(gtx.Ops)
	event.Op(gtx.Ops, &u.complTag)
	cl.Pop()
	wt.Pop()
	// chrome 形状登记（u.record 用窗口系矩形；整窗 clip → 不受 D79 淡化带作用）。
	u.record(card, gtx.Dp(10), tok().tipBg, image.Rectangle{Max: u.frameSize})
}

// complFitText 尾段按剩余宽截断（D103）：二分最大 rune 前缀，超宽以 … 收尾。
func (u *UI) complFitText(gtx layout.Context, s string, budget int) string {
	if s == "" || budget <= 0 {
		return ""
	}
	if w := u.complTextWidth(gtx, s); w <= budget {
		return s
	}
	const ell = "…"
	budget -= u.complTextWidth(gtx, ell)
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if u.complTextWidth(gtx, string(runes[:mid])) <= budget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ell
	}
	return string(runes[:lo]) + ell
}

// complMeasure 量测文本（不落笔）：返回可复放的宏与自然尺寸（约束放开防换行）。
func complMeasure(gtx layout.Context, fn func(gtx layout.Context) layout.Dimensions) (op.CallOp, layout.Dimensions) {
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	dims := fn(gtx)
	return m.Stop(), dims
}

// complTextWidth 文本自然宽（px）。
func (u *UI) complTextWidth(gtx layout.Context, s string) int {
	_, dims := complMeasure(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Body2(u.th, s)
		l.TextSize = unit.Sp(13)
		return l.Layout(gtx)
	})
	return dims.Size.X
}

// complRowsText 行矩形的可读快照（测试用：只为断言「提示行没有命中矩形」）。
func (u *UI) complRowsText() []string {
	out := make([]string, len(u.complRows))
	for i, r := range u.complRows {
		out[i] = u.complList[r.idx].label
	}
	return out
}
