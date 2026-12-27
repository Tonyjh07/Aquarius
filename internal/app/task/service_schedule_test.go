package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestScheduleTriggersAndRecords(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "daily", promptTask("name: Daily\ntriggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)

	svc.TickAt(clk.Now())
	if exec.callCount() != 0 {
		t.Fatalf("should not run before due, calls=%d", exec.callCount())
	}
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "daily run", func() bool {
		st, err := svc.Status("daily")
		return err == nil && st.LastStatus == StatusOK && !st.Running
	})
	if exec.promptCount() != 1 {
		t.Fatalf("prompts = %d", exec.promptCount())
	}
	req := exec.lastPrompt()
	if req.TaskID != "daily" || req.TaskName != "Daily" || req.Prompt != "hello" || req.Perm != perm.ReadOnly || req.Model != "" {
		t.Fatalf("request = %+v", req)
	}
	if req.Trigger == "" || req.RunID == "" || req.SessionMode != SessionFresh || req.Title != "daily" {
		t.Fatalf("request trigger/session = %+v", req)
	}
	recs, err := svc.Logs("daily", 5)
	if err != nil || len(recs) != 1 {
		t.Fatalf("Logs = %v, %v", recs, err)
	}
	if recs[0].Status != StatusOK || recs[0].RunID != req.RunID || recs[0].Action != ActionPrompt {
		t.Fatalf("record = %+v", recs[0])
	}
	// 未到下一次不重跑。
	clk.Set(at9.Add(30 * time.Minute))
	svc.TickAt(at9.Add(30 * time.Minute))
	if exec.promptCount() != 1 {
		t.Fatalf("unexpected extra run")
	}
	next := mustAt(t, 2026, 12, 28, 9, 0)
	clk.Set(next)
	svc.TickAt(next)
	waitFor(t, "next day run", func() bool { return exec.promptCount() == 2 })
}

func TestCatchUpSkip(t *testing.T) {
	dir := t.TempDir()
	writeTaskFile(t, dir, "often", promptTask("triggers:\n  - schedule: every 15m\n"))
	clk1 := &testClock{at: mustAt(t, 2026, 12, 27, 8, 0)}
	exec1 := &fakeExec{}
	svc1 := NewService(Options{Dir: dir, Now: clk1.Now, Executor: exec1, Tick: time.Hour, Jitter: func(time.Duration) time.Duration { return 0 }})
	startService(t, svc1)
	svc1.TickAt(clk1.Now()) // 08:00 -> 下一点 08:15
	at815 := mustAt(t, 2026, 12, 27, 8, 15)
	clk1.Set(at815)
	svc1.TickAt(at815)
	waitFor(t, "first service run", func() bool {
		st, _ := svc1.Status("often")
		return st.LastStatus == StatusOK && !st.Running
	})
	svc1.Stop()

	clk2 := &testClock{at: mustAt(t, 2026, 12, 27, 9, 0)}
	exec2 := &fakeExec{}
	svc2 := NewService(Options{Dir: dir, Now: clk2.Now, Executor: exec2, Tick: time.Hour, Jitter: func(time.Duration) time.Duration { return 0 }})
	startService(t, svc2)
	svc2.TickAt(clk2.Now()) // 09:00：错过的 08:30 直接跳到 09:15
	time.Sleep(20 * time.Millisecond)
	if exec2.callCount() != 0 {
		t.Fatalf("missed=skip should not run at catch-up")
	}
	at915 := mustAt(t, 2026, 12, 27, 9, 15)
	clk2.Set(at915)
	svc2.TickAt(at915)
	waitFor(t, "resumed schedule", func() bool { return exec2.promptCount() == 1 })
}

