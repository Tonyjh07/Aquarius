package uigui

// settings_page_backup.go 「备份」页（BACKUP）：目标列表与编辑、测试连接/立即运行/快照、
// 以及恢复向导（连接仓库 → 判定口令 → 选快照 → 新 profile 名 → 进度 → 回执）。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

const backupNewKey = "\x00new"

var backupGroupSelectors = []string{
	"all", "conversations", "conversations:pinned", "config", "memory",
	"characters", "skills", "plugins", "plugin-data", "automation",
}

var backupSchedulePresets = []string{"", "every", "hourly", "daily", "weekly", "monthly", "cron"}

type backupPage struct{}

// backupActionOutcome 备份页一次后台动作的回投（检查连接 / 快照列表 / 恢复向导探测）。
type backupActionOutcome struct {
	kind  string // check / snaps / rconnect
	name  string
	err   error
	snaps []BackupSnapshotView
	probe BackupRestoreProbeResult
}

func (backupPage) Key() string { return "backup" }

func backupPresetLabel(preset string) string {
	switch preset {
	case "":
		return i18n.T("ui.page.backup.schedule_manual")
	case "every":
		return i18n.T("ui.page.backup.sched.every")
	case "hourly":
		return i18n.T("ui.page.backup.sched.hourly")
	case "daily":
		return i18n.T("ui.page.backup.sched.daily")
	case "weekly":
		return i18n.T("ui.page.backup.sched.weekly")
	case "monthly":
		return i18n.T("ui.page.backup.sched.monthly")
	case "cron":
		return i18n.T("ui.page.backup.sched.cron")
	default:
		return preset
	}
}

func restoreStageLabel(stage string) string {
	switch stage {
	case "open_repo", "read_manifest", "download", "finalize":
		return i18n.T("ui.page.backup.restore_stage." + stage)
	default:
		return stage
	}
}

func (f *settingsForm) backupResCh() chan backupActionOutcome {
	if f.backupRes == nil {
		f.backupRes = make(chan backupActionOutcome, 8)
	}
	return f.backupRes
}

// startBackupAsync 把一次远端动作放到后台 goroutine，结果经 backupRes 回投 UI 线程；
// 界面线程只拼参数与读状态，不直接做网络 IO。
func (f *settingsForm) startBackupAsync(kind, name string, status string, fn func() backupActionOutcome) {
	win := f.win
	ch := f.backupResCh()
	f.backupStatusSet(status, false)
	go func() {
		out := fn()
		out.kind, out.name = kind, name
		ch <- out
		if win != nil {
			win.Invalidate()
		}
	}()
}

// drainBackupResults 帧首认领本页后台回投；返回是否改动了状态。
func (f *settingsForm) drainBackupResults() bool {
	if f.backupRes == nil {
		return false
	}
	changed := false
	for {
		select {
		case out := <-f.backupRes:
			changed = true
			f.applyBackupOutcome(out)
		default:
			return changed
		}
	}
}

func (f *settingsForm) applyBackupOutcome(out backupActionOutcome) {
	switch out.kind {
	case "check":
		if out.err != nil {
			f.backupStatusSet(i18n.Tf("ui.page.backup.status.check_failed", "name", out.name, "err", out.err), true)
			return
		}
		f.backupStatusSet(i18n.Tf("ui.page.backup.status.check_ok", "name", out.name), false)
		f.syncBackupSnapshot()
	case "snaps":
		if out.err != nil {
			f.backupStatusSet(out.err.Error(), true)
			return
		}
		f.backupShowSnaps = out.name
		f.backupSnapTitle = i18n.Tf("ui.page.backup.snapshots_title", "name", out.name)
		f.backupSnaps = out.snaps
		f.backupStatusSet("", false)
	case "refresh":
		if out.err != nil {
			f.backupStatusSet(out.err.Error(), true)
			return
		}
		f.syncBackupSnapshot()
		f.backupStatusSet(i18n.T("ui.page.backup.status.refreshed"), false)
	case "rconnect":
		f.applyRestoreProbe(out.probe, out.err)
	}
}

func (backupPage) Rows(f *settingsForm) []rowDesc {
	rows := []rowDesc{{kind: rowBackupNote, text: i18n.T("ui.page.backup.intro")}}
	if !f.backupWired {
		return append(rows, rowDesc{kind: rowBackupNote, text: i18n.T("ui.page.backup.unwired")})
	}
	if len(f.backupSnap.Targets) == 0 {
		rows = append(rows, rowDesc{kind: rowBackupNote, text: i18n.T("ui.page.backup.empty")})
	}
	for i := range f.backupSnap.Targets {
		rows = append(rows, rowDesc{kind: rowBackupTarget, field: i})
	}
	rows = append(rows, rowDesc{kind: rowBackupForm})
	if f.backupShowSnaps != "" {
		rows = append(rows, rowDesc{kind: rowBackupSnapshots})
	}
	rows = append(rows, rowDesc{kind: rowBackupRestore})
	if f.backupStatus != "" {
		rows = append(rows, rowDesc{kind: rowBackupStatus})
	}
	return rows
}

