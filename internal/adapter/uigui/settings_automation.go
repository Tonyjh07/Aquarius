package uigui

// settings_automation.go 「自动化」页的数据面动作、状态文案与只读查看弹层。
//
// 任务操作全部走 TaskAdmin（转发到 task.Service 的同一套子命令），返回文案直接进
// 行内状态行；试跑结果与运行日志放进只读查看弹层（只读、可滚动、Esc 或按钮关闭）。
// 配置两段（tasks.* / signals.*）属于全局表单，采集与写回见 settings_extras.go。

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// signalModeValues 信号模式两档（分段控件下标与此同序）。
var signalModeValues = []string{"observe", "auto"}

func signalModeLabels() []string {
	return []string{i18n.T("ui.page.auto.sig_mode_observe"), i18n.T("ui.page.auto.sig_mode_auto")}
}

// signalModeIndex 当前模式对应的分段下标（未知按 observe）。
func signalModeIndex(mode string) int {
	if mode == "auto" {
		return 1
	}
	return 0
}

// taskBtn 任务区按钮（get-or-create；key 形如 "open:<id>"）。
func (f *settingsForm) taskBtn(key string) *widget.Clickable {
	if f.taskBtns == nil {
		f.taskBtns = map[string]*widget.Clickable{}
	}
	if b := f.taskBtns[key]; b != nil {
		return b
	}
	b := new(widget.Clickable)
	f.taskBtns[key] = b
	return b
}

// setTaskStatus 写行内状态行（成功 / 错误两态）。
func (f *settingsForm) setTaskStatus(msg string, isErr bool) {
	f.taskStatus, f.taskErr = strings.TrimSpace(msg), isErr
}

// syncTaskSnapshot 现取一次任务快照（进页 / 动作后 / 「重新加载」共用）。
func (f *settingsForm) syncTaskSnapshot() {
	if f.tasksAdmin == nil {
		return
	}
	f.tasksSnap = f.tasksAdmin.Snapshot()
}

// syncSignalSnapshot 现取一次信号流水快照；失败原因落到状态行（红字）。
func (f *settingsForm) syncSignalSnapshot() {
	if f.signalsAdmin == nil {
		return
	}
	f.signalsSnap = f.signalsAdmin.Snapshot()
	if f.signalsSnap.Err != "" {
		f.sigStatus, f.sigErr = f.signalsSnap.Err, true
	} else {
		f.sigStatus, f.sigErr = "", false
	}
}

// refreshSignals 手动刷新流水（成功补一句「已刷新」，失败保留错误原因）。
func (f *settingsForm) refreshSignals() {
	f.syncSignalSnapshot()
	if f.signalsSnap.Err == "" {
		f.sigStatus, f.sigErr = i18n.T("ui.page.auto.sig_refreshed"), false
	}
}

// loadAutomationSnapshots 进入本页时各取一次（切回来会重置 loaded 标记重取）。
func (f *settingsForm) loadAutomationSnapshots() {
	if !f.tasksLoaded {
		f.syncTaskSnapshot()
		f.tasksLoaded = true
	}
	if !f.signalsLoaded {
		f.syncSignalSnapshot()
		f.signalsLoaded = true
	}
}

// autoBadge 状态徽标（文案 + 颜色）。
type autoBadge struct {
	text string
	col  color.NRGBA
}

// taskBadges 任务的状态徽标：无效 / 运行中 / 排队中 / 已暂停 / 已过期 / 已完成 / 未启用 /
// 已启用。同时成立的状态都列出来（例如已暂停 + 已过期）。
func taskBadges(e TaskEntryView) []autoBadge {
	pp := paperOf()
	var out []autoBadge
	if !e.Valid {
		return []autoBadge{{i18n.T("ui.page.auto.badge_invalid"), pp.danger}}
	}
	if e.Running {
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_running"), pp.ok})
	}
	if e.Queued {
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_queued"), pp.warn})
	}
	if e.Paused {
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_paused"), pp.warn})
	}
	if e.Expired {
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_expired"), pp.warn})
	}
	if e.Done {
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_done"), pp.text3})
	}
	switch {
	case !e.Enabled:
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_disabled"), pp.text3})
	case len(out) == 0:
		out = append(out, autoBadge{i18n.T("ui.page.auto.badge_enabled"), pp.ok})
	}
	return out
}

