package uigui

// modepick.go 输入栏的运行旋钮（MODE-2）：一枚 chip + 一块两段刻度的面板。
//
// 为什么改成刻度：字母 chip 要记（A/B/C 本身没有含义，用户不看文档不知道哪档做什么），
// 而档位是离散的「用力程度」——刻度的位置、两端的档名、当前点的颜色都是自解释的。
// 面板里放三段：工作模式（本会话）、推理强度（全局）、权限（全局）。
//
// 权限那段与另两段有意不同（D376）：不画节点之间的连线，只留五个点——连线把「连续可调」
// 的滑轨语义画了出来，而权限是离散档位切换、误触一次就是全局写盘。点档仍走同一条安全门：
// 进 full-access 照旧弹确认卡（D375），不因为换了入口就免掉。

import (
	"image"
	"image/color"
	"math"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// 面板几何（dp）：卡宽要容下四个英文档名（minimal…high）与右上角当前值。
const (
	knobChipWDp   unit.Dp = 26 // chip 宽：装三行横条（最长 16dp），比方 chip 宽 4dp
	knobChipHDp   unit.Dp = 22
	knobChipGapDp unit.Dp = 8
	knobBarDp     unit.Dp = 3  // 横条粗
	knobBarGapDp  unit.Dp = 3  // 条间距
	knobBarMaxDp  unit.Dp = 16 // 满档长度
	knobCardDp    unit.Dp = 300
	knobPadDp     unit.Dp = 14
	knobTitleDp   unit.Dp = 20
	knobTrackDp   unit.Dp = 24
	knobLabelDp   unit.Dp = 18
	knobSectGapDp unit.Dp = 18
	knobFootDp    unit.Dp = 26 // 卡底一行：作用域说明 + 右侧「恢复默认」
	knobDotDp     unit.Dp = 10
)

// modeTiers 三档代号（顺序即刻度顺序；与 app 侧 modeStrict/modeStandard/modeProactive 一致）。
var modeTiers = []string{"A", "B", "C"}

// effortTiers 推理强度四档（顺序即刻度顺序；空串 = 未设，不占刻度，见「恢复默认」）。
var effortTiers = []string{"minimal", "low", "medium", "high"}

// currentMode 当前档位（状态快照未就绪 = B，与装配侧默认档一致）。
func (u *UI) currentMode() string {
	if u.opts.Status != nil {
		if m := u.opts.Status().Mode; m != "" {
			return m
		}
	}
	return "B"
}

// modeEnabled 本会话是否启用了工作档位：未启用时 chip 不画模式条、面板不画工作模式段、
// 底部说明也不提模式。状态数据源为零值（无头测试）时按启用处理。
func (u *UI) modeEnabled() bool {
	if u.opts.Status == nil {
		return true
	}
	return u.opts.Status().ModeEnabled
}

// currentEffort 当前推理强度（空串 = 模型默认）。
func (u *UI) currentEffort() string {
	if u.opts.Status != nil {
		return u.opts.Status().Effort
	}
	return ""
}

// modeIndex 当前档在刻度上的下标。
func (u *UI) modeIndex() int {
	cur := u.currentMode()
	for i, t := range modeTiers {
		if t == cur {
			return i
		}
	}
	return 1
}

// effortIndex 当前强度在刻度上的下标；-1 = 未设（刻度上无选中点）。
func (u *UI) effortIndex() int {
	cur := u.currentEffort()
	for i, t := range effortTiers {
		if t == cur {
			return i
		}
	}
	return -1
}

// permIndex 当前权限档在档位表里的下标；-1 = 快照未就绪（这一行只留底轨）。
func (u *UI) permIndex() int {
	cur := u.currentPermLevel()
	for i, lv := range permLevels {
		if lv == cur {
			return i
		}
	}
	return -1
}

// knobBarLen 第 idx 档的条长（满档 = max）：一档占满档的一个等分，末档正好到 max。
// idx < 0（如强度未设）返回 0——只剩底轨，与最低档的一小截区分开。
func knobBarLen(idx, count, max int) int {
	if idx < 0 || count <= 0 || max <= 0 {
		return 0
	}
	if idx >= count-1 {
		return max
	}
	return int(math.Round(float64(idx+1) * float64(max) / float64(count)))
}

// knobSection 一段刻度的三行矩形（输入栏局部坐标）。
type knobSection struct {
	title image.Rectangle // 标题行：左标题、右当前值
	track image.Rectangle // 点的分布带（首点到末点，左右各留半个点）
	label image.Rectangle // 档名行
}

// knobLayout 面板的整体几何。
type knobLayout struct {
	card   image.Rectangle
	mode   knobSection
	effort knobSection
	perm   knobSection
	foot   image.Rectangle // 卡底：左说明、右「恢复默认」
}

// knobPanelLayout 面板几何：卡在 chip 上方、左缘对齐 chip；窗顶放不下时整体下移。
// 抽出来是为了可测——浮层不可见时没有控件能反推位置，几何错只能靠断言拿住。
// modeOn=false（本会话未启用工作档位）时不排工作模式段，卡高随之少一段。
func knobPanelLayout(gtx layout.Context, chip image.Rectangle, minTop, maxRight int, modeOn bool) knobLayout {
	pad := gtx.Dp(knobPadDp)
	titleH, trackH, labelH := gtx.Dp(knobTitleDp), gtx.Dp(knobTrackDp), gtx.Dp(knobLabelDp)
	sectH := titleH + trackH + labelH
	cardW := gtx.Dp(knobCardDp)
	// 窄窗：卡右缘不越过窗口；再窄就按最小可用宽（档名会挤，但不越窗）。
	if maxRight > 0 {
		if lim := maxRight - chip.Min.X - gtx.Dp(8); cardW > lim {
			cardW = lim
		}
	}
	if floor := gtx.Dp(knobCardDp) * 3 / 5; cardW < floor {
		cardW = floor
	}
	gap := gtx.Dp(knobSectGapDp)
	sections := 2
	if modeOn {
		sections = 3
	}
	cardH := 2*pad + sections*sectH + (sections-1)*gap + gtx.Dp(knobFootDp)
	bottom := chip.Min.Y - gtx.Dp(complAnchorGapDp)
	card := image.Rect(chip.Min.X, bottom-cardH, chip.Min.X+cardW, bottom)
	if card.Min.Y < minTop { // 卡顶越过窗顶：整体下移（宁可压住胶囊也不出窗）
		card = card.Add(image.Pt(0, minTop-card.Min.Y))
	}
	half := gtx.Dp(knobDotDp) / 2
	trackX0, trackX1 := card.Min.X+pad, card.Max.X-pad

	sect := func(top int) knobSection {
		return knobSection{
			title: image.Rect(trackX0, top, trackX1, top+titleH),
			track: image.Rect(trackX0+half, top+titleH, trackX1-half, top+titleH+trackH),
			label: image.Rect(trackX0, top+titleH+trackH, trackX1, top+titleH+trackH+labelH),
		}
	}
	var modeSect knobSection
	effortTop := card.Min.Y + pad
	if modeOn {
		modeSect = sect(card.Min.Y + pad)
		effortTop = card.Min.Y + pad + sectH + gap
	}
	return knobLayout{
		card:   card,
		mode:   modeSect,
		effort: sect(effortTop),
		perm:   sect(effortTop + sectH + gap),
		foot:   image.Rect(trackX0, card.Max.Y-pad-gtx.Dp(knobFootDp), trackX1, card.Max.Y-pad),
	}
}

// knobChipSlot chip 在横排里的一格：chip + 右间隙。
func (u *UI) knobChipSlot(gtx layout.Context, expanded bool) layout.Dimensions {
	u.modeChipLocal = image.Rectangle{}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return u.modeChip(gtx, expanded) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Pt(gtx.Dp(knobChipGapDp), 0)}
		}),
	)
}

