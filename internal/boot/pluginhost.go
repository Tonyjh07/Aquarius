package boot

// pluginhost.go Tier-1 插件在装配根的接线（plugin-guide.md §5/§10）：私有目录、Host 与
// 注册表。转换与状态机在 adapter/plugingo 与 plugin/tierone，这里只回答「目录在哪、
// 语言是哪一种、谁来接」——与别的适配器一样，接线在 cmd。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/plugingo"
	"github.com/Tonyjh07/Aquarius/internal/adapter/yaeplug"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// pluginDataDir 插件的持久目录。故意不与 Tier-2 的 `plugins/<name>/` 同层：那个目录装的是
// 用户丢进来的声明（`plugin.json`），删声明是「不用这个 server 了」；数据是插件自己的库，
// 两者混在一处会让人以为删声明就该连数据一起删。
func pluginDataDir(profileDir, name string) string {
	return filepath.Join(profileDir, "plugin-data", name)
}

// pluginWorkDir 插件的临时目录。每次新建实例前清空：清「上一次进程留下的中间产物」比在
// 关机时清可靠——崩溃退出没有关机钩子，启动时清是唯一不依赖退出路径的做法。目录在 profile
// 下，由内核独占，删它不会碰到用户文件。
func (w *wiring) pluginWorkDir(name string) (string, error) {
	dir := filepath.Join(w.profileDir, "plugin-tmp", name)
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o755)
}

// pluginRegistry 现取 Tier-1 注册表。UI 与 TUI 都在插件宿主之前构造，交给它们的
// 只能是这个函数：把 w.plugins1 的值拷进 Options 会拷到 nil（面板与设置页永远为空）。
func (w *wiring) pluginRegistry() *tierone.Registry { return w.plugins1 }

// pluginsDir Tier-3 动态插件的扫描根（<profile>/plugins）：与 Tier-2 同一个目录，
// 靠清单有没有 entry 段分家（dynamic-plugin-design.md §6）。
func (w *wiring) pluginsDir() string {
	return filepath.Join(w.profileDir, "plugins")
}

// assembleTierOne 造 Tier-1 注册表并跑启动校验（§7 第 2 条）。禁用状态的插件不产生副作用：
// 这里只校验清单，实例在 enable 时才造。
func (w *wiring) assembleTierOne(confirmer port.Confirmer, builtin []port.Tool) {
	w.plugins1 = tierone.New(tierone.Options{
		// 外部插件只从这一处进来（main 的 pluginext.go 经 Opts 传入）：默认构建为空，
		// 验收构建由 -overlay 换成带插件的实现。装配根不认识任何具体插件。
		Factories: w.extFactories,
		NewHost:   w.pluginHostFor(confirmer),
		Taken:     w.takenNames(builtin),
		Log:       w.logFrom,
	})
	// Tier-3 动态插件：目录扫描 → 逐个解释装载 → 运行期注册进同一张注册表。
	// 启停、写回 config、管理面、记忆独占全部复用 Tier-1 既有路径（D357）。
	w.registerDynamicPlugins()
}

// registerDynamicPlugins 启动期装载 <profile>/plugins 下的动态插件并注册。装载失败
// 只记一行（yaeplug.Load 内置日志），不影响其他插件（软启动）；注册进来的条目停在
// Stopped，启停由 startTierOne 按 config 恢复。
func (w *wiring) registerDynamicPlugins() {
	for _, p := range yaeplug.Load(yaeplug.Options{Dir: w.pluginsDir(), Log: w.logFrom}) {
		if p.Factory == nil {
			continue // 拒载条目没有工厂可注册；报因已记日志（/plugin 重扫时可见）
		}
		if err := w.plugins1.Register(p.Factory); err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t3_refused",
				"log.act.skip", "name", p.Name, "err", err)
		}
	}
}

