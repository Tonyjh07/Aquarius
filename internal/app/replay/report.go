package replay

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// 报告的行宽（字符）：路径与摘要都要截，它们能很长，而终端宽 80–120 都有。
const (
	summaryWidth = 46
	pathWidth    = 58
)

// ArgSummary 一条调用的参数摘要（报告一行内能看懂"它对谁做了什么"）。
//
// 文件类显示路径（写类加字节数），term_exec 显示命令首行，其余压成一行截断——
// 摘要不是给人读参数的地方，要看原文用 --json。
func ArgSummary(op Op) string {
	var a struct {
		Path    string `json:"path"`
		Query   string `json:"query"`
		Command string `json:"command"`
		Content string `json:"content"`
		Task    string `json:"task"`
		Name    string `json:"name"`
	}
	if len(op.Args) > 0 {
		_ = json.Unmarshal(op.Args, &a)
	}
	var s string
	switch {
	case a.Path != "":
		s = a.Path
		if a.Query != "" {
			s += " " + a.Query
		}
		if op.Name == "file_write" {
			s += " " + HumanBytes(len(a.Content))
		}
	case a.Command != "":
		s = strings.SplitN(a.Command, "\n", 2)[0]
	case a.Query != "":
		s = a.Query
	case a.Task != "":
		s = a.Task
	case a.Name != "":
		s = a.Name
	default:
		s = jsonLine(op.Args)
	}
	return truncate(s, summaryWidth)
}

// jsonLine 把参数压成一行（去掉换行、连续空白折叠）。空对象与空数组都归成 ""——
// 无参工具在计划里显示 `{}` 只是把"没有参数"又说了一遍。
func jsonLine(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	s := strings.Join(strings.Fields(string(raw)), " ")
	if s == "{}" || s == "[]" || s == "null" {
		return ""
	}
	return s
}

// truncate 按 rune 截断并补省略号。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n < 2 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

// HumanBytes 人类可读的字节数（1024 进制，与工具描述同一套写法）。
func HumanBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%dB", n)
	}
	units := []string{"KB", "MB", "GB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f%s", v, u)
		}
	}
	return fmt.Sprintf("%.1fTB", v/1024)
}

// PlanLine 计划里的一行：[#N] 时间 工具 摘要 历史结局。
//
// 时间只到秒：同一次调用的多条分片共享节点时间，"16:35:02" 已经足够在日志与终端之间
// 对上号；带毫秒会让一行多占 4 个字符，却没有任何读者会拿它对账。
func PlanLine(op Op, prevAt time.Time) string {
	state := "ok"
	if op.Hist != nil && !op.Hist.OK {
		state = "failed"
	}
	at := op.At.Format("15:04:05")
	if !prevAt.IsZero() && prevAt.Equal(op.At) {
		// 同一个节点下的连续调用（一轮里并发发起的几十条）留空时间列：
		// 一屏 40 行全印同一个 22:46:24，真正的时间变化反而看不见了。
		at = strings.Repeat(" ", len(at))
	}
	return fmt.Sprintf("#%-4d %s  %-12s %s  %s",
		op.N, at, op.Name, pad(ArgSummary(op), summaryWidth), state)
}

// StepLine 一步步重放的结果。
func StepLine(st Step) string {
	mark := "ok  "
	switch st.Kind {
	case StepFailed:
		mark = "FAIL"
	case StepSkipped:
		mark = "skip"
	case StepWarn:
		mark = "WARN"
	}
	s := fmt.Sprintf("%s #%-4d %-12s %s", mark, st.Op.N, st.Op.Name, pad(ArgSummary(st.Op), summaryWidth))
	if st.Kind == StepOK && st.Bytes > 0 {
		s += "  " + HumanBytes(st.Bytes)
	}
	if st.Took >= time.Millisecond && st.Kind == StepOK {
		s += fmt.Sprintf("  %dms", st.Took.Milliseconds())
	}
	if st.Err != "" {
		s += "  — " + truncate(st.Err, 70)
	}
	return s
}

// LedgerRow 账本里的一行：一个路径的写/改/删次数、终态大小、能否复原。
func LedgerRow(f *ShadowFile) string {
	size := "—"
	if f.Base {
		size = HumanBytes(f.size())
	}
	tail := i18n.Tf("cmd.replay.ledger.restorable", "size", size)
	switch {
	case !f.Base:
		tail = i18n.T("cmd.replay.ledger.no_base")
	case !f.Present:
		tail = i18n.Tf("cmd.replay.ledger.deleted", "size", size)
	}
	return fmt.Sprintf("%s  %s  %s",
		pad(f.Path, pathWidth),
		pad(i18n.Tf("cmd.replay.ledger.counts", "w", f.Writes, "e", f.Edits, "d", f.Deletes), 18),
		tail)
}

// LedgerHead 账本表头。
func LedgerHead() string {
	return fmt.Sprintf("%s  %s  %s",
		pad(i18n.T("cmd.replay.ledger.col_path"), pathWidth),
		i18n.T("cmd.replay.ledger.col_counts"),
		i18n.T("cmd.replay.ledger.col_state"))
}

// SkipSummary 跳过项按原因归组（"当时未执行 8、不在白名单 4"）。
func SkipSummary(skips []Skip) string {
	if len(skips) == 0 {
		return ""
	}
	order := make([]string, 0, 4)
	count := map[string]int{}
	for _, s := range skips {
		if _, ok := count[s.Reason]; !ok {
			order = append(order, s.Reason)
		}
		count[s.Reason]++
	}
	parts := make([]string, 0, len(order))
	for _, r := range order {
		parts = append(parts, i18n.Tf("cmd.replay.skip_part", "reason", SkipReason(r), "n", count[r]))
	}
	return strings.Join(parts, i18n.T("cmd.replay.skip_sep"))
}

// SkipReason 把内部原因翻成人话（原因串是代码里的固定值，不是用户输入）。
func SkipReason(r string) string {
	key := map[string]string{
		"not in the tool filter":  "cmd.replay.reason.filter",
		"outside the time window": "cmd.replay.reason.window",
		"no recorded result":      "cmd.replay.reason.no_result",
	}[r]
	if key == "" {
		return r
	}
	return i18n.T(key)
}

// pad 右侧补空格到固定宽度（按 rune 计，中文按一个字宽算——终端里它占两个，宁可宽一格
// 也不要因为字节数把列挤歪）。
func pad(s string, n int) string {
	r := []rune(s)
	if len(r) >= n {
		return string(r[:n])
	}
	return s + strings.Repeat(" ", n-len(r))
}

// OutOfLedger 账外动作：动过东西但不是三种文件工具（term_exec 里的 rm、脚本、插件）。
//
// 这些只看历史无法复原内容，只能点名让用户自己去看这一步的输出。
func OutOfLedger(ops []Op) []Op {
	var out []Op
	for _, op := range ops {
		if isFileTool(op.Name) {
			continue
		}
		if !mayTouchFiles(op.Name) {
			continue
		}
		out = append(out, op)
	}
	return out
}

// mayTouchFiles 可能间接动文件的工具：命令执行、任务、插件调用。
func mayTouchFiles(name string) bool {
	switch {
	case name == "term_exec", name == "run_code",
		strings.HasPrefix(name, "job_"), strings.HasPrefix(name, "delegate"):
		return true
	}
	return false
}
