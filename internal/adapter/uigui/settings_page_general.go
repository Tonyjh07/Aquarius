package uigui

// settings_page_general.go 「常规」页（D162 页面注册表）：Profile 区 / 欢迎引导 /
// 权限等级 / 外观与呼出 / 输出。本页是**字段页**——行与控件一一对应，动作只在帧首
// 消费（保存走全局底栏，D142 规则不变）。

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// generalPage 常规页模块。
type generalPage struct{}

func (generalPage) Key() string { return "general" }

func (generalPage) Rows(f *settingsForm) []rowDesc {
	return []rowDesc{
		sec(i18n.T("ui.page.general.section.profile")),
		{kind: rowProfCurrent}, {kind: rowProfName}, {kind: rowProfBtns},
		{kind: rowWelcome},
		sec(i18n.T("ui.page.general.section.perm")), {kind: rowPerm}, {kind: rowPermMax}, {kind: rowUnattended},
		sec(i18n.T("ui.page.general.section.appearance")),
		{kind: rowLang}, {kind: rowPlaceholder}, {kind: rowHotkey},
		{kind: rowKeySend}, {kind: rowKeySteer}, {kind: rowKeyNewline},
		{kind: rowTheme}, {kind: rowThemePreset}, {kind: rowScale},
		{kind: rowFontSize}, {kind: rowWinSize}, {kind: rowDiagramRepair},
		sec(i18n.T("ui.page.general.section.output")), {kind: rowNotify}, {kind: rowTTS}, {kind: rowOutputFile},
		sec(i18n.T("ui.page.general.section.data")), {kind: rowBackupKeep}, {kind: rowDataWipe},
	}
}

func (generalPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	switch rows[i].kind {
	case rowProfCurrent:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.prof_current_label"), func(gtx layout.Context) layout.Dimensions {
			txt := f.profiles.Current
			if len(f.profiles.Items) > 0 {
				txt += i18n.Tf("ui.page.general.prof_current_avail", "names", strings.Join(f.profiles.Items, ", "))
			}
			l := material.Body1(th, txt)
			l.Color = paperOf().text3
			return l.Layout(gtx)
		}), true
	case rowProfName:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.prof_name_label"),
			editorBox(th, &f.profName, i18n.T("ui.page.general.prof_name_hint"))), true
	case rowProfBtns:
		return f.profileButtonsRow(gtx, th), true
	case rowWelcome:
		return f.welcomeRow(gtx, th), true
	case rowPerm:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.perm_label"), selectBtn(th, &f.perm)), true
	case rowPermMax:
		return f.permMaxRow(gtx, th), true
	case rowUnattended:
		return f.unattendedRow(gtx, th), true
	case rowLang:
		return f.langRow(gtx, th), true
	case rowPlaceholder:
		return f.placeholderRow(gtx, th), true
	case rowHotkey:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.hotkey_label"),
			editorBox(th, &f.hotkey, i18n.T("ui.page.general.hotkey_hint"))), true
	case rowKeySend, rowKeySteer, rowKeyNewline:
		return f.keyBindingRow(gtx, th, rows[i].kind), true
	case rowTheme:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.theme_label"), selectBtn(th, &f.theme)), true
	case rowThemePreset:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.theme_preset_label"), selectBtn(th, &f.themePreset)), true
	case rowScale:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.scale_label"), selectBtn(th, &f.scale)), true
	case rowFontSize:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.font_size_label"),
			editorBox(th, &f.fontSize, i18n.Tf("ui.page.general.font_size_hint",
				"min", port.SettingsFontSizeMin, "max", port.SettingsFontSizeMax))), true
	case rowWinSize:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.win_size_label"), sizeRow(gtx, th, &f.winW, &f.winH)), true
	case rowDiagramRepair:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.diagram_repair_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.diagramRepair, i18n.T("ui.page.general.diagram_repair_check"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.general.diagram_repair_hint"))),
			)
		}), true
	case rowNotify:
		return paperCheckBox(th, &f.notify, i18n.T("ui.page.general.notify_check"))(gtx), true
	case rowTTS:
		return paperCheckBox(th, &f.tts, i18n.T("ui.page.general.tts_check"))(gtx), true
	case rowOutputFile:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.output_file_label"),
			editorBox(th, &f.outputFile, i18n.T("ui.page.general.output_file_hint"))), true
	case rowBackupKeep:
		return f.fieldRow(gtx, th, i18n.T("ui.page.general.backup_keep_label"),
			editorBox(th, &f.backupKeep, i18n.Tf("ui.page.general.backup_keep_hint",
				"min", port.SettingsBackupKeepMin, "max", port.SettingsBackupKeepMax))), true
	case rowDataWipe:
		return f.dataWipeRow(gtx, th), true
	}
	return layout.Dimensions{}, false
}

