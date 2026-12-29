package port

import (
	"context"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// signal.go 信号总线（BUS）的端口契约：世界发生的事经总线按订阅投递给会话。
//
// 两个东西分开：Signal 是「发生了一件事」（topic + 载荷 + 署名），Injection 是它落到
// 某个会话里的一种形态。Signal 到 Injection 的翻译发生在会话侧（只有会话知道自己的树、
// 路径与投递档位），总线只管路由、判据（订阅）与流水。
//
// 不变量（写在类型旁，不只写在实现里）：
//   - 订阅面 = 投递面：未订阅该 topic 的会话不产生 Inbox 条目、不落树、不进上下文，
//     只出现在全局流水的「命中订阅数」里。
//   - 只降级不丢弃：载荷超过 SignalPayloadLimit 截断并标 Truncated，不静默丢整条。
//   - 投递失败落 dead letter，不缓存、不重放。
//   - 订阅清单可以进 system（声明本会话能收什么），事件内容永远不进 system。

// 信号 topic 词表（设计 §2.3）。band 0 交互两类（user.message / confirm.reply）走既有
// 同步通道，不可订阅；其余为可订阅的主动性话题。
const (
	SignalUserMessage   = "user.message"
	SignalConfirmReply  = "confirm.reply"
	SignalJobDone       = "job.done"
	SignalJobFailed     = "job.failed"
	SignalDelegateDone  = "delegate.done"
	SignalWatchMatch    = "watch.match"
	SignalScheduleFire  = "schedule.fire"
	SignalGoalHeartbeat = "goal.heartbeat"
	SignalFileChanged   = "file.changed"
	SignalMCPNotify     = "mcp.notify"
	// SignalTaskDone / SignalTaskFailed 任务实际执行完的完成事件：载荷含任务、运行、
	// 状态、静默标记与会话摘要；skipped / gated 不发。
	SignalTaskDone   = "task.done"
	SignalTaskFailed = "task.failed"
)

// 载荷与 hop 上限（§2.8/§2.10）：超限截断标 Truncated；hop 超 SignalMaxHop 丢弃。
const (
	SignalPayloadLimit = 64 << 10
	SignalMaxHop       = 5
)

// 信号投递形态（§2.3 缺省投递）：进树（落 RoleInject 节点）与起轮由各 topic 缺省表定，
// 这里只记「只落树、不参与起轮」的观察态，以及正常投递。
const (
	// SignalAuthorityStatement 宿主事实陈述（任务终态、观察命中）。
	SignalAuthorityStatement = "statement"
	// SignalAuthorityRequest 请求式（对等 agent 转交）。
	SignalAuthorityRequest = "request"
	// SignalAuthorityData 外部数据（文件变化、MCP 通知）。
	SignalAuthorityData = "data"
)

// Signal 一条世界事件。值语义；发布方填好 Topic、Source、Trust、Parts、Session，
// 其余由总线补齐。
type Signal struct {
	// Topic 事件种类（见上方常量；或 plugin.<名>.<topic> / peer.* 命名空间）。
	Topic string
	// Source 署名来源（`job:<id>` / `poller:<id>` / `delegate:<agent>`）：只作展示与
	// 审计，不参与信任判定（信任由 Trust 显式声明，D170）。
	Source string
	// Trust 信任级：宿主事实（任务/观察）用 TrustHost；外部代理正文用 TrustExternal。
	Trust TrustLevel
	// Authority 权威级（statement/request/data）：给审计与后续闸门读，1.8 不据此改行为。
	Authority string
	// Parts 载荷分片（与注入同一套分片规则：只许 text/image/audio/doc）。
	Parts []conversation.Part
	// At 事件发生时间（零值 = 发布时刻）。流水与 dead letter 以它为准，不用「当前时间」；
	// 落树节点的 CreatedAt 仍由会话时钟记录（事件时间渲染随后续批）。
	At time.Time
	// Session 定向目标会话（job/watch/delegate 这类归属明确的信号必填）；空 = 广播给
	// 所有订阅了该 topic 的会话（1.8 的生产者都走定向）。
	Session conversation.ID
	// Hop 自主轮链深度（§2.10）：发布方不填（0）；由需要 hop 语义的上游（AUTO）递增。
	Hop int
	// Trigger 覆盖落树/接轮后的起轮规则（nil = 按 Source 默认表）；观察器失败/恢复
	// 报告用 false。
	Trigger *bool
	// Await 等送达并写入磁盘再返回（任务收尾报告销账要用，D264）：投递走带回执的
	// 路径；false 时入队即返回。
	Await bool
}

// AutoSignalTopics 自动订阅的话题（既有生产者迁移后的缺省投递面：任务终态、观察命中、
// 转交完成）；Hub 的缺省订阅与 Session 的订阅集共用这一份清单。
func AutoSignalTopics() []string {
	return []string{SignalJobDone, SignalJobFailed, SignalWatchMatch, SignalDelegateDone}
}

// SignalSubscription 一个会话对某个 topic 的订阅状态。
type SignalSubscription struct {
	Topic string
	// Observe 只记录不投递（observe 模式）：判据照跑、进流水，但不落树、不进上下文、
	// 不起轮（§3.6）。
	Observe bool
}

// SignalSink 会话侧的订阅者（实现方是 app.Session）。Hub 在发布 goroutine 里调用：
// 除 SignalSession/SignalSubscriptions 只读原子快照外，DeliverSignal 只做非阻塞入队
// （树变更仍只发生在会话 goroutine，§7.5）。
type SignalSink interface {
	// SignalSession 当前会话 ID（原子镜像：跨 goroutine 读安全）。
	SignalSession() conversation.ID
	// SignalSubscriptions 当前订阅集（自动订阅 + 显式订阅）。每次发布现取，订阅变化
	// 不必通知总线。
	SignalSubscriptions() []SignalSubscription
	// DeliverSignal 把一条已判定要投递的信号送进会话（非阻塞入队；Await 时等写盘回执）。
	DeliverSignal(ctx context.Context, sig Signal) error
}

// SignalBus 信号总线端口（生产者侧）：进程级单例，由装配根创建并注入给生产者
// （任务/观察/转交观察者、后续的插件与 AUTO）。
type SignalBus interface {
	Publish(ctx context.Context, sig Signal) error
}

// SignalObserver 总线旁路观察者（任务触发器）：不看会话订阅，按 topic 与来源前缀
// 自行筛选；在发布 goroutine 里被同步调用，实现只该做非阻塞入队。
type SignalObserver interface {
	ObserveSignal(ctx context.Context, sig Signal)
}

// SignalHub 总线注册面（装配根与会话使用）：Hub 实现 SignalBus 与订阅注册。
type SignalHub interface {
	SignalBus
	// Register 登记一个订阅者（重复登记同一指针幂等）。
	Register(sink SignalSink)
	// Unregister 摘除一个订阅者。
	Unregister(sink SignalSink)
}

// SignalObserverHub 旁路观察者注册面（任务触发器使用）：与订阅面分开，
// 观察者不占会话订阅、不进流水命中数。
type SignalObserverHub interface {
	// RegisterObserver 登记旁路观察者（重复登记幂等）。
	RegisterObserver(obs SignalObserver)
	// UnregisterObserver 摘除旁路观察者。
	UnregisterObserver(obs SignalObserver)
}

// SignalRecord 全局流水的一条（append-only，不进任何会话上下文；只服务 /signal、
// dead letter 定位与对账）。
type SignalRecord struct {
	At        time.Time       `json:"at"`
	Topic     string          `json:"topic"`
	Source    string          `json:"source,omitempty"`
	Session   conversation.ID `json:"session,omitempty"`
	Hits      int             `json:"hits"`                // 命中几条订阅（含 observe）
	Delivered int             `json:"delivered,omitempty"` // 实际投递成功数
	Observe   bool            `json:"observe,omitempty"`   // 只被 observe 订阅命中
	Truncated bool            `json:"truncated,omitempty"` // 载荷超限被截断
	Text      string          `json:"text,omitempty"`      // 载荷摘要（截短，只作定位）
}

// SignalDeadLetter 一条投递失败记录（会话已关闭/删除、队列持续满等）；不缓存、不重放。
type SignalDeadLetter struct {
	At      time.Time       `json:"at"`
	Topic   string          `json:"topic"`
	Source  string          `json:"source,omitempty"`
	Session conversation.ID `json:"session,omitempty"`
	Error   string          `json:"error"`
	Text    string          `json:"text,omitempty"`
}

// SignalQuery 流水查询（/signal 与 signal_history 共用）。
type SignalQuery struct {
	// Topic 精确匹配（空 = 全部）。
	Topic string
	// Since 只取该时刻及之后的记录（零值 = 最近 Days 天；Days <= 0 取 7 天）。
	Since time.Time
	// Days Since 为零时回溯的天数（上限 30）。
	Days int
	// Text 子串过滤（不区分大小写，匹配摘要/来源/topic；空 = 不过滤）。
	Text string
	// Limit 最多返回条数（<=0 取 200；上限 1000）。结果按时间倒序（最新在前）。
	Limit int
}

// SignalHistory 流水查询面（由 Hub 实现）：只读，供 /signal 命令与 signal_history 工具。
type SignalHistory interface {
	History(ctx context.Context, q SignalQuery) ([]SignalRecord, error)
	DeadLetters(ctx context.Context, limit int) ([]SignalDeadLetter, error)
}

// signalTopics 已知 topic 词表。
var signalTopics = map[string]struct{}{
	SignalUserMessage:   {},
	SignalConfirmReply:  {},
	SignalJobDone:       {},
	SignalJobFailed:     {},
	SignalDelegateDone:  {},
	SignalWatchMatch:    {},
	SignalScheduleFire:  {},
	SignalGoalHeartbeat: {},
	SignalFileChanged:   {},
	SignalMCPNotify:     {},
	SignalTaskDone:      {},
	SignalTaskFailed:    {},
}

// ValidSignalTopic 判定一个 topic 是否属于已知词表或命名空间（plugin.<名>.<topic> / peer.*）。
func ValidSignalTopic(topic string) bool {
	if _, ok := signalTopics[topic]; ok {
		return true
	}
	if strings.HasPrefix(topic, "peer.") {
		return validTopicSuffix(strings.TrimPrefix(topic, "peer."))
	}
	if rest, ok := strings.CutPrefix(topic, "plugin."); ok {
		name, sub, found := strings.Cut(rest, ".")
		return found && validTopicSegment(name) && validTopicSuffix(sub)
	}
	return false
}

// SubscribableSignalTopic 该 topic 能否出现在订阅清单里：交互两类（band 0）由既有同步
// 通道处理，不允许订阅（§2.2 主动性不许碰）。
func SubscribableSignalTopic(topic string) bool {
	if topic == SignalUserMessage || topic == SignalConfirmReply {
		return false
	}
	return ValidSignalTopic(topic)
}

// SubscribableSignalTopics 可订阅话题的稳定清单（设置窗多选与校验共用）：自动订阅四类
// 在前，其后是其余主动性话题；交互两类不在其中（由 SubscribableSignalTopic 拒收）。
func SubscribableSignalTopics() []string {
	return []string{
		SignalJobDone, SignalJobFailed, SignalWatchMatch, SignalDelegateDone,
		SignalScheduleFire, SignalGoalHeartbeat, SignalFileChanged,
		SignalMCPNotify, SignalTaskDone, SignalTaskFailed,
	}
}

// validTopicSegment 插件名/首段：字母数字下划线连字符，1..64。
func validTopicSegment(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// validTopicSuffix 话题余下部分（可带一级或多级点分）：字母数字下划线连字符点，1..128。
func validTopicSuffix(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}
