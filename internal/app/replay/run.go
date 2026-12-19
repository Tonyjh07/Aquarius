package replay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// Executor 真执行面：装配根把内置工具包成这个接口传进来（本包不 import adapter）。
//
// 刻意只收一个 Execute：重放不需要 Specs/权限矩阵/确认。理由写在 Options.Live 的注释里
// ——重放是开发者显式声明的动作，"再问一遍权限"会把"复现当时的行为"变成"复现不了"，
// 换来的安全感是假的：参数本来就来自一份用户自己跑过的历史。
type Executor interface {
	Execute(ctx context.Context, call tool.Call) (tool.Result, error)
}

// StepKind 一步的结局。
type StepKind int

const (
	// StepOK 执行（或推演）成功。
	StepOK StepKind = iota
	// StepFailed 执行失败：真执行返回了错误，或影子面推演不下去。
	StepFailed
	// StepSkipped 这一步被有意跳过（不满足安全边界、不在白名单）。
	StepSkipped
	// StepWarn 真复现里执行出了问题，但按"问题打成警告"的约定继续往后跑。
	// 复现的价值在于看到整条链跑完之后的状态，一条失败就中断等于看不到后面。
	StepWarn
)

// String 实现 fmt.Stringer（报告与 JSON 共用）。
func (k StepKind) String() string {
	switch k {
	case StepFailed:
		return "failed"
	case StepSkipped:
		return "skipped"
	case StepWarn:
		return "warn"
	default:
		return "ok"
	}
}

// Step 一条调用在重放里的结局。
type Step struct {
	Op Op
	// Kind 结局。
	Kind StepKind
	// Err 失败或跳过的原因（人话，进报告）。
	Err string
	// Bytes 这一步之后该路径的内容长度（非文件类为 0）。
	Bytes int
	// Text 真执行返回的结果文本（影子面为空——历史结果进的是结果表，不是这里）。
	Text string
	// Took 耗时（真执行有意义；影子面在微秒量级，报告不显示）。
	Took time.Duration
}

// Options 一次重放的边界。
//
// 三条安全规则，都在这里落成代码而不是靠文档：
//   - 缺省只推演不落盘：Live=false 且 Into="" 时磁盘一个字节都不动；
//   - 真执行时写类必须给 Into：路径一律映射进这个目录，"原样再跑一遍"只能跑出副本；
//   - 删除缺省不执行：恢复只写不删，要真删得单独打开 Delete。
type Options struct {
	// Live 走真执行面。false = 只推演（默认）。
	//
	// Live 是"安全复现"：写类必须给 Into，路径映射到空目录，原路径一个字节不动；
	// 只放行文件工具。要"照原样再跑一遍"用 Repro，不是这个开关。
	Live bool
	// Repro 走真复现面：按会话里的原始参数、**原路径**、全部工具、原顺序真执行。
	// 写脚本再 term_exec 跑它、命令里的 rm、job_* 起的长任务——这些"账外动作"只有
	// 这条路能真的重演。默认关闭（危险操作必须显式点名）。与 Into/Restore 互斥。
	//
	// 与 Live 的区别正是用户要的那条线：Live 把写映射到 Into、且不放行命令工具；
	// Repro 不映射、不筛工具，代价是**会碰原路径**，所以要求文件与 AI 改动前一致。
	// 两者共用 Exec，但走不同的参数处理与结局口径（失败→警告，不中断）。
	Repro bool
	// Exec 真执行面；Live=true 或 Repro=true 时必填。
	Exec Executor
	// Into 目标根目录：文件路径映射到它下面（见 MapPath）。Live=true 的写类必填。
	// Repro=true 时忽略（Repro 按原路径执行）。
	Into string
	// Restore 把推演出的产物写回**原路径**（恢复误删产物的场景）。
	//
	// 只写不删：Present=false 的文件不会因为 Restore 而被删掉——恢复这个动作的名字
	// 承诺的是"把东西放回去"，不是"把状态对齐"。
	Restore bool
	// IncludeDeleted 恢复时也写出已被删除的文件（Restore 默认就包含；Into 导出默认不含）。
	IncludeDeleted bool
	// Delete 真执行时也跑 file_delete。缺省不跑：重放的第一个用途是复现，复现删文件
	// 通常是事故本身，不该由工具替人决定。
	Delete bool
	// Tools 真执行的白名单；空 = 默认文件工具集（见 DefaultLiveTools）。
	Tools []string
	// Timeout 单条执行超时；<=0 = 60 秒。
	Timeout time.Duration
	// OnStep 每一步的回调（CLI 用来边跑边打一行）。可为 nil。
	OnStep func(Step)
}

