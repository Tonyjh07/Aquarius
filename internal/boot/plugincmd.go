package boot

// plugincmd.go 命令面的合流处（D358 命名空间与渐进短名）。
//
// 会话的动态命令表只有整体替换一个写入口（Session.SetDynamicCommands），来源有三个命名
// 空间：host（内置命令，静态表）、Tier-2 的 MCP prompts（`/mcp:<server>:<prompt>`）与
// Tier-1/Tier-3 插件（`/plugin:<插件名>:<命令名>`，宿主装配时拼接）。两边各写一次就会
// 互相覆盖——「启用一个插件，MCP 的命令全没了」这种错还很难在测试里撞见，因为两个来源
// 的启停时机不同。所以都在这里落账，合并之后再交出去一次。
//
// 短名规则（D358）：每个条目按信息递增自动生成候选别名——末段、命名空间段+末段、源名+
// 末段、全名；候选逐级做唯一性检查，某一级撞了该级作废、更高级继续可用；同级撞名按
// host > mcp > plugin（plugin 内先启用先得）抢占，内置命令名谁都拿不到。撞名不再丢弃
// 条目：被抢占的命令以更高一级别名继续可达，补全浮层里能看到全部有效形态。

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"

	"github.com/Tonyjh07/Aquarius/internal/app"
)

// cmdSink 合并结果的落点（生产上是 *app.Session；抽成接口只为让合流逻辑能单测）。
type cmdSink interface {
	SetDynamicCommands(map[string]app.CommandHandler, map[string]port.CommandInfo)
}

// cmdEntry 一个动态命令条目：key 是命名空间全名，bare 是声明名（插件分派用它）。
type cmdEntry struct {
	key  string // 全名：`mcp:<server>:<prompt>` 或 `plugin:<插件名>:<命令名>`
	ns   string // "mcp" | "plugin"
	src  string // server 名 / 插件名
	bare string // 声明名
	h    app.CommandHandler
	info port.CommandInfo
}

// cmdTables 两个来源的命令表与合并逻辑。order 保证优先级判定的确定性：MCP 在前、
// Tier-1 在后，同级按刷新/重建序。
type cmdTables struct {
	mu   sync.Mutex
	sess func() cmdSink // 会话装配后期才有值；取不到就只落账不提交

	mcp    map[string]*cmdEntry
	mcpOrd []string
	t1     map[string]*cmdEntry
	t1Ord  []string
}

func newCmdTables(sess func() cmdSink) *cmdTables {
	return &cmdTables{
		sess: sess,
		mcp:  map[string]*cmdEntry{},
		t1:   map[string]*cmdEntry{},
	}
}

// setMCP 换掉 Tier-2 来源（MCP 每次刷新整体重算，这里也就整体换）。键是既有的
// `mcp:<server>:<prompt>` 全名。
func (t *cmdTables) setMCP(cmds map[string]app.CommandHandler, meta map[string]port.CommandInfo) {
	m := make(map[string]*cmdEntry, len(cmds))
	var ord []string
	for _, key := range sortedKeys(cmds) {
		e := &cmdEntry{key: key, ns: "mcp", h: cmds[key]}
		// 键形 `mcp:<server>:<prompt>`：prompt 名里理论上还能有冒号，切三段取余。
		if _, src, bare, ok := splitKey(key); ok {
			e.src, e.bare = src, bare
		} else {
			e.bare = key // 键形不合约定：按整键一个候选，退化但不丢条目
		}
		e.info = cmdInfoWith(meta[key], key)
		m[key] = e
		ord = append(ord, key)
	}
	t.mu.Lock()
	t.mcp, t.mcpOrd = m, ord
	t.mu.Unlock()
	t.flush()
}

// setTierOneEntries 换掉 Tier-1 来源（rebuildTierOneCommands 按当前已启用插件整体重建）。
func (t *cmdTables) setTierOneEntries(entries map[string]*cmdEntry, order []string) {
	t.mu.Lock()
	t.t1, t.t1Ord = entries, order
	t.mu.Unlock()
	t.flush()
}

// flush 合并两份、分配短名并提交给会话。会话还没建好时什么都不做——真正提交会由后一次
// flush 补上（插件启停与 MCP 刷新都是低频的，等一次不亏）。
func (t *cmdTables) flush() {
	s := t.sess()
	if s == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	entries := make([]*cmdEntry, 0, len(t.mcpOrd)+len(t.t1Ord))
	rank := map[*cmdEntry]int{}
	for _, k := range t.mcpOrd {
		rank[t.mcp[k]] = len(entries)
		entries = append(entries, t.mcp[k])
	}
	for _, k := range t.t1Ord {
		rank[t.t1[k]] = len(entries)
		entries = append(entries, t.t1[k])
	}

	// 候选别名 → 提议条目。候选=末段、命名空间段+末段、源名+末段、全名（D358）。
	proposals := make(map[string][]*cmdEntry)
	for _, e := range entries {
		for _, cand := range candidates(e) {
			proposals[cand] = append(proposals[cand], e)
		}
	}
	// 逐候选裁决：撞内置名直接作废（host 赢）；同级多提议按 rank 抢占，败者该级作废、
	// 更高级继续可用——条目本身永不因为撞名而消失。
	builtin := builtinCommandNames()
	out := make(map[string]app.CommandHandler, len(proposals))
	meta := make(map[string]port.CommandInfo, len(proposals))
	for cand, list := range proposals {
		if builtin[cand] {
			continue
		}
		win := list[0]
		for _, e := range list[1:] {
			if rank[e] < rank[win] {
				win = e
			}
		}
		out[cand] = win.h
		meta[cand] = cmdInfoWith(win.info, cand)
	}
	s.SetDynamicCommands(out, meta)
}

