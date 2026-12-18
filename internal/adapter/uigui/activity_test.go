package uigui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// TestActivityTrackerStatesAndPriority 按三态优先级与完成计数演进：
// 待确认 > 运行中 > 待查看 > 空闲，焦点会话收轮不置待查看，切换焦点清待查看。
func TestActivityTrackerStatesAndPriority(t *testing.T) {
	var tr activityTracker

	// 初始基线：已有运行中显示运行中，不补待查看。
	ss := tr.apply(ActivitySnapshot{
		Focus: "A",
		Sessions: []SessionActivity{
			{ID: "A", Done: 5},
			{ID: "B", Busy: true, Done: 0},
		},
	})
	if got := ss.stateOf("A"); got != activityIdle {
		t.Fatalf("初始 A = %v, want idle", got)
	}
	if got := ss.stateOf("B"); got != activityRunning {
		t.Fatalf("初始 B = %v, want running", got)
	}
	if ss.ball != activityRunning || ss.ballSession != "B" {
		t.Fatalf("ball = %v/%s, want running/B", ss.ball, ss.ballSession)
	}

	// 同一会话命中待确认与运行中只显示待确认；非焦点会话跑完置待查看。
	ss = tr.apply(ActivitySnapshot{
		Focus: "A",
		Sessions: []SessionActivity{
			{ID: "A", Busy: true, Done: 5},
			{ID: "B", Busy: false, Done: 1},
			{ID: "C", Busy: true, Pending: 1, Done: 0},
		},
	})
	if got := ss.stateOf("A"); got != activityRunning {
		t.Fatalf("A = %v, want running", got)
	}
	if got := ss.stateOf("B"); got != activityUnread {
		t.Fatalf("B = %v, want unread", got)
	}
	if got := ss.stateOf("C"); got != activityPending {
		t.Fatalf("C = %v, want pending", got)
	}
	if ss.pending != 1 || ss.ball != activityPending || ss.ballSession != "C" {
		t.Fatalf("pending=%d ball=%v/%s, want 1/pending/C", ss.pending, ss.ball, ss.ballSession)
	}

	// 切到 B：B 的待查看即清；A 在失去焦点时跑完则置待查看。
	ss = tr.apply(ActivitySnapshot{
		Focus: "B",
		Sessions: []SessionActivity{
			{ID: "A", Busy: false, Done: 6},
			{ID: "B", Busy: false, Done: 1},
			{ID: "C", Busy: true, Pending: 1, Done: 0},
		},
	})
	if got := ss.stateOf("B"); got != activityIdle {
		t.Fatalf("切到 B 后 B = %v, want idle", got)
	}
	if got := ss.stateOf("A"); got != activityUnread {
		t.Fatalf("A = %v, want unread", got)
	}

	// 确认解决但本轮仍在跑 → 运行中；随后收轮 → 待查看，待确认计数归零。
	ss = tr.apply(ActivitySnapshot{
		Focus: "B",
		Sessions: []SessionActivity{
			{ID: "A", Done: 6},
			{ID: "B", Done: 1},
			{ID: "C", Busy: true, Done: 0},
		},
	})
	if got := ss.stateOf("C"); got != activityRunning {
		t.Fatalf("C 确认解决后 = %v, want running", got)
	}
	if ss.pending != 0 {
		t.Fatalf("pending = %d, want 0", ss.pending)
	}
	ss = tr.apply(ActivitySnapshot{
		Focus: "B",
		Sessions: []SessionActivity{
			{ID: "A", Done: 6},
			{ID: "B", Done: 1},
			{ID: "C", Done: 1},
		},
	})
	if got := ss.stateOf("C"); got != activityUnread {
		t.Fatalf("C 收轮后 = %v, want unread", got)
	}
	if ss.ball != activityUnread || ss.ballSession != "C" {
		t.Fatalf("同优先级取最近变化：ball = %v/%s, want unread/C", ss.ball, ss.ballSession)
	}

	// 打开 C：待查看清掉，实例级光环回到更早的 A。
	ss = tr.view("C")
	if got := ss.stateOf("C"); got != activityIdle {
		t.Fatalf("查看 C 后 C = %v, want idle", got)
	}
	if ss.ball != activityUnread || ss.ballSession != "A" {
		t.Fatalf("查看 C 后 ball = %v/%s, want unread/A", ss.ball, ss.ballSession)
	}

	// 删除 A（不再出现在快照里）：状态立即消失。
	ss = tr.apply(ActivitySnapshot{
		Focus: "B",
		Sessions: []SessionActivity{
			{ID: "B", Done: 1},
			{ID: "C", Done: 1},
		},
	})
	if got := ss.stateOf("A"); got != activityIdle {
		t.Fatalf("删除后 A = %v, want idle", got)
	}
	if ss.ball != activityIdle || ss.ballSession != "" {
		t.Fatalf("无活跃会话时 ball = %v/%s, want idle/空", ss.ball, ss.ballSession)
	}
}

