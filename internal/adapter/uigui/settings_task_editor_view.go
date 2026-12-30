package uigui

// settings_task_editor_view.go 任务编辑器浮层的绘制：遮罩 + 居中卡片（标题栏模式分段、
// 可滚动表单或源码区、底部状态与按钮）。事件与状态在 settings_task_editor.go。

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// taskEditorLayer 编辑器浮层（帧末模态层）：整窗输入区挡在背景之前，Esc 关闭（脏则先问）。
func (f *settingsForm) taskEditorLayer(gtx layout.Context, th *material.Theme) {
	e := &f.taskEd
	area := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	gtx.Event(key.FocusFilter{Target: &e.tag})
	event.Op(gtx.Ops, &e.tag)
	area.Pop()
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
			f.taskEditorRequestClose()
			if !e.open {
				return
			}
		}
	}
	if e.focus {
		e.focus = false
		switch {
		case e.mode == edModeSource:
			gtx.Execute(key.FocusCmd{Tag: &e.source})
		case e.isNew:
			gtx.Execute(key.FocusCmd{Tag: &e.idEd})
		default:
			gtx.Execute(key.FocusCmd{Tag: &e.name})
		}
	}
	f.taskEditorEvents(gtx)
	if !e.open {
		return
	}
	pp := paperOf()
	max := gtx.Constraints.Max
	w := gtx.Dp(unit.Dp(760))
	if max.X-32 < w {
		w = max.X - 32
	}
	h := gtx.Dp(unit.Dp(660))
	if max.Y-32 < h {
		h = max.Y - 32
	}
	if w < 240 || h < 240 {
		return
	}
	size := image.Pt(w, h)
	gtx.Constraints.Min = gtx.Constraints.Max
	layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, color.NRGBA{R: pp.scrim.R, G: pp.scrim.G, B: pp.scrim.B, A: 0x99},
				clip.Rect{Max: gtx.Constraints.Max}.Op())
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return f.taskEditorCard(gtx, th, size)
		}),
	)
}

// taskEditorCard 居中卡片：标题栏 / 内容区 / 底栏。
func (f *settingsForm) taskEditorCard(gtx layout.Context, th *material.Theme, size image.Point) layout.Dimensions {
	pp := paperOf()
	gtx.Constraints = layout.Exact(size)
	paperCard(gtx, pp, image.Rectangle{Max: size}, gtx.Dp(unit.Dp(pp.rCard)), pp.card)
	return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return f.taskEditorHeader(gtx, th) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Spacer{Height: unit.Dp(8)}.Layout(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return f.taskEditorBody(gtx, th) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return f.taskEditorFooter(gtx, th) }),
		)
	})
}

// taskEditorHeader 标题 + 表单/源码分段 + 关闭按钮。
func (f *settingsForm) taskEditorHeader(gtx layout.Context, th *material.Theme) layout.Dimensions {
	e := &f.taskEd
	title := i18n.T("ui.page.auto.ed.title_new")
	if !e.isNew {
		title = i18n.Tf("ui.page.auto.ed.title", "id", strings.TrimSpace(e.idEd.Text()))
	}
	modes := []string{i18n.T("ui.page.auto.ed.mode_form"), i18n.T("ui.page.auto.ed.mode_source")}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			l := material.Body1(th, title)
			l.Font.Weight = font.Bold
			l.Color = paperOf().text
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return e.modeSeg.layout(gtx, th, modes, e.mode)
			})
		}),
		layout.Rigid(paperButton(th, &e.closeBtn, i18n.T("ui.page.auto.ed.close"), paperBtnSecondary, true)),
	)
}

// taskEditorBody 内容区：表单按行虚拟滚动，源码模式整块多行编辑。
func (f *settingsForm) taskEditorBody(gtx layout.Context, th *material.Theme) layout.Dimensions {
	e := &f.taskEd
	if e.mode == edModeSource {
		return editorBoxFill(th, &e.source, i18n.T("ui.page.auto.ed.source_hint"))(gtx)
	}
	rows := f.taskEditorFormRows(th)
	return material.List(th, &e.list).Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
		return rows[i](gtx)
	})
}

