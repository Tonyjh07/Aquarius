package decorate

// cost_parts_test.go 折算的分量、下溢与币种（D392）。与 cost_test.go 分开放：
// 那边验「折算确实发生」，这边验「每一笔钱乘在哪一格上」。

import (
	"context"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// costOnce 用一份固定费率与一次用量跑一遍折算，返回流末 Usage。
func costOnce(t *testing.T, rate port.ModelRate, u conversation.Usage) conversation.Usage {
	t.Helper()
	inner := &pricedLLM{stream: &fakeStream{steps: []fakeStep{{d: port.Delta{Usage: &u}}}}}
	s, err := NewCost(inner, func(string) port.ModelRate { return rate }).
		Generate(context.Background(), port.GenerateRequest{Model: "m1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	d, err := s.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if d.Usage == nil {
		t.Fatal("流末应带用量")
	}
	return *d.Usage
}

// TestCostCacheComponents 五个分量各乘各的价（D392）。
//
// 关键在**未命中输入是减出来的**：InputTokens 是总输入（缓存命中和写入都折在里面），
// 直接拿它乘 In 会把缓存那部分按全价再收一遍——填了缓存价反而更贵。
func TestCostCacheComponents(t *testing.T) {
	rate := port.ModelRate{In: 3, CacheRead: 0.3, CacheWrite: 3.75, CacheWrite1h: 6, Out: 15}
	got := costOnce(t, rate, conversation.Usage{
		InputTokens: 1000, OutputTokens: 500,
		CacheRead: 600, CacheWrite5m: 100, CacheWrite1h: 50,
	})
	// 未命中 = 1000 - 600 - 100 - 50 = 250
	want := (250*3 + 600*0.3 + 100*3.75 + 50*6 + 500*15) / 1e6
	if diff := got.CostUSD - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("CostUSD = %v, want %v", got.CostUSD, want)
	}
}

// TestCostUncachedClamped 总输入报得比缓存分项之和还小：未命中夹到 0，不让负数去抵消
// 别的分量（否则总额可能比「缓存全部免费」还低）。
func TestCostUncachedClamped(t *testing.T) {
	rate := port.ModelRate{In: 3, CacheRead: 0.3, CacheWrite: 3.75, CacheWrite1h: 6, Out: 15}
	got := costOnce(t, rate, conversation.Usage{
		InputTokens: 100, OutputTokens: 0, CacheRead: 200,
	})
	want := 200 * 0.3 / 1e6
	if diff := got.CostUSD - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("CostUSD = %v, want %v（未命中应夹 0）", got.CostUSD, want)
	}
}

// TestCostWritesCurrency 币种跟着费率落到节点上（D392）；美元是缺省形态，不落键。
func TestCostWritesCurrency(t *testing.T) {
	base := port.ModelRate{In: 3, CacheRead: 3, CacheWrite: 3, CacheWrite1h: 3, Out: 15}
	u := conversation.Usage{InputTokens: 1000, OutputTokens: 500}

	cny := base
	cny.Currency = "cny"
	if got := costOnce(t, cny, u); got.CostCurrency != "CNY" {
		t.Fatalf("币种 = %q, want CNY（应规范成大写）", got.CostCurrency)
	}
	got := costOnce(t, base, u)
	if got.CostCurrency != "" {
		t.Fatalf("美元是缺省形态，不该落键，got %q", got.CostCurrency)
	}
	if got.Currency() != port.CurrencyUSD {
		t.Fatalf("空币种应读作 USD，got %q", got.Currency())
	}
}

// TestCostWriteTTLSameRate 同为 100 个写入 token：不分 TTL 与 1h 在两档价相同时必须等额
// ——确认 1h 的 token 用的是 CacheWrite1h 这个槽，没被算到通用写价那一格外面去。
func TestCostWriteTTLSameRate(t *testing.T) {
	rate := port.ModelRate{In: 3, CacheRead: 0.3, CacheWrite: 3.75, CacheWrite1h: 3.75, Out: 15}
	a := costOnce(t, rate, conversation.Usage{InputTokens: 100, CacheWrite: 100})
	b := costOnce(t, rate, conversation.Usage{InputTokens: 100, CacheWrite1h: 100})
	if diff := a.CostUSD - b.CostUSD; diff > 1e-12 || diff < -1e-12 {
		t.Fatalf("两档价相同时必须等额：%v vs %v", a.CostUSD, b.CostUSD)
	}
}
