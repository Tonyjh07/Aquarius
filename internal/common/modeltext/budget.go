package modeltext

import "fmt"

// budgetStopNoteFmt 每日预算到线时的可见记录正文（BUDGET）：带作用域、软/硬线、已花与上限，
// 并明确禁止自动重试。参数顺序：scope、line、spent、limit。
const budgetStopNoteFmt = "This turn stopped before the next model request because today's %s budget %s " +
	"was reached (%s spent of %s limit). Do not retry automatically; wait for the user to raise the " +
	"budget or for the next day."

// BudgetStopNote 预算停止记录正文（BUDGET）。
func BudgetStopNote(scope, line, spent, limit string) string {
	return fmt.Sprintf(budgetStopNoteFmt, scope, line, spent, limit)
}