// pluginHostFor 造 Host 的工厂：每个插件一份目录、一次语言快照（D341）。
//
// 目录建不出来时给空串而不是让 Create 失败——插件契约里空串就是「宿主没给持久目录，
// 自己降级成不留存」。为一个创建不出来的目录把整个插件拒载，代价比降级大。
func (w *wiring) pluginHostFor(confirmer port.Confirmer) func(v1.Manifest) v1.Host {
	locale := string(w.lang)
	return func(m v1.Manifest) v1.Host {
		name := m.Name
		data := pluginDataDir(w.profileDir, name)
		if err := os.MkdirAll(data, 0o755); err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t1_dir_failed",
				"log.act.degraded_no_persist", "name", name, "dir", data, "err", err)
			data = ""
		}
		work, err := w.pluginWorkDir(name)
		if err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t1_dir_failed",
				"log.act.degraded_no_persist", "name", name, "dir", work, "err", err)
			work = ""
		}
		opts := plugingo.HostOptions{
			Plugin:    name,
			Log:       w.logFrom,
			Secrets:   w.secrets,
			Blobs:     w.blobs,
			DataDir:   data,
			WorkDir:   work,
			Locale:    locale,
			Confirmer: confirmer,
			// D352：环境快照按需现取（方法值绑定 w，读的是当时的 w.ui 与主题）。
			Environ: w.uiEnvironment,
		}
		// 迁移素材只给记忆插件（D337 决策 5）：它是内置记忆的交接面，别的插件没有理由读它。
		// 判据用清单快照而不是反查注册表：此刻注册表正锁在 enable 里（见 Options.NewHost）。
		if hasPort(m.Provides, tierone.PortMemory) {
			opts.LegacyMemory = w.legacyMemorySnapshot
		}
		return plugingo.NewHost(opts)
	}
}

// legacyMemorySnapshot 内置记忆的一次性只读快照：全局一篇 + 每个有内容的会话各一篇。
// 只读不搬——搬不搬、搬之前要不要确认，由插件自己决定（D337 决策 5）。
//
// 单篇读失败就跳过：迁移是一次性动作，为一篇坏文件让整次迁移失败，用户得不到任何东西。
func (w *wiring) legacyMemorySnapshot(ctx context.Context) (v1.LegacyMemorySnapshot, error) {
	var snap v1.LegacyMemorySnapshot
	if w.mem == nil {
		return snap, nil
	}
	if doc, err := w.mem.Read(ctx, port.GlobalMemoryDoc); err == nil {
		snap.Global = v1.LegacyGlobalMemory{Name: port.GlobalMemoryDoc, Content: doc.Content}
	} else if !errors.Is(err, port.ErrMemoryNotFound) {
		return snap, err
	}
	entries, err := w.mem.Index(ctx)
	if err != nil {
		return snap, err
	}
	for _, e := range entries {
		sid, ok := strings.CutSuffix(e.Name, port.SessionMemorySuffix)
		if !ok {
			continue // 只认会话记忆文档（全局已在上面读过）
		}
		doc, err := w.mem.Read(ctx, e.Name)
		if err != nil || strings.TrimSpace(doc.Content) == "" {
			continue
		}
		snap.Sessions = append(snap.Sessions, v1.LegacySessionMemory{Name: e.Name, Session: sid, Content: doc.Content})
	}
	sort.Slice(snap.Sessions, func(i, j int) bool { return snap.Sessions[i].Session < snap.Sessions[j].Session })
	return snap, nil
}

// takenNames 名字占用判定（§7 第 2 条）：内置工具与 config 里的 MCP server 名都算。
// 目录发现来的 server 启动时才扫，这里查不到——它们与 Tier-1 撞名由注册表启用时的
// 同一份判定兜住，不在这里抢跑。
func (w *wiring) takenNames(builtin []port.Tool) func(string) bool {
	names := make(map[string]bool, len(builtin))
	for _, t := range builtin {
		names[t.Spec().Name] = true
	}
	return func(name string) bool {
		if names[name] {
			return true
		}
		_, ok := w.cfg.MCPServers[name]
		return ok
	}
}

// closeTierOne 关停全部 Tier-1 插件（§7 第 5 条）。注册表为 nil 时什么也不做：装配失败
// 的路径上也要能安全 defer。
func (w *wiring) closeTierOne() {
	// 插件都关了，命令表也要空：留下一条指向已停用插件的名字，用户点到只会得到报错。
	if w.cmdTables != nil {
		w.cmdTables.setTierOneEntries(nil, nil)
	}
	if w.plugins1 == nil {
		return
	}
	if err := w.plugins1.Close(context.Background()); err != nil {
		w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t1_shutdown_failed",
			"log.act.continue", "err", err)
	}
}

// ---------- /plugin 操作面（§7「操作面」） ----------

// tierOneAdmin 把 Tier-1 注册表投影成 /plugin 的消费面（与 Tier-2 的 hostAdmin 同一份
// 接口，由 pluginAdminAll 合并）。启停立即生效、不重启——状态机与工具源都在进程内。
type tierOneAdmin struct{ w *wiring }

var (
	_ app.PluginAdmin   = tierOneAdmin{}
	_ uiapi.PluginAdmin = tierOneAdmin{}
)