// DefaultLiveTools 真执行缺省放行的工具：只碰文件的那些。
//
// 不放行 term_exec / job_* / memory_* / web_* / delegate*：它们要么执行任意命令、要么改
// 别的目录、要么有外部副作用，重放的"复现"意义在这里远小于"再犯一次"的风险。要用就
// 显式 --tools 点名。
func DefaultLiveTools() []string {
	return []string{"file_read", "file_list", "file_search", "file_grep", "file_write", "file_edit", "file_delete"}
}

func (o Options) liveAllows(name string) bool {
	if len(o.Tools) == 0 {
		for _, n := range DefaultLiveTools() {
			if n == name {
				return true
			}
		}
		return false
	}
	for _, n := range o.Tools {
		if n == name {
			return true
		}
	}
	return false
}

func (o Options) timeout() time.Duration {
	if o.Timeout > 0 {
		return o.Timeout
	}
	return 60 * time.Second
}

// Dumped 一个落到磁盘的文件。
type Dumped struct {
	// From 历史里的原路径。
	From string
	// To 实际写入的路径。
	To string
	// Bytes 写入字节数。
	Bytes int
	// Replaced 目标已存在、被覆盖。
	Replaced bool
}

// Report 一次重放的完整账。
type Report struct {
	Ops    []Op
	Skips  []Skip
	Steps  []Step
	Shadow *Shadow
	// Dumped 落盘的文件（Restore 或 Into 才非空）。
	Dumped []Dumped
	// Started / Ended 本次重放的起止（不是历史的时间）。
	Started, Ended time.Time
}

// Counts 按结局计数。warn 单列：真复现里"出了问题但继续跑"不算失败，
// 否则一次复现里有一条 edit 找不到原文就会让整批判失败，掩盖了后面真正的结果。
func (r Report) Counts() (ok, failed, skipped, warn int) {
	for _, s := range r.Steps {
		switch s.Kind {
		case StepOK:
			ok++
		case StepFailed:
			failed++
		case StepSkipped:
			skipped++
		case StepWarn:
			warn++
		}
	}
	return
}

// Run 逐条重放。影子面始终推演（成本可忽略，且它是落盘的唯一来源）；Live=true 时
// 再按原参数跑一遍真工具，两条线的结果并列进报告。
func Run(ctx context.Context, ops []Op, opts Options) Report {
	rep := Report{Ops: ops, Shadow: NewShadow(), Started: time.Now()}
	rep.Steps = make([]Step, 0, len(ops))
	for _, op := range ops {
		if err := ctx.Err(); err != nil {
			rep.Steps = append(rep.Steps, Step{Op: op, Kind: StepSkipped, Err: "cancelled"})
			continue
		}
		step := replayOne(ctx, op, opts, rep.Shadow)
		rep.Steps = append(rep.Steps, step)
		if opts.OnStep != nil {
			opts.OnStep(step)
		}
	}
	// Repro 真执行已经按原路径写过一遍，绝不能再用影子 dump 覆盖它（那会把真执行的
	// 副作用抹掉，变成影子推演的结果）。影子树在 Repro 下只作账本与对照。
	if !opts.Repro && (opts.Restore || opts.Into != "") {
		dumped, err := rep.Shadow.Dump(dumpRoot(opts), DumpOpt{
			IncludeDeleted: opts.Restore || opts.IncludeDeleted,
		})
		rep.Dumped = dumped
		if err != nil {
			// 落盘失败作为一个整体记一条：逐文件的失败在 Dumped 之外没有位置，
			// 而这件事必须让用户看见（磁盘满、权限不足都是整批失败的形态）。
			rep.Steps = append(rep.Steps, Step{Kind: StepFailed, Err: err.Error()})
		}
	}
	rep.Ended = time.Now()
	return rep
}

