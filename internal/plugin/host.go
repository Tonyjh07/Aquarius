package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 重启退避与上限（§6.4 #4"崩溃自动重启（限次 + 退避）"；契约未给配置键，取常量）。
const (
	maxRestarts     = 3
	baseRestartWait = time.Second
	// dialTimeout 单次拨号（含握手）上限：防"能建连但不回
	// 握手"的 server 挂死启动（§10 软启动哲学，审查修复）。
	dialTimeout = 15 * time.Second
	// restartResetAfter 连续在线达到该时长后，崩溃计数归零：瞬时故障（如对端 503）
	// 不该被永久累加，也不该让一次正常长跑抵不上半天的抖动；反复秒崩仍会迅速用尽预算。
	restartResetAfter = 5 * time.Minute
)

// Status 单个插件的运行状态（/plugin list 展示）。
type Status string

const (
	StatusDisabled   Status = "disabled"   // 配置停用
	StatusReady      Status = "ready"      // 已连接
	StatusConnecting Status = "connecting" // 连接中
	StatusFailed     Status = "failed"     // 首连失败（报因保留，可 /plugin enable 重试）
	StatusRestarting Status = "restarting" // 崩溃退避中
	StatusRevoked    Status = "revoked"    // 授权被拒/无确认器（fail-closed）
	StatusCrashed    Status = "crashed"    // 崩溃重启超限（§6.4 限次）
)

// Info /plugin list 的一行快照（§6.4 #5 可观测）。
type Info struct {
	Name         string
	Source       string // SourceConfig | SourcePlugins
	Transport    string
	Capabilities []string
	Granted      []string
	Risk         string
	Enabled      bool
	Status       Status
	Trusted      bool // D143：启动信任指纹是否存在（source=plugins 撤销信任入口的显示条件）
	Restarts     int
	LastErr      string
	Stats        Stats // 就绪时为会话实时统计，否则零值
}

// Deps 宿主依赖（装配根注入；Secrets 属适配器细节、由 Dialer 闭包持有）。
type Deps struct {
	// Dial 连接器（mcpgate.NewDialer 产出）。
	Dial Dialer
	// Confirm capability 首用确认（§6.4 #3）；nil 且声明了能力 = fail-closed 不启动。
	Confirm port.Confirmer
	// ConfigServers config `mcpServers` 声明（发现源之一，D31）。
	ConfigServers map[string]MCPServer
	// PluginsDir `~/.aquarius/plugins`（发现源之二；目录不存在 = 跳过）。
	PluginsDir string
	// States config `plugins` 初始状态（D31；nil = 全部默认）。
	States map[string]State
	// Persist 状态变更写入磁盘（装配根原子写回 config 的 plugins 段）；nil = 不写入磁盘。
	Persist func(map[string]State) error
	// Log 运行日志（D276）：级别 / 事件 / 行动按 key 给，上下文固定 plugin；nil = 丢弃。
	Log port.Log
	// Unattended 没人可批准的模式是否开着（热态，每次授权前现问）；nil = 当作关。
	// 开着时信任门与能力授权**不问也不放行**：没人能批准，直接不启动并留一条日志
	// ——与工具链同一条规则，但走这里而不是装饰器，因为日志要说清「不是用户拒的」。
	// 收 ctx 是因为它按会话判：授权由哪个会话触发，就按那个会话的开关答。
	Unattended func(ctx context.Context) bool
	// OnChange 启停/状态变化回调（装配根刷新工具与动态命令面）；锁外触发。
	OnChange func()
}

// logCtx 运行日志的上下文（`logging.Context` 的取值；本包不 import 日志包，见 port.Log）。
const logCtx = "plugin"

// logf 一条运行日志：上下文固定 plugin——原先每句话前面的 `[plugin] ` 前缀就由这一位承担，
// 前缀不许留在文案里（那样 JSON 侧的 ctx 是空的，而人读的那份又得靠字符串裁掉这个前缀）。
func (h *Host) logf(lv port.LogLevel, event, act string, kv ...any) {
	if h.log == nil {
		return
	}
	h.log(lv, logCtx, event, act, kv...)
}

