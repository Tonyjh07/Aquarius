package uigui

// codecard.go 代码小卡（D365 顶栏 / D366 高亮与横向滚动）。
//
// 顶栏：左边是围栏信息里的语言标签，右边是复制钮。语言标签取的是模型自己写的 ``` 后面
// 那段（goldmark 已按首个空白切开），没写就留空——不塞「code」之类的占位词：那是把
// 「不知道」写成一句假话。复制交出去的是**源码**本身（`mdBlock.text`），不是渲染后的
// 文本：粘回文档或另一个编辑器要能重新渲染。
//
// 正文：走自绘组装器（与段落同一套 `paraFlow`，D366），一行源码 = 一个视觉行，**不折行**
// ——折行会把缩进结构拆散。超出可视宽的部分靠卡内横向滚动（滚轮横向分量，或按住 Shift 的
// 竖轮，浏览器同款约定），底部一条细条标出进度与比例。正文因此也从 `widget.Selectable`
// 换成自产几何（noteOwn）：几何随滚动量左移，选择与命中跟得上。
//
// 交互态按块序缓存（同 thinkClick 规则），主窗与遮罩各持一份 `codeCards`；离屏/公式源码
// 回落这类没有交互态的场合传 nil，顶栏只剩语言标签（空标签则整条顶栏都不画）。

