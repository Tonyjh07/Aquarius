package boot

// automationadmin.go 设置窗「自动化」页的管理面实现：
//   - taskAdmin 实现 uiapi.TaskAdmin：任务列表快照 + 操作转发给 task.Service；
//   - signalAdmin 实现 uiapi.SignalAdmin：最近流水与死信只读快照（源为信号总线 Hub）。
//
// 动作文本复用 task.Service.Exec 的同一套子命令与格式化（/task 命令与 ctl task 共用），
// 界面不另写一份文案，也不重复状态判断。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/app/task"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// taskAdmin 设置窗「自动化」页的主动任务管理面。
type taskAdmin struct{ w *wiring }

var _ uiapi.TaskAdmin = (*taskAdmin)(nil)

// svc 取任务服务；未启动（无界面端 / 装配未到该步）按「未启动」报。
func (a *taskAdmin) svc() (*task.Service, error) {
	if a == nil || a.w == nil || a.w.taskSvc == nil {
		return nil, errors.New(i18n.T("task.err.not_started"))
	}
	return a.w.taskSvc, nil
}

func (a *taskAdmin) Dir() string {
	if a == nil || a.w == nil {
		return ""
	}
	return filepath.Join(a.w.profileDir, task.TaskDirName)
}

func (a *taskAdmin) Snapshot() uiapi.TaskAdminSnapshot {
	snap := uiapi.TaskAdminSnapshot{Dir: a.Dir()}
	svc, err := a.svc()
	if err != nil {
		snap.Err = err.Error()
		return snap
	}
	entries := svc.List()
	snap.Entries = make([]uiapi.TaskEntryView, 0, len(entries))
	for _, e := range entries {
		snap.Entries = append(snap.Entries, taskEntryView(e.Status))
	}
	return snap
}

// taskEntryView 把 task.TaskStatus 压成界面 DTO（字段一一对应，不丢有效状态位）。
func taskEntryView(st task.TaskStatus) uiapi.TaskEntryView {
	v := uiapi.TaskEntryView{
		ID: st.ID, Name: st.Name, Description: st.Description, Path: st.Path,
		Valid: st.Valid, LoadError: st.LoadError, Enabled: st.Enabled,
		Paused: st.Paused, PauseReason: st.PauseReason, Running: st.Running,
		Queued: st.Queued, Expired: st.Expired, Done: st.Done,
		Action: st.Action, SessionMode: st.SessionMode,
		Perm: string(st.Perm), EffectivePerm: string(st.EffectivePerm),
		PermDowngraded: st.PermDowngraded, Model: st.Model,
		TimeoutSec: int(st.Timeout / time.Second),
		MaxPerHour: st.MaxPerHour, MaxPerDay: st.MaxPerDay,
		BudgetPerRunUSD: st.BudgetPerRun, BudgetPerDayUSD: st.BudgetPerDay,
		MaxFailures: st.MaxFailures, Until: st.Until, WindowText: st.WindowText, QuietText: st.QuietText,
		NotifyWhen: st.NotifyWhen, Gate: st.Gate, Script: st.Script,
		LastStatus: st.LastStatus, LastReason: st.LastReason, LastError: st.LastError,
		LastRunID: st.LastRunID, LastAt: st.LastAt,
		Failures: st.Failures, HourCount: st.HourCount, DayCount: st.DayCount,
		DaySpentUSD: st.DaySpentUSD,
	}
	if len(st.Triggers) > 0 {
		v.Triggers = make([]uiapi.TaskTriggerView, 0, len(st.Triggers))
		for _, tr := range st.Triggers {
			v.Triggers = append(v.Triggers, uiapi.TaskTriggerView{
				Kind: tr.Kind, Text: tr.Text,
				Next:    append([]time.Time(nil), tr.Next...),
				Expired: tr.Expired, Done: tr.Done,
			})
		}
	}
	return v
}

// Run 手动执行（dryRun = 试跑）：经同一套 /task run 解析输出结果文本。
func (a *taskAdmin) Run(ctx context.Context, id string, dryRun bool) (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	args := []string{"run", strings.TrimSpace(id)}
	if dryRun {
		args = append(args, "--dry-run")
	}
	return svc.Exec(ctx, args)
}

