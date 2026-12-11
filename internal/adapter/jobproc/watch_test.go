package jobproc

// watch_test.go 任务表变更订阅（P4-6 JOBUI）：面板靠它知道「该重新取表了」。
//
// 订阅只投「表变了」这一件事，不投状态本身——所以这里断言的是**次数与时机**：
// 启动一次给一次、进入终态再给一次，取消之后不再给。

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// drainSignal 取走通道里积压的信号（返回取到几个，最多 n 个）。
func drainSignal(ch chan struct{}, n int) int {
	got := 0
	for got < n {
		select {
		case <-ch:
			got++
		default:
			return got
		}
	}
	return got
}

// TestWatchNotifiesOnStartAndExit 启动与收尾各推一次（面板据此刷两遍：新行出现、终态落定）。
func TestWatchNotifiesOnStartAndExit(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	ch := make(chan struct{}, 8)
	cancel := m.Watch(ch)
	defer cancel()

	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "w", "ok"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitFor(t, "启动推送", func() bool { return drainSignal(ch, 1) == 1 })
	awaitReaper(t, m, job.ID)
	waitFor(t, "收尾推送", func() bool { return drainSignal(ch, 1) == 1 })
}

// TestWatchCancelStopsDelivery 注销之后不再投（关面板/退出时调的就是这个）。
func TestWatchCancelStopsDelivery(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	ch := make(chan struct{}, 4)
	cancel := m.Watch(ch)
	cancel()
	job, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "off"))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	awaitReaper(t, m, job.ID)
	// 给广播一点时间落定，再确认通道里始终是空的。
	time.Sleep(100 * time.Millisecond)
	if n := drainSignal(ch, 4); n != 0 {
		t.Fatalf("注销后仍收到 %d 次推送", n)
	}
}

// TestWatchCancelIdempotent 两次 cancel 不 panic（Close 与注销可能都走一遍）。
func TestWatchCancelIdempotent(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	cancel := m.Watch(make(chan struct{}, 1))
	cancel()
	cancel()
}

// TestWatchFullChannelMerges 通道满时不阻塞、不丢订阅：广播是非阻塞投递，满了就合并成
// 一次——面板下一次取表就是全量，重复信号没有信息量。
func TestWatchFullChannelMerges(t *testing.T) {
	m, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	ch := make(chan struct{}, 1)
	cancel := m.Watch(ch)
	defer cancel()

	done := make(chan struct{})
	var ids []port.JobID
	var mu sync.Mutex
	go func() {
		// 连起两个任务：第二个的推送会撞上未读的第一条（容量 1）。
		for i := 0; i < 2; i++ {
			j, err := m.Start(context.Background(), helperSpec(t, t.TempDir(), "echo", "m"))
			if err != nil {
				t.Errorf("start: %v", err)
				continue
			}
			mu.Lock()
			ids = append(ids, j.ID)
			mu.Unlock()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("通道满时 Start 被阻塞（广播不应等订阅者）")
	}
	if n := drainSignal(ch, 4); n != 1 {
		t.Fatalf("满通道应只留一条合并信号，实际 %d 条", n)
	}
	// 两个任务都得收尾，否则 TempDir 清理会撞上仍在写盘的子进程（与既有用例同一规则）。
	mu.Lock()
	started := append([]port.JobID(nil), ids...)
	mu.Unlock()
	for _, id := range started {
		awaitReaper(t, m, id)
	}
}

// TestWatchSatisfiesPort 编译期确认实现仍是端口那一份（装饰器装配按这个取）。
func TestWatchSatisfiesPort(t *testing.T) {
	var _ port.JobWatcher = (*Manager)(nil)
}
