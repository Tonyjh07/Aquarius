package uigui

// waitband.go 主窗等待条（TASKUI）：模型正阻塞在 job_run / job_wait 上时，在状态行与
// 输入栏之间常驻的一排操作（不随转写滚动，收起态为球时不显示）。
//
// 每行 = 状态点 + 「等待任务 j12 · 0:18」+ 命令预览 + 「转后台 / 停止」两枚文字按钮；
// 最多两行，更多折成一行「还有 N 个等待任务」（点它打开任务面板）。整行（按钮之外）
// 可点 = 展开对应工具卡并滚过去。按会话隔离：只显示当前焦点会话的等待任务；已转后台
// 的任务行标「已后台」，按钮换成「不等待」（仍走 Detach，只解除等待、不杀进程）。
//
// 数据源是工具层的等待上报（NoteJobWait），覆盖脚本里嵌套调用的 job_run / job_wait；
// 动作复用面板的 detachJobID / killJobID（同一套错误回执）。

import (
	"image"
	"image/color"
	"sort"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// waitRowDp 等待条单行高（dp）：比待发条稍高，够放文字按钮更好点。
	waitRowDp = 30
	// waitMaxRows 最多铺几行；多出来的折成一行计数。
	waitMaxRows = 2
	// waitGapDp 等待条底与相隔区域之间的缝（dp）。
	waitGapDp = 4
)

// jobWaitEntry 一条正在阻塞等待的任务（按工具调用 ID 登记）。
type jobWaitEntry struct {
	session   conversation.ID
	callID    tool.CallID
	job       port.Job
	started   time.Time // 行内「已等待多久」的起点（任务 StartedAt 优先）
	busyMode  string    // 点击后的短暂「处理中」：detach / stop
	busyUntil time.Time
}

// waitCtl 等待条一行的点击件（按调用 ID 缓存：行序随快照变，不能按下标挂）。
type waitCtl struct {
	row    widget.Clickable
	detach widget.Clickable
	stop   widget.Clickable
}

// NoteJobWait 工具层报告阻塞等待开始/结束（TASKUI）：投到事件循环更新等待条。
func (u *UI) NoteJobWait(session conversation.ID, callID tool.CallID, j port.Job, waiting bool) {
	u.post(jobWaitMsg{session: session, callID: callID, job: j, waiting: waiting})
}

// applyJobWait 处理等待上报（事件循环 goroutine）。
func (u *UI) applyJobWait(m jobWaitMsg) {
	if !m.waiting {
		delete(u.jobWait, m.callID)
		delete(u.waitCtls, m.callID)
		u.invalidate()
		return
	}
	if m.callID == "" {
		return
	}
	if u.jobWait == nil {
		u.jobWait = map[tool.CallID]jobWaitEntry{}
	}
	e := u.jobWait[m.callID]
	started := m.job.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	e.session, e.callID, e.job, e.started = m.session, m.callID, m.job, started
	u.jobWait[m.callID] = e
	u.invalidate()
}

// waitCtlFor 一行的点击件 get-or-create。
func (u *UI) waitCtlFor(callID tool.CallID) *waitCtl {
	if u.waitCtls == nil {
		u.waitCtls = map[tool.CallID]*waitCtl{}
	}
	c := u.waitCtls[callID]
	if c == nil {
		c = &waitCtl{}
		u.waitCtls[callID] = c
	}
	return c
}

// waitEntries 当前焦点会话的等待任务（按开始时间升序；同时用面板快照刷新任务态，
// 让「已后台」与任务列表保持一致）。
func (u *UI) waitEntries() []jobWaitEntry {
	if len(u.jobWait) == 0 || u.opts.Jobs == nil {
		return nil
	}
	focus := u.m.focusSession
	out := make([]jobWaitEntry, 0, len(u.jobWait))
	for _, e := range u.jobWait {
		if focus != "" && e.session != "" && e.session != focus {
			continue
		}
		for _, j := range u.jpanel.jobs {
			if j.ID == e.job.ID {
				e.job = j
				break
			}
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].started.Equal(out[j].started) {
			return out[i].started.Before(out[j].started)
		}
		return out[i].callID < out[j].callID
	})
	return out
}

// waitBandPx 等待条占高（px）；没有等待任务 = 0（布局与没有等待条时一致）。
func (u *UI) waitBandPx(gtx layout.Context) int {
	if u.collapsed {
		return 0
	}
	n := len(u.waitEntries())
	if n == 0 {
		return 0
	}
	rows := n
	if rows > waitMaxRows {
		rows = waitMaxRows + 1 // 多出一行「还有 N 个」
	}
	return rows*gtx.Dp(waitRowDp) + gtx.Dp(waitGapDp)
}

