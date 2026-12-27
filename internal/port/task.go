package port

import "context"

// task.go AUTO 任务执行用的上下文标记（port 层只放跨层通道，任务定义与调度在
// internal/app/task）：任务发起的一轮一律非交互，确认/提问按无人值守当场拒绝；
// 单次运行预算通过 ctx 交给 Agent 的请求边界闸门。

type taskRunKey struct{}

// WithTaskRun 标记本轮由任务发起：确认链与提问链按无人值守处理（矩阵外当场拒绝，
// 不挂起）；脚本命令的破坏性二次确认同样按拒绝处理。
func WithTaskRun(ctx context.Context) context.Context {
	return context.WithValue(ctx, taskRunKey{}, true)
}

// TaskRunFrom 本轮是否由任务发起。
func TaskRunFrom(ctx context.Context) bool {
	v, _ := ctx.Value(taskRunKey{}).(bool)
	return v
}

type runBudgetKey struct{}

// WithRunBudgetUSD 给本轮设置单次花费上限（美元；0 = 不设）。Agent 在模型请求边界
// 检查本轮新增节点与当前缓冲的累计花费，到线即停并落可见记录。
func WithRunBudgetUSD(ctx context.Context, usd float64) context.Context {
	return context.WithValue(ctx, runBudgetKey{}, usd)
}

// RunBudgetUSD 取本轮单次预算上限（0 = 不设）。
func RunBudgetUSD(ctx context.Context) float64 {
	v, _ := ctx.Value(runBudgetKey{}).(float64)
	return v
}
