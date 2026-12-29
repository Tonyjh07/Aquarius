package uigui

// settings_page_session.go 「本会话」页（CFGSC）：七项会话级设置——模型 / 思考 / 推理档位 /
// 权限 / 无人值守 / 上下文上限 / 压缩阈值。
//
// 这一页与其余各页的规则不同，全部来自同一条事实：**改的是本会话，不是配置**。
//
//   - 点一下当场生效，没有「保存并应用」（底栏那颗按钮提交的是别的页的表单）。
//   - 「留空 / 首项」= 跟随默认，所以没有逐项「重置」按钮——一条规则比七个按钮好记。
//   - 每行底下带一句来源说明（「本会话」/「跟随默认 · 现为 8000」）。这一句不是装饰：
//     改了看不到差别时，它是唯一能回答「到底生效了什么」的地方。
//   - 改默认值要去对应页（模型 / 常规 / 对话），这里一行说明指过去。

import (
	"image"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// sessionPage 本会话页模块。
type sessionPage struct{}

func (sessionPage) Key() string { return "session" }

func (sessionPage) Rows(f *settingsForm) []rowDesc {
	// 没有会话（或没接线）时只留说明行：一排改不动的控件比一句「还没有会话」更糟。
	if f.sess.admin == nil || !f.sess.view.Wired {
		return []rowDesc{{kind: rowSessNote}}
	}
	rows := []rowDesc{
		{kind: rowSessNote},
		sec(i18n.T("ui.page.session.sec.model")),
		{kind: rowSessModel}, {kind: rowSessThink}, {kind: rowSessEffort},
		sec(i18n.T("ui.page.session.sec.perm")),
		{kind: rowSessPerm}, {kind: rowSessUnatt},
	}
	if f.sess.view.Ceiling != "" {
		rows = append(rows, rowDesc{kind: rowSessCeiling, text: f.sess.view.Ceiling})
	}
	rows = append(rows,
		sec(i18n.T("ui.page.session.sec.preset")),
		rowDesc{kind: rowSessPreset},
		sec(i18n.T("ui.page.session.sec.ctx")),
		rowDesc{kind: rowSessBudget}, rowDesc{kind: rowSessCompact}, rowDesc{kind: rowSessCompactNow},
	)
	if f.sess.status != "" {
		rows = append(rows, rowDesc{kind: rowSessStatus})
	}
	return rows
}

func (sessionPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	r := rows[i]
	s := &f.sess
	switch r.kind {
	case rowSessNote:
		text := i18n.T("ui.page.session.note")
		if s.admin == nil || !s.view.Wired {
			text = i18n.T("ui.page.session.unwired")
		}
		return paperNote(th, text)(gtx), true
	case rowSessModel:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.model_label"), s.view.ModelHint,
			func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, f.editorPick(th, &s.model,
						i18n.T("ui.page.session.model_hint"), sessModelPickKey)),
					layout.Rigid(sessApplyBtn(th, &s.applyModel)),
				)
			}), true
	case rowSessThink:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.think_label"), s.view.ThinkHint,
			s.think.layoutWrap(th, sessOnOffLabels(), sessPick(sessThinkValues, s.view.Think))), true
	case rowSessEffort:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.effort_label"), s.view.EffortHint,
			s.effort.layoutWrap(th, sessEffortLabels(), sessPick(sessEffortValues, s.view.Effort))), true
	case rowSessPerm:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.perm_label"), s.view.PermHint,
			s.perm.layoutWrap(th, sessPermLabels(), sessPick(sessPermValues, s.view.Permission))), true
	case rowSessUnatt:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.unatt_label"), s.view.UnattHint,
			s.unatt.layoutWrap(th, sessOnOffLabels(), sessPick(sessUnattValues, s.view.Unattended))), true
	case rowSessPreset:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.preset_label"), s.view.PresetHint,
			sessEditorWithApply(th, &s.preset, i18n.T("ui.page.session.preset_hint"), &s.applyPreset)), true
	case rowSessCeiling:
		return paperNote(th, r.text)(gtx), true
	case rowSessBudget:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.budget_label"), s.view.MaxCtxHint,
			sessEditorWithApply(th, &s.budget, i18n.T("ui.page.session.budget_hint"), &s.applyBudget)), true
	case rowSessCompact:
		return f.sessRow(gtx, th, i18n.T("ui.page.session.compact_label"), s.view.ThreshHint,
			sessEditorWithApply(th, &s.compact, i18n.T("ui.page.session.compact_hint"), &s.applyCompact)), true
	case rowSessCompactNow:
		return f.fieldRow(gtx, th, i18n.T("ui.page.session.compact_now_label"),
			func(gtx layout.Context) layout.Dimensions { return sessCompactNowRow(gtx, th, s) }), true
	case rowSessStatus:
		return sessStatusRow(gtx, th, s.status, s.err), true
	}
	return layout.Dimensions{}, false
}

