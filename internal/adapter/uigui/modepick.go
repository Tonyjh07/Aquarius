package uigui

// 输入栏的工作档位 chip 与三档列表（MODE-2）。
//
// 为什么要有这个入口：档位是每轮都在起作用的东西，只在 `/mode` 里可见等于藏起来了。
// chip 常驻显示当前档（一个字母），点开出 A/B/C 三行——三档是互斥的一次选择，不是
// 逐档加减，所以列三行而不是「升一档」。
//
// 与权限档列表（levelpick.go）的分工：那张卡挂在确认态、改的是**全局**权限档；这张
// 挂在输入栏、改的是**本会话**的工作档位，不写配置。两者共用同一套浮层形状与行样式。

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// 档位 chip 与列表的几何（dp）：chip 是方块（一个字母），卡宽够放「C 主动」加「当前」标。
const (
	modeChipDp     unit.Dp = 22
	modeChipGapDp  unit.Dp = 8
	modePickRowDp  unit.Dp = 28
	modePickCardDp unit.Dp = 168
	modePickPadDp  unit.Dp = 6
	modePickGapDp  unit.Dp = 2
	// modePickFootDp 卡底说明的高度：两行小字（中英文都放得下，超出按 MaxLines 截）。
	modePickFootDp unit.Dp = 30
)

// modeTiers 三档代号（顺序即列表顺序；与 app 侧 modeStrict/modeStandard/modeProactive 一致）。
var modeTiers = []string{"A", "B", "C"}

// ModeSwitcher 工作档位切换面（装配根实现）：会话内切档，不写配置。
//
// 与 LevelSwitcher 同理走热路径而不是投命令：命令只在轮次边界被取用，用户点完档位
// 到下一轮之间那段仍在跑的工具轮还会按旧档判——那正是「点了不管用」的样子。
type ModeSwitcher interface {
	// SetMode 切档并返回回执文案；error 非空 = 没切成（词表外的值、未接线）。
	SetMode(tier string) (string, error)
}

// currentMode 当前档次（状态快照未就绪 = B，与装配侧默认档一致）。
func (u *UI) currentMode() string {
	if u.opts.Status != nil {
		if m := u.opts.Status().Mode; m != "" {
			return m
		}
	}
	return "B"
}

// modeChipSlot chip 在横排里的一格：chip + 右间隙。
func (u *UI) modeChipSlot(gtx layout.Context, expanded bool) layout.Dimensions {
	u.modeChipLocal = image.Rectangle{}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.modeChip(gtx, expanded) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Dp(modeChipGapDp), 0)}
		}),
	)
}

// modeChip 档位 chip（在胶囊内容坐标系里记下自己的位置给浮层锚定）：折叠态由外层
// Flex Middle 垂直居中，展开态落在工具行首、顶距 pillToolTopDp。
//
// 画在自己的原点（0,0）上——位置由布局给定，这里只负责记边界，两套坐标不混算。
func (u *UI) modeChip(gtx layout.Context, expanded bool) layout.Dimensions {
	d := gtx.Dp(modeChipDp)
	y := gtx.Dp(pillToolTopDp)
	if !expanded {
		y = (gtx.Constraints.Max.Y - d) / 2
	}
	u.modeChipLocal = image.Rect(0, y, d, y+d)
	box := image.Rectangle{Max: image.Pt(d, d)}
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(box.Size())
	u.modeBtn.Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
		u.drawModeChipBox(gtx, d)
		return layout.Dimensions{Size: box.Size()}
	})
	return layout.Dimensions{Size: box.Size()}
}