// taskEditorFooter 底栏：错误/提示行 + 按钮（或放弃修改 / 删除确认条）。
func (f *settingsForm) taskEditorFooter(gtx layout.Context, th *material.Theme) layout.Dimensions {
	e := &f.taskEd
	pp := paperOf()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if e.errText != "" {
					l := material.Label(th, paperNoteSp(th), e.errText)
					l.Color = pp.danger
					return l.Layout(gtx)
				}
				l := material.Label(th, paperNoteSp(th), i18n.T("ui.page.auto.ed.save_note"))
				l.Color = pp.text2
				return l.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			switch {
			case e.discardAsk:
				return taskEditorConfirmBar(gtx, th,
					i18n.T("ui.page.auto.ed.discard_title"),
					i18n.T("ui.page.auto.ed.discard_ok"), paperBtnDanger, &e.discardBtn,
					i18n.T("ui.page.auto.ed.discard_keep"), &e.keepBtn)
			case e.deleteAsk:
				return taskEditorConfirmBar(gtx, th,
					i18n.T("ui.page.auto.ed.delete_confirm"),
					i18n.T("ui.page.auto.ed.delete_ok"), paperBtnDanger, &e.delOKBtn,
					i18n.T("ui.page.auto.ed.delete_cancel"), &e.delCancel)
			}
			return f.taskEditorMainButtons(gtx, th)
		}),
	)
}

// taskEditorConfirmBar 行内确认条：提示 + 确认（危险色）+ 取消。
func taskEditorConfirmBar(gtx layout.Context, th *material.Theme, text, okLabel string, okKind paperBtnKind, ok *widget.Clickable, cancelLabel string, cancel *widget.Clickable) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th, text)
			l.Color = paperOf().text
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, paperButton(th, ok, okLabel, okKind, true))
		}),
		layout.Rigid(paperButton(th, cancel, cancelLabel, paperBtnSecondary, true)),
	)
}

// taskEditorMainButtons 主按钮行：删除任务（已有任务才有）+ 取消 + 保存并生效。
func (f *settingsForm) taskEditorMainButtons(gtx layout.Context, th *material.Theme) layout.Dimensions {
	e := &f.taskEd
	kids := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if e.isNew {
				return layout.Dimensions{}
			}
			return paperButton(th, &e.delBtn, i18n.T("ui.page.auto.ed.delete"), paperBtnDanger, true)(gtx)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Right: unit.Dp(6)}.Layout(gtx,
				paperButton(th, &e.cancelBtn, i18n.T("ui.page.auto.ed.cancel"), paperBtnSecondary, true))
		}),
		layout.Rigid(paperButton(th, &e.saveBtn, i18n.T("ui.page.auto.ed.save"), paperBtnPrimary, true)),
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, kids...)
}

// edField 弹窗表单里的字段行（复用设置页的字段行：定宽标签列 + 控件）。
func edField(th *material.Theme, label string, control layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return fieldRow(gtx, th, label, control)
		})
	}
}

// edNote 弹窗里的说明小字。
func edNote(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(6)}.Layout(gtx, paperNote(th, text))
	}
}

// edSectionRow 弹窗里的分区标题（品牌蓝粗体，与设置页左栏分组同口径）。
func edSectionRow(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(10), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperSectionSp(th), text)
			l.Font.Weight = font.Bold
			l.Color = paperOf().accent
			return l.Layout(gtx)
		})
	}
}

// edSegField 分段控件字段行。
func edSegField(th *material.Theme, label string, seg *segmented, labels []string, sel int) layout.Widget {
	return edField(th, label, func(gtx layout.Context) layout.Dimensions {
		return seg.layout(gtx, th, labels, sel)
	})
}

// edCheckField 勾选字段行（勾 + 旁边一句说明）。
func edCheckField(th *material.Theme, label string, b *widget.Bool, text, hint string) layout.Widget {
	return edField(th, label, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(capCheck(th, b, text)),
			layout.Flexed(1, hintBeside(th, hint)),
		)
	})
}

// edMiniField 触发器卡片里的小字段：小字标签在上、控件在下。
func edMiniField(th *material.Theme, label string, control layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, paperMicroSp(th), label)
					l.Color = paperOf().text3
					return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
				}),
				layout.Rigid(control),
			)
		})
	}
}

