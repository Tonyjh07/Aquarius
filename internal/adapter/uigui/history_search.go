package uigui

// history_search.go 历史窗左栏的会话搜索（P4-4）：按正文在全部会话里找一条旧回答。
//
// 为什么不是又一个窗：搜索的结果要落到「哪条会话的哪个节点」，而会话树、按 id 定位、节点
// 高亮都在历史窗里；另开一窗只是把跳转拆成两步。设置窗的搜索（D384）已经给出同款交互：
// 输入过滤 → 结果列表 → 点击定位；这里把「页里的行」换成「会话里的消息」。
//
// **入口就是原来那个过滤框**：空查询时它仍按标题/ID 即时过滤列表（D322 的客户端过滤），
// 非空时左栏换成搜索结果，由后台扫描填进来。这样不新增按钮、不新增窗，也不会出现两个
// 输入框各筛一半的情况。
//
// **扫描在后台**：port.SessionSearcher 会逐会话读盘，放帧循环里就是让打字跟着扫盘卡。
// 去抖到期（histSearchDelay）才发起一趟；同一时刻只跑一趟（s.busy），回投按序号认领——
// 用户继续打字时，旧查询的结果直接丢掉。窗口靠 st.inval 被叫醒（与缩略图同一套）。
//
// **分组**：一条会话一组（组头 = 标题 + 命中条数），组内按扫描序列命中片段与相对时间。
// 组头可点 = 切到该会话；命中行可点 = 切过去并定位到那条消息（关系图取景 + 短暂高亮）。
// 只有标题命中的会话只出组头，不编造一条「命中行」。

import (
	"context"
	"sync"
	"time"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const (
	// histSearchColumnDp 搜索态左栏宽度：200dp 里塞不下「片段两行 + 时间」，一行一个词就折。
	histSearchColumnDp unit.Dp = 260
	// histSearchDelay 去抖：停手这么久才发起扫描。扫全库是逐会话读盘，键落键发会把盘打满。
	histSearchDelay = 280 * time.Millisecond
	// histSearchHitCap 结果上限（与 `/search` 的命令面同一口径，D322）。
	histSearchHitCap = 100
)

// histSearchRow 结果列表一行：组头或组内一条命中。
type histSearchRow struct {
	head  bool
	conv  conversation.ID
	title string // 组头：会话标题
	count int    // 组头：组内命中数（0 = 只按标题命中）
	hit   port.SearchHit
}

// histLocate 待定位：切到 conv 之后把关系图对准 msg（跳转横跨 /switch，故要等快照回来）。
type histLocate struct {
	conv conversation.ID
	msg  conversation.MessageID
}

// histSearchReply 后台扫描的回投（seq = 发起时的序号，用来丢弃过期结果）。
type histSearchReply struct {
	seq int
	rep port.SearchReport
	err error
}

// histSearchState 搜索框的帧态（除 mu 保护的三项外，仅历史窗 goroutine 读写）。
type histSearchState struct {
	rows   []histSearchRow
	list   widget.List
	clicks []*widget.Clickable
	// scopeCurrent 「只看当前会话」：默认全部会话。
	scopeCurrent       bool
	scopeAll, scopeCur widget.Clickable

	q       string    // 上帧的查询（变化即重置结果）
	scope   string    // 上帧的范围键（"" = 全部会话，"cur" = 只看当前会话）
	key     string    // 已发起扫描的键（查询 + 范围）；空 = 还没发
	editAt  time.Time // 最近一次查询/范围变化时刻（去抖基准）
	seq     int       // 扫描序号：只认最新一趟的回投
	running bool
	failed  int
	more    int
	locate  *histLocate

	// 跨 goroutine：busy = 有 worker 在跑；reply = 最近一次回投（帧首认领后清空）。
	mu    sync.Mutex
	busy  bool
	reply histSearchReply
}

// searchActive 查询非空 = 左栏处于搜索态。
func (st *historyState) searchActive() bool {
	return normSearch(st.filt.Text()) != ""
}

// searchOn 是否真的走搜索：没有搜索端口时退回纯标题过滤（headless 测试与未接线的路径）。
func (st *historyState) searchOn(u *UI) bool {
	return u.opts.Search != nil && st.searchActive()
}

// clearSearch 清空查询与结果（Esc / 跳转之后）。
func (st *historyState) clearSearch() {
	st.filt.SetText("")
	s := &st.search
	s.q, s.key = "", ""
	s.rows = nil
	s.failed, s.more = 0, 0
	s.running = false
	s.seq++ // 在飞的那趟作废
}

// currentID 当前会话的 ID（没有快照时为空）。
func (st *historyState) currentID() conversation.ID {
	for _, s := range st.sessions {
		if s.Current {
			return s.ID
		}
	}
	return ""
}

// rowClick 第 i 行的点击件（按行序 get-or-create）。
func (s *histSearchState) rowClick(i int) *widget.Clickable {
	for len(s.clicks) <= i {
		s.clicks = append(s.clicks, new(widget.Clickable))
	}
	return s.clicks[i]
}

// isBusy 是否有扫描在跑（跨 goroutine 读 busy）。
func (s *histSearchState) isBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}