// unattendedNow 没人可批准的模式是否开着；没注入探针时当作关（缺省行为与以前一致）。
func (h *Host) unattendedNow(ctx context.Context) bool {
	return h.unattended != nil && h.unattended(ctx)
}

// Host 插件宿主（§6.4）：发现 → 校验 → 授权 → 生命周期 → 可观测。
// 只编排 plugin.Session（消费方接口），不 import 任何适配器（同 D13 边界）。
type Host struct {
	dial       Dialer
	confirm    port.Confirmer
	dir        string
	persist    func(map[string]State) error
	log        port.Log
	onChange   func()
	unattended func(ctx context.Context) bool
	closed     chan struct{}

	mu      sync.Mutex
	decls   map[string]Decl     // 发现合并结果（config 覆盖同名 plugin.json，D31）
	broken  map[string]string   // 解析失败的 plugin.json（目录名 → 报因）
	states  map[string]State    // 运行时状态（与 config 同步）
	managed map[string]*managed // name → 运行时记录
	ctx     context.Context     // Start 的 ctx（重启连接用）
	closing bool
	backoff func(restart int) time.Duration // 退避（测试注入）
	// stableUptime 会话连续在线多久后清零重启计数（测试可缩短）。
	stableUptime time.Duration
}

// managed 单个 server 的运行时记录。
type managed struct {
	session  Session
	status   Status
	restarts int
	lastErr  string
	stopping bool      // 主动关闭（区分崩溃）
	readyAt  time.Time // 本次会话就绪时刻（在线时长达标后清零重启计数）
}

// New 构造宿主（发现前状态为空；调 Start 后可用）。
func New(d Deps) *Host {
	h := &Host{
		dial:       d.Dial,
		confirm:    d.Confirm,
		dir:        d.PluginsDir,
		persist:    d.Persist,
		log:        d.Log,
		onChange:   d.OnChange,
		unattended: d.Unattended,
		closed:     make(chan struct{}),
		decls:      map[string]Decl{},
		broken:     map[string]string{},
		states:     map[string]State{},
		managed:    map[string]*managed{},
		backoff: func(restart int) time.Duration {
			return baseRestartWait << (restart - 1) // 1s, 2s, 4s
		},
		stableUptime: restartResetAfter,
	}
	for name, st := range d.States {
		h.states[name] = st
	}
	// config 声明（启动前已过 Validate）。
	for name, srv := range d.ConfigServers {
		h.decls[name] = Decl{
			Name: name, MCPConfig: srv.MCPConfig,
			Capabilities: srv.Capabilities, Risk: srv.Risk, Source: SourceConfig,
		}
	}
	return h
}

// Start 扫描 plugin.json 合并声明，随后按状态启动全部已启用插件（§6.4 #1/#3/#4）。
// 单个插件失败不致命：记状态继续（与 §10 同哲学——会话比插件重要）。
func (h *Host) Start(ctx context.Context) {
	h.mu.Lock()
	h.ctx = ctx
	h.mu.Unlock()
	h.discover()

	for _, name := range h.sortedNames() {
		h.mu.Lock()
		d := h.decls[name]
		st := h.states[name]
		h.mu.Unlock()
		if !st.IsEnabled() {
			h.setStatus(name, StatusDisabled, "")
			continue
		}
		h.activate(ctx, d)
	}
	h.changed()
}

