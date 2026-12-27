package boot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/app/task"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// taskexec.go 任务动作的装配根执行器：在任务会话里起轮（prompt/脚本 send）、跑 .aqs、
// 执行会话命令与 gate 预检。任务发起的轮一律带 port.WithTaskRun：确认链与提问链按
// 无人值守当场拒绝、不挂起；单次预算经 port.WithRunBudgetUSD 交给请求边界闸门。

type taskExecutor struct{ w *wiring }

var _ task.Executor = taskExecutor{}

func (e taskExecutor) RunPrompt(ctx context.Context, req task.PromptRequest) task.Outcome {
	w := e.w
	r, sid, recreated, err := w.taskSessionRunner(ctx, req.SessionMode, req.Title, req.ExistingSession, req.ReuseSession, req.TaskID)
	if err != nil {
		return task.Outcome{Status: task.StatusFailed, Error: err.Error()}
	}
	out := w.taskRunPromptOnRunner(ctx, r, req.Perm, req.Model, req.Prompt, req.BudgetPerRunUSD)
	out.Session = sid
	out.Recreated = recreated
	return out
}

func (e taskExecutor) RunScript(ctx context.Context, req task.ScriptRequest) task.Outcome {
	w := e.w
	r, sid, recreated, err := w.taskSessionRunner(ctx, req.SessionMode, req.Title, req.ExistingSession, req.ReuseSession, req.TaskID)
	if err != nil {
		return task.Outcome{Status: task.StatusFailed, Error: err.Error()}
	}
	if aerr := w.taskApplySettings(ctx, r, req.Perm, req.Model); aerr != nil {
		return task.Outcome{Status: task.StatusFailed, Error: aerr.Error(), Session: sid, Recreated: recreated}
	}
	raw, err := os.ReadFile(req.ScriptPath)
	if err != nil {
		return task.Outcome{Status: task.StatusFailed, Error: err.Error(), Session: sid, Recreated: recreated}
	}
	lines, err := task.ParseScript(string(raw))
	if err != nil {
		if pe, ok := err.(*task.ParseError); ok {
			pe.File = req.ScriptPath
		}
		return task.Outcome{Status: task.StatusFailed, Error: err.Error(), Session: sid, Recreated: recreated}
	}
	vars := task.ScriptVars(task.Vars{
		Date: req.Date, Time: req.Time, Profile: req.Profile, Task: req.TaskID,
		Trigger: req.Trigger, Run: req.RunID, Signal: req.Signal, TaskDir: req.TaskDir,
	}, filepath.Base(req.ScriptPath))
	runCtx := port.WithTaskRun(ctx)
	sink := &bootScriptSink{w: w, r: r, taskName: req.TaskName, perm: req.Perm, model: req.Model, budget: req.BudgetPerRunUSD}
	res := task.RunScript(runCtx, lines, vars, sink)
	out := task.Outcome{Session: sid, Recreated: recreated, CostUSD: sink.cost, Summary: strings.TrimSpace(res.Output)}
	if res.Err != nil {
		out.Status, out.Reason, out.Error = classifyRunErr(runCtx, res.Err)
		return out
	}
	out.Status = task.StatusOK
	return out
}

func (e taskExecutor) RunGate(ctx context.Context, req task.GateRequest) (bool, string) {
	w := e.w
	raw, err := os.ReadFile(req.GatePath)
	if err != nil {
		return false, err.Error()
	}
	lines, err := task.ParseScript(string(raw))
	if err != nil {
		if pe, ok := err.(*task.ParseError); ok {
			pe.File = req.GatePath
		}
		return false, err.Error()
	}
	vars := task.ScriptVars(task.Vars{
		Date: req.Date, Time: req.Time, Profile: req.Profile, Task: req.TaskID,
		Trigger: req.Trigger, Run: req.RunID, Signal: req.Signal, TaskDir: req.TaskDir,
	}, filepath.Base(req.GatePath))
	res := task.RunScript(port.WithTaskRun(ctx), lines, vars, gateSink{w: w})
	if res.Err != nil {
		if strings.TrimSpace(res.Output) != "" {
			return false, res.Output + "\n" + res.Err.Error()
		}
		return false, res.Err.Error()
	}
	return true, strings.TrimSpace(res.Output)
}