// waitBand 画等待条（y 原点 = 本带左上；透明度跟随转写区揭示进度）。
func (u *UI) waitBand(gtx layout.Context, w, absY int) {
	entries := u.waitEntries()
	if len(entries) == 0 {
		return
	}
	_, msgP := u.expandProgress()
	if msgP < 0.01 {
		return
	}
	if msgP < 1 {
		defer paint.PushOpacity(gtx.Ops, float32(msgP)).Pop()
	}
	margin := gtx.Dp(sideMarginDp)
	inner := w - 2*margin
	if inner < 60 {
		return // 极窄窗：宁可先不画，也不画成一团
	}
	rowH := gtx.Dp(waitRowDp)
	draw := entries
	hidden := 0
	if len(draw) > waitMaxRows {
		hidden = len(draw) - waitMaxRows
		draw = draw[:waitMaxRows]
	}
	for i, e := range draw {
		u.waitRow(gtx, margin, i*rowH, inner, rowH, e, absY, gtx.Now)
	}
	if hidden > 0 {
		u.waitMoreRow(gtx, margin, len(draw)*rowH, inner, rowH, hidden)
	}
}

// waitRow 一行等待任务：底板 + 左侧可点主体 + 右侧两枚文字按钮。
func (u *UI) waitRow(gtx layout.Context, x, y, rowW, rowH int, e jobWaitEntry, absY int, now time.Time) {
	ctl := u.waitCtlFor(e.callID)
	rowRect := image.Rect(x, y, x+rowW, y+rowH-2)
	paint.FillShape(gtx.Ops, tok().pillBg, clip.UniformRRect(rowRect, (rowH-2)/2).Op(gtx.Ops))
	u.record(rowRect.Add(image.Pt(0, absY)), (rowH-2)/2, tok().pillBg, image.Rectangle{Max: u.frameSize})

	busy := now.Before(e.busyUntil)
	detachLabel := i18n.T("ui.jobs.detach")
	if e.job.Detached {
		detachLabel = i18n.T("ui.jobs.wait_unwait")
	}
	if busy && e.busyMode == "detach" {
		detachLabel = i18n.T("ui.jobs.wait_busy")
	}
	stopLabel := i18n.T("ui.jobs.stop")
	if busy && e.busyMode == "stop" {
		stopLabel = i18n.T("ui.jobs.wait_busy")
	}
	btnPad := gtx.Dp(8)
	detachW := measureLabel(gtx, material.Caption(u.th, detachLabel)) + btnPad
	stopW := measureLabel(gtx, material.Caption(u.th, stopLabel)) + btnPad
	stopRect := image.Rect(rowRect.Max.X-stopW-4, rowRect.Min.Y, rowRect.Max.X-4, rowRect.Max.Y)
	detachRect := image.Rect(stopRect.Min.X-detachW, rowRect.Min.Y, stopRect.Min.X, rowRect.Max.Y)
	u.jobActionBtn(gtx, &ctl.detach, detachRect, detachLabel, waitBtnColor(busy && e.busyMode == "detach", tok().textMuted))
	u.jobActionBtn(gtx, &ctl.stop, stopRect, stopLabel, waitBtnColor(busy && e.busyMode == "stop", tok().textError))

	body := image.Rect(rowRect.Min.X, rowRect.Min.Y, detachRect.Min.X, rowRect.Max.Y)
	if body.Dx() <= 20 {
		return
	}
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(body.Size())
	off := op.Offset(body.Min).Push(gtx.Ops)
	u.waitRowBody(gtx2, ctl, e, now)
	off.Pop()
}

// waitBtnColor 按钮配色：处理中置暗，其余用原色。
func waitBtnColor(busy bool, col color.NRGBA) color.NRGBA {
	if busy {
		return tok().textDim
	}
	return col
}