import (
	"image"
	"image/color"
	"io"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const (
	// mdCodeHeadDp 顶栏高：语言标签与复制钮都在这一行里垂直居中。
	mdCodeHeadDp unit.Dp = 30
	// mdCodeIconDp 复制图标的边长。
	mdCodeIconDp unit.Dp = 15
	// mdCodeHitDp 命中面比图标每边多出的余量：图标本身细，按图标盒做命中面会点三次
	// 中一次。
	mdCodeHitDp unit.Dp = 6
	// mdCodeGapDp 语言标签与复制钮之间的最小间距（标签再长也不压到按钮上）。
	mdCodeGapDp unit.Dp = 8
	// mdCodeBarDp 横向滚动条的高；mdCodeBarGapDp 是它离卡底内衬的距离。
	mdCodeBarDp    unit.Dp = 3
	mdCodeBarGapDp unit.Dp = 5
	// mdCodeThumbMinDp 滑块最短一截：比例再悬殊也要留个看得见的宽。
	mdCodeThumbMinDp unit.Dp = 24
	// 空代码块的最小卡宽（没有正文可依时别塌成一颗方块）。
	mdCodeMinDp unit.Dp = 120
	// mdCodeNoteGapDp 卡脚说明（不支持的图类型）与正文之间的间距。
	mdCodeNoteGapDp unit.Dp = 6
	// mdCodeWheelMax 滚动事件的放行范围（Gio 的零值 ScrollRange 只放行零距离，等于把
	// 滚轮全滤掉；compl.go 同一处坑）。
	mdCodeWheelMax = 1 << 10
	// mdCodeFlash 「已复制」勾号停留时长（与查看原文窗的按钮同一口径）。
	mdCodeFlash = 2 * time.Second
)

// codeKey 代码卡的键：消息块序 + 段内块序（一段正文里可以有好几张卡）。
type codeKey struct{ bi, i int }

// codeCard 一张代码卡的交互态。
type codeCard struct {
	set      *codeCards
	btn      widget.Clickable
	copiedAt time.Time // 上次复制的时间；两秒内图标显示勾号
	// tag 本卡正文的滚动命中标签（event.Op 注册的命中面 = 正文可视区）。
	tag struct{}
	// scrollX 正文已左移的像素（0 = 没滚过）；maxX 是本帧算出的最大滚动量。
	scrollX int
	maxX    int
	acc     float32 // 滚轮的小数残量（Gio 的 Scroll 是逻辑像素，小步要攒）
	// barTag 卡底滚动条的拖动命中标签；barTrackX/barTrackW/barThumbW 是上一帧的条几何
	// （拖动要把指针位置换算成比例，换算只在绘制时才有全部数字）。
	barTag    struct{}
	barTrackX int
	barTrackW int
	barThumbW int
	barDrag   bool
	barID     pointer.ID
	// barHit 上一帧滚动条的命中矩形，**相对正文原点**（测试用，与 hit 同一套换算）。
	barHit image.Rectangle
	// pan 中键按住拖动：抓住内容平移（浏览器「自动滚动」的跟手版，不弹圆盘）。
	pan       bool
	panID     pointer.ID
	panFrom   f32.Point
	panScroll int
	// hit 上一帧复制钮的矩形，**相对正文原点**（测试用：行选几何给的是正文原点，
	// 两者一加就是窗口坐标，点击落点不必在测试里重算顶栏高度）。
	hit image.Rectangle
}

// flashing 刚复制过：图标换成勾号，够看清，又不至于让人以为按钮变了个功能。
func (c *codeCard) flashing(now time.Time) bool {
	return !c.copiedAt.IsZero() && now.Sub(c.copiedAt) < mdCodeFlash
}

// tap 按钮被按下：源码进剪贴板，并请一次两秒后的重绘把勾号换回图标（事件驱动的
// 窗口不重绘就没有时间流逝）。
func (c *codeCard) tap(gtx layout.Context, src string) {
	if c.set != nil && c.set.write != nil {
		c.set.write(gtx, src)
	} else {
		gtx.Execute(clipboard.WriteCmd{
			Type: "application/text", // 与 Gio 自家 Selectable 复制同款 MIME
			Data: io.NopCloser(strings.NewReader(src)),
		})
	}
	c.copiedAt = gtx.Now
	if c.set != nil && c.set.later != nil {
		c.set.later(mdCodeFlash)
	}
}

// bodyEvents 正文上的滚动：滚轮横向分量直接吃，按住 Shift 的竖轮也算横向（Windows 鼠标
// 只有竖轮，这是浏览器沿用下来的约定）；中键按住拖动 = 抓住内容平移。
func (c *codeCard) bodyEvents(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target:  &c.tag,
			Kinds:   pointer.Scroll | pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
			ScrollX: pointer.ScrollRange{Min: -mdCodeWheelMax, Max: mdCodeWheelMax},
			ScrollY: pointer.ScrollRange{Min: -mdCodeWheelMax, Max: mdCodeWheelMax},
		})
		if !ok {
			return
		}
		pe, isPtr := ev.(pointer.Event)
		if !isPtr {
			continue
		}
		switch pe.Kind {
		case pointer.Scroll:
			d := pe.Scroll.X
			if pe.Modifiers.Contain(key.ModShift) {
				d += pe.Scroll.Y
			}
			c.scrollBy(d)
		case pointer.Press:
			// 中键（tertiary）在正文上按住：进入拖动平移。主键不动——那是文字选择的地盘。
			if pe.Buttons.Contain(pointer.ButtonTertiary) {
				c.pan, c.panID = true, pe.PointerID
				c.panFrom, c.panScroll = pe.Position, c.scrollX
			}
		case pointer.Drag:
			if !c.pan || pe.PointerID != c.panID {
				continue
			}
			if !pe.Buttons.Contain(pointer.ButtonTertiary) {
				c.pan = false
				continue
			}
			// 抓住内容往右拖 = 看到左边（内容右移，偏移变小）。
			c.scrollX = clampInt(c.panScroll-int(pe.Position.X-c.panFrom.X), 0, c.maxX)
		case pointer.Release, pointer.Cancel:
			if pe.PointerID == c.panID {
				c.pan = false
			}
		}
	}
}

// barEvents 拖动卡底那条细条：按下即跳到指针处，拖动跟手。条本身只有 3dp 高，命中面
// 上下各放几个像素——按不准的条等于没有。
func (c *codeCard) barEvents(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &c.barTag,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			return
		}
		pe, isPtr := ev.(pointer.Event)
		if !isPtr {
			continue
		}
		switch pe.Kind {
		case pointer.Press:
			if !pe.Buttons.Contain(pointer.ButtonPrimary) {
				continue
			}
			c.barDrag, c.barID = true, pe.PointerID
			c.scrollTo(pe.Position.X)
		case pointer.Drag:
			if c.barDrag && pe.PointerID == c.barID {
				c.scrollTo(pe.Position.X)
			}
		case pointer.Release, pointer.Cancel:
			if pe.PointerID == c.barID {
				c.barDrag = false
			}
		}
	}
}

