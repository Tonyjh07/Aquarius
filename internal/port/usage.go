package port

// usage.go 用量与成本的只读面（USAGEUI，P4-7）：历史窗用量视图的数据源。
//
// 与 SessionLister / TrashLister 的关键区别：**这个端口会读盘**。会话口径要读当前会话，
// 本月累计与分项要读窗口内的全部会话——一次汇总在百会话量级是「一两秒」的量级，放帧循环
// 里就是让开窗跟着扫盘卡。调用方必须把它放进后台 goroutine（与 SessionSearcher 同一条
// 规矩），结果回投后再画。
//
// 口径与 `/cost` 严格同源（D302/D391）：会话行 = 当前路径（`/cost` 缺省视角、`/usage`
// 的累计）；本月行与分项 = 全部节点含放弃分支（`/cost model` / `/cost day` 的算法）。
// 界面对同一个数不能有第二套算法——那是最难查的一类分叉。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// UsageGroup 一组用量（同一口径下的合计）。
//
// **token 与次数不按币种拆**：币种只影响金额，把输入 token 按币种分成两行是拿币种去
// 解释一件与它无关的事。所以金额是 Money 切片（单币种就一项，多币种各一项、降序），
// 其余各格是这一组的合计。
//
// 没有金额而有 Uncosted：**两者是两件事**。「未配置单价」不是「免费」（D205），
// 展示侧据此在金额位写「未折算」而不是 $0.0000。
type UsageGroup struct {
	// Key 分组键：会话行与本月行为空；分项行为 provider 名（空串 = 未归属）。
	Key string
	In  int
	Out int
	// CacheRead 命中缓存的输入 tokens（已含在 In 里，D308）。
	CacheRead int
	// CacheWrite / CacheWrite5m / CacheWrite1h 缓存写入（D392，三格不重叠，已含在 In 里）。
	CacheWrite   int
	CacheWrite5m int
	CacheWrite1h int
	// Calls 带用量的生成次数（没有 token 的节点不算一次调用）。
	Calls int
	// Money 已折算的金额，**按币种分开**（D392：不跨币种相加、不乘汇率）。只读节点上
	// 已记的 CostUSD（D205 在写节点时折过），这里只是求和。空 = 一次都没折算。
	Money []UsageMoney
	// Uncosted 有 token 但没折算成金额的次数（该次生成时单价未声明）。
	Uncosted int
}

// UsageSnapshot 一次汇总的结果。
type UsageSnapshot struct {
	// Session 当前会话（**当前路径**上的用量）：与 `/cost` 缺省视角、`/usage` 的累计同源。
	Session UsageGroup
	// Month 本月累计：跨会话、**全部节点**（含放弃分支——放弃分支也真花过钱）。
	Month UsageGroup
	// Providers 本月按 provider 分项（模型 → provider 由装配根的配置映射给出）。
	// 合计恒等于 Month：同一批节点、同一个窗口，分开加与一起加必须相等。
	Providers []UsageGroup
	// MonthLabel 本月的时间标签（`2006-01`），展示用（`月` 的边界随本地时区定）。
	MonthLabel string
}

// UsageReader 用量统计只读端口（实现方 app，消费方 UI 适配器）。
//
// session 是当前会话的 ID（空 = 没有当前会话，只给本月与分项）。**调用方传 ID 而不是让
// app 读「当前会话」**：这个方法跑在界面起的后台 goroutine 里，读 s.cur 会与 `/switch`
// 换指针竞态（与 SessionSearcher 同一条理由，-race 立刻红）。
type UsageReader interface {
	Usage(ctx context.Context, session conversation.ID) (UsageSnapshot, error)
}