// modeChip 旋钮 chip（在胶囊内容坐标系里记下自己的位置给面板锚定）：折叠态由外层
// Flex Middle 垂直居中，展开态落在工具行首、顶距 pillToolTopDp。
func (u *UI) modeChip(gtx layout.Context, expanded bool) layout.Dimensions {
	w, h := gtx.Dp(knobChipWDp), gtx.Dp(knobChipHDp)
	y := gtx.Dp(pillToolTopDp)
	if !expanded {
		y = (gtx.Constraints.Max.Y - h) / 2
	}
	u.modeChipLocal = image.Rect(0, y, w, y+h)
	box := image.Rectangle{Max: image.Pt(w, h)}
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(box.Size())
	u.modeBtn.Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
		u.drawModeChipBox(gtx, w, h)
		return layout.Dimensions{Size: box.Size()}
	})
	return layout.Dimensions{Size: box.Size()}
}

// drawModeChipBox chip 本体：圆角面 + 三行横条。开着面板或悬停时加一圈描边。
func (u *UI) drawModeChipBox(gtx layout.Context, w, h int) {
	p := tok()
	box := image.Rectangle{Max: image.Pt(w, h)}
	radius := gtx.Dp(6)
	st := clip.UniformRRect(box, radius).Push(gtx.Ops)
	paint.Fill(gtx.Ops, p.popSel)
	st.Pop()
	if u.modePickOpen || u.cursorHitsRect(u.modeChipWin, u.cursorPos()) {
		path := clip.UniformRRect(box, radius).Path(gtx.Ops)
		paint.FillShape(gtx.Ops, p.popAccent, clip.Stroke{Path: path, Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
	}
	u.drawChipBars(gtx, box, p)
}

// drawChipBars 三行横条：工作模式 / 推理强度 / 权限各占一行，行序与面板一致。
// 长度表档位、整条纯色也表档位；底轨先铺满再盖实际长度——「未设」只剩底轨。
// 三条从左端起，长度可比，颜色分行（蓝 / 青 / 灰，最高权限转红）。
func (u *UI) drawChipBars(gtx layout.Context, box image.Rectangle, p palette) {
	type chipBar struct {
		idx, count int
		tint       []color.NRGBA
	}
	var rows []chipBar
	if u.modeEnabled() {
		rows = append(rows, chipBar{u.modeIndex(), len(modeTiers), p.modeMeter[:]})
	}
	rows = append(rows,
		chipBar{u.effortIndex(), len(effortTiers), p.meter[:]},
		chipBar{u.permIndex(), len(permLevels), p.permMeter[:]},
	)
	thick, gap := gtx.Dp(knobBarDp), gtx.Dp(knobBarGapDp)
	maxLen := gtx.Dp(knobBarMaxDp)
	if maxLen > box.Dx()-2*thick {
		maxLen = box.Dx() - 2*thick // 极窄窗的保险：条不越出 chip 面
	}
	x0 := box.Min.X + (box.Dx()-maxLen)/2
	total := len(rows)*thick + (len(rows)-1)*gap
	y0 := box.Min.Y + (box.Dy()-total)/2
	r := gtx.Dp(1)
	for i, s := range rows {
		top := y0 + i*(thick+gap)
		track := image.Rect(x0, top, x0+maxLen, top+thick)
		paint.FillShape(gtx.Ops, p.trackDim, clip.UniformRRect(track, r).Op(gtx.Ops))
		n := knobBarLen(s.idx, s.count, maxLen)
		if n <= 0 {
			continue
		}
		bar := image.Rect(x0, top, x0+n, top+thick)
		paint.FillShape(gtx.Ops, s.tint[min(s.idx, len(s.tint)-1)],
			clip.UniformRRect(bar, r).Op(gtx.Ops))
	}
}

// drawKnobPanel 画面板（输入栏局部坐标：负 y = 溢出到转写区之上）。每档一个点击槽，
// 卡以上那片登记成「点卡外收起」。
func (u *UI) drawKnobPanel(gtx layout.Context, absY int, chip image.Rectangle) {
	u.knobCardWin = image.Rectangle{}
	u.modeTrackWin, u.effortTrackWin = image.Rectangle{}, image.Rectangle{}
	u.permTrackWin = image.Rectangle{}
	if !u.modePickOpen || chip.Empty() {
		return
	}
	modeOn := u.modeEnabled()
	lay := knobPanelLayout(gtx, chip, -absY, u.frameSize.X, modeOn)
	u.knobCardWin = lay.card.Add(image.Pt(0, absY))
	u.popCard(gtx, lay.card, gtx.Dp(popRadiusDp), u.knobCardWin)
	p := tok()

	if modeOn {
		u.modeTrackWin = lay.mode.track.Add(image.Pt(0, absY))
		u.drawKnobSection(gtx, lay.mode, i18n.T("ui.knob.title_mode"),
			i18n.T("mode.tier."+lowerTier(modeTiers[u.modeIndex()])), modeTierLabels(), u.modeIndex(),
			0, p.modeMeter[:], true)
	}

	eff := i18n.T("ui.common.unset")
	if cur := u.currentEffort(); cur != "" {
		eff = i18n.T("ui.effort." + cur)
	}
	u.effortTrackWin = lay.effort.track.Add(image.Pt(0, absY))
	u.drawKnobSection(gtx, lay.effort, i18n.T("ui.knob.title_effort"), eff,
		effortTierLabels(), u.effortIndex(), len(modeTiers), p.meter[:], true)

	// 权限段不画节点连线（D376）：只留四个点。点档仍要过确认卡，见 pickLevelFromKnob。
	perm := u.currentPermLevel()
	if perm == "" {
		perm = i18n.T("ui.common.unset")
	}
	u.permTrackWin = lay.perm.track.Add(image.Pt(0, absY))
	u.drawKnobSection(gtx, lay.perm, i18n.T("ui.knob.title_perm"), perm,
		permTierLabels(), u.permIndex(), len(modeTiers)+len(effortTiers), p.permMeter[:], false)

	u.drawKnobFoot(gtx, lay.foot)

	// 卡以上那片登记成「点卡外收起」，不铺整窗——整窗会把输入栏自己的控件压在下面。
	if top := lay.card.Min.Y; top > -absY {
		outside := clip.Rect{Min: image.Pt(0, -absY), Max: image.Pt(u.frameSize.X, top)}.Push(gtx.Ops)
		event.Op(gtx.Ops, &u.modeTag)
		outside.Pop()
	}
}

// modeTierLabels 三档的展示名（刻度两端的档名）。
func modeTierLabels() []string {
	out := make([]string, len(modeTiers))
	for i, t := range modeTiers {
		out[i] = i18n.T("mode.tier." + lowerTier(t))
	}
	return out
}

// permTierLabels 权限档的短名（刻度下方的档名）。完整档名（always-ask…full-access）
// 在卡宽里五个并排会挤到截断，短名够认。
func permTierLabels() []string {
	out := make([]string, len(permLevels))
	for i, lv := range permLevels {
		out[i] = i18n.T("ui.perm.short." + lv)
	}
	return out
}

// effortTierLabels 四档强度的展示名（刻度两端的档名）：取值是协议字符串，显示走文案表。
func effortTierLabels() []string {
	out := make([]string, len(effortTiers))
	for i, t := range effortTiers {
		out[i] = i18n.T("ui.effort." + t)
	}
	return out
}

// drawKnobSection 画一段：标题行 + 轨道 + 档名行。位置由 rects 给定，本段不参与排版。
// btnBase = 这一段各档在 knobBtns 里的起始下标；line = 是否画节点之间的连线
// （权限段为 false：它是离散切换，不画滑轨语义）。
func (u *UI) drawKnobSection(gtx layout.Context, s knobSection, title, value string, labels []string, cur, btnBase int, tint []color.NRGBA, line bool) {
	u.knobTitleRow(gtx, s.title, title, value)
	u.drawKnobTrack(gtx, s.track, len(labels), cur, btnBase, tint, line)
	u.drawKnobLabels(gtx, s.label, s.track, labels)
}

// knobTitleRow 标题行：左标题（灰小字），右当前值（大字）。
func (u *UI) knobTitleRow(gtx layout.Context, r image.Rectangle, title, value string) {
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(r.Size())
	off := op.Offset(r.Min).Push(gtx.Ops)
	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx2,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			l := material.Caption(u.th, title)
			l.Color = tok().popDim
			return l.Layout(gtx)
		}),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			l := material.Body1(u.th, value)
			l.TextSize = unit.Sp(15)
			l.Color = tok().popText
			return l.Layout(gtx)
		}),
	)
	off.Pop()
}

