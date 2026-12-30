package uigui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeTaskAdmin struct {
	snap      TaskAdminSnapshot
	calls     []string
	runText   string
	logsText  string
	err       error
	saveErr   error
	views     map[string]TaskEditView // Edit 返回的编辑视图（按 id）
	rendered  map[string]TaskDraft    // RenderDraft 文本 → 草稿（ParseDraft 反查）
	saved     TaskDraft               // 最近一次 SaveDraft 的草稿
	savedID   string
	savedText string
}

func (a *fakeTaskAdmin) Snapshot() TaskAdminSnapshot { return a.snap }
func (a *fakeTaskAdmin) Run(_ context.Context, id string, dryRun bool) (string, error) {
	mode := "run"
	if dryRun {
		mode = "dry"
	}
	a.calls = append(a.calls, mode+":"+id)
	if a.err != nil {
		return "", a.err
	}
	return a.runText, nil
}
func (a *fakeTaskAdmin) Pause(id string) (string, error) {
	a.calls = append(a.calls, "pause:"+id)
	if a.err != nil {
		return "", a.err
	}
	return "paused " + id, nil
}
func (a *fakeTaskAdmin) Resume(id string) (string, error) {
	a.calls = append(a.calls, "resume:"+id)
	if a.err != nil {
		return "", a.err
	}
	return "resumed " + id, nil
}
func (a *fakeTaskAdmin) Stop(id string) (string, error) {
	a.calls = append(a.calls, "stop:"+id)
	if a.err != nil {
		return "", a.err
	}
	return "stopped " + id, nil
}
func (a *fakeTaskAdmin) Reload() (string, error) {
	a.calls = append(a.calls, "reload")
	if a.err != nil {
		return "", a.err
	}
	return "reloaded", nil
}
func (a *fakeTaskAdmin) Logs(id string, _ int) (string, error) {
	a.calls = append(a.calls, "logs:"+id)
	if a.err != nil {
		return "", a.err
	}
	return a.logsText, nil
}
func (a *fakeTaskAdmin) Dir() string { return a.snap.Dir }

// fakeRenderText 伪造渲染结果：足够让界面区分不同草稿，并由 rendered 表记回草稿。
func fakeRenderText(d TaskDraft) string {
	trig := ""
	if len(d.Triggers) > 0 {
		trig = d.Triggers[0].Kind + ":" + d.Triggers[0].Schedule + d.Triggers[0].Cron + d.Triggers[0].Signal
	}
	return fmt.Sprintf("aqt: 1|name=%s|en=%v|trig=%d=%s|act=%s|body=%s|max=%v",
		d.Name, d.Enabled, len(d.Triggers), trig, d.Action, d.Body, d.MaxFailures != nil)
}

func (a *fakeTaskAdmin) RenderDraft(d TaskDraft) string {
	a.calls = append(a.calls, "render")
	if a.rendered == nil {
		a.rendered = map[string]TaskDraft{}
	}
	txt := fakeRenderText(d)
	a.rendered[txt] = d
	return txt
}

func (a *fakeTaskAdmin) ParseDraft(id, text string) TaskEditView {
	a.calls = append(a.calls, "parse:"+id)
	if d, ok := a.rendered[text]; ok {
		return TaskEditView{ID: id, Text: text, Valid: true, Draft: d}
	}
	return TaskEditView{ID: id, Text: text, Error: "parse error at line 1"}
}

func (a *fakeTaskAdmin) Edit(id string) TaskEditView {
	a.calls = append(a.calls, "edit:"+id)
	if v, ok := a.views[id]; ok {
		v.ID = id
		return v
	}
	return TaskEditView{ID: id}
}

