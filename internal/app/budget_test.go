package app

// budget_test.go 每日花费预算（BUDGET）：请求前闸门、可见记录节点、按轮记账、
// `/usage` 预算行与 Session 层静默收场。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/budget"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// budgetClock 可拨动的时钟（预算适配器按本地日期分桶）。
type budgetClock struct{ now time.Time }

func (c *budgetClock) Now() time.Time { return c.now }

func newBudgetGuard(t *testing.T, limits port.BudgetLimits) *budget.Guard {
	t.Helper()
	clock := &budgetClock{now: time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)}
	g, err := budget.New(t.TempDir(), clock, limits)
	if err != nil {
		t.Fatalf("new budget guard: %v", err)
	}
	return g
}

func usdUsage(amount float64) conversation.Usage {
	return conversation.Usage{InputTokens: 10, OutputTokens: 5, CostUSD: amount, CostCurrency: "USD"}
}

func historyMessage(events []port.Event) (conversation.Message, bool) {
	for _, ev := range events {
		if he, ok := ev.(port.HistoryEvent); ok {
			return he.Message, true
		}
	}
	return conversation.Message{}, false
}

// TestBudgetStopsBeforeRequestAndRecordsNote 已在软线之上：不发请求，落一条
// RoleInject/Source=budget/TrustHost/Trigger=false 的可见记录并广播 HistoryEvent。
func TestBudgetStopsBeforeRequestAndRecordsNote(t *testing.T) {
	g := newBudgetGuard(t, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})
	if err := g.Record(conversation.ID("conv"), usdUsage(8)); err != nil {
		t.Fatal(err)
	}
	llm := &scriptLLM{t: t} // 没有脚本：一旦 Generate 就会失败
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{Budget: g}, Config{})
	c := newConv(t)
	before := len(c.Path())

	err := a.Run(context.Background(), c)
	if !errors.Is(err, ErrBudgetBlocked) {
		t.Fatalf("err = %v, want ErrBudgetBlocked", err)
	}
	if len(llm.requests) != 0 {
		t.Fatalf("到软线还发了 %d 次模型请求", len(llm.requests))
	}
	path := c.Path()
	if len(path) != before+1 {
		t.Fatalf("只应追加一条预算记录，路径长度 %d -> %d", before, len(path))
	}
	note := path[len(path)-1]
	want := modeltext.BudgetStopNote("global daily", "soft threshold", "$8.0000", "$10.0000")
	if note.Role != conversation.RoleInject || note.Source != "budget" ||
		note.Trust != conversation.TrustHost || note.Trigger {
		t.Fatalf("预算记录字段 = role:%q source:%q trust:%q trigger:%v", note.Role, note.Source, note.Trust, note.Trigger)
	}
	if len(note.Content) != 1 || note.Content[0].Text != want {
		t.Fatalf("预算记录正文 = %+v, want %q", note.Content, want)
	}
	got, ok := historyMessage(rec.events)
	if !ok || got.ID != note.ID || got.Source != "budget" {
		t.Fatalf("缺少 HistoryEvent 或节点不符：%+v", rec.events)
	}
}

// TestBudgetRecordsRoundAndStopsBeforeNextRequest 单轮（工具调用）结束后记账；下一请求前
// 到软线就停：已生成的工具轮按 done 提交，再挂预算记录，第二次模型请求不发。
func TestBudgetRecordsRoundAndStopsBeforeNextRequest(t *testing.T) {
	g := newBudgetGuard(t, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})
	usage := usdUsage(8)
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		{steps: []scriptStep{
			{delta: port.Delta{ToolCalls: []port.ToolCallDelta{{Index: 0, ID: "c1", Name: "echo", ArgsDelta: `{}`}}}},
			{delta: port.Delta{Usage: &usage}},
		}},
		// 第二个流永远不该被消费。
		textStream("第二轮"),
	}}
	rec := &recorder{}
	runner := &fakeRunner{
		specs:   []tool.Spec{{Name: "echo"}},
		results: map[tool.CallID]tool.Result{"c1": {CallID: "c1", OK: true, Output: "pong"}},
	}
	a := newAgent(t, llm, rec, Deps{Budget: g, Tools: runner}, Config{})
	c := newConv(t)

	err := a.Run(context.Background(), c)
	if !errors.Is(err, ErrBudgetBlocked) {
		t.Fatalf("err = %v, want ErrBudgetBlocked", err)
	}
	if len(llm.requests) != 1 {
		t.Fatalf("requests = %d, want 1（第二请求前应被预算闸拦下）", len(llm.requests))
	}
	path := c.Path()
	if len(path) != 4 {
		t.Fatalf("path len = %d, want 4 (root,user,turn,inject)", len(path))
	}
	turn := path[2]
	if turn.Role != conversation.RoleAssistant || turn.Outcome != conversation.OutcomeDone {
		t.Fatalf("工具轮节点 = %+v, want done", turn)
	}
	if _, err := toolPartOfOK(turn, 0); err != nil {
		t.Fatal(err)
	}
	note := path[3]
	if note.Role != conversation.RoleInject || note.Source != "budget" || note.Trust != conversation.TrustHost || note.Trigger {
		t.Fatalf("预算记录 = %+v", note)
	}
	if !strings.Contains(note.Content[0].Text, "soft threshold") {
		t.Fatalf("预算记录正文 = %q", note.Content[0].Text)
	}
	st, err := g.Status(conversation.ID("conv"))
	if err != nil {
		t.Fatal(err)
	}
	if st.GlobalSpent != 8 || st.SessionSpent != 8 {
		t.Fatalf("台账 = %+v, want global/session 8", st)
	}
}