func (generalPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	for f.profCreate.Clicked(gtx) {
		u.profileAction(f, "create")
	}
	for f.profCopy.Clicked(gtx) {
		u.profileAction(f, "copy")
	}
	for f.profSwitch.Clicked(gtx) {
		u.profileAction(f, "switch")
	}
	for f.welcomeOpen.Clicked(gtx) {
		u.OpenWelcome() // D141：入口在设置窗（两个菜单都不带此项）
	}
	// 删除数据目录：arm 展开确认区；展开态里确认成功 = 标记待删后按菜单退出收尾
	// （真删除在进程退出前，settings_datadir.go 有口径）。
	for f.wipeArm.Clicked(gtx) {
		u.dataWipeAction(f, "arm")
	}
	for f.wipeGo.Clicked(gtx) {
		if u.dataWipeAction(f, "confirm") {
			u.exitViaShell()
		}
	}
	for f.wipeCancel.Clicked(gtx) {
		u.dataWipeAction(f, "cancel")
	}
	f.openPicker(gtx, i18n.T("ui.page.general.perm_label"), &f.perm)
	f.openPicker(gtx, i18n.T("ui.page.general.perm_max_label"), &f.permMax)
	f.openPicker(gtx, i18n.T("ui.page.general.lang_label"), &f.uiLang)
	f.openPicker(gtx, i18n.T("ui.page.general.theme_label"), &f.theme)
	f.openPicker(gtx, i18n.T("ui.page.general.theme_preset_label"), &f.themePreset)
	f.openPicker(gtx, i18n.T("ui.page.general.scale_label"), &f.scale)
}

func (generalPage) FirstEditor(f *settingsForm) *widget.Editor { return &f.profName }

// profileButtonsRow profile 区三动作按钮（D110③）：新建 / 复制当前 / 切换（重启生效）。
func (f *settingsForm) profileButtonsRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	btn := func(c *widget.Clickable, label string) layout.Widget {
		return paperButton(th, c, label, paperBtnSecondary, true)
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(btn(&f.profCreate, i18n.T("ui.page.general.prof_create"))),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, btn(&f.profCopy, i18n.T("ui.page.general.prof_copy")))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, btn(&f.profSwitch, i18n.T("ui.page.general.prof_switch")))
		}),
	)
}

