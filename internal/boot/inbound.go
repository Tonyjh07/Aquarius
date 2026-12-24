package boot

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/plugingo"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// inbound.go 插件入站面在装配根的接线（PLGIN）：输入改写/prompt 贡献的消费侧视图、
// Host 注入与信号扩展的回调，以及每插件/每会话配额。
//
// 消费侧每次现查注册表 ActiveOrder（硬依赖拓扑序 + 启用序）并按 config
// `plugins.<name>.inbound_muted` 过滤静音通道，启停与静音即时生效。

// 入站通道名（Manifest.Inbound 词表 + 逐插件静音用的词表）。
const (
	inboundInput  = "input"
	inboundPrompt = "prompt"
	inboundInject = "inject"
	inboundSignal = "signal"
)

// inboundChannelNames 逐插件静音允许的词表。
var inboundChannelNames = []string{inboundInput, inboundPrompt, inboundInject, inboundSignal}

// inboundRoute 实现 port.PluginInbound：把 ActiveOrder 里的插件实例投影成 app 消费的中性面。
type inboundRoute struct{ w *wiring }

var _ port.PluginInbound = (*inboundRoute)(nil)

// inbound 惰性取入站视图（wiring 在多处构造，统一走这里）。
func (w *wiring) inbound() *inboundRoute {
	if w.inboundRoute == nil {
		w.inboundRoute = &inboundRoute{w: w}
	}
	return w.inboundRoute
}

// muted 该插件该通道是否被静音（读 config `plugins.<name>.inbound_muted`）。
func (r *inboundRoute) muted(name, channel string) bool {
	if r.w == nil || r.w.cfg == nil {
		return false
	}
	st, ok := r.w.cfg.Plugins[name]
	if !ok {
		return false
	}
	for _, ch := range st.InboundMuted {
		if ch == channel {
			return true
		}
	}
	return false
}

// activePlugins 当前启用插件（拓扑序 + 启用序；测试未建注册表时为空）。
func (r *inboundRoute) activePlugins() []tierRecord {
	if r.w == nil || r.w.plugins1 == nil {
		return nil
	}
	recs := r.w.plugins1.ActiveOrder()
	out := make([]tierRecord, 0, len(recs))
	for _, rec := range recs {
		inst, _, ok := r.w.plugins1.Active(rec.Name)
		if !ok {
			continue
		}
		out = append(out, tierRecord{name: rec.Name, inst: inst})
	}
	return out
}

// tierRecord 一条活动插件（局部投影，不把 tierone.Record 带进来）。
type tierRecord struct {
	name string
	inst v1.Instance
}

// Inputs 已启用、未静音 input 通道的改写器（按 ActiveOrder）。
func (r *inboundRoute) Inputs() []port.NamedInboundInput {
	var out []port.NamedInboundInput
	for _, rec := range r.activePlugins() {
		if r.muted(rec.name, inboundInput) {
			continue
		}
		t, ok := rec.inst.(v1.InputTransformer)
		if !ok {
			continue
		}
		out = append(out, port.NamedInboundInput{Plugin: rec.name, Fn: plugingo.NewInputTransformer(t)})
	}
	return out
}

// Prompts 已启用、未静音 prompt 通道的贡献者（按 ActiveOrder）。
func (r *inboundRoute) Prompts() []port.NamedInboundPrompt {
	var out []port.NamedInboundPrompt
	for _, rec := range r.activePlugins() {
		if r.muted(rec.name, inboundPrompt) {
			continue
		}
		p, ok := rec.inst.(v1.PromptContributor)
		if !ok {
			continue
		}
		out = append(out, port.NamedInboundPrompt{Plugin: rec.name, Fn: plugingo.NewPromptContributor(p)})
	}
	return out
}

// MutedPrompts 被逐插件静音 prompt 通道的已启用插件名（/context 展示用）。
func (r *inboundRoute) MutedPrompts() []string {
	var out []string
	for _, rec := range r.activePlugins() {
		if r.muted(rec.name, inboundPrompt) {
			out = append(out, rec.name)
		}
	}
	return out
}

// inboundForHost 一个插件启用的 Host 入站声明：Manifest.Inbound 去掉被静音的通道。
func (w *wiring) inboundForHost(name string, declared []string) []string {
	var out []string
	for _, ch := range declared {
		if !w.inbound().muted(name, ch) {
			out = append(out, ch)
		}
	}
	return out
}

// ---------- Host 注入 / 发信号回调 ----------