// TestBudgetStopDropsInjectOnlyBuffer 压缩后二次预算检查命中的边界：缓冲里只有 steer
// 注入时退回队列、不提交空的 assistant 节点，预算记录仍挂在当前 Head 之后。
func TestBudgetStopDropsInjectOnlyBuffer(t *testing.T) {
	g := newBudgetGuard(t, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})
	if err := g.Record(conversation.ID("conv"), usdUsage(8)); err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{Budget: g}, Config{})
	c := newConv(t)
	before := len(c.Path())

	buf := newTurnBuffer(a.ids.MessageID())
	buf.addInjects([]pendingInjection{{
		source: "tool", trust: conversation.TrustHost,
		parts: []conversation.Part{{Kind: conversation.PartText, Text: "injected"}},
	}})
	_, stop, err := g.Check(c.ID)
	if err != nil || stop == nil {
		t.Fatalf("check = %v, %+v", err, stop)
	}
	if err := a.stopForBudget(context.Background(), c, buf, stop); !errors.Is(err, ErrBudgetBlocked) {
		t.Fatalf("stopForBudget err = %v, want ErrBudgetBlocked", err)
	}
	path := c.Path()
	if len(path) != before+1 {
		t.Fatalf("只应追加一条预算记录，路径 %d -> %d", before, len(path))
	}
	if last := path[len(path)-1]; last.Role != conversation.RoleInject || last.Source != "budget" {
		t.Fatalf("末节点 = %+v, want budget 注入记录", last)
	}
	if !buf.empty() {
		t.Fatal("仅注入的缓冲应被退回清空，不留在缓冲里")
	}
}

// toolPartOfOK 读取节点第一个工具分片（带结果）以确认工具轮完整提交。
func toolPartOfOK(m conversation.Message, idx int) (conversation.Part, error) {
	n := 0
	for _, p := range m.Content {
		if p.Kind == conversation.PartTool {
			if n == idx {
				return p, nil
			}
			n++
		}
	}
	return conversation.Part{}, fmt.Errorf("节点缺少第 %d 个工具分片", idx)
}

// TestUsageShowsBudgetLine 轮末记账后 `/usage` 多出预算行：今日分币种金额、
// 全局/会话上限与占比、软线、跨币种排除次数。
func TestUsageShowsBudgetLine(t *testing.T) {
	g := newBudgetGuard(t, port.BudgetLimits{Currency: "USD", Daily: 10, SessionDaily: 5, SoftRatio: 0.8})
	store := newMemStore()
	rec := &recorder{}
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		withUsage(textStream("答"), usdUsage(3.2)),
	}}
	a := newAgent(t, llm, rec, Deps{Budget: g}, Config{})
	s, err := NewSession(context.Background(), SessionDeps{
		Store: store, Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime}, UI: rec,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if err := g.Record(s.cur.ID, conversation.Usage{
		InputTokens: 1, OutputTokens: 1, CostUSD: 50, CostCurrency: "CNY",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "hi"}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "usage"}})
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	detail := strings.Join([]string{
		i18n.Tf("session.usage.budget_global", "spent", "$3.2000", "limit", "$10.0000", "pct", "32"),
		i18n.Tf("session.usage.budget_session", "spent", "$3.2000", "limit", "$5.0000", "pct", "64"),
		i18n.Tf("session.usage.budget_soft", "pct", "80"),
		i18n.Tf("session.usage.budget_excluded", "n", "1"),
	}, i18n.T("session.usage.budget_sep"))
	wantLine := i18n.Tf("session.usage.budget_today", "amount", "¥50.0000 + $3.2000", "detail", detail)
	if !strings.HasSuffix(out, "\n"+wantLine) {
		t.Fatalf("/usage 缺少预算行：\n得到：%q\n期望结尾：%q", out, wantLine)
	}
	rep, err := a.UsageReport(context.Background(), s.cur)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Budget == nil || rep.Budget.GlobalSpent != 3.2 || rep.Budget.SessionSpent != 3.2 ||
		rep.Budget.ExcludedCalls != 1 {
		t.Fatalf("UsageReport.Budget = %+v", rep.Budget)
	}
}