// Plugins 注册表快照 → app 投影。编译期插件 Source 用 binary 表示「编译进二进制」；
// 动态插件（运行期注册，D357）用 plugins/dynamic——与 Tier-2 的 config 声明来源区分开。
func (a tierOneAdmin) Plugins() []app.PluginInfo {
	if a.w.plugins1 == nil {
		return nil
	}
	recs := a.w.plugins1.List()
	out := make([]app.PluginInfo, 0, len(recs))
	for _, r := range recs {
		pi := app.PluginInfo{
			Name:      r.Name,
			Transport: "in-process",
			Provides:  r.Provides,
			Enabled:   r.State == tierone.StateActive,
			Status:    r.State.String(),
		}
		if r.Dynamic {
			pi.Source = "plugins"
			pi.Transport = "dynamic"
		} else {
			pi.Source = "binary"
		}
		if r.Err != nil {
			pi.LastErr = r.Err.Error()
		}
		out = append(out, pi)
	}
	return out
}

// Snapshot 设置窗插件页的清单（uiapi.PluginAdmin）。与 Plugins 是同一份快照的两种投影：
// app 那边给命令面用（Source/Transport 字段），界面这边只关心名字、状态与开关。
func (a tierOneAdmin) Snapshot() []uiapi.PluginState {
	reg := a.w.pluginRegistry()
	if reg == nil {
		return nil
	}
	recs := reg.List()
	out := make([]uiapi.PluginState, 0, len(recs))
	for _, r := range recs {
		st := uiapi.PluginState{
			Name:     r.Name,
			State:    r.State.String(),
			Enabled:  r.State == tierone.StateActive,
			Provides: append([]string(nil), r.Provides...),
		}
		if r.Err != nil {
			st.Err = r.Err.Error()
		}
		out = append(out, st)
	}
	return out
}

// SetEnabled 设置窗的开关（用户动作 → 写回 config，重启后保持）。
func (a tierOneAdmin) SetEnabled(name string, on bool) error {
	if a.w == nil || a.w.pluginRegistry() == nil {
		return errors.New(i18n.T("plugin.t1.unwired"))
	}
	return a.w.setTierOne(context.Background(), name, on, true)
}

// Enable 启用并把工具源挂进 Runner（§7 第 3 条：工具源在 Active 之后挂）。
func (a tierOneAdmin) Enable(ctx context.Context, name string) error {
	return a.w.setTierOne(ctx, name, true, true)
}

// Disable 停用：先摘工具源再停实例，与启用的顺序相反。摘源之后新调用进不来，在途调用
// 由注册表的 Draining 等它跑完（§7 第 4 条）。
func (a tierOneAdmin) Disable(name string) error {
	return a.w.setTierOne(context.Background(), name, false, true)
}

// Views 某个插件声明的面板（D346）。只认已启用的实例——停用的插件没有实例可以问，而
// 「声明在手但打不开」对用户毫无用处，不如直接报「没启用」。
func (a tierOneAdmin) Views(name string) ([]app.PluginViewSpec, error) {
	if a.w.plugins1 == nil {
		return nil, errors.New(i18n.T("plugin.t1.unwired"))
	}
	if _, ok := a.w.plugins1.Record(name); !ok {
		return nil, errors.New(i18n.Tf("plugin.t1.not_found", "name", name))
	}
	inst, _, active := a.w.plugins1.Active(name)
	if !active {
		return nil, errors.New(i18n.Tf("plugin.t1.view_inactive", "name", name))
	}
	vp, ok := inst.(v1.ViewProvider)
	if !ok {
		return nil, nil
	}
	specs := vp.Views()
	out := make([]app.PluginViewSpec, 0, len(specs))
	for _, v := range specs {
		out = append(out, app.PluginViewSpec{Plugin: name, ID: v.ID, Title: v.Title})
	}
	return out, nil
}

// Logs Tier-1 的调用台账还没接：工具调用记在审计日志的工具名下，而插件可以任意命名工具，
// 从名字反查不到所属插件。给一句实话，不去猜。
func (a tierOneAdmin) Logs(string) (string, error) {
	return i18n.T("plugin.t1.logs_note"), nil
}

// Reload 重扫动态插件目录（/plugin reload，dynamic-plugin-design.md §7.2）。返回给
// 用户看的摘要行；编译期插件不参与。
func (a tierOneAdmin) Reload(ctx context.Context) (string, error) {
	if a.w.plugins1 == nil {
		return "", errors.New(i18n.T("plugin.t1.unwired"))
	}
	return a.w.reloadTierOne(ctx)
}