// scrollTo 把滑块中心挪到条内的 x 处（按下与拖动共用一条换算）。
func (c *codeCard) scrollTo(x float32) {
	span := c.barTrackW - c.barThumbW
	if span <= 0 || c.maxX <= 0 {
		c.scrollX = 0
		return
	}
	f := (x - float32(c.barTrackX) - float32(c.barThumbW)/2) / float32(span)
	c.scrollX = clampInt(int(float32(c.maxX)*min(max(f, 0), 1)+0.5), 0, c.maxX)
}

// scrollBy 按滚轮量推横向偏移：正 X = 往右看（内容左移）。边界在这里夹住——滚到头的
// 余量若不吞掉，反向时要先把「欠账」滚回来才动，手感是粘的。
func (c *codeCard) scrollBy(d float32) {
	c.acc += d
	step := int(c.acc)
	if step == 0 {
		return
	}
	c.acc -= float32(step)
	c.scrollX = clampInt(c.scrollX+step, 0, c.maxX)
}

// codeCards 一个窗口里的代码卡交互态集合。键按块序：块只增不减，序即身份；清屏时
// 整份复位（同 thinkOpen 那套规则）。
type codeCards struct {
	cards map[codeKey]*codeCard
	// write 帧内写剪贴板。nil = 走 gio；测试注入以断言交出去的**内容**。
	write func(gtx layout.Context, text string)
	// later 延后请一次重绘（勾号回落）。nil = 不排（离屏/测试）。
	later func(d time.Duration)
}

// card 按块序取卡的交互态（get-or-create）。
func (cs *codeCards) card(k codeKey) *codeCard {
	if cs == nil {
		return nil
	}
	if cs.cards == nil {
		cs.cards = map[codeKey]*codeCard{}
	}
	c := cs.cards[k]
	if c == nil {
		c = &codeCard{set: cs}
		cs.cards[k] = c
	}
	return c
}

// reset 清屏时整份复位：新会话的块序从 0 重排，不继承上一会话某个序位的按压态与滚动位。
func (cs *codeCards) reset() {
	if cs == nil {
		return
	}
	cs.cards = nil
}

