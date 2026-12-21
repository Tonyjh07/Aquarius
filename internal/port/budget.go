package port

import "github.com/Tonyjh07/Aquarius/internal/domain/conversation"

// budget.go 每日花费预算（BUDGET）的端口契约。
//
// 预算是「今天已经花了多少」的闸门：预算绑单一币种，跨币种调用不换算、不计入上限，
// 只在展示时单列次数。用量以日报台账为准，不从会话树重算：树可以被删改、导入导出，
// 预算不能随树回退或换机清零。

// BudgetLimits 归一后的预算配置（config budget 段）。
type BudgetLimits struct {
	// Currency 预算绑定的币种（大写三字母，空 = USD）。只有该币种的模型调用计入上限。
	Currency string
	// Daily 全局日预算上限（0 = 不设；负数在配置校验阶段拒绝）。
	Daily float64
	// SessionDaily 单会话日预算上限（0 = 不设；负数在配置校验阶段拒绝）。
	// 与全局上限同时设置时取更紧的一档。
	SessionDaily float64
	// SoftRatio 软线比例（0<r<=1；缺省 0.8）。花费达到上限的该比例即提前停。
	SoftRatio float64
}

// 预算停止的作用域与档位。
const (
	BudgetScopeGlobal  = "global"
	BudgetScopeSession = "session"
	BudgetLevelSoft    = "soft"
	BudgetLevelHard    = "hard"
)

// BudgetStatus 当日用量与预算状态（/usage 展示与闸门判断共用同一份快照）。
type BudgetStatus struct {
	Day          string
	Currency     string
	SoftRatio    float64
	GlobalDaily  float64
	SessionDaily float64
	GlobalSpent  float64 // 预算币种今日全局已花
	SessionSpent float64 // 预算币种今日本会话已花
	// Today 今日各币种支出（金额降序，金额为 0 的币种不列）。
	Today []UsageMoney
	// ExcludedCalls 今日其他币种调用次数（未计入预算；按写入轮次计数）。
	ExcludedCalls int
}

// BudgetStop 触发预算闸门的判据（哪一档、软线还是硬线、已花与上限）。
type BudgetStop struct {
	Scope     string // BudgetScopeGlobal / BudgetScopeSession
	Level     string // BudgetLevelSoft / BudgetLevelHard
	Currency  string
	Spent     float64
	Limit     float64
	Threshold float64 // 实际触发的阈值（软线 = Limit*SoftRatio，硬线 = Limit）
}

// Budget 每日预算台账的消费面（app 侧 Agent 在每次模型请求前 Check、每轮生成后 Record）。
// 实现必须并发安全：服务器角色有多个会话槽共享同一份台账。
type Budget interface {
	Check(session conversation.ID) (BudgetStatus, *BudgetStop, error)
	Record(session conversation.ID, usage conversation.Usage) error
	Status(session conversation.ID) (BudgetStatus, error)
}
