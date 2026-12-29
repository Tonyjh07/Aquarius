package uigui

// settings_page_chat.go 「对话」页（D162 页面注册表）：上下文管理三档与截断参数、
// 常驻注入开关、限额五项。D145 起人格编辑器已拆到「系统提示词」页，本页只留
// 上下文与限额。

import (
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// chatPage 对话页模块。
type chatPage struct{}

func (chatPage) Key() string { return "chat" }

func (chatPage) Rows(f *settingsForm) []rowDesc {
	return []rowDesc{
		sec(i18n.T("ui.page.chat.section_context")),
		{kind: rowCtxMode}, {kind: rowCtxStrategy}, {kind: rowCtxTurns},
		{kind: rowCtxWarn}, {kind: rowCtxTarget}, {kind: rowCompact}, {kind: rowCompactPr},
		sec(i18n.T("ui.page.chat.section_inject")),
		{kind: rowCtxAll}, {kind: rowCtxNote}, {kind: rowCtxDate}, {kind: rowCtxBranch}, {kind: rowCtxUnattended},
		{kind: rowCtxSignals}, {kind: rowCtxPlugPrompt},
		sec(i18n.T("ui.page.chat.section_session")),
		{kind: rowTitleOn}, {kind: rowClockMode},
		sec(i18n.T("ui.page.chat.section_docs")),
		{kind: rowFilesPurpose}, {kind: rowFilesTTL},
		sec(i18n.T("ui.page.chat.section_limits")),
		{kind: rowMaxTurns}, {kind: rowMaxCtx},
		{kind: rowToolChars}, {kind: rowToolTo},
	}
}

// injectCheckRow 注入开关的单行控件：标签 + 复选框 + 右侧说明（回退提示与无人值守说明共用）。
func (f *settingsForm) injectCheckRow(gtx layout.Context, th *material.Theme, label string, on *widget.Bool, check, hint string) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T(label), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(capCheck(th, on, i18n.T(check))),
			layout.Flexed(1, hintBeside(th, i18n.T(hint))),
		)
	})
}

func (chatPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	switch rows[i].kind {
	case rowCtxMode:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.mode_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &f.ctxMode)),
				layout.Flexed(1, hintBeside(th, ctxModeHint(f.ctxMode.value()))),
			)
		}), true
	case rowCtxStrategy:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.strategy_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &f.ctxStrategy)),
				layout.Flexed(1, hintBeside(th, ctxStrategyHint(f.ctxMode.value()))),
			)
		}), true
	case rowCtxTurns:
		// 保留轮数只在「截断」档生效：其他档位置灰为只读块，避免看起来能改。
		if f.ctxMode.value() != "truncate" {
			return f.fieldRow(gtx, th, i18n.T("ui.page.chat.ctx_turns"),
				disabledBox(th, f.ctxTurns.Text(), ctxTurnsHint(f.ctxMode.value()))), true
		}
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.ctx_turns"),
			editorBox(th, &f.ctxTurns, ctxTurnsHint(f.ctxMode.value()))), true
	case rowCtxWarn:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.warn_label"),
			editorBox(th, &f.ctxWarn, warnHint(f.ctxMode.value()))), true
	case rowCtxTarget:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.target_label"),
			editorBox(th, &f.ctxTarget, targetHint(f.ctxMode.value()))), true
	case rowCompactPr:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.compact_prompt"),
			editorBox(th, &f.compactPrompt, i18n.T("ui.page.chat.compact_prompt_hint"))), true
	case rowTitleOn:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.title_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.titleOn, i18n.T("ui.page.chat.title_check"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.chat.title_hint"))),
			)
		}), true
	case rowClockMode:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.clock_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &f.clock)),
				layout.Flexed(1, hintBeside(th, clockHint(f.clock.value()))),
			)
		}), true
	case rowFilesPurpose:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.files_purpose"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(selectBtn(th, &f.filesPurpose)),
				layout.Flexed(1, hintBeside(th, filesPurposeHint(f.filesPurpose.value()))),
			)
		}), true
	case rowFilesTTL:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.files_ttl"),
			editorBox(th, &f.filesTTL, i18n.Tf("ui.page.chat.files_ttl_hint",
				"max", port.SettingsFilesTTLHoursMax))), true
	case rowCtxAll:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.inject_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.ctxAllOn, i18n.T("ui.page.chat.inject_all"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.chat.inject_all_hint"))),
			)
		}), true
	case rowCtxNote:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.inject_note_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.ctxNoteOn, i18n.T("ui.page.chat.inject_note"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.chat.inject_note_hint"))),
			)
		}), true
	case rowCtxDate:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.inject_date_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.ctxDateOn, i18n.T("ui.page.chat.inject_date"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.chat.inject_date_hint"))),
			)
		}), true
	case rowCtxBranch:
		return f.injectCheckRow(gtx, th, "ui.page.chat.inject_branch_label", &f.ctxBranchOn,
			"ui.page.chat.inject_branch", "ui.page.chat.inject_branch_hint"), true
	case rowCtxSignals:
		return f.injectCheckRow(gtx, th, "ui.page.chat.inject_signals_label", &f.ctxSignalsOn,
			"ui.page.chat.inject_signals_check", "ui.page.chat.inject_signals_hint"), true
	case rowCtxPlugPrompt:
		return f.injectCheckRow(gtx, th, "ui.page.chat.inject_plugprompt_label", &f.ctxPlugPromptOn,
			"ui.page.chat.inject_plugprompt_check", "ui.page.chat.inject_plugprompt_hint"), true
	case rowCtxUnattended:
		return f.injectCheckRow(gtx, th, "ui.page.chat.inject_unattended_label", &f.ctxUnattendedOn,
			"ui.page.chat.inject_unattended", "ui.page.chat.inject_unattended_hint"), true
	case rowMaxTurns:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.max_turns"),
			editorBox(th, &f.maxTurns, i18n.T("ui.page.chat.max_turns_hint"))), true
	case rowMaxCtx:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.max_ctx"),
			editorBox(th, &f.maxCtx, i18n.T("ui.page.chat.max_ctx_hint"))), true
	case rowCompact:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.compact"),
			editorBox(th, &f.compact, compactHint(f.ctxMode.value()))), true
	case rowToolChars:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.tool_chars"),
			editorBox(th, &f.toolChars, i18n.T("ui.page.chat.tool_chars_hint"))), true
	case rowToolTo:
		return f.fieldRow(gtx, th, i18n.T("ui.page.chat.tool_timeout"),
			editorBox(th, &f.toolTo, i18n.T("ui.page.chat.tool_timeout_hint"))), true
	}
	return layout.Dimensions{}, false
}

