package uigui

// history_usage_test.go 历史窗用量视图（USAGEUI/P4-7）：入口与开关、行表分段、金额与
// 未折算、重取时机（打开 / 会话用量变化 / 刷新）、失败保留旧数、整窗离屏渲染。
//
// 坐标一律扫出来（判据 = 点击件 Hovered，真指针驱动），不硬编码排版常数。

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeUsage 用量只读端口替身：记下每次调用拿到的会话 ID，回一份固定快照。
type fakeUsage struct {
	mu   sync.Mutex
	ids  []conversation.ID
	snap port.UsageSnapshot
	err  error
}

func (f *fakeUsage) Usage(_ context.Context, id conversation.ID) (port.UsageSnapshot, error) {
	f.mu.Lock()
	f.ids = append(f.ids, id)
	snap, err := f.snap, f.err
	f.mu.Unlock()
	return snap, err
}

func (f *fakeUsage) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.ids)
}

func (f *fakeUsage) lastID() conversation.ID {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.ids) == 0 {
		return ""
	}
	return f.ids[len(f.ids)-1]
}

// usageFixture 一份三段的快照：本会话、本月、两个 provider（后者未配置单价）。
func usageFixture() port.UsageSnapshot {
	return port.UsageSnapshot{
		MonthLabel: "2026-12",
		Session: port.UsageGroup{
			In: 1200, Out: 340, CacheRead: 800, Calls: 2, Money: []port.UsageMoney{{Currency: "USD", Amount: 0.0123}},
		},
		Month: port.UsageGroup{
			In: 24000, Out: 4800, CacheRead: 12000, Calls: 9, Money: []port.UsageMoney{{Currency: "USD", Amount: 0.4000}},
		},
		Providers: []port.UsageGroup{
			{Key: "deepseek", In: 20000, Out: 4000, CacheRead: 10000, Calls: 7, Money: []port.UsageMoney{{Currency: "USD", Amount: 0.4000}}},
			{Key: "", In: 4000, Out: 800, Calls: 2, Uncosted: 2},
		},
	}
}

// newUsageHistUI 历史窗夹具 + 用量端口。facts 给一个确定的会话 ID 与累计（重取键来自它）。
func newUsageHistUI(fu *fakeUsage) (*UI, *historyState, *input.Router) {
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, fakeLister{
		{ID: "C1", Title: "甲", Messages: 3, Current: true},
	})
	u.opts.Usage = fu
	u.opts.Status = func() Status {
		return Status{Facts: port.SessionFacts{ConvID: "C1", SumIn: 1200, SumOut: 340}}
	}
	st := newHistoryState(u)
	return u, st, new(input.Router)
}

// histUsageWait 跑帧直到条件成立（回投是后台 goroutine 的，帧循环只负责认领）。
func histUsageWait(t *testing.T, q *input.Router, u *UI, st *historyState, cond func() bool) {
	t.Helper()
	// -race 下后台回投要慢一个量级，等足 10s（正常路径毫秒级就返回）。
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		histFrameFor(q, u, st)
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("等用量汇总超时")
}