func (a *taskAdmin) Pause(id string) (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	return svc.Exec(context.Background(), []string{"pause", strings.TrimSpace(id)})
}

func (a *taskAdmin) Resume(id string) (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	return svc.Exec(context.Background(), []string{"resume", strings.TrimSpace(id)})
}

func (a *taskAdmin) Stop(id string) (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	return svc.Exec(context.Background(), []string{"stop", strings.TrimSpace(id)})
}

func (a *taskAdmin) Reload() (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	return svc.Exec(context.Background(), []string{"reload"})
}

func (a *taskAdmin) Logs(id string, limit int) (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	if limit <= 0 {
		limit = 20
	}
	return svc.Exec(context.Background(), []string{"logs", strings.TrimSpace(id), "--limit", strconv.Itoa(limit)})
}

// Create 在任务目录生成一份最小 .aqt 模板并重新加载；返回新任务 id（文件名去后缀）。
func (a *taskAdmin) Create() (string, error) {
	svc, err := a.svc()
	if err != nil {
		return "", err
	}
	dir := a.Dir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	id, _, err := createTaskFile(dir)
	if err != nil {
		return "", err
	}
	svc.Reload()
	return id, nil
}

// createTaskFile 选一个不冲突的名字写最小模板（O_EXCL 防并发覆盖）。
func createTaskFile(dir string) (string, string, error) {
	body := taskTemplateText()
	for i := 1; i <= 99; i++ {
		id := "new-task"
		if i > 1 {
			id = fmt.Sprintf("new-task-%d", i)
		}
		path := filepath.Join(dir, id+task.TaskFileSuffix)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		_, werr := f.WriteString(body)
		cerr := f.Close()
		if werr != nil {
			return "", "", werr
		}
		if cerr != nil {
			return "", "", cerr
		}
		return id, path, nil
	}
	return "", "", errors.New(i18n.T("ui.page.auto.create_failed"))
}

// taskTemplateText 最小可用任务模板：默认停用，改完启用再保存/重载才会跑。
func taskTemplateText() string {
	return "---\naqt: 1\nname: " + i18n.T("ui.page.auto.template_name") +
		"\nenabled: false\ntriggers:\n  - schedule: daily 09:00\naction: prompt\n---\n\n" +
		i18n.T("ui.page.auto.template_body") + "\n"
}

// signalAdmin 设置窗「自动化」页的信号流水只读快照（源为信号总线 Hub）。
type signalAdmin struct{ h port.SignalHistory }

var _ uiapi.SignalAdmin = (*signalAdmin)(nil)

// signalAdminUI 装配根按信号总线是否存在给出信号管理面（无 Hub = nil）。
func (w *wiring) signalAdminUI() uiapi.SignalAdmin {
	if w == nil || w.signals == nil {
		return nil
	}
	return &signalAdmin{h: w.signals}
}

// Snapshot 最近 20 条流水与 20 条死信（最新在前）；查询失败在 Err 里说明。
func (a *signalAdmin) Snapshot() uiapi.SignalAdminSnapshot {
	snap := uiapi.SignalAdminSnapshot{}
	if a == nil || a.h == nil {
		snap.Err = i18n.T("ui.common.unwired")
		return snap
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	recs, err := a.h.History(ctx, port.SignalQuery{Days: 7, Limit: 20})
	if err != nil {
		snap.Err = err.Error()
	} else {
		for _, r := range recs {
			snap.Records = append(snap.Records, uiapi.SignalRecordView{
				At: r.At, Topic: r.Topic, Source: r.Source, Session: string(r.Session),
				Hits: r.Hits, Delivered: r.Delivered, Observe: r.Observe,
				Truncated: r.Truncated, Text: r.Text,
			})
		}
	}
	dead, derr := a.h.DeadLetters(ctx, 20)
	if derr != nil && snap.Err == "" {
		snap.Err = derr.Error()
	}
	for _, d := range dead {
		snap.DeadLetters = append(snap.DeadLetters, uiapi.SignalDeadLetterView{
			At: d.At, Topic: d.Topic, Source: d.Source, Session: string(d.Session),
			Error: d.Error, Text: d.Text,
		})
	}
	return snap
}
