package conversation

// usage_test.go 用量分项的累加、命中率与落盘兼容（D308）。

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestUsageAdd 分项必须一起累加：漏一项就是账面上少一笔。
func TestUsageAdd(t *testing.T) {
	a := Usage{InputTokens: 100, OutputTokens: 10, CostUSD: 0.5}
	b := Usage{InputTokens: 200, OutputTokens: 20, CostUSD: 1.5,
		CacheRead: 150, CacheWrite: 30, Thinking: 12, Safety: 3}
	got := a.Add(b)
	want := Usage{InputTokens: 300, OutputTokens: 30, CostUSD: 2,
		CacheRead: 150, CacheWrite: 30, Thinking: 12, Safety: 3}
	if got != want {
		t.Fatalf("Add = %+v, want %+v", got, want)
	}
	if again := got.Add(Usage{}); again != got {
		t.Fatalf("加零值应不变：%+v", again)
	}
}

// TestUsageCacheHitRatio 总输入为 0 时不出 NaN；正常情形按命中量除以总输入。
func TestUsageCacheHitRatio(t *testing.T) {
	cases := []struct {
		u    Usage
		want float64
	}{
		{Usage{}, 0},
		{Usage{InputTokens: 0, CacheRead: 50}, 0},
		{Usage{InputTokens: 1000, CacheRead: 0}, 0},
		{Usage{InputTokens: 1000, CacheRead: 250}, 0.25},
		{Usage{InputTokens: 1000, CacheRead: 1000}, 1},
	}
	for _, c := range cases {
		if got := c.u.CacheHitRatio(); got != c.want {
			t.Fatalf("%+v 命中率 = %v, want %v", c.u, got, c.want)
		}
	}
}

// TestUsageJSONBackCompat 旧会话文件的 usage 只有三项，解出来分项为零值；
// 新写出的零值分项不落键（omitempty），旧读者仍能解析。
func TestUsageJSONBackCompat(t *testing.T) {
	var old Usage
	if err := json.Unmarshal([]byte(`{"input_tokens":12,"output_tokens":34,"cost_usd":0.01}`), &old); err != nil {
		t.Fatalf("解旧格式: %v", err)
	}
	if old.InputTokens != 12 || old.OutputTokens != 34 || old.CacheRead != 0 || old.Thinking != 0 {
		t.Fatalf("旧格式解出来 = %+v", old)
	}

	// 三项为零值 → 字节与旧版本一致（多一个键就会让快照比对全线漂移）
	b, err := json.Marshal(Usage{InputTokens: 12, OutputTokens: 34})
	if err != nil {
		t.Fatalf("序列化: %v", err)
	}
	if want := `{"input_tokens":12,"output_tokens":34,"cost_usd":0}`; string(b) != want {
		t.Fatalf("零值分项不应落键：%s", b)
	}

	// 有值才写，且读回来一致
	b, err = json.Marshal(Usage{InputTokens: 12, CacheRead: 8, Thinking: 2})
	if err != nil {
		t.Fatalf("序列化: %v", err)
	}
	var back Usage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("回读: %v", err)
	}
	if back.CacheRead != 8 || back.Thinking != 2 {
		t.Fatalf("分项没往返：%+v", back)
	}
}

// TestUsageCurrencyWire 币种的落盘形态（D392）：旧节点没有 cost_currency，读出来按 USD；
// 美元不落键（缺省形态），非美元才写；TTL 两格同样 omitempty。
func TestUsageCurrencyWire(t *testing.T) {
	var old Usage
	if err := json.Unmarshal([]byte(`{"input_tokens":12,"output_tokens":34,"cost_usd":0.01}`), &old); err != nil {
		t.Fatalf("解旧格式: %v", err)
	}
	if old.Currency() != "USD" {
		t.Fatalf("没有币种字段的旧节点应按 USD 解释，got %q", old.Currency())
	}

	b, err := json.Marshal(Usage{InputTokens: 1, CostUSD: 0.5, CostCurrency: "CNY"})
	if err != nil {
		t.Fatalf("序列化: %v", err)
	}
	var back Usage
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("回读: %v", err)
	}
	if back.CostCurrency != "CNY" || back.Currency() != "CNY" {
		t.Fatalf("币种没往返：%s → %+v", b, back)
	}
	if !strings.Contains(string(b), `"cost_currency":"CNY"`) {
		t.Fatalf("非美元应落键：%s", b)
	}
	// 美元是缺省：写空串，不落键（旧节点与新节点在美元这一档形状一致）。
	b, err = json.Marshal(Usage{InputTokens: 1, CostUSD: 0.5})
	if err != nil {
		t.Fatalf("序列化: %v", err)
	}
	if strings.Contains(string(b), "cost_currency") {
		t.Fatalf("美元不该落键：%s", b)
	}
}

// TestUsageCacheWriteTotal 三个写入分区互不重叠：总量就是三者之和（D392）。
func TestUsageCacheWriteTotal(t *testing.T) {
	u := Usage{CacheWrite: 10, CacheWrite5m: 20, CacheWrite1h: 30}
	if got := u.CacheWriteTotal(); got != 60 {
		t.Fatalf("CacheWriteTotal = %d, want 60", got)
	}
	if got := (Usage{}).CacheWriteTotal(); got != 0 {
		t.Fatalf("空用量应为 0，got %d", got)
	}
}

// TestUsageAddCurrency 金额只在同一币种内相加（D392）；混了就标出来，不假装能加。
func TestUsageAddCurrency(t *testing.T) {
	usd := Usage{InputTokens: 10, CostUSD: 0.5}
	cny := Usage{InputTokens: 10, CostUSD: 3.5, CostCurrency: "CNY"}

	// 同币种：金额加上。
	same := usd.Add(Usage{InputTokens: 5, CostUSD: 1})
	if same.CostUSD != 1.5 || same.CostMixed {
		t.Fatalf("同币种应相加：%+v", same)
	}
	// 空币种与 USD 是同一个币种（旧节点 + 新节点）。
	if got := usd.Add(Usage{InputTokens: 5, CostUSD: 1, CostCurrency: "USD"}); got.CostUSD != 1.5 {
		t.Fatalf("空币种与 USD 应视为同一种：%+v", got)
	}
	// 跨币种：token 照加，金额只留第一份，并置 CostMixed。
	mixed := usd.Add(cny)
	if mixed.InputTokens != 20 {
		t.Fatalf("token 应照加：%+v", mixed)
	}
	if mixed.CostUSD != 0.5 {
		t.Fatalf("跨币种不该把 3.5 加进来：%+v", mixed)
	}
	if !mixed.CostMixed {
		t.Fatalf("跨币种应置 CostMixed：%+v", mixed)
	}
	// 标记会一路传下去（再加一份美元也不会把混过的洗白）。
	if got := mixed.Add(Usage{InputTokens: 1, CostUSD: 0.1}); !got.CostMixed || got.CostUSD != 0.6 {
		t.Fatalf("CostMixed 应保留：%+v", got)
	}
}