// TestActivityFocusCompletionNotUnread 焦点会话自己跑完不置待查看。
func TestActivityFocusCompletionNotUnread(t *testing.T) {
	var tr activityTracker
	tr.apply(ActivitySnapshot{
		Focus:    "A",
		Sessions: []SessionActivity{{ID: "A", Busy: true}},
	})
	ss := tr.apply(ActivitySnapshot{
		Focus:    "A",
		Sessions: []SessionActivity{{ID: "A", Done: 1}},
	})
	if got := ss.stateOf("A"); got != activityIdle {
		t.Fatalf("焦点会话跑完 = %v, want idle", got)
	}
	if ss.ball != activityIdle {
		t.Fatalf("ball = %v, want idle", ss.ball)
	}
}

// TestActivitySameComparison 轮询去重比较忽略 Sessions 顺序。
func TestActivitySameComparison(t *testing.T) {
	a := ActivitySnapshot{
		Focus: "A",
		Sessions: []SessionActivity{
			{ID: "A", Busy: true},
			{ID: "B", Done: 2, Pending: 1},
		},
	}
	b := ActivitySnapshot{
		Focus: "A",
		Sessions: []SessionActivity{
			{ID: "B", Done: 2, Pending: 1},
			{ID: "A", Busy: true},
		},
	}
	if !sameActivity(a, b) {
		t.Fatal("相同投影（仅顺序不同）应判等")
	}
	b.Sessions[0].Pending = 0
	b.Sessions[1].Busy = false
	if sameActivity(a, b) {
		t.Fatal("投影值变化不应判等")
	}
}

// TestUIActivityApplyAndViewed 活动消息落到界面事件循环，markViewed 清待查看。
func TestUIActivityApplyAndViewed(t *testing.T) {
	u := newHeadless(t, Options{})
	u.post(activityMsg{snap: ActivitySnapshot{
		Focus:    "A",
		Sessions: []SessionActivity{{ID: "A"}, {ID: "B", Busy: true}},
	}})
	u.post(activityMsg{snap: ActivitySnapshot{
		Focus:    "A",
		Sessions: []SessionActivity{{ID: "A"}, {ID: "B", Done: 1}},
	}})
	drainSync(t, u)
	if got := u.sessionActivity().stateOf("B"); got != activityUnread {
		t.Fatalf("B = %v, want unread", got)
	}
	if u.m.focusSession != "A" {
		t.Fatalf("focusSession = %q, want A", u.m.focusSession)
	}
	u.markViewed("B")
	drainSync(t, u)
	if got := u.sessionActivity().stateOf("B"); got != activityIdle {
		t.Fatalf("查看后 B = %v, want idle", got)
	}
}

// TestActivityTrackerViewUnknown 打开未知会话不误改其他会话状态。
func TestActivityTrackerViewUnknown(t *testing.T) {
	var tr activityTracker
	tr.apply(ActivitySnapshot{Focus: "A", Sessions: []SessionActivity{{ID: "A", Busy: true}}})
	ss := tr.view(conversation.ID("X"))
	if ss.stateOf("A") != activityRunning {
		t.Fatalf("view 未知会话不应改变 A：%v", ss.stateOf("A"))
	}
}

// TestActivityWatcherPostsChanges Options.Activity 的轮询投影变化会落到界面状态机。
func TestActivityWatcherPostsChanges(t *testing.T) {
	var cur atomic.Pointer[ActivitySnapshot]
	first := &ActivitySnapshot{
		Focus:    "A",
		Sessions: []SessionActivity{{ID: "A"}, {ID: "B", Busy: true}},
	}
	cur.Store(first)
	u := newHeadless(t, Options{Activity: func() ActivitySnapshot {
		if p := cur.Load(); p != nil {
			return *p
		}
		return ActivitySnapshot{}
	}})
	deadline := time.Now().Add(3 * time.Second)
	for u.sessionActivity().stateOf("B") != activityRunning && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := u.sessionActivity().stateOf("B"); got != activityRunning {
		t.Fatalf("首次投影后 B = %v, want running", got)
	}
	next := &ActivitySnapshot{
		Focus:    "A",
		Sessions: []SessionActivity{{ID: "A"}, {ID: "B", Done: 1}},
	}
	cur.Store(next)
	for u.sessionActivity().stateOf("B") != activityUnread && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := u.sessionActivity().stateOf("B"); got != activityUnread {
		t.Fatalf("完成后 B = %v, want unread", got)
	}
}