func (backupPage) Body(gtx layout.Context, th *material.Theme, f *settingsForm, rows []rowDesc, i int) (layout.Dimensions, bool) {
	switch rows[i].kind {
	case rowBackupNote:
		return paperNote(th, rows[i].text)(gtx), true
	case rowBackupTarget:
		if rows[i].field < 0 || rows[i].field >= len(f.backupSnap.Targets) {
			return layout.Dimensions{}, true
		}
		return f.backupTargetRow(gtx, th, f.backupSnap.Targets[rows[i].field]), true
	case rowBackupForm:
		return f.backupFormRow(gtx, th), true
	case rowBackupSnapshots:
		return f.backupSnapshotsRow(gtx, th), true
	case rowBackupRestore:
		return f.backupRestoreRow(gtx, th), true
	case rowBackupStatus:
		return sessStatusRow(gtx, th, f.backupStatus, f.backupErr), true
	}
	return layout.Dimensions{}, false
}

func (backupPage) Events(gtx layout.Context, u *UI, f *settingsForm) {
	if !f.backupWired {
		return
	}
	for key, btn := range f.backupBtns {
		for btn.Clicked(gtx) {
			f.handleBackupAction(key)
		}
	}
	f.openPicker(gtx, i18n.T("ui.page.backup.kind_label"), &f.backupKind)
	f.openPicker(gtx, i18n.T("ui.page.backup.schedule_label"), &f.backupSchedPreset)
	f.openPicker(gtx, i18n.T("ui.page.backup.restore_kind"), &f.restoreKind)
	if f.backupSnap.Restore.Running {
		st := f.backup.RestoreState()
		if st != f.backupSnap.Restore {
			f.backupSnap.Restore = st
		}
		if f.win != nil {
			w := f.win
			time.AfterFunc(150*time.Millisecond, w.Invalidate)
		}
	}
}

func (backupPage) FirstEditor(f *settingsForm) *widget.Editor {
	if !f.backupWired || f.backupOpen == "" {
		return nil
	}
	return &f.backupName
}

func (backupPage) OnEnter(u *UI, f *settingsForm) {
	if f.backupLoaded || f.backup == nil {
		return
	}
	f.backupLoaded = true
	f.syncBackupSnapshot()
}

func (f *settingsForm) initBackup(u *UI) {
	f.backup = u.opts.Backup
	f.backupWired = f.backup != nil
	f.backupBtns = map[string]*widget.Clickable{}
	f.backupItems = map[string]*widget.Bool{}
	f.backupConvs = map[string]*widget.Bool{}
	for _, s := range backupGroupSelectors {
		f.backupItems[s] = new(widget.Bool)
	}
	f.backupKind = selectField{displays: []string{i18n.T("ui.page.backup.kind_local"), i18n.T("ui.page.backup.kind_webdav")}, values: []string{"local", "webdav"}}
	disp := make([]string, len(backupSchedulePresets))
	for i, p := range backupSchedulePresets {
		disp[i] = backupPresetLabel(p)
	}
	f.backupSchedPreset = selectField{displays: disp, values: backupSchedulePresets}
	f.restoreKind = selectField{displays: []string{i18n.T("ui.page.backup.kind_local"), i18n.T("ui.page.backup.kind_webdav")}, values: []string{"local", "webdav"}}
	for _, ed := range []*widget.Editor{&f.backupName, &f.backupDir, &f.backupURL, &f.backupUser, &f.backupPass,
		&f.backupPassphrase, &f.backupPrefix, &f.backupExtra, &f.backupSchedEvery, &f.backupSchedAt,
		&f.backupSchedDay, &f.backupSchedCron, &f.backupSchedTZ, &f.backupSchedJitter, &f.backupKeepN,
		&f.restoreDir, &f.restoreURL, &f.restoreUser, &f.restorePass, &f.restorePrefix, &f.restorePassphrase, &f.restoreInto} {
		ed.SingleLine = true
	}
	f.restorePassphrase.Mask = '•'
	f.backupEnabled.Value = true
	f.backupKeepN.SetText(strconv.Itoa(7))
	if f.backupWired {
		f.syncBackupSnapshot()
	}
}

func (f *settingsForm) syncBackupSnapshot() {
	if f.backup == nil {
		f.backupWired = false
		return
	}
	f.backupSnap = f.backup.Snapshot()
}