// dumpRoot 落盘根：Restore 优先（写回原路径 = 根为空）。
func dumpRoot(o Options) string {
	if o.Restore {
		return ""
	}
	return o.Into
}

// replayOne 一条调用的重放：先推演影子树，Live/Repro 时再真执行。
func replayOne(ctx context.Context, op Op, opts Options, sh *Shadow) Step {
	step, isFile := sh.Apply(op)
	if opts.Repro {
		return execRepro(ctx, op, opts, step)
	}
	if opts.Live {
		return execLive(ctx, op, opts, step, isFile)
	}
	if !isFile {
		// 非文件调用在影子面里没有产物可推演；它仍然"可以复现"，但复现的形态是真执行。
		step = Step{Op: op, Kind: StepOK}
		if op.Hist != nil && !op.Hist.OK {
			step.Kind = StepFailed
			step.Err = op.Hist.Err
		}
		return step
	}
	// 历史里失败过的写类动作没有产生副作用：影子面照参数推演会把一个没发生的事画出来。
	// 回滚这一步的推演做不到（树可能已经被写脏），所以把它记成失败并说明不参与落盘。
	if op.Hist != nil && !op.Hist.OK {
		step.Kind = StepFailed
		step.Err = "the call failed at the time, nothing was written"
	}
	return step
}

// execLive 真执行一条调用。
func execLive(ctx context.Context, op Op, opts Options, shadow Step, isFile bool) Step {
	step := Step{Op: op}
	if !opts.liveAllows(op.Name) {
		step.Kind = StepSkipped
		step.Err = "not in the live allow-list (pass --tools to add it)"
		return step
	}
	args, err := liveArgs(op, opts)
	if err != nil {
		step.Kind = StepSkipped
		step.Err = err.Error()
		return step
	}
	if isFile && op.Hist != nil && !op.Hist.OK {
		// 当时就失败了的写类动作：真执行会把它做成功（因为路径是新的），那就不是复现了。
		step.Kind = StepSkipped
		step.Err = "the call failed at the time; replaying it would create an effect that never happened"
		return step
	}
	if shadow.Kind == StepFailed {
		// 影子面推演不下去（编辑找不到原文）：真执行同样会失败，但让它失败一次比跳过
		// 更有价值——错误原文就是复现要的证据。
		step.Err = shadow.Err
	}
	cctx, cancel := context.WithTimeout(ctx, opts.timeout())
	defer cancel()
	t0 := time.Now()
	res, execErr := opts.Exec.Execute(cctx, tool.Call{ID: tool.CallID(op.CallID), Name: op.Name, Args: args})
	step.Took = time.Since(t0)
	step.Text = res.Output
	switch {
	case execErr != nil:
		step.Kind = StepFailed
		step.Err = execErr.Error()
	case !res.OK:
		step.Kind = StepFailed
		step.Err = res.Err
		if step.Err == "" {
			step.Err = "tool reported failure"
		}
	default:
		step.Kind = StepOK
	}
	return step
}

// execRepro 真复现一条调用：原参数、原路径、原顺序，不看白名单、不做路径映射。
//
// 结局口径与 execLive 不同——失败记 StepWarn 而不是 StepFailed：复现的目的是看整条链
// 跑完之后磁盘/任务是什么样，中间一条 edit 没匹配上不该让后面的步骤不跑。失败原因
// 照样逐条打出来（原文就是故障复现要的证据），只是不进"失败"计数、不改退出码。
func execRepro(ctx context.Context, op Op, opts Options, shadow Step) Step {
	step := Step{Op: op, Bytes: shadow.Bytes}
	cctx, cancel := context.WithTimeout(ctx, opts.timeout())
	defer cancel()
	t0 := time.Now()
	res, execErr := opts.Exec.Execute(cctx, tool.Call{
		ID: tool.CallID(op.CallID), Name: op.Name, Args: op.Args,
	})
	step.Took = time.Since(t0)
	step.Text = res.Output
	switch {
	case execErr != nil:
		step.Kind = StepWarn
		step.Err = execErr.Error()
	case !res.OK:
		step.Kind = StepWarn
		step.Err = res.Err
		if step.Err == "" {
			step.Err = "tool reported failure"
		}
	default:
		step.Kind = StepOK
	}
	// 影子面推演不下去（编辑找不到原文）而真执行却"成功"：说明文件状态已经和
	// 当时不同，这条警告正是"需要文件与 AI 改动前一致"的落点——把两条线的分歧说出来。
	if step.Kind == StepOK && shadow.Kind == StepFailed {
		step.Kind = StepWarn
		step.Err = "the live tool passed but the shadow could not: " + shadow.Err
	}
	return step
}