// TestBudgetUsageLineNoCaps 未设上限且今日无花费不显示；有花费但未设上限时写明未设上限。
func TestBudgetUsageLineNoCaps(t *testing.T) {
	if got := budgetUsageLine(nil); got != "" {
		t.Fatalf("nil 状态应空串：%q", got)
	}
	empty := &port.BudgetStatus{Currency: "USD", SoftRatio: 0.8}
	if got := budgetUsageLine(empty); got != "" {
		t.Fatalf("无上限且无花费应空串：%q", got)
	}
	spent := &port.BudgetStatus{
		Currency: "USD", SoftRatio: 0.8,
		Today: []port.UsageMoney{{Currency: "USD", Amount: 1.5}},
	}
	line := budgetUsageLine(spent)
	if !strings.Contains(line, i18n.T("session.usage.budget_no_caps")) || !strings.Contains(line, "$1.5000") {
		t.Fatalf("无上限但有花费 = %q", line)
	}
}

// TestBudgetStopSilentAtSession 会话层：预算闸拦下不是错误（Handle 返 nil），用户消息与
// 预算记录都落盘，待发队列不再续跑。
func TestBudgetStopSilentAtSession(t *testing.T) {
	g := newBudgetGuard(t, port.BudgetLimits{Currency: "USD", Daily: 10, SoftRatio: 0.8})
	store := newMemStore()
	rec := &recorder{}
	llm := &scriptLLM{t: t}
	a := newAgent(t, llm, rec, Deps{Budget: g}, Config{})
	s, err := NewSession(context.Background(), SessionDeps{
		Store: store, Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime}, UI: rec,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	id := s.cur.ID
	if err := g.Record(id, usdUsage(8.5)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "继续"}); err != nil {
		t.Fatalf("预算到线应按正常结束处理，err = %v", err)
	}
	if len(llm.requests) != 0 {
		t.Fatalf("requests = %d, want 0", len(llm.requests))
	}
	saved, err := store.Load(context.Background(), id)
	if err != nil {
		t.Fatalf("load saved: %v", err)
	}
	path := saved.Path()
	if len(path) < 3 || path[len(path)-2].Role != conversation.RoleUser || path[len(path)-1].Source != "budget" {
		t.Fatalf("落盘路径 = %+v", path)
	}
}

// errBudget 始终报错的预算替身：台账故障要上浮成错误，不能当成到线静默收场。
type errBudget struct{ err error }

func (b errBudget) Check(conversation.ID) (port.BudgetStatus, *port.BudgetStop, error) {
	return port.BudgetStatus{}, nil, b.err
}
func (b errBudget) Record(conversation.ID, conversation.Usage) error { return b.err }
func (b errBudget) Status(conversation.ID) (port.BudgetStatus, error) {
	return port.BudgetStatus{}, b.err
}

// TestBudgetLedgerErrorSurfaces 台账读取失败：不发请求、返回带原因的错误（不是 ErrBudgetBlocked）。
func TestBudgetLedgerErrorSurfaces(t *testing.T) {
	boom := errors.New("磁盘坏了")
	llm := &scriptLLM{t: t}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{Budget: errBudget{err: boom}}, Config{})
	c := newConv(t)
	before := len(c.Path())

	err := a.Run(context.Background(), c)
	if !errors.Is(err, boom) || errors.Is(err, ErrBudgetBlocked) {
		t.Fatalf("err = %v, want 包装 boom 且不是 ErrBudgetBlocked", err)
	}
	if len(llm.requests) != 0 {
		t.Fatalf("台账坏了还发了 %d 次请求", len(llm.requests))
	}
	if len(c.Path()) != before {
		t.Fatalf("空缓冲不该落节点：%d -> %d", before, len(c.Path()))
	}
}

// noticeBudget 记录预算记账失败的预算替身：Check/Status 正常，Record 总报错。
type noticeBudget struct{}

func (noticeBudget) Check(conversation.ID) (port.BudgetStatus, *port.BudgetStop, error) {
	return port.BudgetStatus{Currency: "USD"}, nil, nil
}
func (noticeBudget) Record(conversation.ID, conversation.Usage) error {
	return errors.New("ledger write failed")
}
func (noticeBudget) Status(id conversation.ID) (port.BudgetStatus, error) {
	return port.BudgetStatus{Currency: "USD"}, nil
}

// TestBudgetRecordFailureNotices 记账写盘失败只发 Attention 提示，不打断已完成的回答。
func TestBudgetRecordFailureNotices(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{withUsage(textStream("pong"), usdUsage(1))}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{Budget: noticeBudget{}}, Config{})
	c := newConv(t)
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("记账失败不应打断回答：%v", err)
	}
	found := false
	for _, ev := range rec.events {
		ne, ok := ev.(port.NoticeEvent)
		if ok && ne.Attention && strings.Contains(ne.Text, "ledger write failed") {
			found = true
		}
	}
	if !found {
		t.Fatalf("没有 Attention 记账失败提示：%v", eventNames(rec.events))
	}
	if path := c.Path(); len(path) != 3 || path[2].Content[0].Text != "pong" {
		t.Fatalf("回答节点 = %+v", path)
	}
}
