package uigui

// settings_page_prompt.go 「系统提示词」页（D162 页面注册表）：默认工作档与判据落位
// （MODE-2）/ 人格模块树 / 有序引用 / 内置只读模块 / 组合预览。编辑区本体是
// promptEditor（prompt_editor.go）——与历史窗遮罩「默认模板」页签**同一份实现**（D154）；
// 本页只把该实现接进设置窗的分页框架。
//
// 档位那两行**不进** promptEditor.rows()：遮罩模板页签只编辑人格模板，它没有保存这两项
// 的路径，出现在那里就是一组点了不生效的控件。

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// promptPage 系统提示词页模块。
type promptPage struct{}

func (promptPage) Key() string { return "prompt" }

// Rows 由 promptEditor 给行表（D144 + D145：独立成页；D154 与遮罩共用一份）；
// MODE-2 的两行排在最前：默认档决定人格里常驻的那份判据，先读它再读人格。
func (promptPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{
		sec(i18n.T("ui.prompt.sec.mode")),
		{kind: rowPromptMode},
		{kind: rowPromptModeForm},
	}
	return append(rows, f.promptEditor.rows()...)
}

func (promptPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	switch rows[i].kind {
	case rowPromptMode:
		labels := modeTierLabels()
		// 标签只留「默认档」，作用域说明放在控件下方：标签列放不下括号附注，折行会把
		// 行高撑到与相邻行不齐。
		return f.fieldRow(gtx, th, i18n.T("ui.prompt.mode_default"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.promptModeSeg.layout(gtx, th, labels, promptModeIndex(f.promptMode))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, paperNote(th, i18n.T("ui.prompt.mode_default_hint")))
				}),
			)
		}), true
	case rowPromptModeForm:
		labels := promptModeFormLabels()
		// 说明跟控件同列、居其下：这一项的取舍只看 token 计费方式，标签列放不下。
		return f.fieldRow(gtx, th, i18n.T("ui.prompt.mode_form"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.promptModeFSeg.layout(gtx, th, labels, promptModeFormIndex(f.promptModeForm))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, paperNote(th, i18n.T("ui.prompt.mode_form.note")))
				}),
			)
		}), true
	}
	return f.promptEditor.rowBody(gtx, th, rows, i)
}

func (promptPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	// MODE-2：两个分段控件一次点击即落值，保存时随整个表单写盘（与人格同一条路径）。
	if i := f.promptModeSeg.clicked(gtx); i >= 0 && i < len(modeTiers) {
		f.promptMode = lowerTier(modeTiers[i])
	}
	if i := f.promptModeFSeg.clicked(gtx); i >= 0 && i < len(promptModeForms()) {
		f.promptModeForm = promptModeForms()[i]
	}
	// D144：人格模块树与引用编辑（新增/删除/上移/下移、内置模块「引用」）。
	// D148：模块库改成三列网格——新增走网格末尾那格，模块本身的增删改走右键弹窗。
	// D154：这一组动作收在 promptEditor 里（与遮罩「默认模板」页签共用）。
	// 模块网格手势与组合预览按**当前页**收窄（磁贴只在「系统提示词」页渲染；
	// 磁贴拖动会吃整帧指针，非当前页必须不接）。
	f.promptEditor.refEvents(gtx)
	if f.page == pagePrompt {
		if !f.modEdit.open {
			f.moduleGridEvents(gtx)
		}
		f.promptEditor.preview(u)
	}
}

func (promptPage) FirstEditor(f *settingsForm) *widget.Editor { return &f.sysPrompt }

// promptModeForms 判据落位的三个取值（顺序即分段控件顺序；与 config `prompts.mode_form`
// 词表一致）。**必须是函数**：显示名随界面语言走，包级变量初始化时语言还没定。
func promptModeForms() []string { return []string{"resident", "inline", "off"} }

// promptModeFormLabels 判据落位的三个显示名（顺序同 promptModeForms）。
func promptModeFormLabels() []string {
	return []string{
		i18n.T("ui.prompt.mode_form.resident"),
		i18n.T("ui.prompt.mode_form.inline"),
		i18n.T("ui.prompt.mode_form.off"),
	}
}

// promptModeIndex 档位代号在刻度上的下标（-1 = 词表外，分段控件全不选中）。
func promptModeIndex(v string) int {
	v = promptModeNorm(v)
	for i, t := range modeTiers {
		if lowerTier(t) == v {
			return i
		}
	}
	return -1
}

// promptModeFormIndex 判据落位的下标（-1 = 词表外）。
func promptModeFormIndex(v string) int {
	v = promptModeFormNorm(v)
	for i, m := range promptModeForms() {
		if m == v {
			return i
		}
	}
	return -1
}

// promptModeNorm 档位代号归一：空/词表外归生效默认 b。启动期词表外会直接报错，这里只在
// 「配置文件被手改过而进程还在跑」时兜底，不让表单出现空选中。
func promptModeNorm(v string) string {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "a", "b", "c":
		return v
	}
	return "b"
}

// promptModeFormNorm 判据落位归一：空/词表外归 resident（同上兜底规则）。
func promptModeFormNorm(v string) string {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "resident", "inline", "off":
		return v
	}
	return "resident"
}
