package uigui

import (
	"errors"
	"strings"
	"testing"

	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// editorFixture 任务编辑器测试夹具：一个有效任务「daily」（带 extensions）与一个假管理面。
func editorFixture(t *testing.T) (*fakeTaskAdmin, *settingsForm, *UI) {
	t.Helper()
	ta := &fakeTaskAdmin{
		snap: TaskAdminSnapshot{
			Dir:    "/profile/tasks",
			Models: []string{"openai/gpt-4o", "openai/gpt-4o-mini"},
			Entries: []TaskEntryView{
				{ID: "daily", Name: "Daily", Valid: true, Enabled: true, EffectivePerm: "read-only", Perm: "read-only",
					Action: "prompt", SessionMode: "fresh",
					Triggers: []TaskTriggerView{{Kind: "schedule", Text: "daily 09:00"}}},
			},
		},
	}
	mf := 3
	ext := "extensions:\n  acme:\n    x: 1\n"
	draft := TaskDraft{
		Name: "Daily", Enabled: true,
		Triggers:      []TaskTriggerDraft{{Kind: "schedule", Schedule: "daily 09:00"}},
		Action:        "prompt",
		Body:          "hello",
		SessionMode:   "fresh",
		SessionTitle:  "${task}",
		Perm:          "read-only",
		Overlap:       "skip",
		Missed:        "skip",
		Timeout:       "10m",
		MaxFailures:   &mf,
		NotifyWhen:    "findings",
		ExtensionsRaw: ext,
	}
	text := "---\naqt: 1\nname: Daily\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\n\nhello\n"
	ta.views = map[string]TaskEditView{
		"daily": {ID: "daily", Exists: true, Valid: true, Text: text, Draft: draft, ExtensionsRaw: ext},
	}
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot { return automationSnapshot() },
		Tasks:    ta,
	})
	f := newSettingsForm(u)
	f.page = pageAutomation
	automationPage{}.OnEnter(u, f)
	return ta, f, u
}

// TestTaskEditorNewAndSave 新建：打开空白草稿（默认未启用），改完保存走 create=true，
// 成功后刷新快照、展开新任务并收起编辑器。
func TestTaskEditorNewAndSave(t *testing.T) {
	t.Parallel()
	ta, f, u := editorFixture(t)
	f.handleTaskBtn(u, "new")
	e := &f.taskEd
	if !e.open || !e.isNew || e.mode != edModeForm || e.enabled.Value {
		t.Fatalf("新建状态 = open=%v isNew=%v mode=%d enabled=%v", e.open, e.isNew, e.mode, e.enabled.Value)
	}
	if e.idEd.Text() != "new-task" || e.name.Text() != i18n.T("ui.page.auto.ed.default_name") {
		t.Fatalf("id=%q name=%q", e.idEd.Text(), e.name.Text())
	}
	if len(e.triggers) != 1 || e.action != "prompt" || e.sessMode != "fresh" || e.perm != "read-only" {
		t.Fatalf("默认值不对: triggers=%d action=%q sess=%q perm=%q", len(e.triggers), e.action, e.sessMode, e.perm)
	}
	if f.taskEditorDirty() {
		t.Error("刚打开的新草稿不应是脏的")
	}
	e.name.SetText("My Task")
	e.body.SetText("do it")
	if !f.taskEditorDirty() {
		t.Error("改动后应判定为脏")
	}
	e.saveBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if e.open {
		t.Fatal("保存成功后应收起编辑器")
	}
	if ta.savedID != "new-task" || ta.saved.Name != "My Task" || ta.saved.Body != "do it" || ta.saved.Enabled {
		t.Fatalf("保存草稿 = id=%q %+v", ta.savedID, ta.saved)
	}
	if !containsCall(ta.calls, "savedraft:new-task:true") {
		t.Fatalf("应走新建保存: %v", ta.calls)
	}
	if f.taskOpen != "new-task" || f.taskErr || !strings.Contains(f.taskStatus, "new-task") {
		t.Fatalf("保存后 open=%q status=%q err=%v", f.taskOpen, f.taskStatus, f.taskErr)
	}
}

