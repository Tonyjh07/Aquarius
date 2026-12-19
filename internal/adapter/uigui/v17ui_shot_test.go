package uigui

// v17ui_shot_test.go 1.7 其余界面改动的离屏目视检查（默认跳过，设 AQ_SHOT=<目录> 才出图）：
// 提示词预设页（列表/编辑表单/删除确认/深色）、本会话页预设绑定、常规页总是询问档与
// 无人值守、五档权限选择器、组合守卫风险卡、系统提示词页第三档判据、主窗注入块
// （折叠/展开/轮内分片）、历史窗左栏三态、关系图注入链折叠与展开。

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/op"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestV17Shots(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	dir = filepath.Join(dir, "v17")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	v17PresetsShot(t, filepath.Join(dir, "presets-list.png"), false, nil)
	v17PresetsShot(t, filepath.Join(dir, "presets-list-dark.png"), true, nil)
	v17PresetsShot(t, filepath.Join(dir, "presets-form.png"), false, func(f *settingsForm) {
		f.presetOpen = "work"
		f.presetName.SetText("work")
		f.presetUser.SetText("Ming")
		f.presetRefs.SetText("@default, work")
	})
	v17PresetsShot(t, filepath.Join(dir, "presets-delete.png"), false, func(f *settingsForm) {
		f.presetConfirm = "direct"
	})
	v17SessionShot(t, filepath.Join(dir, "session-preset.png"))
	v17SettingsPageShot(t, filepath.Join(dir, "general-alwaysask.png"), pageGeneral, func() SettingsSnapshot {
		s := fillSnapshot()
		s.Permission = "always-ask"
		s.Unattended = true
		return s
	}, func(f *settingsForm) {
		f.pick.open = true
		f.pick.title = i18n.T("ui.page.general.perm_label")
		f.pick.field = &f.perm
		f.pick.scrolled = true
	})
	v17SettingsPageShot(t, filepath.Join(dir, "prompt-modeform-off.png"), pagePrompt, func() SettingsSnapshot {
		s := fillSnapshot()
		s.PromptMode, s.PromptModeForm = "c", "off"
		return s
	}, nil)
	v17ComboRiskShot(t, filepath.Join(dir, "risk-combo.png"))
	v17InjectShot(t, filepath.Join(dir, "inject-collapsed.png"), false, false, false)
	v17InjectShot(t, filepath.Join(dir, "inject-open.png"), true, false, false)
	v17InjectShot(t, filepath.Join(dir, "inject-open-dark.png"), true, false, true)
	v17InjectShot(t, filepath.Join(dir, "inject-inline.png"), false, true, false)
	v17HistoryTristateShot(t, filepath.Join(dir, "history-tristate.png"))
	v17RelmapFoldShot(t, filepath.Join(dir, "relmap-inject-fold.png"), false)
	v17RelmapFoldShot(t, filepath.Join(dir, "relmap-inject-open.png"), true)
}

// v17PresetSnap 预设表夹具：内置、已覆盖内置、用户自建各一条。
func v17PresetSnap() PresetsSnapshot {
	return PresetsSnapshot{
		Presets: []PresetView{
			{Name: "direct", Builtin: true},
			{Name: "work", UserName: "Ming", Persona: []string{"@default", "work"}, SavedModule: "preset.work"},
			{Name: "review", Overridden: true, UserName: "Reviewer", Persona: []string{"@default", "@env", "reviewer"}},
		},
		ModuleNames:    []string{"reviewer", "work"},
		BuiltinRefs:    []string{"@default", "@env"},
		GlobalUserName: "User",
		GlobalPersona:  []string{"@default", "@env"},
	}
}

// v17PresetsShot 预设页整窗出图。
func v17PresetsShot(t *testing.T, path string, dark bool, tweak func(*settingsForm)) {
	t.Helper()
	u := newHeadless(t, Options{Presets: &fakePresetsAdmin{snap: v17PresetSnap()}})
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	f := newSettingsForm(u)
	f.page = pagePresets
	if tweak != nil {
		tweak(f)
	}
	w, h := 760, 900
	q := new(input.Router)
	var last *op.Ops
	for i := 0; i < 3; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
		q.Frame(ops)
		last = ops
	}
	snapOps(t, path, w, h, last)
}

// v17SessionShot 本会话页：预设绑定行 + 总是询问档 + 生效无人值守态。
func v17SessionShot(t *testing.T, path string) {
	t.Helper()
	view := wiredSessionView()
	view.Preset = "work"
	view.PresetHint = "available: direct, review, work"
	view.Permission = "always-ask"
	view.EffectivePermission = "always-ask"
	view.Unattended = "on"
	view.EffectiveUnattended = true
	view.UnattHint = "follow default (off)"
	admin := &fakeSessionAdmin{view: view}
	u := newHeadless(t, Options{Session: admin})
	u.applyTheme("light")
	f := newSettingsForm(u)
	f.page = pageSession
	f.refreshSessionSnapshot()
	f.sess.status, f.sess.err = i18n.T("ui.page.session.preset_submitted"), false
	w, h := 760, 720
	q := new(input.Router)
	var last *op.Ops
	for i := 0; i < 3; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
		q.Frame(ops)
		last = ops
	}
	snapOps(t, path, w, h, last)
}

