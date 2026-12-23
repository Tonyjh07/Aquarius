package tierone

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// defaultDrainTimeout 停用时等在途调用的默认上限（§7 第 4 条「内核限时」）。
const defaultDrainTimeout = 10 * time.Second

// Options 注册表的装配参数。
type Options struct {
	// Factories 编译进二进制的插件入口（main 显式列出，§7「注册表归宿主」）。
	Factories []v1.Factory
	// NewHost 造一个插件实例的 Host，参数是注册表手里的清单快照。传清单而不只传名字：
	// Host 的构造有时要看声明（记忆插件才拿得到迁移素材），而此刻注册表锁在 enable 里，
	// 回调再反查注册表就死锁——清单在锁内是现成的。
	NewHost func(v1.Manifest) v1.Host
	// Taken 名字是否已被内置工具、MCP 端点占用：Tier-1 与它们共享模型的命名空间，
	// 撞名即拒载。nil = 不查。
	Taken func(name string) bool
	// Log 五段式日志出口；nil = 不记。
	Log port.Log
	// DrainTimeout 停用时等在途调用的上限；0 = 10 秒。
	DrainTimeout time.Duration
}

// Registry Tier-1 插件的注册表与状态机。所有状态变更都在一把锁里串行——启停是低频
// 人工操作，值得用「简单」换掉「并发正确性证明」。
type Registry struct {
	mu      sync.Mutex
	opts    Options
	order   []string
	entries map[string]*entry
}

// entry 一个插件的内部状态（对外只暴露 Record 快照）。
type entry struct {
	factory  v1.Factory
	manifest v1.Manifest
	// dynamic 运行期经 Register 挂进来的条目（Tier-3 动态插件）；构造期为 false。
	// /plugin 的展示口径由它区分：binary/in-process 对 plugins/dynamic。
	dynamic bool
	// desired 用户意图：持久化 enabled 的运行态镜像。级联停用不改这个值，
	// 依赖恢复后按它自动重启。
	desired bool
	state   State
	// waiting StateWaiting 时的原因（非错误）。
	waiting string
	// validateErr 启动校验的结论：非 nil 的插件永远停在 Stopped，enable 会原样报因。
	validateErr error
	err         error
	inst        v1.Instance
	guard       *Guard
}

// ToggleResult 一次用户启停实际引起的状态变化：Started 按依赖拓扑序（依赖在前），
// Stopped 按逆拓扑序（依赖方在前），供装配根按顺序挂载/摘除供给面。
type ToggleResult struct {
	Started []string
	Stopped []string
}

// Failure 一次启动失败（启动期恢复或重载恢复时记日志用）。
type Failure struct {
	Name string
	Err  error
}

// RestoreResult Restore 的结果：Started 按拓扑序，Refused 按登记序。
type RestoreResult struct {
	Started []string
	Refused []Failure
}

// New 造注册表并完成启动校验：每个插件走一遍清单检查，通过的记 Validated 后落到
// Stopped（等启停决定），不通过的停在 Stopped 并记因。单个插件失败不影响其他插件。
func New(opts Options) *Registry {
	if opts.DrainTimeout <= 0 {
		opts.DrainTimeout = defaultDrainTimeout
	}
	r := &Registry{opts: opts, entries: make(map[string]*entry, len(opts.Factories))}
	for _, f := range opts.Factories {
		if f == nil {
			continue
		}
		// 构造期拒载也要留痕：撞名的那份连 entries 都进不去（键是被占的那个名字），
		// /plugin 里看不到它——不记日志就等于「装了两个插件，只有一个生效且没人知道」。
		// 运行期 Register 由调用方记（同一件事只记一处），这里只管 New 的批量登记。
		if e := r.register(f); e != nil && e.validateErr != nil {
			r.log(port.LogWarn, e.manifest.Name, "log.plugin.t1_rejected",
				"log.act.skip", "name", e.manifest.Name, "err", e.validateErr)
		}
	}
	return r
}

