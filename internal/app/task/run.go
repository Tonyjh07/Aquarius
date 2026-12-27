package task

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// run.go 执行：等全局并发槽 → gate → 动作 → 收尾（状态、记录、通知、完成事件）。
// 所有模型/脚本的实际执行经 Executor；本文件只编排、记账与对外发事件。

func (s *Service) executeRun(ar *activeRun) {
	defer s.wg.Done()
	if ar.dataErr != nil {
		s.finishRun(ar, Outcome{Status: StatusFailed, Error: ar.dataErr.Error()})
		return
	}
	select {
	case s.sem <- struct{}{}:
		defer func() { <-s.sem }()
	case <-ar.ctx.Done():
		s.finishRun(ar, ctxOutcome(ar.ctx))
		return
	}
	if ar.gate != "" {
		ok, detail, abort := s.runGate(ar)
		if abort != nil {
			s.finishRun(ar, *abort)
			return
		}
		if !ok {
			s.finishRun(ar, Outcome{Status: StatusSkipped, Reason: ReasonGated, Error: detail})
			return
		}
	}
	out := s.runAction(ar)
	s.finishRun(ar, out)
}

func ctxOutcome(ctx context.Context) Outcome {
	err := ctx.Err()
	if err == nil {
		return Outcome{Status: StatusFailed, Reason: ReasonCancelled, Error: "cancelled"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Outcome{Status: StatusFailed, Reason: ReasonTimeout, Error: err.Error()}
	}
	return Outcome{Status: StatusCancelled, Reason: ReasonCancelled, Error: err.Error()}
}

// runGate 跑 .aqs 预检；取消或超时返回收尾结果（abort 非 nil），不归因到动作。
func (s *Service) runGate(ar *activeRun) (pass bool, detail string, abort *Outcome) {
	if s.opts.Executor == nil {
		return false, i18n.T("task.err.no_executor"), nil
	}
	gctx := ar.ctx
	var cancel context.CancelFunc
	if ar.task.Timeout > 0 {
		gctx, cancel = context.WithTimeout(ar.ctx, ar.task.Timeout)
		defer cancel()
	}
	req := GateRequest{
		TaskID: ar.task.ID, Profile: s.opts.Profile, RunID: ar.id,
		Trigger: ar.tc.label, Signal: ar.tc.signal, GatePath: ar.gate,
		TaskDir: dataDirFor(s.opts.Dir, ar.task.ID),
	}
	gvars := s.varsLocked(ar.task, s.now(), ar.id, ar.tc.label, ar.tc.signal)
	req.Date, req.Time = gvars.Date, gvars.Time
	ok, detail := s.opts.Executor.RunGate(gctx, req)
	if gctx.Err() != nil && !ok {
		out := ctxOutcome(gctx)
		return false, detail, &out
	}
	return ok, detail, nil
}

// runAction 按 action 执行；超时上下文交给执行器，失败时把超时归为 failed(timeout)。
func (s *Service) runAction(ar *activeRun) Outcome {
	t := ar.task
	ctx := ar.ctx
	var cancel context.CancelFunc
	if t.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ar.ctx, t.Timeout)
		defer cancel()
	}
	var out Outcome
	switch t.Action {
	case ActionNotify:
		out = s.runNotify(ar)
	case ActionPrompt:
		out = s.runPrompt(ctx, ar)
	case ActionScript:
		out = s.runScript(ctx, ar)
	default:
		out = Outcome{Status: StatusFailed, Error: i18n.Tf("task.err.action", "value", t.Action)}
	}
	if out.Status == "" {
		out.Status = StatusFailed
	}
	if out.Status == StatusFailed && out.Reason == "" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		out.Status = StatusFailed
		out.Reason = ReasonTimeout
		if out.Error == "" {
			out.Error = ctx.Err().Error()
		}
	}
	return out
}