// discover 扫描 <PluginsDir>/*/plugin.json 合并声明（config 同名条目优先，D31）；
// 解析失败的条目记 broken（/plugin list 可见报因），不致命。
func (h *Host) discover() {
	entries, err := os.ReadDir(h.dir)
	if err != nil {
		return // 目录不存在 = 纯 config 模式
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(h.dir, e.Name(), "plugin.json"))
		if err != nil {
			if !os.IsNotExist(err) {
				h.logf(port.LogWarn, "log.plugin.manifest_read_failed", "log.act.skip",
					"name", e.Name(), "err", err)
			}
			continue
		}
		m, err := ParseManifest(data)
		if err != nil {
			h.logf(port.LogWarn, "log.plugin.manifest_rejected", "log.act.skip",
				"name", e.Name(), "err", err)
			h.mu.Lock()
			h.broken[e.Name()] = err.Error()
			h.mu.Unlock()
			continue
		}
		if m.Entry.Pkg != "" || m.Entry.Func != "" {
			continue // Tier-3 动态插件的清单：静默跳过，交给 Tier-3 装载器（D357 §6）
		}
		h.mu.Lock()
		cur, exists := h.decls[m.Name]
		if !exists {
			cur = Decl{
				Name: m.Name, MCPConfig: m.MCP,
				Capabilities: m.Capabilities, Risk: m.Risk, Source: SourcePlugins,
			}
			h.decls[m.Name] = cur
		} else {
			// config 为本机权威（D31），但**省略不等于降级**（审查修复：同名覆盖曾
			// 静默取消 plugin.json 声明的 capabilities/risk——安全字段只在 config
			// 未表达时继承）。
			changed := false
			if len(cur.Capabilities) == 0 && len(m.Capabilities) > 0 {
				cur.Capabilities = m.Capabilities
				changed = true
			}
			if cur.Risk == "" && m.Risk != "" {
				cur.Risk = m.Risk
				changed = true
			}
			if changed {
				h.decls[m.Name] = cur
			}
		}
		h.mu.Unlock()
		if exists {
			h.logf(port.LogInfo, "log.plugin.config_wins", "log.act.config_kept", "name", m.Name)
		}
	}
}

// trustGate 启动期信任门（D138）：**插件目录发现**的 server 第一次见到必须先经用户确认
// 才连接。此前 `grant` 只对显式声明了 capabilities 的条目弹窗——一个
// capabilities 为空的 plugin.json 丢进 plugins/ 目录，会在启动时静默 exec 任意命令。
// 边界：config `mcpServers` 里写的条目 = 用户显式信任（自己写的配置），不过门。
// 指纹变了（command/args/url 改动）重新问；已信任且未变 → 静默起。fail-closed。
func (h *Host) trustGate(ctx context.Context, d Decl) bool {
	if d.Source != SourcePlugins {
		return true // config 显式信任（D31：配置由用户本人维护）
	}
	fp := d.Fingerprint()
	h.mu.Lock()
	if h.states[d.Name].Trusted == fp {
		h.mu.Unlock()
		return true // 已信任且启动描述未变
	}
	h.mu.Unlock()
	if h.unattendedNow(ctx) {
		// 没人能批准，就别把启动挂在等人上：不启动、不落指纹，下次交互启动再问。
		h.logf(port.LogInfo, "log.plugin.trust_unattended", "log.act.deny", "name", d.Name)
		return false
	}
	if h.confirm == nil {
		h.logf(port.LogWarn, "log.plugin.trust_no_confirmer", "log.act.deny", "name", d.Name)
		return false
	}
	prompt := i18n.Tf("plugin.host.trust_prompt",
		"name", d.Name, "source", SourcePlugins, "launch", d.LaunchDesc())
	ans, err := h.confirm.Confirm(ctx, port.ConfirmRequest{Origin: port.OriginCommand, Prompt: prompt})
	if err != nil {
		h.logf(port.LogWarn, "log.plugin.trust_confirm_failed", "log.act.deny",
			"name", d.Name, "err", err)
		return false
	}
	if !ans.Allow {
		h.logf(port.LogInfo, "log.plugin.trust_declined", "log.act.deny", "name", d.Name)
		return false
	}
	h.mu.Lock()
	cur := h.states[d.Name]
	cur.Trusted = fp
	h.states[d.Name] = cur
	h.mu.Unlock()
	if err := h.saveStates(); err != nil { // 指纹写入磁盘 ⇒ 下次启动静默
		h.logf(port.LogWarn, "log.plugin.trust_persist_failed", "log.act.reask_next_start",
			"name", d.Name, "err", err)
	}
	return true
}

