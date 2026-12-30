package uigui

// settings_page_automation.go 「自动化」页（插在「外部代理」之后）：
//   - 后台任务：tasks.notify / auto_background / max_concurrent（随全局保存，重启生效）；
//   - 主动任务（AUTO）：卡片式两行列表（名称 + 状态徽标 + 下次触发 + 上次结果），
//     点开显示详情与操作（试跑 / 立即运行 / 暂停恢复 / 停止 / 查看日志），页头动作
//     重新加载 / 打开任务目录 / 新建任务；全部走 TaskAdmin 数据面（见 settings_automation.go）；
//   - 信号：signals.budget_global_per_day_usd / agent.mode / topics / quota / budget
//     （随全局保存，重启生效）与最近流水只读列表（20 条，刷新，死信标红）。

import (
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// automationPage 自动化页模块。
type automationPage struct{}

func (automationPage) Key() string { return "automation" }

// restartHint 行尾标「重启生效」：接在字段说明末尾（装配期读的配置项统一用它）。
func restartHint(hint string) string {
	return i18n.Tf("ui.page.auto.hint_restart", "hint", hint)
}

func (automationPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{
		sec(i18n.T("ui.page.auto.section.tasks")),
		{kind: rowAutoTasksNote},
		{kind: rowAutoNotify},
		{kind: rowAutoAutoBg},
		{kind: rowAutoMaxConc},
		sec(i18n.T("ui.page.auto.section.active")),
	}
	rows = append(rows, automationTaskRows(f)...)
	if f.taskStatus != "" {
		rows = append(rows, rowDesc{kind: rowAutoStatus})
	}
	rows = append(rows,
		sec(i18n.T("ui.page.auto.section.signals")),
		rowDesc{kind: rowSigNote},
		rowDesc{kind: rowSigGlobal},
		rowDesc{kind: rowSigMode},
		rowDesc{kind: rowSigTopics},
		rowDesc{kind: rowSigQuotaHour},
		rowDesc{kind: rowSigQuotaDay},
		rowDesc{kind: rowSigBudgetDay},
		sec(i18n.T("ui.page.auto.section_records")),
	)
	return append(rows, automationSignalRows(f)...)
}

// automationTaskRows 主动任务区：页头动作 + 卡片列表（展开态多出详情与操作两行）。
func automationTaskRows(f *settingsForm) []rowDesc {
	if f.tasksAdmin == nil {
		return []rowDesc{{kind: rowAutoEmpty, text: i18n.T("ui.page.auto.unwired")}}
	}
	rows := []rowDesc{{kind: rowAutoHead}}
	if f.tasksSnap.Err != "" {
		return append(rows, rowDesc{kind: rowAutoEmpty, text: f.tasksSnap.Err})
	}
	if len(f.tasksSnap.Entries) == 0 {
		return append(rows, rowDesc{kind: rowAutoEmpty, text: i18n.T("ui.page.auto.empty")})
	}
	for i := range f.tasksSnap.Entries {
		rows = append(rows, rowDesc{kind: rowAutoCard, field: i})
		if f.taskOpen == f.tasksSnap.Entries[i].ID && !f.searchAll {
			rows = append(rows,
				rowDesc{kind: rowAutoDetail, field: i},
				rowDesc{kind: rowAutoActions, field: i},
			)
		}
	}
	return rows
}

// automationSignalRows 最近流水区：刷新按钮、状态行、死信在前、流水在后。
func automationSignalRows(f *settingsForm) []rowDesc {
	if f.signalsAdmin == nil {
		return []rowDesc{{kind: rowSigEmpty, text: i18n.T("ui.page.auto.unwired")}}
	}
	rows := []rowDesc{{kind: rowSigRefresh}}
	if f.sigStatus != "" {
		rows = append(rows, rowDesc{kind: rowSigStatus})
	}
	if len(f.signalsSnap.DeadLetters) == 0 && len(f.signalsSnap.Records) == 0 {
		if f.signalsSnap.Err == "" {
			rows = append(rows, rowDesc{kind: rowSigEmpty, text: i18n.T("ui.page.auto.sig_empty")})
		}
		return rows
	}
	for i := range f.signalsSnap.DeadLetters {
		rows = append(rows, rowDesc{kind: rowSigDead, field: i})
	}
	for i := range f.signalsSnap.Records {
		rows = append(rows, rowDesc{kind: rowSigRecord, field: i})
	}
	return rows
}

func (automationPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	r := rows[i]
	switch r.kind {
	case rowAutoTasksNote:
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx,
			paperNote(th, i18n.T("ui.page.auto.tasks_note"))), true
	case rowAutoNotify:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.notify_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.tasksNotify, i18n.T("ui.page.auto.notify_check"))),
				layout.Flexed(1, hintBeside(th, restartHint(i18n.T("ui.page.auto.notify_hint")))),
			)
		}), true
	case rowAutoAutoBg:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.auto_bg_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.tasksAutoBg, i18n.T("ui.page.auto.auto_bg_check"))),
				layout.Flexed(1, hintBeside(th, restartHint(i18n.T("ui.page.auto.auto_bg_hint")))),
			)
		}), true
	case rowAutoMaxConc:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.max_conc_label"),
			editorBox(th, &f.tasksMaxConc, restartHint(i18n.T("ui.page.auto.max_conc_hint")))), true
	case rowAutoHead:
		return f.automationHeadRow(gtx, th), true
	case rowAutoEmpty, rowSigEmpty:
		l := material.Body2(th, r.text)
		l.Color = paperOf().text3
		return l.Layout(gtx), true
	case rowAutoCard:
		if r.field < 0 || r.field >= len(f.tasksSnap.Entries) {
			return layout.Dimensions{}, true
		}
		return f.taskCardRow(gtx, th, f.tasksSnap.Entries[r.field]), true
	case rowAutoDetail:
		if r.field < 0 || r.field >= len(f.tasksSnap.Entries) {
			return layout.Dimensions{}, true
		}
		return taskDetailRow(gtx, th, f.tasksSnap.Entries[r.field]), true
	case rowAutoActions:
		if r.field < 0 || r.field >= len(f.tasksSnap.Entries) {
			return layout.Dimensions{}, true
		}
		return f.taskActionsRow(gtx, th, f.tasksSnap.Entries[r.field]), true
	case rowAutoStatus:
		return automationStatusRow(gtx, th, f.taskStatus, f.taskErr), true
	case rowSigNote:
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx,
			paperNote(th, i18n.T("ui.page.auto.sig_note"))), true
	case rowSigGlobal:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.sig_global_label"),
			editorBox(th, &f.sigGlobal, restartHint(i18n.T("ui.page.auto.sig_global_hint")))), true
	case rowSigMode:
		return f.sigModeRow(gtx, th), true
	case rowSigTopics:
		return f.sigTopicsRow(gtx, th), true
	case rowSigQuotaHour:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.sig_quota_hour_label"),
			editorBox(th, &f.sigQuotaHour, restartHint(i18n.T("ui.page.auto.sig_quota_hour_hint")))), true
	case rowSigQuotaDay:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.sig_quota_day_label"),
			editorBox(th, &f.sigQuotaDay, restartHint(i18n.T("ui.page.auto.sig_quota_day_hint")))), true
	case rowSigBudgetDay:
		return f.fieldRow(gtx, th, i18n.T("ui.page.auto.sig_budget_day_label"),
			editorBox(th, &f.sigBudgetDay, restartHint(i18n.T("ui.page.auto.sig_budget_day_hint")))), true
	case rowSigRefresh:
		return f.sigRefreshRow(gtx, th), true
	case rowSigStatus:
		return automationStatusRow(gtx, th, f.sigStatus, f.sigErr), true
	case rowSigDead:
		if r.field < 0 || r.field >= len(f.signalsSnap.DeadLetters) {
			return layout.Dimensions{}, true
		}
		l := material.Label(th, paperNoteSp(th), formatSignalDead(f.signalsSnap.DeadLetters[r.field]))
		l.Color = paperOf().danger
		return l.Layout(gtx), true
	case rowSigRecord:
		if r.field < 0 || r.field >= len(f.signalsSnap.Records) {
			return layout.Dimensions{}, true
		}
		l := material.Label(th, paperNoteSp(th), formatSignalRecord(f.signalsSnap.Records[r.field]))
		l.Color = paperOf().text2
		return l.Layout(gtx), true
	}
	return layout.Dimensions{}, false
}

