package budget

// budget_test.go 每日预算台账（BUDGET）：持久化续账、软/硬阈值、全局/会话取最紧、
// 跨币种只计次数、跨日切桶与坏文件校验。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// testClock 可拨动的时钟：跨日用例按需改 now。
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

func day(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func usd(amount float64) conversation.Usage {
	return conversation.Usage{InputTokens: 10, OutputTokens: 5, CostUSD: amount, CostCurrency: "USD"}
}

func cny(amount float64) conversation.Usage {
	return conversation.Usage{InputTokens: 10, OutputTokens: 5, CostUSD: amount, CostCurrency: "CNY"}
}

func mustGuard(t *testing.T, dir string, clock port.Clock, limits port.BudgetLimits) *Guard {
	t.Helper()
	g, err := New(dir, clock, limits)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return g
}

// TestGuardPersistsAcrossRestart 记录后换新 Guard 实例（模拟重启）仍读回同一份当日台账；
// 文件落在 conversations 目录的 quota-YYYY-MM-DD.json。
func TestGuardPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 10:00")}
	limits := port.BudgetLimits{Currency: "USD", Daily: 10, SessionDaily: 4, SoftRatio: 0.8}
	g := mustGuard(t, dir, clock, limits)
	if err := g.Record("C1", usd(1.25)); err != nil {
		t.Fatalf("record C1: %v", err)
	}
	if err := g.Record("C1", conversation.Usage{InputTokens: 1, CostUSD: 0}); err != nil {
		t.Fatalf("record zero-cost: %v", err)
	}
	// 混合币种仍把 CostCurrency 那一份标量入账（另一种未折算、无法计入），不整轮丢弃。
	if err := g.Record("C1", conversation.Usage{InputTokens: 1, CostUSD: 0.5, CostCurrency: "USD", CostMixed: true}); err != nil {
		t.Fatalf("record mixed: %v", err)
	}
	if err := g.Record("C2", usd(2.75)); err != nil {
		t.Fatalf("record C2: %v", err)
	}
	// 小写币种与预算币种同桶（读取路径按 port.NormalizeCurrency 归一）。
	if err := g.Record("C1", conversation.Usage{CostUSD: 0.5, CostCurrency: "usd"}); err != nil {
		t.Fatalf("record lowercase usd: %v", err)
	}

	// 新实例重启：不依赖内存中的旧状态。
	g2 := mustGuard(t, dir, clock, limits)
	st, stop, err := g2.Check("C1")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if st.GlobalSpent != 5.0 || st.SessionSpent != 2.25 {
		t.Fatalf("spent global=%.2f session=%.2f, want 5.00 / 2.25", st.GlobalSpent, st.SessionSpent)
	}
	if stop != nil {
		t.Fatalf("4.5/10 未到软线，不该停：%+v", stop)
	}
	if len(st.Today) != 1 || st.Today[0].Currency != "USD" || st.Today[0].Amount != 5.0 {
		t.Fatalf("today = %+v, want USD 5.00", st.Today)
	}
	path := filepath.Join(dir, "quota-2026-12-21.json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("台账未写盘 %s: %v", path, err)
	}
}

// TestGuardSoftAndHardThresholds 到软线（默认 80%）先停；跨过硬线记 hard；比例优先。
func TestGuardSoftAndHardThresholds(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 10:00")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})

	if err := g.Record("C1", usd(7.99)); err != nil {
		t.Fatal(err)
	}
	if _, stop, err := g.Check("C1"); err != nil || stop != nil {
		t.Fatalf("7.99/10 未到软线：stop=%+v err=%v", stop, err)
	}

	if err := g.Record("C1", usd(0.01)); err != nil {
		t.Fatal(err)
	}
	st, stop, err := g.Check("C1")
	if err != nil {
		t.Fatal(err)
	}
	if stop == nil || stop.Scope != port.BudgetScopeGlobal || stop.Level != port.BudgetLevelSoft {
		t.Fatalf("8.00/10 应触发全局软线：%+v", stop)
	}
	if stop.Currency != "USD" || stop.Spent != 8.0 || stop.Limit != 10 || stop.Threshold != 8.0 {
		t.Fatalf("stop = %+v", stop)
	}
	if st.GlobalSpent != 8.0 || st.SoftRatio != 0.8 {
		t.Fatalf("status = %+v", st)
	}

	// 单轮跳涨越过硬线：判据写 hard。
	if err := g.Record("C1", usd(2)); err != nil {
		t.Fatal(err)
	}
	if _, stop, _ := g.Check("C1"); stop == nil || stop.Level != port.BudgetLevelHard || stop.Spent != 10 {
		t.Fatalf("10/10 应为 hard：%+v", stop)
	}
}

