package task

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// evaluate.go 闸门与启动：窗口 → enabled/paused/until → 配额 → 预算 → 重叠 → 启动（并发
// 槽由 executeRun 获取）→ gate → 动作。手动试跑跳过 enabled/paused/window/until/配额/
// 重叠/错过闸，仍过日预算与 gate；单次预算由执行器在请求边界执行。

// gateReasonAutoLocked 自动触发的闸门（不含重叠与 gate；那两项在 evaluateLocked/executeRun）。
func (s *Service) gateReasonAutoLocked(rt *runtimeTask, st *TaskState, now time.Time) string {
	t := rt.task
	loc := t.Loc
	if loc == nil {
		loc = time.Local
	}
	if t.Window != nil && !t.Window.Contains(now.In(loc)) {
		return ReasonOutOfWindow
	}
	if !t.Enabled {
		return ReasonDisabled
	}
	if st.Paused {
		return ReasonPaused
	}
	if !t.Until.IsZero() && now.After(t.Until) {
		return ReasonExpired
	}
	if t.MaxPerHour > 0 && st.HourCount >= t.MaxPerHour {
		return ReasonQuotaHour
	}
	if t.MaxPerDay > 0 && st.DayCount >= t.MaxPerDay {
		return ReasonQuotaDay
	}
	return s.budgetReasonLocked(t, st)
}

// budgetReasonLocked 任务日预算与全局日预算两道闸（手自动都过）。
func (s *Service) budgetReasonLocked(t *Task, st *TaskState) string {
	if t.BudgetPerDayUSD > 0 && st.DaySpentUSD >= t.BudgetPerDayUSD {
		return ReasonBudgetTask
	}
	if s.opts.GlobalBudgetUSD > 0 && s.opts.GlobalSpent != nil {
		spent, err := s.opts.GlobalSpent()
		if err == nil && spent >= s.opts.GlobalBudgetUSD {
			return ReasonBudgetGlobal
		}
		if err != nil {
			s.logf(port.LogWarn, "log.task.budget_read_failed", "log.act.continue", "err", err)
		}
	}
	return ""
}

// evaluateLocked 自动触发的一次求值：逆向闸门不过则记 skipped 与原因码；通过则启动或排队。
func (s *Service) evaluateLocked(rt *runtimeTask, tc trigContext, now time.Time) {
	t := rt.task
	st := s.stateForLocked(t.ID)
	s.rolloverLocked(t, st, now)
	if reason := s.gateReasonAutoLocked(rt, st, now); reason != "" {
		s.recordSkipLocked(rt, tc, now, reason)
		return
	}
	busy := s.running[t.ID] != nil || len(s.pending[t.ID]) > 0
	if busy {
		if !tc.queued && t.Overlap == OverlapQueue && len(s.pending[t.ID]) == 0 {
			s.pending[t.ID] = append(s.pending[t.ID], pendingRun{tc: tc})
			return
		}
		s.recordSkipLocked(rt, tc, now, ReasonBusy)
		return
	}
	s.startRunLocked(rt, tc, now, true)
}

// recordSkipLocked 写一条 skipped 运行记录并更新上次结果（不起模型轮、不花钱）。
func (s *Service) recordSkipLocked(rt *runtimeTask, tc trigContext, now time.Time, reason string) {
	t := rt.task
	st := s.stateForLocked(t.ID)
	s.rolloverLocked(t, st, now)
	st.LastStatus = StatusSkipped
	st.LastReason = reason
	st.LastError = ""
	st.LastAt = now
	st.LastTrigger = tc.label
	rec := RunRecord{
		RunID:       s.nextRunID(now),
		Trigger:     tc.label,
		TriggerKind: tc.kind,
		Depth:       tc.depth,
		Action:      t.Action,
		Status:      StatusSkipped,
		Reason:      reason,
		StartedAt:   now,
		EndedAt:     now,
	}
	if err := appendRun(s.opts.Dir, t.ID, rec, now, t.Loc); err != nil {
		s.logf(port.LogWarn, "log.task.record_failed", "log.act.dropped", "id", t.ID, "err", err)
	}
	s.stateDirty = true
}

