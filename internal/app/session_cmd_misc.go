package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// execCompact 实现 /compact：压缩历史。
func (s *Session) execCompact(ctx context.Context, cmd port.Command) (string, error) {
	node, absorbed, err := s.agent.Compact(ctx, s.cur)
	if errors.Is(err, ErrNothingToCompact) {
		return i18n.T("session.compact.nothing"), nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return i18n.T("session.compact.canceled"), nil
	}
	if err != nil {
		return "", err
	}
	if err := s.store.Save(ctx, s.cur); err != nil {
		return "", wrapSession("err.save_conversation", err)
	}
	return i18n.Tf("session.compact.done",
		"absorbed", absorbed,
		"in", node.Usage.InputTokens, "out", node.Usage.OutputTokens), nil
}

// execUnattended 实现 /unattended [on|off]（D185 规则四）：无参 = 切换，有参 = 显式
// 设置；写回 config 成功后活开关即时生效（装饰器每次调用现取）。
// 开关语义是「越界即拒」，与 `-yes`（自动允许）相反——报告里必须说清，否则用户会
// 把这个开关当成另一种免确认档。
func (s *Session) execUnattended(ctx context.Context, args []string) (string, error) {
	if len(args) > 1 {
		return "", errors.New(i18n.T("usage.unattended"))
	}
	cur := s.unattendedOn()
	want := !cur
	if len(args) == 1 {
		switch strings.ToLower(strings.TrimSpace(args[0])) {
		case "on":
			want = true
		case "off":
			want = false
		default:
			return "", errors.New(i18n.Tf("session.unattended.usage_state", "state", onOff(cur)))
		}
	}
	if want == cur && len(args) == 1 {
		return i18n.Tf("session.unattended.already", "state", onOff(cur)), nil
	}
	if s.perms == nil {
		return "", errors.New("session: " + i18n.T("err.unattended_unwired"))
	}
	// 防呆（D402）：与 /permission always-ask 同一条——同时开启前先二次确认。
	if want && s.levelNow() == perm.AlwaysAsk {
		ok, cerr := s.confirm(ctx, i18n.T("session.combo.always_ask_unattended"))
		if cerr != nil {
			return "", cerr
		}
		if !ok {
			return i18n.T("session.unattended.combo_canceled"), nil
		}
	}
	token := "off"
	if want {
		token = "on"
	}
	// CFGSC：与会话级设置里其它项同一层，写完立即生效（装饰器每次调用现取活值）。
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Unattended: &token}); err != nil {
		return "", err
	}
	if !want {
		return i18n.T("session.unattended.off"), nil
	}
	return i18n.T("session.unattended.on"), nil
}

// unattendedOn 无人值守当前是否开着（本会话的生效值；未裁决过 = 关，与装饰器同规则）。
func (s *Session) unattendedOn() bool { return s.UnattendedNow() }

// onOff 布尔的短写（命令回执用；两种语言各一份，见 i18n 的 common.on / common.off）。
func onOff(on bool) string {
	if on {
		return i18n.T("common.on")
	}
	return i18n.T("common.off")
}

// execPermission 实现 /permission：查看或切换权限等级。
func (s *Session) execPermission(ctx context.Context, cmd port.Command) (string, error) {
	if len(cmd.Args) == 0 {
		return s.permissionReport(), nil
	}
	if len(cmd.Args) > 1 {
		return "", errors.New(i18n.T("usage.permission"))
	}
	level, err := perm.Parse(cmd.Args[0])
	if err != nil {
		return "", err
	}
	if level == s.levelNow() {
		return i18n.Tf("session.permission.already", "level", level), nil
	}
	if s.perms == nil {
		return "", errors.New("session: " + i18n.T("err.permissions_unwired"))
	}
	// 防呆（D402）：always-ask 与无人值守叠加 = 所有需批准的调用当场被拒，只有
	// think/sleep/ask_user 还能跑。显式要求这个组合时先过二次确认，取消则档位不变。
	if level == perm.AlwaysAsk && s.unattendedOn() {
		ok, cerr := s.confirm(ctx, i18n.T("session.combo.always_ask_unattended"))
		if cerr != nil {
			return "", cerr
		}
		if !ok {
			return i18n.Tf("session.permission.combo_canceled", "level", s.levelNow()), nil
		}
	}
	// CFGSC：档位落进**本会话**（D22 的档位从此是会话级设置的一项）。先落盘再生效，
	// 与 /mode 同规则：写不进去就不动运行态，否则重启之后档位会莫名回到旧的。
	raw := string(level)
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Permission: &raw}); err != nil {
		return "", err
	}
	// 部署上限压下来的时候要说明：不作声的话，用户会以为「切到 full-access 没生效」。
	if eff := s.EffectiveSettings(); eff.Permission != level {
		return i18n.Tf("session.permission.clamped", "level", eff.Permission, "want", level,
			"max", eff.PermCeiling), nil
	}
	return i18n.Tf("session.permission.switched", "level", level), nil
}