// taskNextText 卡片第二行的「下次触发」部分：取全部触发器里最早的下一次时刻；
// 没有定时触发时说明是信号触发还是仅手动。
func taskNextText(e TaskEntryView) string {
	var next time.Time
	hasSignal := false
	for _, tr := range e.Triggers {
		if tr.Kind == "signal" {
			hasSignal = true
		}
		if tr.Done || tr.Expired {
			continue
		}
		for _, t := range tr.Next {
			if t.IsZero() {
				continue
			}
			if next.IsZero() || t.Before(next) {
				next = t
			}
		}
	}
	if !next.IsZero() {
		return next.Local().Format("2006-01-02 15:04")
	}
	if hasSignal {
		return i18n.T("ui.page.auto.next_signal")
	}
	if len(e.Triggers) == 0 {
		return i18n.T("ui.page.auto.next_manual")
	}
	return i18n.T("ui.page.auto.next_none")
}

// taskStatusText 运行状态码的展示文案（与 task 包同一套词表）。
func taskStatusText(status string) string {
	switch status {
	case "ok":
		return i18n.T("task.status.ok")
	case "failed":
		return i18n.T("task.status.failed")
	case "cancelled":
		return i18n.T("task.status.cancelled")
	case "skipped":
		return i18n.T("task.status.skipped")
	default:
		return i18n.T("task.status.none")
	}
}

// taskReasonText 跳过 / 失败原因码的展示文案（词表外的原样给）。
func taskReasonText(code string) string {
	if code == "" {
		return ""
	}
	key := "task.reason." + code
	if got := i18n.T(key); got != key {
		return got
	}
	return code
}

// taskLastText 卡片第二行的「上次结果」部分（状态 + 原因 + 可能的错误摘要）。
func taskLastText(e TaskEntryView) string {
	if e.LastStatus == "" && e.LastError == "" {
		return i18n.T("task.cmd.last.none")
	}
	state := taskStatusText(e.LastStatus)
	if e.LastReason != "" {
		state = i18n.Tf("task.cmd.reason_suffix", "status", state, "reason", taskReasonText(e.LastReason))
	}
	if e.LastError != "" {
		state = i18n.Tf("ui.page.auto.last_error_suffix", "state", state, "err", trimRunes(strings.TrimSpace(e.LastError), 48))
	}
	return state
}

// taskDetailLines 展开区的详情文本（逐行）：任务 id、生效权限、动作与会话模式、模型、
// 触发器、限制。无效条目只给路径与校验错误。
func taskDetailLines(e TaskEntryView) []string {
	if !e.Valid {
		return []string{
			i18n.Tf("ui.page.auto.detail_id", "id", e.ID),
			i18n.Tf("ui.page.auto.detail_path", "path", e.Path),
			i18n.Tf("ui.page.auto.detail_error", "err", e.LoadError),
		}
	}
	lines := []string{i18n.Tf("ui.page.auto.detail_id", "id", e.ID)}
	if e.PermDowngraded {
		lines = append(lines, i18n.Tf("ui.page.auto.detail_perm_clamped",
			"eff", e.EffectivePerm, "perm", e.Perm))
	} else {
		lines = append(lines, i18n.Tf("ui.page.auto.detail_perm", "eff", e.EffectivePerm))
	}
	lines = append(lines, i18n.Tf("ui.page.auto.detail_action",
		"action", e.Action, "mode", e.SessionMode))
	if strings.TrimSpace(e.Model) == "" {
		lines = append(lines, i18n.T("ui.page.auto.detail_model_default"))
	} else {
		lines = append(lines, i18n.Tf("ui.page.auto.detail_model", "model", e.Model))
	}
	triggers := make([]string, 0, len(e.Triggers))
	for _, tr := range e.Triggers {
		item := tr.Text
		if item == "" {
			item = tr.Kind
		}
		if tr.Done {
			item += i18n.T("ui.page.auto.trig_done")
		} else if tr.Expired {
			item += i18n.T("ui.page.auto.trig_expired")
		}
		triggers = append(triggers, item)
	}
	if len(triggers) == 0 {
		triggers = append(triggers, i18n.T("ui.page.auto.next_manual"))
	}
	lines = append(lines, i18n.Tf("ui.page.auto.detail_triggers", "list", strings.Join(triggers, i18n.T("ui.common.list_sep"))))
	if lim := taskLimitText(e); lim != "" {
		lines = append(lines, i18n.Tf("ui.page.auto.detail_limits", "list", lim))
	}
	return lines
}