// Events 本页事件：三个「应用」按钮 + 四组分段。模型候选弹层与别处同一套（D383），
// 用独立 key 挂，免得与「模型」页那一栏抢同一个控件。
func (sessionPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	s := &f.sess
	if s.admin == nil {
		return
	}
	f.modelPickClicked(gtx, sessModelPickKey,
		i18n.T("ui.page.session.model_label"), &s.model, "", true)
	for s.applyModel.Clicked(gtx) {
		f.submitSession(SessionSettingsPatch{Model: strPtr(strings.TrimSpace(s.model.Text()))})
	}
	for s.applyBudget.Clicked(gtx) {
		f.submitSession(SessionSettingsPatch{MaxCtx: strPtr(strings.TrimSpace(s.budget.Text()))})
	}
	for s.applyCompact.Clicked(gtx) {
		f.submitSession(SessionSettingsPatch{Threshold: strPtr(strings.TrimSpace(s.compact.Text()))})
	}
	for s.compactNow.Clicked(gtx) {
		s.compactConfirm = true
	}
	for s.compactCancel.Clicked(gtx) {
		s.compactConfirm = false
	}
	for s.compactDo.Clicked(gtx) {
		s.compactConfirm = false
		if postCommand(u, uiCmdCompact) {
			s.status, s.err = i18n.T("ui.page.session.compact_submitted"), false
		} else {
			s.status, s.err = i18n.T("ui.common.post_dropped"), true
		}
	}
	for s.applyPreset.Clicked(gtx) {
		name := strings.TrimSpace(s.preset.Text())
		if name == "" {
			name = "global"
		}
		if postCommand(u, uiCmdPreset, name) {
			s.status, s.err = i18n.T("ui.page.session.preset_submitted"), false
		} else {
			s.status, s.err = i18n.T("ui.common.post_dropped"), true
		}
		f.refreshSessionSnapshot()
	}
	if i := s.think.clicked(gtx); i >= 0 {
		f.submitSession(SessionSettingsPatch{Think: strPtr(sessValue(sessThinkValues, i))})
	}
	if i := s.effort.clicked(gtx); i >= 0 {
		f.submitSession(SessionSettingsPatch{Effort: strPtr(sessValue(sessEffortValues, i))})
	}
	if i := s.perm.clicked(gtx); i >= 0 {
		lv := sessValue(sessPermValues, i)
		apply := func() { f.submitSession(SessionSettingsPatch{Permission: strPtr(lv)}) }
		if lv == "always-ask" && s.view.EffectiveUnattended {
			f.risk.askWith(comboRisk(), func(ok bool) {
				if ok {
					apply()
				}
			})
		} else {
			apply()
		}
	}
	if i := s.unatt.clicked(gtx); i >= 0 {
		v := sessValue(sessUnattValues, i)
		apply := func() { f.submitSession(SessionSettingsPatch{Unattended: strPtr(v)}) }
		if v == "on" && s.view.EffectivePermission == "always-ask" {
			f.risk.askWith(comboRisk(), func(ok bool) {
				if ok {
					apply()
				}
			})
		} else {
			apply()
		}
	}
}

func (sessionPage) FirstEditor(f *settingsForm) *widget.Editor { return &f.sess.model }

// OnEnter 进入本页时现取数据面（enterHook）：别的页开窗取一次就够，这一页的值会随着
// 会话切换、`/model`、`/perm` 在别处改动而变，所以每次进来都重新读一次。
func (sessionPage) OnEnter(u *UI, f *settingsForm) { f.refreshSessionSnapshot() }