// register 登记一个工厂并校验它的清单。重名按「后到的拒载」处理——先登记者已经在
// /plugin 里露面，不因为后来者的错把它顶掉。返回登记出的条目（名字为空的清单校验
// 不出条目，返回 nil）。
func (r *Registry) register(f v1.Factory) *entry {
	m := f.Manifest()
	e := &entry{factory: f, manifest: m, state: StateRegistered}
	if _, dup := r.entries[m.Name]; dup && m.Name != "" {
		e.validateErr = errors.New(i18n.Tf("plugin.t1.name_taken", "name", m.Name))
	} else if err := validateManifest(m, r.opts.Taken); err != nil {
		e.validateErr = err
	}
	if e.validateErr != nil {
		e.state = StateStopped
		e.err = e.validateErr
	} else {
		// 校验通过：跨过 Validated 直接落到 Stopped——「可启用但未启用」是启动后的常态，
		// Validated 只是那一瞬的中间态。
		e.state = StateStopped
	}
	if m.Name != "" {
		if _, dup := r.entries[m.Name]; !dup {
			// 撞名的后来者不挂账：先登记者已经在 /plugin 里露面，活跃的实例更不能被一个
			// 报因条目顶掉（构造期无害，运行期 Register 会撞上 Active 条目）。
			r.order = append(r.order, m.Name)
			r.entries[m.Name] = e
		}
	}
	return e
}

// Register 运行期注册一个工厂（Tier-3 动态插件用）：语义与构造期的 register 相同——
// 重名按「后到的拒载」、清单校验失败停 Stopped 并记因，条目照常进 List，/plugin 里
// 可见报因。返回该条目记录的错误（校验失败、重名），nil = 注册成功；装载器据此记
// 一行日志即可，注册本身不落盘。nil factory 与 New 同口径静默跳过。
// 注册只落 Stopped，不自动启用——启用走 Restore / SetEnabled，由调用方按配置态决定。
func (r *Registry) Register(f v1.Factory) error {
	if f == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e := r.register(f)
	if e == nil {
		return errors.New("plugin factory has no name")
	}
	e.dynamic = true
	r.refreshWaitingLocked()
	return e.err
}

