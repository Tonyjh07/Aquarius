package task

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// cmd.go /task 命令与 ctl task 动词组共用的解析与输出：两者走同一套 Service 方法，
// 只是入口不同（会话命令 / 本地控制台协议）。

const taskCmdDefaultLogs = 20

type taskCmdArgs struct {
	sub     string
	id      string
	dryRun  bool
	session string
	limit   int
}

func parseTaskCmdArgs(args []string) (taskCmdArgs, error) {
	a := taskCmdArgs{limit: taskCmdDefaultLogs}
	if len(args) == 0 {
		return a, errors.New(i18n.T("usage.task"))
	}
	a.sub = strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		arg := strings.TrimSpace(rest[i])
		if arg == "" {
			continue
		}
		if strings.HasPrefix(arg, "--") {
			next, err := a.parseFlag(arg, rest, i)
			if err != nil {
				return a, err
			}
			if next > i {
				i = next
			}
			continue
		}
		if a.id != "" {
			return a, errors.New(i18n.Tf("task.cmd.unknown_arg", "arg", arg))
		}
		a.id = arg
	}
	return a, nil
}

// parseFlag 处理一个 --flag；带值参数返回其值所在下标，其余返回原下标。
func (a *taskCmdArgs) parseFlag(flag string, rest []string, i int) (int, error) {
	switch flag {
	case "--dry-run":
		a.dryRun = true
		return i, nil
	case "--session":
		if i+1 >= len(rest) {
			return i, errors.New(i18n.Tf("task.cmd.missing_value", "flag", flag))
		}
		a.session = strings.TrimSpace(rest[i+1])
		return i + 1, nil
	case "--limit":
		if i+1 >= len(rest) {
			return i, errors.New(i18n.Tf("task.cmd.missing_value", "flag", flag))
		}
		n, err := strconv.Atoi(strings.TrimSpace(rest[i+1]))
		if err != nil || n <= 0 {
			return i, errors.New(i18n.T("task.cmd.limit"))
		}
		a.limit = n
		return i + 1, nil
	default:
		return i, errors.New(i18n.Tf("task.cmd.unknown_flag", "flag", flag))
	}
}

// Exec 执行一条 /task 子命令（args 不含 task 本身），返回可读文本。
func (s *Service) Exec(ctx context.Context, args []string) (string, error) {
	a, err := parseTaskCmdArgs(args)
	if err != nil {
		return "", err
	}
	switch a.sub {
	case "list":
		return s.cmdList(), nil
	case "show":
		if a.id == "" {
			return "", errors.New(i18n.T("task.cmd.id_required"))
		}
		return s.cmdShow(a.id)
	case "check":
		return s.cmdChecks(s.Check(a.id)), nil
	case "run":
		if a.id == "" {
			return "", errors.New(i18n.T("task.cmd.id_required"))
		}
		reply, err := s.Run(ctx, a.id, RunOptions{DryRun: a.dryRun, Session: a.session})
		if err != nil {
			return "", err
		}
		return formatRunReply(a.id, reply), nil
	case "pause":
		if err := s.cmdSimpleID(a.id, s.Pause); err != nil {
			return "", err
		}
		return i18n.Tf("task.cmd.paused", "id", a.id), nil
	case "resume":
		if err := s.cmdSimpleID(a.id, s.Resume); err != nil {
			return "", err
		}
		return i18n.Tf("task.cmd.resumed", "id", a.id), nil
	case "stop":
		if err := s.cmdSimpleID(a.id, s.StopTask); err != nil {
			return "", err
		}
		return i18n.Tf("task.cmd.stopped", "id", a.id), nil
	case "reload":
		return s.cmdChecks(s.Reload()), nil
	case "logs":
		if a.id == "" {
			return "", errors.New(i18n.T("task.cmd.id_required"))
		}
		return s.cmdLogs(a.id, a.limit)
	default:
		return "", errors.New(i18n.Tf("task.cmd.unknown_sub", "sub", a.sub))
	}
}