func (f *settingsForm) backupBtn(key string) *widget.Clickable {
	b := f.backupBtns[key]
	if b == nil {
		b = new(widget.Clickable)
		f.backupBtns[key] = b
	}
	return b
}

func (f *settingsForm) backupButton(gtx layout.Context, th *material.Theme, key, label string, kind paperBtnKind) layout.Dimensions {
	return paperButton(th, f.backupBtn(key), label, kind, true)(gtx)
}

func (f *settingsForm) backupStatusSet(msg string, isErr bool) {
	f.backupStatus, f.backupErr = msg, isErr
}

func (f *settingsForm) backupTargetRow(gtx layout.Context, th *material.Theme, v BackupTargetView) layout.Dimensions {
	enc := v.Status.EncryptionText
	if enc == "" {
		enc = i18n.T("ui.page.backup.enc_unknown")
	}
	state := i18n.T("backup.cmd.disabled")
	if v.Enabled {
		state = i18n.T("backup.cmd.enabled")
	}
	title := fmt.Sprintf("%s · %s · %s · %s", v.Name, v.Kind, state, enc)
	var lines []string
	lines = append(lines, i18n.Tf("ui.page.backup.items_line", "items", strings.Join(v.Items, ", ")))
	if v.Status.ScheduleText != "" {
		lines = append(lines, i18n.Tf("backup.cmd.schedule", "desc", v.Status.ScheduleText))
	}
	if v.Passphrase == "" {
		lines = append(lines, i18n.T("ui.page.backup.plain_warn"))
	}
	if v.Status.StatusText != "" {
		lines = append(lines, v.Status.StatusText)
	}
	body := []layout.FlexChild{
		layout.Rigid(material.Body1(th, title).Layout),
	}
	for _, ln := range lines {
		line := ln
		body = append(body, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, line)(gtx)
		}))
	}
	body = append(body, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			actions := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.backupButton(gtx, th, "edit:"+v.Name, i18n.T("ui.page.backup.edit"), paperBtnSecondary)
				}),
			}
			if v.Active {
				// 未在启动期加载的目标（新增或改名、重启后生效）没有运行期服务可调用，
				// 不摆会报未知目标的按钮。
				actions = append(actions,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.backupButton(gtx, th, "check:"+v.Name, i18n.T("ui.page.backup.check"), paperBtnSecondary)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.backupButton(gtx, th, "run:"+v.Name, i18n.T("ui.page.backup.run"), paperBtnSecondary)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.backupButton(gtx, th, "snaps:"+v.Name, i18n.T("ui.page.backup.snapshots"), paperBtnSecondary)
						})
					}),
				)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, actions...)
		})
	}))
	if f.backupConfirmDel == v.Name {
		body = append(body, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(material.Body2(th, i18n.Tf("ui.page.backup.confirm_delete", "name", v.Name)).Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.backupButton(gtx, th, "confirmdel:"+v.Name, i18n.T("ui.page.backup.delete"), paperBtnDanger)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.backupButton(gtx, th, "canceldel", i18n.T("ui.page.backup.cancel"), paperBtnSecondary)
						})
					}),
				)
			})
		}))
	} else {
		body = append(body, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.backupButton(gtx, th, "delete:"+v.Name, i18n.T("ui.page.backup.delete"), paperBtnDanger)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, body...)
}

