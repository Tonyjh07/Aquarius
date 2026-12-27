package task

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// schedule.go 触发调度：维护每个定时触发器的计划位置（持久化）、启动补跑与定时检查；
// 信号触发器经总线旁路观察者进入同一套闸门。

func (s *Service) stateForLocked(id string) *TaskState {
	st := s.state.Tasks[id]
	if st == nil {
		st = &TaskState{}
		s.state.Tasks[id] = st
	}
	return st
}

// rolloverLocked 按任务时区翻转小时/日计数桶。
func (s *Service) rolloverLocked(t *Task, st *TaskState, now time.Time) {
	loc := t.Loc
	if loc == nil {
		loc = time.Local
	}
	day := now.In(loc).Format("2006-01-02")
	hour := now.In(loc).Format("2006010215")
	if st.DayKey != day {
		st.DayKey = day
		st.DayCount = 0
		st.DaySpentUSD = 0
		s.stateDirty = true
	}
	if st.HourKey != hour {
		st.HourKey = hour
		st.HourCount = 0
		s.stateDirty = true
	}
}

func triggerSig(tr Trigger) string {
	return fmt.Sprintf("%s|%s|%s|%d|%d", tr.Kind, tr.Raw, tr.Topic, tr.Once.UnixNano(), int64(tr.Jitter))
}

func (s *Service) initTriggerLocked(tr Trigger, now time.Time) *TriggerState {
	ts := &TriggerState{Sig: triggerSig(tr)}
	switch tr.Kind {
	case TriggerOnce:
		if !tr.Once.After(now) {
			ts.OnceExpired = true
			return ts
		}
		ts.BaseDue = tr.Once
		ts.DueAt = tr.Once.Add(s.jitter(tr.Jitter))
	case TriggerSchedule, TriggerCron:
		if tr.Rule != nil {
			if base := tr.Rule.Next(now); !base.IsZero() {
				ts.BaseDue = base
				ts.DueAt = base.Add(s.jitter(tr.Jitter))
			}
		}
	}
	return ts
}

func (s *Service) ensureTriggerLocked(t *Task, st *TaskState, idx int, tr Trigger, now time.Time) *TriggerState {
	if st.Triggers == nil {
		st.Triggers = map[string]*TriggerState{}
	}
	key := fmt.Sprintf("%d", idx)
	ts := st.Triggers[key]
	if ts != nil && ts.Sig == triggerSig(tr) {
		return ts
	}
	ts = s.initTriggerLocked(tr, now)
	st.Triggers[key] = ts
	s.stateDirty = true
	return ts
}

// catchUpLocked 启动后的首次检查：处理进程不在期间错过的定时点。
// missed=skip 直接跳到下一个未来点；missed=once 只补最近一次（仍受窗口/配额/预算等闸门）。
func (s *Service) catchUpLocked(now time.Time) {
	for _, id := range s.order {
		rt := s.rt[id]
		if rt == nil {
			continue
		}
		t := rt.task
		st := s.stateForLocked(id)
		s.rolloverLocked(t, st, now)
		for idx, tr := range t.Triggers {
			if tr.Kind == TriggerSignal {
				continue
			}
			ts := s.ensureTriggerLocked(t, st, idx, tr, now)
			switch tr.Kind {
			case TriggerOnce:
				if ts.OnceDone || ts.OnceExpired || ts.DueAt.IsZero() || ts.DueAt.After(now) {
					continue
				}
				if t.Missed == MissedOnce {
					ts.DueAt = now
				} else {
					ts.OnceExpired = true
				}
				s.stateDirty = true
			case TriggerSchedule, TriggerCron:
				if ts.DueAt.IsZero() || ts.DueAt.After(now) {
					continue
				}
				if t.Missed == MissedOnce {
					ts.DueAt = now
				} else if tr.Rule != nil {
					next := tr.Rule.Next(now)
					ts.BaseDue, ts.DueAt = next, time.Time{}
					if !next.IsZero() {
						ts.DueAt = next.Add(s.jitter(tr.Jitter))
					}
				} else {
					ts.BaseDue, ts.DueAt = time.Time{}, time.Time{}
				}
				s.stateDirty = true
			}
		}
	}
}

// tickDueLocked 检查所有定时触发器是否到点；每次到点只触发一次并推进到下一个未来点。
func (s *Service) tickDueLocked(now time.Time) {
	for _, id := range s.order {
		rt := s.rt[id]
		if rt == nil {
			continue
		}
		t := rt.task
		st := s.stateForLocked(id)
		s.rolloverLocked(t, st, now)
		for idx, tr := range t.Triggers {
			if tr.Kind == TriggerSignal {
				continue
			}
			ts := s.ensureTriggerLocked(t, st, idx, tr, now)
			if tr.Kind == TriggerOnce {
				if ts.OnceDone || ts.OnceExpired || ts.DueAt.IsZero() || now.Before(ts.DueAt) {
					continue
				}
				ts.OnceDone = true
				ts.BaseDue, ts.DueAt = time.Time{}, time.Time{}
				s.stateDirty = true
				s.evaluateLocked(rt, trigContext{kind: TriggerOnce, label: tr.Label(), index: idx}, now)
				continue
			}
			if ts.DueAt.IsZero() || now.Before(ts.DueAt) || tr.Rule == nil {
				continue
			}
			next := tr.Rule.Next(now)
			ts.BaseDue, ts.DueAt = next, time.Time{}
			if !next.IsZero() {
				ts.DueAt = next.Add(s.jitter(tr.Jitter))
			}
			s.stateDirty = true
			s.evaluateLocked(rt, trigContext{kind: tr.Kind, label: tr.Label(), index: idx}, now)
		}
	}
}

// ObserveSignal 实现 port.SignalObserver：按任务 signals 触发的 topic 与来源前缀匹配。
// 在总线发布 goroutine 中同步调用，只做内存/状态判断与投递启动，不阻塞等待模型。
func (s *Service) ObserveSignal(_ context.Context, sig port.Signal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return
	}
	now := s.now()
	summary := signalSummary(sig)
	for _, id := range s.order {
		rt := s.rt[id]
		if rt == nil {
			continue
		}
		for idx, tr := range rt.task.Triggers {
			if tr.Kind != TriggerSignal || tr.Topic != sig.Topic {
				continue
			}
			if tr.SourcePrefix != "" && !strings.HasPrefix(sig.Source, tr.SourcePrefix) {
				continue
			}
			depth := sig.Hop + 1
			tc := trigContext{kind: TriggerSignal, label: tr.Label(), index: idx, depth: depth, signal: summary}
			if depth > MaxChainDepth {
				s.recordSkipLocked(rt, tc, now, ReasonDepth)
				continue
			}
			s.evaluateLocked(rt, tc, now)
		}
	}
	if s.stateDirty {
		s.saveStateLocked()
	}
}

// signalSummary 事件正文摘要（${signal} 与记录用；去掉首尾空白并截断）。
func signalSummary(sig port.Signal) string {
	var b strings.Builder
	for _, p := range sig.Parts {
		if p.Kind == "text" || p.Text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(p.Text)
		}
	}
	s := strings.TrimSpace(b.String())
	if s == "" {
		s = sig.Topic
	}
	return truncate(s, SignalSummaryLimit)
}

// truncate 按字符（rune）截断并附省略号。
func truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return string(r[:1])
	}
	return string(r[:max-1]) + "…"
}
