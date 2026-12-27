package task

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// admin.go 管理面查询与控制：列表/详情/暂停/恢复/停止/日志。
// /task 命令与 ctl task 组共用同一份方法，不各写一套状态判断。

// List 返回全部条目（有效任务带状态快照；无效文件带校验错误），按 id 排序。
func (s *Service) List() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]Entry, 0, len(s.order))
	for _, id := range s.order {
		if rt := s.rt[id]; rt != nil {
			out = append(out, Entry{ID: id, Status: s.statusLocked(rt, now)})
		} else if inv := s.invalid[id]; inv != nil {
			out = append(out, Entry{ID: id, Status: TaskStatus{
				ID: inv.id, Path: inv.path, Valid: false, LoadError: inv.err,
				EffectivePerm: "", Perm: "",
			}})
		}
	}
	return out
}

// Status 取指定任务的状态快照；无效文件返回 Valid=false 的状态（不报未知），未知 id 报错。
func (s *Service) Status(id string) (TaskStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rt := s.rt[id]; rt != nil {
		return s.statusLocked(rt, s.now()), nil
	}
	if inv := s.invalid[id]; inv != nil {
		return TaskStatus{ID: inv.id, Path: inv.path, Valid: false, LoadError: inv.err}, nil
	}
	return TaskStatus{}, errors.New(i18n.Tf("task.err.unknown", "id", id))
}

// statusLocked 组装单个有效任务的状态快照。
func (s *Service) statusLocked(rt *runtimeTask, now time.Time) TaskStatus {
	t := rt.task
	st := s.state.Tasks[t.ID]
	if st == nil {
		st = &TaskState{}
	}
	eff, down := s.opts.EffectivePerm(t.Perm)
	ts := TaskStatus{
		ID: t.ID, Name: t.Name, Description: t.Description, Path: t.Path, Valid: true,
		Enabled: t.Enabled, Paused: st.Paused, PauseReason: st.PauseReason,
		Action: t.Action, SessionMode: t.SessionMode, TZ: t.TZ,
		Perm: t.Perm, EffectivePerm: eff, PermDowngraded: down, Model: t.Model,
		Timeout: t.Timeout, MaxPerHour: t.MaxPerHour, MaxPerDay: t.MaxPerDay,
		BudgetPerRun: t.BudgetPerRunUSD, BudgetPerDay: t.BudgetPerDayUSD,
		MaxFailures: t.MaxFailures, Until: t.Until, NotifyWhen: t.NotifyWhen,
		Gate: t.Gate, Script: t.Script, Body: strings.TrimSpace(t.Body),
		LastStatus: st.LastStatus, LastReason: st.LastReason, LastError: st.LastError,
		LastRunID: st.LastRunID, LastAt: st.LastAt, Failures: st.ConsecutiveFailures,
		Consecutive: st.ConsecutiveFailures, HourCount: st.HourCount, DayCount: st.DayCount,
		DaySpentUSD: st.DaySpentUSD,
	}
	if t.Window != nil {
		ts.WindowText = t.Window.Raw
	}
	if t.QuietHours != nil {
		ts.QuietText = t.QuietHours.Raw
	}
	if t.Until.IsZero() {
		ts.Until = time.Time{}
	}
	ts.Expired = !t.Until.IsZero() && now.After(t.Until)
	ts.Running = s.running[t.ID] != nil
	ts.Queued = len(s.pending[t.ID]) > 0
	for i, tr := range t.Triggers {
		tgs := TriggerStatus{Kind: tr.Kind, Text: tr.Label()}
		switch tr.Kind {
		case TriggerOnce:
			trs := st.Triggers[itoa(i)]
			done := trs != nil && trs.OnceDone
			expired := trs != nil && trs.OnceExpired
			if trs == nil && !tr.Once.After(now) {
				expired = true
			}
			tgs.Done, tgs.Expired = done, expired
			if !done && !expired && tr.Once.After(now) {
				tgs.Next = []time.Time{tr.Once}
			}
			if done {
				ts.Done = true
			}
			if expired {
				ts.Expired = true
			}
		case TriggerSchedule, TriggerCron:
			if tr.Rule != nil {
				next := tr.Rule.Next(now)
				for k := 0; k < 3 && !next.IsZero(); k++ {
					tgs.Next = append(tgs.Next, next)
					if !t.Until.IsZero() && next.After(t.Until) {
						break
					}
					next = tr.Rule.Next(next)
				}
			}
		case TriggerSignal:
		}
		ts.Triggers = append(ts.Triggers, tgs)
	}
	return ts
}

func itoa(i int) string { return strconv.Itoa(i) }

// Pause 运行态暂停（不改 .aqt 文件）；暂停期间到点记 skipped(paused)。
func (s *Service) Pause(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.rt[id]
	if rt == nil {
		if inv := s.invalid[id]; inv != nil {
			return errors.New(inv.err)
		}
		return errors.New(i18n.Tf("task.err.unknown", "id", id))
	}
	st := s.stateForLocked(id)
	st.Paused = true
	st.PauseReason = "manual_paused"
	s.stateDirty = true
	s.saveStateLocked()
	return nil
}

// Resume 恢复运行并清零连续失败计数（自动暂停后恢复用）。
func (s *Service) Resume(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.rt[id]
	if rt == nil {
		if inv := s.invalid[id]; inv != nil {
			return errors.New(inv.err)
		}
		return errors.New(i18n.Tf("task.err.unknown", "id", id))
	}
	st := s.stateForLocked(id)
	st.Paused = false
	st.PauseReason = ""
	st.ConsecutiveFailures = 0
	s.stateDirty = true
	s.saveStateLocked()
	return nil
}

// StopTask 取消在跑的轮并清空待跑（被清掉的待跑记 skipped(cancelled)）；不删除文件。
func (s *Service) StopTask(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.rt[id]
	if rt == nil {
		if inv := s.invalid[id]; inv != nil {
			return errors.New(inv.err)
		}
		return errors.New(i18n.Tf("task.err.unknown", "id", id))
	}
	now := s.now()
	if ar := s.running[id]; ar != nil {
		ar.cancel()
	}
	if list := s.pending[id]; len(list) > 0 {
		delete(s.pending, id)
		for _, p := range list {
			s.recordSkipLocked(rt, p.tc, now, ReasonCancelled)
		}
	}
	s.stateDirty = true
	s.saveStateLocked()
	return nil
}

// Logs 读某任务最近 limit 条运行记录（最新在前）。
func (s *Service) Logs(id string, limit int) ([]RunRecord, error) {
	s.mu.Lock()
	id = strings.TrimSpace(id)
	_, ok := s.rt[id]
	if !ok {
		if _, inv := s.invalid[id]; !inv {
			s.mu.Unlock()
			return nil, errors.New(i18n.Tf("task.err.unknown", "id", id))
		}
	}
	dir := s.opts.Dir
	s.mu.Unlock()
	if limit <= 0 {
		limit = 20
	}
	return readRuns(dir, id, limit)
}