func (a *fakeTaskAdmin) upsertEntry(id string, d TaskDraft) {
	for i := range a.snap.Entries {
		if a.snap.Entries[i].ID == id {
			a.snap.Entries[i].Name = d.Name
			a.snap.Entries[i].Enabled = d.Enabled
			a.snap.Entries[i].Valid = true
			return
		}
	}
	a.snap.Entries = append(a.snap.Entries, TaskEntryView{
		ID: id, Name: d.Name, Valid: true, Enabled: d.Enabled,
		EffectivePerm: "read-only", Perm: "read-only", Action: "prompt", SessionMode: "fresh",
		Triggers: []TaskTriggerView{{Kind: "schedule", Text: "daily 09:00"}},
	})
}

func (a *fakeTaskAdmin) SaveDraft(id string, d TaskDraft, create bool) error {
	a.calls = append(a.calls, fmt.Sprintf("savedraft:%s:%v", id, create))
	if a.saveErr != nil {
		return a.saveErr
	}
	a.saved, a.savedID = d, id
	if a.views == nil {
		a.views = map[string]TaskEditView{}
	}
	a.views[id] = TaskEditView{ID: id, Exists: true, Valid: true, Draft: d}
	a.upsertEntry(id, d)
	return nil
}

func (a *fakeTaskAdmin) SaveText(id, text string, create bool) error {
	a.calls = append(a.calls, fmt.Sprintf("savetext:%s:%v", id, create))
	if a.saveErr != nil {
		return a.saveErr
	}
	a.savedID, a.savedText = id, text
	d := TaskDraft{Name: id}
	if got, ok := a.rendered[text]; ok {
		d = got
	}
	if a.views == nil {
		a.views = map[string]TaskEditView{}
	}
	a.views[id] = TaskEditView{ID: id, Exists: true, Valid: true, Text: text, Draft: d}
	a.upsertEntry(id, d)
	return nil
}

func (a *fakeTaskAdmin) Delete(id string) error {
	a.calls = append(a.calls, "delete:"+id)
	if a.err != nil {
		return a.err
	}
	delete(a.views, id)
	out := a.snap.Entries[:0]
	for _, e := range a.snap.Entries {
		if e.ID != id {
			out = append(out, e)
		}
	}
	a.snap.Entries = out
	return nil
}

type fakeSignalAdmin struct {
	snap  SignalAdminSnapshot
	calls int
}

func (a *fakeSignalAdmin) Snapshot() SignalAdminSnapshot {
	a.calls++
	return a.snap
}

func automationSnapshot() SettingsSnapshot {
	s := fillSnapshot()
	s.TasksNotify, s.TasksAutoBackground, s.TasksMaxConcurrent = true, true, 2
	s.SignalsAgentMode = "observe"
	return s
}

func automationFixture() (*fakeTaskAdmin, *fakeSignalAdmin) {
	ta := &fakeTaskAdmin{
		snap: TaskAdminSnapshot{Dir: "/profile/tasks", Entries: []TaskEntryView{
			{
				ID: "daily", Name: "每日汇总", Valid: true, Enabled: true,
				EffectivePerm: "read-only", Perm: "read-only", Action: "prompt", SessionMode: "fresh",
				TimeoutSec: 600, MaxPerHour: 2, MaxPerDay: 5, BudgetPerRunUSD: 0.05,
				Triggers:   []TaskTriggerView{{Kind: "schedule", Text: "daily 09:00"}},
				LastStatus: "ok", LastRunID: "r1",
			},
			{ID: "broken", Valid: false, LoadError: "broken.aqt:3:1: 未知键"},
		}},
		runText:  "accepted run r2",
		logsText: "log line 1\nlog line 2",
	}
	sa := &fakeSignalAdmin{snap: SignalAdminSnapshot{
		Records:     []SignalRecordView{{Topic: "job.done", Hits: 2, Delivered: 1, Text: "done"}},
		DeadLetters: []SignalDeadLetterView{{Topic: "job.failed", Error: "queue full"}},
	}}
	return ta, sa
}