// execMemory 实现 /memory：无参看来源，`global` 或会话 ID 打开对应文件（D372）。
// 无参不再直接打开全局文件——那样状态与可选项无从查看；打开入口改成显式两个字。
func (s *Session) execMemory(ctx context.Context, cmd port.Command) (string, error) {
	if len(cmd.Args) > 1 {
		return "", errors.New(i18n.T("usage.memory"))
	}
	if len(cmd.Args) == 0 {
		// 接了来源信息就给状态行；没接（旧装配 / 测试）退回旧行为，直接开全局文件——
		// 没有来源可报时，无参最有用的事还是打开文件。
		if s.memState != nil {
			return s.memoryReport(), nil
		}
		return s.openMemory(ctx, port.GlobalMemoryDoc)
	}
	if s.memories == nil {
		return "", errors.New("session: " + i18n.T("err.memory_editor_unwired"))
	}
	name := port.GlobalMemoryDoc
	if !strings.EqualFold(cmd.Args[0], "global") {
		id, err := s.resolveConversation(ctx, cmd.Args[0])
		if err != nil {
			return "", err
		}
		name = port.SessionMemoryDoc(id)
	}
	return s.openMemory(ctx, name)
}

// openMemory 用系统编辑器打开一份记忆文档。
func (s *Session) openMemory(_ context.Context, name string) (string, error) {
	if s.memories == nil {
		return "", errors.New("session: " + i18n.T("err.memory_editor_unwired"))
	}
	path, err := s.memories.Open(name)
	if err != nil {
		return "", wrapSession("err.open_memory", err)
	}
	return i18n.Tf("session.memory.opened", "path", path), nil
}

// execUsage 实现 /usage：用量报告。
func (s *Session) execUsage(ctx context.Context, cmd port.Command) (string, error) {
	rep, err := s.agent.UsageReport(ctx, s.cur)
	if err != nil {
		return "", wrapSession("err.estimate_usage", err)
	}
	var b strings.Builder
	pct := 100 * float64(rep.Estimate) / float64(rep.MaxCtx)
	tpct := 100 * float64(rep.CompactAt) / float64(rep.MaxCtx)
	mode := i18n.Tf("session.usage.mode_estimate", "ratio", fmt.Sprintf("%.2f", rep.Ratio))
	if rep.Exact {
		mode = i18n.T("session.usage.mode_exact")
	}
	b.WriteString(i18n.Tf("session.usage.context",
		"est", rep.Estimate, "max", rep.MaxCtx,
		"pct", fmt.Sprintf("%.1f", pct),
		"at", rep.CompactAt, "atpct", fmt.Sprintf("%.0f", tpct)))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("session.usage.counter", "mode", mode))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("session.usage.last", "in", rep.LastIn, "out", rep.LastOut))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("session.usage.total", "in", rep.SumIn, "out", rep.SumOut, "gen", rep.Gen))
	// D205/D392：费用只在单价声明过时才有意义；未声明就整段不出现（写「$0.0000」会被
	// 读成免费）。多币种各写各的（`$0.0321 + ¥0.4100`），不合成一个数。
	if amt := fmtMoneyList(rep.Money); amt != "" {
		b.WriteString(i18n.Tf("session.usage.cost", "amount", amt))
	}
	if rep.Mixed > 0 {
		b.WriteString(i18n.Tf("session.cost.mixed", "n", fmt.Sprint(rep.Mixed)))
	}
	// D308：缓存分项只在端点报过时出现。命中率的分母是总输入（四家协议已由适配器归一）。
	if rep.SumCacheRead > 0 || rep.SumCacheWrite > 0 {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("session.usage.cache",
			"read", fmtTokens(rep.SumCacheRead), "write", fmtTokens(rep.SumCacheWrite),
			"pct", fmt.Sprint(rep.CachePct())))
	}
	if rep.SumThinking > 0 || rep.SumSafety > 0 {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("session.usage.split",
			"thinking", fmtTokens(rep.SumThinking), "safety", fmtTokens(rep.SumSafety)))
	}
	// §5.17/D294：世界书一行只在真有命中时出现——没绑卡或没触发时多一行「激活 0 条」
	// 只是噪音，而这行的用处是解释「上下文为什么比上一轮大」。
	if rep.Lore.Hits > 0 {
		b.WriteByte('\n')
		if rep.Lore.Dropped > 0 {
			b.WriteString(i18n.Tf("session.usage.lore_dropped",
				"on", len(rep.Lore.Entries), "tok", rep.Lore.Tokens, "dropped", rep.Lore.Dropped))
		} else {
			b.WriteString(i18n.Tf("session.usage.lore",
				"on", len(rep.Lore.Entries), "tok", rep.Lore.Tokens))
		}
	}
	// BUDGET：每日预算行只在接了台账且（设了上限或今日已有花费）时出现。
	if line := budgetUsageLine(rep.Budget); line != "" {
		b.WriteByte('\n')
		b.WriteString(line)
	}
	return b.String(), nil
}