func (s *Service) cmdSimpleID(id string, fn func(string) error) error {
	if strings.TrimSpace(id) == "" {
		return errors.New(i18n.T("task.cmd.id_required"))
	}
	return fn(id)
}

func (s *Service) cmdList() string {
	entries := s.List()
	if len(entries) == 0 {
		return i18n.T("task.cmd.list.none")
	}
	var b strings.Builder
	b.WriteString(i18n.Tf("task.cmd.list.header", "n", len(entries)))
	for _, e := range entries {
		b.WriteByte('\n')
		if !e.Status.Valid {
			b.WriteString(i18n.Tf("task.cmd.list.invalid", "id", e.ID, "err", e.Status.LoadError))
			continue
		}
		ts := e.Status
		b.WriteString(i18n.Tf("task.cmd.list.row",
			"id", ts.ID, "state", taskStateText(ts),
			"triggers", triggersSummary(ts.Triggers),
			"next", nextTriggerText(ts.Triggers),
			"last", lastRunText(ts),
			"flags", taskFlags(ts)))
	}
	return b.String()
}

func (s *Service) cmdShow(id string) (string, error) {
	ts, err := s.Status(id)
	if err != nil {
		return "", err
	}
	if !ts.Valid {
		return i18n.Tf("task.cmd.show.invalid", "id", ts.ID, "path", ts.Path, "err", ts.LoadError), nil
	}
	var b strings.Builder
	b.WriteString(i18n.Tf("task.cmd.show.header", "id", ts.ID, "name", ts.Name))
	writeShowBasic(&b, ts)
	writeShowConfig(&b, ts)
	writeShowLimits(&b, ts)
	writeShowTriggers(&b, ts)
	return b.String(), nil
}

func writeShowBasic(b *strings.Builder, ts TaskStatus) {
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.path", "path", ts.Path))
	if ts.Description != "" {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.show.description", "desc", ts.Description))
	}
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.state", "state", taskStateText(ts)))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.action", "action", ts.Action))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.session", "mode", ts.SessionMode))
	b.WriteByte('\n')
	permText := string(ts.Perm)
	if ts.PermDowngraded {
		permText = i18n.Tf("task.cmd.perm_clamped_suffix", "perm", string(ts.Perm), "effective", string(ts.EffectivePerm))
	}
	b.WriteString(i18n.Tf("task.cmd.show.perm", "perm", permText))
	b.WriteByte('\n')
	model := ts.Model
	if model == "" {
		model = i18n.T("task.cmd.model.default")
	}
	b.WriteString(i18n.Tf("task.cmd.show.model", "model", model))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.tz", "tz", ts.TZ))
}

func writeShowConfig(b *strings.Builder, ts TaskStatus) {
	if ts.WindowText != "" {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.show.window", "window", ts.WindowText))
	}
	if ts.Gate != "" {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.show.gate", "gate", ts.Gate))
	}
	if ts.Script != "" {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.show.script", "script", ts.Script))
	}
	if ts.Body != "" {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.show.body", "body", collapseLines(ts.Body)))
	}
	if !ts.Until.IsZero() {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.show.until", "until", ts.Until.Format("2006-01-02 15:04")))
	}
}

func writeShowLimits(b *strings.Builder, ts TaskStatus) {
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.limits",
		"timeout", dashDur(ts.Timeout), "hour", dashInt(ts.MaxPerHour), "day", dashInt(ts.MaxPerDay),
		"run", dashUSD(ts.BudgetPerRun), "daybudget", dashUSD(ts.BudgetPerDay),
		"failures", dashInt(ts.MaxFailures)))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.notify",
		"when", ts.NotifyWhen, "quiet", dashText(ts.QuietText)))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.used",
		"hour", ts.HourCount, "day", ts.DayCount, "spent", fmt.Sprintf("$%.4f", ts.DaySpentUSD)))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.show.last",
		"status", lastRunText(ts), "at", formatAt(ts.LastAt)))
}