// startRunLocked 占住任务运行槽并启动执行（并发槽在 goroutine 里等）；调用方持锁。
func (s *Service) startRunLocked(rt *runtimeTask, tc trigContext, now time.Time, reserve bool) *activeRun {
	t := rt.task
	if reserve {
		st := s.stateForLocked(t.ID)
		s.rolloverLocked(t, st, now)
		st.HourCount++
		st.DayCount++
	}
	ctx, cancel := context.WithCancel(s.ctx)
	_, dataErr := ensureDataDir(s.opts.Dir, t.ID)
	ar := &activeRun{
		id: s.nextRunID(now), task: t, script: rt.scriptPath, gate: rt.gatePath, tc: tc,
		startedAt: now, ctx: ctx, cancel: cancel, reserved: reserve, dataErr: dataErr,
	}
	s.running[t.ID] = ar
	s.stateDirty = true
	s.saveStateLocked()
	s.wg.Add(1)
	go s.executeRun(ar)
	return ar
}

// Run 手动 /task run：跳过 enabled/paused/window/until/配额/重叠/错过闸；--dry-run 只打印
// 展开后的输入与生效配置，不执行、不写记录。
func (s *Service) Run(ctx context.Context, id string, opts RunOptions) (RunReply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started || s.stopped {
		return RunReply{}, errors.New(i18n.T("task.err.not_started"))
	}
	rt := s.rt[id]
	if rt == nil {
		if inv := s.invalid[id]; inv != nil {
			return RunReply{}, errors.New(inv.err)
		}
		return RunReply{}, errors.New(i18n.Tf("task.err.unknown", "id", id))
	}
	now := s.now()
	if opts.DryRun {
		runID := s.nextRunID(now)
		info, err := s.dryRunLocked(rt, runID, now)
		if err != nil {
			return RunReply{}, err
		}
		return RunReply{DryRun: &info, RunID: runID}, nil
	}
	t := rt.task
	st := s.stateForLocked(id)
	s.rolloverLocked(t, st, now)
	tc := trigContext{kind: TriggerManual, label: TriggerManual, manual: true, sessionOverride: strings.TrimSpace(opts.Session)}
	if reason := s.budgetReasonLocked(t, st); reason != "" {
		return RunReply{}, errors.New(i18n.Tf("task.err.budget_blocked", "reason", ReasonText(reason)))
	}
	if s.running[id] != nil || len(s.pending[id]) > 0 {
		if len(s.pending[id]) >= 4 {
			return RunReply{}, errors.New(i18n.T("task.err.busy"))
		}
		s.pending[id] = append(s.pending[id], pendingRun{tc: tc})
		return RunReply{Accepted: true, Queued: true}, nil
	}
	ar := s.startRunLocked(rt, tc, now, false)
	return RunReply{Accepted: true, RunID: ar.id}, nil
}

// dryRunLocked 组装 --dry-run 的展开结果。
func (s *Service) dryRunLocked(rt *runtimeTask, runID string, now time.Time) (DryRunInfo, error) {
	t := rt.task
	info := DryRunInfo{
		TaskID: t.ID, RunID: runID, Trigger: TriggerManual, Action: t.Action,
		SessionMode: t.SessionMode, Model: t.Model, Timeout: t.Timeout,
		BudgetPerRunUSD: t.BudgetPerRunUSD, GatePath: rt.gatePath, ScriptPath: rt.scriptPath,
	}
	eff, down := s.opts.EffectivePerm(t.Perm)
	info.Perm, info.EffectivePerm, info.PermDowngraded = t.Perm, eff, down
	vars := s.varsLocked(t, now, runID, TriggerManual, "")
	title, err := Expand(t.SessionTitle, vars)
	if err != nil {
		return DryRunInfo{}, err
	}
	info.Title = title
	if t.Action == ActionPrompt {
		expanded, e := Expand(strings.TrimSpace(t.Body), vars)
		if e != nil {
			return DryRunInfo{}, e
		}
		info.Prompt = expanded
	} else if t.Action == ActionNotify {
		expanded, e := Expand(strings.TrimSpace(t.Body), vars)
		if e != nil {
			return DryRunInfo{}, e
		}
		info.NotifyText = expanded
	}
	return info, nil
}

// varsLocked 组装 ${...} 插值变量（时间按任务时区）。
func (s *Service) varsLocked(t *Task, now time.Time, runID, trigger, signal string) Vars {
	loc := t.Loc
	if loc == nil {
		loc = time.Local
	}
	local := now.In(loc)
	return Vars{
		Date: local.Format("2006-01-02"), Time: local.Format("15:04"),
		Profile: s.opts.Profile, Task: t.ID, Trigger: trigger, Run: runID, Signal: signal,
		TaskDir: dataDirFor(s.opts.Dir, t.ID),
	}
}

// EffectivePerm 把任务权限档钳到部署上限（admin 状态展示也用）。
func (s *Service) EffectivePerm(l perm.Level) (perm.Level, bool) {
	return s.opts.EffectivePerm(l)
}