// TestAutomationPatch 自动化页配置采集、重启判断与校验。
func TestAutomationPatch(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{
		Settings:      func() SettingsSnapshot { return automationSnapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil },
	})
	f := newSettingsForm(u)
	if f.tasksMaxConc.Text() != "2" || !f.tasksNotify.Value || !f.tasksAutoBg.Value || f.sigModeVal != "observe" {
		t.Fatalf("缺省回填不对: conc=%q notify=%v autobg=%v mode=%q",
			f.tasksMaxConc.Text(), f.tasksNotify.Value, f.tasksAutoBg.Value, f.sigModeVal)
	}
	p, err := f.patch()
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !p.TasksSet || !p.SignalsSet || p.TasksMaxConcurrent != 2 || p.SignalsAgentMode != "observe" {
		t.Errorf("缺省 patch = %+v", p)
	}
	if restartNeeded(p, f.snap) {
		t.Error("未改动时不应提示重启")
	}

	f.tasksNotify.Value = false
	f.tasksAutoBg.Value = false
	f.tasksMaxConc.SetText("4")
	f.sigModeVal = "auto"
	f.sigGlobal.SetText("1.5")
	f.sigQuotaHour.SetText("2")
	f.sigQuotaDay.SetText("3")
	f.sigBudgetDay.SetText("0.5")
	f.sigTopicBool("job.done").Value = true
	f.sigTopicBool("task.failed").Value = true
	p, err = f.patch()
	if err != nil {
		t.Fatalf("patch2: %v", err)
	}
	if p.TasksNotify || p.TasksAutoBackground || p.TasksMaxConcurrent != 4 {
		t.Errorf("tasks patch = %+v", p)
	}
	if p.SignalsAgentMode != "auto" || p.SignalsBudgetGlobalPerDayUSD != 1.5 ||
		p.SignalsQuotaPerHour != 2 || p.SignalsQuotaPerDayUnanswered != 3 ||
		p.SignalsBudgetPerDayUSD != 0.5 ||
		strings.Join(p.SignalsTopics, ",") != "job.done,task.failed" {
		t.Errorf("signals patch = %+v", p)
	}
	if !restartNeeded(p, f.snap) {
		t.Error("改动后应提示重启")
	}

	bad := []struct {
		name string
		set  func(*settingsForm)
	}{
		{"max_conc zero", func(x *settingsForm) { x.tasksMaxConc.SetText("0") }},
		{"quota negative", func(x *settingsForm) { x.sigQuotaHour.SetText("-1") }},
		{"budget negative", func(x *settingsForm) { x.sigGlobal.SetText("-2") }},
	}
	for _, tc := range bad {
		f2 := newSettingsForm(u)
		tc.set(f2)
		if _, err := f2.patch(); err == nil {
			t.Errorf("%s: 非法输入应被拦截", tc.name)
		}
	}
}

// TestAutomationTopics 话题多选：只用可订阅清单（屏蔽交互两类），配置里的额外话题保留。
func TestAutomationTopics(t *testing.T) {
	t.Parallel()
	snap := automationSnapshot()
	snap.SignalsTopics = []string{"task.failed", "peer.planner", "user.message"}
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return snap }})
	f := newSettingsForm(u)
	for _, bad := range []string{port.SignalUserMessage, port.SignalConfirmReply} {
		if _, ok := f.sigTopicChecks[bad]; ok {
			t.Errorf("交互话题 %s 不应出现在多选里", bad)
		}
	}
	if f.sigTopicBool("task.failed").Value != true || f.sigTopicBool("peer.planner").Value != true {
		t.Error("配置里已订阅的话题应勾上")
	}
	// user.message 不是可订阅话题：写入选中清单时会被过滤掉（快照里也不应保留它）。
	if got := strings.Join(f.selectedSignalTopics(), ","); got != "task.failed,peer.planner" {
		t.Errorf("选中话题 = %q", got)
	}
}

