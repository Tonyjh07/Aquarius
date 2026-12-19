package uigui

// history.go 会话历史次窗（D112，§15.7）：左栏会话选择 + 右栏关系图 + 底部状态栏。
//
// 数据面（D120§6.1）：左栏 = port.SessionLister（app 原子发布快照），右图 = port.TreeView
// .Graph()——均为不可变只读快照，历史窗 goroutine 无锁读（§15.5），**不做任何 store I/O**。
//
// 行为（D120§5.2）：点会话行 = 投 `/switch <id>`（经 u.inCh，与键入同路径串行执行）；
// 切会话后 app 在同款发布点重建快照 → 本窗按**签名**识别变更、重排并重锚（R3：
// 平移/缩放/悬停不重排，只有数据变更 / rebudget 才重排——数据变更 = 快照签名变化）。
//
// 实现顺序（archive/relation-map-d127-record.md）：第 6 步 = 左栏 + 状态栏 + 窗壳（右图占位）；第 7 步 = 右图自绘、
// 手势与右键菜单（relmap_frame.go，接入 st.graph）。

// 本文件只留窗的状态与行为（快照同步、行点击投递、键与指针分派）；
// 左栏见 history_left.go，帧骨架与右栏见 history_view.go，关系图本体见 relmap_*.go。