// TestUsageEntryTogglesView 底部「用量」入口点开右栏账目，再点一次回关系图；没有用量端口
// 时不画这颗钮（点了只会是一列零）。
func TestUsageEntryTogglesView(t *testing.T) {
	t.Parallel()
	u, st, q := newUsageHistUI(&fakeUsage{snap: usageFixture()})
	histFrameFor(q, u, st)
	pos := histScanBtns(t, q, u, st, map[string]*widget.Clickable{"usage": &st.btnUsage})
	ovClick(q, pos["usage"][0], pos["usage"][1])
	histFrameFor(q, u, st)
	if !st.usage.on {
		t.Fatal("点「用量」没打开视图")
	}
	// 视图换了，状态栏矮了一行、左栏底缘随之上移——重启一遍扫描再点（不拿旧坐标去点）。
	pos = histScanBtns(t, q, u, st, map[string]*widget.Clickable{"usage": &st.btnUsage})
	ovClick(q, pos["usage"][0], pos["usage"][1])
	histFrameFor(q, u, st)
	if st.usage.on {
		t.Fatal("再点一次没回到关系图")
	}

	// 没有端口时这颗钮不存在（与回收站同一条规则）：扫一遍也不该命中。
	u2 := newHistUI(fakeRelTree{g: relFixtureGraph()}, fakeLister{{ID: "C1", Current: true}})
	st2 := newHistoryState(u2)
	q2 := new(input.Router)
	histFrameFor(q2, u2, st2)
	if got := histScanHover(q2, u2, st2, &st2.btnUsage); got {
		t.Fatal("没接用量端口却画出了「用量」入口")
	}
}

// histScanHover 粗扫全窗，看某个点击件会不会被命中。
func histScanHover(q *input.Router, u *UI, st *historyState, c *widget.Clickable) bool {
	for y := 1; y < 560; y += 6 {
		for x := 1; x < 320; x += 6 {
			q.Queue(ovPointer(pointer.Move, x, y))
			histFrameFor(q, u, st)
			if c.Hovered() {
				return true
			}
		}
	}
	return false
}

// TestUsageRowsSections 行表分成三段：本会话 / 本月累计 / 按 provider；分项名空 = 未归属；
// 分项为空时给一行说明而不是空白。
func TestUsageRowsSections(t *testing.T) {
	t.Parallel()
	_, st, _ := newUsageHistUI(&fakeUsage{snap: usageFixture()})
	st.usage.on = true
	st.usage.snap = usageFixture()
	st.usage.have = true
	rows := st.usageRows()
	var heads []string
	var lines, named int
	for _, r := range rows {
		switch r.kind {
		case usageRowHead:
			heads = append(heads, r.label)
		case usageRowLine:
			lines++
			if r.label != "" {
				named++
			}
		}
	}
	// 前两行是小节自己的合计（名字由小节标题给），后面才是逐 provider 的行。
	if lines != 4 || named != 2 {
		t.Fatalf("账行 %d（带名字 %d），want 4/2", lines, named)
	}
	want := []string{i18n.T("ui.usage.session"), i18n.T("ui.usage.month"), i18n.T("ui.usage.providers")}
	if len(heads) != len(want) {
		t.Fatalf("小节 = %v, want %v", heads, want)
	}
	for i := range want {
		if heads[i] != want[i] {
			t.Fatalf("小节 %d = %q, want %q", i, heads[i], want[i])
		}
	}
	// 未归属桶的名字翻成文案，不把空串画上去。
	last := rows[len(rows)-1]
	if last.label != i18n.T("ui.usage.unowned") {
		t.Fatalf("未归属行 = %q, want %q", last.label, i18n.T("ui.usage.unowned"))
	}
	// 分项为空 → 补一行说明。
	st.usage.snap.Providers = nil
	if rows := st.usageRows(); rows[len(rows)-1].kind != usageRowBlank {
		t.Fatalf("空分项没补说明行: %+v", rows[len(rows)-1])
	}
}