func (s *Service) runPrompt(ctx context.Context, ar *activeRun) Outcome {
	if s.opts.Executor == nil {
		return Outcome{Status: StatusFailed, Error: i18n.T("task.err.no_executor")}
	}
	t := ar.task
	now := s.now()
	vars := s.varsLocked(t, now, ar.id, ar.tc.label, ar.tc.signal)
	prompt, err := Expand(strings.TrimSpace(t.Body), vars)
	if err != nil {
		return Outcome{Status: StatusFailed, Error: err.Error()}
	}
	title, err := Expand(t.SessionTitle, vars)
	if err != nil {
		return Outcome{Status: StatusFailed, Error: err.Error()}
	}
	eff, down := s.opts.EffectivePerm(t.Perm)
	if down {
		s.logf(port.LogInfo, "log.task.perm_clamped", "log.act.changed", "id", t.ID,
			"want", string(t.Perm), "effective", string(eff))
	}
	req := PromptRequest{
		TaskID: t.ID, TaskName: t.DisplayName(), Profile: s.opts.Profile,
		RunID: ar.id, Trigger: ar.tc.label, Signal: ar.tc.signal, Prompt: prompt,
		SessionMode: t.SessionMode, Title: title, ExistingSession: ar.tc.sessionOverride,
		ReuseSession: s.reuseSessionLocked(t), Perm: eff, Model: t.Model,
		Timeout: t.Timeout, Depth: ar.tc.depth, BudgetPerRunUSD: t.BudgetPerRunUSD,
	}
	return s.opts.Executor.RunPrompt(ctx, req)
}

func (s *Service) runScript(ctx context.Context, ar *activeRun) Outcome {
	if s.opts.Executor == nil {
		return Outcome{Status: StatusFailed, Error: i18n.T("task.err.no_executor")}
	}
	t := ar.task
	now := s.now()
	vars := s.varsLocked(t, now, ar.id, ar.tc.label, ar.tc.signal)
	title, err := Expand(t.SessionTitle, vars)
	if err != nil {
		return Outcome{Status: StatusFailed, Error: err.Error()}
	}
	eff, _ := s.opts.EffectivePerm(t.Perm)
	req := ScriptRequest{
		TaskID: t.ID, TaskName: t.DisplayName(), Profile: s.opts.Profile,
		RunID: ar.id, Trigger: ar.tc.label, Signal: ar.tc.signal, ScriptPath: ar.script,
		SessionMode: t.SessionMode, Title: title, ExistingSession: ar.tc.sessionOverride,
		ReuseSession: s.reuseSessionLocked(t), Perm: eff, Model: t.Model,
		Timeout: t.Timeout, Depth: ar.tc.depth, BudgetPerRunUSD: t.BudgetPerRunUSD,
		TaskDir: dataDirFor(s.opts.Dir, t.ID), Date: vars.Date, Time: vars.Time,
	}
	return s.opts.Executor.RunScript(ctx, req)
}

// runNotify 直接发通知（action=notify）：不建会话、不花模型钱；quiet_hours 照常生效。
func (s *Service) runNotify(ar *activeRun) Outcome {
	t := ar.task
	now := s.now()
	vars := s.varsLocked(t, now, ar.id, ar.tc.label, ar.tc.signal)
	text, err := Expand(strings.TrimSpace(t.Body), vars)
	if err != nil {
		return Outcome{Status: StatusFailed, Error: err.Error()}
	}
	if inQuietHours(t, now) {
		return Outcome{Status: StatusOK, Summary: text, Notify: NotifyStateSuppressed}
	}
	title := i18n.Tf("task.notify.title", "task", t.DisplayName())
	state := s.sendNotify(title, text, "")
	return Outcome{Status: StatusOK, Summary: text, Notify: state}
}

func (s *Service) reuseSessionLocked(t *Task) string {
	if !t.IsReuse() {
		return ""
	}
	if st := s.state.Tasks[t.ID]; st != nil {
		return st.ReuseSession
	}
	return ""
}

// inQuietHours 当前是否在任务的免打扰窗口内（按任务时区）。
func inQuietHours(t *Task, now time.Time) bool {
	if t.QuietHours == nil {
		return false
	}
	loc := t.Loc
	if loc == nil {
		loc = time.Local
	}
	return t.QuietHours.Contains(now.In(loc))
}

// sendNotify 发送一条进程内系统通知，返回 sent / suppressed / unavailable。
func (s *Service) sendNotify(title, body, session string) string {
	if s.opts.Notifier == nil || !s.opts.Notifier.CanNotify() {
		s.logf(port.LogInfo, "log.task.notify_unavailable", "log.act.skip", "title", title)
		return NotifyStateUnavailable
	}
	title = oneLine(title)
	body = oneLine(body)
	if body == "" {
		body = title
	}
	if err := s.opts.Notifier.Notify(title, body, conversation.ID(session)); err != nil {
		s.logf(port.LogWarn, "log.task.notify_failed", "log.act.dropped", "err", err)
		return NotifyStateUnavailable
	}
	return NotifyStateSent
}

