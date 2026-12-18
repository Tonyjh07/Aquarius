package boot

import (
	"context"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/ctl"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestConfirmBrokerConsoleResolvesAndCancelsUI(t *testing.T) {
	log := newTestLog()
	b := newConfirmBroker(log)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	uiCanceled := make(chan struct{})
	uiStarted := make(chan struct{})
	show := func(c context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
		close(uiStarted)
		<-c.Done()
		close(uiCanceled)
		return port.ConfirmAnswer{}, c.Err()
	}
	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		ans, err := b.Confirm(ctx, port.ConfirmRequest{Tool: "shell", Target: "ls", Prompt: "run?", CanPersist: true}, show)
		resCh <- result{ans, err}
	}()
	<-uiStarted
	deadline := time.Now().Add(time.Second)
	for b.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	pending := b.Pending()
	if len(pending) != 1 || pending[0].ID != "c1" || pending[0].Tool != "shell" {
		t.Fatalf("pending = %+v", pending)
	}
	if err := b.Resolve("c1", true, true, ""); err != nil {
		t.Fatal(err)
	}
	r := <-resCh
	if r.err != nil || !r.ans.Allow || !r.ans.Persist {
		t.Fatalf("result = %+v err=%v", r.ans, r.err)
	}
	select {
	case <-uiCanceled:
	case <-time.After(time.Second):
		t.Fatal("UI confirm was not canceled after console answered")
	}
	if b.Count() != 0 {
		t.Fatalf("pending count = %d", b.Count())
	}
	if err := b.Resolve("c1", true, false, ""); err == nil {
		t.Fatal("second resolve should fail")
	}
}

func TestConfirmBrokerUIWinsAndPersistGuard(t *testing.T) {
	b := newConfirmBroker(newTestLog())
	ctx := context.Background()
	show := func(context.Context, port.ConfirmRequest) (port.ConfirmAnswer, error) {
		return port.ConfirmAnswer{Allow: true}, nil
	}
	ans, err := b.Confirm(ctx, port.ConfirmRequest{Tool: "write", Prompt: "write?", CanPersist: false}, show)
	if err != nil || !ans.Allow || b.Count() != 0 {
		t.Fatalf("ans=%+v err=%v count=%d", ans, err, b.Count())
	}

	// 不允许持久化的确认：控制台带 --persist 要报错，且不消耗这条确认。
	showBlock := func(c context.Context, _ port.ConfirmRequest) (port.ConfirmAnswer, error) {
		<-c.Done()
		return port.ConfirmAnswer{}, c.Err()
	}
	go func() {
		_, _ = b.Confirm(ctx, port.ConfirmRequest{Tool: "read", Prompt: "read?", CanPersist: false}, showBlock)
	}()
	deadline := time.Now().Add(time.Second)
	for b.Count() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	p := b.Pending()
	if len(p) != 1 {
		t.Fatalf("pending count = %d", len(p))
	}
	if err := b.Resolve(p[0].ID, true, true, ""); err == nil {
		t.Fatal("persist should be rejected when CanPersist=false")
	}
	if err := b.Resolve(p[0].ID, false, false, "no"); err != nil {
		t.Fatal(err)
	}
}

func newTestLog() *ctl.EventLog {
	return ctl.NewEventLog(0)
}

// TestConfirmBrokerPendingBySession 按会话归属统计挂起确认数（无会话条目不计数）。
func TestConfirmBrokerPendingBySession(t *testing.T) {
	b := newConfirmBroker(newTestLog())
	showBlock := func(c context.Context, _ port.ConfirmRequest) (port.ConfirmAnswer, error) {
		<-c.Done()
		return port.ConfirmAnswer{}, c.Err()
	}
	baseA, cancelA := context.WithCancel(context.Background())
	baseB, cancelB := context.WithCancel(context.Background())
	baseC, cancelC := context.WithCancel(context.Background())
	defer cancelA()
	defer cancelB()
	defer cancelC()
	ctxA := port.WithSessionID(baseA, "A")
	ctxB := port.WithSessionID(baseB, "B")
	ctxC := baseC
	for _, c := range []context.Context{ctxA, ctxA, ctxB, ctxC} {
		c := c
		go func() {
			_, _ = b.Confirm(c, port.ConfirmRequest{Tool: "shell", Prompt: "run?"}, showBlock)
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for b.Count() < 4 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	got := b.PendingBySession()
	if len(got) != 2 || got["A"] != 2 || got["B"] != 1 {
		t.Fatalf("PendingBySession = %v, want A=2 B=1", got)
	}
	for _, p := range b.Pending() {
		_ = b.Resolve(p.ID, false, false, "cleanup")
	}
}