// drawKnobTrack 轨道与刻度点：轨道底 + 已走段（按当前档着色）+ 各档圆点，并给每档铺
// 一个点击槽（Clickable 必须在 layout 里登记，命中才成立）。
// line = false 时只画点，不铺轨道底与已走段（权限段：离散切换，不画滑轨）。
func (u *UI) drawKnobTrack(gtx layout.Context, track image.Rectangle, n, cur, btnBase int, tint []color.NRGBA, line bool) {
	if n < 2 || track.Dx() <= 0 {
		return
	}
	p := tok()
	cy := track.Min.Y + track.Dy()/2
	xs := knobDots(track, n)
	if line {
		paint.FillShape(gtx.Ops, p.popEdge,
			clip.Rect{Min: image.Pt(track.Min.X, cy), Max: image.Pt(track.Max.X, cy+1)}.Op())
		if cur >= 0 {
			paint.FillShape(gtx.Ops, tint[min(cur, len(tint)-1)],
				clip.Rect{Min: image.Pt(track.Min.X, cy), Max: image.Pt(xs[cur], cy+1)}.Op())
		}
	}
	d := gtx.Dp(knobDotDp)
	for i, x := range xs {
		size, fill := d, p.popEdge
		if i == cur {
			size, fill = d+gtx.Dp(4), tint[min(i, len(tint)-1)]
			ring := image.Rect(x-size/2-2, cy-size/2-2, x-size/2+size+2, cy-size/2+size+2)
			paint.FillShape(gtx.Ops, p.popBg, clip.Ellipse{Min: ring.Min, Max: ring.Max}.Op(gtx.Ops))
		}
		box := image.Rect(x-size/2, cy-size/2, x-size/2+size, cy-size/2+size)
		paint.FillShape(gtx.Ops, fill, clip.Ellipse{Min: box.Min, Max: box.Max}.Op(gtx.Ops))
	}
	for i := 0; i < n; i++ {
		if btnBase+i >= len(u.knobBtns) { // 槽表按当前档数固定（3+4+5）
			break
		}
		x0, x1 := knobSlot(track, n, i)
		sz := image.Pt(x1-x0, track.Dy())
		gtx2 := gtx
		gtx2.Constraints = layout.Exact(sz)
		off := op.Offset(image.Pt(x0, track.Min.Y)).Push(gtx.Ops)
		u.knobBtns[btnBase+i].Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: sz}
		})
		off.Pop()
	}
}