// TestUsageMoneyAndDetail 金额位：没折算过写「未折算」，一次都没调用写 $0.0000（那是真的
// 零，不是「没填」）；次数为 0 时不把 0 也写上去。
func TestUsageMoneyAndDetail(t *testing.T) {
	t.Parallel()
	cases := []struct {
		g    port.UsageGroup
		want string
	}{
		{port.UsageGroup{Calls: 0}, "$0.0000"},
		{port.UsageGroup{Calls: 2, Uncosted: 2}, i18n.T("ui.usage.uncosted")},
		{port.UsageGroup{Calls: 2, Money: []port.UsageMoney{{Currency: "USD", Amount: 0.0123}}}, "$0.0123"},
		{port.UsageGroup{Calls: 3, Money: []port.UsageMoney{{Currency: "USD", Amount: 0.4}}, Uncosted: 1}, "$0.4000"}, // 部分未折算仍是真金额
		// 多币种各写各的、用 + 连（D392）：合成一个数就是错的，汇率不在这一层算。
		{port.UsageGroup{Calls: 2, Money: []port.UsageMoney{
			{Currency: "CNY", Amount: 0.4}, {Currency: "USD", Amount: 0.0123}}}, "¥0.4000 + $0.0123"},
	}
	for _, c := range cases {
		if got := usageMoney(c.g); got != c.want {
			t.Fatalf("usageMoney(%+v) = %q, want %q", c.g, got, c.want)
		}
	}
	// 命中率只在有过命中时出现。
	noCache := usageDetail(port.UsageGroup{In: 100, Out: 10, Calls: 1}, true)
	if strings.Contains(noCache, "%") {
		t.Fatalf("没有命中却写了百分比：%q", noCache)
	}
	withCache := usageDetail(port.UsageGroup{In: 100, Out: 10, CacheRead: 62, Calls: 1}, true)
	if !strings.Contains(withCache, "62%") {
		t.Fatalf("命中率没写出来：%q", withCache)
	}
	// token 折叠与 /cost 同一条规则。
	if got := usageTokens(12345); got != "12.3k" {
		t.Fatalf("usageTokens(12345) = %q, want 12.3k", got)
	}
	if got := usageTokens(9999); got != strconv.Itoa(9999) {
		t.Fatalf("usageTokens(9999) = %q, want 9999", got)
	}
	// 缓存写入（D392）：有写就写一格总量；有 TTL 明细才补括号。
	plainNoWrite := i18n.Tf("ui.usage.tokens", "in", "100", "out", "10") +
		i18n.Tf("ui.usage.calls", "n", "1")
	if got := usageDetail(port.UsageGroup{In: 100, Out: 10, Calls: 1}, true); got != plainNoWrite {
		t.Fatalf("没有写入时不该多出任何一段：%q", got)
	}
	plain := usageDetail(port.UsageGroup{In: 100, Out: 10, CacheWrite: 80, Calls: 1}, true)
	if want := i18n.Tf("ui.usage.cache_write", "n", "80", "ttl", ""); !strings.Contains(plain, want) {
		t.Fatalf("不分 TTL 的写入没写出来（要 %q）：%q", want, plain)
	}
	ttl := usageDetail(port.UsageGroup{In: 300, Out: 10, CacheWrite5m: 100, CacheWrite1h: 50, Calls: 1}, true)
	if want := i18n.Tf("ui.usage.cache_write_ttl", "a", "100", "b", "50"); !strings.Contains(ttl, want) {
		t.Fatalf("有 TTL 明细时应带括号（要 %q）：%q", want, ttl)
	}
	// 窄窗调用同一处（withTTL=false）：只给总量，不给会被截断的括号。
	narrow := usageDetail(port.UsageGroup{In: 300, Out: 10, CacheWrite5m: 100, CacheWrite1h: 50, Calls: 1}, false)
	if strings.Contains(narrow, i18n.Tf("ui.usage.cache_write_ttl", "a", "100", "b", "50")) {
		t.Fatalf("窄窗不该给 TTL 括号：%q", narrow)
	}
	if want := i18n.Tf("ui.usage.cache_write", "n", "150", "ttl", ""); !strings.Contains(narrow, want) {
		t.Fatalf("窄窗仍要给写入总量（要 %q）：%q", want, narrow)
	}
}

