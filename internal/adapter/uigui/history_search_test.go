package uigui

// history_search_test.go 历史窗左栏会话搜索（P4-4）：
//   - 报告按会话分组（一条会话一组，标题命中只出组头）；
//   - 去抖到期后台扫描、结果填进左栏，扫描期间状态行说「正在扫描」；
//   - 「只看当前会话」把 Only 带进查询；
//   - 点命中行投 /switch 并在新快照回来后按消息 id 定位、设高亮；节点被预算裁掉时先抬预算；
//   - 无结果给空态，Esc / 跳转清空查询回到会话列表。

import (
	"context"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeSearcher 固定报告的搜索端口替身（got 非 nil 时把收到的查询记下来）。
type fakeSearcher struct {
	rep port.SearchReport
	err error
	got chan port.SearchQuery
}

func (f *fakeSearcher) SearchConversations(_ context.Context, q port.SearchQuery) (port.SearchReport, error) {
	if f.got != nil {
		f.got <- q
	}
	return f.rep, f.err
}

// histSearchUI 搜索态夹具：两个会话（C1 当前），关系图用固定 7 节点快照。
func histSearchUI(t *testing.T, fs *fakeSearcher) (*UI, *historyState, *input.Router) {
	t.Helper()
	list := fakeLister{
		{ID: "C1", Title: "甲", Messages: 3, Current: true},
		{ID: "C2", Title: "乙", Messages: 5},
	}
	u := newHistUI(fakeRelTree{g: relFixtureGraph()}, list)
	u.opts.Search = fs
	st := newHistoryState(u)
	q := new(input.Router)
	return u, st, q
}

// histSearchRun 跑一帧并把去抖往前拨：首帧记下 editAt，第二帧发起扫描。
func histSearchRun(t *testing.T, q *input.Router, u *UI, st *historyState, query string) {
	t.Helper()
	if st.filt.Text() != query {
		st.filt.SetText(query)
		histFrameFor(q, u, st)
	}
	st.search.editAt = time.Now().Add(-time.Second)
	histFrameFor(q, u, st)
}

// histSearchWait 等后台回投落进帧态（超时 = 扫描没回来）。
func histSearchWait(t *testing.T, q *input.Router, u *UI, st *historyState, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		histFrameFor(q, u, st)
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("等搜索结果超时")
}

// TestBuildHistSearchRows 分组：一条会话一组，组序 = 扫描序；标题命中不编造命中行。
func TestBuildHistSearchRows(t *testing.T) {
	at := time.Now()
	rows := buildHistSearchRows(port.SearchReport{Hits: []port.SearchHit{
		{Conversation: "C2", Title: "乙", Message: "m1", Snippet: "片段一", At: at},
		{Conversation: "C1", Title: "甲", Snippet: "甲", At: at}, // 标题命中
		{Conversation: "C2", Title: "乙", Message: "m2", Snippet: "片段二", At: at},
	}})
	if len(rows) != 4 {
		t.Fatalf("行数 = %d, want 4（乙组头 + 两条命中 + 甲组头）", len(rows))
	}
	if !rows[0].head || rows[0].conv != "C2" || rows[0].count != 2 {
		t.Fatalf("首行 = %+v, want 乙组头 count=2", rows[0])
	}
	if rows[1].head || rows[1].hit.Message != "m1" || rows[2].hit.Message != "m2" {
		t.Fatalf("组内命中序 = %+v / %+v, want m1、m2", rows[1], rows[2])
	}
	if !rows[3].head || rows[3].conv != "C1" || rows[3].count != 0 {
		t.Fatalf("尾行 = %+v, want 甲组头 count=0（只标题命中）", rows[3])
	}
}

// TestHistSearchFillsResults 输入查询 → 后台扫描 → 结果按会话分组显示，扫描态先说「正在扫描」。
func TestHistSearchFillsResults(t *testing.T) {
	at := time.Now()
	fs := &fakeSearcher{rep: port.SearchReport{Hits: []port.SearchHit{
		{Conversation: "C2", Title: "乙", Message: "a1", Snippet: "…咖啡…", At: at},
		{Conversation: "C2", Title: "乙", Message: "a2", Snippet: "…咖啡…", At: at},
	}}}
	u, st, q := histSearchUI(t, fs)

	st.filt.SetText("咖啡")
	histFrameFor(q, u, st)
	if !st.searchOn(u) {
		t.Fatal("查询非空时应进入搜索态")
	}
	st.search.editAt = time.Now().Add(-time.Second)
	histFrameFor(q, u, st)
	if !st.search.running {
		t.Fatal("扫描已发起但 running 没置位（状态行不会说「正在扫描」）")
	}

	histSearchWait(t, q, u, st, func() bool { return len(st.search.rows) > 0 })
	if st.search.running {
		t.Fatal("结果回来后 running 仍为真")
	}
	if len(st.search.rows) != 3 { // 乙组头 + 两条命中
		t.Fatalf("结果行 = %d, want 3（%+v）", len(st.search.rows), st.search.rows)
	}
	if !st.search.rows[0].head || st.search.rows[0].count != 2 {
		t.Fatalf("首行 = %+v, want 乙组头 count=2", st.search.rows[0])
	}
	// 空查询回到列表态。
	st.clearSearch()
	if st.searchOn(u) || len(st.search.rows) != 0 {
		t.Fatal("清空查询后应回到会话列表")
	}
}

// histSearchQuery 驱动帧直到后台扫描发来一条查询（去抖到期靠帧推进）。
func histSearchQuery(t *testing.T, q *input.Router, u *UI, st *historyState, fs *fakeSearcher) port.SearchQuery {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		histFrameFor(q, u, st)
		select {
		case got := <-fs.got:
			return got
		default:
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("等后台扫描发起超时")
	return port.SearchQuery{}
}

// TestHistSearchScopeOnly 切「当前会话」后查询带 Only = 当前会话 ID，并重新扫一趟。
func TestHistSearchScopeOnly(t *testing.T) {
	fs := &fakeSearcher{got: make(chan port.SearchQuery, 8)}
	u, st, q := histSearchUI(t, fs)

	histSearchRun(t, q, u, st, "咖啡")
	if got := histSearchQuery(t, q, u, st, fs); got.Only != "" {
		t.Fatalf("缺省范围带上了 Only=%q, want 空（全部会话）", got.Only)
	}

	st.search.scopeCur.Click()
	if got := histSearchQuery(t, q, u, st, fs); got.Only != "C1" {
		t.Fatalf("「当前会话」的 Only = %q, want C1", got.Only)
	}
}

// TestHistSearchJumpLocates 点命中行：投 /switch，切过去后按消息 id 定位并设高亮。
func TestHistSearchJumpLocates(t *testing.T) {
	at := time.Now()
	fs := &fakeSearcher{rep: port.SearchReport{Hits: []port.SearchHit{
		{Conversation: "C2", Title: "乙", Message: "a1", Snippet: "…咖啡…", At: at},
	}}}
	u, st, q := histSearchUI(t, fs)
	histSearchRun(t, q, u, st, "咖啡")
	histSearchWait(t, q, u, st, func() bool { return len(st.search.rows) > 0 })

	st.search.rowClick(1).Click() // 组头之后的第一条命中
	histFrameFor(q, u, st)
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != "switch" ||
			len(in.Command.Args) != 1 || in.Command.Args[0] != "C2" {
			t.Fatalf("点命中行投了 %+v, want switch C2", in.Command)
		}
	default:
		t.Fatal("点命中行没投命令")
	}
	if st.search.locate == nil || st.search.locate.msg != "a1" {
		t.Fatalf("待定位 = %+v, want a1", st.search.locate)
	}
	if st.searchOn(u) {
		t.Fatal("跳转后应清空查询回到会话列表")
	}

	// /switch 生效：新快照把 C2 标成当前 → 下一帧按 id 定位。
	u.opts.Lister = fakeLister{
		{ID: "C1", Title: "甲", Messages: 3},
		{ID: "C2", Title: "乙", Messages: 5, Current: true},
	}
	histFrameFor(q, u, st)
	if st.search.locate != nil {
		t.Fatal("定位没有兑现")
	}
	if st.graph.hlID != "a1" {
		t.Fatalf("高亮目标 = %q, want a1", st.graph.hlID)
	}
	if st.graph.viewPending != vaNone || st.graph.locateIdx < 0 {
		// viewPending 在帧首被消费掉；locateIdx 记着这次对准的目标。
		t.Fatalf("取景未执行（locateIdx=%d）", st.graph.locateIdx)
	}
}

// TestHistSearchEnterJumpsFirst 回车 = 点首条（与设置窗搜索同一套）：搜索框有焦点时按回车，
// 切到首条结果所在会话并清空查询。
func TestHistSearchEnterJumpsFirst(t *testing.T) {
	t.Parallel()
	fs := &fakeSearcher{rep: port.SearchReport{Hits: []port.SearchHit{
		{Conversation: "C2", Title: "乙", Message: "a1", Snippet: "…咖啡…", At: time.Now()},
	}}}
	u, st, q := histSearchUI(t, fs)
	histSearchRun(t, q, u, st, "咖啡")
	histSearchWait(t, q, u, st, func() bool { return len(st.search.rows) > 0 })

	// 编辑器只有点过之后才收键盘：先点一下搜索框（左栏标题行下方的输入区）。
	ovClick(q, 100, 35)
	histFrameFor(q, u, st)
	q.Queue(key.Event{Name: key.NameEnter, State: key.Press})
	histFrameFor(q, u, st)

	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != "switch" ||
			len(in.Command.Args) != 1 || in.Command.Args[0] != "C2" {
			t.Fatalf("回车投了 %+v, want switch C2", in.Command)
		}
	default:
		t.Fatal("回车没跳首条")
	}
	if st.searchOn(u) || st.filt.Text() != "" {
		t.Fatalf("跳完应清空查询（query=%q）", st.filt.Text())
	}
}