func TestCatchUpOnce(t *testing.T) {
	dir := t.TempDir()
	writeTaskFile(t, dir, "often", promptTask("missed: once\ntriggers:\n  - schedule: every 15m\n"))
	clk1 := &testClock{at: mustAt(t, 2026, 12, 27, 8, 0)}
	exec1 := &fakeExec{}
	svc1 := NewService(Options{Dir: dir, Now: clk1.Now, Executor: exec1, Tick: time.Hour, Jitter: func(time.Duration) time.Duration { return 0 }})
	startService(t, svc1)
	svc1.TickAt(clk1.Now())
	at815 := mustAt(t, 2026, 12, 27, 8, 15)
	clk1.Set(at815)
	svc1.TickAt(at815)
	waitFor(t, "first service run", func() bool {
		st, _ := svc1.Status("often")
		return st.LastStatus == StatusOK && !st.Running
	})
	svc1.Stop()

	clk2 := &testClock{at: mustAt(t, 2026, 12, 27, 9, 0)}
	exec2 := &fakeExec{}
	svc2 := NewService(Options{Dir: dir, Now: clk2.Now, Executor: exec2, Tick: time.Hour, Jitter: func(time.Duration) time.Duration { return 0 }})
	startService(t, svc2)
	svc2.TickAt(clk2.Now())
	waitFor(t, "catch-up once run", func() bool { return exec2.promptCount() == 1 })
	time.Sleep(20 * time.Millisecond)
	if exec2.promptCount() != 1 {
		t.Fatalf("missed=once should only run once at catch-up, got %d", exec2.promptCount())
	}
}

func TestOnceTrigger(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "future", promptTask("triggers:\n  - schedule: once 2026-12-27 09:00\n"))
	writeTaskFile(t, opts.Dir, "past", promptTask("triggers:\n  - schedule: once 2026-12-26 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "once run", func() bool {
		st, _ := svc.Status("future")
		return st.LastStatus == StatusOK && st.Done
	})
	if exec.promptCount() != 1 {
		t.Fatalf("past once must stay expired; prompts=%d", exec.promptCount())
	}
	if st, _ := svc.Status("past"); !st.Expired {
		t.Fatalf("past once should be expired: %+v", st)
	}
	later := mustAt(t, 2026, 12, 28, 9, 0)
	clk.Set(later)
	svc.TickAt(later)
	time.Sleep(20 * time.Millisecond)
	if exec.promptCount() != 1 {
		t.Fatalf("once ran again")
	}
}

func TestSignalTriggerAndEvent(t *testing.T) {
	exec := &fakeExec{}
	bus := &fakeBus{}
	svc, opts, _ := newTaskService(t, exec, func(o *Options) { o.Bus = bus })
	writeTaskFile(t, opts.Dir, "down", promptTask("triggers:\n  - signal: task.done\n    source_prefix: task:up\n"))
	startService(t, svc)

	// 前缀不匹配不触发。
	svc.ObserveSignal(context.Background(), port.Signal{Topic: port.SignalTaskDone, Source: "task:other"})
	time.Sleep(20 * time.Millisecond)
	if exec.callCount() != 0 {
		t.Fatalf("prefix mismatch should not trigger")
	}
	sig := port.Signal{
		Topic: port.SignalTaskDone, Source: "task:up",
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "payload-1"}},
	}
	svc.ObserveSignal(context.Background(), sig)
	waitFor(t, "signal run", func() bool {
		st, _ := svc.Status("down")
		return st.LastStatus == StatusOK && !st.Running
	})
	waitFor(t, "task event published", func() bool { return len(bus.signals()) == 1 })
	req := exec.lastPrompt()
	if req.Prompt != "hello" || req.Signal != "payload-1" {
		t.Fatalf("signal request = %+v", req)
	}
	sigs := bus.signals()
	if len(sigs) != 1 {
		t.Fatalf("published = %+v", sigs)
	}
	got := sigs[0]
	if got.Topic != port.SignalTaskDone || got.Source != "task:down" || got.Trust != port.TrustHost ||
		got.Authority != port.SignalAuthorityStatement || got.Hop != 1 {
		t.Fatalf("event = %+v", got)
	}
	text := got.Parts[0].Text
	if !strings.Contains(text, `"task":"down"`) || !strings.Contains(text, `"status":"ok"`) || !strings.Contains(text, `"summary":"ok"`) {
		t.Fatalf("payload = %s", text)
	}
}

