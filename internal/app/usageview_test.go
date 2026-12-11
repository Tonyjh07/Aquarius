package app

// usageview_test.go 用量视图数据面（USAGEUI/P4-7）的口径测试。
//
// 这一份测的重点不是「加得对不对」，而是**两条口径各自是谁**：会话行必须等于 `/cost`
// 缺省视角，本月与分项必须等于 `/cost model|day` 的算法，且分项合计恒等于本月。口径错了
// 是查不出来的错——数字都像个数字。

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeOwners 模型 → provider 的假映射（装配根那份在 boot 侧测）。
type fakeOwners map[string]string

func (f fakeOwners) Owner(model string) (string, bool) {
	name, ok := f[model]
	return name, ok
}

// newUsageSession 造一个只接了时钟、store 与映射表的会话（命令面不需要）。
func newUsageSession(store port.ConversationStore, owners ModelOwners) *Session {
	return &Session{store: store, clock: fixedClock{testTime}, owners: owners}
}

// branchConv 造一个带分叉的会话：两条同父 assistant，后者成为 Head（前者因此是放弃分支）。
func branchConv(id conversation.ID, updated time.Time, a, b conversation.Message) *conversation.Conversation {
	c := conversation.New(id, string(id))
	root := c.Head // 两条都挂在同一个父上：循环里读 c.Head 会让第二条接在第一条后面
	for _, m := range []conversation.Message{a, b} {
		m.Parent = root
		if m.ID == "" {
			m.ID = conversation.MessageID(string(id) + "-" + strconv.Itoa(len(c.Messages())))
		}
		if err := c.AppendCommitted(m); err != nil {
			panic(err)
		}
	}
	c.UpdatedAt = updated
	return c
}