// edRigid 把行内容包成 FlexChild。
func edRigid(w layout.Widget) layout.FlexChild { return layout.Rigid(w) }

// edCardBox 触发器卡片底衬（下沉色圆角块，内容先录后垫底）。
func edCardBox(gtx layout.Context, th *material.Theme, content layout.Widget) layout.Dimensions {
	pp := paperOf()
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		m := op.Record(gtx.Ops)
		d := layout.UniformInset(unit.Dp(10)).Layout(gtx, content)
		call := m.Stop()
		paint.FillShape(gtx.Ops, pp.sunken,
			clip.UniformRRect(image.Rectangle{Max: d.Size}, gtx.Dp(unit.Dp(pp.rCtl))).Op(gtx.Ops))
		call.Add(gtx.Ops)
		return d
	})
}

// taskEditorFormRows 表单模式全部行（各分区子构建器拼起来）。
func (f *settingsForm) taskEditorFormRows(th *material.Theme) []layout.Widget {
	e := &f.taskEd
	var rows []layout.Widget
	rows = append(rows, f.edBasicRows(th, e)...)
	rows = append(rows, f.edActionRows(th, e)...)
	rows = append(rows, f.edPolicyRows(th, e)...)
	rows = append(rows, f.edLimitRows(th, e)...)
	rows = append(rows, f.edNotifyRows(th, e)...)
	if strings.TrimSpace(e.extensions) != "" {
		rows = append(rows,
			edSectionRow(th, i18n.T("ui.page.auto.ed.section_ext")),
			edNote(th, i18n.T("ui.page.auto.ed.ext_note")))
	}
	return rows
}

// edBasicRows 基本信息与触发（含触发器卡片与添加入口）。
func (f *settingsForm) edBasicRows(th *material.Theme, e *taskEditorState) []layout.Widget {
	rows := []layout.Widget{
		edSectionRow(th, i18n.T("ui.page.auto.ed.section_basic")),
		edField(th, i18n.T("ui.page.auto.ed.id"), editorBox(th, &e.idEd, i18n.T("ui.page.auto.ed.id_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.name"), editorBox(th, &e.name, i18n.T("ui.page.auto.ed.name_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.desc"), editorBox(th, &e.desc, i18n.T("ui.page.auto.ed.desc_hint"))),
		edCheckField(th, i18n.T("ui.page.auto.ed.enabled"), &e.enabled,
			i18n.T("ui.page.auto.ed.enabled_check"), i18n.T("ui.page.auto.ed.enabled_hint")),
		edSectionRow(th, i18n.T("ui.page.auto.ed.section_triggers")),
		edField(th, i18n.T("ui.page.auto.ed.tz"), editorBox(th, &e.tz, i18n.T("ui.page.auto.ed.tz_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.window"), editorBox(th, &e.window, i18n.T("ui.page.auto.ed.window_hint"))),
		edNote(th, i18n.T("ui.page.auto.ed.triggers_note")),
	}
	for _, t := range e.triggers {
		rows = append(rows, f.edTriggerCard(th, e, t))
	}
	countText := i18n.Tf("ui.page.auto.ed.trigger_count", "n", len(e.triggers))
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(paperButton(th, &e.addBtn, i18n.T("ui.page.auto.ed.add_trigger"), paperBtnSecondary, len(e.triggers) < 16)),
				layout.Flexed(1, hintBeside(th, countText)),
			)
		})
	})
	return rows
}

// edTriggerCard 一条触发器卡片：类型分段 + 删除 + 随类型变化的参数格。
func (f *settingsForm) edTriggerCard(th *material.Theme, e *taskEditorState, t *taskTriggerForm) layout.Widget {
	kinds := []string{
		i18n.T("ui.page.auto.ed.kind_schedule"),
		i18n.T("ui.page.auto.ed.kind_cron"),
		i18n.T("ui.page.auto.ed.kind_signal"),
	}
	return func(gtx layout.Context) layout.Dimensions {
		return edCardBox(gtx, th, func(gtx layout.Context) layout.Dimensions {
			kids := []layout.FlexChild{
				edRigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return t.kindSeg.layout(gtx, th, kinds, t.kind)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{} }),
						layout.Rigid(paperButton(th, &t.del, i18n.T("ui.page.auto.ed.trig_remove"), paperBtnSecondary, len(e.triggers) > 1)),
					)
				}),
			}
			kids = append(kids, t.kindFields(th)...)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
		})
	}
}