// containsCall 调用记录里是否有某项。
func containsCall(calls []string, want string) bool {
	for _, c := range calls {
		if c == want {
			return true
		}
	}
	return false
}

// TestTaskEditorExistingSaveKeepsExtensions 打开已有任务：字段回填、未改非脏、保存保留
// extensions 且走覆盖保存。
func TestTaskEditorExistingSaveKeepsExtensions(t *testing.T) {
	t.Parallel()
	ta, f, u := editorFixture(t)
	f.handleTaskBtn(u, "edit:daily")
	e := &f.taskEd
	if !e.open || e.isNew || e.mode != edModeForm || !e.idEd.ReadOnly {
		t.Fatalf("编辑状态 = open=%v isNew=%v mode=%d readonly=%v", e.open, e.isNew, e.mode, e.idEd.ReadOnly)
	}
	if e.name.Text() != "Daily" || !e.enabled.Value || e.body.Text() != "hello" || e.maxFail.Text() != "3" {
		t.Fatalf("回填不对: name=%q en=%v body=%q max=%q", e.name.Text(), e.enabled.Value, e.body.Text(), e.maxFail.Text())
	}
	if len(e.triggers) != 1 || e.triggers[0].preset != 2 || e.triggers[0].at.Text() != "09:00" {
		t.Fatalf("触发器回填不对: %+v", e.triggers)
	}
	if f.taskEditorDirty() {
		t.Error("刚打开不应是脏的")
	}
	e.name.SetText("Daily 2")
	e.saveBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !containsCall(ta.calls, "savedraft:daily:false") {
		t.Fatalf("应走覆盖保存: %v", ta.calls)
	}
	if ta.saved.Name != "Daily 2" || !strings.Contains(ta.saved.ExtensionsRaw, "acme") {
		t.Fatalf("保存草稿 = %+v", ta.saved)
	}
	if e.open {
		t.Error("保存后应收起")
	}
	// 保存失败：保持打开并显示错误。
	ta.saveErr = errors.New("daily.aqt:3:1: bad")
	f.handleTaskBtn(u, "edit:daily")
	e.saveBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !e.open || e.errText == "" || !e.err {
		t.Fatalf("保存失败应留窗报错: open=%v err=%q", e.open, e.errText)
	}
}

// TestTaskEditorDirtyGuard 未保存保护：关闭先问放弃；继续编辑与放弃两条路。
func TestTaskEditorDirtyGuard(t *testing.T) {
	t.Parallel()
	_, f, u := editorFixture(t)
	f.handleTaskBtn(u, "edit:daily")
	e := &f.taskEd
	e.name.SetText("changed")
	e.closeBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !e.open || !e.discardAsk {
		t.Fatalf("脏关闭应进入确认: open=%v ask=%v", e.open, e.discardAsk)
	}
	e.keepBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !e.open || e.discardAsk {
		t.Fatalf("继续编辑: open=%v ask=%v", e.open, e.discardAsk)
	}
	e.closeBtn.Click()
	f.taskEditorEvents(eventsGtx())
	e.discardBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if e.open {
		t.Fatal("放弃修改应关闭编辑器")
	}
	// 未改动时取消直接关闭。
	f.handleTaskBtn(u, "edit:daily")
	e.cancelBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if e.open {
		t.Fatal("无改动取消应直接关闭")
	}
}

