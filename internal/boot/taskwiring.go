package boot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/app/task"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

// taskwiring.go AUTO 主动任务的装配根适配：配置回调、服务启停与 /task 命令管理面。
// 任务定义与调度在 internal/app/task；这里只提供模型校验、脚本路径解析、权限上限
// 与全局预算台账，以及把任务执行器挂到会话槽上。

// startTaskService 启动主动任务服务（完成 profile 装配的角色都生效：无界面端也跑）。
func (w *wiring) startTaskService(ctx context.Context) func() {
	if w.taskSvc != nil {
		return func() {}
	}
	w.taskBaseCtx = ctx
	svc := task.NewService(w.taskOptions())
	if err := svc.LoadState(); err != nil {
		w.note(logging.LevelWarn, logging.Task, "log.task.state_load_failed", "log.act.continue", "err", err)
	}
	w.taskSvc = svc
	svc.Start(ctx)
	return svc.Stop
}

func (w *wiring) taskOptions() task.Options {
	return task.Options{
		Dir:             filepath.Join(w.profileDir, task.TaskDirName),
		Profile:         w.profileName,
		Executor:        taskExecutor{w: w},
		Hub:             w.signals,
		Notifier:        w.notifier,
		Log:             w.logFrom,
		MaxConcurrent:   w.cfg.tasksMaxConcurrent(),
		GlobalBudgetUSD: w.cfg.Signals.BudgetGlobalPerDayUSD,
		GlobalSpent:     w.taskGlobalSpent,
		EffectivePerm:   w.taskEffectivePerm,
		ModelExists:     w.taskModelExists,
		ResolveScript:   w.taskResolveScript,
	}
}

// taskModelExists 校验任务 model 已在配置的 provider.models 里声明（可带 provider/ 前缀）。
func (w *wiring) taskModelExists(raw string) error {
	raw = strings.TrimSpace(raw)
	if w.cfg == nil || raw == "" {
		return errors.New(i18n.Tf("task.err.model_unknown", "model", raw))
	}
	prov, model := w.cfg.Model.splitModelRef(raw)
	for _, p := range w.cfg.Model.Providers {
		if prov != "" && p.Name != prov {
			continue
		}
		for _, m := range p.Models {
			if m.Name == model {
				return nil
			}
		}
	}
	return errors.New(i18n.Tf("task.err.model_unknown", "model", raw))
}

// taskResolveScript 解析脚本名或绝对路径：脚本名在 <profile>/scripts/ 下找（可省 .aqs）。
func (w *wiring) taskResolveScript(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New(i18n.T("task.err.script_empty"))
	}
	var candidates []string
	if filepath.IsAbs(name) {
		candidates = append(candidates, name)
	} else {
		base := filepath.Join(w.profileDir, "scripts", name)
		candidates = append(candidates, base)
		if !strings.HasSuffix(name, task.ScriptFileSuffix) {
			candidates = append(candidates, base+task.ScriptFileSuffix)
		}
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			if abs, aerr := filepath.Abs(c); aerr == nil {
				return abs, nil
			}
			return c, nil
		}
	}
	return "", errors.New(i18n.Tf("task.err.script_missing", "field", "script", "name", name))
}

// taskEffectivePerm 把任务权限档钳到部署上限，并报告是否降档。
func (w *wiring) taskEffectivePerm(l perm.Level) (perm.Level, bool) {
	eff := perm.Narrower(l, w.permCeilingNow())
	return eff, eff != l
}

// taskGlobalSpent 现有预算台账的今日全局花费（无台账 = 0）。
func (w *wiring) taskGlobalSpent() (float64, error) {
	if w.budget == nil {
		return 0, nil
	}
	st, err := w.budget.Status("")
	if err != nil {
		return 0, err
	}
	return st.GlobalSpent, nil
}

// taskAdminProxy 会话命令面的稳定句柄：服务在会话装配之后才启动，代理按现取转发。
type taskAdminProxy struct{ w *wiring }

func (p taskAdminProxy) svc() (*task.Service, error) {
	if p.w == nil || p.w.taskSvc == nil {
		return nil, errors.New(i18n.T("task.err.not_started"))
	}
	return p.w.taskSvc, nil
}

// Exec 实现 app.TaskAdmin：/task 命令与 ctl task 组共用任务服务的同一套子命令解析。
func (p taskAdminProxy) Exec(ctx context.Context, args []string) (string, error) {
	svc, err := p.svc()
	if err != nil {
		return "", err
	}
	return svc.Exec(ctx, args)
}