// compactHint 压缩阈值的说明：这一行只在自动压缩档说得通。档位切走后仍然可编辑
// （值写进配置，切回来就是原样），但页面不能继续承诺「超阈值触发自动压缩」。
func compactHint(mode string) string {
	if mode == "compact" {
		return i18n.Tf("ui.page.chat.compact_hint",
			"min", port.SettingsCompactMin, "max", port.SettingsCompactMax)
	}
	return i18n.T("ui.page.chat.compact_hint_off")
}

// ctxModeHint 上下文管理档的说明：每一档各说各做什么，读者不必记词表。
func ctxModeHint(mode string) string {
	switch mode {
	case "none":
		return i18n.T("ui.page.chat.mode_hint_none")
	case "truncate":
		return i18n.T("ui.page.chat.mode_hint_truncate")
	}
	return i18n.T("ui.page.chat.mode_hint_compact")
}

// ctxStrategyHint 截断策略的说明：只在截断档说得通，别的档位如实说明不生效。
func ctxStrategyHint(mode string) string {
	if mode == "truncate" {
		return i18n.T("ui.page.chat.strategy_hint")
	}
	return i18n.T("ui.page.chat.strategy_hint_off")
}

// ctxTurnsHint 保留轮数的说明（同上，按档位换）。
func ctxTurnsHint(mode string) string {
	if mode == "truncate" {
		return i18n.T("ui.page.chat.ctx_turns_hint")
	}
	return i18n.T("ui.page.chat.ctx_turns_hint_off")
}

// warnHint 预警比例的说明：它只在「不处理」档起作用（到比例先提醒一次，到上限拦停）。
func warnHint(mode string) string {
	if mode == "none" {
		return i18n.T("ui.page.chat.warn_hint")
	}
	return i18n.T("ui.page.chat.warn_hint_off")
}

// targetHint 截断目标比例的说明：只在「截断」档起作用。
func targetHint(mode string) string {
	if mode == "truncate" {
		return i18n.T("ui.page.chat.target_hint")
	}
	return i18n.T("ui.page.chat.target_hint_off")
}

// clockHint 时间感知三档各说各做什么。
func clockHint(mode string) string {
	switch mode {
	case "off":
		return i18n.T("ui.page.chat.clock_hint_off")
	case "tree":
		return i18n.T("ui.page.chat.clock_hint_tree")
	}
	return i18n.T("ui.page.chat.clock_hint_live")
}

// filesPurposeHint 上传用途档的说明：「不上传」是一档语义，不是没配。
func filesPurposeHint(purpose string) string {
	switch purpose {
	case "":
		return i18n.T("ui.page.chat.files_purpose_hint_off")
	case "rich_layout_recognition":
		return i18n.T("ui.page.chat.files_purpose_hint_rich")
	}
	return i18n.T("ui.page.chat.files_purpose_hint_text")
}

// Events 本页无独立动作，只有两个选择器与一组开关的不变量。
func (chatPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	f.syncCtxToggles()
	f.openPicker(gtx, i18n.T("ui.page.chat.mode_label"), &f.ctxMode)
	f.openPicker(gtx, i18n.T("ui.page.chat.strategy_label"), &f.ctxStrategy)
	f.openPicker(gtx, i18n.T("ui.page.chat.clock_label"), &f.clock)
	f.openPicker(gtx, i18n.T("ui.page.chat.files_purpose"), &f.filesPurpose)
}

// syncCtxToggles 总开关与两个子项的不变量（每帧一次，抽出来是为了能单独测）。
// 总开关的语义是「至少一项开」：
//   - 刚打开总开关 → 两个子项全开（「全开」是最不意外的开始）；
//   - 总开关关着 → 子项恒关（点任何一个子项会先把总开关拨开）；
//   - 两个子项被逐个关掉 → 总开关随之显示关，免得「开着却什么都没发」。
func (f *settingsForm) syncCtxToggles() {
	if f.ctxAllOn.Value != f.ctxAllPrev {
		if f.ctxAllOn.Value {
			f.ctxNoteOn.Value, f.ctxDateOn.Value = true, true
		} else {
			f.ctxNoteOn.Value, f.ctxDateOn.Value = false, false
		}
		f.ctxAllPrev = f.ctxAllOn.Value
	}
	if f.ctxNoteOn.Value || f.ctxDateOn.Value {
		f.ctxAllOn.Value = true
		f.ctxAllPrev = true
	} else if f.ctxAllOn.Value {
		f.ctxAllOn.Value = false
		f.ctxAllPrev = false
	}
}

func (chatPage) FirstEditor(f *settingsForm) *widget.Editor { return &f.maxTurns }