// v17SettingsPageShot 设置窗某一页整窗出图（浅色）。
func v17SettingsPageShot(t *testing.T, path string, page int, snap func() SettingsSnapshot, tweak func(*settingsForm)) {
	t.Helper()
	u := newHeadless(t, Options{
		Settings:      snap,
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	u.applyTheme("light")
	f := newSettingsForm(u)
	f.page = page
	if tweak != nil {
		tweak(f)
	}
	w, h := 760, 700
	q := new(input.Router)
	var last *op.Ops
	for i := 0; i < 3; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		settingsFrame(frameWith(gtx, ops), testTheme(), u, f)
		q.Frame(ops)
		last = ops
	}
	snapOps(t, path, w, h, last)
}

// v17ComboRiskShot 组合守卫确认卡（总是询问 + 无人值守）叠在主窗上的样子。
func v17ComboRiskShot(t *testing.T, path string) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	u.applyTheme("light")
	u.opts.Status = func() Status {
		return Status{ModeEnabled: true, Mode: "B", Effort: "medium", Level: "always-ask"}
	}
	u.pillAlpha = 1
	u.followTail = true
	u.m.addMsg(blockUser, "Switch this session to always ask while unattended is on.", "u1")
	u.m.addMsg(blockAssistant, "That combination would refuse every tool call; confirm before I apply it.", "a1")
	const w, h = 720, 460
	q := new(input.Router)
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	u.risk.askWith(comboRisk(), func(bool) {})
	var last *op.Ops
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
		last = ops
	}
	snapOps(t, path, w, h, last)
}

// v17InjectShot 主窗注入块：折叠 / 展开 / assistant 轮内分片（inline）。
func v17InjectShot(t *testing.T, path string, open, inline, dark bool) {
	t.Helper()
	u := shotUI(dark)
	u.m.add(blockUser, "Run the test suite and ping me when it finishes.")
	report := "Task j1 finished (exit 0, 12s).\nok internal/app 0.31s\nok internal/domain/conversation 0.08s"
	if inline {
		part := conversation.InjectPart{
			Source: "job:j1", Trust: conversation.TrustHost,
			Parts: []conversation.Part{{Kind: conversation.PartText, Text: report}},
		}
		u.m.replay(conversation.Message{
			ID: "a2", Role: conversation.RoleAssistant,
			Content: []conversation.Part{
				{Kind: conversation.PartText, Text: "Tests passed; the tail is below."},
				{Kind: conversation.PartInject, Inject: &part},
				{Kind: conversation.PartText, Text: "Anything else you want me to check?"},
			},
		})
	} else {
		u.m.add(blockAssistant, "Tests are running in the background. I will report the tail when they finish.")
		u.m.commit(conversation.Message{
			ID: "i1", Role: conversation.RoleInject, Source: "job:j1", Trigger: true,
			Content: []conversation.Part{{Kind: conversation.PartText, Text: report}},
		})
	}
	bi := -1
	for i, b := range u.m.blocks {
		if b.kind == blockInject {
			bi = i
		}
	}
	if bi < 0 {
		t.Fatal("没有注入块")
	}
	if open {
		u.injectOpen = map[int]bool{bi: true}
	}
	shotRender(t, u, path, 608, 460)
}

// v17HistoryTristateShot 历史窗左栏三态：待确认置顶、运行中、待查看、空闲。
func v17HistoryTristateShot(t *testing.T, path string) {
	t.Helper()
	now := time.Now()
	list := fakeLister{
		{ID: "C1", Title: "Release checklist", Messages: 3, Current: true, UpdatedAt: now.Add(-2 * time.Minute)},
		{ID: "C2", Title: "Refactor the job pipeline", Messages: 5, UpdatedAt: now.Add(-11 * time.Minute)},
		{ID: "C3", Title: "Accessibility audit", Messages: 4, UpdatedAt: now.Add(-40 * time.Minute)},
		{ID: "C4", Title: "Weekly notes", Messages: 1, UpdatedAt: now.Add(-3 * time.Hour)},
	}
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, list)
	setHistoryActivity(u, 1, map[conversation.ID]activityState{
		"C1": activityIdle,
		"C2": activityRunning,
		"C3": activityPending,
		"C4": activityUnread,
	})
	st := newHistoryState(u)
	v17SavePNG(t, path, histShot(t, u, st))
}

// v17SavePNG 把出图结果写成 PNG。
func v17SavePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	t.Log("wrote", path)
}

// v17RelmapFoldShot 关系图注入链：默认折叠成一个组节点，或点击展开后逐节点铺开。
func v17RelmapFoldShot(t *testing.T, path string, open bool) {
	t.Helper()
	u := newHistUI(fakeRelTree{g: relInjectFoldGraph()}, fakeLister(nil))
	st := newHistoryState(u)
	q := new(input.Router)
	relGFrame(q, u, st)
	relDriveQuiet(q, u, st, relSettleFrames*3)
	if open {
		st.expandInjectGroup("i1")
		relGFrame(q, u, st)
		relDriveQuiet(q, u, st, relSettleFrames*3)
	}
	const w, h = 720, 560
	var last *op.Ops
	for i := 0; i < relSettleFrames*3; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		historyFrame(gtx, u.th, u, st)
		q.Frame(ops)
		last = ops
		if st.graph.lay != nil && st.graph.lay.settled && !st.graph.fitFollow {
			break
		}
	}
	if last == nil {
		t.Fatal("关系图没有出帧")
	}
	snapOps(t, path, w, h, last)
}
