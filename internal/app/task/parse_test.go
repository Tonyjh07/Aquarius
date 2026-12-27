package task

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

const fullExample = `---
aqt: 1
name: Inbox check
description: 工作时段每 30 分钟看一次新邮件
enabled: true
tz: UTC
window: "08:00-22:00"

triggers:
  - schedule: every 30m
    jitter: 2m
  - signal: task.done
    source_prefix: "task:daily"

action: prompt
gate: precheck.aqs
session:
  mode: reuse
  title: "Inbox ${task}"
perm: read-only
model: cheap-model
overlap: queue
missed: once

limits:
  timeout: 3m
  max_per_hour: 2
  max_per_day: 20
  budget_per_run_usd: 0.05
  budget_per_day_usd: 0.9
  max_failures: 3
  until: 2027-01-31

notify:
  when: findings
  quiet_hours: "23:00-08:00"

extensions:
  example-plugin:
    foo: bar
---

读取 ${task_dir}/last-seen.json 与当前收件箱，只汇报需要我处理的新邮件。
`

func TestParseFullExample(t *testing.T) {
	task, err := Parse("demo.aqt", []byte(fullExample))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if task.Name != "Inbox check" || task.Description == "" {
		t.Fatalf("name/description = %q/%q", task.Name, task.Description)
	}
	if !task.Enabled || task.TZ != "UTC" || task.Loc == nil {
		t.Fatalf("enabled/tz/loc = %v/%q/%v", task.Enabled, task.TZ, task.Loc)
	}
	if task.Window == nil || task.Window.Raw != "08:00-22:00" || task.Window.Start != 8*60 || task.Window.End != 22*60 {
		t.Fatalf("window = %+v", task.Window)
	}
	if len(task.Triggers) != 2 {
		t.Fatalf("triggers = %d", len(task.Triggers))
	}
	if task.Triggers[0].Kind != TriggerSchedule || task.Triggers[0].Jitter != 2*time.Minute || task.Triggers[0].Rule == nil {
		t.Fatalf("trigger[0] = %+v", task.Triggers[0])
	}
	if task.Triggers[1].Kind != TriggerSignal || task.Triggers[1].Topic != "task.done" || task.Triggers[1].SourcePrefix != "task:daily" {
		t.Fatalf("trigger[1] = %+v", task.Triggers[1])
	}
	if task.Action != ActionPrompt || task.Gate != "precheck.aqs" {
		t.Fatalf("action/gate = %q/%q", task.Action, task.Gate)
	}
	if task.SessionMode != SessionReuse || task.SessionTitle != "Inbox ${task}" {
		t.Fatalf("session = %q/%q", task.SessionMode, task.SessionTitle)
	}
	if task.Perm != perm.ReadOnly || task.Model != "cheap-model" {
		t.Fatalf("perm/model = %v/%q", task.Perm, task.Model)
	}
	if task.Overlap != OverlapQueue || task.Missed != MissedOnce {
		t.Fatalf("overlap/missed = %q/%q", task.Overlap, task.Missed)
	}
	if task.Timeout != 3*time.Minute || task.MaxPerHour != 2 || task.MaxPerDay != 20 {
		t.Fatalf("limits = %v/%d/%d", task.Timeout, task.MaxPerHour, task.MaxPerDay)
	}
	if task.BudgetPerRunUSD != 0.05 || task.BudgetPerDayUSD != 0.9 || task.MaxFailures != 3 {
		t.Fatalf("budgets = %v/%v/%d", task.BudgetPerRunUSD, task.BudgetPerDayUSD, task.MaxFailures)
	}
	if task.Until.Year() != 2027 || task.Until.Month() != 1 || task.Until.Day() != 31 || task.Until.Hour() != 23 {
		t.Fatalf("until = %v", task.Until)
	}
	if task.NotifyWhen != NotifyFindings || task.QuietHours == nil || task.QuietHours.Raw != "23:00-08:00" {
		t.Fatalf("notify = %q/%+v", task.NotifyWhen, task.QuietHours)
	}
	if !task.Extensions || !strings.Contains(task.Body, "${task_dir}") {
		t.Fatalf("extensions/body = %v/%q", task.Extensions, task.Body)
	}
}