// grant capability 首用逐项确认（§6.4 #3）：通过则写入 State.Granted 并写入磁盘。
// 返回 false = 拒绝（或无确认器 fail-closed），调用方置 revoked 不启动。
func (h *Host) grant(ctx context.Context, d Decl) bool {
	if len(d.Capabilities) == 0 {
		return true
	}
	h.mu.Lock()
	st := h.states[d.Name]
	var pending []string
	for _, c := range d.Capabilities {
		if !st.HasGranted(c) {
			pending = append(pending, c)
		}
	}
	h.mu.Unlock()
	if len(pending) == 0 {
		return true
	}
	if h.unattendedNow(ctx) {
		// 与信任门同一条规则：不阻塞、不授予、下次交互启动再问。
		h.logf(port.LogInfo, "log.plugin.grant_unattended", "log.act.deny",
			"name", d.Name, "caps", pending)
		return false
	}
	if h.confirm == nil {
		h.logf(port.LogWarn, "log.plugin.grant_no_confirmer", "log.act.deny",
			"name", d.Name, "caps", pending)
		return false
	}
	changed := false
	// 任何返回路径都把已授予项写入磁盘（审查修复：中途拒绝不得留下"内存已授、磁盘未授"）。
	defer func() {
		if changed {
			if err := h.saveStates(); err != nil {
				h.logf(port.LogWarn, "log.plugin.grant_persist_failed", "log.act.reask_next_start",
					"name", d.Name, "err", err)
			}
		}
	}()
	for _, c := range pending {
		ans, err := h.confirm.Confirm(ctx, port.ConfirmRequest{
			Origin: port.OriginCommand,
			Prompt: i18n.Tf("plugin.host.grant_prompt", "name", d.Name, "cap", c),
		})
		if err != nil {
			h.logf(port.LogWarn, "log.plugin.grant_confirm_failed", "log.act.deny",
				"name", d.Name, "cap", c, "err", err)
			return false
		}
		if !ans.Allow {
			h.logf(port.LogInfo, "log.plugin.grant_declined", "log.act.deny",
				"name", d.Name, "cap", c)
			return false
		}
		h.mu.Lock()
		cur := h.states[d.Name]
		if !cur.HasGranted(c) {
			cur.Granted = append(cur.Granted, c)
			h.states[d.Name] = cur
			changed = true
		}
		h.mu.Unlock()
	}
	return true
}

// connect 拉起一个 server 并挂崩溃观察（§6.4 #4）；已就绪则短路（幂等）。
// 拨号带超时（防"能建连但不回握手"的 server 挂死启动，§10 软启动哲学）；
// 拨号返回后的临界区复检启停状态——停用/关闭期间的在途拨号一律收掉（审查修复）。
func (h *Host) connect(ctx context.Context, name string) bool {
	h.mu.Lock()
	d, ok := h.decls[name]
	if !ok || !h.states[name].IsEnabled() { // 退避醒来时复检（disable 不得被重启翻案）
		h.mu.Unlock()
		return false
	}
	if m := h.managed[name]; m != nil && m.session != nil && m.status == StatusReady {
		h.mu.Unlock()
		return true // 已连接
	}
	h.mu.Unlock()

	h.setStatus(name, StatusConnecting, "")
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	s, err := h.dial(dctx, d)
	cancel()
	if err != nil {
		h.logf(port.LogError, "log.plugin.start_failed", "log.act.plugin_off",
			"name", name, "err", err)
		h.setStatus(name, StatusFailed, err.Error())
		return false
	}
	h.mu.Lock()
	m := h.managed[name]
	if m == nil {
		m = &managed{}
		h.managed[name] = m
	}
	if m.stopping || h.closing || !h.states[name].IsEnabled() {
		// 等待期间被停用/关闭（状态可能在拨号期间变化）。
		h.mu.Unlock()
		_ = s.Close()
		return false
	}
	old := m.session // 并发 connect（退避 vs 手动启用）：换新前摘旧，防泄漏
	m.session = s
	m.readyAt = time.Now()
	m.status = StatusReady
	m.lastErr = ""
	base := h.ctx
	h.mu.Unlock()
	if old != nil && old != s {
		_ = old.Close()
	}

	go h.watch(name, s, base)
	h.changed()
	return true
}

