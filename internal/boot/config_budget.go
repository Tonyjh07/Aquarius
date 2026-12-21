package boot

// config_budget.go 每日花费预算（BUDGET）配置段：budget.{currency,daily,session_daily,soft_ratio}。
//
// 预算绑单一币种、不做汇率换算：只有该币种的模型调用计入上限，其他币种只单列次数。
// 上限 0/缺失 = 不设；软线比例缺省 0.8，到软线就在下一次模型请求前停，留出余量不撞硬上限。

import (
	"errors"
	"math"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type budgetConfig struct {
	// Currency 预算币种（三字母 ISO-4217，空 = USD）。
	Currency string `json:"currency,omitempty"`
	// Daily 全局日预算上限（<=0 = 不设）。
	Daily float64 `json:"daily,omitempty"`
	// SessionDaily 单会话日预算上限（<=0 = 不设）。
	SessionDaily float64 `json:"session_daily,omitempty"`
	// SoftRatio 软线比例（0<r<=1，0/缺失 = 0.8）。到这条线即提前停。
	SoftRatio float64 `json:"soft_ratio,omitempty"`
}

const budgetDefaultSoftRatio = 0.8

// normalizeBudget 归一币种、补软线缺省并拦住非法值（启动 fail-fast）。
func (c *fileConfig) normalizeBudget() error {
	b := &c.Budget
	b.Currency = strings.ToUpper(strings.TrimSpace(b.Currency))
	if b.Currency == "" {
		b.Currency = port.CurrencyUSD
	}
	if !isCurrencyCode(b.Currency) {
		return errors.New(i18n.Tf("cmd.config.err.budget_currency", "cur", b.Currency))
	}
	if b.Daily < 0 || b.SessionDaily < 0 || math.IsNaN(b.Daily) || math.IsNaN(b.SessionDaily) ||
		math.IsInf(b.Daily, 0) || math.IsInf(b.SessionDaily, 0) {
		return errors.New(i18n.T("cmd.config.err.budget_negative"))
	}
	if b.SoftRatio == 0 {
		b.SoftRatio = budgetDefaultSoftRatio
	}
	if math.IsNaN(b.SoftRatio) || b.SoftRatio <= 0 || b.SoftRatio > 1 {
		return errors.New(i18n.Tf("cmd.config.err.budget_soft", "ratio", b.SoftRatio))
	}
	return nil
}

// budgetLimits 转成端口层使用的归一配置。
func (c *fileConfig) budgetLimits() port.BudgetLimits {
	return port.BudgetLimits{
		Currency:     port.NormalizeCurrency(c.Budget.Currency),
		Daily:        c.Budget.Daily,
		SessionDaily: c.Budget.SessionDaily,
		SoftRatio:    c.Budget.SoftRatio,
	}
}