// taskLimitText 限制摘要（只列非零 / 非空的项，用「 · 」连接）。
func taskLimitText(e TaskEntryView) string {
	parts := make([]string, 0, 8)
	if e.TimeoutSec > 0 {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_timeout", "v", autoDuration(e.TimeoutSec)))
	}
	if e.MaxPerHour > 0 {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_hour", "n", e.MaxPerHour))
	}
	if e.MaxPerDay > 0 {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_day", "n", e.MaxPerDay))
	}
	if e.BudgetPerRunUSD > 0 {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_run", "v", fmt.Sprintf("$%g", e.BudgetPerRunUSD)))
	}
	if e.BudgetPerDayUSD > 0 {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_daybudget", "v", fmt.Sprintf("$%g", e.BudgetPerDayUSD)))
	}
	if e.MaxFailures > 0 {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_failures", "n", e.MaxFailures))
	}
	if e.WindowText != "" {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_window", "v", e.WindowText))
	}
	if e.QuietText != "" {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_quiet", "v", e.QuietText))
	}
	if !e.Until.IsZero() {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_until", "v", e.Until.Local().Format("2006-01-02 15:04")))
	}
	if strings.TrimSpace(e.Gate) != "" {
		parts = append(parts, i18n.Tf("ui.page.auto.limit_gate", "v", e.Gate))
	}
	return strings.Join(parts, " · ")
}

// autoDuration 秒数的人读时长（10m / 30s / 1h30m）。
func autoDuration(sec int) string {
	if sec <= 0 {
		return "0s"
	}
	h, m, s := sec/3600, (sec%3600)/60, sec%60
	switch {
	case h > 0 && m > 0:
		return fmt.Sprintf("%dh%dm", h, m)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	case m > 0 && s > 0:
		return fmt.Sprintf("%dm%ds", m, s)
	case m > 0:
		return fmt.Sprintf("%dm", m)
	default:
		return fmt.Sprintf("%ds", s)
	}
}

// formatSignalRecord 流水一行的只读文本。
func formatSignalRecord(r SignalRecordView) string {
	tags := ""
	if r.Observe {
		tags += i18n.T("ui.page.auto.sig_tag_observe")
	}
	if r.Truncated {
		tags += i18n.T("ui.page.auto.sig_tag_truncated")
	}
	if r.Source != "" {
		tags += i18n.Tf("ui.page.auto.sig_tag_source", "v", r.Source)
	}
	text := ""
	if strings.TrimSpace(r.Text) != "" {
		text = i18n.Tf("ui.page.auto.sig_row_text", "v", trimRunes(strings.TrimSpace(r.Text), 80))
	}
	return i18n.Tf("ui.page.auto.sig_row",
		"at", r.At.Local().Format("01-02 15:04:05"), "topic", r.Topic,
		"hits", r.Hits, "delivered", r.Delivered, "tags", tags, "text", text)
}