// TestHistSearchLocateRaisesBudget 目标节点被预算裁掉时先把预算抬到硬顶，再定位。
func TestHistSearchLocateRaisesBudget(t *testing.T) {
	u, st, q := histSearchUI(t, &fakeSearcher{})
	// 预算收到 1：7 节点树里只留锚点，a1 不在切片里。
	st.budget = 1
	st.vis = relBudget(st.model, st.budget)
	st.graph.rebuild(st.model, st.vis)
	if st.graph.localOf("a1") >= 0 {
		t.Fatal("夹具前提不成立：a1 仍在预算切片里")
	}
	st.search.locate = &histLocate{conv: "C1", msg: "a1"}
	histFrameFor(q, u, st)
	if st.budget <= 1 {
		t.Fatalf("预算没抬（%d）：目标被裁掉就定位不到", st.budget)
	}
	histFrameFor(q, u, st)
	if st.graph.hlID != "a1" {
		t.Fatalf("抬预算后仍未定位（hlID=%q）", st.graph.hlID)
	}
}

// TestHistSearchEmptyState 没有命中：结果为空、running 归零，并渲染一帧不 panic。
func TestHistSearchEmptyState(t *testing.T) {
	u, st, q := histSearchUI(t, &fakeSearcher{rep: port.SearchReport{}})
	histSearchRun(t, q, u, st, "不存在的词")
	histSearchWait(t, q, u, st, func() bool { return !st.search.isBusy() && !st.search.running })
	if len(st.search.rows) != 0 {
		t.Fatalf("空报告却出了 %d 行", len(st.search.rows))
	}
	histFrameFor(q, u, st)
}

// TestHistRelTime 相对时间：刚刚 / 分钟 / 小时 / 天 / 同年日期 / 跨年日期。
func TestHistRelTime(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.Local)
	cases := []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Second), i18n.T("ui.history.time_now")},
		{now.Add(-5 * time.Minute), i18n.Tf("ui.history.time_minutes", "n", 5)},
		{now.Add(-3 * time.Hour), i18n.Tf("ui.history.time_hours", "n", 3)},
		{now.Add(-3 * 24 * time.Hour), i18n.Tf("ui.history.time_days", "n", 3)},
		{time.Date(2026, 3, 2, 10, 0, 0, 0, time.Local), "03-02"},
		{time.Date(2025, 12, 30, 10, 0, 0, 0, time.Local), "2025-12-30"},
	}
	for _, c := range cases {
		if got := histRelTime(now, c.at); got != c.want {
			t.Errorf("histRelTime(%v) = %q, want %q", c.at, got, c.want)
		}
	}
	if got := histRelTime(now, time.Time{}); got != "" {
		t.Errorf("零值时间 = %q, want 空", got)
	}
}