// watch 阻塞至会话终止；非主动关闭则按限次 + 退避重启（§6.4 #4）。
func (h *Host) watch(name string, s Session, base context.Context) {
	werr := s.Wait()
	h.mu.Lock()
	m := h.managed[name]
	if h.closing || m == nil || m.stopping || m.session != s {
		// 主动关闭或已被替换：不计崩溃。
		if m != nil && m.session == s {
			m.session = nil
		}
		h.mu.Unlock()
		_ = s.Close()
		return
	}
	// 会话稳定在线超过窗口：清零重启计数（瞬时故障不永久累加；秒崩循环用尽前不会达标）。
	if !m.readyAt.IsZero() && time.Since(m.readyAt) >= h.stableUptime {
		m.restarts = 0
	}
	m.readyAt = time.Time{}
	m.session = nil
	h.mu.Unlock()
	// 业务失败判活提前唤醒 Wait 时底层会话可能还挂着；先收掉再退避重启（也回收 sdk Wait 协程）。
	_ = s.Close()
	if base == nil {
		base = context.Background()
	}
	h.restart(name, base, werr)
}

// restart 限次 + 退避重连：拨号失败也占一次重启预算，下一轮继续退避重试，
// 直到连上、被停用/关闭，或次数用尽置 crashed（一次拨号暂时失败不等同于放弃）。
func (h *Host) restart(name string, base context.Context, cause error) {
	if cause == nil {
		cause = errors.New("session ended")
	}
	for {
		h.mu.Lock()
		m := h.managed[name]
		if h.closing || m == nil || m.stopping || !h.states[name].IsEnabled() {
			h.mu.Unlock()
			return
		}
		if m.restarts >= maxRestarts {
			msg := i18n.Tf("plugin.host.crash_limit", "n", maxRestarts, "err", cause)
			m.status = StatusCrashed
			m.lastErr = msg
			h.mu.Unlock()
			h.logf(port.LogError, "log.plugin.crash_limit", "log.act.gave_up",
				"name", name, "n", maxRestarts, "err", cause)
			h.changed()
			return
		}
		m.restarts++
		restart := m.restarts
		m.status = StatusRestarting
		m.lastErr = fmt.Sprintf("%v", cause)
		wait := h.backoff(restart)
		h.mu.Unlock()
		h.logf(port.LogWarn, "log.plugin.restarting", "log.act.restart",
			"name", name, "err", cause, "wait", wait, "n", restart, "max", maxRestarts)
		h.changed() // 崩溃即刷新：退避期间摘掉指向死会话的工具与动态命令，重连后再挂回

		select {
		case <-time.After(wait):
		case <-h.closed:
			return
		}
		if base.Err() != nil || h.isClosing() || !h.isEnabled(name) {
			return // 退避期间被停用：不得"翻案"重启（审查修复）
		}
		if h.connect(base, name) {
			return
		}
		h.mu.Lock()
		if cur := h.managed[name]; cur != nil && cur.lastErr != "" {
			cause = errors.New(cur.lastErr)
		} else {
			cause = errors.New("reconnect failed")
		}
		h.mu.Unlock()
	}
}

// isClosing 宿主是否在关闭（锁内读）。
func (h *Host) isClosing() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.closing
}

// isEnabled 插件是否处于启用态（锁内读；退避醒来时复检）。
func (h *Host) isEnabled(name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.states[name].IsEnabled()
}

