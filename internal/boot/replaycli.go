package boot

// replaycli.go 会话重放的命令行入口（`aquarius replay`）。
//
// 为什么是一条子命令而不是 REPL 里的 /replay：重放要读的是一棵完整的会话树，跑完还要把
// 产物落到目录里、把报告打到终端——这三件事都不该占用正在对话的那个进程。命令行跑在
// 一个独立进程里，崩了也不影响正在用的会话，输出还能重定向进文件对比两次结果。
//
// 位置也决定了它能做什么：在端口装配之前跑，所以不碰模型、不碰 GUI、不建密钥库，
// 只读 <profile>/conversations。唯一会写磁盘的两处（--restore / --into）都要显式打开。

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/storejson"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/app/replay"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// replayArgs `replay` 子命令的全部参数。
type replayArgs struct {
	data    string
	profile string
	id      string
	last    bool
	run     bool
	live    bool
	repro   bool
	into    string
	restore bool
	deleted bool
	del     bool
	tools   string
	since   string
	until   string
	jsonOut bool
	ledger  bool
	timeout time.Duration
	help    bool
}

// isReplayCmd 判断这串参数是不是 replay 子命令。
//
// 只认首个 token：`aquarius -data X replay ...` 这种把全局参数写在前面的是另一套语法，
// 支持它就得把 flag 解析改成两遍扫描，收益只是"少背一条规矩"。写清楚用法更实在。
func isReplayCmd(args []string) bool {
	return len(args) > 0 && args[0] == "replay"
}

// parseReplayArgs 解析 `replay` 之后的部分。
func parseReplayArgs(args []string, stderr io.Writer) (replayArgs, error) {
	var a replayArgs
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&a.data, "data", "", i18n.T("cmd.boot.flag.data"))
	fs.StringVar(&a.profile, "profile", "", i18n.T("cmd.boot.flag.profile"))
	fs.BoolVar(&a.help, "help", false, i18n.T("cmd.replay.flag.help"))
	fs.BoolVar(&a.help, "h", false, i18n.T("cmd.replay.flag.help"))
	fs.BoolVar(&a.last, "last", false, i18n.T("cmd.replay.flag.last"))
	fs.BoolVar(&a.run, "run", false, i18n.T("cmd.replay.flag.run"))
	fs.BoolVar(&a.live, "live", false, i18n.T("cmd.replay.flag.live"))
	fs.BoolVar(&a.repro, "repro", false, i18n.T("cmd.replay.flag.repro"))
	fs.StringVar(&a.into, "into", "", i18n.T("cmd.replay.flag.into"))
	fs.BoolVar(&a.restore, "restore", false, i18n.T("cmd.replay.flag.restore"))
	fs.BoolVar(&a.deleted, "deleted", false, i18n.T("cmd.replay.flag.deleted"))
	fs.BoolVar(&a.del, "delete", false, i18n.T("cmd.replay.flag.delete"))
	fs.StringVar(&a.tools, "tools", "", i18n.T("cmd.replay.flag.tools"))
	fs.StringVar(&a.since, "since", "", i18n.T("cmd.replay.flag.since"))
	fs.StringVar(&a.until, "until", "", i18n.T("cmd.replay.flag.until"))
	fs.BoolVar(&a.jsonOut, "json", false, i18n.T("cmd.replay.flag.json"))
	fs.BoolVar(&a.ledger, "ledger", false, i18n.T("cmd.replay.flag.ledger"))
	fs.DurationVar(&a.timeout, "timeout", 0, i18n.T("cmd.replay.flag.timeout"))
	// 位置参数（会话 id）允许写在前也可写在后，所以先重排再交给 flag 包：
	// flag.Parse 遇到第一个非 flag 参数就停下，`replay <id> --run` 里的 --run
	// 会被它当成位置参数吞掉——这是最自然的写法，不能要求用户记住先后。
	if err := fs.Parse(reorderReplayArgs(args)); err != nil {
		return a, err
	}
	if fs.NArg() > 0 {
		a.id = fs.Arg(0)
	}
	return a, nil
}

// replayValueFlags 吃一个值的 flag（重排时要连它后面的 token 一起保住）。
// 与上面 StringVar/DurationVar 的清单同源，改一处必须改另一处——所以两者紧挨着放。
var replayValueFlags = map[string]bool{
	"into": true, "data": true, "profile": true,
	"since": true, "until": true, "tools": true, "timeout": true,
}