// TestGuardSessionTighterThanGlobal 单会话上限更紧时取会话档；同比例时硬线优先、会话优先。
func TestGuardSessionTighterThanGlobal(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 10:00")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{
		Currency: "USD", Daily: 10, SessionDaily: 5, SoftRatio: 0.8,
	})
	// C1 花 4：全局 40%，会话 80% 软线。
	if err := g.Record("C1", usd(4)); err != nil {
		t.Fatal(err)
	}
	_, stop, err := g.Check("C1")
	if err != nil {
		t.Fatal(err)
	}
	if stop == nil || stop.Scope != port.BudgetScopeSession || stop.Level != port.BudgetLevelSoft {
		t.Fatalf("4/5 应触发会话软线：%+v", stop)
	}
	if _, stop, _ := g.Check("C2"); stop != nil {
		t.Fatalf("C2 会话已花 0，不该停：%+v", stop)
	}

	// C2 花 4：全局 8/10 = 80%（soft）；C1 会话仍 4/5 soft，比例相同取会话档。
	if err := g.Record("C2", usd(4)); err != nil {
		t.Fatal(err)
	}
	if _, stop, _ := g.Check("C1"); stop == nil || stop.Scope != port.BudgetScopeSession || stop.Level != port.BudgetLevelSoft {
		t.Fatalf("同比例应取会话档：%+v", stop)
	}

	// C1 再花 1：会话 5/5 = 100%（hard），优先于全局 9/10 = 90%（soft）。
	if err := g.Record("C1", usd(1)); err != nil {
		t.Fatal(err)
	}
	if _, stop, _ := g.Check("C1"); stop == nil || stop.Scope != port.BudgetScopeSession || stop.Level != port.BudgetLevelHard {
		t.Fatalf("会话硬线应最紧：%+v", stop)
	}
}

// TestGuardCrossCurrencyExcluded 只把预算币种计入上限；其他币种落桶展示、次数单列。
func TestGuardCrossCurrencyExcluded(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 10:00")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", Daily: 5, SoftRatio: 0.8})
	if err := g.Record("C1", cny(100)); err != nil {
		t.Fatal(err)
	}
	if err := g.Record("C1", usd(1)); err != nil {
		t.Fatal(err)
	}
	if err := g.Record("C1", cny(50)); err != nil {
		t.Fatal(err)
	}
	st, stop, err := g.Check("C1")
	if err != nil {
		t.Fatal(err)
	}
	if stop != nil {
		t.Fatalf("人民币不计入 USD 上限，不该停：%+v", stop)
	}
	if st.GlobalSpent != 1 || st.SessionSpent != 1 || st.ExcludedCalls != 2 {
		t.Fatalf("status = %+v, want USD 1 / 排除 2 次", st)
	}
	if len(st.Today) != 2 || st.Today[0].Currency != "CNY" || st.Today[0].Amount != 150 ||
		st.Today[1].Currency != "USD" || st.Today[1].Amount != 1 {
		t.Fatalf("today = %+v, want CNY 150 在 USD 1 前", st.Today)
	}
}

// TestGuardDayRollover 跨日自动切到新日文件，旧文件保留；新的一天额度从零算。
func TestGuardDayRollover(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 23:50")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})
	if err := g.Record("C1", usd(9)); err != nil {
		t.Fatal(err)
	}
	if _, stop, _ := g.Check("C1"); stop == nil || stop.Level != port.BudgetLevelSoft {
		t.Fatalf("第一天 9/10 应触发软线：%+v", stop)
	}

	clock.now = day("2026-12-22 00:05")
	st, stop, err := g.Check("C1")
	if err != nil {
		t.Fatal(err)
	}
	if stop != nil {
		t.Fatalf("新的一天应从零起算，不该停：%+v", stop)
	}
	if st.Day != "2026-12-22" || st.GlobalSpent != 0 || st.SessionSpent != 0 || len(st.Today) != 0 {
		t.Fatalf("跨日状态 = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "quota-2026-12-21.json")); err != nil {
		t.Fatalf("昨日台账应保留: %v", err)
	}
	if err := g.Record("C1", usd(1)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "quota-2026-12-22.json")); err != nil {
		t.Fatalf("新日台账未写盘: %v", err)
	}

	// 重启到第二天：只加载第二天的台账。
	g2 := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})
	st2, err := g2.Status("C1")
	if err != nil {
		t.Fatal(err)
	}
	if st2.Day != "2026-12-22" || st2.GlobalSpent != 1 {
		t.Fatalf("重启后状态 = %+v, want 2026-12-22 / 1", st2)
	}
}