// has 名字是否属于 Tier-1：组合面据此决定把请求交给哪一边。
func (a tierOneAdmin) has(name string) bool {
	if a.w.plugins1 == nil {
		return false
	}
	_, ok := a.w.plugins1.Record(name)
	return ok
}

// pluginAdminAll /plugin 的组合面：编译进二进制的插件与 MCP server 共用一条命令，
// 用户不需要知道两套生命周期在内部是两套机制。
type pluginAdminAll struct {
	mcp hostAdmin
	t1  tierOneAdmin
}

var _ app.PluginAdmin = pluginAdminAll{}

func (a pluginAdminAll) Plugins() []app.PluginInfo {
	return append(a.mcp.Plugins(), a.t1.Plugins()...)
}

func (a pluginAdminAll) Enable(ctx context.Context, name string) error {
	if a.t1.has(name) {
		return a.t1.Enable(ctx, name)
	}
	return a.mcp.Enable(ctx, name)
}

func (a pluginAdminAll) Disable(name string) error {
	if a.t1.has(name) {
		return a.t1.Disable(name)
	}
	return a.mcp.Disable(name)
}

func (a pluginAdminAll) Logs(name string) (string, error) {
	if a.t1.has(name) {
		return a.t1.Logs(name)
	}
	return a.mcp.Logs(name)
}

// Views 面板只有 Tier-1 有（MCP server 没有界面面），所以这里不给 mcp 留分支：名字不
// 属于 Tier-1 就是「没有这个插件」。
func (a pluginAdminAll) Views(name string) ([]app.PluginViewSpec, error) {
	return a.t1.Views(name)
}

// Reload 重扫动态插件（Tier-3 语义，D357）。MCP 声明来自 config 与目录扫描（D31），
// 改声明走重启，没有运行期重载，这里只有 Tier-1 一侧。
func (a pluginAdminAll) Reload(ctx context.Context) (string, error) {
	return a.t1.Reload(ctx)
}

// setTierOne 启停的唯一入口（命令面与启动期共用）。persist 区分两种来源：用户操作要写回
// config，启动期恢复不写——否则一次启动失败会把用户的启用意图改成停用。
func (w *wiring) setTierOne(ctx context.Context, name string, on, persist bool) error {
	if w.plugins1 == nil {
		return errors.New(i18n.T("plugin.t1.unwired"))
	}
	// 声明了 provides: memory 的插件要进选择器、并在选中时接管注入面（D372）。判断看清单
	// 而不是实例：启停的早期步骤还没有实例。
	memPlugin := w.memRoute != nil && w.providesMemory(name)
	if on {
		if err := w.plugins1.SetEnabled(ctx, name, true); err != nil {
			return err
		}
		w.attachToolSet(name)
		if memPlugin {
			w.takeMemory(name)
			w.syncMemorySurfaces()
		}
		// 六个供给面的消费挂载（D356）：逐面独立，单面失败只 warn。
		w.attachPluginPorts(ctx, name)
	} else {
		w.detachToolSet(name)
		// 先摘消费面再停实例：适配器还会调实例方法，停了之后再摘等于对着已停实例发调用。
		w.detachPluginPorts(name)
		if err := w.plugins1.SetEnabled(ctx, name, false); err != nil {
			return err
		}
		// 面板跟着走（plugin-guide.md §6）：留着上一帧等于让用户对着一个已经死掉的
		// 插件的界面点按钮。关窗失败不影响停用——那是界面层的事，记不记都在日志里。
		if w.ui != nil {
			_ = w.ui.Emit(ctx, port.CloseViewEvent{Plugin: name})
		}
		if memPlugin { // 停用之后再摘登记：先让插件的 Recall 彻底退出
			w.releaseMemory(name)
			w.syncMemorySurfaces()
		}
	}
	// 命令面跟着启停走：整体按当前 Active 集合重建（工具源是增删式，命令表只能整换）。
	w.rebuildTierOneCommands()
	if !persist {
		return nil
	}
	if err := w.persist.persistPluginEnabled(name, on); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("plugin.t1.persist_failed"), err)
	}
	// 内存态 config 同步（reload 的恢复启停读的是它，磁盘与内存不一致会按旧值回退）。
	if w.cfg != nil {
		if w.cfg.Plugins == nil {
			w.cfg.Plugins = map[string]plugin.State{}
		}
		st := w.cfg.Plugins[name]
		st.Enabled = &on
		w.cfg.Plugins[name] = st
	}
	return nil
}

