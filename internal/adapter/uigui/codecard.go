package uigui

// codecard.go 代码小卡的顶栏（D365）：左边是围栏信息里的语言标签，右边是复制钮。
//
// 语言标签取的是模型自己写的 ``` 后面那段（goldmark 已按首个空白切开），没写就留空
// ——不塞「code」之类的占位词：那是把「不知道」写成一句假话。复制交出去的是**源码**
// 本身（`mdBlock.text`），不是渲染后的文本：粘回文档或另一个编辑器要能重新渲染。
//
// 交互态按块序缓存（同 thinkClick 规则），主窗与遮罩各持一份 `codeCards`；离屏/公式
// 源码回落这类没有交互态的场合传 nil，顶栏只剩语言标签（空标签则整条顶栏都不画）。

import (
	"image"
	"image/color"
	"io"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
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

// reset 清屏时整份复位：新会话的块序从 0 重排，不继承上一会话某个序位的按压态。
func (cs *codeCards) reset() {
	if cs == nil {
		return
	}
	cs.cards = nil
}

// mdCodeCard 代码小卡：圆角底 + 顶栏（语言标签 / 复制钮）+ hairline + 等宽正文。
//
// 正文先录后放：卡宽要等正文与顶栏都量完才知道——短代码配长语言名时，卡得按顶栏
// 撑开，不然标签会被挤掉。
func mdCodeCard(gtx layout.Context, th *material.Theme, b mdBlock, rs *rowSel, k int, off image.Point, cc *codeCard) layout.Dimensions {
	inset := gtx.Dp(mdCodeInsetDp)

	// 正文（内衬已含在尺寸里；行选几何的原点也随内衬走）。
	s := material.Body2(th, mdTabbed(b.text))
	s.Font = codeFont()
	s.TextSize = th.TextSize * 13.0 / 16.0
	s.State = rs.sel(k)
	bodyRec := op.Record(gtx.Ops)
	body := layout.UniformInset(mdCodeInsetDp).Layout(gtx, s.Layout)
	txt := bodyRec.Stop()

	icon := gtx.Dp(mdCodeIconDp)
	hit := gtx.Dp(mdCodeIconDp + 2*mdCodeHitDp)
	gap := gtx.Dp(mdCodeGapDp)

	// 语言标签：宽度上限 = 正文宽减去复制钮那一侧，标签再长也只会截断，不会把卡撑破。
	var langOps op.CallOp
	lang := strings.TrimSpace(b.lang)
	langW, langH := 0, 0
	if lang != "" {
		l := material.Caption(th, lang)
		l.Color = tok().textMuted
		l.MaxLines, l.Truncator = 1, "…"
		lg := gtx
		lg.Constraints.Max.X = max(body.Size.X-2*inset-gap-hit, gtx.Dp(24))
		rec := op.Record(gtx.Ops)
		d := l.Layout(lg)
		langOps = rec.Stop()
		langW, langH = d.Size.X, d.Size.Y
	}

	// 没有交互态又没有语言：这条顶栏只是空白，不如不画（公式排不出来时的源码回落卡）。
	hasHead := cc != nil || lang != ""
	headH, divH := 0, 0
	if hasHead {
		headH = max(gtx.Dp(mdCodeHeadDp), hit, langH+gtx.Dp(8))
		divH = max(gtx.Dp(1), 1)
	}
	cardW := max(body.Size.X, 2*inset+langW+gap+hit)
	cardH := headH + divH + body.Size.Y

	st := clip.UniformRRect(image.Rectangle{Max: image.Pt(cardW, cardH)}, gtx.Dp(radiusDp)).Push(gtx.Ops)
	paint.Fill(gtx.Ops, tok().cardTool)
	st.Pop()

	if hasHead {
		paint.FillShape(gtx.Ops, tok().cardLine, clip.Rect(image.Rectangle{
			Min: image.Pt(inset, headH),
			Max: image.Pt(cardW-inset, headH+divH),
		}).Op())
		if lang != "" {
			lp := op.Offset(image.Pt(inset, (headH-langH)/2)).Push(gtx.Ops)
			langOps.Add(gtx.Ops)
			lp.Pop()
		}
	}

	// 行选：正文原点在顶栏与分隔线之下，高亮与几何都从这里起算。
	textOff := image.Pt(inset, headH+divH+inset)
	if rs != nil {
		rs.note(k, off.Add(textOff))
		rs.paint(gtx, k, textOff)
	}

	if cc != nil {
		btnRect := image.Rect(cardW-inset-hit, (headH-hit)/2, cardW-inset, (headH-hit)/2+hit)
		cc.hit = btnRect.Sub(textOff)
		if cc.btn.Clicked(gtx) {
			cc.tap(gtx, b.text)
		}
		bt := op.Offset(btnRect.Min).Push(gtx.Ops)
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

	bp := op.Offset(image.Pt(0, headH+divH)).Push(gtx.Ops)
	txt.Add(gtx.Ops)
	bp.Pop()

	return layout.Dimensions{Size: image.Pt(cardW, cardH)}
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
