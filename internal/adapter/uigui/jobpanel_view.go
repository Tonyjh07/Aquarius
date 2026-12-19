package uigui

// jobpanel_view.go 任务面板的绘制与点击（P4-6）：状态行入口 chip、面板本体、行与日志块。
//
// 全部画在窗口坐标系里（面板是浮层，锚在入口 chip 上方）——与补全浮层同一套：popCard
// 登记形状、行/钮在 layout 里登记命中区，点击在下一帧的 updateClicks 里按行下标回查。

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// jobPanelGeom 面板几何（窗口坐标）：卡、标题行、各行、日志块、底注。
type jobPanelGeom struct {
	card image.Rectangle
	head image.Rectangle
	rows []image.Rectangle
	log  image.Rectangle // 空 = 没有展开项
	foot image.Rectangle
}

// jobChip 入口 chip（状态行左端）：有在跑的活（或面板开着）才出现。
// 文本自带条数与时长，点它是开/收面板（点击在 updateClicks 里处理）。
func (u *UI) jobChip(gtx layout.Context, w, h, absY int) {
	u.jpanel.chipWin = image.Rectangle{}
	txt := u.jobChipText(gtx.Now)
	if txt == "" || w <= 0 {
		return
	}
	padX, chipH := gtx.Dp(statusPadXDp), gtx.Dp(statusChipDp)
	probe := material.Caption(u.th, txt)
	probe.MaxLines = 1
	wpx := measureLabel(gtx, probe)
	if maxW := w - 2*gtx.Dp(sideMarginDp) - 2*padX; wpx > maxW {
		wpx = maxW
	}
	if wpx <= 0 {
		return
	}
	x := gtx.Dp(sideMarginDp)
	box := image.Rect(x, (h-chipH)/2, x+wpx+2*padX, (h-chipH)/2+chipH)
	win := box.Add(image.Pt(0, absY))
	u.jpanel.chipWin = win
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(box.Size())
	off := op.Offset(box.Min).Push(gtx.Ops)
	u.jobBtn.Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
		st := clip.UniformRRect(image.Rectangle{Max: box.Size()}, chipH/2).Push(gtx.Ops)
		paint.Fill(gtx.Ops, tok().pillBg)
		st.Pop()
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(wpx, chipH)}
			l := material.Caption(u.th, txt)
			l.Color = tok().textMuted
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	})
	off.Pop()
	u.record(win, chipH/2, tok().pillBg, image.Rectangle{Max: u.frameSize})
}

// jobPanel 画面板（窗口坐标）：标题行 → 行表 → 日志块 → 底注。行表在这里定稿（点击按
// 这一份下标回查），空表直接不出面板。
func (u *UI) jobPanel(gtx layout.Context) {
	st := &u.jpanel
	st.rows = st.rows[:0]
	if !st.open || !u.panelAvailable() || u.collapsed {
		return
	}
	rows, more := u.jobRows()
	st.rows = append(st.rows, rows...)
	if len(rows) == 0 {
		return
	}
	// 有行带「定位」时面板相应加宽：不加会把行内右侧的元信息挤掉（pid 之后直接成省略号）。
	hasLocate := false
	for _, row := range rows {
		if !row.deleg && u.jobCallBlock(row.id) >= 0 {
			hasLocate = true
			break
		}
	}
	lay := u.jobPanelGeom(gtx, len(rows), st.sel != "", hasLocate)
	u.popCard(gtx, lay.card, gtx.Dp(popRadiusDp), lay.card)
	u.jobPanelHead(gtx, lay.head)
	for i, row := range rows {
		u.jobPanelRow(gtx, i, row, lay.rows[i])
	}
	if !lay.log.Empty() {
		u.jobPanelLog(gtx, lay.log)
	}
	u.jobPanelFoot(gtx, lay.foot, more)
}