// oneLine 通知正文压成单行（去掉换行/控制空白并合并空白）。
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// shouldNotify 通知口径：失败始终可见（除 never）；findings 只在成功、非静默且结果非空时通知。
func shouldNotify(t *Task, o Outcome) bool {
	if t.NotifyWhen == NotifyNever {
		return false
	}
	if o.Status == StatusFailed || o.Status == StatusCancelled {
		return true
	}
	if o.Status != StatusOK {
		return false
	}
	switch t.NotifyWhen {
	case NotifyAlways:
		return true
	case NotifyFailure:
		return false
	default:
		return !o.Quiet && strings.TrimSpace(o.Summary) != ""
	}
}

// finishRun 收尾：状态、连续失败与自动暂停、通知、运行记录、保存状态；解锁后发完成事件。
func (s *Service) finishRun(ar *activeRun, out Outcome) {
	s.mu.Lock()
	if out.Status == "" {
		out.Status = StatusFailed
	}
	now := s.now()
	t := ar.task
	id := t.ID
	st := s.stateForLocked(id)
	s.rolloverLocked(t, st, now)
	if cur := s.running[id]; cur == ar {
		delete(s.running, id)
	}
	s.applyOutcomeLocked(ar, st, out, now)
	paused := s.maybeAutoPauseLocked(t, st, out, now)
	notify := s.notifyForOutcomeLocked(t, ar, out, now, paused)
	rec := s.recordForOutcomeLocked(ar, out, now, notify)
	if err := appendRun(s.opts.Dir, id, rec, now, t.Loc); err != nil {
		s.logf(port.LogWarn, "log.task.record_failed", "log.act.dropped", "id", id, "err", err)
	}
	s.stateDirty = true
	s.saveStateLocked()
	s.mu.Unlock()
	if out.Status == StatusOK || out.Status == StatusFailed || out.Status == StatusCancelled {
		s.publishDone(ar, out, now)
	}
	s.drainPending(id)
}

// applyOutcomeLocked 把执行结果写进任务状态（上次结果、连续失败、日花费、重用会话）。
func (s *Service) applyOutcomeLocked(ar *activeRun, st *TaskState, out Outcome, now time.Time) {
	t := ar.task
	st.LastTrigger = ar.tc.label
	st.LastAt = now
	if out.Status == StatusSkipped {
		st.LastStatus = StatusSkipped
		st.LastReason = out.Reason
		st.LastError = out.Error
		if out.Reason == ReasonGated && ar.reserved {
			if st.HourCount > 0 {
				st.HourCount--
			}
			if st.DayCount > 0 {
				st.DayCount--
			}
		}
		return
	}
	st.LastStatus = out.Status
	st.LastReason = out.Reason
	st.LastError = truncate(out.Error, SummaryLimit)
	st.LastRunID = ar.id
	if out.CostUSD > 0 {
		st.DaySpentUSD += out.CostUSD
	}
	switch out.Status {
	case StatusOK:
		st.ConsecutiveFailures = 0
	case StatusFailed:
		st.ConsecutiveFailures++
	}
	if t.IsReuse() && ar.tc.sessionOverride == "" && out.Session != "" {
		st.ReuseSession = out.Session
	}
}

// maybeAutoPauseLocked 连续失败达 max_failures 自动暂停；返回本次是否新暂停（只通知一次）。
func (s *Service) maybeAutoPauseLocked(t *Task, st *TaskState, out Outcome, _ time.Time) bool {
	if out.Status != StatusFailed || t.MaxFailures <= 0 || st.Paused {
		return false
	}
	if st.ConsecutiveFailures < t.MaxFailures {
		return false
	}
	st.Paused = true
	st.PauseReason = "max_failures"
	s.logf(port.LogWarn, "log.task.auto_paused", "log.act.stopped", "id", t.ID,
		"failures", st.ConsecutiveFailures)
	return true
}