// automationStatusRow 页内状态行（任务动作反馈 / 流水刷新反馈）。
func automationStatusRow(gtx layout.Context, th *material.Theme, text string, isErr bool) layout.Dimensions {
	l := material.Label(th, paperNoteSp(th), text)
	l.Color = paperOf().text2
	if isErr {
		l.Color = paperOf().danger
	}
	return l.Layout(gtx)
}

// automationHeadRow 页头三动作：重新加载 / 打开任务目录 / 新建任务。
func (f *settingsForm) automationHeadRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	btn := func(key, label string, kind paperBtnKind) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx,
				paperButton(th, f.taskBtn(key), label, kind, true))
		})
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		btn("reload", i18n.T("ui.page.auto.reload"), paperBtnSecondary),
		btn("opendir", i18n.T("ui.page.auto.open_dir"), paperBtnSecondary),
		btn("new", i18n.T("ui.page.auto.new_task"), paperBtnPrimary),
	)
}

// taskCardRow 一张任务卡片的两行摘要；整张卡可点（展开 / 收起详情）。
func (f *settingsForm) taskCardRow(gtx layout.Context, th *material.Theme, e TaskEntryView) layout.Dimensions {
	btn := f.taskBtn("open:" + e.ID)
	title := e.Name
	if title == "" {
		title = e.ID
	}
	expanded := f.taskOpen == e.ID && !f.searchAll
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pp := paperOf()
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := material.Body1(th, title)
							l.Color = pp.text
							return l.Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return taskBadgeRow(gtx, th, e)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						label := i18n.T("ui.page.auto.expand")
						if expanded {
							label = i18n.T("ui.page.auto.collapse")
						}
						l := material.Label(th, paperMicroSp(th), label)
						l.Color = pp.accent
						return l.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !e.Valid {
					l := material.Label(th, paperNoteSp(th), e.LoadError)
					l.Color = pp.danger
					return layout.Inset{Top: unit.Dp(3)}.Layout(gtx, l.Layout)
				}
				meta := i18n.Tf("ui.page.auto.task_meta",
					"next", taskNextText(e), "last", taskLastText(e))
				l := material.Label(th, paperNoteSp(th), meta)
				l.Color = pp.text2
				return layout.Inset{Top: unit.Dp(3)}.Layout(gtx, l.Layout)
			}),
		)
	})
}