// formatSignalDead 死信一行的只读文本（界面标红）。
func formatSignalDead(d SignalDeadLetterView) string {
	text := ""
	if strings.TrimSpace(d.Text) != "" {
		text = i18n.Tf("ui.page.auto.sig_row_text", "v", trimRunes(strings.TrimSpace(d.Text), 80))
	}
	return i18n.Tf("ui.page.auto.sig_dead_row",
		"at", d.At.Local().Format("01-02 15:04:05"), "topic", d.Topic, "err", d.Error, "text", text)
}

// handleTaskBtn 任务区按钮分发（key = 动作[:参数]，见 automationPage 的按钮构建）。
func (f *settingsForm) handleTaskBtn(u *UI, key string) {
	if f.tasksAdmin == nil {
		return
	}
	act, id, _ := strings.Cut(key, ":")
	switch act {
	case "open":
		if f.taskOpen == id {
			f.taskOpen = ""
		} else {
			f.taskOpen = id
		}
		f.syncTaskSnapshot()
	case "reload":
		if _, err := f.tasksAdmin.Reload(); err != nil {
			f.setTaskStatus(err.Error(), true)
			f.syncTaskSnapshot()
			return
		}
		f.syncTaskSnapshot()
		valid, invalid := 0, 0
		for _, e := range f.tasksSnap.Entries {
			if e.Valid {
				valid++
			} else {
				invalid++
			}
		}
		f.setTaskStatus(i18n.Tf("ui.page.auto.reloaded", "valid", valid, "invalid", invalid), false)
	case "opendir":
		f.openTaskDir(u)
	case "new":
		newID, err := f.tasksAdmin.Create()
		if err != nil {
			f.setTaskStatus(err.Error(), true)
			return
		}
		f.syncTaskSnapshot()
		f.taskOpen = newID
		f.setTaskStatus(i18n.Tf("ui.page.auto.created", "id", newID), false)
	case "dry":
		text, err := f.tasksAdmin.Run(context.Background(), id, true)
		if err != nil {
			f.setTaskStatus(err.Error(), true)
			return
		}
		f.taskStatus, f.taskErr = "", false
		f.openViewer(i18n.Tf("ui.page.auto.viewer_dry", "id", id), i18n.T("ui.page.auto.viewer_dry_hint"), text)
	case "logs":
		text, err := f.tasksAdmin.Logs(id, 20)
		if err != nil {
			f.setTaskStatus(err.Error(), true)
			return
		}
		f.taskStatus, f.taskErr = "", false
		f.openViewer(i18n.Tf("ui.page.auto.viewer_logs", "id", id), "", text)
	case "run", "pause", "resume", "stop":
		f.runTaskAction(act, id)
	}
}

// runTaskAction 执行会改运行态的动作（立即运行 / 暂停 / 恢复 / 停止），成功后重取快照。
func (f *settingsForm) runTaskAction(act, id string) {
	var (
		text string
		err  error
	)
	switch act {
	case "run":
		text, err = f.tasksAdmin.Run(context.Background(), id, false)
	case "pause":
		text, err = f.tasksAdmin.Pause(id)
	case "resume":
		text, err = f.tasksAdmin.Resume(id)
	case "stop":
		text, err = f.tasksAdmin.Stop(id)
	}
	if err != nil {
		f.syncTaskSnapshot()
		f.setTaskStatus(err.Error(), true)
		return
	}
	f.syncTaskSnapshot()
	f.setTaskStatus(text, false)
}

// openTaskDir 用系统文件管理器打开任务目录。
func (f *settingsForm) openTaskDir(u *UI) {
	dir := f.tasksSnap.Dir
	if dir == "" && f.tasksAdmin != nil {
		dir = f.tasksAdmin.Dir()
	}
	if dir == "" {
		f.setTaskStatus(i18n.T("ui.page.auto.dir_missing"), true)
		return
	}
	if u == nil || u.plat == nil {
		f.setTaskStatus(i18n.T("ui.page.logs.no_opener"), true)
		return
	}
	if err := u.plat.OpenPath(dir); err != nil {
		f.setTaskStatus(i18n.Tf("ui.page.auto.dir_failed", "err", err.Error()), true)
		return
	}
	f.setTaskStatus(i18n.T("ui.page.auto.dir_opened"), false)
}