// kindFields 触发器按类型展开的参数控件（cron / signal / schedule 预设）。
func (t *taskTriggerForm) kindFields(th *material.Theme) []layout.FlexChild {
	switch t.kind {
	case 1:
		return []layout.FlexChild{
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_cron"), editorBox(th, &t.cron, i18n.T("ui.page.auto.ed.trig_cron_hint")))),
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_jitter"), editorBox(th, &t.jitter, i18n.T("ui.page.auto.ed.trig_jitter_hint")))),
		}
	case 2:
		return []layout.FlexChild{
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_topic"), editorBox(th, &t.topic, i18n.T("ui.page.auto.ed.trig_topic_hint")))),
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_prefix"), editorBox(th, &t.prefix, i18n.T("ui.page.auto.ed.trig_prefix_hint")))),
		}
	}
	kids := []layout.FlexChild{
		edRigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return t.presetSeg.layout(gtx, th, edPresetValues, t.preset)
			})
		}),
	}
	kids = append(kids, t.presetFields(th)...)
	kids = append(kids, edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_jitter"), editorBox(th, &t.jitter, i18n.T("ui.page.auto.ed.trig_jitter_hint")))))
	return kids
}

// presetFields 定时预设的具体参数格（every…once 各一套）。
func (t *taskTriggerForm) presetFields(th *material.Theme) []layout.FlexChild {
	timeField := edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_time"), editorBox(th, &t.at, i18n.T("ui.page.auto.ed.trig_time_hint"))))
	switch t.preset {
	case 0:
		return []layout.FlexChild{
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_every"), editorBox(th, &t.every, i18n.T("ui.page.auto.ed.trig_every_hint")))),
		}
	case 1:
		return []layout.FlexChild{
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_hourly_min"), editorBox(th, &t.hourlyMin, i18n.T("ui.page.auto.ed.trig_hourly_hint")))),
		}
	case 2:
		return []layout.FlexChild{timeField}
	case 3:
		return []layout.FlexChild{
			edRigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, paperMicroSp(th), i18n.T("ui.page.auto.ed.trig_week"))
					l.Color = paperOf().text3
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return t.weekSeg.layout(gtx, th, edWeekValues, t.week)
						}),
					)
				})
			}),
			timeField,
		}
	case 4:
		return []layout.FlexChild{
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_month_day"), editorBox(th, &t.monthDay, i18n.T("ui.page.auto.ed.trig_month_hint")))),
			timeField,
		}
	default:
		return []layout.FlexChild{
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_date"), editorBox(th, &t.date, i18n.T("ui.page.auto.ed.trig_date_hint")))),
			edRigid(edMiniField(th, i18n.T("ui.page.auto.ed.trig_clock"), editorBox(th, &t.clock, i18n.T("ui.page.auto.ed.trig_clock_hint")))),
		}
	}
}

// edActionRows 动作分区：动作类型、脚本/预检与正文。
func (f *settingsForm) edActionRows(th *material.Theme, e *taskEditorState) []layout.Widget {
	rows := []layout.Widget{
		edSectionRow(th, i18n.T("ui.page.auto.ed.section_action")),
		edSegField(th, i18n.T("ui.page.auto.ed.action"), &e.actionSeg, edActionValues, idxOf(edActionValues, e.action)),
		edNote(th, i18n.T("ui.page.auto.ed.action_hint")),
	}
	if e.action == "script" {
		rows = append(rows, edField(th, i18n.T("ui.page.auto.ed.script"), editorBox(th, &e.script, i18n.T("ui.page.auto.ed.script_hint"))))
	}
	rows = append(rows, edField(th, i18n.T("ui.page.auto.ed.gate"), editorBox(th, &e.gate, i18n.T("ui.page.auto.ed.gate_hint"))))
	if e.action == "script" {
		return append(rows, edNote(th, i18n.T("ui.page.auto.ed.script_body_note")))
	}
	hintKey := "ui.page.auto.ed.body_hint"
	if e.action == "notify" {
		hintKey = "ui.page.auto.ed.body_notify_hint"
	}
	return append(rows, edField(th, i18n.T("ui.page.auto.ed.body"), editorBoxH(th, &e.body, i18n.T(hintKey), 150)))
}