// taskBadgeRow 状态徽标横排（只画当前成立的几个）。
func taskBadgeRow(gtx layout.Context, th *material.Theme, e TaskEntryView) layout.Dimensions {
	badges := taskBadges(e)
	children := make([]layout.FlexChild, 0, len(badges))
	for _, b := range badges {
		b := b
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), b.text)
			l.Color = b.col
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, l.Layout)
		}))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
}

// taskDetailRow 展开区详情（逐行小字）。
func taskDetailRow(gtx layout.Context, th *material.Theme, e TaskEntryView) layout.Dimensions {
	lines := taskDetailLines(e)
	children := make([]layout.FlexChild, 0, len(lines))
	for i, line := range lines {
		i, line := i, line
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperNoteSp(th), line)
			l.Color = paperOf().text2
			if i == 0 {
				l.Color = paperOf().text3
			}
			return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, l.Layout)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// taskActionsRow 展开区操作按钮：第一行 试跑 / 立即运行 / 停止，第二行 暂停或恢复 / 查看日志。
func (f *settingsForm) taskActionsRow(gtx layout.Context, th *material.Theme, e TaskEntryView) layout.Dimensions {
	btn := func(key, label string, kind paperBtnKind, enabled bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6), Top: unit.Dp(3)}.Layout(gtx,
				paperButton(th, f.taskBtn(key), label, kind, enabled))
		})
	}
	pauseLabel := i18n.T("ui.page.auto.act_pause")
	pauseKey := "pause:" + e.ID
	if e.Paused {
		pauseLabel = i18n.T("ui.page.auto.act_resume")
		pauseKey = "resume:" + e.ID
	}
	editLabel := i18n.T("ui.page.auto.act_edit")
	if !e.Valid {
		editLabel = i18n.T("ui.page.auto.act_edit_source")
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				btn("edit:"+e.ID, editLabel, paperBtnSecondary, true),
				btn("dry:"+e.ID, i18n.T("ui.page.auto.act_dry"), paperBtnSecondary, e.Valid),
				btn("run:"+e.ID, i18n.T("ui.page.auto.act_run"), paperBtnPrimary, e.Valid),
				btn("stop:"+e.ID, i18n.T("ui.page.auto.act_stop"), paperBtnDanger, e.Valid && (e.Running || e.Queued)),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				btn(pauseKey, pauseLabel, paperBtnSecondary, e.Valid),
				btn("logs:"+e.ID, i18n.T("ui.page.auto.act_logs"), paperBtnSecondary, true),
			)
		}),
	)
}

