package app

import (
	"context"
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// session_signal.go 会话侧的信号总线接入（BUS）：订阅集、订阅清单、投递落点。
//
// 订阅面 = 投递面：未订阅的 topic 总线不会投进来；订阅集由两半构成——
//   - 自动订阅（既有生产者的语义）：任务完成/失败、观察命中、转交完成——旧开关
//     （tasks.notify 等）在生产者侧已判，这里恒订阅，升级前后行为一致；
//   - 显式订阅（config `signals.agent.topics`）：mode=auto 才真投，observe（缺省）
//     只记流水（设计 3.6：新规则先观察再放行）。
//
// 投递只做非阻塞入队（与 port.Injector 同一队列），树变更仍由会话 goroutine 完成。

var _ port.SignalSink = (*Session)(nil)

// autoSignalTopics 自动订阅的话题（顺序即订阅清单展示序；清单与 Hub 缺省订阅共用 port 定义）。
func autoSignalTopics() []string {
	return port.AutoSignalTopics()
}

// SignalSession 实现 port.SignalSink：当前会话 ID（原子镜像，跨 goroutine 读安全）。
func (s *Session) SignalSession() conversation.ID { return s.LiveID() }

// SignalSubscriptions 实现 port.SignalSink：当前订阅集（自动订阅 + 显式订阅）。
func (s *Session) SignalSubscriptions() []port.SignalSubscription {
	subs := make([]port.SignalSubscription, 0, len(autoSignalTopics())+len(s.signalTopics))
	for _, t := range autoSignalTopics() {
		subs = append(subs, port.SignalSubscription{Topic: t})
	}
	for _, t := range s.signalTopics {
		subs = append(subs, port.SignalSubscription{Topic: t, Observe: !s.signalAuto})
	}
	return subs
}

// setSignalSubs 接上订阅清单来源（newSession 调用；仅接总线时设置）。
func (a *Agent) setSignalSubs(fn func() []port.SignalSubscription) { a.signalSubs = fn }

// bindSignals 接上信号总线（newSession 调用）：拷贝订阅配置并让 Agent 的 system 段
// 声明订阅清单（登记订阅者放在 openConversation 成功之后——构造失败不留空槽）。
// d.Signals 为 nil 时只存空值（请求体不变）。
func (s *Session) bindSignals(d SessionDeps) {
	s.signals = d.Signals
	s.signalTopics = append([]string(nil), d.SignalTopics...)
	s.signalAuto = d.SignalAuto
	s.signalLog = d.SignalLog
	if s.signals != nil {
		d.Agent.setSignalSubs(s.SignalSubscriptions)
	}
}

// registerSignals 会话成功打开后登记为总线订阅者（LiveID 已就位；失败路径不调用）。
func (s *Session) registerSignals() {
	if s.signals != nil {
		s.signals.Register(s)
	}
}

// signalNoteTopics 订阅清单进 system 的话题：只列真会投递的（observe 的不会到，不声明），
// 去重后按字典序排——同一订阅集产出同一段文字，不破坏前缀缓存。
func signalNoteTopics(subs []port.SignalSubscription) []string {
	seen := map[string]bool{}
	var out []string
	for _, sub := range subs {
		if sub.Observe || sub.Topic == "" || seen[sub.Topic] {
			continue
		}
		seen[sub.Topic] = true
		out = append(out, sub.Topic)
	}
	sort.Strings(out)
	return out
}

// DeliverSignal 实现 port.SignalSink：把已判定投递的信号翻译成注入并送入待实现队列。
//
// 翻译只填信号自带的署名/信任/载荷与目标会话，投递档位与起轮规则仍走既有默认表
// （resolveInjectDelivery / resolveInjectTrigger 按来源前缀），与迁移前的直接注入等价。
// 定向信号发到未打开的目标会话时，由代收槽的 landElsewhere 写到目标会话磁盘（D261）。
func (s *Session) DeliverSignal(ctx context.Context, sig port.Signal) error {
	in := port.Injection{
		Source:  sig.Source,
		Trust:   sig.Trust,
		Parts:   sig.Parts,
		Trigger: sig.Trigger,
		Session: sig.Session,
	}
	if sig.Await {
		return s.InjectAndWait(ctx, in)
	}
	if err := s.Inject(ctx, in); err != nil {
		return err
	}
	// 空闲唤醒：让入队的注入在会话空闲时也被排空（与既有 watcher 送达后敲醒同一语义）。
	if s.wake != nil {
		s.wake()
	}
	return nil
}