// jobPanelGeom 面板几何：卡在入口 chip 上方、左缘对齐 chip；窗顶放不下就整体下移。
// 宽按可用窗宽夹取；行数与日志块的有无决定卡高。
func (u *UI) jobPanelGeom(gtx layout.Context, n int, hasLog, hasLocate bool) jobPanelGeom {
	pad, rowH := gtx.Dp(jobPadDp), gtx.Dp(jobRowDp)
	headH, footH := gtx.Dp(jobHeadDp), gtx.Dp(jobFootDp)
	logH, gap := 0, 0
	if hasLog {
		logH, gap = gtx.Dp(jobLogDp), 2 // gap 是行表与日志块之间的那道缝，也是几何的一部分
	}
	h := 2*pad + headH + n*rowH + gap + logH + footH
	w := gtx.Dp(jobCardDp)
	if hasLocate {
		w += measureLabel(gtx, material.Caption(u.th, i18n.T("ui.jobs.locate"))) + gtx.Dp(10)
	}
	if lim := u.frameSize.X - 2*gtx.Dp(sideMarginDp); w > lim {
		w = lim
	}
	if w <= 0 {
		w = gtx.Dp(jobRowDp) * 2
	}
	left := gtx.Dp(sideMarginDp)
	bottom := u.frameSize.Y
	if !u.jpanel.chipWin.Empty() {
		bottom = u.jpanel.chipWin.Min.Y - gtx.Dp(complAnchorGapDp)
	}
	card := image.Rect(left, bottom-h, left+w, bottom)
	if card.Min.Y < 0 { // 卡顶越过窗顶：整体下移（宁可压住 chip 也不出窗）
		card = card.Add(image.Pt(0, -card.Min.Y))
	}
	head := image.Rect(card.Min.X+pad, card.Min.Y+pad, card.Max.X-pad, card.Min.Y+pad+headH)
	rows := make([]image.Rectangle, n)
	y := head.Max.Y
	for i := range rows {
		rows[i] = image.Rect(head.Min.X, y, head.Max.X, y+rowH)
		y += rowH
	}
	var logRect image.Rectangle
	if hasLog {
		logRect = image.Rect(head.Min.X, y+2, head.Max.X, y+logH)
	}
	foot := image.Rect(head.Min.X, card.Max.Y-pad-footH, head.Max.X, card.Max.Y-pad)
	return jobPanelGeom{card: card, head: head, rows: rows, log: logRect, foot: foot}
}

// jobPanelHead 标题行：左「任务」，右总条数。
func (u *UI) jobPanelHead(gtx layout.Context, r image.Rectangle) {
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(r.Size())
	off := op.Offset(r.Min).Push(gtx.Ops)
	layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx2,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			l := material.Caption(u.th, i18n.T("ui.jobs.title"))
			l.Color = tok().popDim
			return l.Layout(gtx)
		}),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			l := material.Caption(u.th, i18n.Tf("ui.jobs.count", "n", len(u.jpanel.jobs)+len(u.jpanel.runs)))
			l.Color = tok().popDim
			return l.Layout(gtx)
		}),
	)
	off.Pop()
}

