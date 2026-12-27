package ctl

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type fakeBackend struct {
	status    Status
	sessions  SessionsResult
	pending   PendingResult
	events    EventsResult
	calls     []string
	confirmID string
	persist   bool
	denyID    string
	sendText  string
	stopped   bool
	reloaded  string
	lastSince uint64
	lastWait  time.Duration
	taskArgs  Args
}

func (f *fakeBackend) Status(context.Context) (Status, error) { return f.status, nil }
func (f *fakeBackend) Sessions(context.Context) (SessionsResult, error) {
	return f.sessions, nil
}
func (f *fakeBackend) Session(context.Context, string) (SessionResult, error) {
	return SessionResult{SessionInfo: SessionInfo{ID: "sess1", Title: "demo"}}, nil
}
func (f *fakeBackend) Pending(context.Context) (PendingResult, error) { return f.pending, nil }
func (f *fakeBackend) Confirm(_ context.Context, id string, persist bool) error {
	f.calls = append(f.calls, "confirm")
	f.confirmID, f.persist = id, persist
	return nil
}
func (f *fakeBackend) Deny(_ context.Context, id, reason string) error {
	f.calls = append(f.calls, "deny")
	f.denyID = id
	return nil
}
func (f *fakeBackend) Send(_ context.Context, text string) (SendResult, error) {
	f.calls = append(f.calls, "send")
	f.sendText = text
	return SendResult{Delivered: true, Queued: 1, Session: "sess1"}, nil
}
func (f *fakeBackend) Cancel(_ context.Context, session string) (CancelResult, error) {
	f.calls = append(f.calls, "cancel")
	return CancelResult{Session: session, Cancelled: true}, nil
}
func (f *fakeBackend) Reload(context.Context) (ReloadResult, error) {
	f.calls = append(f.calls, "reload")
	return ReloadResult{Message: f.reloaded}, nil
}
func (f *fakeBackend) Stop(context.Context) (StopResult, error) {
	f.calls = append(f.calls, "stop")
	f.stopped = true
	return StopResult{Stopping: true}, nil
}
func (f *fakeBackend) Events(ctx context.Context, since uint64, wait time.Duration) (EventsResult, error) {
	f.calls = append(f.calls, "events")
	f.lastSince, f.lastWait = since, wait
	if f.events.Cursor > 0 && since >= f.events.Cursor {
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		return EventsResult{Cursor: since}, nil
	}
	return f.events, nil
}
func (f *fakeBackend) Quota(context.Context) (QuotaResult, error) {
	return QuotaResult{ContextTokens: 10, ContextMax: 100, Exact: true}, nil
}
func (f *fakeBackend) Env(context.Context) (EnvResult, error) {
	return EnvResult{Version: "test", GOOS: "test", GOARCH: "test"}, nil
}
func (f *fakeBackend) Goal(_ context.Context, text string) (SendResult, error) {
	f.calls = append(f.calls, "goal")
	return SendResult{Delivered: true, Queued: 1}, nil
}
func (f *fakeBackend) Agent(_ context.Context, text string) (SendResult, error) {
	f.calls = append(f.calls, "agent")
	return SendResult{Delivered: true, Queued: 1}, nil
}

func (f *fakeBackend) Task(_ context.Context, args Args) (string, error) {
	f.calls = append(f.calls, "task:"+args.Sub)
	f.taskArgs = args
	return "task " + args.Sub + " " + args.ID, nil
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "aqctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func TestSocketPathLongNameAndSanitize(t *testing.T) {
	dir := shortTempDir(t)
	p, err := SocketPathIn(dir, "a/b c")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(p, "aquarius-a_b_c.sock") {
		t.Fatalf("sanitized path = %q", p)
	}
	long := strings.Repeat("x", 120)
	p2, err := SocketPathIn(dir, long)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2) > maxSocketPath {
		t.Fatalf("long path len = %d", len(p2))
	}
	if !strings.Contains(p2, "aquarius-") || !strings.HasSuffix(p2, ".sock") {
		t.Fatalf("short path = %q", p2)
	}
	if got := SanitizeInstance(""); got != DefaultInstance {
		t.Fatalf("empty instance = %q", got)
	}
}

