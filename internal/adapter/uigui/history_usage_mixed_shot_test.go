package uigui

// history_usage_mixed_shot_test.go 多币种与缓存写入明细的离屏出图（D392）。
//
// 这两样都会把金额位与明细行撑长，而窄窗里最容易出问题（金额压名字、明细被截）。
// 默认跳过，设了 AQ_SHOT=<目录> 才跑。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// usageMixedFixture 两个币种、且其中一组带 TTL 缓存明细。
func usageMixedFixture() port.UsageSnapshot {
	return port.UsageSnapshot{
		MonthLabel: "2026-12",
		Session: port.UsageGroup{
			In: 12000, Out: 1400, CacheRead: 3200,
			CacheWrite5m: 800, CacheWrite1h: 400, Calls: 3,
			// 本会话里降级跨了币种：两笔钱各归各的。
			Money: []port.UsageMoney{{Currency: "CNY", Amount: 0.4123}, {Currency: "USD", Amount: 0.0087}},
		},
		Month: port.UsageGroup{
			In: 24000, Out: 4800, CacheRead: 12000, Calls: 9,
			Money: []port.UsageMoney{{Currency: "CNY", Amount: 3.4021}},
		},
		Providers: []port.UsageGroup{
			{Key: "deepseek", In: 20000, Out: 4000, CacheRead: 10000,
				CacheWrite5m: 800, CacheWrite1h: 400, Calls: 7,
				Money: []port.UsageMoney{{Currency: "CNY", Amount: 3.4021}}},
			{Key: "openai", In: 4000, Out: 800, Calls: 2,
				Money: []port.UsageMoney{{Currency: "USD", Amount: 0.0087}}},
		},
	}
}

// TestUsageMixedShot 出两张：常规宽与窄窗（多币种 + 缓存明细）。
func TestUsageMixedShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotUsageView(t, filepath.Join(dir, "usage-mixed.png"), 720, 560, false, usageMixedFixture())
	shotUsageView(t, filepath.Join(dir, "usage-mixed-narrow.png"), 520, 380, false, usageMixedFixture())
}
