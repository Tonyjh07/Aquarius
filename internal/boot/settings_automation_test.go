package boot

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/app/task"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// TestSettingsAutomationRead 自动化页两段（tasks.* / signals.*）读侧：显式值与缺省值。
func TestSettingsAutomationRead(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	raw := `{
		"tasks": {"notify": false, "auto_background": false, "max_concurrent": 5},
		"signals": {
			"budget_global_per_day_usd": 3.5,
			"agent": {
				"mode": "auto",
				"topics": ["job.done", "peer.planner"],
				"quota": {"per_hour": 2, "per_day_unanswered": 4},
				"budget": {"per_day_usd": 1.25}
			}
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s := readTextSettings(cfgPath)
	if s.TasksNotify || s.TasksAutoBackground || s.TasksMaxConcurrent != 5 {
		t.Errorf("tasks = %v/%v/%d", s.TasksNotify, s.TasksAutoBackground, s.TasksMaxConcurrent)
	}
	if s.SignalsBudgetGlobalPerDayUSD != 3.5 || s.SignalsAgentMode != "auto" ||
		strings.Join(s.SignalsTopics, ",") != "job.done,peer.planner" ||
		s.SignalsQuotaPerHour != 2 || s.SignalsQuotaPerDayUnanswered != 4 ||
		s.SignalsBudgetPerDayUSD != 1.25 {
		t.Errorf("signals = %+v", s)
	}

	// 缺省：tasks 两键开、并发 2；signals.agent 缺失 = observe / 无话题 / 零配额零预算。
	empty := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(empty, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	d := readTextSettings(empty)
	if !d.TasksNotify || !d.TasksAutoBackground || d.TasksMaxConcurrent != 2 {
		t.Errorf("tasks 缺省不对: %v/%v/%d", d.TasksNotify, d.TasksAutoBackground, d.TasksMaxConcurrent)
	}
	if d.SignalsAgentMode != "observe" || len(d.SignalsTopics) != 0 ||
		d.SignalsQuotaPerHour != 0 || d.SignalsBudgetPerDayUSD != 0 ||
		d.SignalsBudgetGlobalPerDayUSD != 0 {
		t.Errorf("signals 缺省不对: %+v", d)
	}
}

// TestSettingsAutomationWrite 自动化页写侧：显式写回、缺省不凭空创建 signals.agent、非法拒写。
func TestSettingsAutomationWrite(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	p := uiapi.SettingsPatch{
		TasksSet: true, TasksNotify: false, TasksAutoBackground: false, TasksMaxConcurrent: 4,
		SignalsSet: true, SignalsBudgetGlobalPerDayUSD: 2.5, SignalsAgentMode: "auto",
		SignalsTopics:                []string{"job.done", "task.failed", "job.done"},
		SignalsQuotaPerHour:          1,
		SignalsQuotaPerDayUnanswered: 2,
		SignalsBudgetPerDayUSD:       0.5,
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("persist: %v", err)
	}
	s := readTextSettings(cfgPath)
	if s.TasksNotify || s.TasksAutoBackground || s.TasksMaxConcurrent != 4 {
		t.Errorf("tasks 写后读回 = %v/%v/%d", s.TasksNotify, s.TasksAutoBackground, s.TasksMaxConcurrent)
	}
	if s.SignalsBudgetGlobalPerDayUSD != 2.5 || s.SignalsAgentMode != "auto" ||
		strings.Join(s.SignalsTopics, ",") != "job.done,task.failed" ||
		s.SignalsQuotaPerHour != 1 || s.SignalsQuotaPerDayUnanswered != 2 || s.SignalsBudgetPerDayUSD != 0.5 {
		t.Errorf("signals 写后读回 = %+v", s)
	}

	// 恢复缺省：tasks 两键删键（回到「开」），signals.agent 原本不存在时不创建。
	if err := os.WriteFile(cfgPath, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p2 := uiapi.SettingsPatch{
		TasksSet: true, TasksNotify: true, TasksAutoBackground: true, TasksMaxConcurrent: 2,
		SignalsSet: true, SignalsAgentMode: "observe",
	}
	if err := persistSettingsTextKeys(cfgPath, p2); err != nil {
		t.Fatalf("persist2: %v", err)
	}
	data, _ := os.ReadFile(cfgPath)
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		t.Fatal(err)
	}
	tSec, _ := generic["tasks"].(map[string]any)
	if _, has := tSec["notify"]; has {
		t.Errorf("notify 开时应删键: %v", tSec)
	}
	if _, has := tSec["auto_background"]; has {
		t.Errorf("auto_background 开时应删键: %v", tSec)
	}
	sigSec, _ := generic["signals"].(map[string]any)
	if _, has := sigSec["agent"]; has {
		t.Errorf("缺省值不应凭空创建 signals.agent: %v", sigSec)
	}

	// 已有 agent（手写或之前配置）时保存必须保留这段并写成显式三键。
	withAgent := `{"signals":{"agent":{"mode":"auto","quota":{"per_hour":3,"per_day_unanswered":5}}}}`
	if err := os.WriteFile(cfgPath, []byte(withAgent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := persistSettingsTextKeys(cfgPath, p2); err != nil {
		t.Fatalf("persist3: %v", err)
	}
	s3 := readTextSettings(cfgPath)
	if s3.SignalsAgentMode != "observe" || s3.SignalsQuotaPerHour != 0 || s3.SignalsQuotaPerDayUnanswered != 0 {
		t.Errorf("已有 agent 应被保留并写回缺省: %+v", s3)
	}

	// 非法值拒写。
	bad := []uiapi.SettingsPatch{
		{TasksSet: true, TasksMaxConcurrent: 0},
		{SignalsSet: true, SignalsAgentMode: "sometimes"},
		{SignalsSet: true, SignalsAgentMode: "observe", SignalsTopics: []string{port.SignalUserMessage}},
		{SignalsSet: true, SignalsAgentMode: "observe", SignalsTopics: []string{"no.such.topic"}},
		{SignalsSet: true, SignalsAgentMode: "observe", SignalsQuotaPerHour: -1},
		{SignalsSet: true, SignalsAgentMode: "observe", SignalsBudgetPerDayUSD: -0.1},
		{SignalsSet: true, SignalsAgentMode: "observe", SignalsBudgetGlobalPerDayUSD: math.NaN()},
	}
	for i, b := range bad {
		if err := persistSettingsTextKeys(cfgPath, b); err == nil {
			t.Errorf("case %d: 非法值应拒写", i)
		}
	}
}

// fakeSignalHistory 信号流水查询替身。
type fakeSignalHistory struct {
	recs []port.SignalRecord
	dead []port.SignalDeadLetter
}

func (f *fakeSignalHistory) History(context.Context, port.SignalQuery) ([]port.SignalRecord, error) {
	return f.recs, nil
}

func (f *fakeSignalHistory) DeadLetters(context.Context, int) ([]port.SignalDeadLetter, error) {
	return f.dead, nil
}

// TestTaskAdminSnapshotAndCreate 任务管理面：未启动报错、快照转换、新建模板并重新加载。
func TestTaskAdminSnapshotAndCreate(t *testing.T) {
	t.Parallel()
	none := &taskAdmin{w: &wiring{}}
	if snap := none.Snapshot(); snap.Err == "" || len(snap.Entries) != 0 {
		t.Fatalf("未启动快照 = %+v", snap)
	}

	tmp := t.TempDir()
	dir := filepath.Join(tmp, task.TaskDirName)
	svc := task.NewService(task.Options{Dir: dir, Profile: "default"})
	admin := &taskAdmin{w: &wiring{profileDir: tmp, taskSvc: svc}}
	if got := admin.Dir(); got != dir {
		t.Fatalf("Dir = %q, want %q", got, dir)
	}
	id, err := admin.Create()
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if id != "new-task" {
		t.Fatalf("Create id = %q, want new-task", id)
	}
	data, err := os.ReadFile(filepath.Join(dir, id+task.TaskFileSuffix))
	if err != nil {
		t.Fatalf("模板文件没写出: %v", err)
	}
	if !strings.Contains(string(data), "aqt: 1") || !strings.Contains(string(data), "enabled: false") {
		t.Errorf("模板内容不对:\n%s", data)
	}
	snap := admin.Snapshot()
	if snap.Err != "" || len(snap.Entries) != 1 {
		t.Fatalf("快照 = %+v", snap)
	}
	e := snap.Entries[0]
	if e.ID != id || !e.Valid || e.Enabled || e.EffectivePerm == "" || len(e.Triggers) != 1 {
		t.Errorf("条目投影不对: %+v", e)
	}
	id2, err := admin.Create()
	if err != nil || id2 != "new-task-2" {
		t.Fatalf("第二次 Create = %q, %v", id2, err)
	}
	// 写坏一个任务：无效条目带 文件:行:列 错误。
	if err := os.WriteFile(filepath.Join(dir, "broken.aqt"), []byte("---\naqt: 1\nunknown: 1\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	snap = admin.Snapshot()
	found := false
	for _, e := range snap.Entries {
		if e.ID == "broken" {
			found = true
			if e.Valid || !strings.Contains(e.LoadError, "broken.aqt:") {
				t.Errorf("无效条目 = %+v", e)
			}
		}
	}
	if !found {
		t.Errorf("无效任务应出现在列表里: %+v", snap.Entries)
	}
}

// TestSignalAdminSnapshot 信号管理面：流水与死信转换为只读视图。
func TestSignalAdminSnapshot(t *testing.T) {
	t.Parallel()
	h := &fakeSignalHistory{
		recs: []port.SignalRecord{{Topic: "job.done", Source: "job:1", Hits: 2, Delivered: 1, Text: "done"}},
		dead: []port.SignalDeadLetter{{Topic: "job.failed", Error: "queue full", Text: "x"}},
	}
	snap := (&signalAdmin{h: h}).Snapshot()
	if snap.Err != "" || len(snap.Records) != 1 || len(snap.DeadLetters) != 1 {
		t.Fatalf("快照 = %+v", snap)
	}
	if snap.Records[0].Topic != "job.done" || snap.Records[0].Delivered != 1 || snap.DeadLetters[0].Error != "queue full" {
		t.Errorf("投影不对: %+v", snap)
	}
	if empty := (&signalAdmin{}).Snapshot(); empty.Err == "" {
		t.Error("无 Hub 时应给出说明")
	}
}