// TestTaskEditorSourceMode 表单 ⇄ 源码切换、解析失败留在源码、源码保存走 SaveText。
func TestTaskEditorSourceMode(t *testing.T) {
	t.Parallel()
	ta, f, u := editorFixture(t)
	f.handleTaskBtn(u, "edit:daily")
	e := &f.taskEd
	clickSeg(&e.modeSeg, 2, edModeSource)
	f.taskEditorEvents(eventsGtx())
	if e.mode != edModeSource || e.source.Text() == "" {
		t.Fatalf("切到源码失败: mode=%d text=%q", e.mode, e.source.Text())
	}
	// 非法源码切回表单：留在源码并报错。
	e.source.SetText("---\naqt: 2\n---\n")
	clickSeg(&e.modeSeg, 2, edModeForm)
	f.taskEditorEvents(eventsGtx())
	if e.mode != edModeSource || e.errText == "" {
		t.Fatalf("非法源码应留在源码并报错: mode=%d err=%q", e.mode, e.errText)
	}
	// 合法源码（渲染表里登记过的草稿）切回表单，字段齐。
	d2 := TaskDraft{
		Name: "Changed", Enabled: true,
		Triggers: []TaskTriggerDraft{{Kind: "signal", Signal: "task.done"}},
		Action:   "notify", Body: "done",
	}
	txt := ta.RenderDraft(d2)
	e.source.SetText(txt)
	clickSeg(&e.modeSeg, 2, edModeForm)
	f.taskEditorEvents(eventsGtx())
	if e.mode != edModeForm || e.name.Text() != "Changed" || e.action != "notify" || len(e.triggers) != 1 || e.triggers[0].kind != 2 {
		t.Fatalf("源码转表单失败: mode=%d name=%q action=%q triggers=%+v", e.mode, e.name.Text(), e.action, e.triggers)
	}
	// 再切源码并保存：走 SaveText。
	clickSeg(&e.modeSeg, 2, edModeSource)
	f.taskEditorEvents(eventsGtx())
	e.source.SetText("---\naqt: 1\nname: Raw\n---\n\nbody\n")
	e.saveBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !containsCall(ta.calls, "savetext:daily:false") || ta.savedText != "---\naqt: 1\nname: Raw\n---\n\nbody\n" {
		t.Fatalf("源码保存 = calls=%v text=%q", ta.calls, ta.savedText)
	}
}

// TestTaskEditorDeleteConfirm 删除需要行内确认；确认后删除并收起，失败留窗报错。
func TestTaskEditorDeleteConfirm(t *testing.T) {
	t.Parallel()
	ta, f, u := editorFixture(t)
	f.taskOpen = "daily"
	f.handleTaskBtn(u, "edit:daily")
	e := &f.taskEd
	e.delBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !e.deleteAsk || !e.open {
		t.Fatalf("删除应先确认: ask=%v open=%v", e.deleteAsk, e.open)
	}
	e.delCancel.Click()
	f.taskEditorEvents(eventsGtx())
	if e.deleteAsk || !e.open {
		t.Fatalf("取消删除: ask=%v open=%v", e.deleteAsk, e.open)
	}
	ta.err = errors.New("remove failed")
	e.delBtn.Click()
	f.taskEditorEvents(eventsGtx())
	e.delOKBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !e.open || e.errText != "remove failed" {
		t.Fatalf("删除失败应留窗报错: open=%v err=%q", e.open, e.errText)
	}
	ta.err = nil
	e.delBtn.Click()
	f.taskEditorEvents(eventsGtx())
	e.delOKBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if e.open || f.taskOpen == "daily" || f.taskErr || !strings.Contains(f.taskStatus, "daily") {
		t.Fatalf("删除后 open=%v taskOpen=%q status=%q err=%v", e.open, f.taskOpen, f.taskStatus, f.taskErr)
	}
	if len(f.tasksSnap.Entries) != 0 {
		t.Errorf("删除后快照仍含任务: %+v", f.tasksSnap.Entries)
	}
}

// TestTaskEditorInvalidOpensSource 无效任务从卡片进入编辑器时直接进源码模式并带错误。
func TestTaskEditorInvalidOpensSource(t *testing.T) {
	t.Parallel()
	ta, f, u := editorFixture(t)
	ta.snap.Entries = append(ta.snap.Entries, TaskEntryView{ID: "broken", Valid: false, LoadError: "broken.aqt:2:1: bad"})
	ta.views["broken"] = TaskEditView{ID: "broken", Exists: true, Valid: false, Text: "---\naqt: 2\n---\n", Error: "broken.aqt:2:1: bad"}
	f.syncTaskSnapshot()
	f.handleTaskBtn(u, "edit:broken")
	e := &f.taskEd
	if !e.open || e.mode != edModeSource || e.errText == "" {
		t.Fatalf("无效任务编辑器 = open=%v mode=%d err=%q", e.open, e.mode, e.errText)
	}
	if e.source.Text() != "---\naqt: 2\n---\n" {
		t.Fatalf("源码回填 = %q", e.source.Text())
	}
	// 看卡片操作行：无效任务显示「编辑源码」。
	if i18n.T("ui.page.auto.act_edit_source") == i18n.T("ui.page.auto.act_edit") {
		t.Error("无效任务的编辑按钮文案应与有效任务不同")
	}
}