// Enable 启用并立即连接（写回 state，§6.4 #1 config 启停）。
// 手动启用同时复位 stopping/崩溃计数（审查修复：否则 disable→enable 永不重连、
// crashed 后一次都不再重启）。
func (h *Host) Enable(ctx context.Context, name string) error {
	h.mu.Lock()
	d, ok := h.decls[name]
	if !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_unknown", "name", name))
	}
	prev := h.states[name]
	on := true
	h.states[name] = State{Enabled: &on, Granted: prev.Granted}
	if m := h.managed[name]; m != nil {
		m.stopping = false
		m.restarts = 0
		m.lastErr = ""
	}
	h.mu.Unlock()
	perr := h.saveStates()
	if !h.trustGate(ctx, d) {
		h.setStatus(name, StatusRevoked, i18n.T("plugin.host.status_untrusted"))
		h.changed()
		return errors.New(i18n.Tf("plugin.host.err_untrusted", "name", name))
	}
	if h.grant(ctx, d) {
		h.connect(ctx, name)
	} else {
		h.setStatus(name, StatusRevoked, i18n.T("plugin.host.status_ungranted"))
	}
	h.changed()
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_enable_persist", "name", name), perr)
	}
	return nil
}

// Disable 停用并关闭连接（写回 state）。
func (h *Host) Disable(name string) error {
	h.mu.Lock()
	_, ok := h.decls[name]
	if !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_unknown", "name", name))
	}
	prev := h.states[name]
	off := false
	h.states[name] = State{Enabled: &off, Granted: prev.Granted}
	h.mu.Unlock()
	perr := h.saveStates()
	h.stop(name)
	h.setStatus(name, StatusDisabled, "")
	h.changed()
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_disable_persist", "name", name), perr)
	}
	return nil
}

// GrantCap 手动预授权一个能力（D143）：免一次确认写入 State.Granted 并写入磁盘。
// 插件未启用时仅记录授权——下一次 Enable 不再对该能力弹确认（省一次确认，不等于
// 绕过风险；UI 需标注）。未知能力不校验（声明清单之外的能力由调用方负责，host 只记状态）。
func (h *Host) GrantCap(name string, cap string) error {
	h.mu.Lock()
	if _, ok := h.decls[name]; !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_unknown_short", "name", name))
	}
	cur := h.states[name]
	if !cur.HasGranted(cap) {
		cur.Granted = append(cur.Granted, cap)
		h.states[name] = cur
	}
	h.mu.Unlock()
	perr := h.saveStates()
	h.changed() // 授权态变化可见（设置窗快照刷新）
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_grant_persist", "name", name, "cap", cap), perr)
	}
	return nil
}

// RevokeGrant 撤销一个能力（D143）：**同时停用该插件并清除该能力授权**——
// capability 在能力 spawn 时注入、无法从运行中会话回收；不清会留「已授权但半生效」
// 的悬挂态。再启用即重走能力确认。
func (h *Host) RevokeGrant(name string, cap string) error {
	h.mu.Lock()
	if _, ok := h.decls[name]; !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_unknown_short", "name", name))
	}
	prev := h.states[name]
	granted := make([]string, 0, len(prev.Granted))
	for _, g := range prev.Granted {
		if g != cap {
			granted = append(granted, g)
		}
	}
	off := false
	h.states[name] = State{Enabled: &off, Granted: granted}
	h.mu.Unlock()
	perr := h.saveStates()
	h.stop(name)
	h.setStatus(name, StatusDisabled, i18n.T("plugin.host.status_revoked_grant"))
	h.changed()
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_revoke_persist", "name", name, "cap", cap), perr)
	}
	return nil
}

// RevokeTrust 撤销插件目录来源插件的启动信任（D143）：清 D138 信任指纹 + 断开。
// config `mcpServers` 来源 = 用户显式信任（自己写的配置），不提供撤销——报错。
// 启用态保持不变：下次启动/启用时信任门会因指纹缺失重新确认。
func (h *Host) RevokeTrust(name string) error {
	h.mu.Lock()
	d, ok := h.decls[name]
	if !ok {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_unknown_short", "name", name))
	}
	if d.Source != SourcePlugins {
		h.mu.Unlock()
		return errors.New(i18n.Tf("plugin.host.err_trust_config", "name", name))
	}
	cur := h.states[name]
	cur.Trusted = ""
	h.states[name] = cur
	h.mu.Unlock()
	perr := h.saveStates()
	h.stop(name)
	h.setStatus(name, StatusRevoked, i18n.T("plugin.host.status_revoked_trust"))
	h.changed()
	if perr != nil {
		return fmt.Errorf("%s: %w", i18n.Tf("plugin.host.err_trust_persist", "name", name), perr)
	}
	return nil
}