// knobSlot 第 i 档的点击槽（局部 x 范围）：到相邻档的中点，首末两档向外多给半个点。
func knobSlot(track image.Rectangle, n, i int) (int, int) {
	xs := knobDots(track, n)
	switch {
	case i == 0:
		return track.Min.X - 6, (xs[0] + xs[1]) / 2
	case i == n-1:
		return (xs[n-2] + xs[n-1]) / 2, track.Max.X + 6
	default:
		return (xs[i-1] + xs[i]) / 2, (xs[i] + xs[i+1]) / 2
	}
}

// knobDots 各档圆心的 x（首末点落在 track 两端）。
func knobDots(track image.Rectangle, n int) []int {
	xs := make([]int, n)
	for i := range xs {
		xs[i] = track.Min.X + int(math.Round(float64(i)*float64(track.Dx())/float64(n-1)))
	}
	return xs
}

// drawKnobLabels 档名行：每个档名以对应刻度点为中轴，首尾夹在卡内。
func (u *UI) drawKnobLabels(gtx layout.Context, row, track image.Rectangle, labels []string) {
	n := len(labels)
	if n < 2 || track.Dx() <= 0 {
		return
	}
	xs := knobDots(track, n)
	for i, name := range labels {
		l := material.Caption(u.th, name)
		l.Color = tok().popDim
		l.MaxLines = 1
		w := measureLabel(gtx, l)
		left := xs[i] - w/2
		if left < row.Min.X {
			left = row.Min.X
		}
		if left+w > row.Max.X {
			left = row.Max.X - w
		}
		gtx2 := gtx
		gtx2.Constraints = layout.Constraints{Max: image.Pt(row.Dx(), row.Dy())}
		off := op.Offset(image.Pt(left, row.Min.Y)).Push(gtx.Ops)
		l.Layout(gtx2)
		off.Pop()
	}
}