import (
	"io"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// historyState winHistory 次窗自持帧状态（runSecondary 创建、仅该窗 goroutine 读写）。
type historyState struct {
	// list/rows 左栏滚动与点击件（行数变化时 get-or-create，按序缓存）。
	list     widget.List
	rows     []*widget.Clickable
	dels     []*widget.Clickable   // 行尾「✕」删除钮（D157；同上按行序缓存）
	delShown []bool                // 上帧「✕」显隐（悬浮态翻转时补一帧，见 rowDelSlot）
	sessions []port.SessionSummary // 上帧读到的左栏快照（行数对齐）
	// status 上帧读到的三态快照（主窗原子发布的不可变投影）：左栏行状态点、待确认
	// 计数与待确认置顶都从这里读，本窗不另存状态机。
	status *statusSnapshot
	// filt/view 左栏过滤框（D322）：对已发布的快照做客户端过滤（标题或 ID 命中，不分大小写），
	// view = 本帧显示的行——左栏是「在手头这列里挑」，不走内核（D322 呈现决策）。
	filt widget.Editor
	view []port.SessionSummary
	// rev/model/vis 右图数据面：rev = 快照的内容发布号（换了才重建模型与预算，R3 懒重排）；
	// have = 已读过至少一份快照（发布号从零起，不能拿零值当「还没读过」）；
	// model = 派生模型（§6.2），vis = 当前预算切片（A7 的「呈现 M」）。
	rev    uint64
	have   bool
	model  *relModel
	vis    relVisible
	budget int // 预算（rebudget：−/＋，A5/A7）
	// injectOpen 已展开的注入组（按链首消息 ID 记，帧态不落盘）：默认折叠长注入链。
	injectOpen map[conversation.MessageID]bool
	// graph 右图帧态（第 7 步：重排/手势/绘制）。
	graph *relGraph
	// ov 消息查看/编辑遮罩（D139，nil = 未开启；开启期间背景照常渲染但不消费事件）。
	ov *overlayState
	// partFolds 分片页签的逐片开合状态，按节点缓存（D378）：关掉遮罩再开同一节点仍
	// 保持上次展开的那几片——思考与工具详情默认收起，展开是用户的视图选择。
	partFolds map[conversation.MessageID]map[int]bool
	// thumbs 分片页的缩略图缓存（D379）：状态本窗独占、解码在后台，结果经互斥槽回投。
	// 不能借主窗那份缓存——那是主窗事件循环独占的 map。
	thumbs *ovThumbs
	// inval 请本窗重绘（缩略图后台解码完成后调用；winmgr 注入，测试与无窗路径 nil）。
	inval func()
	// 状态栏控件（− / ＋ / 装下整树 / 回到初始态 / 三个聚焦域：D128、D140）。
	btnMinus, btnPlus, btnHome widget.Clickable
	btnSeed, btnLine, btnNode  widget.Clickable
	// btnLeft 左栏收起/展开（D159）：展开时画在左栏标题行右端、收起时画在窄条顶部；
	// leftCollapsed 是该钮的帧态（本窗自持，不写入磁盘——收起是临时视图选择，不是配置）。
	btnLeft       widget.Clickable
	leftCollapsed bool
	// teOn/teEdits 树编辑模式的**只读**状态（D258，每帧从端口取，见 syncTreeEdit）：
	// teOn = 状态栏开关是否打开、teEdits = 未保存的改挂处数（0 = 不脏）。
	// btnTree = 开关本体，btnTreeDiscard = 脏时那枚「放弃」；teKnob = 开关钮的位移补间。
	teOn           bool
	teEdits        int
	btnTree        widget.Clickable
	btnTreeDiscard widget.Clickable
	teKnob         relTween
	// btnNew 左栏标题行的「＋」新建对话（D160）：与键入 /new 同路径投命令，壳内不做任何
	// 建会话逻辑（铁律 5）——内核对完自会发布新快照，左栏与右图随签名单帧刷新。
	btnNew widget.Clickable
	// btnImport / btnExport 会话进出的两个入口：导入走单选文件框、导出走保存框，选完都
	// 只投一条内核命令（`/import <路径>`、`/export --path <路径>`），壳内不做搬运。
	// 导出作用对象是**当前会话**——历史窗左栏能点开别的会话来导出这件事内核不支持，
	// 摆一个会「先切会话再导出」的按钮等于替用户做主。
	btnImport widget.Clickable
	btnExport widget.Clickable
	// cfm 跨窗同步的二次确认弹窗（D157）：帧态无常驻开关——弹窗在屏与否由主窗发布的
	// 确认投影（u.confirmShare）决定，这里只存控件与滚动位。
	cfm confirmDialog
	// sum 「插入摘要」小卡（D152，nil = 未开启）：图侧菜单动作开卡，卡内两钮各投一条
	// /summary；同样在屏期间按 modalActive 遮住背景。
	sum *summaryDialog
	// pick 导入勾选面板（D249，nil = 未开启）：选完一个多会话归档后弹，勾哪几个导哪几个。
	// 在屏期间同样按 modalActive 遮住背景。
	pick *importPickDialog
	// selMode/sel 左栏批量选择态（D249）：selMode = 每行出复选框、底部换动作条；
	// sel 按**会话 ID**记勾选（不按行序——列表随内核快照重排后勾选不会错位）。
	selMode bool
	sel     map[conversation.ID]bool
	// selPending 批量导出按下「导出」时勾中的 ID（**按左栏顺序**的字符串）：保存框是异步的，
	// 落点回来时用户可能已经退出选择态（sel 已清空），不能那时再去读 sel。
	selPending []string
	// btnSel* 选择态的动作条控件（进入 / 全选 / 取消 / 导出 / 删除）。
	btnSelect, btnSelAll, btnSelCancel widget.Clickable
	btnSelExport, btnSelDel            widget.Clickable
	// toast 窗内轻提示（复制 ID / 复制会话 ID 等的即时反馈）：帧尾渲染，约 2 秒后自动消失。
	toast toastState
	// search 左栏会话搜索（P4-4，history_search.go）：查询非空时结果列表替掉会话列表；
	// 扫描在后台跑，结果按序号认领。
	search histSearchState
	// trash 回收站视图（TRASHUI，history_trash.go）：trashOn = 左栏此刻显示回收站而不是
	// 会话列表；trashRows = 上帧读到的回收站快照；trashList 是它自己的滚动位（两态各自的
	// 滚动位置不互相污染）。帧态、不落盘——回收站是一次查看，不是配置。
	trashOn   bool
	trashRows []port.TrashEntry
	trashList widget.List
	trashActs []trashRowBtns
	// btnTrash 左栏底部「回收站」入口；btnTrashBack / btnTrashEmpty 是视图内的「返回」与
	// 「清空」（清空只投命令，确认在内核）。
	btnTrash, btnTrashBack, btnTrashEmpty widget.Clickable
	// usage 用量视图（USAGEUI，history_usage.go）：右栏换成账目的那一态。
	// 与回收站不同，它不动左栏——左栏仍是会话列表，点另一条会话账目就跟着换。
	usage histUsageState
	// btnUsage 左栏底部「用量」入口；btnUsageReload 是视图标题行的「刷新」。
	btnUsage, btnUsageReload widget.Clickable
}

// newHistoryState 构造 winHistory 帧状态并做首帧数据同步。
func newHistoryState(u *UI) *historyState {
	st := &historyState{
		list:       widget.List{List: layout.List{Axis: layout.Vertical}},
		budget:     relDefaultBudget,
		graph:      newRelGraph(),
		injectOpen: map[conversation.MessageID]bool{},
		partFolds:  map[conversation.MessageID]map[int]bool{},
		thumbs:     newOvThumbs(),
	}
	// 问句区竖向可滚（layout.List 的零值轴是**横向**，不显式设会变成横滚 + 横向滚动条）。
	st.cfm.promptList.List.Axis = layout.Vertical
	st.search.list.List.Axis = layout.Vertical
	st.trashList.List.Axis = layout.Vertical
	st.usage.list.List.Axis = layout.Vertical
	st.sync(u)
	return st
}

// currentTitle 当前会话的标题（空串 = 没有当前会话行，或标题为空）：拿去派生文件名。
// 不加任何给人看的兜底——文件名要的是真标题，不是「新会话」。
func (st *historyState) currentTitle() string {
	for _, s := range st.sessions {
		if s.Current {
			return s.Title
		}
	}
	return ""
}

// applyBudget rebudget：调整预算并重排（R3：数据/预算变更才重排；重排后仍收敛静止）。
func (st *historyState) applyBudget(delta int) {
	if st.model == nil {
		return
	}
	max := st.model.total
	if max > relHardCap {
		max = relHardCap
	}
	st.budget += delta
	if st.budget < 1 {
		st.budget = 1
	}
	if st.budget > max {
		st.budget = max
	}
	st.vis = relBudgetExpanded(st.model, st.budget, st.injectOpen)
	if st.graph != nil {
		st.graph.rebuild(st.model, st.vis)
	}
}

// expandInjectGroup 展开一个折叠的注入组（点击组节点触发）；重建可见切片并让物理重排。
func (st *historyState) expandInjectGroup(id conversation.MessageID) {
	if st.model == nil || id == "" {
		return
	}
	if st.injectOpen == nil {
		st.injectOpen = map[conversation.MessageID]bool{}
	}
	st.injectOpen[id] = true
	st.vis = relBudgetExpanded(st.model, st.budget, st.injectOpen)
	if st.graph != nil {
		st.graph.rebuild(st.model, st.vis)
	}
}

// collapseInjectGroups 收起全部已展开的注入组。
func (st *historyState) collapseInjectGroups() {
	if st.model == nil || len(st.injectOpen) == 0 {
		return
	}
	st.injectOpen = map[conversation.MessageID]bool{}
	st.vis = relBudgetExpanded(st.model, st.budget, st.injectOpen)
	if st.graph != nil {
		st.graph.rebuild(st.model, st.vis)
	}
}

// sync 帧首同步数据面：左栏快照直接取（行数对齐）；右图按**内容发布号**判定要不要重建
// 模型与预算（`TreeGraph.Revision`，同号 = 同一份内容）；树编辑状态每帧取（该状态是模式开关，
// 没有发布号可用——一帧的延迟就会让开关与内核不一致）。
func (st *historyState) sync(u *UI) {
	st.syncTreeEdit(u)
	st.status = u.sessionActivity()
	if u.opts.Tree != nil {
		if g, ok := u.opts.Tree.Graph(); ok {
			if !st.have || g.Revision != st.rev {
				st.have, st.rev = true, g.Revision
				if m, ok := relNewModel(g); ok {
					st.model = m
					st.injectOpen = map[conversation.MessageID]bool{}
					st.vis = relBudgetExpanded(m, st.budget, st.injectOpen)
					if st.graph != nil {
						st.graph.rebuild(m, st.vis)
					}
				}
			}
		}
	}
	if u.opts.Lister != nil {
		st.sessions = u.opts.Lister.List()
	}
	// 回收站快照每帧取（与会话列表同款：快照读、无锁）。恢复 / 彻底删除 / 清空都由内核
	// 在 Handle 末尾重发快照，本窗下一帧自然看到新条目——界面不自己维护这一列。
	if u.opts.Trash != nil {
		st.trashRows = u.opts.Trash.Trash()
	}
	st.applyFilter()
}

// applyFilter 左栏过滤（D322）：过滤框内容对快照做客户端过滤——标题或 ID 含查询子串
// （不分大小写）的行留下。空查询 = 全量。每帧调用（sync 帧首），编辑器内容变化不过内核，
// 下一帧直接生效。
func (st *historyState) applyFilter() {
	q := strings.ToLower(strings.TrimSpace(st.filt.Text()))
	if q == "" {
		st.view = st.orderPending(st.sessions)
		return
	}
	view := make([]port.SessionSummary, 0, len(st.sessions))
	for _, s := range st.sessions {
		if strings.Contains(strings.ToLower(s.Title), q) ||
			strings.Contains(strings.ToLower(string(s.ID)), q) {
			view = append(view, s)
		}
	}
	st.view = st.orderPending(view)
}

// activityState 某会话当前三态（无投影时按空闲）。
func (st *historyState) activityState(id conversation.ID) activityState {
	return st.status.stateOf(id)
}

// pendingCount 待确认会话数（标题行计数标签用）。
func (st *historyState) pendingCount() int {
	if st.status == nil {
		return 0
	}
	return st.status.pending
}

// orderPending 待确认会话稳定置顶，其余保持原顺序（筛选后的相对顺序不变）。
// 只重排返回的新切片，不改写 st.sessions 快照本身。
func (st *historyState) orderPending(view []port.SessionSummary) []port.SessionSummary {
	if st.status == nil || st.status.pending == 0 || len(view) < 2 {
		return view
	}
	pending := make([]port.SessionSummary, 0, len(view))
	rest := make([]port.SessionSummary, 0, len(view))
	for _, s := range view {
		if st.status.stateOf(s.ID) == activityPending {
			pending = append(pending, s)
		} else {
			rest = append(rest, s)
		}
	}
	if len(pending) == 0 {
		return view
	}
	return append(pending, rest...)
}

// rowClick 左栏会话行点击件 get-or-create（按行序缓存，同 branchClick 规则）。
func (st *historyState) rowClick(i int) *widget.Clickable {
	for len(st.rows) <= i {
		st.rows = append(st.rows, new(widget.Clickable))
	}
	return st.rows[i]
}

// rowDelClick 行尾「✕」点击件 get-or-create（同上按行序缓存）。
func (st *historyState) rowDelClick(i int) *widget.Clickable {
	for len(st.dels) <= i {
		st.dels = append(st.dels, new(widget.Clickable))
	}
	return st.dels[i]
}

// dispatch 帧内点击消费：会话行切换 + 行尾「✕」删除 + 左栏收起 + 状态栏控件（预算 −/＋/
// 装下整树/回到初始态/两个聚焦域）。
//
// **遮罩或确认弹窗开启期一律不取事件**（D139/D157）：纵深防御——两者的整窗输入区已按
// Gio 命中链把背景指针事件一并遮蔽（overlay.go 头注），此处再显式关一道：将来若输入区不是
// 整窗、或背景控件被排到弹窗之上，模态语义仍在。左栏行与状态栏钮因此在模态期间完全失灵。
func (st *historyState) dispatch(u *UI, gtx layout.Context) {
	if st.modalActive(u) {
		return
	}
	// 左栏收起/展开（D159）：收起态只剩窄条，那颗钮仍要能点开（该钮是收起态唯一的交互件）。
	if st.btnLeft.Clicked(gtx) {
		st.leftCollapsed = !st.leftCollapsed
		return
	}
	// 左栏标题行「＋」新建对话（D160）：投 /new，与键入同路径。
	if st.btnNew.Clicked(gtx) {
		postCommand(u, uiCmdNew)
		return
	}
	// 会话进出（§5.16）：先要路径，结果回来后才投命令（那是下一帧的事）。
	if st.btnImport.Clicked(gtx) {
		st.requestImport(u)
		return
	}
	if st.btnExport.Clicked(gtx) {
		st.requestExport(u)
		return
	}
	// 搜索态（P4-4）：左栏已经换成结果列表，会话行与「选择」都不在屏上——只接搜索自己的
	// 点击与范围切换，状态栏取景钮照常（画在屏上的钮没有理由失效）。
	if st.searchOn(u) {
		st.dispatchSearch(u, gtx)
		st.dispatchView(u, gtx)
		return
	}
	// 回收站视图（TRASHUI）：左栏换成一列可恢复的会话，只接它自己的三处动作与取景钮。
	if st.trashOn {
		st.dispatchTrash(u, gtx)
		st.dispatchView(u, gtx)
		return
	}
	// 左栏底部「回收站」入口（TRASHUI）：没有回收站端口时这颗钮不画（见 histLeftColumn）。
	if st.btnTrash.Clicked(gtx) {
		st.enterTrash()
		return
	}
	// 左栏底部「用量」入口（USAGEUI）：换的是右栏，左栏仍是会话列表——点另一条会话账目
	// 就跟着换，所以这里不必退搜索态（搜索结果行本身就是切会话的入口）。
	if st.btnUsage.Clicked(gtx) {
		st.usage.on = !st.usage.on
		if st.usage.on {
			st.reloadUsage() // 每次打开都取一次：上次数可能已是好久以前
		}
		return
	}
	// 用量视图标题行的「刷新」：清掉发起键，下一帧重取（多开窗口改了别的会话时用）。
	if st.usage.on && st.btnUsageReload.Clicked(gtx) {
		st.reloadUsage()
		return
	}
	// 左栏底部「选择」钮：进批量选择态（D249）。
	if st.btnSelect.Clicked(gtx) {
		st.enterSelMode()
		return
	}
	// 批量选择态（D249）：行点击在这里表达「挑这一行」，**不**是切会话——继续往下走会
	// 顺带把当前会话切走，用户以为只是选了一个备份对象。标题行四颗钮仍然照常工作
	// （新建 / 导入 / 导出当前会话 / 收起都与「选了哪几个」无关，且这四颗钮都画在屏上，
	// 画出来却点不动比多一次确认更糟）。
	if st.selMode {
		st.dispatchSel(u, gtx)
		st.dispatchView(u, gtx)
		return
	}
	// D157：行尾「✕」**先收**。实测点 ✕ 时只投 /rmconv（✕ 的命中区把同位置的行遮掉），
	// 但顺序照旧钉死在前：不依赖「谁遮了谁」这种命中链细节——将来排版挪动、或 Gio 的
	// 遮挡规则变化，也不会一次点击既删会话又切会话。
	//
	// 两个循环都只走**当前快照的行数**：点击件是按行序缓存的，会话删过之后尾部的旧件
	// 已经不在屏上（收不到事件），不该再有机会参与判读。
	for i := 0; i < len(st.view) && i < len(st.dels); i++ {
		if st.dels[i].Clicked(gtx) {
			if id := st.view[i].ID; id != "" {
				postCommand(u, uiCmdRmconv, string(id))
			}
			return
		}
	}
	for i := 0; i < len(st.view) && i < len(st.rows); i++ {
		if st.rows[i].Clicked(gtx) {
			id := st.view[i].ID
			if st.activityState(id) == activityUnread {
				u.markViewed(id) // 点中待查看会话：立即清本地待查看标记
			}
			postCommand(u, uiCmdSwitch, string(id))
			return
		}
	}
	st.dispatchView(u, gtx)
}

// dispatchView 状态栏取景控件（预算 −/＋、装下整树、回到初始态、两个聚焦域）与树编辑
// 开关（D258）。
//
// 与列表动作分开：选择态只改列表的语义，取景控件照常可用（画在屏上的钮没有理由失效）。
func (st *historyState) dispatchView(u *UI, gtx layout.Context) {
	switch {
	case st.btnMinus.Clicked(gtx):
		st.applyBudget(-10)
		return
	case st.btnPlus.Clicked(gtx):
		st.applyBudget(+10)
		return
	case st.btnHome.Clicked(gtx): // 装下整树（D140：原「回到当前」——只对右基准位，树装不下时什么都改不了）
		if st.graph != nil {
			st.graph.viewPending = vaFitAll
		}
		return
	case st.btnSeed.Clicked(gtx): // 回到初始态：重排 + 视口容纳整树
		if st.graph != nil {
			st.graph.relayoutFromSeed()
		}
		return
	case st.btnLine.Clicked(gtx): // 聚焦当前历史：视口容纳 root → Head 的历史线
		if st.graph != nil {
			st.graph.viewPending = vaFocusLine
		}
		return
	case st.btnNode.Clicked(gtx): // 聚焦当前节点：视口容纳 Head 及其父子一跳
		if st.graph != nil {
			st.graph.viewPending = vaFocusNode
		}
		return
	}
	st.dispatchTreeEdit(u, gtx)
}

// dispatchTreeEdit 树编辑开关与「放弃」（D258）。
//
// 两者都只投命令：开关打开 = `/tree-edit`，关掉 = `--exit`（有未保存改动时内核按 §5.6.4
// 问「保存 / 放弃 / 取消」，答完才真的退出——拒绝取消时开关下一帧仍是开的，因为该开关读的
// 是内核状态）；「放弃」= `--cancel`（放弃全部改动并退出，按钮本身就是那次确认）。
func (st *historyState) dispatchTreeEdit(u *UI, gtx layout.Context) {
	if st.btnTree.Clicked(gtx) {
		if st.teOn {
			postCommand(u, uiCmdTreeEdit, "--exit")
		} else {
			postCommand(u, uiCmdTreeEdit)
		}
		return
	}
	if st.teOn && st.teEdits > 0 && st.btnTreeDiscard.Clicked(gtx) {
		postCommand(u, uiCmdTreeEdit, "--cancel")
	}
}

// drainNodeAction 排空图侧菜单动作槽（D132）：菜单分发在 shell 线程，而**剪贴板写入必须
// 在 Gio 帧内**、聚焦待办属图状态——故两者都经 u.nodeAction 原子槽投到本窗帧首执行。
// D139 再加两项：开遮罩（编辑三项/查看原文改道）与「转到」（/goto + 唤出主窗）。
func (st *historyState) drainNodeAction(u *UI, gtx layout.Context) {
	act := u.nodeAction.Swap(nil)
	if act == nil || st.graph == nil {
		return
	}
	switch act.kind {
	case nodeActCopyID:
		if id := string(act.id); id != "" {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text",
				Data: io.NopCloser(strings.NewReader(id))})
			st.toast.show(i18n.T("ui.history.toast_copied_id"), gtx.Now)
		}
	case nodeActGoto:
		if id := act.id; id != "" {
			postCommand(u, uiCmdGoto, string(id))
		}
		_ = u.post(showExpandMsg{}) // /goto 只改主窗转写区：主窗收在球里则等于没反应
	case nodeActOpenOverlay:
		st.openOverlay(u, act.id, act.mode, act.page)
	case nodeActSummary:
		st.openSummary(u, act.id)
	}
}
