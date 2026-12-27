package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// runDailyOnce 写好任务并在 08:00 初始化、09:00 触发一次，等它收尾。
func runDailyOnce(t *testing.T, extra string, exec *fakeExec, mutate func(*Options)) (*Service, *Options, *testClock) {
	t.Helper()
	if exec == nil {
		exec = &fakeExec{}
	}
	svc, opts, clk := newTaskService(t, exec, mutate)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"+extra))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "run finish", func() bool {
		st, err := svc.Status("t")
		return err == nil && st.LastStatus != "" && !st.Running
	})
	return svc, opts, clk
}

func TestGateReasons(t *testing.T) {
	stateFor := func(content string) string {
		return content
	}
	cases := []struct {
		name     string
		extra    string
		state    string
		mutate   func(*Options)
		wantCode string
	}{
		{"disabled", "enabled: false\n", "", nil, ReasonDisabled},
		{"window before disabled", "enabled: false\nwindow: \"10:00-12:00\"\n", "", nil, ReasonOutOfWindow},
		{"expired", "limits:\n  until: 2026-12-26\n", "", nil, ReasonExpired},
		{"quota hour", "limits:\n  max_per_hour: 1\n", stateFor(`{"version":1,"tasks":{"t":{"hour_key":"2026122709","hour_count":1,"day_key":"2026-12-27"}}}`), nil, ReasonQuotaHour},
		{"quota day", "limits:\n  max_per_day: 1\n", stateFor(`{"version":1,"tasks":{"t":{"hour_key":"2026122709","day_key":"2026-12-27","day_count":1}}}`), nil, ReasonQuotaDay},
		{"task budget", "limits:\n  budget_per_day_usd: 1.0\n", stateFor(`{"version":1,"tasks":{"t":{"day_key":"2026-12-27","day_spent_usd":1.5}}}`), nil, ReasonBudgetTask},
		{
			"global budget", "", "", func(o *Options) {
				o.GlobalBudgetUSD = 2
				o.GlobalSpent = func() (float64, error) { return 2, nil }
			}, ReasonBudgetGlobal,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exec := &fakeExec{}
			svc, opts, clk := newTaskService(t, exec, tc.mutate)
			if tc.state != "" {
				writeStateJSON(t, opts.Dir, tc.state)
			}
			writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:15\n"+tc.extra))
			startService(t, svc)
			init := mustAt(t, 2026, 12, 27, 9, 0)
			clk.Set(init)
			svc.TickAt(init)
			at9 := mustAt(t, 2026, 12, 27, 9, 15)
			clk.Set(at9)
			svc.TickAt(at9)
			waitFor(t, "skip recorded", func() bool {
				st, err := svc.Status("t")
				return err == nil && st.LastStatus == StatusSkipped
			})
			st, _ := svc.Status("t")
			if st.LastReason != tc.wantCode {
				t.Fatalf("reason = %q, want %q", st.LastReason, tc.wantCode)
			}
			if exec.callCount() != 0 {
				t.Fatalf("executor should not run on gated trigger")
			}
			recs, _ := svc.Logs("t", 5)
			if len(recs) != 1 || recs[0].Status != StatusSkipped || recs[0].Reason != tc.wantCode {
				t.Fatalf("records = %+v", recs)
			}
		})
	}
}

func TestPausedGate(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	if err := svc.Pause("t"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "paused skip", func() bool {
		st, _ := svc.Status("t")
		return st.LastReason == ReasonPaused
	})
	if exec.callCount() != 0 {
		t.Fatalf("paused task ran")
	}
	if err := svc.Resume("t"); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if st, _ := svc.Status("t"); st.Paused {
		t.Fatalf("resume did not clear paused: %+v", st)
	}
}

