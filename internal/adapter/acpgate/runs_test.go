package acpgate

// runs_test.go 转交的只读面与变更订阅（P4-6 JOBUI）：任务面板要能列出「正在替谁干活」，
// 并且在开跑与收尾时收到推送——不必定时去问。
//
// 两件事分开断言：Runs 给的是**当前事实**（状态词、摘要、起止时刻），Watch 给的是
// **该重取了**。合成一条就分不清「表没变」与「变了但状态一样」。

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// drainRuns 取走通道里积压的信号（最多 n 个）。
func drainRuns(ch chan struct{}, n int) int {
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

// TestRunsListsLiveDelegation 在跑的转交出现在 Runs 里：状态 running、摘要不带报告正文。
func TestRunsListsLiveDelegation(t *testing.T) {
	m := newManager(t, "slow", func(o *Options) { o.Home = t.TempDir() })
	task, err := m.Start(ctxWithSession("c1"), port.DelegateSpec{Task: "review the diff"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = m.Kill(context.Background(), task.ID) })

	runs, err := m.Runs(context.Background())
	if err != nil {
		t.Fatalf("runs: %v", err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %+v, want 1 条", runs)
	}
	r := runs[0]
	if r.ID != task.ID || r.State != "running" || r.Agent != "fake" {
		t.Fatalf("run = %+v", r)
	}
	if r.Started.IsZero() || !r.Ended.IsZero() {
		t.Fatalf("在跑的一条不该有结束时刻: %+v", r)
	}
	// 摘要是单行：面板一行只有一格宽，多行会把行撑破。
	if strings.ContainsAny(r.Task, "\r\n") {
		t.Fatalf("任务摘要含换行: %q", r.Task)
	}
	if !strings.Contains(r.Task, "review") {
		t.Fatalf("摘要 = %q, want 任务原文", r.Task)
	}
}

// TestRunsSnapshotIsCopy 取回的是快照：改它不影响表里那份（面板拿到的是拷贝）。
func TestRunsSnapshotIsCopy(t *testing.T) {
	m := newManager(t, "slow", func(o *Options) { o.Home = t.TempDir() })
	task, err := m.Start(ctxWithSession("c1"), port.DelegateSpec{Task: "first"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = m.Kill(context.Background(), task.ID) })

	first, err := m.Runs(context.Background())
	if err != nil || len(first) != 1 {
		t.Fatalf("runs = %+v, err = %v", first, err)
	}
	first[0].Task = "mutated"
	first[0].State = "killed"
	again, err := m.Runs(context.Background())
	if err != nil || len(again) != 1 {
		t.Fatalf("runs = %+v, err = %v", again, err)
	}
	if again[0].Task != "first" || again[0].State != "running" {
		t.Fatalf("快照被外部改动污染了: %+v", again[0])
	}
}

// TestRunsOrdersByStart 多条按启动时间升序（面板自己再按「在跑优先」重排，这里只保证
// 端口这一层顺序稳定）。
func TestRunsOrdersByStart(t *testing.T) {
	m := newManager(t, "slow", func(o *Options) { o.Home = t.TempDir() })
	var ids []port.DelegateID
	for i := 0; i < 2; i++ {
		task, err := m.Start(ctxWithSession("c1"), port.DelegateSpec{Task: "task-" + string(rune('a'+i))})
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		ids = append(ids, task.ID)
		t.Cleanup(func() { _ = m.Kill(context.Background(), task.ID) })
	}
	runs, err := m.Runs(context.Background())
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	if runs[0].ID != ids[0] || runs[1].ID != ids[1] {
		t.Fatalf("顺序 = %s,%s, want %s,%s", runs[0].ID, runs[1].ID, ids[0], ids[1])
	}
}

// TestWatchNotifiesStartAndFinish 开跑与收尾各推一次。
func TestWatchNotifiesStartAndFinish(t *testing.T) {
	m := newManager(t, "ok", func(o *Options) { o.Home = t.TempDir() })
	ch := make(chan struct{}, 8)
	cancel := m.Watch(ch)
	defer cancel()

	task, err := m.Start(ctxWithSession("c1"), port.DelegateSpec{Task: "do it"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	waitSignal(t, "开跑推送", func() bool { return drainRuns(ch, 1) == 1 })
	if _, err := m.Wait(context.Background(), task.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	waitSignal(t, "收尾推送", func() bool { return drainRuns(ch, 1) == 1 })

	// 收尾之后 Runs 里的状态必须已经是终态：推送只说「表变了」，状态得自己对得上。
	runs, err := m.Runs(context.Background())
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, err = %v", runs, err)
	}
	if runs[0].State == "running" || runs[0].Ended.IsZero() {
		t.Fatalf("收尾后状态 = %+v, want 终态且带 Ended", runs[0])
	}
}

// TestWatchCancelStopsDelivery 注销之后不再推（面板关掉、程序退出走这条路）。
func TestWatchCancelStopsDelivery(t *testing.T) {
	m := newManager(t, "ok", func(o *Options) { o.Home = t.TempDir() })
	ch := make(chan struct{}, 4)
	m.Watch(ch)()

	task, err := m.Start(ctxWithSession("c1"), port.DelegateSpec{Task: "quiet"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := m.Wait(context.Background(), task.ID); err != nil {
		t.Fatalf("wait: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := drainRuns(ch, 4); n != 0 {
		t.Fatalf("注销后仍收到 %d 次推送", n)
	}
}

// TestWatchConcurrentStartRace 并发起转交 + 并发订阅/注销，只跑 -race 下的正确性：
// 广播与登记共用一把锁，谁先谁后都不该让某一路漏掉正在写的 map。
func TestWatchConcurrentStartRace(t *testing.T) {
	m := newManager(t, "slow", func(o *Options) {
		o.Home = t.TempDir()
		o.MaxTotal = 4
	})
	var wg sync.WaitGroup
	ch := make(chan struct{}, 4)
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			c := m.Watch(ch)
			c()
		}
	}()
	var ids []port.DelegateID
	for i := 0; i < 4; i++ {
		task, err := m.Start(ctxWithSession(conversation.ID("c"+string(rune('a'+i)))), port.DelegateSpec{Task: "race"})
		if err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		ids = append(ids, task.ID)
	}
	close(stop)
	wg.Wait()
	for _, id := range ids {
		_ = m.Kill(context.Background(), id)
	}
}

// waitSignal 等条件成立（最多 10s，避免硬 sleep）。
func waitSignal(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时", what)
}
