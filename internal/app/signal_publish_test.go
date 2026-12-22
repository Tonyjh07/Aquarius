package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeBus 总线替身：记下发布的信号与调用次数；可让前 N 次失败（-1 = 永远失败）。
type fakeBus struct {
	mu    sync.Mutex
	got   []port.Signal
	fail  int
	calls int
}

func (f *fakeBus) Publish(_ context.Context, sig port.Signal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.fail != 0 {
		if f.fail > 0 {
			f.fail--
		}
		return errors.New("bus full")
	}
	f.got = append(f.got, sig)
	return nil
}

func (f *fakeBus) published() []port.Signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.Signal(nil), f.got...)
}

func (f *fakeBus) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func busSleepNow(context.Context, time.Duration) bool { return true }

// TestWatcherDeliverViaBus 观察器接总线后：命中报告以 watch.match 发布，保留来源与
// trigger 覆盖；总线重试由 Hub 负责，外层只调用一次（失败不叠加重试）。
func TestWatcherDeliverViaBus(t *testing.T) {
	bus := &fakeBus{}
	w := &Watcher{bus: bus, sleep: busSleepNow}
	e := &watchEntry{
		id:      "w1",
		spec:    port.WatchSpec{Kind: port.WatchCommand, Target: "true", Interval: time.Second},
		session: "S1",
	}
	noTrigger := false
	w.deliver(context.Background(), e, "watch hit", &noTrigger)
	got := bus.published()
	if len(got) != 1 || bus.callCount() != 1 {
		t.Fatalf("publish 次数 = %d/%d，期望 1", len(got), bus.callCount())
	}
	sig := got[0]
	if sig.Topic != port.SignalWatchMatch || sig.Source != "poller:w1" || sig.Session != "S1" ||
		sig.Trust != port.TrustHost || sig.Trigger == nil || *sig.Trigger {
		t.Fatalf("信号形状 = %+v", sig)
	}
	if len(sig.Parts) != 1 || sig.Parts[0].Text != "watch hit" {
		t.Fatalf("载荷 = %+v", sig.Parts)
	}

	fail := &fakeBus{fail: -1}
	w2 := &Watcher{bus: fail, sleep: busSleepNow}
	w2.deliver(context.Background(), e, "retry hit", nil)
	if fail.callCount() != 1 || len(fail.published()) != 0 {
		t.Fatalf("外层不应重试：calls=%d published=%d", fail.callCount(), len(fail.published()))
	}
}

// TestJobPublishSignalViaBus 任务收尾信号：job.done 走成功态映射，Await=true（等写盘
// 回执），来源保留 job:<id>。
func TestJobPublishSignalViaBus(t *testing.T) {
	if port.JobDone != "done" || jobSignalTopic(port.JobDone) != port.SignalJobDone {
		t.Fatal("job.done 映射错误")
	}
	if jobSignalTopic(port.JobFailed) != port.SignalJobFailed || jobSignalTopic(port.JobKilled) != port.SignalJobFailed {
		t.Fatal("失败/终止应映射 job.failed")
	}
	bus := &fakeBus{}
	p := &JobWatcher{bus: bus, sleep: busSleepNow}
	ok := p.publishSignal(context.Background(), "j1", port.Signal{
		Topic: port.SignalJobDone, Source: "job:j1", Session: "S1", Await: true,
	})
	if !ok {
		t.Fatal("publishSignal 应成功")
	}
	got := bus.published()
	if len(got) != 1 || bus.callCount() != 1 || !got[0].Await || got[0].Source != "job:j1" {
		t.Fatalf("发布的信号 = %+v calls=%d", got, bus.callCount())
	}

	// 持续失败：只调用一次（重试由 Hub 负责），返回 false。
	fail := &fakeBus{fail: -1}
	p2 := &JobWatcher{bus: fail, sleep: busSleepNow}
	if p2.publishSignal(context.Background(), "j2", port.Signal{Topic: port.SignalJobDone}) {
		t.Fatal("持续失败应返回 false")
	}
	if fail.callCount() != 1 {
		t.Fatalf("外层不应重试：calls=%d", fail.callCount())
	}
}

// TestDelegatePublishSignalViaBus 转交收尾信号：delegate.done + 外部信任级。
func TestDelegatePublishSignalViaBus(t *testing.T) {
	bus := &fakeBus{}
	w := &DelegateWatcher{bus: bus, sleep: busSleepNow}
	ok := w.publishSignal(context.Background(), "d1", port.Signal{
		Topic: port.SignalDelegateDone, Source: "delegate:agent", Session: "S1", Trust: port.TrustExternal,
	})
	if !ok {
		t.Fatal("publishSignal 应成功")
	}
	got := bus.published()
	if len(got) != 1 || bus.callCount() != 1 || got[0].Topic != port.SignalDelegateDone || got[0].Trust != port.TrustExternal {
		t.Fatalf("发布的信号 = %+v calls=%d", got, bus.callCount())
	}
}
