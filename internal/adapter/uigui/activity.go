package uigui

// activity.go 会话活动投影与三态状态机（MA3c 步骤 1/2）：
// 装配根按会话提供「是否在跑、完成计数、挂起确认数」，界面在自己的事件循环里
// 派生三态（待确认 > 运行中 > 待查看 > 空闲）。状态只活在内存里，不落盘、不进模型上下文。

import (
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// SessionActivity 单个会话的原始活动投影。
type SessionActivity struct {
	ID      conversation.ID
	Busy    bool   // 本轮是否在跑
	Done    uint64 // 单调递增的完成计数（每轮收尾 +1）
	Pending int    // 当前挂起的确认数（工具/命令确认）
}

// ActivitySnapshot 一次活动快照（装配根线程安全实现，界面轮询调用）。
type ActivitySnapshot struct {
	Focus    conversation.ID
	Sessions []SessionActivity
}

// activityState 会话视图态；优先级随枚举值不算大小顺序，用 priority 显式定序。
type activityState uint8

const (
	activityIdle activityState = iota
	activityUnread
	activityRunning
	activityPending
)

// priority 返回状态优先级：待确认 3 > 运行中 2 > 待查看 1 > 空闲 0。
func (s activityState) priority() int {
	switch s {
	case activityPending:
		return 3
	case activityRunning:
		return 2
	case activityUnread:
		return 1
	default:
		return 0
	}
}

// sessionStatus 单个会话的只读状态投影（跨 goroutine 只经不可变快照读取）。
type sessionStatus struct {
	state      activityState
	changedSeq uint64 // 最近一次状态变化序号（同优先级取最大者代表）
}

// statusSnapshot 不可变的三态快照：事件循环发布，历史窗/悬浮球/测试只读。
type statusSnapshot struct {
	focus       conversation.ID
	sessions    map[conversation.ID]sessionStatus
	pending     int // 待确认会话数（不计确认条数）
	ball        activityState
	ballSession conversation.ID
}

// stateOf 该会话当前视图态；未知会话按空闲处理。
func (s *statusSnapshot) stateOf(id conversation.ID) activityState {
	if s == nil {
		return activityIdle
	}
	return s.sessions[id].state
}

// emptyActivityStatus 尚未收到任何活动投影时的空快照。
var emptyActivityStatus = &statusSnapshot{sessions: map[conversation.ID]sessionStatus{}}

// rawActivity 上一次快照里的原始值（用于判定完成计数变化）。
type rawActivity struct {
	busy    bool
	done    uint64
	pending int
}

// activityTracker 三态状态机（仅事件循环 goroutine 读写）。
type activityTracker struct {
	started bool
	focus   conversation.ID
	raw     map[conversation.ID]rawActivity
	unread  map[conversation.ID]bool
	states  map[conversation.ID]activityState
	changed map[conversation.ID]uint64
	seq     uint64
}

// apply 应用一份原始活动快照，返回新的不可变三态快照。
// 规则：
//   - 初始快照只记录基线：已经在跑/待确认的照常显示，但不给「完成」补待查看；
//   - 非焦点会话的完成计数递增 → 置待查看；焦点会话完成不置；
//   - 焦点切换即清目标会话的待查看；
//   - 同一会话按 待确认 > 运行中 > 待查看 > 空闲 取最高。
func (t *activityTracker) apply(snap ActivitySnapshot) *statusSnapshot {
	nextRaw := make(map[conversation.ID]rawActivity, len(snap.Sessions))
	for _, s := range snap.Sessions {
		if s.ID == "" {
			continue
		}
		pending := s.Pending
		if pending < 0 {
			pending = 0
		}
		nextRaw[s.ID] = rawActivity{busy: s.Busy, done: s.Done, pending: pending}
	}
	if !t.started {
		t.started = true
		t.raw = nextRaw
		t.unread = map[conversation.ID]bool{}
		t.states = map[conversation.ID]activityState{}
		t.changed = map[conversation.ID]uint64{}
	} else {
		t.focus = snap.Focus
		if t.focus != "" {
			delete(t.unread, t.focus)
		}
		for id, cur := range nextRaw {
			prev, had := t.raw[id]
			if had && cur.done > prev.done && id != t.focus {
				t.unread[id] = true
			}
		}
		if t.focus != "" {
			delete(t.unread, t.focus)
		}
		for id := range t.unread {
			if _, ok := nextRaw[id]; !ok {
				delete(t.unread, id)
			}
		}
		t.raw = nextRaw
	}
	t.focus = snap.Focus

	states := make(map[conversation.ID]activityState, len(nextRaw))
	for id, raw := range nextRaw {
		st := activityIdle
		switch {
		case raw.pending > 0:
			st = activityPending
		case raw.busy:
			st = activityRunning
		case t.unread[id]:
			st = activityUnread
		}
		states[id] = st
		if old, ok := t.states[id]; !ok || old != st {
			t.seq++
			t.changed[id] = t.seq
		}
	}
	for id := range t.states {
		if _, ok := nextRaw[id]; !ok {
			delete(t.states, id)
			delete(t.changed, id)
		}
	}
	t.states = states
	return t.publish()
}

// view 清掉某会话的待查看标记（打开或在该会话继续操作）。
func (t *activityTracker) view(id conversation.ID) *statusSnapshot {
	if id != "" && t.unread[id] {
		delete(t.unread, id)
		if t.states[id] == activityUnread {
			t.states[id] = activityIdle
			t.seq++
			t.changed[id] = t.seq
		}
	}
	return t.publish()
}

// publish 从当前状态表生成不可变快照（含实例级最高优先级代表）。
func (t *activityTracker) publish() *statusSnapshot {
	ss := &statusSnapshot{
		focus:    t.focus,
		sessions: make(map[conversation.ID]sessionStatus, len(t.states)),
	}
	best := activityIdle
	var bestID conversation.ID
	var bestSeq uint64
	for id, st := range t.states {
		ss.sessions[id] = sessionStatus{state: st, changedSeq: t.changed[id]}
		if st == activityPending {
			ss.pending++
		}
		if st == activityIdle {
			continue
		}
		prio, bestPrio := st.priority(), best.priority()
		if prio > bestPrio || (prio == bestPrio && t.changed[id] > bestSeq) {
			best, bestID, bestSeq = st, id, t.changed[id]
		}
	}
	ss.ball = best
	ss.ballSession = bestID
	return ss
}

// sameActivity 原始快照是否完全相同（轮询去重用；忽略 Sessions 的顺序）。
func sameActivity(a, b ActivitySnapshot) bool {
	if a.Focus != b.Focus || len(a.Sessions) != len(b.Sessions) {
		return false
	}
	idx := make(map[conversation.ID]SessionActivity, len(a.Sessions))
	for _, s := range a.Sessions {
		idx[s.ID] = s
	}
	for _, s := range b.Sessions {
		prev, ok := idx[s.ID]
		if !ok || prev != s {
			return false
		}
	}
	return true
}

// activityPollInterval 活动投影轮询间隔；状态机只在投影变化时收到通知。
const activityPollInterval = 200 * time.Millisecond

// applyActivity 应用一份原始活动投影（事件循环 goroutine）。
// 同时告知渲染状态机当前焦点会话，用于确认归属的前台/停放判定。
func (u *UI) applyActivity(snap ActivitySnapshot) {
	ss := u.activity.apply(snap)
	u.activityStatus.Store(ss)
	if u.m != nil {
		u.m.setFocusSession(snap.Focus)
	}
	u.invalidate()
	u.invalidateHistory()
}

// viewSession 清掉某会话的待查看标记并发布新快照（事件循环 goroutine）。
func (u *UI) viewSession(id conversation.ID) {
	if id == "" {
		return
	}
	ss := u.activity.view(id)
	u.activityStatus.Store(ss)
	u.invalidate()
	u.invalidateHistory()
}

// markViewed 打开/操作某会话时清待查看（任意 goroutine；经事件循环落状态机）。
func (u *UI) markViewed(id conversation.ID) {
	if id == "" {
		return
	}
	u.post(viewedMsg{id: id})
}

// sessionActivity 当前三态快照（任意 goroutine 只读；不可变）。
func (u *UI) sessionActivity() *statusSnapshot {
	if s := u.activityStatus.Load(); s != nil {
		return s
	}
	return emptyActivityStatus
}