func (f *settingsForm) backupFormRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.backupButton(gtx, th, "add", i18n.T("ui.page.backup.add"), paperBtnPrimary)
			})
		}),
	}
	if f.backupOpen == "" {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	title := i18n.T("ui.page.backup.form_new")
	if f.backupOpen != backupNewKey {
		title = i18n.Tf("ui.page.backup.form_edit", "name", f.backupOpen)
	}
	add := func(w layout.Widget) {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, w)
		}))
	}
	children = append(children, layout.Rigid(paperSection(th, title)))
	add(func(gtx layout.Context) layout.Dimensions {
		if f.backupOpen == backupNewKey {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.name_label"), editorBox(th, &f.backupName, i18n.T("ui.page.backup.name_hint")))
		}
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.name_label"), material.Body1(th, f.backupOpen).Layout)
	})
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.kind_label"), selectBtn(th, &f.backupKind))
	})
	f.backupStorageFields(th, add)
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.passphrase_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(editorBox(th, &f.backupPassphrase, i18n.T("ui.page.backup.passphrase_hint"))),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					msg := i18n.T("ui.page.backup.plain_warn")
					if strings.TrimSpace(f.backupPassphrase.Text()) != "" {
						msg = i18n.T("ui.page.backup.encrypted_hint")
					}
					return paperNote(th, msg)(gtx)
				}),
			)
		})
	})
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.items_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return capCheck(th, f.backupItems["all"], i18n.T("ui.page.backup.item_all"))(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return paperNote(th, i18n.T("ui.page.backup.item_all_hint"))(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.backupGroupChecks(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return paperNote(th, i18n.T("ui.page.backup.conv_list_title"))(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.backupConvChecks(gtx, th)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return editorBox(th, &f.backupExtra, i18n.T("ui.page.backup.extra_items_hint"))(gtx)
				}),
			)
		})
	})
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.schedule_label"), selectBtn(th, &f.backupSchedPreset))
	})
	f.backupScheduleFields(th, add)
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.keep_label"), editorBox(th, &f.backupKeepN, i18n.T("ui.page.backup.keep_hint")))
	})
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.enabled_label"), func(gtx layout.Context) layout.Dimensions {
			return capCheck(th, &f.backupEnabled, i18n.T("ui.page.backup.enabled_check"))(gtx)
		})
	})
	add(func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.backupButton(gtx, th, "save", i18n.T("ui.page.backup.save"), paperBtnPrimary)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return f.backupButton(gtx, th, "formcancel", i18n.T("ui.page.backup.cancel"), paperBtnSecondary)
				})
			}),
		)
	})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (f *settingsForm) backupStorageFields(th *material.Theme, add func(layout.Widget)) {
	if f.backupKind.value() == "webdav" {
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.url_label"), editorBox(th, &f.backupURL, i18n.T("ui.page.backup.url_hint")))
		})
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.allow_http_label"), func(gtx layout.Context) layout.Dimensions {
				return capCheck(th, &f.backupAllowHTTP, i18n.T("ui.page.backup.allow_http_check"))(gtx)
			})
		})
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.user_label"), editorBox(th, &f.backupUser, i18n.T("ui.page.backup.user_hint")))
		})
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.webdav_pass_label"), editorBox(th, &f.backupPass, i18n.T("ui.page.backup.secret_ref_hint")))
		})
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.prefix_label"), editorBox(th, &f.backupPrefix, i18n.T("ui.page.backup.prefix_hint")))
		})
		return
	}
	add(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.dir_label"), editorBox(th, &f.backupDir, i18n.T("ui.page.backup.dir_hint")))
	})
}

func (f *settingsForm) backupScheduleFields(th *material.Theme, add func(layout.Widget)) {
	preset := f.backupSchedPreset.value()
	if preset == "every" {
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.every_label"), editorBox(th, &f.backupSchedEvery, i18n.T("ui.page.backup.every_hint")))
		})
	}
	if preset == "hourly" || preset == "daily" || preset == "weekly" || preset == "monthly" {
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.at_label"), editorBox(th, &f.backupSchedAt, i18n.T("ui.page.backup.at_hint")))
		})
	}
	if preset == "weekly" || preset == "monthly" {
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.day_label"), editorBox(th, &f.backupSchedDay, i18n.T("ui.page.backup.day_hint")))
		})
	}
	if preset == "cron" {
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.cron_label"), editorBox(th, &f.backupSchedCron, i18n.T("ui.page.backup.cron_hint")))
		})
	}
	if preset != "" {
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.tz_label"), editorBox(th, &f.backupSchedTZ, i18n.T("ui.page.backup.tz_hint")))
		})
		add(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.jitter_label"), editorBox(th, &f.backupSchedJitter, i18n.T("ui.page.backup.jitter_hint")))
		})
	}
}

