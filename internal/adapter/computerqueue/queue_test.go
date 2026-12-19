package computerqueue

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fake 记录同时在跑的调用数与最大并发。
type fake struct {
	running atomic.Int32
	peak    atomic.Int32
	calls   atomic.Int32
	gates   chan struct{} // 非 nil 时，每次调用等这个闸开
}

func (f *fake) enter() {
	n := f.running.Add(1)
	f.calls.Add(1)
	for {
		peak := f.peak.Load()
		if n <= peak || f.peak.CompareAndSwap(peak, n) {
			break
		}
	}
}

func (f *fake) leave() { f.running.Add(-1) }

func (f *fake) Capabilities() port.ComputerCapabilities {
	return port.ComputerCapabilities{Platform: "test", Desktop: port.DesktopOK, Accessibility: true}
}

func (f *fake) Apps(ctx context.Context) ([]port.ComputerApp, error) {
	f.enter()
	defer f.leave()
	if f.gates != nil {
		<-f.gates
	}
	return nil, nil
}

func (f *fake) Windows(ctx context.Context, app port.ComputerAppID) ([]port.ComputerWindow, error) {
	f.enter()
	defer f.leave()
	return nil, nil
}

func (f *fake) Snapshot(ctx context.Context, req port.ComputerSnapshotRequest) (port.ComputerSnapshot, error) {
	f.enter()
	defer f.leave()
	return port.ComputerSnapshot{ID: "s1"}, nil
}

func (f *fake) Act(ctx context.Context, id port.ComputerSnapshotID, el port.ComputerElementID, action string, arg json.RawMessage) (port.ComputerActResult, error) {
	f.enter()
	defer f.leave()
	return port.ComputerActResult{Note: action}, nil
}

func (f *fake) Screenshot(ctx context.Context, win port.ComputerWindowID) (port.Image, error) {
	f.enter()
	defer f.leave()
	return port.Image{}, nil
}

func (f *fake) Screen(ctx context.Context) (port.Image, error) {
	f.enter()
	defer f.leave()
	return port.Image{}, nil
}

// 两个会话同时要操作：串行执行（并发峰值恒为 1），且都能跑完。
func TestWrapSerializes(t *testing.T) {
	f := &fake{}
	c := Wrap(f, New())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx := context.Background()
			_, _ = c.Apps(ctx)
			_, _ = c.Snapshot(ctx, port.ComputerSnapshotRequest{})
			_, _ = c.Screenshot(ctx, "")
		}(i)
	}
	wg.Wait()
	if got := f.peak.Load(); got != 1 {
		t.Fatalf("peak concurrency = %d, want 1", got)
	}
	if got := f.calls.Load(); got != 24 {
		t.Fatalf("calls = %d, want 24", got)
	}
}

// 排队的人能取消：前一个调用占着槽时，后来者的 ctx 到期应当立刻返回，不等到前者结束。
func TestWrapWaitingCallerCancel(t *testing.T) {
	f := &fake{gates: make(chan struct{})}
	c := Wrap(f, New())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.Apps(context.Background()) // 占住槽，等 gates
	}()
	// 等第一个调用进到实现里（running == 1）。
	for f.running.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{}); err == nil {
		t.Fatal("waiting call should fail with the context error")
	}
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("waiting call took %v, ctx cancel did not return it", waited)
	}
	close(f.gates)
	<-done
}

// 已经在排队的调用，ctx 在拿到槽之后取消：不再进实现，直接返回。
func TestWrapCancelledBeforeEnter(t *testing.T) {
	f := &fake{}
	c := Wrap(f, New())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Snapshot(ctx, port.ComputerSnapshotRequest{}); err == nil {
		t.Fatal("cancelled ctx should not reach the implementation")
	}
	if f.calls.Load() != 0 {
		t.Fatalf("implementation called %d times, want 0", f.calls.Load())
	}
}

// 排队不改变返回值。
func TestWrapPassesResults(t *testing.T) {
	c := Wrap(&fake{}, nil) // nil 队列由 Wrap 自建
	snap, err := c.Snapshot(context.Background(), port.ComputerSnapshotRequest{})
	if err != nil || snap.ID != "s1" {
		t.Fatalf("snapshot = %+v, %v", snap, err)
	}
	res, err := c.Act(context.Background(), "s1", "e1", port.ActInvoke, nil)
	if err != nil || res.Note != port.ActInvoke {
		t.Fatalf("act = %+v, %v", res, err)
	}
}

// nil 实现保持 nil：装配层据此判断「本构建没有这个端口」。
func TestWrapNil(t *testing.T) {
	if Wrap(nil, New()) != nil {
		t.Fatal("wrapping a nil implementation must stay nil")
	}
}