// reloadTierOne /plugin reload 的编排（dynamic-plugin-design.md §7.2）：重扫目录，
// 目录还在的动态插件换装（tierone.Swap）、目录删了的摘条目（tierone.Unregister）、
// 新目录注册（tierone.Register）；之后全部动态插件按 config 恢复启停（persist=false，
// 与启动扫描同一语义）。编译期插件不参与。返回给用户看的摘要行。
func (w *wiring) reloadTierOne(ctx context.Context) (string, error) {
	loaded := yaeplug.Load(yaeplug.Options{Dir: w.pluginsDir(), Log: w.logFrom})
	fresh := make(map[string]bool, len(loaded))
	for _, p := range loaded {
		fresh[p.Name] = true
	}
	// 目录已删除的动态插件：先经启停路径摘净挂载面（工具源、消费面、命令表），再摘条目。
	for _, rec := range w.plugins1.List() {
		if !rec.Dynamic || fresh[rec.Name] {
			continue
		}
		if rec.State == tierone.StateActive {
			if err := w.setTierOne(ctx, rec.Name, false, false); err != nil {
				w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t3_refused",
					"log.act.continue", "name", rec.Name, "err", err)
			}
		}
		if err := w.plugins1.Unregister(ctx, rec.Name); err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t3_refused",
				"log.act.continue", "name", rec.Name, "err", err)
		}
	}
	// 目录还在的：活实例先停（挂载面同上摘净），换装或新注册。拒载条目（p.Err）没有
	// 工厂可进注册表，报因已由装载器记日志，这里跳过。
	var swapped, added int
	for _, p := range loaded {
		if p.Factory == nil {
			continue
		}
		rec, exists := w.plugins1.Record(p.Name)
		if exists && rec.Dynamic && rec.State == tierone.StateActive {
			if err := w.setTierOne(ctx, p.Name, false, false); err != nil {
				w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t3_refused",
					"log.act.continue", "name", p.Name, "err", err)
			}
		}
		var err error
		if exists && rec.Dynamic {
			err = w.plugins1.Swap(ctx, p.Factory)
			swapped++
		} else {
			err = w.plugins1.Register(p.Factory)
			added++
		}
		if err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t3_refused",
				"log.act.skip", "name", p.Name, "err", err)
		}
	}
	// 按 config 恢复启停。摘除与换装之后的条目都是 Stopped，可启用者回到 config 态。
	var restored int
	for _, rec := range w.plugins1.List() {
		if !rec.Dynamic || rec.Err != nil || !w.cfg.Plugins[rec.Name].IsEnabled() {
			continue
		}
		if err := w.setTierOne(ctx, rec.Name, true, false); err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t1_refused",
				"log.act.plugin_off", "name", rec.Name, "err", err)
			continue
		}
		restored++
	}
	return i18n.Tf("plugin.reload.done", "added", strconv.Itoa(added),
		"swapped", strconv.Itoa(swapped), "restored", strconv.Itoa(restored)), nil
}

// hasPort 清单里是否声明了某个供给面。
func hasPort(provides []string, want string) bool {
	for _, p := range provides {
		if p == want {
			return true
		}
	}
	return false
}

// providesMemory 清单里是否声明了记忆供给面。
func (w *wiring) providesMemory(name string) bool {
	if w.plugins1 == nil {
		return false
	}
	rec, ok := w.plugins1.Record(name)
	if !ok {
		return false
	}
	return hasPort(rec.Provides, tierone.PortMemory)
}

// takeMemory 插件起来之后登记进记忆选择器（D372）：注册 ≠ 选中，它只是进了候选。
// 实例必须实现 Memory——`provides` 自检已经在启用时拦过这一类，这里拿不到就是没得接。
func (w *wiring) takeMemory(name string) {
	inst, _, ok := w.plugins1.Active(name)
	if !ok {
		return
	}
	m, ok := inst.(v1.Memory)
	if !ok {
		return
	}
	w.memRoute.Register(name, plugingo.NewMemory(m))
	w.note(logging.LevelInfo, logging.Plugin, "log.plugin.t1_memory_registered",
		"log.act.ready", "name", name)
}

