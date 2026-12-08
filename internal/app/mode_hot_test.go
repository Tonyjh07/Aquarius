package app

// mode_hot_test.go MODE-4：旋钮 chip 的热路径——立即换档、随后落盘。
// 与 mode_test.go 里 /mode 的同步路径分开：两条路径的并发约束不同。

import (
	"context"
	"errors"
	"testing"
)

// TestModeHotFlushesToSession 界面 chip 的热路径（MODE-4）：点下去立即换档，落盘交给
// 会话 goroutine。为什么分两步：UI 线程不在会话 goroutine 里，整树 Save 与 Append /
// 压缩并发会抢同一棵树。
func TestModeHotFlushesToSession(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()
	if _, err := s.SetModeHot("c"); err != nil {
		t.Fatalf("hot switch: %v", err)
	}
	if got := s.ModeTier(); got != modeProactive {
		t.Fatalf("热切后档位 = %q, want C", got)
	}
	before, err := store.Load(ctx, s.cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode != "" {
		t.Fatalf("热路径当场写了盘：Mode = %q", before.Mode)
	}
	savesBefore := store.saves // 建会话时已经落盘过一次
	if err := s.flushPendingMode(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	after, err := store.Load(ctx, s.cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode != "c" {
		t.Fatalf("落盘档位 = %q, want c", after.Mode)
	}
	if s.pendingMode.Load() != nil {
		t.Fatal("落盘后待写值应清空")
	}
	if err := s.flushPendingMode(ctx); err != nil || store.saves != savesBefore+1 {
		t.Fatalf("重复排空：err=%v saves=%d，want 只写一次", err, store.saves)
	}
}

// TestModeHotFlushSurvivesCancelledContext 按了停止再退出，切档照样要落盘。
// 停止取消的是这一轮请求，不是用户刚点下去的那个事实。
func TestModeHotFlushSurvivesCancelledContext(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	if _, err := s.SetModeHot("a"); err != nil {
		t.Fatalf("hot switch: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.FlushMode(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	got, err := store.Load(context.Background(), s.cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "a" {
		t.Fatalf("落盘档位 = %q, want a", got.Mode)
	}
}

// TestModeHotFlushFailureRetries 写盘失败留着待写值，下一次排空点还能再写一次。
func TestModeHotFlushFailureRetries(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	if _, err := s.SetModeHot("c"); err != nil {
		t.Fatalf("hot switch: %v", err)
	}
	store.err = errors.New("disk full")
	if err := s.flushPendingMode(context.Background()); err == nil {
		t.Fatal("写盘失败必须报错")
	}
	if s.pendingMode.Load() == nil {
		t.Fatal("失败后待写值不该丢")
	}
	store.err = nil
	if err := s.flushPendingMode(context.Background()); err != nil {
		t.Fatalf("重试: %v", err)
	}
	got, err := store.Load(context.Background(), s.cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "c" {
		t.Fatalf("重试落盘 = %q, want c", got.Mode)
	}
}

// TestModeTierDiscardsHotPointer 两条切档路径不能互相覆盖：/mode 走同步写盘，若 chip
// 之前攒了待写值，必须作废，否则下一次排空会把刚用命令切好的档又改回去。
func TestModeTierDiscardsHotPointer(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()
	if _, err := s.SetModeHot("c"); err != nil {
		t.Fatalf("hot switch: %v", err)
	}
	if _, err := s.SetModeTier(ctx, "a"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if err := s.flushPendingMode(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	got, err := store.Load(ctx, s.cur.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != "a" {
		t.Fatalf("落盘档位 = %q, want a（热路径的旧值把命令切档盖了）", got.Mode)
	}
}
