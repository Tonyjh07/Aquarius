package boot

// replayout.go `replay` 的三种输出：计划、账本、重放结果（外加 --json 一次给全）。
//
// 三者共用一个前提：终端里读的，所以列宽固定、路径截断、绝不换行——一段路径换行会让
// 整张表错位，而这张表的用处就是上下行对比。要看完整值用 --json。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/app/replay"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// headLine 会话头：谁、多大、历史跨多久、多少条调用被跳过。
func headLine(sum port.ConversationSummary, ops []replay.Op, skips []replay.Skip) string {
	from, to := opSpan(ops)
	head := i18n.Tf("cmd.replay.head",
		"title", sum.Title, "id", sum.ID,
		"runs", i18n.Tf("cmd.replay.head_span", "from", from, "to", to),
		"ops", len(ops))
	if len(skips) > 0 {
		head += i18n.Tf("cmd.replay.head_skips", "n", len(skips), "reasons", replay.SkipSummary(skips))
	}
	return head
}

// opSpan 历史时间的两端（没有调用时给破折号）。
func opSpan(ops []replay.Op) (string, string) {
	if len(ops) == 0 {
		return "—", "—"
	}
	const layout = "2006-01-02 15:04"
	return ops[0].At.Format(layout), ops[len(ops)-1].At.Format(layout)
}

// printPlan 计划：每条调用一行。
func printPlan(w io.Writer, ops []replay.Op) {
	fmt.Fprintf(w, "\n%s\n", i18n.Tf("cmd.replay.plan_head", "n", len(ops)))
	var prev time.Time
	for _, op := range ops {
		fmt.Fprintln(w, replay.PlanLine(op, prev))
		prev = op.At
	}
}

// printLedger 产物账本：按路径列出写/改/删次数与能否复原，再点出账外动作。
func printLedger(w io.Writer, ops []replay.Op) {
	sh := replay.NewShadow()
	for _, op := range ops {
		sh.Apply(op)
	}
	files := sh.SortedFiles()
	fmt.Fprintf(w, "\n%s\n", i18n.Tf("cmd.replay.ledger_head", "n", len(files)))
	if len(files) == 0 {
		fmt.Fprintln(w, i18n.T("cmd.replay.ledger.none"))
	} else {
		fmt.Fprintln(w, replay.LedgerHead())
		for _, f := range files {
			fmt.Fprintln(w, replay.LedgerRow(f))
		}
	}
	if extra := replay.OutOfLedger(ops); len(extra) > 0 {
		names := map[string]bool{}
		for _, op := range extra {
			names[op.Name] = true
		}
		order := make([]string, 0, len(names))
		for _, op := range extra {
			if names[op.Name] {
				names[op.Name] = false
				order = append(order, op.Name)
			}
		}
		fmt.Fprintln(w, i18n.Tf("cmd.replay.out_of_ledger", "n", len(extra), "names", strings.Join(order, ", ")))
	}
}

// printRunHead 重放开始前的一行：走哪个执行面、共几条。
func printRunHead(w io.Writer, n int, opts replay.Options) {
	mode := i18n.T("cmd.replay.mode_shadow")
	if opts.Live {
		mode = i18n.T("cmd.replay.mode_live")
	}
	if opts.Repro {
		mode = i18n.T("cmd.replay.mode_repro")
	}
	fmt.Fprintf(w, "\n%s\n", i18n.Tf("cmd.replay.run_head", "mode", mode, "n", n))
}

// printRunTail 重放之后的汇总：写出的文件与合计（逐步结果已经由 OnStep 打过了）。
func printRunTail(w io.Writer, rep replay.Report, opts replay.Options) {
	if len(rep.Dumped) > 0 {
		fmt.Fprintf(w, "\n%s\n", i18n.Tf("cmd.replay.dump_head", "n", len(rep.Dumped)))
		for _, d := range rep.Dumped {
			replaced := ""
			if d.Replaced {
				replaced = i18n.T("cmd.replay.dump_replaced")
			}
			fmt.Fprintln(w, i18n.Tf("cmd.replay.dump_row", "to", d.To, "size", replay.HumanBytes(d.Bytes), "replaced", replaced))
		}
	} else if opts.Restore || opts.Into != "" {
		fmt.Fprintln(w, i18n.T("cmd.replay.dump_none"))
	}
	ok, failed, skipped, warn := rep.Counts()
	fmt.Fprintln(w, i18n.Tf("cmd.replay.done", "ok", ok, "failed", failed, "skipped", skipped,
		"warn", warn, "took", took(rep.Ended.Sub(rep.Started))))
}