// TestTaskEditorTriggersAndNumbers 触发器增删、各预设回环、数值校验。
func TestTaskEditorTriggersAndNumbers(t *testing.T) {
	t.Parallel()
	_, f, u := editorFixture(t)
	f.handleTaskBtn(u, "new")
	e := &f.taskEd
	e.addBtn.Click()
	f.taskEditorFormEvents(eventsGtx())
	if len(e.triggers) != 2 {
		t.Fatalf("添加触发器后 = %d", len(e.triggers))
	}
	e.triggers[1].del.Click()
	f.taskEditorFormEvents(eventsGtx())
	if len(e.triggers) != 1 {
		t.Fatalf("删除触发器后 = %d", len(e.triggers))
	}
	e.triggers[0].del.Click()
	f.taskEditorFormEvents(eventsGtx())
	if len(e.triggers) != 1 {
		t.Fatal("最后一个触发器不应被删")
	}
	// 预设回环。
	cases := []TaskTriggerDraft{
		{Kind: "schedule", Schedule: "every 30m", Jitter: "5m"},
		{Kind: "schedule", Schedule: "hourly 15"},
		{Kind: "schedule", Schedule: "daily 09:00"},
		{Kind: "schedule", Schedule: "weekly mon 09:00"},
		{Kind: "schedule", Schedule: "monthly 1 09:00"},
		{Kind: "schedule", Schedule: "once 2026-12-31 09:00"},
		{Kind: "cron", Cron: "0 9 * * *", Jitter: "1m"},
		{Kind: "signal", Signal: "task.done", SourcePrefix: "task:"},
	}
	for _, want := range cases {
		got := newTaskTriggerForm(want).collect()
		if got != want {
			t.Errorf("触发器回环: got %+v want %+v", got, want)
		}
	}
	// 数值格非法：拦截并报错，不走保存。
	e.maxHour.SetText("abc")
	if _, err := e.collectDraft(); err == nil {
		t.Fatal("非法数字应被拦")
	}
	if !f.taskEditorDirty() {
		t.Error("非法数字应视为有改动")
	}
	e.saveBtn.Click()
	f.taskEditorEvents(eventsGtx())
	if !e.open || !strings.Contains(e.errText, i18n.T("ui.page.auto.ed.max_hour")) {
		t.Fatalf("非法数字保存应留窗报错: open=%v err=%q", e.open, e.errText)
	}
	e.maxHour.SetText("-1")
	if _, err := e.collectDraft(); err == nil {
		t.Fatal("负数应被拦")
	}
	e.maxHour.SetText("5")
	d, err := e.collectDraft()
	if err != nil || d.MaxPerHour != 5 {
		t.Fatalf("collect = %+v, %v", d, err)
	}
}

// TestTaskEditorNextID 新建任务 ID 避开已有任务。
func TestTaskEditorNextID(t *testing.T) {
	t.Parallel()
	_, f, u := editorFixture(t)
	if got := f.nextTaskID(); got != "new-task" {
		t.Fatalf("nextTaskID = %q", got)
	}
	f.tasksSnap.Entries = append(f.tasksSnap.Entries, TaskEntryView{ID: "new-task"})
	if got := f.nextTaskID(); got != "new-task-2" {
		t.Fatalf("nextTaskID = %q, want new-task-2", got)
	}
	// 已有任务打开时 ID 只读；新建可改。
	f.handleTaskBtn(u, "new")
	if f.taskEd.idEd.ReadOnly {
		t.Error("新建任务的 ID 应可编辑")
	}
}

// clickSeg 模拟点中分段控件的一项（btns 由 layout 首次分配，测试里先补足）。
func clickSeg(seg *segmented, n, idx int) {
	if len(seg.btns) < n {
		seg.btns = append(seg.btns, make([]widget.Clickable, n-len(seg.btns))...)
	}
	seg.btns[idx].Click()
}