// execLore /lore（§5.17/D294）：列出这一轮世界书激活了哪些条目。只读——与装配走同一份
// 判定，不写入会话树、不改任何状态；重算一次比把上次的结果记在某处更不容易与真相分家。
func (s *Session) execLore(ctx context.Context, cmd port.Command) (string, error) {
	if s.cur == nil {
		return "", nil
	}
	if s.characters == nil || s.cur.Character == "" {
		return i18n.T("session.lore.none"), nil
	}
	card, err := s.characters.Load(ctx, s.cur.Character)
	if err != nil {
		return i18n.T("session.lore.missing"), nil
	}
	rep, err := s.agent.UsageReport(ctx, s.cur)
	if err != nil {
		return "", wrapSession("err.estimate_usage", err)
	}
	depth, budget, maxCtx := s.agent.LoreFacts()
	pct := 0.0
	if maxCtx > 0 {
		pct = 100 * float64(budget) / float64(maxCtx)
	}
	var b strings.Builder
	b.WriteString(i18n.Tf("session.lore.head",
		"name", card.Info.Display, "total", len(card.Profile.BookEntries),
		"depth", depth, "budget", budget, "pct", fmt.Sprintf("%.0f", pct)))
	act := rep.Lore
	if len(act.Entries) == 0 {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("session.lore.empty", "total", act.Scanned))
		return b.String(), nil
	}
	for _, e := range act.Entries {
		title := strings.TrimSpace(e.Comment)
		if title == "" {
			title = i18n.T("session.lore.untitled")
		}
		// token 按未展开宏的正文估——这个数是用来说明量级，不是计费规则。
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("session.lore.item",
			"title", title, "order", e.Order, "tok", estimateTokens(loreSection(e, e.Content))))
	}
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("session.lore.foot", "on", len(act.Entries), "tok", act.Tokens))
	if act.Dropped > 0 {
		b.WriteByte('\n')
		b.WriteString(i18n.Tf("session.lore.dropped", "dropped", act.Dropped))
	}
	return b.String(), nil
}

// jobAdmin 命令面看到的任务面（§2.2）：/jobs 只列、看日志、终止，从不启动任务——
// 启动是模型经 job_* 工具做的事。只声明这三项，「命令面能不能偷偷起任务」就不再是
// 靠读实现才能确认的问题。
type jobAdmin interface {
	List(ctx context.Context) ([]port.Job, error)
	Logs(ctx context.Context, id port.JobID, tail int) (string, error)
	Kill(ctx context.Context, id port.JobID) error
}

// jobsReport /jobs 命令（§7.3）：list（缺省）/ logs <id> [行数] / kill <id>。
// 任务由模型经 job_* 工具启动，状态与日志同源（port.JobManager）。
func (s *Session) jobsReport(ctx context.Context, args []string) (string, error) {
	if s.jobs == nil {
		return "", errors.New("session: " + i18n.T("err.jobs_unwired"))
	}
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "list":
		if len(args) != 0 {
			return "", errors.New(i18n.T("usage.jobs"))
		}
		jobs, err := s.jobs.List(ctx)
		if err != nil {
			return "", wrapSession("err.list_jobs", err)
		}
		if len(jobs) == 0 {
			return i18n.T("session.jobs.empty"), nil
		}
		var b strings.Builder
		for _, j := range jobs {
			fmt.Fprintf(&b, "%s  %-8s pid=%-7d %s  %s\n",
				j.ID, j.Status, j.PID, j.StartedAt.Format("15:04:05"), jobCommand(j.Spec))
		}
		return strings.TrimRight(b.String(), "\n"), nil

	case "logs":
		if len(args) < 1 || len(args) > 2 {
			return "", errors.New(i18n.T("usage.jobs_logs"))
		}
		id, err := s.resolveJob(ctx, args[0])
		if err != nil {
			return "", err
		}
		tail := defaultJobLogsTail
		if len(args) == 2 {
			n, cerr := strconv.Atoi(args[1])
			if cerr != nil || n <= 0 {
				return "", errors.New(i18n.T("session.jobs.bad_tail"))
			}
			tail = n
		}
		text, err := s.jobs.Logs(ctx, id, tail)
		if err != nil {
			return "", fmt.Errorf("session: %s: %w", i18n.Tf("err.read_log", "id", id), err)
		}
		if strings.TrimSpace(text) == "" {
			return i18n.Tf("session.jobs.logs_empty", "id", id), nil
		}
		return i18n.Tf("session.jobs.logs", "id", id, "n", tail, "text", text), nil

	case "kill":
		if len(args) != 1 {
			return "", errors.New(i18n.T("usage.jobs_kill"))
		}
		id, err := s.resolveJob(ctx, args[0])
		if err != nil {
			return "", err
		}
		if err := s.jobs.Kill(ctx, id); err != nil {
			return "", wrapSession("err.kill_job", err)
		}
		return i18n.Tf("session.jobs.killed", "id", id), nil

	default:
		return "", errors.New(i18n.T("usage.jobs"))
	}
}