func (f *settingsForm) backupGroupChecks(gtx layout.Context, th *material.Theme) layout.Dimensions {
	children := make([]layout.FlexChild, 0, len(backupGroupSelectors)-1)
	for _, s := range backupGroupSelectors {
		if s == "all" {
			continue
		}
		sel := s
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return capCheck(th, f.backupItems[sel], i18n.T("ui.page.backup.item."+strings.NewReplacer(":", "_", "-", "_").Replace(sel)))(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (f *settingsForm) backupConvChecks(gtx layout.Context, th *material.Theme) layout.Dimensions {
	if len(f.backupSnap.Conversations) == 0 {
		return paperNote(th, i18n.T("ui.page.backup.no_conversations"))(gtx)
	}
	children := make([]layout.FlexChild, 0, len(f.backupSnap.Conversations))
	for _, c := range f.backupSnap.Conversations {
		id := c.ID
		cb := f.backupConvs[id]
		if cb == nil {
			cb = new(widget.Bool)
			f.backupConvs[id] = cb
		}
		label := c.Title + " (" + id + ")"
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return capCheck(th, cb, label)(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (f *settingsForm) backupSnapshotsRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	children := []layout.FlexChild{
		layout.Rigid(paperSection(th, f.backupSnapTitle)),
	}
	if len(f.backupSnaps) == 0 {
		children = append(children, layout.Rigid(paperNote(th, i18n.T("backup.cmd.list.none"))))
	}
	for _, sn := range f.backupSnaps {
		line := i18n.Tf("backup.cmd.list.row", "id", sn.ID, "time", sn.CreatedAt,
			"conversations", sn.Conversations, "files", sn.Files, "bytes", sn.Bytes, "profile", sn.Profile)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, line)(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (f *settingsForm) backupRestoreRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	children := []layout.FlexChild{
		layout.Rigid(paperSection(th, i18n.T("ui.page.backup.restore_section"))),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, i18n.T("ui.page.backup.restore_intro"))(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.restore_kind"), selectBtn(th, &f.restoreKind))
		}),
	}
	children = f.restoreConnFields(th, children)
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return f.fieldRow(gtx, th, i18n.T("ui.page.backup.restore_passphrase"), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(editorBox(th, &f.restorePassphrase, i18n.T("ui.page.backup.restore_passphrase_hint"))),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return paperNote(th, i18n.T("ui.page.backup.restore_passphrase_note"))(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.backupButton(gtx, th, "rconnect", i18n.T("ui.page.backup.restore_connect"), paperBtnPrimary)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return f.backupButton(gtx, th, "rreset", i18n.T("ui.page.backup.restore_reset"), paperBtnSecondary)
					})
				}),
			)
		}),
	)
	if f.restoreNeedsPass {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, i18n.T("ui.page.backup.restore_needs_pass"))(gtx)
		}))
	}
	if f.restoreProbed {
		encText := i18n.T("ui.page.backup.enc_plain")
		if f.restoreEnc == "aes-256-gcm" {
			encText = i18n.T("backup.enc.encrypted")
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, i18n.Tf("ui.page.backup.restore_repo_mode", "mode", encText))(gtx)
		}))
		if len(f.restoreSnaps) == 0 {
			children = append(children, layout.Rigid(paperNote(th, i18n.T("backup.cmd.list.none"))))
		}
		for _, sn := range f.restoreSnaps {
			id := sn.ID
			line := i18n.Tf("backup.cmd.list.row", "id", sn.ID, "time", sn.CreatedAt,
				"conversations", sn.Conversations, "files", sn.Files, "bytes", sn.Bytes, "profile", sn.Profile)
			if f.restoreSnapID == id {
				line += " " + i18n.T("ui.page.backup.selected_mark")
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return f.backupButton(gtx, th, "rsnap:"+id, i18n.T("ui.page.backup.select_snapshot"), paperBtnSecondary)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return paperNote(th, line)(gtx)
					}),
				)
			}))
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.backup.restore_into"), editorBox(th, &f.restoreInto, i18n.T("ui.page.backup.restore_into_hint")))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.backupButton(gtx, th, "rstart", i18n.T("ui.page.backup.restore_start"), paperBtnPrimary)
			}),
		)
	}
	children = f.restoreOutcomeRows(th, children)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (f *settingsForm) restoreConnFields(th *material.Theme, children []layout.FlexChild) []layout.FlexChild {
	if f.restoreKind.value() == "webdav" {
		return append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.backup.url_label"), editorBox(th, &f.restoreURL, i18n.T("ui.page.backup.url_hint")))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.backup.allow_http_label"), func(gtx layout.Context) layout.Dimensions {
					return capCheck(th, &f.restoreAllowHTTP, i18n.T("ui.page.backup.allow_http_check"))(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.backup.user_label"), editorBox(th, &f.restoreUser, i18n.T("ui.page.backup.user_hint")))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.backup.webdav_pass_label"), editorBox(th, &f.restorePass, i18n.T("ui.page.backup.secret_ref_hint")))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return f.fieldRow(gtx, th, i18n.T("ui.page.backup.prefix_label"), editorBox(th, &f.restorePrefix, i18n.T("ui.page.backup.prefix_hint")))
			}),
		)
	}
	return append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return f.fieldRow(gtx, th, i18n.T("ui.page.backup.dir_label"), editorBox(th, &f.restoreDir, i18n.T("ui.page.backup.dir_hint")))
	}))
}