// jobPanelRow 一行：主体可点（展开/收回日志），运行中的行右侧带「停止」。
// 两个命中区不重叠——停止钮那一段从主体里让出来，否则一次点击会同时算作两个动作。
func (u *UI) jobPanelRow(gtx layout.Context, i int, row jobRow, r image.Rectangle) {
	st := &u.jpanel
	stopLabel := i18n.T("ui.jobs.stop")
	detachLabel := i18n.T("ui.jobs.detach")
	stopW, detachW := 0, 0
	if row.running {
		stopW = measureLabel(gtx, material.Caption(u.th, stopLabel)) + gtx.Dp(10)
	}
	showDetach := row.running && !row.deleg && !row.detached
	if showDetach {
		detachW = measureLabel(gtx, material.Caption(u.th, detachLabel)) + gtx.Dp(10)
	}
	locateLabel := i18n.T("ui.jobs.locate")
	showLocate := !row.deleg && u.jobCallBlock(row.id) >= 0
	locateW := 0
	if showLocate {
		locateW = measureLabel(gtx, material.Caption(u.th, locateLabel)) + gtx.Dp(10)
	}
	actionsW := stopW + detachW + locateW
	body := image.Rect(0, 0, r.Dx()-actionsW, r.Dy())
	gtxBody := gtx
	gtxBody.Constraints = layout.Exact(body.Size())
	off := op.Offset(r.Min).Push(gtx.Ops)
	st.rowClick(i).Layout(gtxBody, func(gtx layout.Context) layout.Dimensions {
		if st.sel == row.key {
			stBg := clip.UniformRRect(image.Rectangle{Max: body.Size()}, gtx.Dp(6)).Push(gtx.Ops)
			paint.Fill(gtx.Ops, tok().popSel)
			stBg.Pop()
		}
		return layout.Inset{Top: unit.Dp(1), Bottom: unit.Dp(1), Left: unit.Dp(4), Right: unit.Dp(4)}.
			Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return jobRowLines(gtx, u.th, row)
			})
	})
	off.Pop()
	x := r.Max.X - actionsW
	if locateW > 0 {
		rect := image.Rect(x, r.Min.Y, x+locateW, r.Max.Y)
		u.jobActionBtn(gtx, st.locateClick(i), rect, locateLabel, tok().textMuted)
		x += locateW
	}
	if showDetach {
		rect := image.Rect(x, r.Min.Y, x+detachW, r.Max.Y)
		u.jobActionBtn(gtx, st.detachClick(i), rect, detachLabel, tok().textMuted)
		x += detachW
	}
	if row.running {
		rect := image.Rect(x, r.Min.Y, x+stopW, r.Max.Y)
		u.jobActionBtn(gtx, st.stopClick(i), rect, stopLabel, tok().textError)
	}
}

// jobActionBtn 行右端的操作小字钮（整块可点）。
func (u *UI) jobActionBtn(gtx layout.Context, cl *widget.Clickable, r image.Rectangle, label string, col color.NRGBA) {
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(r.Size())
	off := op.Offset(r.Min).Push(gtx.Ops)
	cl.Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			l := material.Caption(u.th, label)
			l.Color = col
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	})
	off.Pop()
}

// jobRowLines 两行内容：标题 + 状态（右）；元信息（任务/委派、pid/代理、起始时刻、
// 运行中再挂已运行多久）。
func jobRowLines(gtx layout.Context, th *material.Theme, row jobRow) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					l := material.Label(th, paperNoteSp(th), row.title)
					l.Color = tok().popText
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				// 标题与状态之间留一道缝：标题按可用宽裁切（Gio 的 MaxLines 不加省略号），
				// 紧贴着排会让「…」和状态词连成一个词。
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					l := material.Caption(th, jobStateText(row.state))
					l.Color = jobStateColor(row.state)
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			meta := row.meta
			if row.running {
				meta += i18n.Tf("ui.jobs.elapsed", "took", jobElapsed(gtx.Now.Sub(row.started)))
			}
			gtx.Constraints.Min.Y = 0
			l := material.Caption(th, meta)
			l.Color = tok().popDim
			l.MaxLines = 1
			return l.Layout(gtx)
		}),
	)
}