// syncSearch 帧首的搜索事务：认领回投 → 查询/范围变化作废旧结果 → 去抖到期发起扫描。
func (st *historyState) syncSearch(gtx layout.Context, u *UI) {
	s := &st.search
	if u.opts.Search == nil {
		return
	}
	// 1. 认领回投：序号对不上 = 用户已经改了查询，这份结果只配丢弃。
	s.mu.Lock()
	reply := s.reply
	s.reply = histSearchReply{}
	s.mu.Unlock()
	if reply.seq != 0 && reply.seq == s.seq {
		s.running = false
		if reply.err == nil {
			s.rows = buildHistSearchRows(reply.rep)
			s.failed, s.more = reply.rep.Failed, reply.rep.More
		}
	}
	// 2. 查询 / 范围变了：结果作废，重新去抖。
	q := normSearch(st.filt.Text())
	scope := ""
	if s.scopeCurrent {
		scope = "cur"
	}
	if q != s.q || scope != s.scope {
		s.q, s.scope = q, scope
		s.editAt = gtx.Now
		s.rows = nil
		s.failed, s.more = 0, 0
		s.running = q != ""
		s.key = ""
		s.seq++
	}
	if q == "" {
		return
	}
	// 搜索态不画选择框与动作条：留着批量选择态只会让「点结果」与「挑一行」两套语义打架。
	if st.selMode {
		st.exitSelMode()
	}
	// 3. 去抖到期且没有在跑的扫描 → 发起。到期靠定时唤帧，不做逐帧轮询。
	key := q
	if scope != "" {
		key += "|" + scope
	}
	if s.key == key || s.isBusy() {
		return
	}
	if wait := s.editAt.Add(histSearchDelay); gtx.Now.Before(wait) {
		gtx.Execute(op.InvalidateCmd{At: wait})
		return
	}
	st.startSearch(u, q, key)
}

// startSearch 交一趟后台扫描。同一时刻只跑一趟（busy）：扫全库是读盘，叠着跑只会互相拖慢，
// 而用户继续打字时最新那趟的结果才是要的。
func (st *historyState) startSearch(u *UI, q, key string) {
	s := &st.search
	s.seq++
	seq := s.seq
	s.key = key
	s.running = true
	query := port.SearchQuery{Text: q, Limit: histSearchHitCap}
	if s.scopeCurrent {
		query.Only = st.currentID()
	}
	inval := st.inval
	s.mu.Lock()
	s.busy = true
	s.mu.Unlock()
	go func() {
		rep, err := u.opts.Search.SearchConversations(context.Background(), query)
		s.mu.Lock()
		s.reply = histSearchReply{seq: seq, rep: rep, err: err}
		s.busy = false
		s.mu.Unlock()
		if inval != nil {
			inval()
		}
	}()
}

// buildHistSearchRows 报告 → 扁平行表：一条会话一组（组头 + 组内命中），组序 = 扫描序
// （即左栏原有的会话序：置顶在前、按更新时间降序）。只有标题命中的会话只出组头。
func buildHistSearchRows(rep port.SearchReport) []histSearchRow {
	idx := map[conversation.ID]int{}
	var heads []histSearchRow
	var hits [][]port.SearchHit
	for _, h := range rep.Hits {
		if h.Conversation == "" {
			continue
		}
		i, ok := idx[h.Conversation]
		if !ok {
			i = len(heads)
			idx[h.Conversation] = i
			heads = append(heads, histSearchRow{head: true, conv: h.Conversation, title: h.Title})
			hits = append(hits, nil)
		}
		if h.Message != "" {
			hits[i] = append(hits[i], h)
		}
	}
	rows := make([]histSearchRow, 0, len(heads)+len(rep.Hits))
	for i := range heads {
		heads[i].count = len(hits[i])
		rows = append(rows, heads[i])
		for _, h := range hits[i] {
			rows = append(rows, histSearchRow{conv: h.Conversation, hit: h})
		}
	}
	return rows
}