func (f *settingsForm) restoreOutcomeRows(th *material.Theme, children []layout.FlexChild) []layout.FlexChild {
	if f.backupSnap.Restore.Running {
		return append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return sessStatusRow(gtx, th, i18n.Tf("ui.page.backup.restore_progress",
				"stage", restoreStageLabel(f.backupSnap.Restore.Stage), "done", f.backupSnap.Restore.Done, "total", f.backupSnap.Restore.Total), false)
		}))
	}
	if f.backupSnap.Restore.Error != "" {
		return append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return sessStatusRow(gtx, th, f.backupSnap.Restore.Error, true)
		}))
	}
	r := f.backupSnap.Restore.Receipt
	if r == nil {
		return children
	}
	children = append(children,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, i18n.Tf("cmd.backup.restore.done", "profile", r.NewProfile))(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, i18n.Tf("cmd.backup.restore.stats", "conversations", r.Conversations, "files", r.Files, "bytes", r.Bytes))(gtx)
		}),
	)
	if len(r.SecretRefs) > 0 {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return paperNote(th, i18n.Tf("cmd.backup.restore.secrets", "names", strings.Join(r.SecretRefs, ", ")))(gtx)
		}))
	}
	return append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return paperNote(th, i18n.Tf("cmd.backup.restore.switch", "profile", r.NewProfile))(gtx)
	}))
}