// took 耗时的可读写法（不到一秒也显示毫秒，重放一次小会话就是这么快）。
func took(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// wireReport JSON 输出：计划、结果、账本、写出清单一次给全。
//
// 字段名用短横线风格与仓库里其它 JSON 一致（store 的会话文件是下划线，但那是磁盘格式；
// 命令行输出是给人接脚本的，不跟着磁盘格式走）。
type wireReport struct {
	Conversation wireConv        `json:"conversation"`
	Ops          []wireOp        `json:"ops"`
	Steps        []wireStep      `json:"steps,omitempty"`
	Skips        []wireSkip      `json:"skips,omitempty"`
	Files        []wireFile      `json:"files"`
	Dumped       []replay.Dumped `json:"dumped,omitempty"`
	Counts       wireCounts      `json:"counts"`
}

type wireConv struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type wireOp struct {
	N      int       `json:"n"`
	Node   string    `json:"node"`
	At     time.Time `json:"at"`
	Name   string    `json:"name"`
	Args   string    `json:"args"`
	OK     bool      `json:"ok"`
	Output string    `json:"output,omitempty"`
	Err    string    `json:"err,omitempty"`
}

type wireStep struct {
	N    int    `json:"n"`
	Kind string `json:"kind"`
	Err  string `json:"err,omitempty"`
	Text string `json:"text,omitempty"`
	Ms   int64  `json:"ms,omitempty"`
}

type wireSkip struct {
	Node   string `json:"node"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type wireFile struct {
	Path    string   `json:"path"`
	Bytes   int      `json:"bytes"`
	Base    bool     `json:"has_baseline"`
	Present bool     `json:"present"`
	Writes  int      `json:"writes"`
	Edits   int      `json:"edits"`
	Deletes int      `json:"deletes"`
	Failed  int      `json:"failed"`
	Notes   []string `json:"notes,omitempty"`
}

type wireCounts struct {
	OK      int `json:"ok"`
	Failed  int `json:"failed"`
	Skipped int `json:"skipped"`
	Warn    int `json:"warn"`
}

// replayJSON 打一份完整 JSON。
func replayJSON(conv *conversation.Conversation, sum port.ConversationSummary, ops []replay.Op,
	skips []replay.Skip, opts replay.Options, a replayArgs, w io.Writer) int {
	rep := replay.Report{Shadow: replay.NewShadow()}
	if a.run {
		rep = replay.Run(context.Background(), ops, opts)
	} else {
		for _, op := range ops {
			rep.Shadow.Apply(op)
		}
	}
	out := wireReport{
		Conversation: wireConv{ID: string(sum.ID), Title: sum.Title},
		Files:        wireFiles(rep.Shadow),
		Dumped:       rep.Dumped,
	}
	for _, op := range ops {
		wo := wireOp{N: op.N, Node: string(op.Node), At: op.At, Name: op.Name, Args: string(op.Args)}
		if op.Hist != nil {
			wo.OK, wo.Output, wo.Err = op.Hist.OK, op.Hist.Output, op.Hist.Err
		}
		out.Ops = append(out.Ops, wo)
	}
	for _, s := range skips {
		out.Skips = append(out.Skips, wireSkip{Node: string(s.Node), Name: s.Name,
			Reason: replay.SkipReason(s.Reason)})
	}
	for _, st := range rep.Steps {
		out.Steps = append(out.Steps, wireStep{N: st.Op.N, Kind: st.Kind.String(), Err: st.Err,
			Text: st.Text, Ms: st.Took.Milliseconds()})
	}
	ok, failed, skipped, warn := rep.Counts()
	out.Counts = wireCounts{OK: ok, Failed: failed, Skipped: skipped, Warn: warn}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return 1
	}
	return 0
}

// wireFiles 账本转 JSON 形态。
func wireFiles(sh *replay.Shadow) []wireFile {
	files := sh.SortedFiles()
	out := make([]wireFile, 0, len(files))
	for _, f := range files {
		out = append(out, wireFile{
			Path: f.Path, Bytes: len(f.Content), Base: f.Base, Present: f.Present,
			Writes: f.Writes, Edits: f.Edits, Deletes: f.Deletes, Failed: f.Failed, Notes: f.Notes,
		})
	}
	return out
}