// pluginQuota 插件入站配额（PLGIN）：每插件每会话每轮注入 ≤8、每分钟 ≤30；
// 每插件发信号每分钟 ≤60。计数只在入站回调里读写。
type pluginQuota struct {
	mu      sync.Mutex
	turns   map[string]int
	minutes map[string][]time.Time
}

func newPluginQuota() *pluginQuota {
	return &pluginQuota{turns: map[string]int{}, minutes: map[string][]time.Time{}}
}

const (
	pluginInjectPerTurn   = 8
	pluginInjectPerMinute = 30
	pluginSignalPerMinute = 60
)

// allowMinute 滑动一分钟窗口计数。
func (q *pluginQuota) allowMinute(key string, limit int, now time.Time) bool {
	cut := now.Add(-time.Minute)
	list := q.minutes[key]
	i := 0
	for ; i < len(list); i++ {
		if list[i].After(cut) {
			break
		}
	}
	list = list[i:]
	if len(list) >= limit {
		q.minutes[key] = list
		return false
	}
	q.minutes[key] = append(list, now)
	return true
}

// pluginInject 实现 HostOptions.Inject：校验目标会话存在、过配额、转给该会话的注入端口。
func (w *wiring) pluginInject(ctx context.Context, in port.Injection) error {
	name := pluginNameFromSource(in.Source)
	id, ok := port.SessionIDFrom(ctx)
	if !ok || id == "" {
		return errors.New("plugin injection: no session in context")
	}
	now := w.clockNow()
	if w.pluginQuota == nil {
		w.pluginQuota = newPluginQuota()
	}
	q := w.pluginQuota
	q.mu.Lock()
	okTurn := true
	if turn, has := port.TurnOf(ctx); has {
		tkey := name + "|" + string(id) + "|" + fmt.Sprintf("%d", turn)
		if q.turns[tkey] >= pluginInjectPerTurn {
			okTurn = false
		} else {
			q.turns[tkey]++
		}
	}
	okMinute := okTurn && q.allowMinute("inject|"+name+"|"+string(id), pluginInjectPerMinute, now)
	q.mu.Unlock()
	if !okMinute {
		w.note(logging.LevelWarn, logging.Plugin, "log.plugin.inject_over_quota", "log.act.deny",
			"name", name, "session", string(id))
		w.auditPlugin(name, "inject-quota", "system", errors.New("injection quota exceeded"))
		return errors.New("plugin injection: quota exceeded")
	}
	sess := w.sessionInjector(id)
	if sess == nil {
		w.note(logging.LevelWarn, logging.Plugin, "log.plugin.inject_no_session", "log.act.deny",
			"name", name, "session", string(id))
		return errors.New("plugin injection: target session is not open")
	}
	return sess.Inject(ctx, in)
}

// pluginSignal 实现 HostOptions.Signal：过每分钟配额后发布到信号总线。
func (w *wiring) pluginSignal(ctx context.Context, sig port.Signal) error {
	name := pluginNameFromSource(sig.Source)
	if w.signals == nil {
		return errors.New("plugin signal: signal bus is not available")
	}
	if w.pluginQuota == nil {
		w.pluginQuota = newPluginQuota()
	}
	q := w.pluginQuota
	q.mu.Lock()
	ok := q.allowMinute("signal|"+name, pluginSignalPerMinute, w.clockNow())
	q.mu.Unlock()
	if !ok {
		w.note(logging.LevelWarn, logging.Plugin, "log.plugin.signal_over_quota", "log.act.deny",
			"name", name, "topic", sig.Topic)
		w.auditPlugin(name, "signal-quota", "system", errors.New("signal quota exceeded"))
		return errors.New("plugin signal: quota exceeded")
	}
	return w.signals.Publish(ctx, sig)
}

// pluginNameFromSource 从宿主盖章的 `plugin:<name>` 里取回插件名（配额/日志归属）。
func pluginNameFromSource(source string) string {
	const p = "plugin:"
	if len(source) > len(p) && source[:len(p)] == p {
		return source[len(p):]
	}
	return source
}

// sessionInjector 按会话 ID 找会话的注入端口；会话未打开返回 nil。
func (w *wiring) sessionInjector(id conversation.ID) port.Injector {
	h := w.sessHostPtr.Load()
	if h == nil {
		return nil
	}
	r := h.byID(id)
	if r == nil || r.sess == nil {
		return nil
	}
	return r.sess
}

// clockNow 当前时刻（入站配额用系统时钟；测试可覆盖 w.now）。
func (w *wiring) clockNow() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}
