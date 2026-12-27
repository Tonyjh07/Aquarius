package task

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// helpers_test.go 任务测试的公共替身：假执行器、假通知、假总线、临时任务文件与轮询等待。

type fakeExec struct {
	mu      sync.Mutex
	prompts []PromptRequest
	scripts []ScriptRequest
	gates   []GateRequest
	prompt  func(context.Context, PromptRequest) Outcome
	script  func(context.Context, ScriptRequest) Outcome
	gate    func(context.Context, GateRequest) (bool, string)
	calls   int
}

func (f *fakeExec) RunPrompt(ctx context.Context, req PromptRequest) Outcome {
	f.mu.Lock()
	f.prompts = append(f.prompts, req)
	f.calls++
	fn := f.prompt
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return Outcome{Status: StatusOK, Summary: "ok"}
}

func (f *fakeExec) RunScript(ctx context.Context, req ScriptRequest) Outcome {
	f.mu.Lock()
	f.scripts = append(f.scripts, req)
	f.calls++
	fn := f.script
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return Outcome{Status: StatusOK, Summary: "script ok"}
}

func (f *fakeExec) RunGate(ctx context.Context, req GateRequest) (bool, string) {
	f.mu.Lock()
	f.gates = append(f.gates, req)
	fn := f.gate
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return true, ""
}

func (f *fakeExec) setPrompt(fn func(context.Context, PromptRequest) Outcome) {
	f.mu.Lock()
	f.prompt = fn
	f.mu.Unlock()
}

func (f *fakeExec) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeExec) promptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prompts)
}

func (f *fakeExec) lastPrompt() PromptRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.prompts) == 0 {
		return PromptRequest{}
	}
	return f.prompts[len(f.prompts)-1]
}

type fakeNote struct {
	title   string
	body    string
	session conversation.ID
}

type fakeNotifier struct {
	mu   sync.Mutex
	ok   bool
	sent []fakeNote
}

func (n *fakeNotifier) CanNotify() bool { return n.ok }

func (n *fakeNotifier) Notify(title, body string, session conversation.ID) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, fakeNote{title: title, body: body, session: session})
	return nil
}

func (n *fakeNotifier) notes() []fakeNote {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]fakeNote(nil), n.sent...)
}

type fakeBus struct {
	mu   sync.Mutex
	sigs []port.Signal
}

func (b *fakeBus) Publish(_ context.Context, sig port.Signal) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sigs = append(b.sigs, sig)
	return nil
}

func (b *fakeBus) signals() []port.Signal {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]port.Signal(nil), b.sigs...)
}

type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) Set(at time.Time) {
	c.mu.Lock()
	c.at = at
	c.mu.Unlock()
}

func writeTaskFile(t *testing.T, tasksDir, id, content string) {
	t.Helper()
	if err := os.MkdirAll(tasksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tasksDir, id+TaskFileSuffix), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// promptTask 生成一个最小可用 prompt 任务（UTC 时区、正文 hello）。
func promptTask(extra string) string {
	return "---\naqt: 1\ntz: UTC\n" + extra + "action: prompt\n---\nhello\n"
}

func newTaskService(t *testing.T, exec Executor, mutate func(*Options)) (*Service, *Options, *testClock) {
	t.Helper()
	clk := &testClock{at: time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)}
	dir := t.TempDir()
	opts := &Options{
		Dir: dir, Profile: "test", Now: clk.Now,
		Executor: exec, Tick: time.Hour,
		Jitter: func(time.Duration) time.Duration { return 0 },
	}
	if mutate != nil {
		mutate(opts)
	}
	svc := NewService(*opts)
	return svc, opts, clk
}

func startService(t *testing.T, svc *Service) {
	t.Helper()
	if err := svc.LoadState(); err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	svc.Start(context.Background())
	t.Cleanup(svc.Stop)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func mustAt(t *testing.T, y int, mo time.Month, d, h, mi int) time.Time {
	t.Helper()
	return time.Date(y, mo, d, h, mi, 0, 0, time.UTC)
}