// welcomeRow 欢迎 / 首次运行引导入口（D141）：设置窗是**唯一入口**——托盘与球右键菜单都
// 不带此项；另有「首跑 / `ui.welcomed` 缺失」时自动打开一次（装配根接线）。按钮开次窗，
// 单实例防重开由注册表保证（§15.7）。
func (f *settingsForm) welcomeRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.general.welcome_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return paperButton(th, &f.welcomeOpen, i18n.T("ui.page.general.welcome_open"), paperBtnSecondary, true)(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, i18n.T("ui.page.general.welcome_hint"))
					l.Color = paperOf().text3
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// unattendedRow 无人值守开关（D185）：越界即拒——说明必须写在开关旁，否则「无人值守」
// 会被读成「免确认」。
//
// 开关那侧**按上限夹宽**，不能两个都 Rigid：两段都要折行的文字并排时，前一个 Rigid 会
// 拿走该段折行后占满的整幅宽度，后一个只剩几个像素。中文字短，剩下那点还勉强能读（三行）；
// en 文案长 1.4 倍，前一格吃满后提示被压成一列一个字（实测 849×700 窗口下就是一列竖排）。
// 夹到 60% 后，左格在该上限内按自然宽排，右格拿剩下的全部。
func (f *settingsForm) unattendedRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	prev := f.unattend.Value
	dims := f.unattendedRowBox(gtx, th)
	// 防呆（D402）：权限档已是 always-ask 时勾无人值守，先过组合确认卡；取消则退回未勾。
	if !prev && f.unattend.Value && f.perm.value() == "always-ask" {
		f.unattend.Value = false
		f.risk.askWith(comboRisk(), func(ok bool) {
			if ok {
				f.unattend.Value = true
			}
		})
	}
	return dims
}

func (f *settingsForm) unattendedRowBox(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.general.unattended_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if max := gtx.Constraints.Max.X * 3 / 5; gtx.Constraints.Max.X > max {
					gtx.Constraints.Max.X = max
				}
				return paperCheckBox(th, &f.unattend, i18n.T("ui.page.general.unattended_check"))(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, i18n.T("ui.page.general.unattended_hint"))
					l.Color = paperOf().text3
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// permMaxRow 部署级权限上限（PERM）：选了就热更，在跑的越档会话立即降档并留痕；
// 旁边灰字说明收紧与放宽的差别，避免用户以为放宽会把旧会话自动调宽。
func (f *settingsForm) permMaxRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.general.perm_max_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(selectBtn(th, &f.permMax)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, i18n.T("ui.page.general.perm_max_hint"))
					l.Color = paperOf().text3
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// langRow 界面语言（D275/§7.8）：语言在启动时定一次，进程内不换（文案已散进各视图与
// 测量）。这行因此只写 config，旁边必须写明「重启后生效」——否则用户点完发现没变，
// 会以为控件坏了，接着去翻高级页手改。
func (f *settingsForm) langRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.general.lang_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(selectBtn(th, &f.uiLang)),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, i18n.T("ui.page.general.lang_hint"))
					l.Color = paperOf().text3
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// placeholderRow 自定义占位文字（D279）：**不随界面语言变**（用户自己写的内容不翻译），
// 因此这里没有「重启后生效」——该值每帧现取，保存完下一帧就是新值。
//
// 说明**不放进输入框的占位**：填了值之后占位就不显示了，而那正是用户最需要知道「怎么
// 清掉」的时候。所以另起一行灰字挂在框下面（框里留空串），行高跟着长一点。
func (f *settingsForm) placeholderRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return f.fieldRow(gtx, th, i18n.T("ui.page.general.placeholder_label"), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X // 底衬与点击区都要铺满行宽
				return editorBox(th, &f.placeholder, "")(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, i18n.Tf("ui.page.general.placeholder_hint",
						"max", port.SettingsPlaceholderMax))
					l.Color = paperOf().text3
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// keyBindingRow 输入栏三键（§5.19）：行型决定标签、控件与说明，空 = 该项用缺省。
func (f *settingsForm) keyBindingRow(gtx layout.Context, th *material.Theme, kind rowKind) layout.Dimensions {
	var label, hint string
	var ed *widget.Editor
	switch kind {
	case rowKeySend:
		label, hint, ed = i18n.T("ui.page.general.key_send_label"), i18n.T("ui.page.general.key_send_hint"), &f.keySend
	case rowKeySteer:
		label, hint, ed = i18n.T("ui.page.general.key_steer_label"), i18n.T("ui.page.general.key_steer_hint"), &f.keySteer
	default:
		label, hint, ed = i18n.T("ui.page.general.key_newline_label"), i18n.T("ui.page.general.key_newline_hint"), &f.keyNewline
	}
	return f.fieldRow(gtx, th, label, editorBox(th, ed, hint))
}