// sigModeRow 信号模式分段行（observe / auto）+ 随值变化的说明。
func (f *settingsForm) sigModeRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.auto.sig_mode_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.sigModeSeg.layout(gtx, th, signalModeLabels(), signalModeIndex(f.sigModeVal))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				hintKey := "ui.page.auto.sig_mode_hint_observe"
				if normSignalMode(f.sigModeVal) == "auto" {
					hintKey = "ui.page.auto.sig_mode_hint_auto"
				}
				l := material.Label(th, paperNoteSp(th), restartHint(i18n.T(hintKey)))
				l.Color = paperOf().text2
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, l.Layout)
			}),
		)
	})
}

// sigTopicsRow 订阅话题多选（两列网格）+ 说明。
func (f *settingsForm) sigTopicsRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.auto.sig_topics_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.sigTopicsGrid(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperNoteSp(th), i18n.T("ui.page.auto.sig_topics_hint"))
				l.Color = paperOf().text2
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, l.Layout)
			}),
		)
	})
}

// sigTopicsGrid 可订阅话题逐项勾选（两列；清单为空时用标准清单兜底）。
func (f *settingsForm) sigTopicsGrid(gtx layout.Context, th *material.Theme) layout.Dimensions {
	topics := f.sigTopicsAll
	if len(topics) == 0 {
		topics = port.SubscribableSignalTopics()
	}
	const cols = 2
	rows := (len(topics) + cols - 1) / cols
	children := make([]layout.FlexChild, 0, rows)
	for r := 0; r < rows; r++ {
		r := r
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					t := topics[r*cols]
					return capCheck(th, f.sigTopicBool(t), t)(gtx)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					j := r*cols + 1
					if j >= len(topics) {
						return layout.Dimensions{}
					}
					t := topics[j]
					return capCheck(th, f.sigTopicBool(t), t)(gtx)
				}),
			)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// sigRefreshRow 刷新按钮 + 说明。
func (f *settingsForm) sigRefreshRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(10)}.Layout(gtx,
				paperButton(th, &f.sigRefresh, i18n.T("ui.page.auto.sig_refresh"), paperBtnSecondary, true))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), i18n.T("ui.page.auto.sig_refresh_hint"))
			l.Color = paperOf().text3
			return l.Layout(gtx)
		}),
	)
}

// OnEnter 进入本页时刷新两份只读快照（切页重置 loaded 标记，回来重取）。
func (automationPage) OnEnter(u *UI, f *settingsForm) { f.loadAutomationSnapshots() }

func (automationPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	if i := f.sigModeSeg.clicked(gtx); i >= 0 && i < len(signalModeValues) {
		f.sigModeVal = signalModeValues[i]
	}
	for key, btn := range f.taskBtns {
		for btn.Clicked(gtx) {
			f.handleTaskBtn(u, key)
		}
	}
	for f.sigRefresh.Clicked(gtx) {
		if f.signalsAdmin != nil {
			f.refreshSignals()
		}
	}
}

// FirstEditor 开窗焦点落点：本页首个文本档（任务并发上限）。
func (automationPage) FirstEditor(f *settingsForm) *widget.Editor { return &f.tasksMaxConc }