// waitRowBody 行左主体：状态点 + 等待文案（含任务 ID 与已等待时长）+ 命令预览；
// 整块是点击热区（按下标回查：点它定位到对应工具卡）。
func (u *UI) waitRowBody(gtx layout.Context, ctl *waitCtl, e jobWaitEntry, now time.Time) {
	ctl.row.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		padL, padR := gtx.Dp(10), gtx.Dp(4)
		innerW := gtx.Constraints.Max.X - padL - padR
		took := jobElapsed(now.Sub(e.started))
		text := i18n.Tf("ui.jobs.wait_line", "id", e.job.ID, "took", took)
		dotCol := tok().brandColor
		if e.job.Detached {
			text = i18n.Tf("ui.jobs.wait_line_bg", "id", e.job.ID, "took", took)
			dotCol = tok().textMuted
		}
		if cmd := jobLabel(e.job.Spec); cmd != "" {
			text += " · " + cmd
		}
		dot := "● "
		dotW := measureLabel(gtx, material.Caption(u.th, dot))
		dotOff := op.Offset(image.Pt(padL, 0)).Push(gtx.Ops)
		lDot := material.Caption(u.th, dot)
		lDot.Color = dotCol
		lDot.Layout(gtx)
		dotOff.Pop()
		if innerW <= dotW {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}
		// 量宽/量高用松约束：此时 gtx 已被整行尺寸设成紧约束，直接拿它去量会让
		// clampToWidth 误以为文字总比可用宽度宽，一路缩成单个省略号。
		mgtx := gtx
		mgtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		text = clampToWidth(mgtx, u.th, text, innerW-dotW)
		lineH := measureHeight(mgtx, material.Caption(u.th, text))
		y := (gtx.Constraints.Max.Y - lineH) / 2
		if y < 0 {
			y = 0
		}
		to := op.Offset(image.Pt(padL+dotW, y)).Push(gtx.Ops)
		gtx2 := gtx
		gtx2.Constraints = layout.Constraints{Max: image.Pt(innerW-dotW, lineH)}
		l := material.Caption(u.th, text)
		l.Color = tok().popText
		l.MaxLines = 1
		d := l.Layout(gtx2)
		to.Pop()
		h := d.Size.Y
		if h < lineH {
			h = lineH
		}
		return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, h)}
	})
}

// waitMoreRow 「还有 N 个等待任务」一行：整行可点 = 打开任务面板。
func (u *UI) waitMoreRow(gtx layout.Context, x, y, rowW, rowH, hidden int) {
	gtx2 := gtx
	gtx2.Constraints = layout.Exact(image.Pt(rowW, rowH))
	off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
	u.waitMoreBtn.Layout(gtx2, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			l := material.Caption(u.th, i18n.Tf("ui.jobs.wait_more", "n", hidden))
			l.Color = tok().textMuted
			return l.Layout(gtx)
		})
	})
	off.Pop()
}

// waitClicks 等待条的点击（updateClicks 调用）：转后台/不等待、停止、整行定位、
// 以及「还有 N 个」打开任务面板。按钮点击后短暂置「处理中」，重复点击忽略。
func (u *UI) waitClicks(gtx layout.Context) {
	entries := u.waitEntries()
	now := gtx.Now
	for _, e := range entries {
		ctl := u.waitCtls[e.callID]
		if ctl == nil {
			continue
		}
		busy := now.Before(e.busyUntil)
		if ctl.detach.Clicked(gtx) {
			if busy && e.busyMode == "detach" {
				continue
			}
			u.markWaitBusy(e.callID, "detach", now.Add(jobStopGrace))
			u.detachJobID(e.job.ID)
			return
		}
		if ctl.stop.Clicked(gtx) {
			if busy && e.busyMode == "stop" {
				continue
			}
			u.markWaitBusy(e.callID, "stop", now.Add(jobStopGrace))
			u.killJobID(e.job.ID)
			return
		}
		if ctl.row.Clicked(gtx) {
			if u.locateChip(e.callID, e.job.ID) {
				return
			}
			return
		}
	}
	if len(entries) > waitMaxRows && u.waitMoreBtn.Clicked(gtx) {
		u.jpanel.open = true
		u.jobsDirty.Store(true)
		u.invalidate()
	}
}

// markWaitBusy 记下某行的短暂「处理中」状态（事件循环 goroutine）。
func (u *UI) markWaitBusy(callID tool.CallID, mode string, until time.Time) {
	e, ok := u.jobWait[callID]
	if !ok {
		return
	}
	e.busyMode, e.busyUntil = mode, until
	u.jobWait[callID] = e
	u.invalidate()
}

// locateChip 展开对应工具卡并滚到它：优先按调用 ID 认块，退而按任务 ID。
func (u *UI) locateChip(callID tool.CallID, jobID port.JobID) bool {
	bi := -1
	for i, b := range u.m.blocks {
		c := b.chip
		if b.kind != blockTool || c == nil {
			continue
		}
		if callID != "" && c.id == callID {
			bi = i
			break
		}
		if jobID != "" && c.jobID == jobID {
			bi = i
			break
		}
	}
	if bi < 0 {
		return false
	}
	u.openChipBlock(bi)
	return true
}

// openChipBlock 展开第 bi 块工具卡并滚进视野（用上一帧记录的块偏移；没有记录时
// 只展开，等下一次定位）。
func (u *UI) openChipBlock(bi int) {
	if u.chipOpen == nil {
		u.chipOpen = map[int]bool{}
	}
	u.chipOpen[bi] = true
	if bi >= 0 && bi < len(u.blockOff) && u.blockOff[bi] >= 0 {
		target := u.blockOff[bi] - u.transH/3
		if target < 0 {
			target = 0
		}
		u.scrollPx = target
		u.followTail = false
		u.snapScroll()
	}
	u.invalidate()
}
