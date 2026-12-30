package task

// render.go 任务草稿 ⇄ `.aqt` 文本：DraftFromTask / RenderDraft 与 extensions 原文截取。
//
// 渲染器只写「非缺省」项（缺省与 parse.go 的解析缺省同义），输出固定键序；字符串
// 按需加双引号。表单保存经它规范化重写，文件里的注释与缩进不保留；extensions 段
// 由原文件按行截出后原样附回。源码模式不经渲染器，保存的字面文本即原样。

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// yamlScalar 输出一个 YAML 标量：保守字符集且不像布尔/空值关键字时裸写，其余双引号。
func yamlScalar(s string) string {
	if s == "" {
		return `""`
	}
	plain := true
	for i, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '.' || r == '/' || r == '+'
		if i == 0 && !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			plain = false
			break
		}
		if !ok {
			plain = false
			break
		}
	}
	if plain {
		switch strings.ToLower(s) {
		case "true", "false", "yes", "no", "on", "off", "null", "y", "n":
			plain = false
		}
	}
	if plain {
		return s
	}
	return strconv.Quote(s)
}

// formatDurationShort 时长的紧凑写法（5m / 1h / 30s；非整单位回退 Go 写法）。
func formatDurationShort(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	switch {
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	case d%time.Second == 0:
		return strconv.Itoa(int(d/time.Second)) + "s"
	default:
		return d.String()
	}
}