// edPolicyRows 会话与权限分区：会话模式/标题、权限档与模型。
func (f *settingsForm) edPolicyRows(th *material.Theme, e *taskEditorState) []layout.Widget {
	rows := []layout.Widget{
		edSectionRow(th, i18n.T("ui.page.auto.ed.section_policy")),
		edSegField(th, i18n.T("ui.page.auto.ed.sess_mode"), &e.sessSeg, edSessionValues, idxOf(edSessionValues, e.sessMode)),
		edNote(th, i18n.T("ui.page.auto.ed.sess_hint")),
	}
	if e.sessMode == "fresh" {
		rows = append(rows, edField(th, i18n.T("ui.page.auto.ed.sess_title"), editorBox(th, &e.sessTitle, i18n.T("ui.page.auto.ed.sess_title_hint"))))
	}
	rows = append(rows,
		edSegField(th, i18n.T("ui.page.auto.ed.perm"), &e.permSeg, edPermValues, idxOf(edPermValues, e.perm)),
		edNote(th, i18n.T("ui.page.auto.ed.perm_hint")),
		edField(th, i18n.T("ui.page.auto.ed.model"), editorBox(th, &e.model, modelHint(f.tasksSnap.Models))),
	)
	return rows
}

// modelHint 模型格的占位提示：有已声明模型候选时列出来。
func modelHint(models []string) string {
	if len(models) == 0 {
		return i18n.T("ui.page.auto.ed.model_hint")
	}
	list := strings.Join(models, ", ")
	if len([]rune(list)) > 90 {
		list = trimRunes(list, 90)
	}
	return i18n.Tf("ui.page.auto.ed.model_hint_list", "list", list)
}

// edLimitRows 运行约束分区：重叠/错过口径与各限额。
func (f *settingsForm) edLimitRows(th *material.Theme, e *taskEditorState) []layout.Widget {
	return []layout.Widget{
		edSectionRow(th, i18n.T("ui.page.auto.ed.section_limits")),
		edSegField(th, i18n.T("ui.page.auto.ed.overlap"), &e.overlapSeg, edOverlapValues, idxOf(edOverlapValues, e.overlap)),
		edSegField(th, i18n.T("ui.page.auto.ed.missed"), &e.missedSeg, edMissedValues, idxOf(edMissedValues, e.missed)),
		edNote(th, i18n.T("ui.page.auto.ed.limit_hint")),
		edField(th, i18n.T("ui.page.auto.ed.timeout"), editorBox(th, &e.timeout, i18n.T("ui.page.auto.ed.timeout_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.max_hour"), editorBox(th, &e.maxHour, i18n.T("ui.page.auto.ed.limit_num_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.max_day"), editorBox(th, &e.maxDay, i18n.T("ui.page.auto.ed.limit_num_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.budget_run"), editorBox(th, &e.budgetRun, i18n.T("ui.page.auto.ed.budget_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.budget_day"), editorBox(th, &e.budgetDay, i18n.T("ui.page.auto.ed.budget_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.max_failures"), editorBox(th, &e.maxFail, i18n.T("ui.page.auto.ed.max_failures_hint"))),
		edField(th, i18n.T("ui.page.auto.ed.until"), editorBox(th, &e.until, i18n.T("ui.page.auto.ed.until_hint"))),
	}
}

// edNotifyRows 通知分区：通知时机与静默时段。
func (f *settingsForm) edNotifyRows(th *material.Theme, e *taskEditorState) []layout.Widget {
	return []layout.Widget{
		edSectionRow(th, i18n.T("ui.page.auto.ed.section_notify")),
		edSegField(th, i18n.T("ui.page.auto.ed.notify_when"), &e.notifySeg, edNotifyValues, idxOf(edNotifyValues, e.notifyWhen)),
		edNote(th, i18n.T("ui.page.auto.ed.notify_hint")),
		edField(th, i18n.T("ui.page.auto.ed.quiet_hours"), editorBox(th, &e.quiet, i18n.T("ui.page.auto.ed.quiet_hint"))),
	}
}
