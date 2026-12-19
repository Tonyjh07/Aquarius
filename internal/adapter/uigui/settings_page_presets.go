package uigui

// settings_page_presets.go 「提示词预设」页（PRESET）：预设表、新建/编辑、删除与回落、
// 从当前会话存为预设。预设本体只保存称呼与 persona 引用；文本在系统提示词页的模块里。

import (
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// presetNewKey 新建表单在 presetOpen 里的标记（不会是合法预设名）。
const presetNewKey = "\x00new"

// presetsPage 预设页模块。
type presetsPage struct{}

func (presetsPage) Key() string { return "presets" }

func (presetsPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{
		sec(i18n.T("ui.page.presets.section.table")),
		{kind: rowPresetNote, text: i18n.T("ui.page.presets.note")},
	}
	if !f.presetsWired {
		return append(rows, rowDesc{kind: rowPresetNote, text: i18n.T("ui.page.presets.unwired")})
	}
	if len(f.presetsSnap.Presets) == 0 {
		rows = append(rows, rowDesc{kind: rowPresetNote, text: i18n.T("ui.page.presets.empty")})
	}
	for i := range f.presetsSnap.Presets {
		rows = append(rows, rowDesc{kind: rowPresetItem, field: i})
	}
	if f.presetOpen != "" {
		rows = append(rows, rowDesc{kind: rowPresetForm})
	}
	rows = append(rows,
		sec(i18n.T("ui.page.presets.section.new")),
		rowDesc{kind: rowPresetNew},
		sec(i18n.T("ui.page.presets.section.save")),
		rowDesc{kind: rowPresetSaveNote},
		rowDesc{kind: rowPresetSaveRow},
	)
	if f.presetStatus != "" {
		rows = append(rows, rowDesc{kind: rowPresetStatus})
	}
	return rows
}

func (presetsPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	r := rows[i]
	switch r.kind {
	case rowPresetNote:
		return paperNote(th, r.text)(gtx), true
	case rowPresetItem:
		if r.field < 0 || r.field >= len(f.presetsSnap.Presets) {
			return layout.Dimensions{}, true
		}
		return f.presetItemRow(gtx, th, f.presetsSnap.Presets[r.field]), true
	case rowPresetForm:
		return f.presetFormRow(gtx, th), true
	case rowPresetNew:
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.presetActionButton(gtx, th, "new", i18n.T("ui.page.presets.new"), paperBtnSecondary)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return f.presetActionButton(gtx, th, "refresh", i18n.T("ui.page.presets.refresh"), paperBtnSecondary)
				})
			}),
		), true
	case rowPresetSaveNote:
		return paperNote(th, i18n.T("ui.page.presets.save_note"))(gtx), true
	case rowPresetSaveRow:
		return f.presetSaveRow(gtx, th), true
	case rowPresetStatus:
		return sessStatusRow(gtx, th, f.presetStatus, f.presetErr), true
	}
	return layout.Dimensions{}, false
}

func (presetsPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	if !f.presetsWired {
		return
	}
	for key, btn := range f.presetBtns {
		for btn.Clicked(gtx) {
			f.handlePresetAction(u, key)
		}
	}
}

func (presetsPage) FirstEditor(f *settingsForm) *widget.Editor {
	if !f.presetsWired {
		return nil
	}
	return &f.presetSaveName
}

// OnEnter 每次进入本页取一次快照（换页时 settingsFrame 清 presetsLoaded）。
func (presetsPage) OnEnter(u *UI, f *settingsForm) {
	if f.presetsLoaded {
		return
	}
	f.presetsLoaded = true
	f.syncPresetsSnapshot()
}

// initPresets 开窗接线：编辑档单行化，取了管理面就顺手拉一次快照。
func (f *settingsForm) initPresets(u *UI) {
	for _, ed := range []*widget.Editor{&f.presetName, &f.presetUser, &f.presetRefs, &f.presetSaveName} {
		ed.SingleLine = true
	}
	f.presets = u.opts.Presets
	f.presetsWired = f.presets != nil
	if f.presetsWired {
		f.syncPresetsSnapshot()
	}
}

// syncPresetsSnapshot 现取一次预设表快照。
func (f *settingsForm) syncPresetsSnapshot() {
	if f.presets == nil {
		f.presetsWired = false
		return
	}
	f.presetsSnap = f.presets.Snapshot()
}

