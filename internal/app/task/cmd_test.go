package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTaskListAndShow(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "good", promptTask("name: Good\ntriggers:\n  - schedule: daily 09:00\n"))
	writeTaskFile(t, opts.Dir, "bad", "---\naqt: 2\n---\n")
	startService(t, svc)
	svc.TickAt(clk.Now())

	out, err := svc.Exec(context.Background(), []string{"list"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.Contains(out, "good") || !strings.Contains(out, "bad") {
		t.Fatalf("list output = %q", out)
	}
	if !strings.Contains(out, "09:00") {
		t.Fatalf("list should show next trigger: %q", out)
	}
	show, err := svc.Exec(context.Background(), []string{"show", "good"})
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	for _, want := range []string{"good", "read-only", "daily 09:00"} {
		if !strings.Contains(show, want) {
			t.Fatalf("show output %q missing %q", show, want)
		}
	}
	if _, err := svc.Exec(context.Background(), []string{"show", "bad"}); err != nil {
		t.Fatalf("show invalid should return text: %v", err)
	}
	if _, err := svc.Exec(context.Background(), []string{"show"}); err == nil {
		t.Fatal("show without id should fail")
	}
	if _, err := svc.Exec(context.Background(), []string{}); err == nil {
		t.Fatal("empty args should fail")
	}
	if _, err := svc.Exec(context.Background(), []string{"bogus"}); err == nil {
		t.Fatal("unknown subcommand should fail")
	}
}

func TestTaskCheckRunPauseLogs(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())

	check, err := svc.Exec(context.Background(), []string{"check", "t"})
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !strings.Contains(check, "t") {
		t.Fatalf("check output = %q", check)
	}
	if _, err := svc.Exec(context.Background(), []string{"check", "missing"}); err != nil {
		t.Fatalf("check missing should return line: %v", err)
	}

	dry, err := svc.Exec(context.Background(), []string{"run", "t", "--dry-run"})
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if !strings.Contains(dry, "hello") || exec.callCount() != 0 {
		t.Fatalf("dry-run output = %q calls=%d", dry, exec.callCount())
	}

	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "scheduled run", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusOK && !st.Running
	})
	logs, err := svc.Exec(context.Background(), []string{"logs", "t", "--limit", "5"})
	if err != nil {
		t.Fatalf("logs: %v", err)
	}
	if !strings.Contains(logs, "t") {
		t.Fatalf("logs output = %q", logs)
	}
	if _, err := svc.Exec(context.Background(), []string{"logs", "t", "--limit", "0"}); err == nil {
		t.Fatal("bad limit should fail")
	}

	if _, err := svc.Exec(context.Background(), []string{"pause", "t"}); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if st, _ := svc.Status("t"); !st.Paused {
		t.Fatal("task should be paused")
	}
	if _, err := svc.Exec(context.Background(), []string{"resume", "t"}); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if st, _ := svc.Status("t"); st.Paused {
		t.Fatal("task should be resumed")
	}
	if _, err := svc.Exec(context.Background(), []string{"stop", "t"}); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := svc.Exec(context.Background(), []string{"reload"}); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, err := svc.Exec(context.Background(), []string{"run", "t", "--bogus"}); err == nil {
		t.Fatal("unknown flag should fail")
	}
}

func TestStoreStateCorruptAndRuns(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, StateFileName), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{Dir: dir})
	if err := svc.LoadState(); err == nil {
		t.Fatal("corrupt state should report error")
	}
	if len(svc.state.Tasks) != 0 {
		t.Fatal("corrupt state should start empty")
	}
	// runs 读写与倒序。
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		rec := RunRecord{RunID: "r" + string(rune('0'+i)), Status: StatusOK, StartedAt: now}
		if err := appendRun(dir, "t", rec, now, time.UTC); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := readRuns(dir, "t", 2)
	if err != nil || len(recs) != 2 {
		t.Fatalf("readRuns = %v, %v", recs, err)
	}
	if recs[0].RunID != "r2" || recs[1].RunID != "r1" {
		t.Fatalf("order = %+v", recs)
	}
	if _, err := readRuns(dir, "missing", 2); err != nil {
		t.Fatalf("missing runs dir should be empty: %v", err)
	}
}

func TestReloadSwapsInvalid(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	// 改坏文件后 reload：无效、不调度。
	if err := os.WriteFile(filepath.Join(opts.Dir, "t"+TaskFileSuffix), []byte("---\naqt: 9\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checks := svc.Reload()
	if len(checks) != 1 || checks[0].OK {
		t.Fatalf("checks = %+v", checks)
	}
	if _, err := svc.Status("t"); err != nil {
		// 无效任务仍可按状态查询（Valid=false）。
		t.Fatalf("Status invalid: %v", err)
	} else if st, _ := svc.Status("t"); st.Valid {
		t.Fatal("reloaded task should be invalid")
	}
	// 删掉文件后 list 为空。
	if err := os.Remove(filepath.Join(opts.Dir, "t"+TaskFileSuffix)); err != nil {
		t.Fatal(err)
	}
	svc.Reload()
	if entries := svc.List(); len(entries) != 0 {
		t.Fatalf("entries = %+v", entries)
	}
}