// mdCodeCard 代码小卡：圆角底 + 顶栏（语言标签 / 复制钮）+ hairline + 等宽正文。
//
// 正文先录后放：卡的宽窄与「要不要横向滚动」都取决于正文的自然宽，而它只有排完才知道。
func mdCodeCard(gtx layout.Context, th *material.Theme, b mdBlock, rs *rowSel, k int, off image.Point, cc *codeCard) layout.Dimensions {
	inset := gtx.Dp(mdCodeInsetDp)
	avail := gtx.Constraints.Max.X

	maxInner := max(avail-2*inset, gtx.Dp(24))
	icon := gtx.Dp(mdCodeIconDp)
	hit := gtx.Dp(mdCodeIconDp + 2*mdCodeHitDp)
	gap := gtx.Dp(mdCodeGapDp)

	flow, txt, body := mdCodeFlow(gtx, th, b)
	lang := strings.TrimSpace(b.lang)
	langOps, langW, langH := mdCodeHead(gtx, th, lang, maxInner-gap-hit)
	noteOps, noteW, noteH := mdCodeNote(gtx, th, b.note, maxInner)

	// 没有交互态又没有语言：这条顶栏只是空白，不如不画（公式排不出来时的源码回落卡）。
	hasHead := cc != nil || lang != ""
	headH, divH := 0, 0
	if hasHead {
		headH = max(gtx.Dp(mdCodeHeadDp), hit, langH+gtx.Dp(8))
		divH = max(gtx.Dp(1), 1)
	}

	// 可视宽：正文自然宽与可用宽取小；顶栏比它还宽时按顶栏撑开（只在可用宽内）。
	visibleW := min(body.Size.X, maxInner)
	if headMin := langW + gap + hit; headMin > visibleW {
		visibleW = min(headMin, maxInner)
	}
	// 卡脚那行说明也得装得下：短代码配一句长说明时，卡宽按说明撑开（仍不超可用宽）。
	if noteW > visibleW {
		visibleW = min(noteW, maxInner)
	}
	// 空块（围栏里什么都没有）没有正文可依，按顶栏撑出来的宽度只有按钮那么大，
	// 看起来像一颗方块。给个最小宽，它才像「一张空的卡」。
	if body.Size.X == 0 {
		visibleW = max(visibleW, min(gtx.Dp(mdCodeMinDp), maxInner))
	}
	maxX := max(body.Size.X-visibleW, 0)
	scrollX := 0
	if cc != nil {
		cc.maxX = maxX // 先落本帧的可滚范围：事件里的夹取要用它
		cc.bodyEvents(gtx)
		cc.barEvents(gtx)
		cc.scrollX = clampInt(cc.scrollX, 0, maxX)
		scrollX = cc.scrollX
	}
	// 要横向滚的时候，卡底多留一条滚动条的高度——条压在正文与卡缘之间，读起来是
	// 「还能往右看」，而不是卡底多了一条边。
	barPad := 0
	if maxX > 0 {
		barPad = gtx.Dp(mdCodeBarDp + 2*mdCodeBarGapDp)
	}
	cardW := visibleW + 2*inset
	cardH := headH + divH + body.Size.Y + 2*inset + barPad
	// 卡脚说明占一行：正文之下、内衬之上。
	noteTop := headH + divH + body.Size.Y + gtx.Dp(mdCodeNoteGapDp)
	if noteH > 0 {
		cardH = noteTop + noteH + inset + barPad
	}

	mdCodeFrame(gtx, cardW, cardH, inset, hasHead, headH, divH, lang != "", langOps, langH)

	// 行选：正文原点在顶栏与分隔线之下；几何随滚动量左移，高亮与命中同源。
	textOff := image.Pt(inset, headH+divH+inset)
	if rs != nil {
		rs.noteOwn(k, off.Add(textOff), shiftRegions(flow.lines, -scrollX),
			shiftBoxes(flow.boxes, -scrollX), flow.txt.String(), nil)
		rs.paint(gtx, k, textOff.Add(image.Pt(-scrollX, 0)))
	}

	if cc != nil {
		mdCodeCopyButton(gtx, cc, b.text, cardW-inset-hit, (headH-hit)/2, hit, icon, textOff)
	}

	// 正文：裁在卡内的可视区里（滚出去的部分不画），滚动量就是这一层的左移。
	bodyTop := headH + divH + inset
	area := clip.Rect(image.Rect(inset, bodyTop, cardW-inset, bodyTop+body.Size.Y)).Push(gtx.Ops)
	if cc != nil {
		event.Op(gtx.Ops, &cc.tag)
	}
	bo := op.Offset(image.Pt(inset-scrollX, bodyTop)).Push(gtx.Ops)
	txt.Add(gtx.Ops)
	bo.Pop()
	area.Pop()

	if maxX > 0 {
		mdCodeScrollbar(gtx, cc, cardW, cardH, inset, visibleW, body.Size.X, scrollX, maxX, textOff)
	}
	if noteH > 0 {
		np := op.Offset(image.Pt(inset, noteTop)).Push(gtx.Ops)
		noteOps.Add(gtx.Ops)
		np.Pop()
	}
	return layout.Dimensions{Size: image.Pt(cardW, cardH)}
}

// mdCodeFrame 画卡的壳：圆角底、顶栏下的 hairline、顶栏左端的语言标签。
// 只画框不排版内容——正文怎么裁、怎么滚由调用方管。
func mdCodeFrame(gtx layout.Context, cardW, cardH, inset int, hasHead bool, headH, divH int,
	hasLang bool, langOps op.CallOp, langH int) {
	bg := clip.UniformRRect(image.Rectangle{Max: image.Pt(cardW, cardH)}, gtx.Dp(radiusDp)).Push(gtx.Ops)
	paint.Fill(gtx.Ops, tok().cardTool)
	bg.Pop()

	if !hasHead {
		return
	}
	paint.FillShape(gtx.Ops, tok().cardLine, clip.Rect(image.Rectangle{
		Min: image.Pt(inset, headH),
		Max: image.Pt(cardW-inset, headH+divH),
	}).Op())
	if hasLang {
		lp := op.Offset(image.Pt(inset, (headH-langH)/2)).Push(gtx.Ops)
		langOps.Add(gtx.Ops)
		lp.Pop()
	}
}