// reorderReplayArgs 把位置参数挪到末尾，其余保持原序。
//
// 不认 `--` 分隔符：这条命令没有"参数里有减号开头的路径"的场景（所有值都是目录、时间、
// 工具名与 id），加一层分隔符规则只会让人多背一条。
func reorderReplayArgs(args []string) []string {
	flags := make([]string, 0, len(args))
	pos := make([]string, 0, 1)
	for i := 0; i < len(args); i++ {
		t := args[i]
		if !strings.HasPrefix(t, "-") || t == "-" {
			pos = append(pos, t)
			continue
		}
		flags = append(flags, t)
		name := strings.TrimLeft(t, "-")
		if strings.ContainsRune(name, '=') || !replayValueFlags[name] || i+1 >= len(args) {
			continue
		}
		flags = append(flags, args[i+1])
		i++
	}
	return append(flags, pos...)
}

// runReplay 执行 `replay` 子命令，返回退出码。
func runReplay(args []string, stdout, stderr io.Writer) int {
	a, err := parseReplayArgs(args, stderr)
	if err != nil {
		return 2
	}
	if a.help {
		fmt.Fprintln(stdout, i18n.T("cmd.replay.usage"))
		return 0
	}
	opts, code := a.options(stderr)
	if code != 0 {
		return code
	}
	store, code := openReplayStore(a.data, a.profile, stderr)
	if code != 0 {
		return code
	}
	sums, err := store.List(context.Background())
	if err != nil {
		fmt.Fprintln(stderr, i18n.Tf("cmd.replay.err.load", "err", err))
		return 1
	}
	sum, err := pickSession(sums, a)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	conv, err := store.Load(context.Background(), sum.ID)
	if err != nil {
		fmt.Fprintln(stderr, i18n.Tf("cmd.replay.err.load", "err", err))
		return 1
	}
	f, err := a.filter()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if bad := unknownTools(f.Tools, conv); bad != "" {
		fmt.Fprintln(stderr, i18n.Tf("cmd.replay.err.unknown_tool", "name", bad))
		return 2
	}
	ops, skips := replay.Extract(conv, f)
	if len(ops) == 0 {
		fmt.Fprintln(stdout, i18n.T("cmd.replay.nothing"))
		return 0
	}
	// 执行器要在 JSON 分支之前装好：--json --run --live/--repro 同样真执行，
	// 否则 replayJSON 拿到一个 Exec=nil 的 Options 会直接崩在真执行那一步。
	if a.run && (opts.Live || opts.Repro) {
		exec, cleanup, err := newReplayExec()
		if err != nil {
			fmt.Fprintln(stderr, i18n.Tf("cmd.replay.err.live_no_exec", "err", err))
			return 1
		}
		defer cleanup()
		opts.Exec = exec
	}
	if a.jsonOut {
		return replayJSON(conv, sum, ops, skips, opts, a, stdout)
	}
	fmt.Fprintln(stdout, headLine(sum, ops, skips))
	if !a.ledger {
		// --ledger 只出账本：找"误删了哪个文件"时，363 行计划是噪音。
		printPlan(stdout, ops)
	}
	printLedger(stdout, ops)
	if !a.run {
		fmt.Fprintln(stdout, i18n.T("cmd.replay.plan_only"))
		return 0
	}
	if opts.Repro && !a.jsonOut {
		fmt.Fprintln(stdout, i18n.T("cmd.replay.repro_warning"))
	}
	printRunHead(stdout, len(ops), opts)
	if !a.jsonOut {
		// 逐步打：363 条调用跑一遍要几秒，全攒到最后才出字等于让人以为卡死了。
		opts.OnStep = func(st replay.Step) { fmt.Fprintln(stdout, replay.StepLine(st)) }
	}
	rep := replay.Run(context.Background(), ops, opts)
	printRunTail(stdout, rep, opts)
	// 有失败就以非零退出：这条命令的常见用法是接在脚本里跑一遍看结果，
	// 让 shell 能直接判"这次重放有没有问题"，比让人去读输出可靠。
	// 真复现的失败按约定打成警告（StepWarn），不进 failed，所以不会走到这里。
	if _, failed, _, _ := rep.Counts(); failed > 0 {
		return 1
	}
	return 0
}