// TestGuardNoLimitsNeverStops 未设上限时永不触发停止；Status 仍列出今日各币种花费。
func TestGuardNoLimitsNeverStops(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 10:00")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", SoftRatio: 0.8})
	if err := g.Record("C1", usd(999)); err != nil {
		t.Fatal(err)
	}
	st, stop, err := g.Check("C1")
	if err != nil {
		t.Fatal(err)
	}
	if stop != nil {
		t.Fatalf("未设上限不该停：%+v", stop)
	}
	if st.GlobalDaily != 0 || st.SessionDaily != 0 || st.GlobalSpent != 999 {
		t.Fatalf("status = %+v", st)
	}
}

// TestGuardNewNormalizesDefaults 空币种 = USD、空软线 = 0.8。
func TestGuardNewNormalizesDefaults(t *testing.T) {
	g := mustGuard(t, t.TempDir(), &testClock{now: day("2026-12-21 10:00")}, port.BudgetLimits{})
	st, err := g.Status("C1")
	if err != nil {
		t.Fatal(err)
	}
	if st.Currency != "USD" || st.SoftRatio != 0.8 {
		t.Fatalf("缺省归一 = %q / %.2f, want USD / 0.80", st.Currency, st.SoftRatio)
	}
}

// TestGuardRejectsBrokenLedger 损坏、版本过高、日期不符的日文件启动即报错，不静默清零。
func TestGuardRejectsBrokenLedger(t *testing.T) {
	clock := &testClock{now: day("2026-12-21 10:00")}
	cases := []struct {
		name string
		body string
	}{
		{name: "坏 JSON", body: "{not json"},
		{name: "版本过高", body: `{"version":99,"day":"2026-12-21","currencies":{}}`},
		{name: "日期不符", body: `{"version":1,"day":"2026-12-20","currencies":{}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "quota-2026-12-21.json"), []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := New(dir, clock, port.BudgetLimits{}); err == nil {
				t.Fatal("坏台账应启动失败")
			}
		})
	}
}

// TestGuardLedgerShape 落盘 JSON 的版本与日字段是稳定契约（跨版本续账靠它）。
func TestGuardLedgerShape(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: day("2026-12-21 10:00")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", Daily: 1})
	if err := g.Record("C1", usd(0.5)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "quota-2026-12-21.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Version    int `json:"version"`
		Day        string
		Currencies map[string]struct {
			Total    float64            `json:"total"`
			Calls    int                `json:"calls"`
			Sessions map[string]float64 `json:"sessions"`
		} `json:"currencies"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("台账不是合法 JSON: %v", err)
	}
	if raw.Version != 1 || raw.Day != "2026-12-21" {
		t.Fatalf("版本/日期 = %d / %q", raw.Version, raw.Day)
	}
	usdB := raw.Currencies["USD"]
	if usdB.Total != 0.5 || usdB.Calls != 1 || usdB.Sessions["C1"] != 0.5 {
		t.Fatalf("USD 桶 = %+v", usdB)
	}
}

// TestGuardRecordFailureWhenDirMissing 目录不存在时记录报错而不是假装入账。
func TestGuardRecordFailureWhenDirMissing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	clock := &testClock{now: day("2026-12-21 10:00")}
	g := mustGuard(t, dir, clock, port.BudgetLimits{Currency: "USD", Daily: 1})
	if err := g.Record("C1", usd(0.2)); err == nil {
		t.Fatal("目录不存在时写入应报错")
	}
	// 写盘失败必须回滚内存，不能让 Status 显示一笔并未落盘的金额。
	if st, err := g.Status("C1"); err != nil || st.GlobalSpent != 0 || len(st.Today) != 0 {
		t.Fatalf("失败记录污染了内存台账：%+v, err=%v", st, err)
	}
	if err := g.Record("C1", conversation.Usage{}); err != nil {
		t.Fatalf("零费用记录应直接跳过：%v", err)
	}
}