// Swap 换掉一个动态条目的工厂与清单（/plugin reload 用）：停掉活实例（若在跑）、
// 换上新工厂、按新清单重新校验、状态归 Stopped——之后的启用走 Restore / SetEnabled，
// 由调用方按配置态决定。未注册过的名字转成 Register 语义（先注册再启用）。编译期条目
// 换不了源码，swap_static 拒绝。
func (r *Registry) Swap(ctx context.Context, f v1.Factory) error {
	if f == nil {
		return errors.New("plugin factory is nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	m := f.Manifest()
	e, ok := r.entries[m.Name]
	if !ok {
		ne := r.register(f)
		if ne == nil {
			return errors.New("plugin factory has no name")
		}
		ne.dynamic = true
		r.refreshWaitingLocked()
		return ne.err
	}
	if !e.dynamic {
		return errors.New(i18n.Tf("plugin.t1.swap_static", "name", m.Name))
	}
	// 活实例就地停掉（reload 编排通常已先经启停路径摘过挂载面，这里对仍 Active 的
	// 条目兜底）。有硬依赖方时按级联停用处理，随后依赖方保持启用意图并进入等待。
	e.desired = false
	_, _ = r.stopLocked(ctx, e.manifest.Name)
	e.factory, e.manifest = f, m
	e.inst, e.guard = nil, nil
	e.state = StateStopped
	e.waiting = ""
	e.err, e.validateErr = nil, nil
	if err := validateManifest(m, r.opts.Taken); err != nil {
		e.validateErr = err
		e.err = err
	}
	r.refreshWaitingLocked()
	return nil
}

// Unregister 摘除一个动态条目（reload 后目录已删除的插件）：停掉活实例并从表里摘掉，
// /plugin 不再显示；活跃硬依赖方按级联停用，保持启用意图并等待依赖。对未知名幂等返回
// nil；编译期条目拒绝摘除。
func (r *Registry) Unregister(ctx context.Context, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[name]
	if !ok {
		return nil
	}
	if !e.dynamic {
		return errors.New(i18n.Tf("plugin.t1.swap_static", "name", name))
	}
	e.desired = false
	_, _ = r.stopLocked(ctx, name)
	delete(r.entries, name)
	for i, n := range r.order {
		if n == name {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	r.refreshWaitingLocked()
	return nil
}

// List 按登记顺序给出全部插件的快照。
func (r *Registry) List() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Record, 0, len(r.order))
	for _, name := range r.order {
		if e, ok := r.entries[name]; ok {
			out = append(out, r.recordLocked(e))
		}
	}
	return out
}

// Record 单个插件的快照。
func (r *Registry) Record(name string) (Record, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[name]
	if !ok {
		return Record{}, false
	}
	return r.recordLocked(e), true
}

// ActiveOrder 按硬依赖拓扑序给出全部 Active 插件的快照（依赖在前，同层按登记序）。
// 后续需要按序串起 input / prompt 链的消费方读这一条。
func (r *Registry) ActiveOrder() []Record {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Record, 0, len(r.order))
	for _, name := range r.topoOrderLocked() {
		if e := r.entries[name]; e != nil && e.state == StateActive {
			out = append(out, r.recordLocked(e))
		}
	}
	return out
}

// Active 取一个已启用插件的实例与在途守卫（装配根据此建工具、模型与命令）。
// 第三个返回值 false = 该插件现在不是 Active（供给面不该被接进内核）。
func (r *Registry) Active(name string) (v1.Instance, *Guard, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[name]
	if !ok || e.state != StateActive || e.inst == nil {
		return nil, nil, false
	}
	return e.inst, e.guard, true
}

// SetEnabled 启停一个插件（/plugin 命令、设置窗开关走这一条）。语义与 Toggle 相同，
// 只丢弃变化列表；对已启用者再启用、对已停用者再停用都幂等。
func (r *Registry) SetEnabled(ctx context.Context, name string, on bool) error {
	_, err := r.Toggle(ctx, name, on)
	return err
}

// Toggle 用户显式启停一个插件，并处理硬依赖闭包：
//   - 启用：硬依赖缺失、未启用、版本不足或成环都拒绝，且不改意图；成功后按拓扑序
//     自动恢复「意图为真」的依赖方。
//   - 停用：只把目标意图改为 false，级联停用活跃硬依赖方；依赖方意图不变，进入等待。
func (r *Registry) Toggle(ctx context.Context, name string, on bool) (ToggleResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[name]
	if !ok {
		return ToggleResult{}, errors.New(i18n.Tf("plugin.t1.not_found", "name", name))
	}
	if !on {
		e.desired = false
		e.waiting = ""
		stopped, err := r.stopLocked(ctx, name)
		r.refreshWaitingLocked()
		return ToggleResult{Stopped: stopped}, err
	}
	if e.desired && e.state == StateActive {
		return ToggleResult{}, nil
	}
	if e.validateErr != nil {
		return ToggleResult{}, e.validateErr
	}
	if err := r.depCheckLocked(e); err != nil {
		return ToggleResult{}, err
	}
	wasDesired := e.desired
	e.desired = true
	e.err = nil
	e.waiting = ""
	started, failures := r.reconcileLocked(ctx)
	res := ToggleResult{Started: started}
	if err, failed := failures[name]; failed {
		if !wasDesired {
			e.desired = false
		}
		r.refreshWaitingLocked()
		return res, err
	}
	if e.state != StateActive {
		if !wasDesired {
			e.desired = false
		}
		err := e.err
		if err == nil {
			err = errors.New(i18n.Tf("plugin.t1.dep_disabled", "name", name, "dep", name))
		}
		r.refreshWaitingLocked()
		return res, err
	}
	return res, nil
}

// Restore 按一组意图恢复（启动期与动态插件重载用）：只更新 intents 里出现的条目，
// 意图为假的活动条目就地停用并级联，随后按硬依赖拓扑序拉起所有可启动的「意图为真」
// 条目；依赖未满足的落在 StateWaiting（非错误，不记 refused）。验证失败与之前启动
// 失败的条目不在这里重试。
func (r *Registry) Restore(ctx context.Context, intents map[string]bool) RestoreResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range r.order {
		want, ok := intents[name]
		if !ok {
			continue
		}
		e := r.entries[name]
		if e == nil {
			continue
		}
		if want {
			e.desired = true
			continue
		}
		e.desired = false
		e.waiting = ""
		if e.state == StateActive || e.state == StateDraining {
			_, _ = r.stopLocked(ctx, name)
		} else if e.state == StateWaiting {
			e.state = StateStopped
		}
	}
	r.refreshWaitingLocked()
	started, failures := r.reconcileLocked(ctx)
	res := RestoreResult{Started: started}
	for _, name := range r.order {
		if err, ok := failures[name]; ok {
			res.Refused = append(res.Refused, Failure{Name: name, Err: err})
		}
	}
	return res
}

// DisablePlan 返回停用 name 时实际会一起停用的活跃插件名，按逆拓扑序（依赖方在前，
// 目标在最后）。装配根先按这份清单摘除挂载面，再调用 Toggle(false)。
func (r *Registry) DisablePlan(name string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.entries[name]; !ok {
		return nil
	}
	return r.stopOrderLocked(name)
}

