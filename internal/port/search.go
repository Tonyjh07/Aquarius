package port

// search.go 跨会话搜索只读端口（P4-4）：界面在全部会话里按正文找一条旧回答的数据面。
//
// 为什么单立一个端口而不复用 SessionLister：列表快照是「已发布的不可变值」，UI 每帧无锁
// 读；搜索要逐会话读盘，是**耗时**操作——两件事的并发模型正好相反。本端口由调用方放进
// 后台 goroutine（界面帧循环不得直接调），结果回来后再投回窗口。
//
// 与命令面 `/search` 同一套扫描口径：标题 + 正文（text/doc）分片，思考与工具分片不作
// 命中来源；不建索引、不改存储格式、不引全文检索引擎。

import (
	"context"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// SearchQuery 一次跨会话搜索请求。
type SearchQuery struct {
	// Text 关键词：子串匹配、不分大小写（与 `/search` 缺省口径同一条）。
	Text string
	// Only 非空 = 只搜这一条会话（界面的「只看当前会话」）；空 = 全部会话。
	Only conversation.ID
	// Limit 命中上限（0 = 端口缺省）。标题命中与正文命中合计。
	Limit int
}

// SearchHit 一条命中。标题命中与正文命中同形：Message 为空表示「整条会话按标题命中」，
// 界面据此只切会话、不定位节点。
type SearchHit struct {
	Conversation conversation.ID
	Title        string
	Message      conversation.MessageID // 空 = 标题命中
	Role         conversation.Role
	// Snippet 命中处的一段上下文（已截断），供结果列表展示。
	Snippet string
	// At 命中节点的时间（标题命中时取会话最后更新时间）：结果行据此显示相对时间。
	At time.Time
}

// SearchReport 一次扫描的结果。
type SearchReport struct {
	Hits []SearchHit
	// Failed 载入失败的会话数（跳过继续，不中断整次搜索）。
	Failed int
	// More 超过上限被截掉的命中数（> 0 即「还有」；不保证是精确条数）。
	More int
}

// SessionSearcher 跨会话搜索只读端口（实现方 app、消费方 UI 适配器）。
//
// **会做 store I/O**：调用方必须把它放在后台 goroutine——与 SessionLister 的「快照读」
// 相反，在帧循环里直接调就是让输入跟着扫盘卡顿。
type SessionSearcher interface {
	SearchConversations(ctx context.Context, q SearchQuery) (SearchReport, error)
}