// taskSessionRunner 解析并打开任务会话：手动 --session 优先；reuse 复用任务专用会话
// （已删除则重建并报告 recreated）；其余每次新建。返回执行槽与会话 ID。
func (w *wiring) taskSessionRunner(ctx context.Context, mode, title, existing, reuseID, taskID string) (*sessionRunner, string, bool, error) {
	h := w.sessHost
	if h == nil || w.store == nil {
		return nil, "", false, errors.New(i18n.T("task.err.not_started"))
	}
	base := w.taskBaseCtx
	if base == nil {
		base = context.Background()
	}
	if existing = strings.TrimSpace(existing); existing != "" {
		id, err := app.ResolveConversationID(ctx, w.store, "", existing)
		if err != nil {
			return nil, "", false, err
		}
		r, oerr := h.open(base, id)
		if oerr != nil {
			return nil, "", false, oerr
		}
		return r, string(r.sess.LiveID()), false, nil
	}
	if mode == task.SessionReuse && strings.TrimSpace(reuseID) != "" {
		id := conversation.ID(strings.TrimSpace(reuseID))
		if _, lerr := w.store.Load(base, id); lerr == nil {
			if r, oerr := h.open(base, id); oerr == nil {
				return r, string(r.sess.LiveID()), false, nil
			}
		}
	} else if mode == task.SessionReuse {
		reuseID = ""
	}
	recreated := mode == task.SessionReuse && strings.TrimSpace(reuseID) != ""
	if strings.TrimSpace(title) == "" {
		title = taskID
	}
	c, err := app.NewConversation(app.NewConversationDeps{
		IDs: h.parts.ids, Clock: systemClock{}, Persona: h.parts.persona,
		Settings: w.defaultSettings(), Title: title,
	})
	if err != nil {
		return nil, "", false, err
	}
	if err := w.store.Save(base, c); err != nil {
		return nil, "", false, err
	}
	r, err := h.open(base, c.ID)
	if err != nil {
		return nil, "", false, err
	}
	return r, string(c.ID), recreated, nil
}

// taskApplySettings 在会话执行槽里对齐任务权限档与模型（经会话级设置落盘并审计）。
func (w *wiring) taskApplySettings(ctx context.Context, r *sessionRunner, p perm.Level, model string) error {
	ch := make(chan error, 1)
	permStr, modelStr := p.String(), strings.TrimSpace(model)
	ok := r.postFn(func(context.Context) {
		ch <- r.sess.SetSessionSettings(ctx, app.SessionSettingsPatch{Permission: &permStr, Model: &modelStr})
	})
	if !ok {
		return errors.New(i18n.T("task.err.session_closed"))
	}
	select {
	case err := <-ch:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// taskRunPromptOnRunner 在指定会话执行槽跑一轮提示词，返回状态、回复摘要、静默标记与花费。
func (w *wiring) taskRunPromptOnRunner(ctx context.Context, r *sessionRunner, p perm.Level, model, prompt string, budget float64) task.Outcome {
	runCtx := port.WithTaskRun(ctx)
	if budget > 0 {
		runCtx = port.WithRunBudgetUSD(runCtx, budget)
	}
	ch := make(chan task.Outcome, 1)
	ok := r.postFn(func(context.Context) {
		ch <- w.taskPromptTurn(runCtx, r, p, model, prompt)
	})
	if !ok {
		return task.Outcome{Status: task.StatusCancelled, Reason: task.ReasonCancelled, Error: i18n.T("task.err.session_closed")}
	}
	select {
	case out := <-ch:
		return out
	default:
	}
	select {
	case out := <-ch:
		return out
	case <-runCtx.Done():
		return outcomeForCtx(runCtx)
	}
}

// taskPromptTurn 会话 goroutine 内的单轮：对齐设置 → 提交用户消息 → 跑 Turn → 提取结果。
func (w *wiring) taskPromptTurn(ctx context.Context, r *sessionRunner, p perm.Level, model, prompt string) task.Outcome {
	s := r.sess
	permStr, modelStr := p.String(), strings.TrimSpace(model)
	if err := s.SetSessionSettings(ctx, app.SessionSettingsPatch{Permission: &permStr, Model: &modelStr}); err != nil {
		return task.Outcome{Status: task.StatusFailed, Error: err.Error()}
	}
	before := len(s.Current().Path())
	_, herr := s.Handle(ctx, port.UserInput{Text: prompt})
	path := s.Current().Path()
	var added []conversation.Message
	if before <= len(path) {
		added = path[before:]
	}
	reply, cost, hasDone, budgetStop := taskTurnFacts(added)
	out := task.Outcome{Session: string(s.LiveID()), CostUSD: cost}
	switch {
	case herr != nil && errors.Is(herr, app.ErrRunBudgetBlocked):
		out.Status, out.Reason, out.Error = task.StatusFailed, task.ReasonBudgetRun, i18n.T("task.reason.budget_run")
	case ctx.Err() != nil:
		out = outcomeForCtx(ctx)
		out.Session, out.CostUSD = string(s.LiveID()), cost
	case herr != nil:
		out.Status, out.Reason, out.Error = classifyRunErr(ctx, herr)
	case budgetStop && !hasDone:
		out.Status, out.Reason, out.Error = task.StatusFailed, task.ReasonBudgetRun, i18n.T("task.reason.budget_run")
	default:
		out.Status = task.StatusOK
		out.Summary = strings.TrimSpace(reply)
		out.Quiet = lastNonEmptyLine(reply) == task.QuietMarker
	}
	return out
}

// taskTurnFacts 从本轮新增节点提取最后一条 assistant 正文、花费、是否有 done 回复与预算记录。
func taskTurnFacts(added []conversation.Message) (reply string, cost float64, hasDone, budgetStop bool) {
	for _, m := range added {
		cost += m.Usage.CostUSD
		if m.Role == conversation.RoleInject && m.Source == "task.budget" {
			budgetStop = true
		}
		if m.Role != conversation.RoleAssistant {
			continue
		}
		var b strings.Builder
		for _, p := range m.Content {
			if p.Kind == conversation.PartText {
				b.WriteString(p.Text)
			}
		}
		if strings.TrimSpace(b.String()) != "" {
			reply = b.String()
		}
		if m.Outcome == conversation.OutcomeDone {
			hasDone = true
		}
	}
	return reply, cost, hasDone, budgetStop
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}

func outcomeForCtx(ctx context.Context) task.Outcome {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return task.Outcome{Status: task.StatusFailed, Reason: task.ReasonTimeout, Error: i18n.T("task.reason.timeout")}
	}
	return task.Outcome{Status: task.StatusCancelled, Reason: task.ReasonCancelled, Error: i18n.T("task.reason.cancelled")}
}

func classifyRunErr(ctx context.Context, err error) (status, reason, msg string) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return task.StatusFailed, task.ReasonTimeout, i18n.T("task.reason.timeout")
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return task.StatusCancelled, task.ReasonCancelled, i18n.T("task.reason.cancelled")
	}
	return task.StatusFailed, "", err.Error()
}

