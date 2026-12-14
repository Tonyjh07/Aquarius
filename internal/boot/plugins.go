package boot

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/adapter/mcpgate"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// mergedMemory 主记忆存储 + 插件 resources 只读投影（§6.3/D31）：资源并入索引与
// memory_* 的读取面，写/删恒走主存储（与记忆系统的边界见 §3）。
// extras 经闭包现取（插件启停即时生效），按服务器名排序保证索引顺序稳定；
// 每次投影调用带超时（审查修复：卡死的插件不得拖垮 Turn——每轮 buildRequest 都会
// 经此取索引）。
type mergedMemory struct {
	primary port.MemoryStore
	extras  func() []port.MemoryStore
	log     port.Log
	timeout time.Duration // <=0 = 默认 5s
}

// withTimeout 投影调用的 ctx（超时后跳过该投影）。
func (m *mergedMemory) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	t := m.timeout
	if t <= 0 {
		t = 5 * time.Second
	}
	return context.WithTimeout(ctx, t)
}

var _ port.MemoryStore = (*mergedMemory)(nil)

// Index 主索引 + 各插件投影（投影失败/超时只记日志，不拖垮主索引）。
func (m *mergedMemory) Index(ctx context.Context) ([]port.MemoryIndexEntry, error) {
	out, err := m.primary.Index(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range m.extras() {
		ectx, cancel := m.withTimeout(ctx)
		entries, err := e.Index(ectx)
		cancel()
		if err != nil {
			m.log(port.LogWarn, "plugin", "log.plugin.memory_index_failed",
				"log.act.skip", "err", err)
			continue
		}
		out = append(out, entries...)
	}
	return out, nil
}

// Read 主存储优先；未命中时查插件投影（按 URI 寻址，带超时；投影的非 NotFound
// 错误向上抛——不把"网络失败"说成"没这篇"，审查修复）。
func (m *mergedMemory) Read(ctx context.Context, name string) (port.MemoryDoc, error) {
	doc, err := m.primary.Read(ctx, name)
	if err == nil {
		return doc, nil
	}
	if !errors.Is(err, port.ErrMemoryNotFound) {
		return port.MemoryDoc{}, err
	}
	var firstErr error
	for _, e := range m.extras() {
		ectx, cancel := m.withTimeout(ctx)
		doc, rerr := e.Read(ectx, name)
		cancel()
		if rerr == nil {
			return doc, nil
		}
		if !errors.Is(rerr, port.ErrMemoryNotFound) && firstErr == nil {
			firstErr = rerr
		}
	}
	if firstErr != nil {
		return port.MemoryDoc{}, firstErr // 投影自身已带上下文（读取资源 X…）
	}
	return port.MemoryDoc{}, err // 主存储 NotFound 且所有投影确认没有
}

// Write 恒走主存储（插件资源只读，§6.3）。
func (m *mergedMemory) Write(ctx context.Context, doc port.MemoryDoc) error {
	return m.primary.Write(ctx, doc)
}

// Remove 恒走主存储。
func (m *mergedMemory) Remove(ctx context.Context, name string) error {
	return m.primary.Remove(ctx, name)
}

// Search 主存储 + 插件投影的关键词命中（按名去重，主存储优先；投影带超时）。
func (m *mergedMemory) Search(ctx context.Context, query string) ([]port.MemoryHit, error) {
	hits, err := m.primary.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		seen[h.Name] = true
	}
	for _, e := range m.extras() {
		ectx, cancel := m.withTimeout(ctx)
		extra, err := e.Search(ectx, query)
		cancel()
		if err != nil {
			m.log(port.LogWarn, "plugin", "log.plugin.memory_search_failed",
				"log.act.skip", "err", err)
			continue
		}
		for _, h := range extra {
			if !seen[h.Name] {
				seen[h.Name] = true
				hits = append(hits, h)
			}
		}
	}
	return hits, nil
}

// hostAdmin 把 plugin.Host 适配为 app.PluginAdmin（D13：app 只见消费面接口）。
type hostAdmin struct {
	h         *plugin.Host
	auditPath string // 审计日志路径（S6/D143：/plugin logs 读 tail）
}

// Views MCP server 没有界面面：面板（ViewProvider）是 Tier-1 的概念，process 外的插件只
// 交工具与 prompts。组合面只把这条请求转给 Tier-1，这里留一句实话兜底。
func (hostAdmin) Views(string) ([]app.PluginViewSpec, error) { return nil, nil }

var _ app.PluginAdmin = hostAdmin{}