// mdCodeNote 卡脚说明（不支持的图类型）：暗色小字，单行截断。空说明不占位。
func mdCodeNote(gtx layout.Context, th *material.Theme, note string, maxW int) (op.CallOp, int, int) {
	if note == "" {
		return op.CallOp{}, 0, 0
	}
	l := material.Caption(th, note)
	l.Color = tok().textMuted
	l.MaxLines, l.Truncator = 1, "…"
	lg := gtx
	lg.Constraints.Max.X = max(maxW, gtx.Dp(24))
	rec := op.Record(gtx.Ops)
	d := l.Layout(lg)
	return rec.Stop(), d.Size.X, d.Size.Y
}

// mdCodeFlow 排正文并把它录成一段 ops（先录后放：卡宽与滚动量要等排完才知道）。
func mdCodeFlow(gtx layout.Context, th *material.Theme, b mdBlock) (*paraFlow, op.CallOp, layout.Dimensions) {
	var flow *paraFlow
	st := paraStyle{
		size: th.TextSize * 13.0 / 16.0,
		face: codeFont().Typeface,
		col:  th.Palette.Fg,
	}
	rec := op.Record(gtx.Ops)
	flow = newParaFlow(gtx, th, st)
	// 按行排、不折行（D366）：一行源码 = 一个视觉行，超宽的部分交给横向滚动。
	dims := flow.codeLines(codeTokenize(b.lang, strings.Split(mdTabbed(b.text), "\n")))
	return flow, rec.Stop(), dims
}

// mdCodeHead 量语言标签：宽度上限 = 可视宽减去复制钮那一侧，标签再长也只会截断，不会把
// 卡撑破。空标签不占位（模型没写围栏语言）。
func mdCodeHead(gtx layout.Context, th *material.Theme, lang string, maxW int) (op.CallOp, int, int) {
	if lang == "" {
		return op.CallOp{}, 0, 0
	}
	l := material.Caption(th, lang)
	l.Color = tok().textMuted
	l.MaxLines, l.Truncator = 1, "…"
	lg := gtx
	lg.Constraints.Max.X = max(maxW, gtx.Dp(24))
	rec := op.Record(gtx.Ops)
	d := l.Layout(lg)
	return rec.Stop(), d.Size.X, d.Size.Y
}

// mdCodeCopyButton 顶栏右端的复制钮：命中面比图标大一圈（mdCodeHitDp），按下即复制。
// hitAt 记的是相对正文原点的矩形（测试拿行选几何的原点一加就是窗口坐标）。
func mdCodeCopyButton(gtx layout.Context, cc *codeCard, src string, x, y, hit, icon int, textOff image.Point) {
	cc.hit = image.Rect(x, y, x+hit, y+hit).Sub(textOff)
	if cc.btn.Clicked(gtx) {
		cc.tap(gtx, src)
	}
	bt := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	bg := gtx
	bg.Constraints = layout.Exact(image.Pt(hit, hit))
	cc.btn.Layout(bg, func(gtx layout.Context) layout.Dimensions {
		ip := op.Offset(image.Pt((hit-icon)/2, (hit-icon)/2)).Push(gtx.Ops)
		if cc.flashing(gtx.Now) {
			mdCheckIcon(gtx, tok().textMuted, icon)
		} else {
			mdCopyIcon(gtx, tok().textMuted, icon)
		}
		ip.Pop()
		return layout.Dimensions{Size: image.Pt(hit, hit)}
	})
	bt.Pop()
}

