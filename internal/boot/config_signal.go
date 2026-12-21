package boot

// config_signal.go 信号（BUS）配置段 `signals`：显式订阅、模式与主动性额度/预算的形状。
//
// BUS 消费显式订阅与 mode（topics + auto/observe）；quota 与 budget 的形状在这里就校验
// 立住，由 AUTO 批消费——配置写错一律启动报错，不静默当没写（设计 3.2 的四条数值）。

import (
	"errors"
	"math"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// signalsConfig `signals` 段：块缺失或 agent 缺失 = 只保留自动订阅（既有行为不变）。
type signalsConfig struct {
	// BudgetGlobalPerDayUSD 主动性花费的全局日预算（0 = 不设；负数/NaN/Inf 启动报错）。
	BudgetGlobalPerDayUSD float64 `json:"budget_global_per_day_usd,omitempty"`
	// Agent 主动性子块：缺失 = 不启用额外显式订阅与主动行为。
	Agent *signalsAgentConfig `json:"agent,omitempty"`
}

// signalsAgentConfig 主动性配置：mode 缺省 observe（只记流水不投递，设计 3.6）。
type signalsAgentConfig struct {
	// Mode observe（缺省）| auto。
	Mode string `json:"mode,omitempty"`
	// Topics 显式订阅的话题（空 = 不额外订阅）。
	Topics []string `json:"topics,omitempty"`
	// Quota 配额（每项必须显式给出，0 合法 = 明确不要）。
	Quota signalsQuotaConfig `json:"quota,omitempty"`
	// Budget 主动性花费预算（AUTO 批消费）。
	Budget signalsBudgetConfig `json:"budget,omitempty"`
}

// signalsQuotaConfig 配额三键（指针区分「没写」与「写了 0」）。
type signalsQuotaConfig struct {
	PerHour          *int `json:"per_hour,omitempty"`
	PerDayUnanswered *int `json:"per_day_unanswered,omitempty"`
}

// signalsBudgetConfig 主动性预算。
type signalsBudgetConfig struct {
	PerDayUSD float64 `json:"per_day_usd,omitempty"`
}

// normalizeSignals 校验并归一 `signals` 段（缺省补 observe；词表外 topic、非法 mode、
// 负数与缺失配额一律报错）。
func (c *fileConfig) normalizeSignals() error {
	s := &c.Signals
	if math.IsNaN(s.BudgetGlobalPerDayUSD) || math.IsInf(s.BudgetGlobalPerDayUSD, 0) || s.BudgetGlobalPerDayUSD < 0 {
		return errors.New(i18n.T("cmd.config.err.signal_budget"))
	}
	if s.Agent == nil {
		return nil
	}
	a := s.Agent
	a.Mode = strings.ToLower(strings.TrimSpace(a.Mode))
	if a.Mode == "" {
		a.Mode = "observe"
	}
	if a.Mode != "observe" && a.Mode != "auto" {
		return errors.New(i18n.Tf("cmd.config.err.signal_mode", "value", a.Mode))
	}
	seen := map[string]bool{}
	topics := make([]string, 0, len(a.Topics))
	for _, raw := range a.Topics {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		if !port.SubscribableSignalTopic(t) {
			return errors.New(i18n.Tf("cmd.config.err.signal_topic", "value", raw))
		}
		seen[t] = true
		topics = append(topics, t)
	}
	a.Topics = topics
	if a.Quota.PerHour == nil {
		return errors.New(i18n.Tf("cmd.config.err.signal_quota_missing", "key", "per_hour"))
	}
	if a.Quota.PerDayUnanswered == nil {
		return errors.New(i18n.Tf("cmd.config.err.signal_quota_missing", "key", "per_day_unanswered"))
	}
	if *a.Quota.PerHour < 0 || *a.Quota.PerDayUnanswered < 0 {
		return errors.New(i18n.T("cmd.config.err.signal_quota_negative"))
	}
	if math.IsNaN(a.Budget.PerDayUSD) || math.IsInf(a.Budget.PerDayUSD, 0) || a.Budget.PerDayUSD < 0 {
		return errors.New(i18n.T("cmd.config.err.signal_budget"))
	}
	return nil
}

// signalTopics 显式订阅的话题（未配置时为空）。
func (c *fileConfig) signalTopics() []string {
	if c.Signals.Agent == nil {
		return nil
	}
	return append([]string(nil), c.Signals.Agent.Topics...)
}

// signalAuto 主动性模式是否 auto（缺省/observe = 显式订阅只记流水不投递）。
func (c *fileConfig) signalAuto() bool {
	return c.Signals.Agent != nil && c.Signals.Agent.Mode == "auto"
}

// signalsEnabled 是否启用了信号系统的显式部分（决定 signal_history 工具是否声明）。
func (c *fileConfig) signalsEnabled() bool {
	return c.Signals.Agent != nil
}

// signalDefaultSubs 未打开会话的缺省显式订阅（与 Session.SignalSubscriptions 同一口径：
// auto 模式真投、observe 模式只记流水）。
func (c *fileConfig) signalDefaultSubs() []port.SignalSubscription {
	if c.Signals.Agent == nil {
		return nil
	}
	out := make([]port.SignalSubscription, 0, len(c.Signals.Agent.Topics))
	for _, t := range c.Signals.Agent.Topics {
		out = append(out, port.SignalSubscription{Topic: t, Observe: !c.signalAuto()})
	}
	return out
}
