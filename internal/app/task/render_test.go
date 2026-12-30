package task

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const richTaskRaw = `---
aqt: 1
name: 每日巡检
description: 检查磁盘与服务
enabled: true
tz: Asia/Shanghai
window: "08:00-22:00"
triggers:
  - schedule: daily 09:00
    jitter: 5m
  - cron: "*/30 * * * *"
  - signal: task.done
    source_prefix: "task:daily"
action: prompt
gate: precheck
session:
  mode: reuse
  title: "巡检 ${date}"
perm: strict
model: gpt-4o
overlap: queue
missed: once
limits:
  timeout: 5m
  max_per_hour: 2
  max_per_day: 10
  budget_per_run_usd: 0.05
  budget_per_day_usd: 0.5
  max_failures: 0
  until: "2027-01-31 12:00"
notify:
  when: always
  quiet_hours: "23:00-07:00"
extensions:
  acme:
    note: keep me
---
请检查 ${task} 的状态。
`

// TestRenderDraftRoundTrip 草稿 → 渲染 → 解析 → 草稿保持一致（含 extensions 与各类触发器）。
func TestRenderDraftRoundTrip(t *testing.T) {
	t.Parallel()
	task, err := Parse("daily.aqt", []byte(richTaskRaw))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	exts := extractExtensionsRaw(richTaskRaw)
	if !strings.Contains(exts, "acme:") || !strings.Contains(exts, "note: keep me") {
		t.Fatalf("extensions 截取 = %q", exts)
	}
	d1 := DraftFromTask(task, exts)
	out := string(RenderDraft(d1))
	task2, err := Parse("daily.aqt", []byte(out))
	if err != nil {
		t.Fatalf("reparse: %v\n%s", err, out)
	}
	d2 := DraftFromTask(task2, extractExtensionsRaw(out))
	if !reflect.DeepEqual(d1, d2) {
		t.Fatalf("round trip mismatch:\n%+v\n%+v\n%s", d1, d2, out)
	}
	if !strings.Contains(out, "extensions:\n  acme:\n    note: keep me") {
		t.Errorf("extensions 未原样保留:\n%s", out)
	}
	if !strings.Contains(out, "  - cron: \"*/30 * * * *\"") {
		t.Errorf("cron 未带引号:\n%s", out)
	}
}