// measureLabel 只量宽度、不出图：文字画进临时 op 列表，丢掉即可。
func measureLabel(gtx layout.Context, l material.LabelStyle) int {
	probe := gtx
	probe.Ops = new(op.Ops)
	probe.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	return l.Layout(probe).Size.X
}

// drawKnobFoot 卡底一行：作用域说明 + 右侧「恢复默认」（仅强度已设时）。
func (u *UI) drawKnobFoot(gtx layout.Context, r image.Rectangle) {
	u.knobNoteRow(gtx, r)
}

// knobNoteRow 卡底：左说明（作用域），右侧「恢复默认」（仅当强度已设时可见可点）。
func (u *UI) knobNoteRow(gtx layout.Context, r image.Rectangle) {
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(r.Size())
	off := op.Offset(r.Min).Push(gtx.Ops)
	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx2,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			note := i18n.T("ui.knob.note")
			if !u.modeEnabled() {
				note = i18n.T("ui.knob.note_nomode")
			}
			l := material.Caption(u.th, note)
			l.Color = tok().popDim
			l.MaxLines = 1
			return l.Layout(gtx)
		}),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if u.currentEffort() == "" {
				return layout.Dimensions{}
			}
			return u.knobResetBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				l := material.Caption(u.th, i18n.T("ui.knob.effort_default"))
				l.Color = tok().popAccent
				return l.Layout(gtx)
			})
		}),
	)
	off.Pop()
}