// releaseMemory 插件停用后从选择器摘掉。若它正是用户选中的那个，把选择写回内置——
// 但只在**用户主动停用**这条路径上写（D372 决策 5）：写回等于告诉配置「你不再选它了」，
// 只有用户的动作能这么说；插件崩溃或启动失败不写。
func (w *wiring) releaseMemory(name string) {
	w.memRoute.Unregister(name)
	if w.memRoute.Selected() != memorySourcePlugin+name {
		return
	}
	w.memRoute.SetSource(memorySourceBuiltin)
	if err := w.persist.persistMemorySource(memorySourceBuiltin); err != nil {
		w.note(logging.LevelWarn, logging.Plugin, "log.plugin.memory_source_unsaved",
			"log.act.continue", "err", err)
	}
	if w.cfg != nil {
		builtin := memorySourceBuiltin
		w.cfg.Memory.Source = &builtin
	}
}

// applyDisabled 把「用户禁用集 ∪ 记忆接管集」推给 Runner。接管集不进 disabledHolder：
// 那一份会写回 config 的 tools.disabled，用户没关过的工具不该出现在他的配置里。
func (w *wiring) applyDisabled() {
	if w.runner == nil || w.disabledTools == nil {
		return
	}
	set := w.disabledTools.snapshot()
	if w.memRoute != nil && !w.memRoute.BuiltinAnswering() {
		for _, n := range memoryToolNames {
			set[n] = true
		}
	}
	w.runner.SetDisabled(set)
}

// syncMemorySurfaces 内置记忆面的可见性跟随接管状态（D337 决策 3）：接管期间四工具从
// 模型面消失、/memory 从命令清单与分派里消失。记忆交还后原样回来，不需要重启。
func (w *wiring) syncMemorySurfaces() {
	w.applyDisabled()
	var hidden []string
	// 只藏 /memory 编辑器：关闭模型面（off）时用户的整理入口要留着（D372 决策 4）。
	if w.memRoute != nil && w.memRoute.EditorHidden() {
		hidden = []string{"memory"}
	}
	// 交给外壳：它替每一个活着的会话换（新建的会话也按这份设，否则 /new 之后
	// 刚藏起来的命令又回来了）。
	if h := w.sessHostPtr.Load(); h != nil {
		h.setHidden(hidden)
	}
	w.toolsRev.Add(1)
}

// isMemoryTool 是否是内置记忆工具（接管期间要退出、且名字要让给插件的那四个）。
func isMemoryTool(name string) bool {
	for _, n := range memoryToolNames {
		if n == name {
			return true
		}
	}
	return false
}

// attachToolSet 把插件的工具面接成工具源（D340）：清单按轮问、按会话解析，所以挂的是源
// 而不是一次性注册的条目。声明了 tool 但实例没实现的情况在启用自检里已被拒载，这里不再
// 报错——拿不到 ToolProvider 就只是没有工具面。
func (w *wiring) attachToolSet(name string) {
	inst, _, ok := w.plugins1.Active(name)
	if !ok {
		return
	}
	tp, ok := inst.(v1.ToolProvider)
	if !ok {
		return
	}
	if w.pluginSets == nil {
		w.pluginSets = make(map[string]*plugingo.ToolSet, 1)
	}
	if _, dup := w.pluginSets[name]; dup {
		return
	}
	set := plugingo.NewToolSet(name, tp)
	// 非选中记忆插件的 `memory_*` 从模型面过滤（D372 决策 3）：按名字前缀过滤而不是整台摘掉
	// ——记忆插件若还带别的工具，那些照常可用。过滤器每轮取清单时现问，切换选中即时生效。
	set.SetFilter(func(bare string) bool {
		return w.memRoute == nil || w.memRoute.PluginToolVisible(name, bare)
	})
	w.pluginSets[name] = set
	w.runner.AddSet(set)
}

// detachToolSet 摘掉工具源（幂等）。
func (w *wiring) detachToolSet(name string) {
	set, ok := w.pluginSets[name]
	if !ok {
		return
	}
	w.runner.RemoveSet(set)
	delete(w.pluginSets, name)
}

// startTierOne 启动期按 config 恢复启停（键缺失 = 启用，与 Tier-2 的 D31 语义一致）。
// 单插件失败只记一行、继续下一个：软启动规则。
func (w *wiring) startTierOne(ctx context.Context) {
	if w.plugins1 == nil {
		return
	}
	for _, rec := range w.plugins1.List() {
		if rec.Err != nil || !w.cfg.Plugins[rec.Name].IsEnabled() {
			continue
		}
		if err := w.setTierOne(ctx, rec.Name, true, false); err != nil {
			w.note(logging.LevelWarn, logging.Plugin, "log.plugin.t1_refused",
				"log.act.plugin_off", "name", rec.Name, "err", err)
		}
	}
}