// jobPanelLog 展开项的日志块：一句头（展开的是哪一条）+ 至多 jobLogTail 行正文。
// 委派没有运行日志，这里给一句说明而不是空白——空白会被读成「还没输出」。
func (u *UI) jobPanelLog(gtx layout.Context, r image.Rectangle) {
	rr := clip.UniformRRect(r, gtx.Dp(6)).Push(gtx.Ops)
	paint.Fill(gtx.Ops, tok().cardTool)
	rr.Pop()
	pad := gtx.Dp(6)
	head, body := u.jobLogText()
	off := op.Offset(image.Pt(r.Min.X+pad, r.Min.Y+pad)).Push(gtx.Ops)
	gtx2 := gtx
	gtx2.Constraints = layout.Constraints{Max: image.Pt(r.Dx()-2*pad, r.Dy()-2*pad)}
	lh := material.Caption(u.th, head)
	lh.Color = tok().popDim
	lh.MaxLines = 1
	headDims := lh.Layout(gtx2)
	off.Pop()

	y := r.Min.Y + pad + headDims.Size.Y + gtx.Dp(2)
	lineH := gtx.Dp(jobLogLineDp)
	width := r.Dx() - 2*pad
	for i, line := range body {
		if i >= jobLogTail || y+lineH > r.Max.Y-pad {
			break
		}
		lo := op.Offset(image.Pt(r.Min.X+pad, y)).Push(gtx.Ops)
		gtx3 := gtx
		gtx3.Constraints = layout.Constraints{Max: image.Pt(width, lineH)}
		l := material.Caption(u.th, line)
		l.Color = tok().popDim
		l.MaxLines = 1
		l.Layout(gtx3)
		lo.Pop()
		y += lineH
	}
}

// jobLogText 日志块的标题与正文行：委派 / 读失败 / 空日志各有一句说明，
// 正常日志取尾部几行（最多 jobLogTail 行，再多也不往卡里塞）。
func (u *UI) jobLogText() (string, []string) {
	st := &u.jpanel
	row := u.selectedJobRow()
	title := ""
	if row != nil {
		title = row.title
	}
	head := i18n.Tf("ui.jobs.log_head", "title", title)
	if row != nil && row.deleg {
		return head, []string{i18n.T("ui.jobs.no_log")}
	}
	// 跟随器已跟踪该任务时用它的输出缓存（工具卡与面板同一份，实时/终态都定稿一致）；
	// 否则回落面板自己那份一次性的日志快照。
	if out := u.selectedJobOut(); out != nil && (out.hasJob || out.missing) {
		if out.logErr && strings.TrimSpace(out.text) == "" {
			return head, []string{i18n.T("ui.jobs.log_failed")}
		}
		if strings.TrimSpace(out.text) == "" {
			return head, []string{i18n.T("ui.jobs.log_empty")}
		}
		lines := jobOutLines(out.text)
		if len(lines) > jobLogTail {
			lines = lines[len(lines)-jobLogTail:]
		}
		return head, lines
	}
	switch {
	case st.logFailed:
		return head, []string{i18n.T("ui.jobs.log_failed")}
	case strings.TrimSpace(st.logText) == "":
		return head, []string{i18n.T("ui.jobs.log_empty")}
	}
	s := strings.ReplaceAll(st.logText, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\t", "    ")
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > jobLogTail {
		lines = lines[len(lines)-jobLogTail:]
	}
	return head, lines
}

// selectedJobOut 面板当前展开任务对应的输出缓存（未展开/未跟踪 = nil）。
func (u *UI) selectedJobOut() *jobOutState {
	sel := u.jpanel.sel
	if !strings.HasPrefix(sel, "j:") {
		return nil
	}
	return u.jobOuts[port.JobID(strings.TrimPrefix(sel, "j:"))]
}

// selectedJobRow 展开项的当前行（快照换了一轮之后行可能已经不在了 → nil）。
func (u *UI) selectedJobRow() *jobRow {
	st := &u.jpanel
	for i := range st.rows {
		if st.rows[i].key == st.sel {
			return &st.rows[i]
		}
	}
	return nil
}

// jobPanelFoot 底注：还有多少条没列出；没有折叠就给一句操作说明。
func (u *UI) jobPanelFoot(gtx layout.Context, r image.Rectangle, more int) {
	txt := i18n.T("ui.jobs.hint")
	if more > 0 {
		txt = i18n.Tf("ui.jobs.more", "n", more)
	}
	off := op.Offset(r.Min).Push(gtx.Ops)
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(r.Size())
	l := material.Caption(u.th, txt)
	l.Color = tok().popDim
	l.MaxLines = 1
	l.Layout(gtx2)
	off.Pop()
}