// drawModeChipBox chip 本体：圆角面 + 字母。开着列表或光标停在上面时加一圈描边——
// 本窗没有阴影可用（ULW 位图），分层只能靠面阶与描边。
func (u *UI) drawModeChipBox(gtx layout.Context, d int) {
	p := tok()
	box := image.Rectangle{Max: image.Pt(d, d)}
	radius := gtx.Dp(6)
	st := clip.UniformRRect(box, radius).Push(gtx.Ops)
	paint.Fill(gtx.Ops, p.popSel)
	st.Pop()
	hot := u.modePickOpen || u.cursorHitsRect(u.modeChipWin, u.cursorPos())
	if hot {
		path := clip.UniformRRect(box, radius).Path(gtx.Ops)
		paint.FillShape(gtx.Ops, p.popAccent, clip.Stroke{Path: path, Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
	}
	l := material.Caption(u.th, u.currentMode())
	l.TextSize = unit.Sp(11)
	l.Color = p.popAccent
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(box.Size())
	layout.Center.Layout(gtx2, l.Layout)
}

// modePickRects 列表的几何（输入栏局部坐标）：卡在 chip 上方、左缘对齐 chip。
// 抽出来是为了可测——浮层不可见时没有控件能反推位置，几何错只能靠断言拿住。
func modePickRects(gtx layout.Context, chip image.Rectangle, minTop int) (image.Rectangle, []image.Rectangle) {
	n := len(modeTiers)
	rowH, pad, gap := gtx.Dp(modePickRowDp), gtx.Dp(modePickPadDp), gtx.Dp(modePickGapDp)
	cardW := gtx.Dp(modePickCardDp)
	footH := gtx.Dp(modePickFootDp)
	cardH := 2*pad + n*rowH + (n-1)*gap + footH
	bottom := chip.Min.Y - gtx.Dp(complAnchorGapDp)
	card := image.Rect(chip.Min.X, bottom-cardH, chip.Min.X+cardW, bottom)
	if card.Min.Y < minTop { // 越过窗顶：整体下移（宁可压住胶囊也不出窗）
		card = card.Add(image.Pt(0, minTop-card.Min.Y))
	}
	rows := make([]image.Rectangle, n)
	y := card.Min.Y + pad
	for i := range rows {
		rows[i] = image.Rect(card.Min.X+pad, y, card.Max.X-pad, y+rowH)
		y += rowH + gap
	}
	return card, rows
}

// drawModePick 画三档列表（输入栏局部坐标：负 y = 溢出到转写区之上）。光标整窗登记，
// 用来把「点在卡外」判成收起——列表是模态感的小卡，点别处还不消失会挡住输入框。
func (u *UI) drawModePick(gtx layout.Context, absY int, chip image.Rectangle) {
	u.modeRows = u.modeRows[:0]
	u.modeCardWin = image.Rectangle{}
	if !u.modePickOpen || chip.Empty() {
		return
	}
	card, rows := modePickRects(gtx, chip, -absY)
	u.modeCardWin = card.Add(image.Pt(0, absY))
	u.popCard(gtx, card, gtx.Dp(popRadiusDp), u.modeCardWin)
	cur := u.currentMode()
	for i, r := range rows {
		win := r.Add(image.Pt(0, absY))
		u.modeRows = append(u.modeRows, win)
		u.modeRow(gtx, i, r, win, cur)
	}
	pad, footH := gtx.Dp(modePickPadDp), gtx.Dp(modePickFootDp)
	fo := op.Offset(image.Pt(card.Min.X+pad, rows[len(rows)-1].Max.Y+gtx.Dp(modePickGapDp))).Push(gtx.Ops)
	l := material.Caption(u.th, i18n.T("ui.mode.note"))
	l.Color = tok().popDim
	l.MaxLines = 2
	gtx2 := gtx
	gtx2.Constraints = layout.Constraints{Max: image.Pt(card.Dx()-2*pad, footH)}
	l.Layout(gtx2)
	fo.Pop()
	// 按下登记只铺**卡以上**那片（转写区），不铺整窗：整窗会把输入栏自己的控件压在
	// 下面，点发送/附件反而先被这里吃掉。本段在输入栏局部坐标里画（原点已按 absY 下移），
	// 窗口矩形换算回局部是 y ∈ [-absY, H-absY]。
	if top := card.Min.Y; top > -absY {
		area := clip.Rect{Min: image.Pt(0, -absY), Max: image.Pt(u.frameSize.X, top)}.Push(gtx.Ops)
		event.Op(gtx.Ops, &u.modeTag)
		area.Pop()
	}
}

// modeRow 一行档位（整行可点）：字母 + 档名，当前档整行着底色并在右端标「当前」。
func (u *UI) modeRow(gtx layout.Context, i int, r, win image.Rectangle, cur string) {
	tier := modeTiers[i]
	current := tier == cur
	cl := &u.modeBtns[i]
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(r.Size())
	off := op.Offset(r.Min).Push(gtx.Ops)
	cl.Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
		if current || u.cursorHitsRect(win, u.cursorPos()) {
			st := clip.UniformRRect(image.Rectangle{Max: r.Size()}, gtx.Dp(6)).Push(gtx.Ops)
			paint.Fill(gtx.Ops, tok().popSel)
			st.Pop()
		}
		return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					l := material.Body2(u.th, tier+" "+i18n.T("mode.tier."+lowerTier(tier)))
					l.TextSize = unit.Sp(13)
					l.Color = tok().popText
					return l.Layout(gtx)
				}),
				layout.Flexed(1, layout.Spacer{}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !current {
						return layout.Dimensions{}
					}
					gtx.Constraints.Min.Y = 0
					l := material.Caption(u.th, i18n.T("ui.confirm.level_current"))
					l.Color = tok().popDim
					return l.Layout(gtx)
				}),
			)
		})
	})
	off.Pop()
}

// modePickClicks 列表的事件：点中一行即选；点在卡与 chip 之外即收起。
func (u *UI) modePickClicks(gtx layout.Context) {
	if !u.modePickOpen {
		return
	}
	for i := range u.modeBtns {
		if i < len(modeTiers) && u.modeBtns[i].Clicked(gtx) {
			u.pickMode(modeTiers[i])
			return
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &u.modeTag, Kinds: pointer.Press})
		if !ok {
			return
		}
		pe, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		pt := pe.Position.Round()
		if !pt.In(u.modeCardWin) && !pt.In(u.modeChipWin) {
			u.modePickOpen = false
			return
		}
	}
}

// pickMode 选了一档：热路径优先（不等轮末），未接线时退回命令通道。
func (u *UI) pickMode(tier string) {
	u.modePickOpen = false
	if u.opts.Modes != nil {
		if _, err := u.opts.Modes.SetMode(tier); err != nil {
			u.m.addErr(err.Error())
		}
		return
	}
	u.m.submitCommand(commandLine(uiCmdMode, tier))
}

// toggleModePick chip 点击：开/收列表（确认态不弹——那时胶囊换成原因编辑器）。
func (u *UI) toggleModePick() {
	u.modePickOpen = !u.modePickOpen && u.m.confirm == nil
}

// lowerTier "A" → "a"（i18n 键后缀）。
func lowerTier(tier string) string {
	if tier == "" {
		return "b"
	}
	if tier[0] >= 'A' && tier[0] <= 'Z' {
		return string(tier[0] + 'a' - 'A')
	}
	return tier
}