func writeShowTriggers(b *strings.Builder, ts TaskStatus) {
	b.WriteByte('\n')
	b.WriteString(i18n.T("task.cmd.show.triggers"))
	for _, tg := range ts.Triggers {
		b.WriteByte('\n')
		switch {
		case tg.Done:
			b.WriteString(i18n.Tf("task.cmd.trigger.done", "text", tg.Text))
		case tg.Expired:
			b.WriteString(i18n.Tf("task.cmd.trigger.expired", "text", tg.Text))
		default:
			b.WriteString(i18n.Tf("task.cmd.trigger.line", "text", tg.Text, "next", formatNextList(tg.Next)))
		}
	}
}

func (s *Service) cmdChecks(checks []CheckEntry) string {
	if len(checks) == 0 {
		return i18n.T("task.cmd.check.none")
	}
	var b strings.Builder
	for i, c := range checks {
		if i > 0 {
			b.WriteByte('\n')
		}
		if c.OK {
			b.WriteString(i18n.Tf("task.cmd.check.ok", "id", c.ID))
		} else {
			b.WriteString(i18n.Tf("task.cmd.check.fail", "id", c.ID, "err", c.Message))
		}
	}
	return b.String()
}

func (s *Service) cmdLogs(id string, limit int) (string, error) {
	recs, err := s.Logs(id, limit)
	if err != nil {
		return "", err
	}
	if len(recs) == 0 {
		return i18n.Tf("task.cmd.logs.empty", "id", id), nil
	}
	var b strings.Builder
	b.WriteString(i18n.Tf("task.cmd.logs.header", "id", id, "n", len(recs)))
	for _, r := range recs {
		b.WriteByte('\n')
		b.WriteString(formatRunRecord(r))
	}
	return b.String(), nil
}

func formatRunRecord(r RunRecord) string {
	state := StatusText(r.Status)
	if r.Reason != "" {
		state = i18n.Tf("task.cmd.reason_suffix", "status", state, "reason", ReasonText(r.Reason))
	}
	extra := ""
	if r.Quiet {
		extra += i18n.T("task.cmd.quiet_suffix")
	}
	if r.Notify != "" {
		extra += i18n.Tf("task.cmd.logs.notify_suffix", "state", notifyStateText(r.Notify))
	}
	if r.Error != "" {
		extra += i18n.Tf("task.cmd.logs.err_suffix", "err", r.Error)
	}
	return i18n.Tf("task.cmd.logs.row",
		"at", r.StartedAt.Format("01-02 15:04:05"), "status", state,
		"trigger", dashText(r.Trigger), "run", r.RunID,
		"session", dashText(r.Session), "cost", fmt.Sprintf("$%.4f", r.CostUSD), "extra", extra)
}

func formatRunReply(id string, reply RunReply) string {
	if reply.DryRun != nil {
		return formatDryRun(reply.DryRun)
	}
	if reply.Queued {
		return i18n.Tf("task.cmd.run.queued", "id", id)
	}
	return i18n.Tf("task.cmd.run.accepted", "id", id, "run", reply.RunID)
}