// RenderDraft 把结构化草稿渲染成标准 `.aqt` 文本（固定键序、只写非缺省项）。
func RenderDraft(d port.TaskDraft) []byte {
	var b strings.Builder
	b.WriteString("---\naqt: 1\n")
	writeDraftBasics(&b, d)
	writeDraftTriggers(&b, d.Triggers)
	writeDraftAction(&b, d)
	writeDraftLimits(&b, d)
	writeDraftNotify(&b, d)
	if exts := strings.TrimRight(strings.ReplaceAll(d.ExtensionsRaw, "\r\n", "\n"), "\n"); strings.TrimSpace(exts) != "" {
		b.WriteString(exts)
		b.WriteByte('\n')
	}
	b.WriteString("---\n")
	if body := strings.Trim(d.Body, "\r\n"); body != "" {
		b.WriteString("\n")
		b.WriteString(strings.ReplaceAll(body, "\r\n", "\n"))
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// writeDraftBasics 展示字段、启用、时区与窗口。
func writeDraftBasics(b *strings.Builder, d port.TaskDraft) {
	if d.Name != "" {
		fmt.Fprintf(b, "name: %s\n", yamlScalar(d.Name))
	}
	if d.Description != "" {
		fmt.Fprintf(b, "description: %s\n", yamlScalar(d.Description))
	}
	if !d.Enabled {
		b.WriteString("enabled: false\n")
	}
	if d.TZ != "" && !strings.EqualFold(d.TZ, "local") {
		fmt.Fprintf(b, "tz: %s\n", yamlScalar(d.TZ))
	}
	if d.Window != "" {
		fmt.Fprintf(b, "window: %s\n", yamlScalar(d.Window))
	}
}

// writeDraftTriggers triggers 段：1–16 项，每项三选一。
func writeDraftTriggers(b *strings.Builder, trs []port.TaskTriggerDraft) {
	if len(trs) == 0 {
		b.WriteString("triggers: []\n")
		return
	}
	b.WriteString("triggers:\n")
	for _, tr := range trs {
		writeDraftTrigger(b, tr)
	}
}

// writeDraftTrigger 单个触发器（列表项）。
func writeDraftTrigger(b *strings.Builder, tr port.TaskTriggerDraft) {
	switch tr.Kind {
	case TriggerCron:
		fmt.Fprintf(b, "  - cron: %s\n", yamlScalar(tr.Cron))
		if tr.Jitter != "" {
			fmt.Fprintf(b, "    jitter: %s\n", yamlScalar(tr.Jitter))
		}
	case TriggerSignal:
		fmt.Fprintf(b, "  - signal: %s\n", yamlScalar(tr.Signal))
		if tr.SourcePrefix != "" {
			fmt.Fprintf(b, "    source_prefix: %s\n", yamlScalar(tr.SourcePrefix))
		}
	default:
		fmt.Fprintf(b, "  - schedule: %s\n", yamlScalar(tr.Schedule))
		if tr.Jitter != "" {
			fmt.Fprintf(b, "    jitter: %s\n", yamlScalar(tr.Jitter))
		}
	}
}

// writeDraftAction 动作、脚本、预检、会话、权限、模型与叠跑/错过口径。
func writeDraftAction(b *strings.Builder, d port.TaskDraft) {
	if d.Action != "" && d.Action != ActionPrompt {
		fmt.Fprintf(b, "action: %s\n", yamlScalar(d.Action))
	}
	if d.Script != "" {
		fmt.Fprintf(b, "script: %s\n", yamlScalar(d.Script))
	}
	if d.Gate != "" {
		fmt.Fprintf(b, "gate: %s\n", yamlScalar(d.Gate))
	}
	writeDraftSession(b, d)
	if d.Perm != "" && d.Perm != string(perm.ReadOnly) {
		fmt.Fprintf(b, "perm: %s\n", yamlScalar(d.Perm))
	}
	if d.Model != "" {
		fmt.Fprintf(b, "model: %s\n", yamlScalar(d.Model))
	}
	if d.Overlap != "" && d.Overlap != OverlapSkip {
		fmt.Fprintf(b, "overlap: %s\n", yamlScalar(d.Overlap))
	}
	if d.Missed != "" && d.Missed != MissedSkip {
		fmt.Fprintf(b, "missed: %s\n", yamlScalar(d.Missed))
	}
}

// writeDraftSession session 段：模式缺省 fresh、标题缺省 ${task} 时整段省略。
func writeDraftSession(b *strings.Builder, d port.TaskDraft) {
	mode := d.SessionMode
	title := d.SessionTitle
	if (mode == "" || mode == SessionFresh) && (title == "" || title == "${task}") {
		return
	}
	b.WriteString("session:\n")
	if mode != "" {
		fmt.Fprintf(b, "  mode: %s\n", yamlScalar(mode))
	}
	if title != "" {
		fmt.Fprintf(b, "  title: %s\n", yamlScalar(title))
	}
}

// writeDraftLimits limits 段（各项非零/非缺省才写）。
func writeDraftLimits(b *strings.Builder, d port.TaskDraft) {
	var lines []string
	if d.Timeout != "" && d.Timeout != "10m" {
		lines = append(lines, "timeout: "+yamlScalar(d.Timeout))
	}
	if d.MaxPerHour > 0 {
		lines = append(lines, "max_per_hour: "+strconv.Itoa(d.MaxPerHour))
	}
	if d.MaxPerDay > 0 {
		lines = append(lines, "max_per_day: "+strconv.Itoa(d.MaxPerDay))
	}
	if d.BudgetPerRunUSD > 0 {
		lines = append(lines, "budget_per_run_usd: "+strconv.FormatFloat(d.BudgetPerRunUSD, 'f', -1, 64))
	}
	if d.BudgetPerDayUSD > 0 {
		lines = append(lines, "budget_per_day_usd: "+strconv.FormatFloat(d.BudgetPerDayUSD, 'f', -1, 64))
	}
	if d.MaxFailures != nil && *d.MaxFailures != DefaultMaxFailures {
		lines = append(lines, "max_failures: "+strconv.Itoa(*d.MaxFailures))
	}
	if d.Until != "" {
		lines = append(lines, "until: "+yamlScalar(d.Until))
	}
	if len(lines) == 0 {
		return
	}
	b.WriteString("limits:\n")
	for _, ln := range lines {
		b.WriteString("  ")
		b.WriteString(ln)
		b.WriteByte('\n')
	}
}

// writeDraftNotify notify 段（填了才写）。
func writeDraftNotify(b *strings.Builder, d port.TaskDraft) {
	when := d.NotifyWhen
	if (when == "" || when == NotifyFindings) && d.QuietHours == "" {
		return
	}
	b.WriteString("notify:\n")
	if when != "" && when != NotifyFindings {
		fmt.Fprintf(b, "  when: %s\n", yamlScalar(when))
	}
	if d.QuietHours != "" {
		fmt.Fprintf(b, "  quiet_hours: %s\n", yamlScalar(d.QuietHours))
	}
}

// DraftFromTask 解析后的任务 → 表单草稿（缺省值按解析结果固化，编辑框因此有值可显）。
func DraftFromTask(t *Task, extsRaw string) port.TaskDraft {
	if t == nil {
		return port.TaskDraft{}
	}
	d := port.TaskDraft{
		Name: t.Name, Description: t.Description, Enabled: t.Enabled, TZ: t.TZ,
		Action: t.Action, Script: t.Script, Gate: t.Gate, Body: strings.Trim(t.Body, "\r\n"),
		SessionMode: t.SessionMode, SessionTitle: t.SessionTitle,
		Perm: string(t.Perm), Model: t.Model, Overlap: t.Overlap, Missed: t.Missed,
		Timeout:    formatDurationShort(t.Timeout),
		MaxPerHour: t.MaxPerHour, MaxPerDay: t.MaxPerDay,
		BudgetPerRunUSD: t.BudgetPerRunUSD, BudgetPerDayUSD: t.BudgetPerDayUSD,
		NotifyWhen: t.NotifyWhen, ExtensionsRaw: extsRaw,
	}
	if t.Window != nil {
		d.Window = t.Window.Raw
	}
	mf := t.MaxFailures
	d.MaxFailures = &mf
	if t.QuietHours != nil {
		d.QuietHours = t.QuietHours.Raw
	}
	if !t.Until.IsZero() {
		if t.Until.Hour() == 23 && t.Until.Minute() == 59 && t.Until.Second() == 59 {
			d.Until = t.Until.Format("2006-01-02")
		} else {
			d.Until = t.Until.Format("2006-01-02 15:04")
		}
	}
	for _, tr := range t.Triggers {
		d.Triggers = append(d.Triggers, draftTriggerOf(tr))
	}
	return d
}

// draftTriggerOf 解析后的触发器 → 草稿条目。
func draftTriggerOf(tr Trigger) port.TaskTriggerDraft {
	out := port.TaskTriggerDraft{}
	if tr.Jitter > 0 {
		out.Jitter = formatDurationShort(tr.Jitter)
	}
	switch tr.Kind {
	case TriggerCron:
		out.Kind = TriggerCron
		out.Cron = strings.TrimPrefix(tr.Raw, "cron ")
	case TriggerSignal:
		out.Kind = TriggerSignal
		out.Signal = tr.Topic
		out.SourcePrefix = tr.SourcePrefix
		out.Jitter = ""
	default:
		out.Kind = TriggerSchedule
		out.Schedule = tr.Raw
	}
	return out
}

// extractExtensionsRaw 从原文里截出顶层 extensions 段（含键行与其缩进子行），原样保留。
func extractExtensionsRaw(text string) string {
	text = strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\ufeff")
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return ""
	}
	closeIdx := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			closeIdx = i
			break
		}
	}
	if closeIdx < 0 {
		return ""
	}
	start := -1
	for i := 1; i < closeIdx; i++ {
		if strings.HasPrefix(lines[i], "extensions:") {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	end := start + 1
	for end < closeIdx {
		ln := lines[end]
		if ln == "" || strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t") {
			end++
			continue
		}
		break
	}
	for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[start:end], "\n") + "\n"
}