// presetActionButton 预设页动作按钮（按 key 缓存 Clickable）。
func (f *settingsForm) presetActionButton(gtx layout.Context, th *material.Theme, key, label string, kind paperBtnKind) layout.Dimensions {
	btn := f.presetBtns[key]
	if btn == nil {
		btn = new(widget.Clickable)
		f.presetBtns[key] = btn
	}
	return paperButton(th, btn, label, kind, true)(gtx)
}

// presetBtn 取或建一个动作按钮（渲染与事件循环共用同一 key）。
func (f *settingsForm) presetBtn(key string) *widget.Clickable {
	btn := f.presetBtns[key]
	if btn == nil {
		btn = new(widget.Clickable)
		f.presetBtns[key] = btn
	}
	return btn
}

// presetItemRow 预设表一行：名字 + 标签 + 称呼/引用摘要 + 编辑/删除（删除行内二次确认）。
func (f *settingsForm) presetItemRow(gtx layout.Context, th *material.Theme, v PresetView) layout.Dimensions {
	tagKey := "ui.page.presets.user_tag"
	switch {
	case v.Builtin:
		tagKey = "ui.page.presets.builtin_tag"
	case v.Overridden:
		tagKey = "ui.page.presets.override_tag"
	}
	title := v.Name + " · " + i18n.T(tagKey)
	if v.SavedModule != "" {
		title += " · " + i18n.T("ui.page.presets.saved_tag")
	}
	meta := []string{}
	if v.UserName != "" {
		meta = append(meta, i18n.Tf("ui.page.presets.item_user", "name", v.UserName))
	}
	if len(v.Persona) == 0 {
		meta = append(meta, i18n.T("ui.page.presets.item_defaults"))
	} else {
		meta = append(meta, i18n.Tf("ui.page.presets.item_persona", "refs", strings.Join(v.Persona, ", ")))
	}
	body := func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return material.Body1(th, title).Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Label(th, paperMicroSp(th), strings.Join(meta, " · "))
					l.Color = paperOf().text3
					l.MaxLines = 2
					return l.Layout(gtx)
				}),
			)
		})
	}
	if f.presetConfirm == v.Name {
		// 行内删除确认另起一行：确认句 + 两枚钮放不进右侧窄槽，硬塞会把标题挤成一列
		// 一字竖排（离屏实测）。标题与元信息保持整行，确认行在其下。
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(body),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th, i18n.Tf("ui.page.presets.confirm_delete", "name", v.Name))
							l.Color = paperOf().danger
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return f.presetActionButton(gtx, th, "canceldel:"+v.Name,
									i18n.T("ui.page.presets.cancel"), paperBtnSecondary)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return f.presetActionButton(gtx, th, "confirm:"+v.Name,
									i18n.T("ui.page.presets.confirm"), paperBtnDanger)
							})
						}),
					)
				})
			}),
		)
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, body),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return f.presetActionButton(gtx, th, "edit:"+v.Name,
							i18n.T("ui.page.presets.edit"), paperBtnSecondary)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.presetActionButton(gtx, th, "delete:"+v.Name,
						i18n.T("ui.page.presets.delete"), paperBtnDanger)
				}),
			)
		}),
	)
}

// presetFormRow 新建/编辑表单：名字（编辑时只读）、称呼、persona 引用、保存/取消。
func (f *settingsForm) presetFormRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	title := i18n.T("ui.page.presets.form_title_new")
	if f.presetOpen != presetNewKey {
		title = i18n.Tf("ui.page.presets.form_title_edit", "name", f.presetOpen)
	}
	nameControl := func(gtx layout.Context) layout.Dimensions {
		if f.presetOpen == presetNewKey {
			return editorBox(th, &f.presetName, i18n.T("ui.page.presets.name_hint"))(gtx)
		}
		return material.Body1(th, f.presetOpen).Layout(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(paperSection(th, title)),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.presets.name_label"), nameControl)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.presets.user_label"), func(gtx layout.Context) layout.Dimensions {
				return editorBox(th, &f.presetUser, i18n.T("ui.page.presets.user_hint"))(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.presets.refs_label"), func(gtx layout.Context) layout.Dimensions {
				return editorBox(th, &f.presetRefs, i18n.T("ui.page.presets.refs_hint"))(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return f.presetActionButton(gtx, th, "save", i18n.T("ui.page.presets.save"), paperBtnPrimary)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.presetActionButton(gtx, th, "formcancel",
								i18n.T("ui.page.presets.cancel"), paperBtnSecondary)
						})
					}),
				)
			})
		}),
	)
}