func writeStateJSON(t *testing.T, tasksDir, raw string) {
	t.Helper()
	if err := os.MkdirAll(tasksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tasksDir, StateFileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGateScriptPassAndFail(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, func(o *Options) {
		o.ResolveScript = func(name string) (string, error) { return "/fake/" + name, nil }
	})
	writeTaskFile(t, opts.Dir, "t", promptTask("gate: pre.aqs\ntriggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	exec.gate = func(context.Context, GateRequest) (bool, string) { return false, "not now" }
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "gate fail finish", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusSkipped && !st.Running
	})
	if st, _ := svc.Status("t"); st.LastReason != ReasonGated || exec.promptCount() != 0 {
		t.Fatalf("gate fail = %+v prompts=%d", st, exec.promptCount())
	}
	if len(exec.gates) != 1 || exec.gates[0].GatePath != "/fake/pre.aqs" {
		t.Fatalf("gate requests = %+v", exec.gates)
	}
	// 通过闸门：手动运行（跳过配额/窗口等）应走到动作。
	exec.gate = func(context.Context, GateRequest) (bool, string) { return true, "" }
	if _, err := svc.Run(context.Background(), "t", RunOptions{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	waitFor(t, "manual run", func() bool { return exec.promptCount() == 1 })
}

func TestGateTimeout(t *testing.T) {
	exec := &fakeExec{
		gate: func(ctx context.Context, _ GateRequest) (bool, string) {
			<-ctx.Done()
			return false, ctx.Err().Error()
		},
	}
	svc, opts, clk := newTaskService(t, exec, func(o *Options) {
		o.ResolveScript = func(name string) (string, error) { return "/fake/" + name, nil }
	})
	writeTaskFile(t, opts.Dir, "t", promptTask("gate: pre.aqs\nlimits:\n  timeout: 20ms\ntriggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "gate timeout", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusFailed && !st.Running
	})
	st, _ := svc.Status("t")
	if st.LastReason != ReasonTimeout {
		t.Fatalf("reason = %q", st.LastReason)
	}
	if exec.promptCount() != 0 {
		t.Fatalf("gate timeout must not run action")
	}
}

func TestNotificationPolicy(t *testing.T) {
	cases := []struct {
		name     string
		extra    string
		out      Outcome
		wantSent int
	}{
		{"findings ok", "", Outcome{Status: StatusOK, Summary: "found"}, 1},
		{"findings empty summary", "", Outcome{Status: StatusOK}, 0},
		{"findings quiet", "", Outcome{Status: StatusOK, Summary: "found", Quiet: true}, 0},
		{"findings failed", "", Outcome{Status: StatusFailed, Error: "bad"}, 1},
		{"findings canceled", "", Outcome{Status: StatusCancelled, Error: "stop"}, 1},
		{"always quiet", "notify:\n  when: always\n", Outcome{Status: StatusOK, Quiet: true}, 1},
		{"failure ok", "notify:\n  when: failure\n", Outcome{Status: StatusOK, Summary: "found"}, 0},
		{"failure failed", "notify:\n  when: failure\n", Outcome{Status: StatusFailed, Error: "bad"}, 1},
		{"never failed", "notify:\n  when: never\n", Outcome{Status: StatusFailed, Error: "bad"}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			note := &fakeNotifier{ok: true}
			out := tc.out
			exec := &fakeExec{prompt: func(context.Context, PromptRequest) Outcome { return out }}
			svc, _, _ := runDailyOnce(t, tc.extra, exec, func(o *Options) { o.Notifier = note })
			_ = svc
			if got := len(note.notes()); got != tc.wantSent {
				t.Fatalf("notifications = %d (%+v), want %d", got, note.notes(), tc.wantSent)
			}
			recs, _ := svc.Logs("t", 5)
			if len(recs) != 1 {
				t.Fatalf("records = %+v", recs)
			}
			switch {
			case tc.wantSent > 0 && recs[0].Notify != NotifyStateSent:
				t.Fatalf("record notify = %q", recs[0].Notify)
			case tc.wantSent == 0 && tc.out.Status == StatusOK && recs[0].Notify != "":
				t.Fatalf("record notify should be empty: %q", recs[0].Notify)
			}
		})
	}
}

func TestQuietHoursSuppress(t *testing.T) {
	note := &fakeNotifier{ok: true}
	exec := &fakeExec{prompt: func(context.Context, PromptRequest) Outcome {
		return Outcome{Status: StatusOK, Summary: "found"}
	}}
	svc, _, _ := runDailyOnce(t, "notify:\n  quiet_hours: \"08:00-10:00\"\n", exec, func(o *Options) { o.Notifier = note })
	if len(note.notes()) != 0 {
		t.Fatalf("quiet hours should suppress notifications: %+v", note.notes())
	}
	recs, _ := svc.Logs("t", 5)
	if len(recs) != 1 || recs[0].Notify != NotifyStateSuppressed {
		t.Fatalf("records = %+v", recs)
	}
}

func TestNotifyAction(t *testing.T) {
	note := &fakeNotifier{ok: true}
	exec := &fakeExec{}
	raw := "---\naqt: 1\ntz: UTC\nnotify:\n  quiet_hours: \"08:00-10:00\"\naction: notify\ntriggers:\n  - schedule: daily 09:00\n---\ndrink water\n"
	svc, opts, clk := newTaskService(t, exec, func(o *Options) { o.Notifier = note })
	writeTaskFile(t, opts.Dir, "water", raw)
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "notify action", func() bool {
		st, _ := svc.Status("water")
		return st.LastStatus == StatusOK && !st.Running
	})
	if exec.callCount() != 0 {
		t.Fatalf("notify action must not call executor")
	}
	if len(note.notes()) != 0 {
		t.Fatalf("quiet hours should suppress notify action")
	}
	recs, _ := svc.Logs("water", 5)
	if len(recs) != 1 || recs[0].Notify != NotifyStateSuppressed || recs[0].Summary != "drink water" {
		t.Fatalf("records = %+v", recs)
	}
	// 去掉免打扰再手动试跑：直接发通知。
	if err := os.WriteFile(filepath.Join(opts.Dir, "water"+TaskFileSuffix),
		[]byte("---\naqt: 1\ntz: UTC\naction: notify\ntriggers:\n  - schedule: daily 09:00\n---\ndrink water\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.Reload()
	if _, err := svc.Run(context.Background(), "water", RunOptions{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	waitFor(t, "manual notify", func() bool { return len(note.notes()) == 1 })
	if n := note.notes()[0]; !strings.Contains(n.body, "drink water") {
		t.Fatalf("note = %+v", n)
	}
}

func TestAutoPauseAndResume(t *testing.T) {
	note := &fakeNotifier{ok: true}
	exec := &fakeExec{prompt: func(context.Context, PromptRequest) Outcome {
		return Outcome{Status: StatusFailed, Error: "boom"}
	}}
	svc, opts, clk := newTaskService(t, exec, func(o *Options) { o.Notifier = note })
	writeTaskFile(t, opts.Dir, "t", promptTask("limits:\n  max_failures: 2\n  timeout: 0\ntriggers:\n  - schedule: every 15m\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	t1 := mustAt(t, 2026, 12, 27, 8, 15)
	clk.Set(t1)
	svc.TickAt(t1)
	waitFor(t, "first failure", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusFailed && !st.Running && !st.Paused
	})
	t2 := mustAt(t, 2026, 12, 27, 8, 30)
	clk.Set(t2)
	svc.TickAt(t2)
	waitFor(t, "auto pause", func() bool {
		st, _ := svc.Status("t")
		return st.Paused && !st.Running
	})
	st, _ := svc.Status("t")
	if st.PauseReason != "max_failures" || st.Failures != 2 {
		t.Fatalf("status = %+v", st)
	}
	notes := note.notes()
	if len(notes) != 2 || notes[1].title == notes[0].title || !strings.Contains(notes[1].body, "2") {
		t.Fatalf("notes = %+v", notes)
	}
	t3 := mustAt(t, 2026, 12, 27, 8, 45)
	clk.Set(t3)
	svc.TickAt(t3)
	waitFor(t, "paused skip", func() bool {
		s, _ := svc.Status("t")
		return s.LastReason == ReasonPaused
	})
	if exec.promptCount() != 2 {
		t.Fatalf("paused task should not run: prompts=%d", exec.promptCount())
	}
	if err := svc.Resume("t"); err != nil {
		t.Fatal(err)
	}
	if s, _ := svc.Status("t"); s.Paused || s.Failures != 0 {
		t.Fatalf("resume should clear pause and failures: %+v", s)
	}
}

func TestManualRunSkipsGatesAndDryRun(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeStateJSON(t, opts.Dir, `{"version":1,"tasks":{"t":{"hour_key":"2026122708","hour_count":9,"day_key":"2026-12-27","day_count":9}}}`)
	writeTaskFile(t, opts.Dir, "t", "---\naqt: 1\ntz: UTC\nenabled: false\nwindow: \"10:00-12:00\"\nperm: full-access\nlimits:\n  max_per_hour: 1\n  until: 2020-01-01\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\nrun at ${date} ${time}\n")
	startService(t, svc)
	svc.TickAt(clk.Now())
	reply, err := svc.Run(context.Background(), "t", RunOptions{DryRun: true})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if reply.DryRun == nil || reply.DryRun.Prompt != "run at 2026-12-27 08:00" || reply.DryRun.Perm != "full-access" {
		t.Fatalf("dry run = %+v", reply.DryRun)
	}
	if exec.callCount() != 0 {
		t.Fatalf("dry run must not execute")
	}
	reply, err = svc.Run(context.Background(), "t", RunOptions{Session: "sess-1"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !reply.Accepted || reply.RunID == "" {
		t.Fatalf("reply = %+v", reply)
	}
	waitFor(t, "manual run", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusOK && !st.Running
	})
	req := exec.lastPrompt()
	if req.Prompt != "run at 2026-12-27 08:00" || req.ExistingSession != "sess-1" || req.Trigger != TriggerManual {
		t.Fatalf("request = %+v", req)
	}
}

func TestManualRunBudgetBlocked(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeStateJSON(t, opts.Dir, `{"version":1,"tasks":{"t":{"day_key":"2026-12-27","day_spent_usd":1}}}`)
	writeTaskFile(t, opts.Dir, "t", promptTask("limits:\n  budget_per_day_usd: 0.5\ntriggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	if _, err := svc.Run(context.Background(), "t", RunOptions{}); err == nil {
		t.Fatalf("expected budget blocked error")
	}
	if exec.callCount() != 0 {
		t.Fatalf("blocked run should not execute")
	}
}

func TestExecutorFailureAndBudgetUsage(t *testing.T) {
	exec := &fakeExec{prompt: func(context.Context, PromptRequest) Outcome {
		return Outcome{Status: StatusOK, Summary: "done", CostUSD: 0.25, Session: "sess-9"}
	}}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("session:\n  mode: reuse\ntriggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "run", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusOK && !st.Running
	})
	st, _ := svc.Status("t")
	if st.DaySpentUSD != 0.25 || st.DayCount != 1 || st.HourCount != 1 {
		t.Fatalf("state = %+v", st)
	}
	next := mustAt(t, 2026, 12, 28, 9, 0)
	clk.Set(next)
	svc.TickAt(next)
	waitFor(t, "next run reuse", func() bool { return exec.promptCount() == 2 })
	if req := exec.lastPrompt(); req.ReuseSession != "sess-9" {
		t.Fatalf("reuse session = %q", req.ReuseSession)
	}
	st, _ = svc.Status("t")
	if st.DaySpentUSD != 0.25 {
		t.Fatalf("day spend should roll over: %+v", st)
	}
}

func TestStopTaskCancelsRunning(t *testing.T) {
	started := make(chan struct{}, 1)
	exec := &fakeExec{prompt: func(ctx context.Context, _ PromptRequest) Outcome {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return Outcome{Status: StatusCancelled, Reason: ReasonCancelled, Error: ctx.Err().Error()}
	}}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("run did not start")
	}
	if err := svc.StopTask("t"); err != nil {
		t.Fatalf("StopTask: %v", err)
	}
	waitFor(t, "cancelled", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusCancelled && !st.Running
	})
}

func TestErrorsNoExecutor(t *testing.T) {
	svc, opts, clk := newTaskService(t, nil, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	at9 := mustAt(t, 2026, 12, 27, 9, 0)
	clk.Set(at9)
	svc.TickAt(at9)
	waitFor(t, "failure", func() bool {
		st, _ := svc.Status("t")
		return st.LastStatus == StatusFailed && !st.Running
	})
	if st, _ := svc.Status("t"); st.LastError == "" {
		t.Fatalf("expected error message: %+v", st)
	}
	if _, err := svc.Run(context.Background(), "missing", RunOptions{}); err == nil {
		t.Fatal("expected unknown task error")
	}
	reply, err := svc.Run(context.Background(), "t", RunOptions{DryRun: true})
	if err != nil || reply.DryRun == nil {
		t.Fatalf("dry-run without executor should still expand: %+v, %v", reply, err)
	}
}

func TestObserveSignalAfterStopIgnored(t *testing.T) {
	exec := &fakeExec{}
	svc, opts, clk := newTaskService(t, exec, nil)
	writeTaskFile(t, opts.Dir, "t", promptTask("triggers:\n  - schedule: daily 09:00\n"))
	startService(t, svc)
	svc.TickAt(clk.Now())
	svc.Stop()
	svc.ObserveSignal(context.Background(), port.Signal{Topic: port.SignalTaskDone, Source: "x"})
	time.Sleep(10 * time.Millisecond)
	if exec.callCount() != 0 {
		t.Fatalf("stopped service should ignore signals")
	}
}
