package uigui

// settings_memory.go 「记忆」页（D372）：注入来源单选。
//
// 为什么是一个单选而不是几个开关：同一时刻只能有一个回答者——记忆块只注入一份，内置四
// 工具与插件的 `memory_*` 也不能同台。两个开关同时成立时谁赢取决于读序，这种状态不该存在。

import (
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// MemoryAdmin 记忆来源选择面。未接线时本页只显示说明，不提供切换。
type MemoryAdmin interface {
	MemoryOptions() MemoryOptions
	SetMemorySource(source string) error
}

// memoryPage 记忆页模块。
type memoryPage struct{}

func (memoryPage) Key() string { return "memory" }

func (memoryPage) Rows(f *settingsForm) []rowDesc {
	// 不写 rowTitle：页标题由 settingsFrame 按注册表画，页面自己再写一遍就是两行「记忆」。
	// 也不写分区标题：本页只有一项设置，分区与字段标签会变成同一句话说两遍。
	return []rowDesc{
		{kind: rowMemSource},
		{kind: rowMemFiles},
		{kind: rowMemNote},
	}
}

func (memoryPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	switch rows[i].kind {
	case rowMemSource:
		values, labels := memorySegments(f)
		sel := 0
		cur := memoryOptions(f)
		for k, v := range values {
			if v == cur.Source {
				sel = k
			}
		}
		return f.fieldRow(gtx, th, i18n.T("ui.page.memory.section_source"),
			func(gtx layout.Context) layout.Dimensions {
				return f.memSeg.layout(gtx, th, labels, sel)
			}), true
	case rowMemFiles:
		return memoryFilesRow(gtx, th, f), true
	case rowMemNote:
		return memoryNoteRow(gtx, th, f), true
	}
	return layout.Dimensions{}, false
}

// memoryFilesRow 记忆文件入口：全局 / 本会话各一颗按钮，经 /memory 命令通道打开
// （与命令行同一条路，不在界面侧另造一份文件打开逻辑）。本会话记忆需要当前会话 ID，
// 没有活会话时那颗按钮置灰。
func memoryFilesRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	hasSession := f.sess.view.SessionID != ""
	return f.fieldRow(gtx, th, i18n.T("ui.page.memory.open_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(paperButton(th, &f.memOpenGlobal, i18n.T("ui.page.memory.open_global"),
				paperBtnSecondary, f.mem != nil)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
					paperButton(th, &f.memOpenSession, i18n.T("ui.page.memory.open_session"),
						paperBtnSecondary, f.mem != nil && hasSession))
			}),
		)
	})
}

// Events 本页事件：来源分段点中即切换（配置写盘是毫秒级，不值得走异步通道）；
// 记忆文件按钮投 /memory 命令（global / 当前会话 ID），状态回灌本页状态行。
func (memoryPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	for f.memOpenGlobal.Clicked(gtx) {
		memoryOpenFeedback(f, postCommand(u, uiCmdMemory, "global"))
	}
	for f.memOpenSession.Clicked(gtx) {
		sid := f.sess.view.SessionID
		if sid == "" {
			continue
		}
		memoryOpenFeedback(f, postCommand(u, uiCmdMemory, sid))
	}
	idx := f.memSeg.clicked(gtx)
	if idx < 0 {
		return
	}
	values, _ := memorySegments(f)
	if idx >= len(values) || f.mem == nil {
		return
	}
	if values[idx] == memoryOptions(f).Source {
		return
	}
	if err := f.mem.SetMemorySource(values[idx]); err != nil {
		f.memErr = true
		f.memStatus = i18n.Tf("ui.common.failed", "err", err.Error())
		return
	}
	f.memErr = false
	f.memStatus = i18n.T("ui.settings.memory.switched")
}

func (memoryPage) FirstEditor(f *settingsForm) *widget.Editor { return nil }

// memoryOpenFeedback 记忆文件打开请求的投放结果回灌状态行。
func memoryOpenFeedback(f *settingsForm, sent bool) {
	if sent {
		f.memStatus, f.memErr = i18n.T("ui.page.memory.open_sent"), false
		return
	}
	f.memStatus, f.memErr = i18n.T("ui.common.post_dropped"), true
}

// memoryOptions 取当前状态；未接线时给一个「内置」的空壳，页面仍可渲染。
func memoryOptions(f *settingsForm) MemoryOptions {
	if f.mem == nil {
		return MemoryOptions{Source: "builtin", Active: "builtin"}
	}
	return f.mem.MemoryOptions()
}

// memorySegments 分段控件的值与显示名：关闭 / 内置 / 各已启用的记忆插件。
func memorySegments(f *settingsForm) (values, labels []string) {
	opts := memoryOptions(f)
	values = []string{"off", "builtin"}
	labels = []string{i18n.T("ui.page.memory.src_off"), i18n.T("ui.page.memory.src_builtin")}
	for _, name := range opts.Plugins {
		values = append(values, "plugin:"+name)
		labels = append(labels, name)
	}
	return values, labels
}

// memoryNoteRow 状态与说明：谁在回答 / 是否回退 / 反馈行 / 固定说明。
func memoryNoteRow(gtx layout.Context, th *material.Theme, f *settingsForm) layout.Dimensions {
	opts := memoryOptions(f)
	p := paperOf()
	// tone：0 正文、1 浅一档、2 错误。
	type line struct {
		text string
		tone int
	}
	var lines []line
	if opts.Fallback {
		lines = append(lines, line{i18n.T("ui.page.memory.fallback"), 0})
	} else {
		lines = append(lines, line{i18n.Tf("ui.page.memory.active", "src", memoryLabel(opts.Active)), 0})
	}
	if len(opts.Plugins) == 0 {
		lines = append(lines, line{i18n.T("ui.page.memory.no_plugins"), 1})
	}
	if f.memStatus != "" {
		tone := 1
		if f.memErr {
			tone = 2
		}
		lines = append(lines, line{f.memStatus, tone})
	}
	lines = append(lines, line{i18n.T("ui.page.memory.hint"), 1})
	return layout.Inset{Top: unit.Dp(4), Left: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		children := make([]layout.FlexChild, 0, len(lines))
		for _, ln := range lines {
			ln := ln
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, ln.text)
				switch ln.tone {
				case 2:
					l.Color = p.danger
				case 1:
					l.Color = p.text3
				default:
					l.Color = p.text2
				}
				return layout.Inset{Bottom: unit.Dp(2)}.Layout(gtx, l.Layout)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

// memoryLabel 来源值 → 展示名（插件直接报名字）。
func memoryLabel(src string) string {
	switch src {
	case "off":
		return i18n.T("ui.page.memory.src_off")
	case "builtin", "":
		return i18n.T("ui.page.memory.src_builtin")
	}
	return trimPluginPrefix(src)
}

// trimPluginPrefix `plugin:<名>` → `<名>`。
func trimPluginPrefix(src string) string {
	const p = "plugin:"
	if len(src) > len(p) && src[:len(p)] == p {
		return src[len(p):]
	}
	return src
}
