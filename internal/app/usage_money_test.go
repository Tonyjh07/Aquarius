package app

// usage_money_test.go 币种与缓存分项的账（D392）。
//
// 这一份测两件容易做错的事：
//  1. 不同币种的钱**不能相加**（合成一个数就是错的，而汇率不在这一层算）；
//  2. 「没填缓存价」与「缓存免费」是两回事——前者按全价、后者真的乘 0。
//
// 缓存分项的折算在 decorate 侧测（cost_parts_test.go），这里只验账目把它们原样带出来。

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// usageMsgCur 带币种与缓存分项的用量节点。
func usageMsgCur(model string, in, out int, usd float64, cur string, at time.Time) conversation.Message {
	m := usageMsg(model, in, out, usd, at)
	m.Usage.CostCurrency = cur
	return m
}

// TestUsageSeparatesCurrencies 两家不同币种的 provider：金额各归各的桶，绝不合并。
//
// 「本月花了多少」在这种场景下本来就无解——$0.50 与 ¥3.50 谁多取决于今天的汇率，而本项目
// 不乘汇率（D392）。所以正确的答案是两笔，不是一笔。
func TestUsageSeparatesCurrencies(t *testing.T) {
	store := newMemStore()
	store.convs["c1"] = costConv("c1", testTime,
		usageMsgCur("gpt-a", 1000, 100, 0.5, "", testTime), // 旧节点：空 = USD
		usageMsgCur("deepseek-chat", 2000, 200, 3.5, "CNY", testTime))

	s := newUsageSession(store, fakeOwners{"gpt-a": "openai", "deepseek-chat": "deepseek"})
	snap, err := s.Usage(context.Background(), conversation.ID("c1"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if len(snap.Month.Money) != 2 {
		t.Fatalf("本月金额应分成两个币种桶，got %+v", snap.Month.Money)
	}
	// 金额降序：CNY 3.5 在前。
	if m := snap.Month.Money[0]; m.Currency != "CNY" || m.Amount != 3.5 {
		t.Fatalf("第一桶 = %+v, want CNY 3.5", m)
	}
	if m := snap.Month.Money[1]; m.Currency != "USD" || m.Amount != 0.5 {
		t.Fatalf("第二桶 = %+v, want USD 0.5（空币种读作 USD）", m)
	}
	// token 与次数不分币种：币种只影响钱。
	if snap.Month.In != 3000 || snap.Month.Out != 300 || snap.Month.Calls != 2 {
		t.Fatalf("token 不该按币种拆: %+v", snap.Month)
	}
	// 分项的同一币种合计 == 本月那一桶。
	usd, cny := 0.0, 0.0
	for _, g := range snap.Providers {
		for _, m := range g.Money {
			switch m.Currency {
			case "USD":
				usd += m.Amount
			case "CNY":
				cny += m.Amount
			}
		}
	}
	if usd != 0.5 || cny != 3.5 {
		t.Fatalf("分项按币种合计 = USD %v / CNY %v, want 0.5 / 3.5", usd, cny)
	}
}

// TestUsageMixedFlagPropagates Turn 内混了币种：标量金额只代表其中一种，账目要如实说。
func TestUsageMixedFlagPropagates(t *testing.T) {
	m := usageMsg("m", 100, 10, 0.2, testTime)
	m.Usage.CostCurrency = "USD"
	m.Usage.CostMixed = true
	store := newMemStore()
	store.convs["c1"] = costConv("c1", testTime, m)

	// /cost 的缺省视角读的是**当前会话**（s.cur），所以这里要走真会话。
	s, _, _ := newTestSession(t, store)
	s.cur = store.convs["c1"]
	snap, err := s.Usage(context.Background(), conversation.ID("c1"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if len(snap.Session.Money) != 1 || snap.Session.Money[0].Amount != 0.2 {
		t.Fatalf("已有的那一半金额应保留: %+v", snap.Session.Money)
	}
	out, err := s.execCost(context.Background(), port.Command{})
	if err != nil {
		t.Fatalf("cost: %v", err)
	}
	if want := i18n.Tf("session.cost.mixed", "n", "1"); !strings.Contains(out, want) {
		t.Fatalf("跨币种应在账上写明（要 %q），输出：\n%s", want, out)
	}
}

// TestCostRendersCurrencySymbols 金额位的符号跟着币种走：人民币的账不能顶着 $。
func TestCostRendersCurrencySymbols(t *testing.T) {
	store := newMemStore()
	store.convs["c1"] = costConv("c1", testTime,
		usageMsgCur("deepseek-chat", 2000, 200, 3.5, "CNY", testTime))

	s, _, _ := newTestSession(t, store)
	s.cur = store.convs["c1"]
	out, err := s.execCost(context.Background(), port.Command{})
	if err != nil {
		t.Fatalf("cost: %v", err)
	}
	if !strings.Contains(out, "\u00a53.5000") {
		t.Fatalf("人民币金额应写 ¥3.5000，输出：\n%s", out)
	}
	if strings.Contains(out, "$3.5000") {
		t.Fatalf("人民币被写成了美元符号：\n%s", out)
	}
	// /usage 的金额段同一套符号（两处不能有两种写法）。
	// 命令面要 agent，这里只验渲染函数本身。
	rep := UsageReport{Gen: 1, SumIn: 2000, SumOut: 200,
		Money: []port.UsageMoney{{Currency: "CNY", Amount: 3.5}}}
	if amt := fmtMoneyList(rep.Money); amt != "\u00a53.5000" {
		t.Fatalf("fmtMoneyList = %q, want ¥3.5000", amt)
	}
}

// TestCostPriceNotPricedIsNotZero 「未折算」与「$0.0000」是两件事（D205）。
func TestCostPriceNotPricedIsNotZero(t *testing.T) {
	var t1 costTally
	t1.add(usageMsg("m", 100, 10, 0, testTime))
	if got := costPrice(&t1); got == "$0.0000" {
		t.Fatalf("没配单价应写「未折算」，不能写成一个像免费的 0：%q", got)
	}
	// 显式 0 价的模型：金额桶里有一项 0，那就该显示 $0.0000。
	var t2 costTally
	t2.add(usageMsgCur("free", 100, 10, 0, "USD", testTime))
	t2.money = map[string]float64{"USD": 0}
	t2.uncosted = 0
	if got := costPrice(&t2); got != "$0.0000" {
		t.Fatalf("显式 0 价应显示 $0.0000，got %q", got)
	}
}

// TestUsageGroupCarriesCacheWrites 缓存三个分区原样带进账目（D392）：明细行的
// 「写 …（5m … / 1h …）」与 /cost 的合计都要用到它们，不能在汇总时并成一格。
func TestUsageGroupCarriesCacheWrites(t *testing.T) {
	m := usageMsg("m", 1000, 100, 0.1, testTime)
	m.Usage.CacheRead = 600
	m.Usage.CacheWrite5m = 100
	m.Usage.CacheWrite1h = 50
	store := newMemStore()
	store.convs["c1"] = costConv("c1", testTime, m)

	s := newUsageSession(store, nil)
	snap, err := s.Usage(context.Background(), conversation.ID("c1"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	g := snap.Session
	if g.CacheRead != 600 || g.CacheWrite5m != 100 || g.CacheWrite1h != 50 || g.CacheWrite != 0 {
		t.Fatalf("缓存三分区没原样带出: %+v", g)
	}
}