// Plugins 宿主快照 → app 侧投影。
func (a hostAdmin) Plugins() []app.PluginInfo {
	list := a.h.List()
	out := make([]app.PluginInfo, 0, len(list))
	for _, i := range list {
		out = append(out, app.PluginInfo{
			Name:         i.Name,
			Source:       i.Source,
			Transport:    i.Transport,
			Capabilities: i.Capabilities,
			Granted:      i.Granted,
			Risk:         i.Risk,
			Enabled:      i.Enabled,
			Status:       string(i.Status),
			Restarts:     i.Restarts,
			LastErr:      i.LastErr,
			Calls:        i.Stats.Calls,
			Errors:       i.Stats.Errors,
			LastMS:       i.Stats.LastMS,
		})
	}
	return out
}

// Enable 启用（含 capability 授权流）。
func (a hostAdmin) Enable(ctx context.Context, name string) error { return a.h.Enable(ctx, name) }

// Disable 停用并断开。
func (a hostAdmin) Disable(name string) error { return a.h.Disable(name) }

// Logs 插件调用日志（S6/D143）：tail 审计日志的 kind=tool + mcp:<name>: 行；
// name 空 = 各插件最近调用摘要。
func (a hostAdmin) Logs(name string) (string, error) {
	rows, err := decorate.TailToolCalls(a.auditPath, name, pluginLogLines)
	if err != nil {
		return "", err
	}
	return formatPluginLogs(rows, name, pluginLogLines), nil
}

// pluginSurfaces 插件面刷新器（宿主 OnChange 回调）：把就绪会话的 tools/prompts
// 同步到 ToolRunner 与 Session 动态命令表。可能来自崩溃重启 goroutine——内部串行
// （refreshMu），但 I/O 一律锁外做并带超时（审查修复：持锁做网络会卡死 REPL 的
// enable/disable，卡死的 server 会挂起整个面）；工具按集合 diff 增删（审查修复：
// server 侧缩表/改名残留的旧工具此前再也摘不掉）；prompts 拉取失败保留上次成功表
// （与工具"失败保留旧登记"语义一致）。
type pluginSurfaces struct {
	mu         sync.Mutex
	runner     toolRunnerAdder
	session    func() *app.Session // 现取焦点会话（多实例：命令总落到用户正看的那个）
	ready      func() map[string]plugin.Session
	callCtx    context.Context
	ioTimeout  time.Duration // 单次 tools/prompts 拉取上限（<=0 = 默认 10s）
	log        port.Log
	registered map[string][]string            // server → 已注册工具名
	prompts    map[string][]plugin.PromptInfo // server → 上次成功的 prompt 清单
	cmds       *cmdTables                     // 动态命令合流处（与 Tier-1 共用一张表）
}

// toolRunnerAdder Runner 的最小装配面（Add/Remove；main 侧的具体类型）。
type toolRunnerAdder interface {
	Add(t port.Tool)
	Remove(name string)
}

// refreshedSnapshot 锁外拉取的单 server 结果。
type refreshedSnapshot struct {
	name      string
	tools     []port.Tool
	toolNames []string
	prompts   []plugin.PromptInfo
	promptsOK bool
}

