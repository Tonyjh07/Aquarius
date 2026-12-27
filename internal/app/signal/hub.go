// Package signal 信号总线（BUS）：进程级 Hub 把世界事件按会话订阅投递到会话，并写全局流水。
//
// 分层（设计 §2.5，落在 D406 的 app 子包）：值类型与接口在 internal/port，Hub 与 Inbox
// 语义在这里（独立小包，-race 秒级），app 主包只经 port.SignalHub 发布，boot 负责装配。
// Hub 不持有 *Session，只持 port.SignalSink；树变更永远发生在会话 goroutine（§7.5）。
package signal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 缺省参数：与既有注入重试同一量级（3 次、1 秒线性退避）。
const (
	defaultRetainDays = 30
	defaultMaxPerDay  = 50000
	defaultAttempts   = 3
	defaultRetryStep  = time.Second
)

// Options Hub 装配参数（全部由装配根注入）。
type Options struct {
	// Dir 流水与 dead letter 目录（`<profile>/signals`）；空 = 不落盘（只留内存行为）。
	Dir string
	// Log 运行日志（上下文固定 signal）；nil = 丢弃。
	Log port.Log
	// Now 时钟（测试注入；nil = time.Now）。
	Now func() time.Time
	// RetainDays 按日流水的保留天数（<=0 取 30）。
	RetainDays int
	// MaxPerDay 单日流水行数上限（<=0 取 50000）：超过后当日不再写，防磁盘失控。
	MaxPerDay int
	// Attempts 投递失败（队列满等）的重试次数（<=0 取 3）。
	Attempts int
	// Step 重试步进（<=0 取 1 秒；第 n 次失败后等 n*Step）。
	Step time.Duration
	// Sleep 覆盖重试等待（测试注入；nil = 可取消的 time.After）。
	Sleep func(ctx context.Context, d time.Duration) bool
	// DefaultSubs 未打开会话的缺省订阅集（没有活槽可问时用来判断「这话题该不该收」，
	// 也是投递到从未打开过的会话时唯一的订阅依据）。nil = 仅自动订阅四类。
	DefaultSubs func() []port.SignalSubscription
}

// Hub 信号总线（进程级一个）：订阅注册表、发布路由、重试投递、全局流水与 dead letter。
type Hub struct {
	opts Options

	mu        sync.RWMutex
	sinks     []port.SignalSink
	observers []port.SignalObserver

	// 流水写状态（writeMu 保护 appendRecord/appendDeadLetter 的计数与打开）。
	writeMu         sync.Mutex
	recordDay       string
	recordLines     int
	limitLogged     bool
	recordErrLogged bool
}

var (
	_ port.SignalHub         = (*Hub)(nil)
	_ port.SignalObserverHub = (*Hub)(nil)
	_ port.SignalHistory     = (*Hub)(nil)
)

// New 创建总线并清理过期流水；目录不存在时等第一次写入再建（只读装配不碰磁盘）。
func New(opts Options) *Hub {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.RetainDays <= 0 {
		opts.RetainDays = defaultRetainDays
	}
	if opts.MaxPerDay <= 0 {
		opts.MaxPerDay = defaultMaxPerDay
	}
	if opts.Attempts <= 0 {
		opts.Attempts = defaultAttempts
	}
	if opts.Step <= 0 {
		opts.Step = defaultRetryStep
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepCtx
	}
	h := &Hub{opts: opts}
	if h.opts.Dir != "" {
		h.pruneRecords()
	}
	return h
}

// sleepCtx 可被取消的重试等待；返回 false = ctx 已取消。
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Register 登记订阅者（同一指针重复登记幂等）。
func (h *Hub) Register(sink port.SignalSink) {
	if h == nil || sink == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.sinks {
		if s == sink {
			return
		}
	}
	h.sinks = append(h.sinks, sink)
}

// Unregister 摘除订阅者（按指针身份）。
func (h *Hub) Unregister(sink port.SignalSink) {
	if h == nil || sink == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, s := range h.sinks {
		if s == sink {
			h.sinks = append(h.sinks[:i], h.sinks[i+1:]...)
			return
		}
	}
}

// RegisterObserver 登记旁路观察者（同一指针重复登记幂等）。
func (h *Hub) RegisterObserver(obs port.SignalObserver) {
	if h == nil || obs == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, o := range h.observers {
		if o == obs {
			return
		}
	}
	h.observers = append(h.observers, obs)
}

