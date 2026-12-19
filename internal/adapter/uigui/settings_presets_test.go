package uigui

// settings_presets_test.go 预设页（PRESET）与本会话页预设绑定入口的行为测试。

import (
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func presetsForm(t *testing.T, admin PresetsAdmin) (*settingsForm, *UI) {
	t.Helper()
	u := newHeadless(t, Options{Presets: admin})
	f := newSettingsForm(u)
	f.page = pagePresets
	return f, u
}

func presetSnap() PresetsSnapshot {
	return PresetsSnapshot{
		Presets: []PresetView{
			{Name: "direct", Builtin: true},
			{Name: "work", Overridden: false, UserName: "Ming", Persona: []string{"@default", "work"}, SavedModule: "preset.work"},
		},
		ModuleNames:    []string{"work"},
		BuiltinRefs:    []string{"@default", "@env"},
		GlobalUserName: "User",
		GlobalPersona:  []string{"@default", "@env"},
	}
}

// TestPresetsPageRows 行计划：两条预设 + 新建/刷新 + 存为预设区；展开表单与状态行按需出现。
func TestPresetsPageRows(t *testing.T) {
	t.Parallel()
	admin := &fakePresetsAdmin{snap: presetSnap()}
	f, _ := presetsForm(t, admin)
	if n := countRowKind(f.pageRows(pagePresets), rowPresetItem); n != 2 {
		t.Fatalf("预设行数 = %d, want 2", n)
	}
	for _, k := range []rowKind{rowPresetNote, rowPresetNew, rowPresetSaveNote, rowPresetSaveRow} {
		if !hasRowKind(f.pageRows(pagePresets), k) {
			t.Errorf("缺行型 %v", k)
		}
	}
	if hasRowKind(f.pageRows(pagePresets), rowPresetForm) || hasRowKind(f.pageRows(pagePresets), rowPresetStatus) {
		t.Error("未展开表单/无反馈时不该出现表单与状态行")
	}
	f.presetOpen = presetNewKey
	f.presetStatus = "ok"
	rows := f.pageRows(pagePresets)
	if !hasRowKind(rows, rowPresetForm) || !hasRowKind(rows, rowPresetStatus) {
		t.Error("展开表单与反馈后应出现对应行")
	}
}

// TestPresetsPageUnwired 未接线：只给说明，不出现管理入口。
func TestPresetsPageUnwired(t *testing.T) {
	t.Parallel()
	f, _ := presetsForm(t, nil)
	rows := f.pageRows(pagePresets)
	if !hasRowKind(rows, rowPresetNote) {
		t.Fatal("未接线应有说明行")
	}
	for _, k := range []rowKind{rowPresetItem, rowPresetNew, rowPresetForm, rowPresetSaveRow} {
		if hasRowKind(rows, k) {
			t.Errorf("未接线不该出现行型 %v", k)
		}
	}
}

// TestPresetsPageEditAndSave 编辑回填、保存提交名字/称呼/引用（引用去重保序）、错误保留表单。
func TestPresetsPageEditAndSave(t *testing.T) {
	t.Parallel()
	admin := &fakePresetsAdmin{snap: presetSnap()}
	f, u := presetsForm(t, admin)
	f.handlePresetAction(u, "edit:work")
	if f.presetOpen != "work" || f.presetUser.Text() != "Ming" || f.presetRefs.Text() != "@default, work" {
		t.Fatalf("编辑回填 = open:%q user:%q refs:%q", f.presetOpen, f.presetUser.Text(), f.presetRefs.Text())
	}
	f.presetRefs.SetText("@default, work work\n@env")
	f.handlePresetAction(u, "save")
	if len(admin.saved) != 1 {
		t.Fatalf("保存次数 = %d", len(admin.saved))
	}
	got := admin.saved[0]
	if got.Name != "work" || got.UserName != "Ming" {
		t.Fatalf("保存参数 = %+v", got)
	}
	if strings.Join(got.Persona, ",") != "@default,work,@env" {
		t.Fatalf("引用 = %v", got.Persona)
	}
	if f.presetOpen != "" || f.presetErr || f.presetStatus == "" {
		t.Fatalf("保存成功后的状态 = open:%q err:%v status:%q", f.presetOpen, f.presetErr, f.presetStatus)
	}

	f.handlePresetAction(u, "new")
	if f.presetOpen != presetNewKey || f.presetName.Text() != "" {
		t.Fatalf("新建表单 = open:%q name:%q", f.presetOpen, f.presetName.Text())
	}
	f.presetName.SetText(" work2 ")
	f.presetUser.SetText("")
	f.presetRefs.SetText("@default")
	admin.err = errPresetFake
	f.handlePresetAction(u, "save")
	if !f.presetErr || f.presetOpen != presetNewKey {
		t.Fatal("保存失败应保留表单并标红")
	}
	admin.err = nil
	f.handlePresetAction(u, "formcancel")
	if f.presetOpen != "" {
		t.Fatal("取消应收起表单")
	}
}

// TestPresetsPageDelete 删除先二次确认，成功带受影响会话，恢复内置有单独文案。
func TestPresetsPageDelete(t *testing.T) {
	t.Parallel()
	admin := &fakePresetsAdmin{snap: presetSnap()}
	f, u := presetsForm(t, admin)
	f.handlePresetAction(u, "delete:work")
	if f.presetConfirm != "work" {
		t.Fatalf("确认态 = %q", f.presetConfirm)
	}
	f.handlePresetAction(u, "canceldel:work")
	if f.presetConfirm != "" {
		t.Fatal("取消应清确认态")
	}
	f.handlePresetAction(u, "delete:work")
	admin.deleteRes = PresetDeleteResult{Affected: []string{"会话一", "会话二"}}
	f.handlePresetAction(u, "confirm:work")
	if len(admin.deleted) != 1 || admin.deleted[0] != "work" {
		t.Fatalf("删除调用 = %v", admin.deleted)
	}
	want := i18n.Tf("ui.page.presets.status.deleted_affected", "name", "work", "titles", "会话一, 会话二")
	if f.presetStatus != want || f.presetErr {
		t.Fatalf("删除反馈 = %q, want %q", f.presetStatus, want)
	}
	admin.deleteRes = PresetDeleteResult{RestoredBuiltin: true}
	f.handlePresetAction(u, "confirm:direct")
	want = i18n.Tf("ui.page.presets.status.restored", "name", "direct")
	if f.presetStatus != want {
		t.Fatalf("恢复内置反馈 = %q, want %q", f.presetStatus, want)
	}
	admin.err = errPresetFake
	f.handlePresetAction(u, "confirm:work")
	if !f.presetErr || f.presetStatus != errPresetFake.Error() {
		t.Fatalf("删除失败反馈 = err:%v status:%q", f.presetErr, f.presetStatus)
	}
}

// TestPresetsSaveFromSessionPostsCommand 存为预设走 /preset save 命令通道。
func TestPresetsSaveFromSessionPostsCommand(t *testing.T) {
	t.Parallel()
	admin := &fakePresetsAdmin{snap: presetSnap()}
	u := &UI{inCh: make(chan port.UserInput, 4)}
	f := newSettingsFormState()
	f.presets = admin
	f.presetsWired = true
	f.syncPresetsSnapshot()
	f.presetSaveName.SetText(" mytmpl ")
	f.handlePresetAction(u, "savese")
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != uiCmdPreset {
			t.Fatalf("命令 = %+v", in.Command)
		}
		if len(in.Command.Args) != 2 || in.Command.Args[0] != "save" || in.Command.Args[1] != "mytmpl" {
			t.Fatalf("参数 = %v", in.Command.Args)
		}
	default:
		t.Fatal("未投递 /preset save 命令")
	}
	if f.presetErr {
		t.Fatal("投递成功不该是错误态")
	}
	// 通道满（投不出去）要红字说明，不能假装已经提交。
	u2 := &UI{inCh: make(chan port.UserInput, 1)}
	u2.inCh <- port.UserInput{}
	f.handlePresetAction(u2, "savese")
	if !f.presetErr {
		t.Fatal("命令投不出去应为错误态")
	}
}

