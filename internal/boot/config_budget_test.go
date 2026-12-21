package boot

// config_budget_test.go 每日花费预算（BUDGET）配置段：缺省归一、合法值与非法值 fail-fast。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestNormalizeBudgetDefaults 未写 budget 段：币种 USD、软线 0.8、上限 0（不设）。
func TestNormalizeBudgetDefaults(t *testing.T) {
	var cfg fileConfig
	if err := cfg.normalizeBudget(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cfg.Budget.Currency != port.CurrencyUSD || cfg.Budget.SoftRatio != 0.8 ||
		cfg.Budget.Daily != 0 || cfg.Budget.SessionDaily != 0 {
		t.Fatalf("缺省归一 = %+v", cfg.Budget)
	}
	lim := cfg.budgetLimits()
	if lim.Currency != "USD" || lim.SoftRatio != 0.8 || lim.Daily != 0 || lim.SessionDaily != 0 {
		t.Fatalf("budgetLimits = %+v", lim)
	}
}

// TestNormalizeBudgetFromJSON JSON 里的币种去空白转大写，数值原样带到端口层。
func TestNormalizeBudgetFromJSON(t *testing.T) {
	raw := `{"budget":{"currency":" cny ","daily":20,"session_daily":8,"soft_ratio":0.5}}`
	var cfg fileConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if err := cfg.normalizeBudget(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	lim := cfg.budgetLimits()
	want := port.BudgetLimits{Currency: "CNY", Daily: 20, SessionDaily: 8, SoftRatio: 0.5}
	if lim != want {
		t.Fatalf("budgetLimits = %+v, want %+v", lim, want)
	}
}

// TestNormalizeBudgetRejectsBadValues 非法币种、负上限、越界软线启动即报。
func TestNormalizeBudgetRejectsBadValues(t *testing.T) {
	cases := []struct {
		name string
		cfg  budgetConfig
		want string
	}{
		{name: "币种不是三字母", cfg: budgetConfig{Currency: "US"}, want: `budget.currency "US"`},
		{name: "币种带数字", cfg: budgetConfig{Currency: "U1D"}, want: `budget.currency "U1D"`},
		{name: "全局日上限为负", cfg: budgetConfig{Daily: -1}, want: "budget.daily"},
		{name: "会话日上限为负", cfg: budgetConfig{SessionDaily: -0.5}, want: "budget.daily"},
		{name: "软线为负", cfg: budgetConfig{SoftRatio: -0.1}, want: "budget.soft_ratio"},
		{name: "软线大于一", cfg: budgetConfig{SoftRatio: 1.01}, want: "budget.soft_ratio"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fileConfig{Budget: tc.cfg}
			err := cfg.normalizeBudget()
			if err == nil {
				t.Fatalf("应报错：%+v", tc.cfg)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %q, want 包含 %q", err, tc.want)
			}
		})
	}
}

// TestNormalizeBudgetSoftRatioOne 软线 1 是合法值（只在硬线才停）。
func TestNormalizeBudgetSoftRatioOne(t *testing.T) {
	cfg := fileConfig{Budget: budgetConfig{SoftRatio: 1}}
	if err := cfg.normalizeBudget(); err != nil {
		t.Fatalf("soft_ratio=1 应合法：%v", err)
	}
	if cfg.Budget.SoftRatio != 1 || cfg.budgetLimits().SoftRatio != 1 {
		t.Fatalf("soft_ratio = %v", cfg.Budget.SoftRatio)
	}
}