func formatDryRun(d *DryRunInfo) string {
	var b strings.Builder
	b.WriteString(i18n.Tf("task.cmd.run.dry.header", "id", d.TaskID, "run", d.RunID))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.run.dry.action", "action", d.Action))
	b.WriteByte('\n')
	permText := string(d.Perm)
	if d.PermDowngraded {
		permText = i18n.Tf("task.cmd.perm_clamped_suffix", "perm", string(d.Perm), "effective", string(d.EffectivePerm))
	}
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.run.dry.perm", "perm", permText))
	b.WriteByte('\n')
	model := d.Model
	if model == "" {
		model = i18n.T("task.cmd.model.default")
	}
	b.WriteString(i18n.Tf("task.cmd.run.dry.model", "model", model))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("task.cmd.run.dry.session", "mode", d.SessionMode, "title", d.Title))
	if d.Timeout > 0 {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.run.dry.timeout", "timeout", d.Timeout.String()))
	}
	if d.BudgetPerRunUSD > 0 {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.run.dry.budget", "budget", dashUSD(d.BudgetPerRunUSD)))
	}
	if d.GatePath != "" {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.run.dry.gate", "path", d.GatePath))
	}
	switch {
	case d.Prompt != "":
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.run.dry.prompt", "text", d.Prompt))
	case d.ScriptPath != "":
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.run.dry.script", "path", d.ScriptPath))
	case d.NotifyText != "":
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("task.cmd.run.dry.notify", "text", d.NotifyText))
	}
	return b.String()
}

func taskStateText(ts TaskStatus) string {
	switch {
	case !ts.Enabled:
		return i18n.T("task.cmd.state.disabled")
	case ts.Paused:
		return i18n.Tf("task.cmd.state.paused", "reason", pauseReasonText(ts.PauseReason))
	case ts.Done:
		return i18n.T("task.cmd.state.done")
	case ts.Expired:
		return i18n.T("task.cmd.state.expired")
	default:
		return i18n.T("task.cmd.state.enabled")
	}
}

func pauseReasonText(reason string) string {
	switch reason {
	case "manual_paused":
		return i18n.T("task.cmd.paused.manual")
	case "max_failures":
		return i18n.T("task.cmd.paused.failures")
	default:
		return dashText(reason)
	}
}

func lastRunText(ts TaskStatus) string {
	if ts.LastStatus == "" {
		return i18n.T("task.cmd.last.none")
	}
	text := StatusText(ts.LastStatus)
	if ts.LastReason != "" {
		text = i18n.Tf("task.cmd.reason_suffix", "status", text, "reason", ReasonText(ts.LastReason))
	}
	if ts.LastRunID != "" {
		text = i18n.Tf("task.cmd.last.run_suffix", "status", text, "run", ts.LastRunID)
	}
	return text
}

func taskFlags(ts TaskStatus) string {
	var b strings.Builder
	if ts.Running {
		b.WriteString(i18n.T("task.cmd.flag.running"))
	}
	if ts.Queued {
		b.WriteString(i18n.T("task.cmd.flag.queued"))
	}
	return b.String()
}

func triggersSummary(list []TriggerStatus) string {
	if len(list) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(list))
	for _, tg := range list {
		parts = append(parts, tg.Text)
	}
	return strings.Join(parts, ", ")
}

func nextTriggerText(list []TriggerStatus) string {
	var earliest time.Time
	seen := false
	for _, tg := range list {
		if len(tg.Next) == 0 {
			continue
		}
		if !seen || tg.Next[0].Before(earliest) {
			earliest, seen = tg.Next[0], true
		}
	}
	if !seen {
		return "-"
	}
	return formatAt(earliest)
}

func formatNextList(list []time.Time) string {
	if len(list) == 0 {
		return "-"
	}
	parts := make([]string, 0, len(list))
	for _, t := range list {
		parts = append(parts, formatAt(t))
	}
	return strings.Join(parts, ", ")
}

func formatAt(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format("2006-01-02 15:04")
}

func collapseLines(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func dashText(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func dashInt(n int) string {
	if n == 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

func dashDur(d time.Duration) string {
	if d == 0 {
		return "-"
	}
	return d.String()
}

func dashUSD(v float64) string {
	if v == 0 {
		return "-"
	}
	return fmt.Sprintf("$%.4g", v)
}

func notifyStateText(state string) string {
	switch state {
	case NotifyStateSent:
		return i18n.T("task.cmd.notify.sent")
	case NotifyStateSuppressed:
		return i18n.T("task.cmd.notify.suppressed")
	case NotifyStateUnavailable:
		return i18n.T("task.cmd.notify.unavailable")
	default:
		return state
	}
}