// dispatchSearch 搜索态的点击与键盘：范围切换、结果行跳转、回车跳首条、Esc 清空查询。
func (st *historyState) dispatchSearch(u *UI, gtx layout.Context) {
	s := &st.search
	// 回车 → SubmitEvent（编辑器自带语义，与设置窗搜索同一套）：必须自己取尽，
	// material.Editor.Layout 内部也会 Update 但把提交事件丢掉。
	st.filt.Submit = true
	for {
		evt, ok := st.filt.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := evt.(widget.SubmitEvent); isSubmit && len(s.rows) > 0 {
			st.jumpSearch(u, s.rows[0])
			return
		}
	}
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &st.filt, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
			st.clearSearch()
			return
		}
	}
	switch {
	case s.scopeAll.Clicked(gtx):
		s.scopeCurrent = false
	case s.scopeCur.Clicked(gtx):
		s.scopeCurrent = true
	}
	for i := range s.rows {
		if !s.rowClick(i).Clicked(gtx) {
			continue
		}
		st.jumpSearch(u, s.rows[i])
		return
	}
}

// jumpSearch 点结果：切到该会话；正文命中再记下待定位，等快照回来由 tryLocate 兑现。
// 跳完清空查询回到会话列表——结果留着只会挡住「我现在在哪条会话」。
func (st *historyState) jumpSearch(u *UI, r histSearchRow) {
	if r.conv == "" {
		return
	}
	st.search.locate = nil
	if r.hit.Message != "" {
		st.search.locate = &histLocate{conv: r.conv, msg: r.hit.Message}
	}
	if st.currentID() != r.conv {
		postCommand(u, uiCmdSwitch, string(r.conv))
	}
	st.clearSearch()
}

// tryLocate 兑现待定位：等目标会话成为当前会话（/switch 异步生效）后，在关系图里按 id
// 找到节点、取景并高亮。节点不在预算切片里时先把预算抬到硬顶——搜索是「带我去看这条」，
// 目标不该因为「呈现 M」被裁掉就找不到。
func (st *historyState) tryLocate(gtx layout.Context) {
	l := st.search.locate
	if l == nil || st.graph == nil || st.model == nil {
		return
	}
	if st.currentID() != l.conv {
		return
	}
	if li := st.graph.localOf(l.msg); li >= 0 {
		st.graph.locate(li, gtx.Now)
		st.search.locate = nil
		return
	}
	// 目标可能被折进注入组：展开它所在的组后再定位。
	if mi, ok := st.model.index[l.msg]; ok {
		for head, grp := range st.vis.groups {
			for _, mem := range grp.Members {
				if mem == mi {
					st.expandInjectGroup(st.model.nodes[head].id)
					gtx.Execute(op.InvalidateCmd{})
					return
				}
			}
		}
	}
	top := st.model.total
	if top > relHardCap {
		top = relHardCap
	}
	if st.budget < top {
		st.budget = top
		st.vis = relBudgetExpanded(st.model, st.budget, st.injectOpen)
		st.graph.rebuild(st.model, st.vis)
		gtx.Execute(op.InvalidateCmd{}) // 下一帧按新的切片再找一次
		return
	}
	st.search.locate = nil // 硬顶也装不下（超长会话）：只切会话，不假装定位成功
}

// ——— 绘制 ———

// histSearchColumn 搜索态左栏：标题行 → 搜索框 → 范围切换 → 结果列表 → 状态行。
func histSearchColumn(gtx layout.Context, th *material.Theme, u *UI, st *historyState) layout.Dimensions {
	return layout.UniformInset(unit.Dp(8)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return histLeftHeader(gtx, th, st, 0) // 搜索视图不显示待确认计数与三态点
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return histFilterBox(gtx, th, &st.filt, i18n.T("ui.history.search_hint"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return st.searchScopeRow(gtx, th)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return st.searchResults(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return st.searchStatus(gtx, th)
			}),
		)
	})
}

// searchScopeRow 范围切换：「全部会话」/「当前会话」两颗文字钮，选中项用品牌色。
func (st *historyState) searchScopeRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	chip := func(c *widget.Clickable, label string, on bool) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Right: unit.Dp(10)}.
					Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Caption(th, label)
						if on {
							l.Color = paperOf().brand
							l.Font.Weight = font.Bold
						} else {
							l.Color = paperOf().text3
						}
						return l.Layout(gtx)
					})
			})
		}
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(chip(&st.search.scopeAll, i18n.T("ui.history.search_scope_all"), !st.search.scopeCurrent)),
		layout.Rigid(chip(&st.search.scopeCur, i18n.T("ui.history.search_scope_current"), st.search.scopeCurrent)),
	)
}