// TestSessionPresetSwitchPostsCommand 本会话页切预设经 /preset 命令（不直接 Patch），空值 = global。
func TestSessionPresetSwitchPostsCommand(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView()}
	u := newHeadless(t, Options{Session: admin})
	u.inCh = make(chan port.UserInput, 4)
	f := newSettingsForm(u)
	gtx := renderSessionPage(t, f)
	f.sess.preset.SetText(" work ")
	f.sess.applyPreset.Click()
	sessionPage{}.Events(gtx, u, f)
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != uiCmdPreset || len(in.Command.Args) != 1 || in.Command.Args[0] != "work" {
			t.Fatalf("切预设命令 = %+v", in.Command)
		}
	default:
		t.Fatal("未投递 /preset 命令")
	}
	if len(admin.patches) != 0 {
		t.Fatal("切预设不应走 SessionSettingsPatch")
	}
	if f.sess.err || f.sess.status != i18n.T("ui.page.session.preset_submitted") {
		t.Fatalf("反馈 = err:%v status:%q", f.sess.err, f.sess.status)
	}
	f.sess.preset.SetText("")
	f.sess.applyPreset.Click()
	sessionPage{}.Events(gtx, u, f)
	select {
	case in := <-u.inCh:
		if in.Command == nil || len(in.Command.Args) != 1 || in.Command.Args[0] != "global" {
			t.Fatalf("空值应投 global：%+v", in.Command)
		}
	default:
		t.Fatal("未投递 global 命令")
	}
}

// TestSessionPresetKeepsTypedText 帧首刷新不冲掉正在敲的预设名。
func TestSessionPresetKeepsTypedText(t *testing.T) {
	t.Parallel()
	admin := &fakeSessionAdmin{view: wiredSessionView()}
	f, _ := newSessionForm(t, admin)
	f.sess.preset.SetText("typed-preset")
	f.refreshSessionSnapshot()
	if got := f.sess.preset.Text(); got != "typed-preset" {
		t.Fatalf("预设框 = %q，被刷新冲掉了", got)
	}
	admin.view.Preset = "work"
	f.refreshSessionSnapshot()
	if got := f.sess.preset.Text(); got != "work" {
		t.Fatalf("底层绑定变了应回填 work，got %q", got)
	}
}

func countRowKind(rows []rowDesc, kind rowKind) int {
	n := 0
	for _, r := range rows {
		if r.kind == kind {
			n++
		}
	}
	return n
}