// reconcileLocked 按拓扑序处理所有「意图为真但不 Active」的条目：依赖满足的启动，
// 不满足的落在 StateWaiting 并记原因。已带真实错误的 Stopped 条目留给显式重试。
func (r *Registry) reconcileLocked(ctx context.Context) ([]string, map[string]error) {
	started := make([]string, 0)
	failures := make(map[string]error)
	for _, name := range r.topoOrderLocked() {
		e := r.entries[name]
		if e == nil || !e.desired || e.validateErr != nil {
			continue
		}
		if e.state == StateActive || e.state == StateDraining {
			continue
		}
		if e.state == StateStopped && e.err != nil {
			continue
		}
		if err := r.depCheckLocked(e); err != nil {
			r.markWaitingLocked(e, err.Error())
			continue
		}
		e.waiting = ""
		e.err = nil
		if err := r.enable(ctx, e); err != nil {
			failures[name] = err
			continue
		}
		started = append(started, name)
	}
	return started, failures
}

// refreshWaitingLocked 按当前依赖状态刷新「意图为真且未 Active」条目的等待态：
// 被阻塞的标为 StateWaiting 并记录原因；依赖已满足而仍在等待的退回 Stopped，
// 等下一次 reconcile 启动。真实失败（Err 非 nil）保持原样。
func (r *Registry) refreshWaitingLocked() {
	for _, name := range r.order {
		e := r.entries[name]
		if e == nil || !e.desired || e.validateErr != nil {
			continue
		}
		if e.state == StateActive || e.state == StateDraining {
			continue
		}
		if e.state == StateStopped && e.err != nil {
			continue
		}
		if err := r.depCheckLocked(e); err != nil {
			r.markWaitingLocked(e, err.Error())
			continue
		}
		if e.state == StateWaiting {
			e.state = StateStopped
			e.waiting = ""
		}
	}
}

// markWaitingLocked 把条目落到等待依赖态；状态或原因变化时记一条 info 日志。
func (r *Registry) markWaitingLocked(e *entry, reason string) {
	changed := e.state != StateWaiting || e.waiting != reason
	e.state = StateWaiting
	e.waiting = reason
	e.err = nil
	if changed {
		r.log(port.LogInfo, e.manifest.Name, "log.plugin.t1_waiting", "log.act.wait_deps",
			"name", e.manifest.Name, "err", reason)
	}
}

// depCheckLocked 校验条目的硬依赖闭包：先看是否成环，再逐个检查存在、已启用与版本
// 下限。软依赖不参与。返回的错误可直接给用户看（含先启用谁）。
func (r *Registry) depCheckLocked(e *entry) error {
	if chain := r.cycleChainLocked(e.manifest.Name); chain != "" {
		return errors.New(i18n.Tf("plugin.t1.dep_cycle", "name", e.manifest.Name, "chain", chain))
	}
	for _, dep := range e.manifest.Depends {
		if dep.Optional {
			continue
		}
		target, ok := r.entries[dep.Name]
		if !ok {
			return errors.New(i18n.Tf("plugin.t1.dep_missing", "name", e.manifest.Name, "dep", dep.Name))
		}
		if target.state != StateActive {
			return errors.New(i18n.Tf("plugin.t1.dep_disabled", "name", e.manifest.Name, "dep", dep.Name))
		}
		if dep.MinVersion != "" && !versionAtLeast(target.manifest.Version, dep.MinVersion) {
			return errors.New(i18n.Tf("plugin.t1.dep_version",
				"name", e.manifest.Name, "dep", dep.Name,
				"need", dep.MinVersion, "have", displayVersion(target.manifest.Version)))
		}
	}
	return nil
}

