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
	snap := uiapi.TaskAdminSnapshot{Dir: a.Dir(), Models: a.w.taskModelChoices()}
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

// taskModelChoices 已声明的模型候选（provider/model；无 provider 名用裸 model）。
func (w *wiring) taskModelChoices() []string {
	if w == nil || w.cfg == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range w.cfg.Model.Providers {
		for _, m := range p.Models {
			ref := m.Name
			if p.Name != "" {
				ref = p.Name + "/" + m.Name
			}
			if ref == "" || seen[ref] {
				continue
			}
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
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

// Edit 读取任务文件供编辑器使用（原文 / 草稿 / extensions / 解析错误）。
func (a *taskAdmin) Edit(id string) uiapi.TaskEditView {
	svc, err := a.svc()
	if err != nil {
		return uiapi.TaskEditView{ID: id, Error: err.Error()}
	}
	return svc.Edit(id)
}

// ParseDraft 把内存文本解析成草稿（源码 → 表单切换；不读盘）。
func (a *taskAdmin) ParseDraft(id, text string) uiapi.TaskEditView {
	svc, err := a.svc()
	if err != nil {
		return uiapi.TaskEditView{ID: id, Error: err.Error()}
	}
	return svc.ParseDraft(id, text)
}

// RenderDraft 把草稿渲染成标准 .aqt 文本（表单 → 源码切换）。
func (a *taskAdmin) RenderDraft(d uiapi.TaskDraft) string {
	return string(task.RenderDraft(d))
}

// SaveDraft 渲染草稿后校验写盘并重新加载。
func (a *taskAdmin) SaveDraft(id string, d uiapi.TaskDraft, create bool) error {
	svc, err := a.svc()
	if err != nil {
		return err
	}
	return svc.SaveDraft(id, d, create)
}

// SaveText 校验源码文本后写盘并重新加载。
func (a *taskAdmin) SaveText(id, text string, create bool) error {
	svc, err := a.svc()
	if err != nil {
		return err
	}
	return svc.SaveText(id, text, create)
}

// Delete 删除任务文件并重新加载（运行记录与 data 目录保留）。
func (a *taskAdmin) Delete(id string) error {
	svc, err := a.svc()
	if err != nil {
		return err
	}
	return svc.Delete(id)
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