// TestRenderDraftMinimal 新建草稿：只写非缺省项，解析即合法。
func TestRenderDraftMinimal(t *testing.T) {
	t.Parallel()
	d := port.TaskDraft{
		Name:    "daily-check",
		Enabled: false,
		Triggers: []port.TaskTriggerDraft{
			{Kind: TriggerSchedule, Schedule: "daily 09:00"},
		},
		Action: ActionPrompt,
		Body:   "在这里写任务要做什么。",
	}
	out := string(RenderDraft(d))
	for _, want := range []string{"---\naqt: 1\n", "enabled: false\n", "name: daily-check\n", "  - schedule: \"daily 09:00\"\n", "在这里写任务要做什么。"} {
		if !strings.Contains(out, want) {
			t.Errorf("渲染缺少 %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"action:", "perm:", "session:", "limits:", "notify:", "tz:", "overlap:"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("缺省项不应写出 %q:\n%s", unwanted, out)
		}
	}
	task, err := Parse("new-task.aqt", []byte(out))
	if err != nil {
		t.Fatalf("parse rendered: %v\n%s", err, out)
	}
	if task.Name != "daily-check" || task.Enabled || task.Action != ActionPrompt || len(task.Triggers) != 1 {
		t.Errorf("parsed = %+v", task)
	}
}

// TestRenderDraftMaxFailuresPointer 指针区分「不写（缺省 3）」与「显式 0」。
func TestRenderDraftMaxFailuresPointer(t *testing.T) {
	t.Parallel()
	zero := 0
	three := 3
	base := port.TaskDraft{
		Enabled:  true,
		Triggers: []port.TaskTriggerDraft{{Kind: TriggerSignal, Signal: "task.done"}},
		Action:   ActionNotify,
		Body:     "done",
	}
	d := base
	d.MaxFailures = &three
	if strings.Contains(string(RenderDraft(d)), "max_failures") {
		t.Error("缺省 3 不应写出 max_failures")
	}
	d.MaxFailures = &zero
	out := string(RenderDraft(d))
	if !strings.Contains(out, "max_failures: 0") {
		t.Errorf("显式 0 应写出:\n%s", out)
	}
	if task, err := Parse("x.aqt", []byte(out)); err != nil || task.MaxFailures != 0 {
		t.Fatalf("parse max_failures=0: %+v, %v", task, err)
	}
}

// TestExtractExtensionsRaw 只截顶层 extensions 段，不吞后续顶层键。
func TestExtractExtensionsRaw(t *testing.T) {
	t.Parallel()
	raw := "---\naqt: 1\nextensions:\n  a: 1\n\nname: x\n---\nbody\n"
	got := extractExtensionsRaw(raw)
	if got != "extensions:\n  a: 1\n" {
		t.Fatalf("extensions = %q", got)
	}
	if extractExtensionsRaw("---\naqt: 1\n---\n") != "" {
		t.Error("无 extensions 应给空")
	}
}

// TestServiceEditSaveDelete 服务侧：读取草稿、保存校验、新建冲突、删除与重新加载。
func TestServiceEditSaveDelete(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := NewService(Options{Dir: dir, Profile: "test"})
	if v := svc.Edit("missing"); v.Exists || v.Valid || v.Error != "" {
		t.Fatalf("不存在的任务 Edit = %+v", v)
	}

	// 非法草稿（空正文）保存被拒，且不落盘。
	if err := svc.SaveText("bad", "---\naqt: 1\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\n", true); err == nil {
		t.Fatal("空正文应被拒")
	}
	if v := svc.Edit("bad"); v.Exists {
		t.Fatal("校验失败不应写出文件")
	}

	// 合法新建。
	text := "---\naqt: 1\nname: Daily\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\n\nhi\n"
	if err := svc.SaveText("daily", text, true); err != nil {
		t.Fatalf("save new: %v", err)
	}
	v := svc.Edit("daily")
	if !v.Exists || !v.Valid || v.Draft.Name != "Daily" || len(v.Draft.Triggers) != 1 {
		t.Fatalf("Edit = %+v", v)
	}
	if err := svc.SaveText("daily", text, true); err == nil || !strings.Contains(err.Error(), i18n.Tf("task.err.exists", "id", "daily")) {
		t.Fatalf("同名新建应报存在: %v", err)
	}
	// 覆盖保存。
	text2 := strings.Replace(text, "hi", "hello", 1)
	if err := svc.SaveDraft("daily", v.Draft, false); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if got := svc.Edit("daily").Text; !strings.Contains(got, "hi") {
		t.Fatalf("save draft 后文本丢失正文: %q", got)
	}
	if err := svc.SaveText("daily", text2, false); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if got := svc.Edit("daily").Draft.Body; strings.TrimSpace(got) != "hello" {
		t.Fatalf("overwrite body = %q", got)
	}
	// 写坏再保存：校验失败不动原文件。
	if err := svc.SaveText("daily", "---\naqt: 2\n---\n", false); err == nil {
		t.Fatal("坏版本应被拒")
	}
	if !strings.Contains(svc.Edit("daily").Text, "hello") {
		t.Fatal("失败保存不应改动原文件")
	}

	// 删除：文件没了、快照里也没了；再删报不存在。
	if err := svc.Delete("daily"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if svc.Edit("daily").Exists {
		t.Fatal("删除后文件仍存在")
	}
	for _, e := range svc.List() {
		if e.ID == "daily" {
			t.Fatalf("删除后列表仍含 daily: %+v", e)
		}
	}
	if err := svc.Delete("daily"); err == nil {
		t.Fatal("重复删除应报错")
	}
	// 非法 ID。
	if err := svc.SaveText("../x", text, true); err == nil {
		t.Fatal("非法 ID 应被拒")
	}
}

// TestServiceEditChecksEnv 保存时走环境检查：未声明模型被拒。
func TestServiceEditChecksEnv(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := NewService(Options{
		Dir: dir, Profile: "test",
		ModelExists: func(m string) error {
			if m == "ok-model" {
				return nil
			}
			return errModelNotDeclared
		},
	})
	base := "---\naqt: 1\nmodel: %s\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\n\nhi\n"
	if err := svc.SaveText("a", strings.Replace(base, "%s", "bad-model", 1), true); err == nil {
		t.Fatal("未声明模型应被拒")
	}
	if err := svc.SaveText("a", strings.Replace(base, "%s", "ok-model", 1), true); err != nil {
		t.Fatalf("已声明模型应可保存: %v", err)
	}
}

var errModelNotDeclared = errString("model not declared")

type errString string

func (e errString) Error() string { return string(e) }