// cycleChainLocked 从 start 沿硬依赖做 DFS；命中回边时返回环链（如 A -> B -> A），
// 未命中返回空串。只把已登记的插件当节点，缺失依赖交给 depCheck 报缺失。
func (r *Registry) cycleChainLocked(start string) string {
	color := make(map[string]int, len(r.order))
	stack := make([]string, 0, len(r.order))
	var found []string
	var visit func(string) bool
	visit = func(name string) bool {
		color[name] = 1
		stack = append(stack, name)
		if e := r.entries[name]; e != nil {
			for _, dep := range e.manifest.Depends {
				if dep.Optional {
					continue
				}
				if _, exists := r.entries[dep.Name]; !exists {
					continue
				}
				switch color[dep.Name] {
				case 1:
					idx := slices.Index(stack, dep.Name)
					found = append(append([]string(nil), stack[idx:]...), dep.Name)
					return true
				case 0:
					if visit(dep.Name) {
						return true
					}
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[name] = 2
		return false
	}
	if visit(start) && len(found) >= 2 {
		return strings.Join(found, " -> ")
	}
	return ""
}

// topoOrderLocked 按硬依赖拓扑序排列全部已登记条目（依赖在前），同层按登记序；
// 环里的剩余节点按登记序追加在末尾，交给 depCheck 报环因。
func (r *Registry) topoOrderLocked() []string {
	indeg := make(map[string]int, len(r.order))
	for _, name := range r.order {
		indeg[name] = 0
	}
	for _, name := range r.order {
		e := r.entries[name]
		if e == nil {
			continue
		}
		for _, dep := range e.manifest.Depends {
			if dep.Optional {
				continue
			}
			if _, ok := r.entries[dep.Name]; ok && dep.Name != name {
				indeg[name]++
			}
		}
	}
	placed := make(map[string]bool, len(r.order))
	out := make([]string, 0, len(r.order))
	for len(out) < len(r.order) {
		picked := ""
		for _, name := range r.order {
			if !placed[name] && indeg[name] == 0 {
				picked = name
				break
			}
		}
		if picked == "" {
			for _, name := range r.order {
				if !placed[name] {
					out = append(out, name)
					placed[name] = true
				}
			}
			break
		}
		placed[picked] = true
		out = append(out, picked)
		for _, name := range r.order {
			if placed[name] {
				continue
			}
			e := r.entries[name]
			if e == nil {
				continue
			}
			for _, dep := range e.manifest.Depends {
				if !dep.Optional && dep.Name == picked {
					indeg[name]--
				}
			}
		}
	}
	return out
}

// stopOrderLocked 计算停用 name 时需要停的活跃闭包（目标 + 传递硬依赖方），按逆拓扑
// 序返回：依赖方先停，目标最后停。
func (r *Registry) stopOrderLocked(name string) []string {
	set := map[string]bool{name: true}
	for changed := true; changed; {
		changed = false
		for _, n := range r.order {
			if set[n] {
				continue
			}
			e := r.entries[n]
			if e == nil {
				continue
			}
			for _, dep := range e.manifest.Depends {
				if !dep.Optional && set[dep.Name] {
					set[n] = true
					changed = true
					break
				}
			}
		}
	}
	topo := r.topoOrderLocked()
	selected := make([]string, 0, len(set))
	for _, n := range topo {
		if !set[n] {
			continue
		}
		e := r.entries[n]
		if e != nil && (e.state == StateActive || e.state == StateDraining) {
			selected = append(selected, n)
		}
	}
	slices.Reverse(selected)
	return selected
}

// stopLocked 按逆拓扑序停用目标与其活跃硬依赖方；不修改任何条目的 desired。
// 目标若不是 Active 但停在等待态，顺手归 Stopped 并清等待原因。
func (r *Registry) stopLocked(ctx context.Context, name string) ([]string, error) {
	names := r.stopOrderLocked(name)
	stopped := make([]string, 0, len(names))
	var errs []error
	for _, n := range names {
		e := r.entries[n]
		if e == nil {
			continue
		}
		if err := r.disable(ctx, e); err != nil {
			errs = append(errs, err)
		}
		stopped = append(stopped, n)
	}
	if e := r.entries[name]; e != nil && e.state != StateActive && e.state != StateDraining {
		if e.state == StateWaiting {
			e.state = StateStopped
		}
		e.waiting = ""
	}
	return stopped, errors.Join(errs...)
}

// enable Stopped/Waiting → Active：造新实例、自检、Start。任何一步失败都回到 Stopped 并
// 记因，不做半装载（实例该收的尾在失败路径上就地收掉）。
func (r *Registry) enable(ctx context.Context, e *entry) error {
	if e.state == StateActive {
		return nil
	}
	// Draining 不需要单独的守卫：disable 全程持有注册表锁，并发 enable 会排队到停用
	// 完成之后执行——语义自然就是「稍后再试」，没有与收尾赛跑的窗口。这条由测试锁住。
	if e.validateErr != nil {
		return e.validateErr
	}
	// 记忆插件不再互斥（D372）：多个可以同时启用，谁回答由 `memory.source` 选中决定。
	// 从前在这里拒掉第二个，结果是「先到者静默赢」——用户启用了 B，拿到的却是 A。
	inst, err := e.factory.Create(r.opts.NewHost(e.manifest))
	if err != nil {
		return r.refuse(e, err)
	}
	if err := checkProvides(inst, e.manifest.Provides); err != nil {
		return r.refuse(e, shutdownQuietly(inst, err))
	}
	if err := inst.Start(); err != nil {
		return r.refuse(e, shutdownQuietly(inst, err))
	}
	// 不再校验「声明 tool 却一件都没给」：工具面按轮给（D340），空库或游标停在根时
	// 零工具是正常状态，拿一次采样当拒载理由会误杀首次启用的记忆插件。
	e.inst = inst
	e.guard = &Guard{}
	e.state = StateActive
	e.err = nil
	e.waiting = ""
	r.log(port.LogInfo, e.manifest.Name, "log.plugin.t1_active", "log.act.ready",
		"name", e.manifest.Name, "provides", strings.Join(e.manifest.Provides, ","))
	return nil
}

// disable Active/Draining → Stopped：先关入口（拒绝新调用），再等在途跑完，最后
// Shutdown。等待超时也照常 Shutdown——卡住的调用不该让停用永远停在半路。
func (r *Registry) disable(ctx context.Context, e *entry) error {
	if e.state != StateActive && e.state != StateDraining {
		e.state = StateStopped
		return nil
	}
	e.state = StateDraining
	e.guard.close()
	waitCtx, cancel := context.WithTimeout(ctx, r.opts.DrainTimeout)
	defer cancel()
	waitErr := e.guard.wait(waitCtx)
	shutErr := e.inst.Shutdown(waitCtx)
	e.inst, e.guard = nil, nil
	e.state = StateStopped
	e.err = errors.Join(waitErr, shutErr)
	r.log(port.LogInfo, e.manifest.Name, "log.plugin.t1_stopped", "log.act.stopped", "name", e.manifest.Name)
	if shutErr != nil {
		return errors.New(i18n.Tf("plugin.t1.shutdown", "name", e.manifest.Name, "err", shutErr))
	}
	return nil
}

// Close 停用全部活着的插件（退出前的收尾）。逐个停，一个失败不拦后面的。
func (r *Registry) Close(ctx context.Context) error {
	r.mu.Lock()
	names := make([]string, 0, len(r.order))
	for _, name := range r.order {
		if e := r.entries[name]; e != nil && e.state == StateActive {
			names = append(names, name)
		}
	}
	r.mu.Unlock()

	var errs []error
	for _, name := range names {
		if err := r.SetEnabled(ctx, name, false); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// refuse 启用失败：落到 Stopped、记因、记日志，原样返回。
func (r *Registry) refuse(e *entry, err error) error {
	e.state = StateStopped
	e.inst, e.guard = nil, nil
	e.err = err
	e.waiting = ""
	r.log(port.LogWarn, e.manifest.Name, "log.plugin.t1_refused", "log.act.skip", "name", e.manifest.Name, "err", err)
	return err
}

// log 写一条运行日志（未接日志时静默）。上下文段由这里拼成 plugin:<name>，与插件自己
// 经 Host.Logger 写出的日志落在同一组里。
func (r *Registry) log(level port.LogLevel, name, event, act string, kv ...any) {
	if r.opts.Log == nil {
		return
	}
	r.opts.Log(level, "plugin:"+name, event, act, kv...)
}

// recordLocked 内部状态 → 对外快照。调用方持锁。
func (r *Registry) recordLocked(e *entry) Record {
	var dependents, hardDependents []string
	for _, n := range r.order {
		if n == e.manifest.Name {
			continue
		}
		other := r.entries[n]
		if other == nil {
			continue
		}
		for _, dep := range other.manifest.Depends {
			if dep.Name != e.manifest.Name {
				continue
			}
			dependents = append(dependents, n)
			if !dep.Optional {
				hardDependents = append(hardDependents, n)
			}
			break
		}
	}
	return Record{
		Name:           e.manifest.Name,
		Version:        displayVersion(e.manifest.Version),
		State:          e.state,
		Desired:        e.desired,
		Waiting:        e.waiting,
		Provides:       append([]string(nil), e.manifest.Provides...),
		Depends:        append([]v1.Dependency(nil), e.manifest.Depends...),
		Dependents:     dependents,
		HardDependents: hardDependents,
		Dynamic:        e.dynamic,
		Err:            e.err,
		Guard:          e.guard,
	}
}

// shutdownQuietly 失败路径上的收尾：Shutdown 的错误并进原错误，原错误才是拒载原因。
func shutdownQuietly(inst v1.Instance, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), defaultDrainTimeout)
	defer cancel()
	if err := inst.Shutdown(ctx); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}