// candidates 一个条目的候选别名，信息递增：末段、命名空间段+末段、源名+末段、全名。
func candidates(e *cmdEntry) []string {
	var set []string
	add := func(s string) {
		if s == "" {
			return
		}
		for _, got := range set {
			if got == s {
				return
			}
		}
		set = append(set, s)
	}
	add(e.bare)
	add(e.ns + ":" + e.bare)
	add(e.src + ":" + e.bare)
	add(e.key)
	return set
}

// splitKey 拆 `mcp:<server>:<prompt>` / `plugin:<插件名>:<名>` 键形。
func splitKey(key string) (ns, src, bare string, ok bool) {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// cmdInfoWith 元数据缺省兜底 + Names 按别名收窄（/help 与补全按这条名字展示）。
func cmdInfoWith(info port.CommandInfo, alias string) port.CommandInfo {
	if info.Names == nil {
		info.Names = []string{alias}
		return info
	}
	info.Names = []string{alias}
	return info
}

func sortedKeys(m map[string]app.CommandHandler) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// rebuildTierOneCommands 按「当前处于 Active 且实现了 CommandProvider 的插件」重建 Tier-1
// 命令表。整体重建而不是增量：插件数是个位数量级，重建一次比维护增删账本便宜，也不会
// 出现「停用后残留一条命令」这种账本漂移。
//
// 声明名一律挂到 `plugin:<插件名>:<声明名>` 全名下（D358）：短名与撞名消解统一在 flush
// 的候选裁决里做，这里不再各自为政地查内置表——撞内置名的命令以更高一级别名继续可达。
func (w *wiring) rebuildTierOneCommands() {
	if w.cmdTables == nil || w.plugins1 == nil {
		return
	}
	entries := make(map[string]*cmdEntry)
	var order []string
	for _, rec := range w.plugins1.List() {
		inst, _, ok := w.plugins1.Active(rec.Name)
		if !ok {
			continue
		}
		cp, ok := inst.(v1.CommandProvider)
		if !ok {
			continue
		}
		for _, spec := range cp.Commands() {
			for _, name := range spec.Names {
				if name == "" {
					continue
				}
				key := "plugin:" + rec.Name + ":" + name
				if _, dup := entries[key]; dup {
					continue // 同插件声明重名：先到先得
				}
				entries[key] = &cmdEntry{
					key:  key,
					ns:   "plugin",
					src:  rec.Name,
					bare: name,
					h:    w.tierOneCommandHandler(rec.Name, name),
					info: tierOneCommandInfo(spec, key),
				}
				order = append(order, key)
			}
		}
	}
	w.cmdTables.setTierOneEntries(entries, order)
}

// tierOneCommandHandler 一条 Tier-1 命令的分派闭包。
//
// 每次调用都重新取实例：命令表在启用时建好，而插件可能在两次调用之间被停用又启用（拿到
// 的是新实例）。取到实例后用 Guard 记在途——停用流程会等在途跑完，不会在插件 Shutdown
// 之后还有人调它的方法。
func (w *wiring) tierOneCommandHandler(pluginName, cmdName string) app.CommandHandler {
	return func(ctx context.Context, args []string) (string, error) {
		inst, guard, ok := w.plugins1.Active(pluginName)
		if !ok {
			return "", errors.New(i18n.Tf("plugin.t1.cmd_inactive", "name", pluginName))
		}
		if guard != nil {
			if !guard.Enter() {
				return "", errors.New(i18n.Tf("plugin.t1.cmd_draining", "name", pluginName))
			}
			defer guard.Leave()
		}
		cp, ok := inst.(v1.CommandProvider)
		if !ok {
			return "", errors.New(i18n.Tf("plugin.t1.cmd_unsupported", "name", pluginName))
		}
		return cp.Run(v1SessionCtx(ctx), cmdName, args)
	}
}

// v1SessionCtx 把内核侧的会话身份搬到插件侧（两套 ctx 键不通用，转换只在这一处做）。
func v1SessionCtx(ctx context.Context) context.Context {
	if id, ok := port.SessionIDFrom(ctx); ok {
		return v1.WithSession(ctx, string(id))
	}
	return ctx
}

// tierOneCommandInfo 声明 → 端口形状。文案是插件自己的（不进内核 i18n 表，plugin-guide.md §4）。
func tierOneCommandInfo(spec v1.CommandSpec, name string) port.CommandInfo {
	params := make([]port.CommandParam, 0, len(spec.Params))
	for _, p := range spec.Params {
		params = append(params, port.CommandParam{
			Name:       p.Name,
			Desc:       p.Desc,
			Kind:       port.ParamKind(p.Kind),
			Values:     append([]string(nil), p.Values...),
			ValueName:  p.ValueName,
			Repeatable: p.Repeatable,
		})
	}
	return port.CommandInfo{
		Names:  []string{name},
		Usage:  spec.Usage,
		Desc:   spec.Desc,
		Params: params,
	}
}

// builtinCommandNames 内置命令占用的名字集合（含别名）。动态命令与静态同名时分派不到
// （静态优先），列出去只会让人点到一个跑不到的东西。
func builtinCommandNames() map[string]bool {
	catalog := app.CommandCatalog()
	out := make(map[string]bool, len(catalog))
	for _, ci := range catalog {
		for _, n := range ci.Names {
			out[n] = true
		}
	}
	return out
}