// readOnlyViewer 设置窗的只读查看弹层（试跑结果 / 运行日志）：居中卡片、行列表可滚动、
// 关闭按钮或 Esc 收起。整窗输入区排在命中链顶（与选择器同机制），背景控件收不到点击。
type readOnlyViewer struct {
	open     bool
	title    string
	hint     string
	lines    []string
	closeBtn widget.Clickable
	list     widget.List
	tag      struct{}
	focus    bool
}

// openViewer 打开只读查看弹层（文本按行拆开，保留空行）。
func (f *settingsForm) openViewer(title, hint, text string) {
	v := &f.viewer
	v.open = true
	v.title, v.hint = title, hint
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		v.lines = nil
	} else {
		v.lines = strings.Split(text, "\n")
	}
	if v.list.Axis != layout.Vertical {
		v.list.Axis = layout.Vertical
	}
	v.list.Position = layout.Position{}
	v.focus = true
}

func (f *settingsForm) closeViewer() { f.viewer.open = false }

// viewerFrame 画只读查看弹层（帧末遮罩层调用；未打开直接返回）。
func (f *settingsForm) viewerFrame(gtx layout.Context, th *material.Theme) {
	v := &f.viewer
	if !v.open {
		return
	}
	area := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	gtx.Event(key.FocusFilter{Target: &v.tag})
	event.Op(gtx.Ops, &v.tag)
	area.Pop()
	if v.focus {
		v.focus = false
		gtx.Execute(key.FocusCmd{Tag: &v.tag})
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &v.tag, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
			f.closeViewer()
			return
		}
	}
	if v.closeBtn.Clicked(gtx) {
		f.closeViewer()
		return
	}
	gtx.Constraints.Min = gtx.Constraints.Max
	layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, viewerScrim,
				clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Op())
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return f.viewerCard(gtx, th)
		}),
	)
}

// viewerScrim 弹层遮罩（半透明黑，两套主题共用）。
var viewerScrim = color.NRGBA{A: 0x99}

// viewerCard 只读查看的居中卡片：标题 / 可选提示 / 可滚动文本 / 关闭按钮。
func (f *settingsForm) viewerCard(gtx layout.Context, th *material.Theme) layout.Dimensions {
	v := &f.viewer
	pp := paperOf()
	w := gtx.Dp(unit.Dp(520))
	if max := gtx.Constraints.Max.X - gtx.Dp(unit.Dp(40)); w > max {
		w = max
	}
	h := gtx.Dp(unit.Dp(380))
	if max := gtx.Constraints.Max.Y - gtx.Dp(unit.Dp(40)); h > max {
		h = max
	}
	size := image.Pt(w, h)
	gtx.Constraints = layout.Exact(size)
	paperCard(gtx, pp, image.Rectangle{Max: size}, gtx.Dp(unit.Dp(pp.rCard)), pp.card)
	return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body1(th, v.title)
				l.Font.Weight = font.Bold
				l.Color = pp.text
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if v.hint == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, paperNoteSp(th), v.hint)
					l.Color = pp.text2
					return l.Layout(gtx)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if len(v.lines) == 0 {
						l := material.Label(th, paperNoteSp(th), i18n.T("ui.page.auto.viewer_empty"))
						l.Color = pp.text3
						return l.Layout(gtx)
					}
					return material.List(th, &v.list).Layout(gtx, len(v.lines), func(gtx layout.Context, i int) layout.Dimensions {
						l := material.Label(th, paperNoteSp(th), v.lines[i])
						l.Color = pp.text
						return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
					})
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(paperButton(th, &v.closeBtn, i18n.T("ui.page.auto.viewer_close"), paperBtnSecondary, true)),
				)
			}),
		)
	})
}