// defaultJobLogsTail /jobs logs 缺省行数（与 job_logs 工具一致）。
const defaultJobLogsTail = 50

// resolveJob 解析任务标识（精确优先 + 唯一前缀，port 共用实现）。
func (s *Session) resolveJob(ctx context.Context, arg string) (port.JobID, error) {
	list, err := s.jobs.List(ctx)
	if err != nil {
		return "", wrapSession("err.list_jobs", err)
	}
	id, err := port.ResolveJobID(list, arg)
	if err != nil {
		return "", fmt.Errorf("session: %w %s", err, i18n.T("session.jobs.hint"))
	}
	return id, nil
}

// jobCommand JobSpec 的可读命令行（/jobs 列表展示用）。
func jobCommand(spec port.JobSpec) string {
	parts := make([]string, 0, 1+len(spec.Args))
	parts = append(parts, spec.Command)
	return strings.Join(append(parts, spec.Args...), " ")
}

// micDefaultSeconds /mic 的缺省录音时长；micMaxSeconds 与其硬顶（采集侧还会再夹一次）。
const (
	micDefaultSeconds = 60
	micMaxSeconds     = 240
)

// execMic 实现 /mic [秒数]：录音 → 转写 → 作为用户输入提交（D179）。
// 录音期间提示一次（命令在事件循环里同步跑，不给提示就像卡住了）。
func (s *Session) execMic(ctx context.Context, cmd port.Command) (string, error) {
	secs := micDefaultSeconds
	if len(cmd.Args) > 1 {
		return "", errors.New(i18n.T("usage.mic"))
	}
	if len(cmd.Args) == 1 {
		n, err := strconv.Atoi(cmd.Args[0])
		if err != nil || n < 1 || n > micMaxSeconds {
			return "", errors.New(i18n.Tf("session.mic.range", "max", micMaxSeconds))
		}
		secs = n
	}
	if s.ui != nil {
		_ = s.ui.Emit(ctx, port.NoticeEvent{
			Text: i18n.Tf("session.mic.recording", "secs", secs),
		})
	}
	return s.ingestAndRun(ctx, port.RawInput{Kind: "mic", Seconds: secs})
}

// permissionReport /permission 无参输出：当前等级 + 全档免确认矩阵（由 perm 判定推导，单一事实源）+ 特权目录。
func (s *Session) permissionReport() string {
	var b strings.Builder
	b.WriteString(i18n.Tf("session.permission.head", "level", s.levelNow()))
	b.WriteByte('\n')
	b.WriteString(i18n.Tf("session.permission.sandbox", "path", s.sandboxPath))
	b.WriteByte('\n')
	b.WriteString(i18n.T("session.permission.matrix"))
	b.WriteByte('\n')
	for _, l := range perm.Levels {
		mark := "  "
		if l == s.levelNow() {
			mark = "* "
		}
		sandbox, other, free := l.Matrix()
		readText := i18n.T("session.permission.read_free")
		if l.File(false, perm.OpRead) != perm.Allow {
			readText = i18n.T("session.permission.read_ask")
		}
		toolsText := i18n.T("session.permission.tools_ask")
		if free {
			toolsText = i18n.T("session.permission.tools_free")
		}
		if l == perm.AlwaysAsk {
			toolsText = i18n.T("session.permission.tools_always_ask")
		}
		// 列宽交给格式串（%-12s / %-2s）：语言只换词，对齐规则不变。读列单列——
		// always-ask 的读写都逐次，三格矩阵与 read-only 同形，光看格认不出区别。
		fmt.Fprintf(&b, "%s%-12s %s %s | %s %s | %s %-2s | %s\n", mark, l,
			i18n.T("session.permission.read"), readText,
			i18n.T("session.permission.privileged"), sandbox,
			i18n.T("session.permission.other"), other, toolsText)
	}
	return strings.TrimRight(b.String(), "\n")
}