// TestUsageReloadOncePerKey 打开时取一次；同样的键不再取（不轮询）；会话用量变了才重取。
func TestUsageReloadOncePerKey(t *testing.T) {
	// 不可并行：本用例改写 u.opts.Status 的闭包捕获变量。
	fu := &fakeUsage{snap: usageFixture()}
	u, st, q := newUsageHistUI(fu)
	sumIn, sumOut := 1200, 340
	u.opts.Status = func() Status {
		return Status{Facts: port.SessionFacts{ConvID: "C1", SumIn: sumIn, SumOut: sumOut}}
	}
	st.usage.on = true
	histUsageWait(t, q, u, st, func() bool { return st.usage.have })
	if fu.calls() != 1 {
		t.Fatalf("首帧应取一次，实际 %d", fu.calls())
	}
	if fu.lastID() != conversation.ID("C1") {
		t.Fatalf("取的是 %q，want 当前会话 C1", fu.lastID())
	}
	for i := 0; i < 5; i++ {
		histFrameFor(q, u, st)
	}
	if fu.calls() != 1 {
		t.Fatalf("同样的键不该再取（实际 %d 次）——这就是不轮询", fu.calls())
	}
	sumIn = 2000
	histUsageWait(t, q, u, st, func() bool { return fu.calls() == 2 })
	// 刷新钮：清键再取一次。
	drainCh(u)
	st.reloadUsage()
	histUsageWait(t, q, u, st, func() bool { return fu.calls() == 3 })
}

// TestUsageKeepsNumbersOnFailure 后台汇总失败时保留上一版的数并标记「旧数」，不清空。
func TestUsageKeepsNumbersOnFailure(t *testing.T) {
	t.Parallel()
	fu := &fakeUsage{snap: usageFixture()}
	u, st, q := newUsageHistUI(fu)
	st.usage.on = true
	histUsageWait(t, q, u, st, func() bool { return st.usage.have })
	before := st.usage.snap.Month.Money
	fu.mu.Lock()
	fu.err = errUsageFake
	fu.mu.Unlock()
	st.reloadUsage()
	histUsageWait(t, q, u, st, func() bool { return st.usage.failed })
	if got := st.usage.snap.Month.Money; len(got) != len(before) || got[0].Amount != before[0].Amount {
		t.Fatalf("失败后数字被清掉了：%v → %v", before, got)
	}
}

// TestUsageClosedByTrash 进回收站时关掉用量视图：左栏换了语义，右栏不该还挂着「刚才那条
// 会话」的账（回收站里的条目还没被选中，谈不上它的用量）。
func TestUsageClosedByTrash(t *testing.T) {
	t.Parallel()
	_, st, _ := newUsageHistUI(&fakeUsage{snap: usageFixture()})
	st.usage.on = true
	st.enterTrash()
	if st.usage.on {
		t.Fatal("进回收站后用量视图没关掉")
	}
	st.exitTrash()
	if st.usage.on {
		t.Fatalf("退出回收站不该把视图又打开（on=%v）", st.usage.on)
	}
}

// errUsageFake 汇总失败的替身错误。
var errUsageFake = constErr("usage: boom")

// constErr 一行长的常量错误（测试用）。
type constErr string

func (e constErr) Error() string { return string(e) }

// TestUsageViewRenders 整窗离屏渲染：有数 / 空分项 / 深色三态都不 panic（排版回归的第一道闸）。
func TestUsageViewRenders(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		snap port.UsageSnapshot
		dark bool
	}{
		{"有数", usageFixture(), false},
		{"空分项", port.UsageSnapshot{MonthLabel: "2026-12"}, false},
		{"深色", usageFixture(), true},
	} {
		fu := &fakeUsage{snap: tc.snap}
		u, st, q := newUsageHistUI(fu)
		u.wins = newWinHost(nil)
		if tc.dark {
			u.applyTheme("dark")
		}
		st.usage.on = true
		histUsageWait(t, q, u, st, func() bool { return st.usage.have })
		if !st.usage.on || st.usage.snap.MonthLabel == "" {
			t.Fatalf("%s: 视图状态不对（on=%v label=%q）", tc.name, st.usage.on, st.usage.snap.MonthLabel)
		}
	}
}