// liveArgs 把参数里的路径映射到目标目录；写类没有目标目录时拒绝（返回错误 → 跳过）。
func liveArgs(op Op, opts Options) (json.RawMessage, error) {
	act, isFile := ActionOf(op)
	if !isFile {
		return op.Args, nil // 只读工具读原路径：读不到也是一条有效结论
	}
	// edit 与 delete 同样改磁盘：三者的安全边界一样，都要求目标目录。
	if opts.Into == "" {
		return nil, errors.New("writing needs --into <dir>: refusing to touch the original path")
	}
	if act.Kind == ActionDelete && !opts.Delete {
		return nil, errors.New("deletes are off by default (pass --delete to replay them)")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(op.Args, &m); err != nil {
		return nil, fmt.Errorf("cannot rewrite args: %w", err)
	}
	mapped := MapPath(act.Path, opts.Into)
	raw, err := json.Marshal(mapped)
	if err != nil {
		return nil, err
	}
	m["path"] = raw
	return json.Marshal(m)
}

// DumpOpt 落盘选项。
type DumpOpt struct {
	// IncludeDeleted 也写出推演结束时已不存在的文件（恢复误删用）。
	IncludeDeleted bool
}

// Dump 把影子树落到磁盘。root 为空 = 写回原路径；非空 = 映射到 root 之下。
//
// 只写不删：推演里 "Present=false" 的文件默认跳过，IncludeDeleted 时反而写出来——
// 这个开关的语义是"把已经不在了的东西放回去"，不是"把不在了的东西也造一份"。
// 任何情况下都不会因为重放而删掉目标目录里的东西。
func (s *Shadow) Dump(root string, opt DumpOpt) ([]Dumped, error) {
	var out []Dumped
	for _, f := range s.SortedFiles() {
		if !f.Base {
			continue // 没有完整基线：写不出正确内容，宁可不写
		}
		if !f.Present && !opt.IncludeDeleted {
			continue
		}
		dst := f.Path
		if root != "" {
			dst = MapPath(f.Path, root)
		}
		parent := filepath.Dir(dst)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return out, fmt.Errorf("%s: %w", parent, err)
		}
		_, statErr := os.Stat(dst)
		existed := statErr == nil
		if err := os.WriteFile(dst, f.Content, 0o644); err != nil {
			return out, fmt.Errorf("%s: %w", dst, err)
		}
		out = append(out, Dumped{From: f.Path, To: dst, Bytes: len(f.Content), Replaced: existed})
	}
	return out, nil
}

// MapPath 把历史里的绝对路径映射到目标根之下：保留目录层级，去掉盘符与根。
//
//	D:\site\index.html  → <root>/D/site/index.html
//	/home/me/a.txt      → <root>/home/me/a.txt
//
// 保留盘符是为了同一批产物里出现两个盘时不互相覆盖（C:\x 与 D:\x 都是 \x）。
// 不带 root 混在一起，"恢复"会变成"合并"，而这两个目录本来没有关系。
func MapPath(path, root string) string {
	p := strings.ReplaceAll(path, "\\", "/")
	p = strings.TrimLeft(p, "/")
	if len(p) >= 2 && p[1] == ':' {
		// Windows 盘符：C:/a → C/a
		p = p[:1] + p[2:]
		p = strings.TrimLeft(p, "/")
	}
	if p == "" {
		p = "_root"
	}
	return filepath.Join(root, filepath.FromSlash(p))
}