// UnregisterObserver 摘除旁路观察者（按指针身份）。
func (h *Hub) UnregisterObserver(obs port.SignalObserver) {
	if h == nil || obs == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, o := range h.observers {
		if o == obs {
			h.observers = append(h.observers[:i], h.observers[i+1:]...)
			return
		}
	}
}

// notifyObservers 把已校验的信号交给旁路观察者：先拷一份名单再锁外调用，
// 免得观察者回调总线时在同一把锁上死锁。
func (h *Hub) notifyObservers(ctx context.Context, sig port.Signal) {
	h.mu.RLock()
	obs := append([]port.SignalObserver(nil), h.observers...)
	h.mu.RUnlock()
	for _, o := range obs {
		o.ObserveSignal(ctx, sig)
	}
}

// Publish 发布一条信号：校验 → 截断 → 按订阅投递（定向只给目标会话；广播逐订阅者）→
// 写流水（含命中数/投递数/观察标记）→ 失败落 dead letter。返回第一个投递错误（若有），
// 流水写盘失败只记日志不影响返回。旁路观察者（任务触发器）验过与截断后收到同一份信号。
func (h *Hub) Publish(ctx context.Context, sig port.Signal) error {
	if h == nil {
		return errors.New("signal: hub is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rec, drop, err := h.prepare(&sig)
	if err != nil {
		return err
	}
	if drop {
		// hop 超限：丢弃并只在流水留痕（§2.10）；判据与投递都不做。
		h.appendRecord(rec)
		return nil
	}
	h.mu.RLock()
	sinks := append([]port.SignalSink(nil), h.sinks...)
	h.mu.RUnlock()
	if sig.Session != "" {
		err = h.publishTargeted(ctx, sig, sinks, &rec)
	} else {
		err = h.publishBroadcast(ctx, sig, sinks, &rec)
	}
	h.appendRecord(rec)
	h.notifyObservers(ctx, sig)
	return err
}

// prepare 校验 topic、补事件时间、截断超限载荷并建流水骨架；hop 超限时 drop = true
// （调用方写流水后直接返回）。
func (h *Hub) prepare(sig *port.Signal) (rec port.SignalRecord, drop bool, err error) {
	sig.Topic = strings.TrimSpace(sig.Topic)
	if !port.ValidSignalTopic(sig.Topic) {
		return rec, false, fmt.Errorf("signal: unknown topic %q", sig.Topic)
	}
	if sig.At.IsZero() {
		sig.At = h.now()
	}
	sig.Source = strings.TrimSpace(sig.Source)
	rec = port.SignalRecord{
		At:      sig.At,
		Topic:   sig.Topic,
		Source:  sig.Source,
		Session: sig.Session,
		Text:    summarize(sig.Parts),
	}
	if payloadBytes(sig.Parts) > port.SignalPayloadLimit {
		sig.Parts, _ = truncateParts(sig.Parts, port.SignalPayloadLimit)
		rec.Truncated = true
	}
	return rec, sig.Hop > port.SignalMaxHop, nil
}

// publishTargeted 定向投递：只投给目标会话；目标未打开（没有活槽）时交给任一活槽代收
// （异地落盘，与 D261 既有注入语义一致）；一个活槽都没有才落 dead letter。
func (h *Hub) publishTargeted(ctx context.Context, sig port.Signal, sinks []port.SignalSink, rec *port.SignalRecord) error {
	var target, relay port.SignalSink
	for _, s := range sinks {
		id := s.SignalSession()
		if id == "" {
			continue // 尚未绑定会话 ID 的槽不能代收（会投进没人排空的队列）
		}
		if id == sig.Session {
			target = s
			break
		}
		if relay == nil {
			relay = s
		}
	}
	subs := h.defaultSubs()
	if target != nil {
		subs = target.SignalSubscriptions()
	}
	matched, deliver := matchSubscriptions(subs, sig.Topic)
	if !matched {
		return nil
	}
	rec.Hits = 1
	if !deliver {
		rec.Observe = true
		return nil
	}
	sink := target
	if sink == nil {
		sink = relay
	}
	if sink == nil {
		err := errors.New("no active session to receive the signal")
		h.fail(ctx, sig.Session, sig, err, rec.Text)
		return fmt.Errorf("signal %s: no active session for %s", sig.Topic, sig.Session)
	}
	if err := h.deliver(ctx, sink, sig); err != nil {
		h.fail(ctx, sig.Session, sig, err, rec.Text)
		return err
	}
	rec.Delivered = 1
	return nil
}

// publishBroadcast 广播投递：每个订阅者各一条判据与投递（§2.9），未订阅者不占命中数。
func (h *Hub) publishBroadcast(ctx context.Context, sig port.Signal, sinks []port.SignalSink, rec *port.SignalRecord) error {
	var firstErr error
	observeOnly := false
	for _, s := range sinks {
		if s.SignalSession() == "" {
			continue
		}
		matched, deliver := matchSubscriptions(s.SignalSubscriptions(), sig.Topic)
		if !matched {
			continue
		}
		rec.Hits++
		if !deliver {
			observeOnly = true
			continue
		}
		if err := h.deliver(ctx, s, sig); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			h.fail(ctx, s.SignalSession(), sig, err, rec.Text)
			continue
		}
		rec.Delivered++
	}
	if rec.Delivered == 0 && observeOnly {
		rec.Observe = true
	}
	return firstErr
}

// deliver 把信号交给一个订阅者，队列满等即时失败按 §2.8 的有限重试退避再试。
// ctx 取消/超时不再重试；若这次失败本身带回了真实错误就保留它（dead letter 记真因，
// 不只剩 context canceled）。
func (h *Hub) deliver(ctx context.Context, sink port.SignalSink, sig port.Signal) error {
	var err error
	for attempt := 0; attempt < h.opts.Attempts; attempt++ {
		if cerr := ctx.Err(); cerr != nil {
			if err != nil {
				return err
			}
			return cerr
		}
		err = sink.DeliverSignal(ctx, sig)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		if attempt+1 < h.opts.Attempts && !h.opts.Sleep(ctx, time.Duration(attempt+1)*h.opts.Step) {
			return err
		}
	}
	return err
}

// fail 投递失败：写 dead letter（带目标会话与实际错误）并记 warn 日志。
func (h *Hub) fail(_ context.Context, session conversation.ID, sig port.Signal, err error, summary string) {
	h.appendDeadLetter(port.SignalDeadLetter{
		At:      h.now(),
		Topic:   sig.Topic,
		Source:  sig.Source,
		Session: session,
		Error:   err.Error(),
		Text:    summary,
	})
	h.logf(port.LogWarn, "log.signal.deliver_failed", "log.act.dropped",
		"topic", sig.Topic, "session", session, "err", err)
}

// matchSubscriptions 该会话的订阅集是否命中 topic，以及是否真投递（只被 Observe 命中 =
// 记录但不投递）。任一非观察命中即可投（自动订阅与显式订阅同时存在时自动订阅优先）。
func matchSubscriptions(subs []port.SignalSubscription, topic string) (matched, deliver bool) {
	for _, sub := range subs {
		if sub.Topic != topic {
			continue
		}
		matched = true
		if !sub.Observe {
			return true, true
		}
	}
	return matched, false
}

// defaultSubs 未打开会话的缺省订阅集：自动订阅四类 + 装配根给的显式订阅。
func (h *Hub) defaultSubs() []port.SignalSubscription {
	subs := make([]port.SignalSubscription, 0, len(port.AutoSignalTopics())+1)
	for _, t := range port.AutoSignalTopics() {
		subs = append(subs, port.SignalSubscription{Topic: t})
	}
	if h.opts.DefaultSubs != nil {
		subs = append(subs, h.opts.DefaultSubs()...)
	}
	return subs
}

// logf 一条运行日志：上下文固定 signal；nil 日志丢弃。
func (h *Hub) logf(lv port.LogLevel, event, act string, kv ...any) {
	if h.opts.Log == nil {
		return
	}
	h.opts.Log(lv, "signal", event, act, kv...)
}

func (h *Hub) now() time.Time {
	if h.opts.Now != nil {
		return h.opts.Now()
	}
	return time.Now()
}

func (h *Hub) retainDays() int {
	if h.opts.RetainDays > 0 {
		return h.opts.RetainDays
	}
	return defaultRetainDays
}

func (h *Hub) maxPerDay() int {
	if h.opts.MaxPerDay > 0 {
		return h.opts.MaxPerDay
	}
	return defaultMaxPerDay
}