func TestParseDefaults(t *testing.T) {
	raw := "---\naqt: 1\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\nhi\n"
	task, err := Parse("min.aqt", []byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !task.Enabled || task.TZ != "" || task.Loc != time.Local {
		t.Fatalf("tz default = %q/%v", task.TZ, task.Loc)
	}
	if task.Action != ActionPrompt || task.SessionMode != SessionFresh || task.SessionTitle != "${task}" {
		t.Fatalf("defaults = %q/%q/%q", task.Action, task.SessionMode, task.SessionTitle)
	}
	if task.Perm != perm.ReadOnly || task.Overlap != OverlapSkip || task.Missed != MissedSkip {
		t.Fatalf("policy defaults = %v/%q/%q", task.Perm, task.Overlap, task.Missed)
	}
	if task.Timeout != DefaultTimeout || task.MaxFailures != DefaultMaxFailures || task.NotifyWhen != NotifyFindings {
		t.Fatalf("limit defaults = %v/%d/%q", task.Timeout, task.MaxFailures, task.NotifyWhen)
	}
	if task.Window != nil || task.QuietHours != nil || task.Until.IsZero() == false {
		t.Fatalf("optional fields should be zero")
	}
}

func TestParseScriptTask(t *testing.T) {
	raw := "---\naqt: 1\naction: script\nscript: demo.aqs\ntriggers:\n  - schedule: hourly\n---\n"
	task, err := Parse("s.aqt", []byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if task.Action != ActionScript || task.Script != "demo.aqs" {
		t.Fatalf("action/script = %q/%q", task.Action, task.Script)
	}
}

func TestParseNotifyTask(t *testing.T) {
	raw := "---\naqt: 1\naction: notify\ntriggers:\n  - schedule: once 2026-12-25 09:00\n---\n提醒喝水\n"
	task, err := Parse("n.aqt", []byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if task.Action != ActionNotify {
		t.Fatalf("action = %q", task.Action)
	}
	tr := task.Triggers[0]
	if tr.Kind != TriggerOnce || tr.Once.Year() != 2026 || tr.Once.Month() != 12 || tr.Once.Day() != 25 || tr.Once.Hour() != 9 {
		t.Fatalf("once = %+v", tr)
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"no frontmatter", "aqt: 1\n"},
		{"unclosed frontmatter", "---\naqt: 1\n"},
		{"empty frontmatter", "---\n---\nbody\n"},
		{"missing aqt", "---\ntriggers:\n  - schedule: hourly\naction: prompt\n---\nhi\n"},
		{"wrong aqt", "---\naqt: 2\ntriggers:\n  - schedule: hourly\naction: prompt\n---\nhi\n"},
		{"unknown key", "---\naqt: 1\nfoo: bar\ntriggers:\n  - schedule: hourly\naction: prompt\n---\nhi\n"},
		{"duplicate key", "---\naqt: 1\naqt: 1\ntriggers:\n  - schedule: hourly\naction: prompt\n---\nhi\n"},
		{"bad action", "---\naqt: 1\naction: dance\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"script missing", "---\naqt: 1\naction: script\ntriggers:\n  - schedule: hourly\n---\n"},
		{"script body not allowed", "---\naqt: 1\naction: script\nscript: a.aqs\ntriggers:\n  - schedule: hourly\n---\nbody\n"},
		{"prompt body missing", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: hourly\n---\n\n"},
		{"always-ask perm", "---\naqt: 1\nperm: always-ask\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad perm", "---\naqt: 1\nperm: root\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad overlap", "---\naqt: 1\noverlap: parallel\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad missed", "---\naqt: 1\nmissed: all\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad session mode", "---\naqt: 1\nsession:\n  mode: shared\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad tz", "---\naqt: 1\ntz: Mars/Olympus\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad window", "---\naqt: 1\nwindow: 8-9\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"empty window", "---\naqt: 1\nwindow: \"08:00-08:00\"\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad notify when", "---\naqt: 1\nnotify:\n  when: sometimes\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad quiet hours", "---\naqt: 1\nnotify:\n  quiet_hours: 23-08\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"missing triggers", "---\naqt: 1\naction: prompt\n---\nhi\n"},
		{"empty triggers", "---\naqt: 1\naction: prompt\ntriggers: []\n---\nhi\n"},
		{"trigger multiple kinds", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: hourly\n    cron: \"0 9 * * *\"\n---\nhi\n"},
		{"trigger none", "---\naqt: 1\naction: prompt\ntriggers:\n  - jitter: 1m\n---\nhi\n"},
		{"signal with jitter", "---\naqt: 1\naction: prompt\ntriggers:\n  - signal: task.done\n    jitter: 1m\n---\nhi\n"},
		{"source prefix on schedule", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: hourly\n    source_prefix: x\n---\nhi\n"},
		{"bad signal topic", "---\naqt: 1\naction: prompt\ntriggers:\n  - signal: nope.nothing\n---\nhi\n"},
		{"bad cron", "---\naqt: 1\naction: prompt\ntriggers:\n  - cron: \"not a cron\"\n---\nhi\n"},
		{"bad schedule", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: yearly 09:00\n---\nhi\n"},
		{"bad once", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: once 2026-13-01 09:00\n---\nhi\n"},
		{"bad timeout", "---\naqt: 1\naction: prompt\nlimits:\n  timeout: abc\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"negative quota", "---\naqt: 1\naction: prompt\nlimits:\n  max_per_hour: -1\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"negative budget", "---\naqt: 1\naction: prompt\nlimits:\n  budget_per_run_usd: -0.1\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"bad until", "---\naqt: 1\naction: prompt\nlimits:\n  until: tomorrow\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
		{"unknown interpolant", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhello ${nope}\n"},
		{"unclosed interpolant", "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhello ${date\n"},
		{"bad interpolant in title", "---\naqt: 1\nsession:\n  title: \"x ${bad}\"\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nhi\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse("bad.aqt", []byte(tc.raw)); err == nil {
				t.Fatalf("expected error, got nil")
			} else {
				var pe *ParseError
				if !errors.As(err, &pe) {
					t.Fatalf("error type = %T (%v)", err, err)
				}
				if pe.File != "bad.aqt" || pe.Line <= 0 || pe.Col <= 0 || pe.Msg == "" {
					t.Fatalf("parse error = %+v", pe)
				}
				if !strings.Contains(pe.Error(), "bad.aqt:") {
					t.Fatalf("error text = %q", pe.Error())
				}
			}
		})
	}
}

func TestParseErrorLine(t *testing.T) {
	raw := "---\naqt: 1\naction: prompt\ntriggers:\n  - schedule: hourly\n---\nline ok\nbad ${oops}\n"
	_, err := Parse("line.aqt", []byte(raw))
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v", err)
	}
	if pe.Line != 8 {
		t.Fatalf("line = %d, want 8 (%v)", pe.Line, pe)
	}
}

func TestParseWindowCrossMidnight(t *testing.T) {
	w, err := ParseWindow("22:00-06:00")
	if err != nil {
		t.Fatalf("ParseWindow: %v", err)
	}
	at := func(h, m int) bool {
		return w.Contains(time.Date(2026, 12, 27, h, m, 0, 0, time.UTC))
	}
	if !at(23, 0) || !at(0, 0) || !at(5, 59) {
		t.Fatalf("inside points should match")
	}
	if at(6, 0) || at(12, 0) || at(21, 59) {
		t.Fatalf("outside points should not match")
	}
	if _, err := ParseWindow("bad"); err == nil {
		t.Fatalf("expected format error")
	}
}

func TestValidTaskID(t *testing.T) {
	ok := []string{"daily", "每日巡检", "a-b_c"}
	for _, id := range ok {
		if !ValidTaskID(id) {
			t.Fatalf("id %q should be valid", id)
		}
	}
	bad := []string{"", ".hidden", "a/b", "a\\b", "a b", "a\tb", strings.Repeat("x", 129)}
	for _, id := range bad {
		if ValidTaskID(id) {
			t.Fatalf("id %q should be invalid", id)
		}
	}
}