// searchResults 结果列表；一条都没有时结果区换成一句空态（扫描中不说「没有匹配」——
// 那一趟还没有结论，说了就是提前判负）。
func (st *historyState) searchResults(gtx layout.Context, th *material.Theme) layout.Dimensions {
	s := &st.search
	if len(s.rows) == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if s.running {
				return layout.Dimensions{}
			}
			l := material.Label(th, paperNoteSp(th), i18n.T("ui.history.search_empty"))
			l.Color = paperOf().text3
			return l.Layout(gtx)
		})
	}
	return material.List(th, &s.list).Layout(gtx, len(s.rows), func(gtx layout.Context, i int) layout.Dimensions {
		return st.searchRowItem(gtx, th, i)
	})
}

// searchRowItem 一行结果：组头（标题 + 条数）或命中行（片段 + 相对时间）。点整行即跳转。
//
// 间距按行型分：组头之上留一档空（组与组之间要断开，否则上一组最后一条命中之后紧贴
// 下一组标题，读成同一组里多了一条），组内命中之间只留半档。
func (st *historyState) searchRowItem(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	r := st.search.rows[i]
	top := unit.Dp(3)
	if r.head && i > 0 {
		top = unit.Dp(12)
	}
	return st.search.rowClick(i).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: top, Bottom: unit.Dp(3), Left: unit.Dp(4), Right: unit.Dp(4)}.
			Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if r.head {
					return histSearchHead(gtx, th, r)
				}
				return histSearchHitRow(gtx, th, r)
			})
	})
}

// histSearchHead 组头：会话标题（占满剩余宽度并省略）+ 命中条数（标题命中时不显示条数）。
func histSearchHead(gtx layout.Context, th *material.Theme, r histSearchRow) layout.Dimensions {
	title := r.title
	if title == "" {
		title = i18n.T("ui.history.new_session")
	}
	kids := []layout.FlexChild{
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperNoteSp(th), title)
			l.Color = paperOf().text
			l.Font.Weight = font.Bold
			l.MaxLines = 1
			return l.Layout(gtx)
		}),
	}
	if r.count > 0 {
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), i18n.Tf("ui.history.search_hits", "n", r.count))
			l.Color = paperOf().text3
			l.MaxLines = 1
			return l.Layout(gtx)
		}))
	} else {
		// 只按标题命中的会话没有命中行可挂，在这里说清它凭什么是结果：否则这一行与
		// 组内命中行同字号同色，读起来像一条没有片段的命中。
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperMicroSp(th), i18n.T("ui.history.search_title_hit"))
			l.Color = paperOf().text3
			l.MaxLines = 1
			return l.Layout(gtx)
		}))
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, kids...)
}

// histSearchHitRow 命中行：片段最多两行，下面一行相对时间（微标、第三档灰）。
func histSearchHitRow(gtx layout.Context, th *material.Theme, r histSearchRow) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperNoteSp(th), r.hit.Snippet)
				l.Color = paperOf().text
				l.MaxLines = 2
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), histRelTime(gtx.Now, r.hit.At))
				l.Color = paperOf().text3
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
		)
	})
}

// searchStatus 列表底部一行状态：扫描中 / 读盘失败 / 命中截断（「没有匹配」不在这里，
// 它是结果区中央那句空态——两处都写就成了同一条消息的两个位置）。
func (st *historyState) searchStatus(gtx layout.Context, th *material.Theme) layout.Dimensions {
	s := &st.search
	var parts []string
	if s.running {
		parts = append(parts, i18n.T("ui.history.search_scanning"))
	}
	if s.failed > 0 {
		parts = append(parts, i18n.Tf("ui.history.search_failed", "n", s.failed))
	}
	if s.more > 0 {
		parts = append(parts, i18n.Tf("ui.history.search_more", "n", histSearchHitCap))
	}
	if len(parts) == 0 {
		return layout.Dimensions{}
	}
	text := parts[0]
	for _, p := range parts[1:] {
		text += " · " + p
	}
	return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, paperMicroSp(th), text)
		l.Color = paperOf().text3
		l.MaxLines = 2
		return l.Layout(gtx)
	})
}

// histRelTime 相对时间（结果行用）：刚刚 / n 分钟前 / n 小时前 / n 天前，超过一周给日期。
// 不再细分「昨天」——一屏结果里「n 天前」与「昨天」读起来是一回事，少一套词。
func histRelTime(now, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return i18n.T("ui.history.time_now")
	case d < time.Hour:
		return i18n.Tf("ui.history.time_minutes", "n", int(d/time.Minute))
	case d < 24*time.Hour:
		return i18n.Tf("ui.history.time_hours", "n", int(d/time.Hour))
	case d < 7*24*time.Hour:
		return i18n.Tf("ui.history.time_days", "n", int(d/(24*time.Hour)))
	case at.Year() == now.Year():
		return at.Format("01-02")
	default:
		return at.Format("2006-01-02")
	}
}