func splitBackupItems(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ',', ';', '\n', '\r':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, v := range fields {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func (f *settingsForm) resetBackupForm() {
	f.backupOpen = backupNewKey
	f.backupConfirmDel = ""
	f.backupName.SetText("")
	f.backupDir.SetText("")
	f.backupURL.SetText("")
	f.backupUser.SetText("")
	f.backupPass.SetText("")
	f.backupPassphrase.SetText("")
	f.backupPrefix.SetText("")
	f.backupExtra.SetText("")
	f.backupKind.setValue("local")
	f.backupSchedPreset.setValue("")
	f.backupSchedEvery.SetText("")
	f.backupSchedAt.SetText("")
	f.backupSchedDay.SetText("")
	f.backupSchedCron.SetText("")
	f.backupSchedTZ.SetText("")
	f.backupSchedJitter.SetText("")
	f.backupKeepN.SetText(strconv.Itoa(7))
	f.backupEnabled.Value = true
	f.backupAllowHTTP.Value = false
	for _, cb := range f.backupItems {
		cb.Value = false
	}
	f.backupItems["all"].Value = true
	for _, cb := range f.backupConvs {
		cb.Value = false
	}
	f.backupStatusSet("", false)
}

func (f *settingsForm) handleBackupAction(key string) {
	switch {
	case key == "add":
		f.resetBackupForm()
	case key == "formcancel":
		f.backupOpen = ""
		f.backupStatusSet("", false)
	case key == "save":
		f.saveBackupForm()
	case key == "refresh":
		admin := f.backup
		f.startBackupAsync("refresh", "", i18n.T("ui.page.backup.status.refreshing"), func() backupActionOutcome {
			return backupActionOutcome{err: admin.RefreshStatus()}
		})
	case strings.HasPrefix(key, "edit:"):
		f.openBackupEdit(strings.TrimPrefix(key, "edit:"))
	case strings.HasPrefix(key, "delete:"):
		f.backupConfirmDel = strings.TrimPrefix(key, "delete:")
	case key == "canceldel":
		f.backupConfirmDel = ""
	case strings.HasPrefix(key, "confirmdel:"):
		name := strings.TrimPrefix(key, "confirmdel:")
		f.backupConfirmDel = ""
		if err := f.backup.DeleteTarget(name); err != nil {
			f.backupStatusSet(err.Error(), true)
			return
		}
		f.backupStatusSet(i18n.Tf("ui.page.backup.status.deleted", "name", name), false)
		f.syncBackupSnapshot()
	case strings.HasPrefix(key, "check:"):
		name := strings.TrimPrefix(key, "check:")
		admin := f.backup
		f.startBackupAsync("check", name, i18n.Tf("ui.page.backup.status.checking", "name", name), func() backupActionOutcome {
			return backupActionOutcome{err: admin.CheckTarget(name)}
		})
	case strings.HasPrefix(key, "run:"):
		name := strings.TrimPrefix(key, "run:")
		if err := f.backup.RunTarget(name); err != nil {
			f.backupStatusSet(err.Error(), true)
			return
		}
		f.backupStatusSet(i18n.Tf("ui.page.backup.status.run_started", "name", name), false)
		f.syncBackupSnapshot()
	case strings.HasPrefix(key, "snaps:"):
		name := strings.TrimPrefix(key, "snaps:")
		if f.backupShowSnaps == name {
			f.backupShowSnaps = ""
			return
		}
		admin := f.backup
		f.startBackupAsync("snaps", name, i18n.Tf("ui.page.backup.status.snapshots_loading", "name", name), func() backupActionOutcome {
			list, err := admin.Snapshots(name)
			return backupActionOutcome{snaps: list, err: err}
		})
	case key == "rconnect":
		f.connectRestore()
	case key == "rreset":
		if f.backup != nil {
			if err := f.backup.ResetRestore(); err != nil {
				f.backupStatusSet(err.Error(), true)
				return
			}
		}
		f.backupSnap.Restore = BackupRestoreState{}
		f.restoreNeedsPass = false
		f.restoreProbed = false
		f.restoreStatus, f.restoreErr = "", false
		f.restoreSnaps = nil
		f.restoreSnapID = ""
		f.restoreInto.SetText("")
		f.restorePassphrase.SetText("")
		f.backupStatusSet("", false)
	case strings.HasPrefix(key, "rsnap:"):
		f.restoreSnapID = strings.TrimPrefix(key, "rsnap:")
	case key == "rstart":
		f.startRestore()
	}
}

func (f *settingsForm) saveBackupForm() {
	if f.backup == nil {
		return
	}
	name := f.backupOpen
	orig := f.backupOpen
	if f.backupOpen == backupNewKey {
		name = strings.TrimSpace(f.backupName.Text())
		orig = ""
	}
	items := splitBackupItems(f.backupExtra.Text())
	for _, s := range backupGroupSelectors {
		if cb := f.backupItems[s]; cb != nil && cb.Value {
			items = append(items, s)
		}
	}
	if f.backupItems["all"].Value {
		// 「all」与其他项互斥：只保留 all 与额外手写项（若额外项为空则只有 all）。
		var extra []string
		for _, it := range splitBackupItems(f.backupExtra.Text()) {
			extra = append(extra, it)
		}
		items = append([]string{"all"}, extra...)
	}
	for _, c := range f.backupSnap.Conversations {
		if cb := f.backupConvs[c.ID]; cb != nil && cb.Value {
			items = append(items, "conversations:"+c.ID)
		}
	}
	// 去重
	seen := map[string]bool{}
	uniq := make([]string, 0, len(items))
	for _, it := range items {
		if it != "" && !seen[it] {
			seen[it] = true
			uniq = append(uniq, it)
		}
	}
	in := BackupTargetInput{
		OriginalName: orig, Name: name, Kind: f.backupKind.value(), Enabled: f.backupEnabled.Value,
		Items: uniq, Keep: 0, Passphrase: strings.TrimSpace(f.backupPassphrase.Text()),
		Options: BackupOptionsView{Dir: strings.TrimSpace(f.backupDir.Text()), URL: strings.TrimSpace(f.backupURL.Text()),
			AllowHTTP: f.backupAllowHTTP.Value, Username: strings.TrimSpace(f.backupUser.Text()),
			Password: strings.TrimSpace(f.backupPass.Text()), Prefix: strings.TrimSpace(f.backupPrefix.Text())},
	}
	if k, err := strconv.Atoi(strings.TrimSpace(f.backupKeepN.Text())); err == nil && k > 0 {
		in.Keep = k
	}
	if preset := f.backupSchedPreset.value(); preset != "" {
		s := &BackupScheduleView{Preset: preset, Every: strings.TrimSpace(f.backupSchedEvery.Text()),
			At: strings.TrimSpace(f.backupSchedAt.Text()), Cron: strings.TrimSpace(f.backupSchedCron.Text()),
			TZ: strings.TrimSpace(f.backupSchedTZ.Text()), Jitter: strings.TrimSpace(f.backupSchedJitter.Text())}
		if d, err := strconv.Atoi(strings.TrimSpace(f.backupSchedDay.Text())); err == nil {
			s.Day = d
		}
		in.Schedule = s
	}
	if err := f.backup.SaveTarget(in); err != nil {
		f.backupStatusSet(err.Error(), true)
		return
	}
	f.backupOpen = ""
	f.backupStatusSet(i18n.Tf("ui.page.backup.status.saved", "name", name), false)
	f.syncBackupSnapshot()
}

func (f *settingsForm) openBackupEdit(name string) {
	for _, v := range f.backupSnap.Targets {
		if v.Name != name {
			continue
		}
		f.backupOpen = name
		f.backupConfirmDel = ""
		f.backupName.SetText(name)
		f.backupKind.setValue(v.Kind)
		f.backupEnabled.Value = v.Enabled
		f.backupDir.SetText(v.Options.Dir)
		f.backupURL.SetText(v.Options.URL)
		f.backupAllowHTTP.Value = v.Options.AllowHTTP
		f.backupUser.SetText(v.Options.Username)
		f.backupPass.SetText(v.Options.Password)
		f.backupPrefix.SetText(v.Options.Prefix)
		f.backupPassphrase.SetText(v.Passphrase)
		f.backupKeepN.SetText(strconv.Itoa(v.Keep))
		f.backupExtra.SetText("")
		for _, cb := range f.backupItems {
			cb.Value = false
		}
		for _, cb := range f.backupConvs {
			cb.Value = false
		}
		for _, it := range v.Items {
			if cb, ok := f.backupItems[it]; ok {
				cb.Value = true
				continue
			}
			if id, ok := strings.CutPrefix(it, "conversations:"); ok {
				if cb := f.backupConvs[id]; cb != nil {
					cb.Value = true
					continue
				}
			}
			extra := f.backupExtra.Text()
			if extra != "" {
				extra += ", "
			}
			f.backupExtra.SetText(extra + it)
		}
		if v.Schedule == nil {
			f.backupSchedPreset.setValue("")
			f.backupSchedEvery.SetText("")
			f.backupSchedAt.SetText("")
			f.backupSchedDay.SetText("")
			f.backupSchedCron.SetText("")
			f.backupSchedTZ.SetText("")
			f.backupSchedJitter.SetText("")
		} else {
			s := v.Schedule
			f.backupSchedPreset.setValue(s.Preset)
			f.backupSchedEvery.SetText(s.Every)
			f.backupSchedAt.SetText(s.At)
			if s.Day > 0 {
				f.backupSchedDay.SetText(strconv.Itoa(s.Day))
			} else {
				f.backupSchedDay.SetText("")
			}
			f.backupSchedCron.SetText(s.Cron)
			f.backupSchedTZ.SetText(s.TZ)
			f.backupSchedJitter.SetText(s.Jitter)
		}
		f.backupStatusSet("", false)
		return
	}
}

func (f *settingsForm) restoreInput() BackupRestoreInput {
	kind := f.restoreKind.value()
	return BackupRestoreInput{Kind: kind, Passphrase: strings.TrimSpace(f.restorePassphrase.Text()),
		Options: BackupOptionsView{Dir: strings.TrimSpace(f.restoreDir.Text()), URL: strings.TrimSpace(f.restoreURL.Text()),
			AllowHTTP: f.restoreAllowHTTP.Value, Username: strings.TrimSpace(f.restoreUser.Text()),
			Password: strings.TrimSpace(f.restorePass.Text()), Prefix: strings.TrimSpace(f.restorePrefix.Text())}}
}

func suggestedRestoreProfile() string {
	return "restored-" + time.Now().Format("20060102-150405")
}

func (f *settingsForm) connectRestore() {
	if f.backup == nil {
		return
	}
	input := f.restoreInput() // 编辑档在界面线程读取后再进后台
	admin := f.backup
	f.startBackupAsync("rconnect", "", i18n.T("ui.page.backup.status.connecting"), func() backupActionOutcome {
		res, err := admin.ProbeRestore(input)
		return backupActionOutcome{probe: res, err: err}
	})
}

func (f *settingsForm) applyRestoreProbe(res BackupRestoreProbeResult, err error) {
	if err != nil {
		f.restoreProbed = false
		f.restoreNeedsPass = false
		f.restoreStatus, f.restoreErr = err.Error(), true
		f.backupStatusSet(err.Error(), true)
		return
	}
	f.restoreEnc = res.Encryption
	if res.NeedsPassphrase {
		f.restoreNeedsPass = true
		f.restoreProbed = false
		f.restoreSnaps = nil
		msg := i18n.T("ui.page.backup.restore_needs_pass")
		f.restoreStatus, f.restoreErr = msg, false
		f.backupStatusSet(msg, false)
		return
	}
	f.restoreNeedsPass = false
	f.restoreProbed = true
	f.restoreSnaps = res.Snapshots
	f.restoreSnapID = ""
	if len(res.Snapshots) > 0 {
		f.restoreSnapID = res.Snapshots[0].ID
	}
	if strings.TrimSpace(f.restoreInto.Text()) == "" {
		f.restoreInto.SetText(suggestedRestoreProfile())
	}
	msg := i18n.Tf("ui.page.backup.status.connected", "count", len(res.Snapshots))
	f.restoreStatus, f.restoreErr = msg, false
	f.backupStatusSet(msg, false)
}

func (f *settingsForm) startRestore() {
	if f.backup == nil {
		return
	}
	if !f.restoreProbed {
		f.backupStatusSet(i18n.T("ui.page.backup.err.connect_first"), true)
		return
	}
	if len(f.restoreSnaps) == 0 || f.restoreSnapID == "" {
		f.backupStatusSet(i18n.T("ui.page.backup.err.no_snapshot"), true)
		return
	}
	if strings.TrimSpace(f.restoreInto.Text()) == "" {
		f.backupStatusSet(i18n.T("backup.ui.err.restore_name"), true)
		return
	}
	req := BackupRestoreRequest{Input: f.restoreInput(), SnapshotID: f.restoreSnapID, Into: strings.TrimSpace(f.restoreInto.Text())}
	if err := f.backup.StartRestore(req); err != nil {
		f.backupStatusSet(err.Error(), true)
		return
	}
	f.backupSnap.Restore = f.backup.RestoreState()
	f.backupStatusSet(i18n.T("ui.page.backup.status.restore_started"), false)
}
