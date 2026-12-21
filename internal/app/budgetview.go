package app

// budgetview.go `/usage` 的每日预算行（BUDGET）：今日用量、全局/会话上限、软线与跨币种
// 排除次数。数字与闸门读同一份 BudgetStatus，所以 /usage 说「到线了」时闸门一定也认。

import (
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// budgetUsageLine 拼 /usage 的预算行；未设上限且今日无花费时返回空串（旧输出不变）。
func budgetUsageLine(st *port.BudgetStatus) string {
	if st == nil {
		return ""
	}
	hasCaps := st.GlobalDaily > 0 || st.SessionDaily > 0
	if !hasCaps && len(st.Today) == 0 {
		return ""
	}
	amount := fmtMoneyList(st.Today)
	if amount == "" {
		amount = fmtMoney(0, st.Currency)
	}
	details := make([]string, 0, 4)
	if hasCaps {
		details = append(details, budgetCapPart(st, port.BudgetScopeGlobal))
		details = append(details, budgetCapPart(st, port.BudgetScopeSession))
		if st.SoftRatio > 0 && st.SoftRatio < 1 {
			details = append(details, i18n.Tf("session.usage.budget_soft", "pct", fmt.Sprintf("%.0f", st.SoftRatio*100)))
		}
	} else {
		details = append(details, i18n.T("session.usage.budget_no_caps"))
	}
	if st.ExcludedCalls > 0 {
		details = append(details, i18n.Tf("session.usage.budget_excluded", "n", fmt.Sprint(st.ExcludedCalls)))
	}
	return i18n.Tf("session.usage.budget_today", "amount", amount,
		"detail", strings.Join(details, i18n.T("session.usage.budget_sep")))
}

// budgetCapPart 单个作用域的上限/已花与占比；该档未设上限时明说「未设」。
func budgetCapPart(st *port.BudgetStatus, scope string) string {
	var spent, limit float64
	var on, off string
	if scope == port.BudgetScopeGlobal {
		spent, limit = st.GlobalSpent, st.GlobalDaily
		on, off = "session.usage.budget_global", "session.usage.budget_global_none"
	} else {
		spent, limit = st.SessionSpent, st.SessionDaily
		on, off = "session.usage.budget_session", "session.usage.budget_session_none"
	}
	if limit <= 0 {
		return i18n.T(off)
	}
	pct := 0.0
	if limit > 0 {
		pct = 100 * spent / limit
	}
	return i18n.Tf(on,
		"spent", fmtMoney(spent, st.Currency),
		"limit", fmtMoney(limit, st.Currency),
		"pct", fmt.Sprintf("%.0f", pct))
}