// mdCodeScrollbar 底部细条：轨道 = 可视宽，滑块长度 = 可视占比，位置 = 滚动进度。
// 条本身可拖（命中面比 3dp 的条上下各放宽一圈，见下面的 hit），但它的命中面在正文
// 裁切区之外——选择和滚动共用同一块正文，条必须落在这块外面才不会把「想选字」变成
// 「把条拖歪了」。
func mdCodeScrollbar(gtx layout.Context, cc *codeCard, cardW, cardH, inset, visibleW, contentW, scrollX, maxX int, textOff image.Point) {
	trackX := inset + gtx.Dp(mdCodeBarGapDp)
	trackW := cardW - 2*trackX
	h := max(gtx.Dp(mdCodeBarDp), 1)
	thumbW := max(trackW*visibleW/contentW, gtx.Dp(mdCodeThumbMinDp))
	if thumbW > trackW {
		thumbW = trackW
	}
	x := trackX
	if maxX > 0 {
		x += (trackW - thumbW) * scrollX / maxX
	}
	y := cardH - inset - gtx.Dp(mdCodeBarGapDp) - h
	if cc != nil {
		cc.barTrackX, cc.barTrackW, cc.barThumbW = trackX, trackW, thumbW
		// 命中面上下各放宽一圈：3dp 的条按不准，按不准就等于不能拖。
		hit := image.Rect(trackX, y-gtx.Dp(mdCodeBarGapDp*3), cardW-trackX, y+h+gtx.Dp(mdCodeBarGapDp*3))
		cc.barHit = hit.Sub(textOff)
		area := clip.Rect(hit).Push(gtx.Ops)
		event.Op(gtx.Ops, &cc.barTag)
		area.Pop()
	}
	paint.FillShape(gtx.Ops, tok().textDim,
		clip.UniformRRect(image.Rect(x, y, x+thumbW, y+h), h/2).Op(gtx.Ops))
}

// shiftBoxes 逐 rune 盒整体横移（滚动量）。dx=0 时原样返回，省一次分配。
func shiftBoxes(b []image.Rectangle, dx int) []image.Rectangle {
	if dx == 0 {
		return b
	}
	out := make([]image.Rectangle, len(b))
	for i, r := range b {
		out[i] = r.Add(image.Pt(dx, 0))
	}
	return out
}

// shiftRegions 视觉行带整体横移（与 shiftBoxes 同规则）。
func shiftRegions(in []widget.Region, dx int) []widget.Region {
	if dx == 0 {
		return in
	}
	out := make([]widget.Region, len(in))
	for i, r := range in {
		out[i] = widget.Region{Bounds: r.Bounds.Add(image.Pt(dx, 0))}
	}
	return out
}

// clampInt 夹到 [lo,hi]。
func clampInt(v, lo, hi int) int {
	return min(max(v, lo), hi)
}

// mdCopyIcon 复制图标：两个圆角方框错位叠放，前面那枚用卡底盖住后面那枚被压住的边
// ——这样只有正面一枚的轮廓完整，读起来是「两份」而不是「一个田字」。卡底两版都是
// 不透明色，盖得住。
func mdCopyIcon(gtx layout.Context, col color.NRGBA, sz int) {
	r := max(sz/5, 2)
	box := sz * 3 / 5
	back := image.Rect(0, 0, box, box)
	front := image.Rect(sz-box, sz-box, sz, sz)
	w := max(float32(gtx.Dp(unit.Dp(1.3))), 1)
	paint.FillShape(gtx.Ops, col,
		clip.Stroke{Path: clip.UniformRRect(back, r).Path(gtx.Ops), Width: w}.Op())
	paint.FillShape(gtx.Ops, tok().cardTool,
		clip.UniformRRect(front, r).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, col,
		clip.Stroke{Path: clip.UniformRRect(front, r).Path(gtx.Ops), Width: w}.Op())
}

// mdCheckIcon 复制成功的勾号：两笔折线，圆头由描边的最小可见宽度兜着。
func mdCheckIcon(gtx layout.Context, col color.NRGBA, sz int) {
	f := float32(sz)
	var p clip.Path
	p.Begin(gtx.Ops)
	p.MoveTo(f32.Pt(f*0.16, f*0.54))
	p.LineTo(f32.Pt(f*0.42, f*0.79))
	p.LineTo(f32.Pt(f*0.85, f*0.22))
	w := max(float32(gtx.Dp(unit.Dp(1.6))), 1)
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: w}.Op())
}