// TestAutomationTaskActions 任务卡片展开、全部动作、只读查看弹层与状态行。
func TestAutomationTaskActions(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	ta, sa := automationFixture()
	u := newHeadless(t, Options{
		Settings: func() SettingsSnapshot { return automationSnapshot() },
		Tasks:    ta,
		Signals:  sa,
	})
	f := newSettingsForm(u)
	f.page = pageAutomation
	automationPage{}.OnEnter(u, f)
	if !f.tasksLoaded || !f.signalsLoaded || len(f.tasksSnap.Entries) != 2 || len(f.signalsSnap.Records) != 1 {
		t.Fatalf("进页快照未加载: tasks=%d signals=%d", len(f.tasksSnap.Entries), len(f.signalsSnap.Records))
	}

	rows := f.pageRows(pageAutomation)
	kinds := map[rowKind]int{}
	for _, r := range rows {
		kinds[r.kind]++
	}
	for _, k := range []rowKind{rowAutoHead, rowAutoCard, rowSigGlobal, rowSigMode, rowSigTopics, rowSigRefresh, rowSigDead, rowSigRecord} {
		if kinds[k] == 0 {
			t.Errorf("缺少行型 %v", k)
		}
	}
	if kinds[rowAutoDetail] != 0 || kinds[rowAutoActions] != 0 {
		t.Error("收起态不应铺出详情与操作行")
	}

	f.handleTaskBtn(u, "open:daily")
	if f.taskOpen != "daily" {
		t.Fatalf("展开态 = %q", f.taskOpen)
	}
	if kinds := rowKindCounts(f.pageRows(pageAutomation)); kinds[rowAutoDetail] != 1 || kinds[rowAutoActions] != 1 {
		t.Fatalf("展开后详情/操作行 = %d/%d", kinds[rowAutoDetail], kinds[rowAutoActions])
	}
	// 详情文本包含生效权限档、模型缺省、触发器与限制。
	detail := strings.Join(taskDetailLines(f.tasksSnap.Entries[0]), "\n")
	if !strings.Contains(detail, "read-only") || !strings.Contains(detail, "daily 09:00") || !strings.Contains(detail, "10m") {
		t.Errorf("详情 = %q", detail)
	}

	// 行型覆盖：展开态每一行都能被本页 Body 认领（不 panic）。
	th := testTheme()
	for i := range rows {
		pRows := f.pageRows(pageAutomation)
		if i >= len(pRows) {
			break
		}
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(540, 400)}}
		if _, ok := frameworkRow(gtx, th, pRows[i]); ok {
			continue
		}
		if _, ok := settingsPages[pageAutomation].Body(gtx, th, f, pRows, i); !ok {
			t.Errorf("自动化页第 %d 行（kind=%d）无人认领", i, pRows[i].kind)
		}
	}

	// 试跑 → 只读查看弹层（不写运行记录）；日志 → 同一弹层。
	f.handleTaskBtn(u, "dry:daily")
	if !f.viewer.open || !strings.Contains(f.viewer.title, "daily") || len(f.viewer.lines) == 0 {
		t.Fatalf("试跑弹层 = %+v", f.viewer)
	}
	f.closeViewer()
	f.handleTaskBtn(u, "logs:daily")
	if !f.viewer.open || len(f.viewer.lines) != 2 {
		t.Fatalf("日志弹层 = %+v", f.viewer)
	}
	f.closeViewer()

	// 运行 / 暂停 / 恢复 / 停止：动作转发 + 状态行回灌。
	for _, act := range []string{"run:daily", "pause:daily", "resume:daily", "stop:daily"} {
		f.handleTaskBtn(u, act)
		if f.taskErr || f.taskStatus == "" {
			t.Errorf("%s 状态 = %q err=%v", act, f.taskStatus, f.taskErr)
		}
	}

	// 重新加载：状态行报有效/无效计数。
	f.handleTaskBtn(u, "reload")
	if f.taskErr || !strings.Contains(f.taskStatus, "1") {
		t.Errorf("重新加载状态 = %q err=%v", f.taskStatus, f.taskErr)
	}

	// 新建任务：打开编辑器（空白草稿，默认未启用），不再直接写文件。
	f.handleTaskBtn(u, "new")
	if !f.taskEd.open || !f.taskEd.isNew || f.taskEd.mode != edModeForm || f.taskEd.enabled.Value {
		t.Errorf("新建编辑器状态 = open=%v isNew=%v mode=%d enabled=%v",
			f.taskEd.open, f.taskEd.isNew, f.taskEd.mode, f.taskEd.enabled.Value)
	}
	if got := f.taskEd.idEd.Text(); got != "new-task" {
		t.Errorf("新建 id = %q, want new-task", got)
	}
	f.closeTaskEditor()

	// 打开任务目录走平台层。
	f.handleTaskBtn(u, "opendir")
	fp := u.plat.(*fakePlat)
	if len(fp.OpenPaths) != 1 || fp.OpenPaths[0] != "/profile/tasks" {
		t.Errorf("打开路径 = %v", fp.OpenPaths)
	}

	// 信号刷新：状态行「已刷新」，流水只读行照常。
	f.refreshSignals()
	if f.sigErr || f.sigStatus != i18n.T("ui.page.auto.sig_refreshed") {
		t.Errorf("刷新状态 = %q err=%v", f.sigStatus, f.sigErr)
	}
	if sa.calls == 0 {
		t.Error("刷新应重取信号快照")
	}

	// 动作失败落到红字状态行，不 panic、不弹层。
	ta.err = errors.New("boom")
	f.handleTaskBtn(u, "run:daily")
	if !f.taskErr || f.taskStatus != "boom" {
		t.Errorf("失败状态 = %q err=%v", f.taskStatus, f.taskErr)
	}
	if f.viewer.open {
		t.Error("失败时不应打开查看弹层")
	}
}