// options 把参数翻成重放边界；任何「不安全但没说清」的组合都在这里拦下。
func (a replayArgs) options(stderr io.Writer) (replay.Options, int) {
	o := replay.Options{
		Live: a.live, Repro: a.repro, Into: strings.TrimSpace(a.into), Restore: a.restore,
		IncludeDeleted: a.deleted, Delete: a.del, Timeout: a.timeout,
	}
	switch {
	case o.Restore && o.Into != "":
		fmt.Fprintln(stderr, i18n.T("cmd.replay.err.mutex_restore_into"))
		return o, 2
	case o.Live && o.Restore:
		fmt.Fprintln(stderr, i18n.T("cmd.replay.err.mutex_live_restore"))
		return o, 2
	case o.Repro && o.Live:
		fmt.Fprintln(stderr, i18n.T("cmd.replay.err.mutex_repro_live"))
		return o, 2
	case o.Repro && o.Restore:
		fmt.Fprintln(stderr, i18n.T("cmd.replay.err.mutex_repro_restore"))
		return o, 2
	case o.Repro && o.Into != "":
		// Repro 按原路径执行，Into 的映射在这里毫无意义——两个目标根目录并存只会让人
		// 以为真执行写进了 Into，实际写回原路径。整批拒绝比静默忽略安全。
		fmt.Fprintln(stderr, i18n.T("cmd.replay.err.mutex_repro_into"))
		return o, 2
	case o.Live && o.Into == "":
		// 真执行只在影子面之外多跑一遍工具：写类调用在 liveArgs 里逐条被拦（要求 --into），
		// 所以这里不整批拒绝——只读重放（file_read/list/search/grep）本身就是有效用途。
	}
	for _, n := range strings.Split(a.tools, ",") {
		if n = strings.TrimSpace(n); n != "" {
			o.Tools = append(o.Tools, n)
		}
	}
	return o, 0
}

// openReplayStore 打开只读的会话存储。
func openReplayStore(dataDir, profileFlag string, stderr io.Writer) (*storejson.Store, int) {
	dir, err := dataDirPath(dataDir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil, 1
	}
	name, err := doctorProfile(dir, profileFlag)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil, 1
	}
	st, err := storejson.New(filepath.Join(dir, "profiles", name, "conversations"))
	if err != nil {
		fmt.Fprintln(stderr, i18n.Tf("cmd.replay.err.load", "err", err))
		return nil, 1
	}
	return st, 0
}

// pickSession 按 id / 前缀 / --last 选一条会话。
func pickSession(sums []port.ConversationSummary, a replayArgs) (port.ConversationSummary, error) {
	if a.last {
		if len(sums) == 0 {
			return port.ConversationSummary{}, errors.New(i18n.T("cmd.replay.err.no_session"))
		}
		best := sums[0]
		for _, s := range sums[1:] {
			if s.UpdatedAt.After(best.UpdatedAt) {
				best = s
			}
		}
		return best, nil
	}
	if a.id == "" {
		return port.ConversationSummary{}, errors.New(i18n.T("cmd.replay.err.no_session"))
	}
	// 先按全 id 精匹配：意图明确时不该被"另有一条前缀相同的会话"打岔。
	for _, s := range sums {
		if string(s.ID) == a.id {
			return s, nil
		}
	}
	var hits []port.ConversationSummary
	for _, s := range sums {
		if strings.HasPrefix(strings.ToUpper(string(s.ID)), strings.ToUpper(a.id)) {
			hits = append(hits, s)
		}
	}
	switch len(hits) {
	case 0:
		return port.ConversationSummary{}, errors.New(i18n.Tf("cmd.replay.err.not_found", "id", a.id))
	case 1:
		return hits[0], nil
	}
	ids := make([]string, 0, 5)
	for i, h := range hits {
		if i == 5 {
			break
		}
		ids = append(ids, i18n.Tf("cmd.replay.ambig_item", "id", h.ID, "title", h.Title))
	}
	return port.ConversationSummary{}, errors.New(i18n.Tf("cmd.replay.err.ambiguous",
		"prefix", a.id, "n", len(hits), "ids", strings.Join(ids, i18n.T("cmd.replay.ambig_sep"))))
}

// unknownTools 白名单里既不是内置工具、又没在这个会话里出现过的名字（多半是打错）。
func unknownTools(tools []string, conv *conversation.Conversation) string {
	if len(tools) == 0 {
		return ""
	}
	builtin := map[string]bool{}
	for _, n := range toolbuiltin.Names() {
		builtin[n] = true
	}
	seen := map[string]bool{}
	for _, m := range conv.Messages() {
		for _, p := range m.Content {
			if p.Kind == conversation.PartTool && p.Tool != nil {
				seen[p.Tool.Name] = true
			}
		}
	}
	for _, n := range tools {
		if !builtin[n] && !seen[n] {
			return n
		}
	}
	return ""
}

// filter 时间窗与白名单。
func (a replayArgs) filter() (replay.Filter, error) {
	f := replay.Filter{}
	var err error
	if f.Since, err = parseReplayTime(a.since); err != nil {
		return f, err
	}
	if f.Until, err = parseReplayTime(a.until); err != nil {
		return f, err
	}
	for _, n := range strings.Split(a.tools, ",") {
		if n = strings.TrimSpace(n); n != "" {
			f.Tools = append(f.Tools, n)
		}
	}
	return f, nil
}

// parseReplayTime 三种写法：只有日期、到分、到秒。本地时区——历史时间戳是本地时间，
// 拿 UTC 去比会把一天的窗口整体偏掉。
func parseReplayTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New(i18n.Tf("cmd.replay.err.bad_time", "value", s))
}