func TestSignalDepthGuard(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, _ := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "down", promptTask("triggers:\n  - signal: task.done\n"))
	startService(t, svc)
	svc.ObserveSignal(context.Background(), port.Signal{Topic: port.SignalTaskDone, Source: "x", Hop: MaxChainDepth})
	time.Sleep(20 * time.Millisecond)
	if exec.callCount() != 0 {
		t.Fatalf("depth over limit should not run")
	}
	recs, err := svc.Logs("down", 5)
	if err != nil || len(recs) != 1 || recs[0].Status != StatusSkipped || recs[0].Reason != ReasonDepth {
		t.Fatalf("records = %+v, err=%v", recs, err)
	}
}

func TestOverlapSkipAndQueue(t *testing.T) {
	release := make(chan struct{})
	exec := &fakeExec{prompt: func(context.Context, PromptRequest) Outcome {
		<-release
		return Outcome{Status: StatusOK, Summary: "ok"}
	}}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "skip", promptTask("triggers:\n  - schedule: every 15m\n"))
	writeTaskFile(t, opts.Dir, "queue", promptTask("overlap: queue\ntriggers:\n  - schedule: every 15m\n"))
	startService(t, svc)
	svc.TickAt(clk.Now()) // 08:00 -> 08:15
	at815 := mustAt(t, 2026, 12, 27, 8, 15)
	clk.Set(at815)
	svc.TickAt(at815)
	waitFor(t, "first runs start", func() bool { return exec.promptCount() == 2 })
	at830 := mustAt(t, 2026, 12, 27, 8, 30)
	clk.Set(at830)
	svc.TickAt(at830)
	time.Sleep(30 * time.Millisecond)
	if exec.promptCount() != 2 {
		t.Fatalf("queued task should not overlap: prompts=%d", exec.promptCount())
	}
	stSkip, _ := svc.Status("skip")
	if stSkip.LastReason != ReasonBusy {
		t.Fatalf("skip should be busy: %+v", stSkip)
	}
	stQueue, _ := svc.Status("queue")
	if !stQueue.Running || !stQueue.Queued {
		t.Fatalf("queue should have pending run: %+v", stQueue)
	}
	close(release)
	waitFor(t, "queued run executes", func() bool {
		s, _ := svc.Status("queue")
		return s.LastStatus == StatusOK && !s.Running && !s.Queued
	})
	if exec.promptCount() < 3 {
		t.Fatalf("queued run did not execute, prompts=%d", exec.promptCount())
	}
}

func TestMaxConcurrentSlots(t *testing.T) {
	release := make(chan struct{})
	exec := &fakeExec{prompt: func(context.Context, PromptRequest) Outcome {
		<-release
		return Outcome{Status: StatusOK, Summary: "ok"}
	}}
	svc, opts, clk := newTaskService(t, exec, func(o *Options) { o.MaxConcurrent = 1 })
	writeTaskFile(t, opts.Dir, "a", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	writeTaskFile(t, opts.Dir, "b", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "one run starts", func() bool { return exec.promptCount() == 1 })
	time.Sleep(40 * time.Millisecond)
	if exec.promptCount() != 1 {
		t.Fatalf("max concurrent 1 violated, prompts=%d", exec.promptCount())
	}
	close(release)
	waitFor(t, "both complete", func() bool {
		sa, _ := svc.Status("a")
		sb, _ := svc.Status("b")
		return sa.LastStatus == StatusOK && sb.LastStatus == StatusOK && !sa.Running && !sb.Running
	})
}

func TestRunsRetention(t *testing.T) {
	dir := t.TempDir()
	writeTaskFile(t, dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	runsDir := filepath.Join(dir, RunsDirName, "t")
	if err := os.MkdirAll(runsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(runsDir, "2026-10-01.jsonl")
	newer := filepath.Join(runsDir, "2026-12-20.jsonl")
	for _, p := range []string{old, newer} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	exec := &fakeExec{}
	svc, _, _ := newTaskService(t, exec, func(o *Options) { o.Dir = dir })
	startService(t, svc)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old run file should be pruned")
	}
	if _, err := os.Stat(newer); err != nil {
		t.Fatalf("recent run file should remain: %v", err)
	}
}