// knobClicks 面板的事件：点某档的槽 = 选该档；点「恢复默认」= 清空强度；点卡外收起。
func (u *UI) knobClicks(gtx layout.Context) {
	if !u.modePickOpen {
		return
	}
	if u.modeEnabled() {
		for i := range modeTiers {
			if u.knobBtns[i].Clicked(gtx) {
				u.pickMode(modeTiers[i])
				return
			}
		}
	}
	for i := range effortTiers {
		if u.knobBtns[len(modeTiers)+i].Clicked(gtx) {
			u.pickEffort(effortTiers[i])
			return
		}
	}
	permBase := len(modeTiers) + len(effortTiers)
	for i := range permLevels {
		if u.knobBtns[permBase+i].Clicked(gtx) {
			u.pickLevelFromKnob(permLevels[i])
			return
		}
	}
	if u.knobResetBtn.Clicked(gtx) && u.currentEffort() != "" {
		u.pickEffort("")
		return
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
		if !pt.In(u.knobCardWin) && !pt.In(u.modeChipWin) {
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

// pickEffort 选了强度：同上；空串 = 恢复默认。
func (u *UI) pickEffort(level string) {
	u.modePickOpen = false
	if u.opts.Efforts != nil {
		if _, err := u.opts.Efforts.SetEffort(level); err != nil {
			u.m.addErr(err.Error())
		}
		return
	}
	if level == "" {
		level = "off"
	}
	u.m.submitCommand(commandLine(uiCmdEffort, level))
}

// pickLevelFromKnob 面板里点了权限档（D376）：先收面板，再走与菜单/设置窗同一条门。
// 进 full-access 照旧弹确认卡（D375）——换了入口不免确认；取消则档位不变，面板已收起。
func (u *UI) pickLevelFromKnob(lv string) {
	u.modePickOpen = false
	if lv == "full-access" && u.currentPermLevel() != "full-access" {
		// 卡收后焦点回输入栏（面板入口，不像确认态那样回原因编辑器）。
		u.risk.after = func() { u.focusPending = true }
		u.risk.ask(func(ok bool) {
			if !ok {
				return
			}
			u.setLevelHot(lv)
		})
		return
	}
	u.setLevelHot(lv)
}

// toggleModePick chip 点击：开/收面板（确认态不弹——那时胶囊换成原因编辑器）。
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