func TestServerClientRoundTripAndStaleSocket(t *testing.T) {
	dir := shortTempDir(t)
	fb := &fakeBackend{
		status:  Status{Version: "v0", Role: "full", Sessions: 2, Pending: 1, Cursor: 7},
		pending: PendingResult{Pending: []Pending{{ID: "c1", Tool: "shell", Prompt: "run?"}}},
	}
	srv, err := ListenIn(dir, "demo", fb)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, err := ListenIn(dir, "demo", fb); err == nil {
		t.Fatal("second listen on live socket should fail")
	} else if !strings.Contains(err.Error(), srv.Path()) {
		t.Fatalf("live error should include socket path: %v", err)
	}

	cl, err := NewClientIn(dir, "demo")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var st Status
	if err := cl.Do(ctx, "status", Args{}, &st); err != nil {
		t.Fatal(err)
	}
	if st.Sessions != 2 || st.Cursor != 7 {
		t.Fatalf("status = %+v", st)
	}
	var pend PendingResult
	if err := cl.Do(ctx, "pending", Args{}, &pend); err != nil {
		t.Fatal(err)
	}
	if len(pend.Pending) != 1 || pend.Pending[0].ID != "c1" {
		t.Fatalf("pending = %+v", pend)
	}
	if err := cl.Do(ctx, "confirm", Args{ID: "c1", Persist: true}, nil); err != nil {
		t.Fatal(err)
	}
	if fb.confirmID != "c1" || !fb.persist {
		t.Fatalf("confirm args id=%q persist=%v", fb.confirmID, fb.persist)
	}
	if err := cl.Do(ctx, "send", Args{Text: "hello world"}, nil); err != nil {
		t.Fatal(err)
	}
	if fb.sendText != "hello world" {
		t.Fatalf("send text = %q", fb.sendText)
	}
	if err := cl.Do(ctx, "events", Args{Since: 3, WaitMS: 1500}, &EventsResult{}); err != nil {
		t.Fatal(err)
	}
	if fb.lastSince != 3 || fb.lastWait != 1500*time.Millisecond {
		t.Fatalf("events args since=%d wait=%v", fb.lastSince, fb.lastWait)
	}
	if err := cl.Do(ctx, "bogus", Args{}, nil); err == nil {
		t.Fatal("unknown command should fail")
	}

	// 关服务后留下一个假 socket 文件：下一次 Listen 先拨后删，能重新绑定。
	deadPath := srv.Path()
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deadPath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv2, err := ListenIn(dir, "demo", fb)
	if err != nil {
		t.Fatalf("stale socket was not cleaned: %v", err)
	}
	defer srv2.Close()

	// 客户端连到不存在的实例：报错里带可用 socket 清单。
	cl2, err := NewClientIn(dir, "missing")
	if err != nil {
		t.Fatal(err)
	}
	err = cl2.Do(ctx, "status", Args{}, nil)
	if err == nil || !strings.Contains(err.Error(), "demo.sock") {
		t.Fatalf("missing instance error = %v", err)
	}
}

func TestServerOneRequestPerConn(t *testing.T) {
	dir := shortTempDir(t)
	fb := &fakeBackend{status: Status{Role: "full"}}
	srv, err := ListenIn(dir, "one", fb)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cl, _ := NewClientIn(dir, "one")
	// 并发调用互不阻塞。
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() {
			done <- cl.Do(context.Background(), "status", Args{}, nil)
		}()
	}
	for i := 0; i < 4; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestEventLogRecordDeltaSkipAndGap(t *testing.T) {
	log := NewEventLog(2)
	log.Record(port.DeltaEvent{})
	if log.Cursor() != 0 {
		t.Fatalf("delta should not be recorded, cursor=%d", log.Cursor())
	}
	log.Append("notice", "s1", "", "", "", "one")
	log.Append("committed", "s1", "assistant", "", "", "two")
	log.Append("notice", "s1", "", "", "", "three")
	log.Append("notice", "s1", "", "", "", "four")
	res := log.Since(context.Background(), 1, 0)
	if res.Gap != 1 || len(res.Events) != 2 || res.Events[0].Text != "three" {
		t.Fatalf("ring result = %+v", res)
	}
	if res.Cursor != 4 {
		t.Fatalf("cursor = %d", res.Cursor)
	}
	// 游标之后无事件时，长轮询等到新事件再返回。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(30 * time.Millisecond)
		log.Append("notice", "s1", "", "", "", "five")
	}()
	got := log.Since(ctx, 4, time.Second)
	if len(got.Events) != 1 || got.Events[0].Seq != 5 {
		t.Fatalf("wait result = %+v", got)
	}
}

func TestServerResponseJSONErrors(t *testing.T) {
	dir := shortTempDir(t)
	srv, err := ListenIn(dir, "bad", &fakeBackend{})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cl, _ := NewClientIn(dir, "bad")
	err = cl.Do(context.Background(), "send", Args{}, nil)
	if err == nil {
		t.Fatal("empty send should fail")
	}
	err = cl.Do(context.Background(), "confirm", Args{}, nil)
	if err == nil {
		t.Fatal("empty confirm id should fail")
	}
}

func TestSocketDirOverride(t *testing.T) {
	dir := shortTempDir(t)
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	got, err := SocketDir()
	if err != nil {
		t.Fatal(err)
	}
	if got == "" {
		t.Fatal("SocketDir returned empty")
	}
	// 路径长度受限时仍可构造；目录不存在时 ListSockets 返回空表。
	if list := ListSockets(filepath.Join(dir, "no-such-dir")); len(list) != 0 {
		t.Fatalf("ListSockets on missing dir = %v", list)
	}
}