// bootScriptSink 脚本动作的宿主回调：send 在任务会话起一轮（共享轮预算），Exec 跑会话命令。
type bootScriptSink struct {
	w        *wiring
	r        *sessionRunner
	taskName string
	perm     perm.Level
	model    string
	budget   float64
	cost     float64
}

func (s *bootScriptSink) Send(ctx context.Context, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.New(i18n.T("task.err.script_empty_send"))
	}
	budget := s.budget
	if budget > 0 {
		remaining := budget - s.cost
		if remaining <= 0 {
			return "", errors.New(i18n.T("task.reason.budget_run"))
		}
		budget = remaining
	}
	out := s.w.taskRunPromptOnRunner(ctx, s.r, s.perm, s.model, text, budget)
	s.cost += out.CostUSD
	if out.Status == task.StatusOK {
		return out.Summary, nil
	}
	if out.Error != "" {
		return "", errors.New(out.Error)
	}
	return "", errors.New(i18n.T("task.status.failed"))
}

func (s *bootScriptSink) Exec(ctx context.Context, name string, args []string) (string, error) {
	return s.w.taskExecCommandOnRunner(ctx, s.r, name, args)
}

func (s *bootScriptSink) Notify(_ context.Context, text string) error {
	return s.w.taskSendNotify(s.taskName, text)
}

// gateSink gate 预检的宿主：只允许不触模型的动作（notify 可用；send/会话命令拒绝）。
type gateSink struct{ w *wiring }

func (g gateSink) Send(context.Context, string) (string, error) {
	return "", errors.New(i18n.T("task.err.gate_no_send"))
}

func (g gateSink) Exec(context.Context, string, []string) (string, error) {
	return "", errors.New(i18n.T("task.err.gate_no_command"))
}

func (g gateSink) Notify(_ context.Context, text string) error {
	return g.w.taskSendNotify("gate", text)
}

// taskExecCommandOnRunner 在会话执行槽里执行一条会话命令（脚本里「既有命令按原名调用」）。
func (w *wiring) taskExecCommandOnRunner(ctx context.Context, r *sessionRunner, name string, args []string) (string, error) {
	runCtx := port.WithTaskRun(ctx)
	ch := make(chan cmdResult, 1)
	ok := r.postFn(func(context.Context) {
		out, err := r.sess.Handle(runCtx, port.UserInput{Command: &port.Command{Name: name, Args: args}})
		ch <- cmdResult{out: out, err: err}
	})
	if !ok {
		return "", errors.New(i18n.T("task.err.session_closed"))
	}
	select {
	case res := <-ch:
		return res.out, res.err
	default:
	}
	select {
	case res := <-ch:
		return res.out, res.err
	case <-runCtx.Done():
		return "", runCtx.Err()
	}
}

type cmdResult struct {
	out string
	err error
}

// taskSendNotify 任务/脚本直发一条进程内系统通知（不可用或失败返回错误供脚本步骤计失败）。
func (w *wiring) taskSendNotify(taskName, text string) error {
	if w.notifier == nil || !w.notifier.CanNotify() {
		return errors.New(i18n.T("task.err.notify_unavailable"))
	}
	title := i18n.Tf("task.notify.title", "task", strings.TrimSpace(taskName))
	body := strings.Join(strings.Fields(text), " ")
	if body == "" {
		body = title
	}
	return w.notifier.Notify(title, body, "")
}