// presetSaveRow 从当前会话存为预设：名字输入 + 提交按钮（经 `/preset save` 命令通道）。
func (f *settingsForm) presetSaveRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.presets.save_name_label"), func(gtx layout.Context) layout.Dimensions {
				return editorBox(th, &f.presetSaveName, i18n.T("ui.page.presets.save_name_hint"))(gtx)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.presetActionButton(gtx, th, "savese",
					i18n.T("ui.page.presets.save_from_session"), paperBtnPrimary)
			})
		}),
	)
}

// handlePresetAction 按按钮 key 分派本页动作。
func (f *settingsForm) handlePresetAction(u *UI, key string) {
	switch {
	case key == "new":
		f.presetOpen = presetNewKey
		f.presetConfirm = ""
		f.presetName.SetText("")
		f.presetUser.SetText("")
		f.presetRefs.SetText("")
		f.presetStatus, f.presetErr = "", false
	case key == "refresh":
		f.syncPresetsSnapshot()
		f.presetStatus, f.presetErr = i18n.T("ui.page.presets.status.refreshed"), false
	case key == "save":
		f.savePresetForm()
	case key == "formcancel":
		f.presetOpen = ""
		f.presetStatus, f.presetErr = "", false
	case key == "savese":
		f.savePresetFromSession(u)
	case strings.HasPrefix(key, "edit:"):
		f.openPresetEdit(strings.TrimPrefix(key, "edit:"))
	case strings.HasPrefix(key, "delete:"):
		f.presetConfirm = strings.TrimPrefix(key, "delete:")
	case strings.HasPrefix(key, "canceldel:"):
		f.presetConfirm = ""
	case strings.HasPrefix(key, "confirm:"):
		f.deletePreset(strings.TrimPrefix(key, "confirm:"))
	}
}

// openPresetEdit 把选中预设的值填进编辑表单。
func (f *settingsForm) openPresetEdit(name string) {
	for _, v := range f.presetsSnap.Presets {
		if v.Name != name {
			continue
		}
		f.presetOpen = name
		f.presetConfirm = ""
		f.presetName.SetText(name)
		f.presetUser.SetText(v.UserName)
		f.presetRefs.SetText(strings.Join(v.Persona, ", "))
		f.presetStatus, f.presetErr = "", false
		return
	}
}

// savePresetForm 提交新建/编辑表单（同步落盘 + 热刷新目录）。
func (f *settingsForm) savePresetForm() {
	if f.presets == nil {
		return
	}
	name := f.presetOpen
	if name == presetNewKey {
		name = strings.TrimSpace(f.presetName.Text())
	}
	refs := splitPresetRefs(f.presetRefs.Text())
	if err := f.presets.Save(name, strings.TrimSpace(f.presetUser.Text()), refs); err != nil {
		f.presetStatus, f.presetErr = err.Error(), true
		return
	}
	f.presetOpen = ""
	f.presetStatus, f.presetErr = i18n.Tf("ui.page.presets.status.saved", "name", name), false
	f.syncPresetsSnapshot()
}

// deletePreset 删除预设并按返回的受影响会话拼状态文案。
func (f *settingsForm) deletePreset(name string) {
	if f.presets == nil {
		return
	}
	f.presetConfirm = ""
	res, err := f.presets.Delete(name)
	if err != nil {
		f.presetStatus, f.presetErr = err.Error(), true
		return
	}
	titles := strings.Join(res.Affected, ", ")
	switch {
	case res.RestoredBuiltin && titles != "":
		f.presetStatus = i18n.Tf("ui.page.presets.status.restored_affected", "name", name, "titles", titles)
	case res.RestoredBuiltin:
		f.presetStatus = i18n.Tf("ui.page.presets.status.restored", "name", name)
	case titles != "":
		f.presetStatus = i18n.Tf("ui.page.presets.status.deleted_affected", "name", name, "titles", titles)
	default:
		f.presetStatus = i18n.Tf("ui.page.presets.status.deleted", "name", name)
	}
	f.presetErr = false
	f.syncPresetsSnapshot()
}

// savePresetFromSession 投 `/preset save <名字>` 命令（在会话 goroutine 里读人格文本）。
func (f *settingsForm) savePresetFromSession(u *UI) {
	name := strings.TrimSpace(f.presetSaveName.Text())
	if !postCommand(u, uiCmdPreset, "save", name) {
		f.presetStatus, f.presetErr = i18n.T("ui.common.post_dropped"), true
		return
	}
	f.presetStatus, f.presetErr = i18n.T("ui.page.presets.status.submitted"), false
}

// splitPresetRefs 表单文本 → 引用列表：逗号、分号或空白分隔，去空去重保序。
func splitPresetRefs(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', ';', ' ', '\t', '\n', '\r', '\u3000':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		if seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}