// stop 主动关闭一个 server 的连接（stopping 标记抑制崩溃重启）。
// 无论有无在途会话都置位：session==nil 的"拨号中/退避中"窗口同样要被拦下
// （审查修复：否则停用可被在途拨号/崩溃重启翻案）。
func (h *Host) stop(name string) {
	h.mu.Lock()
	m := h.managed[name]
	if m == nil {
		m = &managed{}
		h.managed[name] = m
	}
	m.stopping = true
	s := m.session
	m.session = nil
	h.mu.Unlock()
	if s != nil {
		_ = s.Close()
	}
}

// Close 关闭全部连接（§6.4 #4 优雅关机）。
func (h *Host) Close() {
	h.mu.Lock()
	if !h.closing {
		h.closing = true
		close(h.closed)
	}
	sessions := make([]Session, 0, len(h.managed))
	for _, m := range h.managed {
		m.stopping = true
		if m.session != nil {
			sessions = append(sessions, m.session)
			m.session = nil
		}
	}
	h.mu.Unlock()
	for _, s := range sessions {
		_ = s.Close()
	}
}

// Ready 就绪会话快照（name → Session），装配根据此刷新工具与动态命令面。
func (h *Host) Ready() map[string]Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make(map[string]Session, len(h.managed))
	for name, m := range h.managed {
		if m.status == StatusReady && m.session != nil {
			out[name] = m.session
		}
	}
	return out
}

// List 全部插件快照（按名排序，/plugin list 用）；含解析失败的 broken 条目。
func (h *Host) List() []Info {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Info, 0, len(h.decls)+len(h.broken))
	for name, d := range h.decls {
		st := h.states[name]
		info := Info{
			Name: name, Source: d.Source, Transport: d.Transport,
			Capabilities: d.Capabilities, Granted: st.Granted, Risk: d.Risk,
			Enabled: st.IsEnabled(), Status: StatusDisabled, Trusted: st.Trusted != "",
		}
		if m := h.managed[name]; m != nil {
			info.Status = m.status
			info.Restarts = m.restarts
			info.LastErr = m.lastErr
			if m.session != nil {
				info.Stats = m.session.Stats()
			}
		}
		out = append(out, info)
	}
	for name, errMsg := range h.broken {
		out = append(out, Info{Name: name, Source: SourcePlugins, Status: StatusFailed, LastErr: errMsg})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// setStatus 更新状态（锁内）；不触发 OnChange（调用方按需 changed）。
func (h *Host) setStatus(name string, st Status, lastErr string) {
	h.mu.Lock()
	m := h.managed[name]
	if m == nil {
		m = &managed{}
		h.managed[name] = m
	}
	m.status = st
	m.lastErr = lastErr
	h.mu.Unlock()
}

// saveStates 写入磁盘当前状态（拷贝隔离）。返回错误由调用方处置：
// Enable/Disable 向用户上抛（运行态仍生效）、grant 的 defer 只记日志——
// 不阻断运行态（审查修复：写回失败不再静默）。
func (h *Host) saveStates() error {
	if h.persist == nil {
		return nil
	}
	h.mu.Lock()
	cp := make(map[string]State, len(h.states))
	for k, v := range h.states {
		cp[k] = v
	}
	h.mu.Unlock()
	return h.persist(cp)
}

// changed 触发 OnChange 回调（锁外）。
func (h *Host) changed() {
	if h.onChange != nil {
		h.onChange()
	}
}

// sortedNames 声明名有序遍历（Start 确定性）。
func (h *Host) sortedNames() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	names := make([]string, 0, len(h.decls))
	for n := range h.decls {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