// sessModelPickKey 本页模型候选弹层的控件 key（与「模型」页的 "model" 分开）。
const sessModelPickKey = "session:model"

// sessRow 本页一行：标签 + 控件，控件下面一句来源说明。
//
// 说明放在**下一行**而不是控件右边：右边要放分段与按钮，几句话的来源说明挤在同一行会把
// 控件压成省略号；单独一行也让七行看起来对齐（每行都是「标题行 + 小字」）。
func (f *settingsForm) sessRow(gtx layout.Context, th *material.Theme, label, hint string, control layout.Widget) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// 走 f.fieldRow 而不是包级 fieldRow：搜索索引靠它接走标签（D384），用包级那份
			// 这一页的七项就搜不到。
			return f.fieldRow(gtx, th, label, control)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if hint == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				// 缩进到控件左沿（与标签列同宽 + 那一列的右留白）：贴着行首写，读起来
				// 像下一行的标签，而不是这一行的注解。
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{Size: image.Pt(fieldLabelPx(gtx)+gtx.Dp(10), 0)}
					}),
					layout.Rigid(paperNote(th, hint)),
				)
			})
		}),
	)
}

// sessCompactNowRow 立即压缩上下文：未确认时只有一颗按钮；点一下换成「说明 + 确认 +
// 取消」的行内二次确认，确认后才经命令通道投 /compact（与手动敲命令同一条路）。
func sessCompactNowRow(gtx layout.Context, th *material.Theme, s *sessionState) layout.Dimensions {
	if !s.compactConfirm {
		return paperButton(th, &s.compactNow, i18n.T("ui.page.session.compact_now"),
			paperBtnSecondary, true)(gtx)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th, i18n.T("ui.page.session.compact_confirm"))
			l.Color = paperOf().text2
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
				paperButton(th, &s.compactDo, i18n.T("ui.page.session.compact_ok"), paperBtnPrimary, true))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(6)}.Layout(gtx,
				paperButton(th, &s.compactCancel, i18n.T("ui.page.session.compact_cancel"), paperBtnSecondary, true))
		}),
	)
}

// sessApplyBtn 「应用」按钮（编辑档旁边那颗）。
func sessApplyBtn(th *material.Theme, c *widget.Clickable) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, paperButton(th, c,
			i18n.T("ui.page.session.apply"), paperBtnSecondary, true))
	}
}

// sessEditorWithApply 单行编辑档 + 「应用」按钮：编辑档吃满剩余宽度。
func sessEditorWithApply(th *material.Theme, ed *widget.Editor, hint string, btn *widget.Clickable) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, editorBox(th, ed, hint)),
			layout.Rigid(sessApplyBtn(th, btn)),
		)
	}
}

// sessStatusRow 反馈行（成功灰 / 失败红）。
func sessStatusRow(gtx layout.Context, th *material.Theme, text string, isErr bool) layout.Dimensions {
	l := material.Body2(th, text)
	if isErr {
		l.Color = paperOf().danger
	} else {
		l.Color = paperOf().text3
	}
	return l.Layout(gtx)
}

// layoutWrap 分段控件的渲染入口：四组分段都走这一条，免得每处都写一遍 layout 调用。
func (s *segmented) layoutWrap(th *material.Theme, labels []string, selected int) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return s.layout(gtx, th, labels, selected)
	}
}

// sessOnOffLabels 三态（思考 / 无人值守）的展示名：首项 = 跟随默认。
func sessOnOffLabels() []string {
	return []string{
		i18n.T("ui.page.session.follow"),
		i18n.T("ui.page.session.on"),
		i18n.T("ui.page.session.off"),
	}
}

// sessEffortLabels 推理档位展示名：首项 = 跟随默认，其余与「模型」页同一份词。
func sessEffortLabels() []string {
	return append([]string{i18n.T("ui.page.session.follow")}, effortLevels()[1:]...)
}

// sessPermLabels 权限档展示名：首项 = 跟随默认，其余为规范值本身（与「常规」页同规则）。
func sessPermLabels() []string {
	return append([]string{i18n.T("ui.page.session.follow")}, permLevels...)
}