// TestUsageSessionMatchesCostSession 会话行与 `/cost` 缺省视角同源：同一个会话、同一串数字。
// 这条用例要真跑一遍 `/cost`——两边各自算各自的，靠「看起来差不多」是防不住分家的。
func TestUsageSessionMatchesCostSession(t *testing.T) {
	store := newMemStore()
	store.convs["c1"] = costConv("c1", testTime,
		usageMsg("deepseek-chat", 1200, 340, 0.0123, testTime))
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()

	snap, err := s.Usage(ctx, conversation.ID("c1"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	out, err := s.execCost(ctx, port.Command{})
	if err != nil {
		t.Fatalf("cost: %v", err)
	}
	for _, want := range []string{fmtTokens(snap.Session.In), fmtTokens(snap.Session.Out),
		fmtMoney(moneyOfCur(snap.Session.Money, port.CurrencyUSD), port.CurrencyUSD)} {
		if !strings.Contains(out, want) {
			t.Fatalf("会话行 %+v 与 /cost 输出对不上（要 %q）:\n%s", snap.Session, want, out)
		}
	}
	if snap.Session.Calls != 1 {
		t.Fatalf("calls = %d, want 1", snap.Session.Calls)
	}
}

// TestUsageMonthWindow 本月只算落在窗口内的节点：上个月的会话与节点都不进账，边界当天算进。
func TestUsageMonthWindow(t *testing.T) {
	store := newMemStore()
	store.convs["fresh"] = costConv("fresh", testTime,
		usageMsg("m", 100, 10, 0.01, testTime))
	store.convs["old"] = costConv("old", testTime.AddDate(0, 0, -40),
		usageMsg("m", 900, 90, 5, testTime.AddDate(0, 0, -40)))
	s := newUsageSession(store, nil)

	snap, err := s.Usage(context.Background(), conversation.ID("fresh"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if snap.Month.In != 100 || snap.Month.Out != 10 {
		t.Fatalf("month = %+v, want only the fresh 100/10", snap.Month)
	}
	if snap.MonthLabel != testTime.Local().Format("2006-01") {
		t.Fatalf("month label = %q", snap.MonthLabel)
	}
	// 会话行不受窗口约束：本会话的整段历史都算。
	if snap.Session.In != 100 {
		t.Fatalf("session = %+v, want the whole path regardless of the month", snap.Session)
	}
}

// TestUsageProvidersSumToMonth 分项合计恒等于本月：同一批节点、同一个窗口，分开加与一起加
// 必须相等——不相等说明分项漏了某一类模型（正是「未归属」桶存在的理由）。
func TestUsageProvidersSumToMonth(t *testing.T) {
	store := newMemStore()
	store.convs["a"] = costConv("a", testTime,
		usageMsg("deepseek-chat", 100, 10, 0.02, testTime),
		usageMsg("claude-sonnet", 200, 20, 0.30, testTime))
	store.convs["b"] = costConv("b", testTime,
		usageMsg("mystery-model", 300, 30, 0.10, testTime))
	s := newUsageSession(store, fakeOwners{
		"deepseek-chat":  "deepseek",
		"claude-sonnet":  "anthropic",
		"mystery-model":  "unknown",
		"never-used-one": "deepseek",
	})

	snap, err := s.Usage(context.Background(), "")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	var in, out, calls int
	var usd float64
	for _, g := range snap.Providers {
		in += g.In
		out += g.Out
		calls += g.Calls
		usd += moneyOfCur(g.Money, port.CurrencyUSD)
	}
	if in != snap.Month.In || out != snap.Month.Out || calls != snap.Month.Calls {
		t.Fatalf("分项合计 (%d/%d/%d) != 本月 (%+v)", in, out, calls, snap.Month)
	}
	if month := moneyOfCur(snap.Month.Money, port.CurrencyUSD); usd < month-1e-9 || usd > month+1e-9 {
		t.Fatalf("分项金额 %v != 本月 %v", usd, month)
	}
	if len(snap.Providers) != 3 {
		t.Fatalf("providers = %+v, want three buckets (没有被用到的模型不该出一个 0 行)", snap.Providers)
	}
}

// TestUsageProviderOrder 分项按花费降序；未归属桶按钱排位而不是强行垫底（钱是真花了的），
// 只有同额时才垫底。
func TestUsageProviderOrder(t *testing.T) {
	store := newMemStore()
	store.convs["a"] = costConv("a", testTime,
		usageMsg("deepseek-chat", 100, 10, 0.50, testTime),
		usageMsg("claude-sonnet", 100, 10, 0.10, testTime),
		usageMsg("mystery", 100, 10, 0.30, testTime))
	s := newUsageSession(store, fakeOwners{"deepseek-chat": "deepseek", "claude-sonnet": "anthropic"})

	snap, err := s.Usage(context.Background(), "")
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	var keys []string
	for _, g := range snap.Providers {
		keys = append(keys, g.Key)
	}
	want := []string{"deepseek", "", "anthropic"}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("keys = %v, want %v（花费降序，未归属按钱排）", keys, want)
	}
}

// TestUsageSessionIsPathOnly 会话行只算当前路径，本月算全部节点：放弃分支的花费是钱，
// 但不是这段对话。这两条口径各自的身份就在这一条里。
func TestUsageSessionIsPathOnly(t *testing.T) {
	store := newMemStore()
	store.convs["c"] = branchConv("c", testTime,
		usageMsg("m", 10, 1, 0.01, testTime),
		usageMsg("m", 25, 2, 0.02, testTime))
	s := newUsageSession(store, nil)

	snap, err := s.Usage(context.Background(), conversation.ID("c"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if snap.Session.In != 25 {
		t.Fatalf("session in = %d, want only the head branch's 25", snap.Session.In)
	}
	if snap.Month.In != 35 {
		t.Fatalf("month in = %d, want both branches' 35", snap.Month.In)
	}
}

// TestUsageUncosted 有 token 没金额 = 未折算，不是免费：金额位由展示侧据此改文案。
func TestUsageUncosted(t *testing.T) {
	store := newMemStore()
	store.convs["c"] = costConv("c", testTime,
		usageMsg("m", 100, 10, 0, testTime),
		usageMsg("m", 100, 10, 0.5, testTime))
	s := newUsageSession(store, nil)

	snap, err := s.Usage(context.Background(), conversation.ID("c"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if snap.Month.Uncosted != 1 || moneyOfCur(snap.Month.Money, port.CurrencyUSD) != 0.5 {
		t.Fatalf("month = %+v, want 1 uncosted out of 2 calls and $0.5", snap.Month)
	}
}

// moneyOfCur 单币种场景下取某个币种的金额（多币种的分组由专门的用例验）。
func moneyOfCur(ms []port.UsageMoney, cur string) float64 {
	for _, m := range ms {
		if m.Currency == cur {
			return m.Amount
		}
	}
	return 0
}

// TestUsageNoOwnersMap 没有映射表 = 全部归未归属：合计照样对，只是不分家。
func TestUsageNoOwnersMap(t *testing.T) {
	store := newMemStore()
	store.convs["c"] = costConv("c", testTime,
		usageMsg("a", 10, 1, 0.01, testTime),
		usageMsg("b", 20, 2, 0.02, testTime))
	s := newUsageSession(store, nil)

	snap, err := s.Usage(context.Background(), conversation.ID("c"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if len(snap.Providers) != 1 || snap.Providers[0].Key != "" {
		t.Fatalf("providers = %+v, want one unnamed bucket", snap.Providers)
	}
	if snap.Providers[0].In != snap.Month.In {
		t.Fatalf("未归属桶 %+v 与本月 %+v 不等", snap.Providers[0], snap.Month)
	}
}

// listLessStore List 给空表，Load 照常——模拟「当前会话还没进列表」的那一瞬（新建即切走）。
type listLessStore struct{ *memStore }

func (l listLessStore) List(context.Context) ([]port.ConversationSummary, error) { return nil, nil }

// TestUsageCountsCurrentOutsideList 当前会话不在列表里时它的本月部分仍要算：否则「本月」
// 会漏掉用户正在说话的这段，是最刺眼的那种不一致。
func TestUsageCountsCurrentOutsideList(t *testing.T) {
	mem := newMemStore()
	mem.convs["live"] = costConv("live", testTime, usageMsg("m", 40, 4, 0.04, testTime))
	s := newUsageSession(listLessStore{mem}, nil)

	snap, err := s.Usage(context.Background(), conversation.ID("live"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if snap.Session.In != 40 || snap.Month.In != 40 {
		t.Fatalf("snapshot = %+v, want the live conversation counted on both rows", snap)
	}
}

// TestUsageNilStore 没有存储时给空账，不报错（未接线的路径不该把界面卡在错误态）。
func TestUsageNilStore(t *testing.T) {
	s := &Session{clock: fixedClock{testTime}}
	snap, err := s.Usage(context.Background(), conversation.ID("x"))
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if snap.Month.In != 0 || snap.Session.In != 0 || len(snap.Providers) != 0 {
		t.Fatalf("snapshot = %+v, want empty", snap)
	}
}