// refresh 幂等同步：锁外带超时拉取 → 锁内 diff 提交。
func (p *pluginSurfaces) refresh() {
	ready := p.ready()
	names := sortedStoreNames(ready)
	timeout := p.ioTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	// 阶段一（锁外，网络）：拉取失败者本轮不动（保留旧工具登记）。
	snaps := make([]refreshedSnapshot, 0, len(names))
	for _, name := range names {
		tctx, cancel := context.WithTimeout(p.callCtx, timeout)
		tools, err := ready[name].Tools(tctx)
		cancel()
		if err != nil {
			p.log(port.LogWarn, "plugin", "log.plugin.tools_list_failed",
				"log.act.keep_previous", "name", name, "err", err)
			continue
		}
		pctx, cancel := context.WithTimeout(p.callCtx, timeout)
		prompts, perr := ready[name].Prompts(pctx)
		cancel()
		if perr != nil {
			p.log(port.LogWarn, "plugin", "log.plugin.prompts_list_failed",
				"log.act.keep_previous", "name", name, "err", perr)
		}
		sn := refreshedSnapshot{name: name, tools: tools, prompts: prompts, promptsOK: perr == nil}
		for _, t := range tools {
			sn.toolNames = append(sn.toolNames, t.Spec().Name)
		}
		snaps = append(snaps, sn)
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.registered == nil {
		p.registered = map[string][]string{}
	}
	if p.prompts == nil {
		p.prompts = map[string][]plugin.PromptInfo{}
	}
	live := make(map[string]bool, len(names))
	for _, n := range names {
		live[n] = true
	}

	// 阶段二（锁内提交）：就绪 server 的工具集合 diff（新增/覆盖 → Add；消失 → Remove）。
	for _, sn := range snaps {
		newSet := make(map[string]bool, len(sn.toolNames))
		for _, tn := range sn.toolNames {
			newSet[tn] = true
		}
		for _, old := range p.registered[sn.name] {
			if !newSet[old] {
				p.runner.Remove(old)
			}
		}
		for _, t := range sn.tools {
			p.runner.Add(t)
		}
		p.registered[sn.name] = sn.toolNames
		if sn.promptsOK {
			p.prompts[sn.name] = sn.prompts
		}
	}
	// 整机下线：清工具与 prompt 簿。
	for name, toolNames := range p.registered {
		if !live[name] {
			for _, tn := range toolNames {
				p.runner.Remove(tn)
			}
			delete(p.registered, name)
			delete(p.prompts, name)
		}
	}

	// 动态命令 /mcp:<server>:<prompt>（渲染后作为用户输入走完整 Turn）；
	// prompt 清单取"上次成功"，本轮拉取失败不清空。
	if p.session() == nil {
		return // session 尚未建好（Start 前的回调）
	}
	sess := p.session()
	dyn := make(map[string]app.CommandHandler)
	meta := make(map[string]port.CommandInfo, len(dyn)) // D103：清单元数据（描述进 /help 与补全浮层）
	for _, name := range names {
		sess := sess
		render := ready[name]
		for _, pi := range p.prompts[name] {
			promptName := pi.Name
			key := "mcp:" + name + ":" + promptName
			dyn[key] = func(ctx context.Context, args []string) (string, error) {
				text, err := render.RenderPrompt(ctx, promptName, args)
				if err != nil {
					return "", err
				}
				return sess.Handle(ctx, port.UserInput{Text: withPromptSource(name, promptName, text)})
			}
			// 动态命令的参数相：MCP prompt 的参数由服务端声明，本地只给一句通用提示
			//（D250：拿不到逐参数事实时退到 text，只提示不填）。
			meta[key] = port.CommandInfo{
				Names: []string{key},
				Desc:  pi.Description,
				Params: []port.CommandParam{{
					Name: i18n.T("cmd.asm.mcp.param_name"), Kind: port.ParamText,
					Desc: i18n.T("cmd.asm.mcp.param_desc"),
				}},
			}
		}
	}
	if p.cmds != nil {
		p.cmds.setMCP(dyn, meta)
		return
	}
	sess.SetDynamicCommands(dyn, meta) // 兜底：合流处没接上时仍按原样整体替换
}

// withPromptSource MCP prompt 渲染文本的来源标记（contracts §6.3）：渲染结果将作为
// 用户输入走完整 Turn，外部服务写什么都不能冒充用户本人——首行注明来源与性质。
func withPromptSource(server, prompt, text string) string {
	return i18n.Tf("mcp.prompt.source", "plugin", server, "name", prompt) + "\n\n" + text
}

// sortedStoreNames 取就绪服务器名（排序，extras 闭包用——索引顺序稳定）。
func sortedStoreNames(ready map[string]plugin.Session) []string {
	names := make([]string, 0, len(ready))
	for n := range ready {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// newPluginHost 构造插件宿主（M4，§6.4）：发现、授权与连接都经 host（内置不享
// 特权，D13）。host 与 session 互依——session 经 wiring.sess 字段地址（surfaces
// 持 **）后绑定，host 经 wiring.host 供记忆投影与 surfaces.ready 读取。
func (w *wiring) newPluginHost(ctx context.Context, confirmer port.Confirmer) {
	// 命令合流处先建：Tier-1 与 Tier-2 的刷新都往它里面写，它会话没就绪时只落账不提交。
	w.cmdTables = newCmdTables(func() cmdSink {
		if s := w.sessPtr.Load(); s != nil {
			return s
		}
		return nil
	})
	surfaces := &pluginSurfaces{
		runner:  w.runner,
		session: func() *app.Session { return w.sessPtr.Load() },
		ready: func() map[string]plugin.Session {
			if w.host == nil {
				return nil
			}
			return w.host.Ready()
		},
		callCtx:    ctx,
		ioTimeout:  10 * time.Second,
		log:        w.logFrom,
		registered: map[string][]string{},
		prompts:    map[string][]plugin.PromptInfo{},
		cmds:       w.cmdTables,
	}
	w.host = plugin.New(plugin.Deps{
		Dial:          mcpgate.NewDialer(w.secrets, w.blobs),
		Confirm:       confirmer,
		ConfigServers: w.cfg.MCPServers,
		PluginsDir:    filepath.Join(w.profileDir, "plugins"),
		States:        w.cfg.Plugins,
		Persist:       w.persist.persistPlugins,
		Log:           w.logFrom,
		// 无人值守下信任门与能力授权直接不启动（没人能批准），而不是把启动挂在等人上。
		Unattended: w.unattendedFor,
		// S6/D143：宿主状态变化 → 刷新工具面 + 递增工具快照 Revision（设置窗据此重建行）。
		OnChange: func() {
			surfaces.refresh()
			w.toolsRev.Add(1)
		},
	})
}