// notifyForOutcomeLocked 按通知口径发通知并返回记录里的通知结果（sent/suppressed/unavailable/空）。
// 本次运行触发自动暂停时改发暂停通知（同一次通知，不重复推送）。
func (s *Service) notifyForOutcomeLocked(t *Task, ar *activeRun, out Outcome, now time.Time, paused bool) string {
	if out.Status == StatusSkipped {
		return ""
	}
	if t.Action == ActionNotify {
		return out.Notify
	}
	if !shouldNotify(t, out) {
		return ""
	}
	if inQuietHours(t, now) {
		return NotifyStateSuppressed
	}
	title := i18n.Tf("task.notify.title", "task", t.DisplayName())
	body := out.Summary
	if paused {
		title = i18n.Tf("task.notify.paused_title", "task", t.DisplayName())
		body = i18n.Tf("task.notify.auto_paused", "n", t.MaxFailures)
	} else if out.Status != StatusOK {
		body = out.Error
		if body == "" {
			body = ReasonText(out.Reason)
		}
	}
	return s.sendNotify(title, body, out.Session)
}

// recordForOutcomeLocked 组装写入 runs/<id>/<日期>.jsonl 的一行。
func (s *Service) recordForOutcomeLocked(ar *activeRun, out Outcome, now time.Time, notify string) RunRecord {
	t := ar.task
	rec := RunRecord{
		RunID: ar.id, Trigger: ar.tc.label, TriggerKind: ar.tc.kind, Depth: ar.tc.depth,
		Session: out.Session, Action: t.Action, Status: out.Status, Quiet: out.Quiet,
		Reason: out.Reason, Error: truncate(out.Error, SummaryLimit), CostUSD: out.CostUSD,
		Summary: truncate(strings.TrimSpace(out.Summary), SummaryLimit), StartedAt: ar.startedAt,
		EndedAt: now, Notify: notify,
	}
	return rec
}

// taskEventPayload 完成事件的载荷（JSON 文本，供下游 ${signal} 与订阅者）。
type taskEventPayload struct {
	Task    string `json:"task"`
	RunID   string `json:"run_id"`
	Status  string `json:"status"`
	Quiet   bool   `json:"quiet"`
	Session string `json:"session,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// publishDone 发布 task.done / task.failed 事件（跳过与 gate 不发）；静默轮仍发（quiet=true）。
func (s *Service) publishDone(ar *activeRun, out Outcome, now time.Time) {
	if s.opts.Bus == nil {
		return
	}
	topic := port.SignalTaskDone
	if out.Status != StatusOK {
		topic = port.SignalTaskFailed
	}
	payload := taskEventPayload{
		Task: ar.task.ID, RunID: ar.id, Status: out.Status, Quiet: out.Quiet,
		Session: out.Session, Summary: truncate(strings.TrimSpace(out.Summary), SummaryLimit),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	sig := port.Signal{
		Topic: topic, Source: "task:" + ar.task.ID, Trust: port.TrustHost,
		Authority: port.SignalAuthorityStatement,
		Parts:     []conversation.Part{{Kind: conversation.PartText, Text: string(raw)}},
		At:        now, Hop: ar.tc.depth,
	}
	if err := s.opts.Bus.Publish(context.Background(), sig); err != nil {
		s.logf(port.LogWarn, "log.task.event_failed", "log.act.dropped", "id", ar.task.ID, "err", err)
	}
}

// drainPending 当前任务空下来后取一条待跑（自动 queue 或手动排队）重新过闸。
func (s *Service) drainPending(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.running[taskID] != nil {
		return
	}
	list := s.pending[taskID]
	if len(list) == 0 {
		return
	}
	p := list[0]
	if len(list) == 1 {
		delete(s.pending, taskID)
	} else {
		s.pending[taskID] = list[1:]
	}
	rt := s.rt[taskID]
	if rt == nil {
		return
	}
	now := s.now()
	t := rt.task
	st := s.stateForLocked(taskID)
	s.rolloverLocked(t, st, now)
	if p.tc.manual {
		if reason := s.budgetReasonLocked(t, st); reason != "" {
			s.recordSkipLocked(rt, p.tc, now, reason)
		} else {
			s.startRunLocked(rt, p.tc, now, false)
		}
	} else {
		p.tc.queued = true
		s.evaluateLocked(rt, p.tc, now)
	}
	if s.stateDirty {
		s.saveStateLocked()
	}
}