func rowKindCounts(rows []rowDesc) map[rowKind]int {
	out := map[rowKind]int{}
	for _, r := range rows {
		out[r.kind]++
	}
	return out
}

// TestAutomationBadges 状态徽标与下次触发/上次结果文案。
func TestAutomationBadges(t *testing.T) {
	t.Parallel()
	restoreLight(t)
	inv := taskBadges(TaskEntryView{Valid: false})
	if len(inv) != 1 || inv[0].text != i18n.T("ui.page.auto.badge_invalid") {
		t.Errorf("无效徽标 = %+v", inv)
	}
	run := taskBadges(TaskEntryView{Valid: true, Enabled: true, Running: true})
	found := false
	for _, b := range run {
		if b.text == i18n.T("ui.page.auto.badge_running") {
			found = true
		}
	}
	if !found {
		t.Errorf("运行中徽标 = %+v", run)
	}
	e := TaskEntryView{ID: "t", Name: "任务", Valid: true, Enabled: true,
		LastStatus: "skipped", LastReason: "budget_global"}
	if got := taskLastText(e); !strings.Contains(got, i18n.T("task.status.skipped")) ||
		!strings.Contains(got, i18n.T("task.reason.budget_global")) {
		t.Errorf("上次结果 = %q", got)
	}
	sig := TaskEntryView{Valid: true, Triggers: []TaskTriggerView{{Kind: "signal", Text: "job.done"}}}
	if got := taskNextText(sig); got != i18n.T("ui.page.auto.next_signal") {
		t.Errorf("信号任务下次触发 = %q", got)
	}
}

// TestAutomationUnwired 未接线时任务区与流水区只显示占位说明。
func TestAutomationUnwired(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return automationSnapshot() }})
	f := newSettingsForm(u)
	f.page = pageAutomation
	automationPage{}.OnEnter(u, f)
	kinds := rowKindCounts(f.pageRows(pageAutomation))
	if kinds[rowAutoEmpty] != 1 || kinds[rowSigEmpty] != 1 || kinds[rowAutoHead] != 0 || kinds[rowSigRefresh] != 0 {
		t.Errorf("未接线行计划 = %v", kinds)
	}
}
