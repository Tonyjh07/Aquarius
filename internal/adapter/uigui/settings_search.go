package uigui

// settings_search.go 设置窗的「搜设置项」（D384）：左栏顶部一个过滤框，输入即搜；结果
// 按「页 · 设置项」列出，点击切页、展开折叠容器、把该行滚进视口并短暂高亮。
//
// 为什么值得做：十七页设置项只能靠左栏逐页翻。用户记得「压缩阈值」这个名字，却不知道
// 它在「对话」页的上下文管理区——名字记得住、位置记不住，翻页就没有终点。
//
// **索引从哪里来**：一行的名字只存在于各页 Body 的渲染代码里（`fieldRow(th, i18n.T(…), …)`）。
// 在 Rows 里再抄一份键名就是两个真源：改了一处，另一处悄悄过期，搜出来的名字与屏幕上的
// 对不上。这里的办法是**离屏跑一遍 Body**——丢开绘制指令，只接住 fieldRow 的标签参数
// （rowLabelSink）——于是索引与用户看到的那一行天然同源。代价是一趟索引要把全部页的行
// 各排一次（几百行），只在查询从空变为非空时做一次；同一串查询继续打字只做过滤。
//
// **折叠容器**：卡片收起时其字段行根本不在行表里（provider 卡片 / MCP 展开区 / 内置工具
// 分组 / 外部代理）。索引趟用 searchAll 让各页按「全展开」出行，否则「接口地址」这种
// 一搜就中的名字在收起态下一条也搜不到。点击命中时再按行描述把那个容器真正展开、并在
// 新的行表里重新定位——展开态下的行下标与索引趟不是同一套。

import (
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// searchHighlightFor 命中行的高亮停留时长。到期由定时唤帧擦除（与 toast 同一套），不再
// 依赖下一次输入。
const searchHighlightFor = 1600 * time.Millisecond

// searchResultMax 结果条数上限：常见字（「模型」「密钥」）能命中几十上百行，全列出来既
// 滚不动也没意义。截断后提示「还有 n 条，继续输入以收窄」。
const searchResultMax = 40

// navSearchDp 搜索态的左栏宽度（dp）：结果一行要放下「页名 + 设置项」，140dp 的中文页名
// 加标签必然折成三行。只在这一态放宽，收起查询即回原宽。
const navSearchDp unit.Dp = 210

// searchHit 一条命中。
type searchHit struct {
	page  int
	row   int     // 行下标（索引趟那一刻的行表；跳转时会按 desc 重新定位）
	desc  rowDesc // 命中行的描述：展开折叠容器后靠它在新行表里找回这一行
	label string  // 展示名（屏幕上那一行叫什么）
	scope string  // 所属实体名（provider / 工具 / 密钥…）：显示在页名那一行，不并进 label
	text  string  // 小写归一的检索串（页名 + 分区名 + label + scope）
}

// searchState 搜索框与索引（设置窗独占）。
type searchState struct {
	ed   widget.Editor       // 过滤框（单行；回车跳首个结果、Esc 清空）
	list widget.List         // 结果滚动（轴向在构造处定）
	btns []*widget.Clickable // 结果行点击件（按结果序 get-or-create）

	q    string      // 上一次建索引时的查询串（空 = 没有索引）
	all  []searchHit // 全量索引（按页序、行序）
	hits []searchHit // 当前查询的命中（已截断到 searchResultMax）

	// 高亮：跳过去之后「就是这一行」的短暂标识（页变了自然失效）。
	hlPage  int
	hlRow   int
	hlUntil time.Time
}

// query 当前查询（小写归一后）：空白 = 没有查询。
func (st *searchState) query() string {
	return normSearch(st.ed.Text())
}

// normSearch 检索归一：去首尾空白 + 小写（en 下大小写不该影响命中；中文不受影响）。
func normSearch(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// clear 清空查询并丢开索引（下一次输入重新建）。
func (st *searchState) clear() {
	st.ed.SetText("")
	st.q = ""
	st.all = st.all[:0]
	st.hits = st.hits[:0]
}

// hitBtn 第 i 条结果的点击件。
func (st *searchState) hitBtn(i int) *widget.Clickable {
	for len(st.btns) <= i {
		st.btns = append(st.btns, new(widget.Clickable))
	}
	return st.btns[i]
}

// searchFrame 帧首的搜索事务：键盘（回车 / Esc）、索引重建、结果点击、高亮到期。
//
// 放在帧首而不是渲染里，与导航项点击同一层：跳转会改当前页，本帧内容区就该按新页画。
func (f *settingsForm) searchFrame(gtx layout.Context, th *material.Theme) {
	st := &f.search
	st.ed.SingleLine = true
	// Enter → SubmitEvent（编辑器自带语义）：必须自己取尽，material.Editor.Layout 内部
	// 也会 Update 但丢弃返回的提交事件。
	st.ed.Submit = true
	for {
		evt, ok := st.ed.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := evt.(widget.SubmitEvent); isSubmit {
			f.searchJump(0)
		}
	}
	// Esc 清空：编辑器没有 Esc 语义，这条过滤只挂本框（焦点在这里才收得到）。
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &st.ed, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
			st.clear()
		}
	}
	f.syncSearch(gtx, th)
	for i := range st.hits {
		for st.hitBtn(i).Clicked(gtx) {
			f.searchJump(i)
		}
	}
	// 高亮到期补一帧：不做逐帧轮询，也不等下一次输入。
	if st.hlRow >= 0 {
		if !gtx.Now.Before(st.hlUntil) {
			st.hlRow = -1
		} else {
			gtx.Execute(op.InvalidateCmd{At: st.hlUntil})
		}
	}
}

// syncSearch 查询变了才动索引：空 → 非空建一趟，之后同一串查询只做过滤。
//
// 键落键时重建代价太大（几百行的离屏排版），而不重建的那点代价是「打字期间新出现的行
// 要等下次清空重搜」——那些行（新 provider / 新密钥）本来就要求先离开搜索态才能加进去。
func (f *settingsForm) syncSearch(gtx layout.Context, th *material.Theme) {
	st := &f.search
	q := st.query()
	if q == "" {
		st.q = ""
		st.all = st.all[:0]
		st.hits = st.hits[:0]
		return
	}
	if st.q == "" {
		st.buildIndex(gtx, th, f)
		st.list.ScrollTo(0) // 换了一串查询：结果列表回到顶部（沿用上一串的滚动位置会停在半空）
	}
	st.q = q
	st.hits = st.hits[:0]
	for _, h := range st.all {
		if !strings.Contains(h.text, q) {
			continue
		}
		if len(st.hits) >= searchResultMax {
			break
		}
		st.hits = append(st.hits, h)
	}
}

// buildIndex 全量索引：逐页逐行取「屏幕上那个名字」。
func (st *searchState) buildIndex(gtx layout.Context, th *material.Theme, f *settingsForm) {
	st.all = st.all[:0]
	// 折叠容器在索引趟里一律按展开出行（见文件头）。置位只跨本函数，成对恢复。
	f.searchAll = true
	defer func() { f.searchAll = false }()
	cg := gtx
	cg.Ops = new(op.Ops) // 离屏：绘制指令直接丢掉，只要 fieldRow 的标签参数
	if cg.Constraints.Max.X <= 0 {
		cg.Constraints.Max.X = 800
	}
	for p := 0; p < settingsPageCount; p++ {
		rows := f.pageRows(p)
		page := pageName(p)
		for i := range rows {
			r := rows[i]
			if r.kind == rowTitle || r.kind == rowSection {
				continue // 标题不是设置项（分区名已经并进各行的检索串）
			}
			// 名字的三级来源：行体交给 fieldRow 的标签 → 行自带文案（说明 / 空态）→
			// 所属实体名（provider / 工具 / 密钥…，条目行才有）。
			scope := f.rowScope(r)
			label := f.rowLabel(cg, th, p, rows, i)
			if label == "" {
				label = r.text
			}
			if label == "" {
				label = scope
			}
			if label == "" {
				continue
			}
			// 实体名放进检索串，但**不并进展示名**：并进去之后「接口地址 · openai-compatible」
			// 在 210dp 里要折成两行，结果列表高一行矮一行，扫起来反而更慢。
			text := normSearch(page + " " + sectionBefore(rows, i) + " " + label + " " + scope)
			st.all = append(st.all, searchHit{
				page: p, row: i, desc: r, label: label, scope: scope, text: text,
			})
		}
	}
}

// rowLabel 离屏跑一行 Body，接住它交给 fieldRow 的标签。
//
// 行体不认识的行型（没走到 fieldRow）返回空串，由调用方退回 r.text / 实体名。
func (f *settingsForm) rowLabel(gtx layout.Context, th *material.Theme, p int, rows []rowDesc, i int) string {
	var out string
	prev := f.capLabel
	f.capLabel = &out
	settingsPages[p].Body(gtx, th, f, rows, i)
	f.capLabel = prev
	return out
}

// rowScope 这一行所属实体的名字（provider / 工具 / 服务器 / 密钥 / 技能 / 角色卡…）。
//
// 同名行在设置窗里成组出现（五家 provider 各有一行「接口地址」），不带上所属实体，五条
// 结果一模一样、点了才知道是哪家；带上之后「deepseek 的接口地址」这一条才唯一。
func (f *settingsForm) rowScope(r rowDesc) string {
	switch {
	case provCardRow(r.kind):
		if r.prov >= 0 && r.prov < len(f.provs) {
			return strings.TrimSpace(f.provs[r.prov].name.Text())
		}
	case r.kind == rowBuiltin || r.kind == rowToolsConfirm || r.kind == rowBuiltinGroup:
		if r.field >= 0 && r.field < len(f.toolsSnap.Builtins) {
			return f.toolsSnap.Builtins[r.field].Name
		}
	case r.kind == rowPlugin || r.kind == rowMCPTools:
		if r.field >= 0 && r.field < len(f.toolsSnap.Plugins) {
			return f.toolsSnap.Plugins[r.field].Name
		}
	case r.kind >= rowMCPConfirm && r.kind <= rowMCPSave:
		return r.name
	case r.kind >= rowDlgItem && r.kind <= rowDlgProbe:
		if r.field >= 0 && r.field < len(f.delegateSnap.Agents) {
			return f.delegateSnap.Agents[r.field].Name
		}
	case r.kind == rowSecretEntry:
		return r.name
	case r.kind == rowSkillItem:
		if r.field >= 0 && r.field < len(f.skillsSnap.Skills) {
			return f.skillsSnap.Skills[r.field].Name
		}
	case r.kind == rowCharItem:
		if r.field >= 0 && r.field < len(f.charactersSnap.Items) {
			if d := f.charactersSnap.Items[r.field].Display; d != "" {
				return d
			}
			return f.charactersSnap.Items[r.field].Slug
		}
	case r.kind == rowChainItem:
		if r.field >= 0 && r.field < len(f.chain) {
			return strings.TrimSpace(f.chain[r.field].chainProvider() + " " + f.chain[r.field].model.Text())
		}
	case r.kind == rowWebSearchItem:
		if r.field >= 0 && r.field < len(f.webSearch) {
			return f.webSearch[r.field].kind.value()
		}
	case r.kind == rowWebFetchItem:
		if r.field >= 0 && r.field < len(f.webFetch) {
			return f.webFetch[r.field].kind.value()
		}
	case r.kind == rowLogFile:
		if r.field >= 0 && r.field < len(f.logsFiles) {
			return f.logsFiles[r.field].Name
		}
	}
	return ""
}

// sectionBefore 第 i 行所属的分区名（结果里不显示，只并进检索串：「密钥池」这类分区名
// 也能把那一组行搜出来）。
func sectionBefore(rows []rowDesc, i int) string {
	for j := i - 1; j >= 0; j-- {
		if rows[j].kind == rowSection {
			return rows[j].text
		}
	}
	return ""
}

// searchJump 跳到第 i 条命中：切页 → 展开折叠容器 → 在新行表里重新定位 → 滚过去 + 高亮。
func (f *settingsForm) searchJump(i int) {
	st := &f.search
	if i < 0 || i >= len(st.hits) {
		return
	}
	h := st.hits[i]
	if f.page != h.page {
		f.closePicker() // 弹层属于某一页的控件：换页即收起（同导航项点击）
		f.closeModelPick()
		f.page = h.page
	}
	f.expandFor(h.desc)
	row := h.row
	rows := f.pageRows(h.page)
	found := false
	for j := range rows {
		if sameRow(rows[j], h.desc) {
			row, found = j, true
			break
		}
	}
	if !found && row >= len(rows) {
		row = len(rows) - 1
	}
	f.pages[h.page].ScrollTo(row)
	st.hlPage, st.hlRow, st.hlUntil = h.page, row, time.Now().Add(searchHighlightFor)
	st.clear() // 跳完回到导航：结果列表留着只会挡住「我在哪一页」
}

// sameRow 两条行描述是不是同一行（kind + 定位字段）。展开态不同时行下标会错位，只能按
// 描述本身找回目标行。
func sameRow(a, b rowDesc) bool {
	return a.kind == b.kind && a.prov == b.prov && a.field == b.field && a.name == b.name
}

// expandFor 把命中行所在的折叠容器展开（收起态下行表里没有它，跳过去也看不到）。
func (f *settingsForm) expandFor(r rowDesc) {
	switch {
	case provCardRow(r.kind) && r.prov >= 0 && r.prov < len(f.provs):
		f.provOpen = r.prov
	case r.kind >= rowMCPConfirm && r.kind <= rowMCPSave:
		f.mcpOpen = r.name
	case r.kind == rowBuiltin || r.kind == rowToolsConfirm:
		if f.toolsFold == nil {
			f.toolsFold = map[string]bool{}
		}
		for _, g := range builtinGroups(f.toolsSnap.Builtins) {
			for _, idx := range g.idxs {
				if idx == r.field {
					f.toolsFold[g.key] = true
				}
			}
		}
	case r.kind >= rowDlgCmd && r.kind <= rowDlgProbe:
		if r.field >= 0 && r.field < len(f.delegateSnap.Agents) {
			f.delegateOpen = f.delegateSnap.Agents[r.field].Name
		}
	}
}

// highlightBg 第 i 行此刻是否要画高亮底衬：只有「刚跳过来的那一行」在有效期内是。
func (f *settingsForm) highlightBg(gtx layout.Context, i int) bool {
	st := &f.search
	if st.hlRow < 0 || st.hlPage != f.page || st.hlRow != i {
		return false
	}
	return gtx.Now.Before(st.hlUntil)
}

// searchResults 左栏结果列表（查询非空时代替导航项）。
func (f *settingsForm) searchResults(gtx layout.Context, th *material.Theme) layout.Dimensions {
	st := &f.search
	if len(st.hits) == 0 {
		return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Label(th, paperNoteSp(th), i18n.T("ui.settings.search.empty"))
			l.Color = paperOf().text3
			return l.Layout(gtx)
		})
	}
	return material.List(th, &st.list).Layout(gtx, len(st.hits), func(gtx layout.Context, i int) layout.Dimensions {
		return f.searchHitItem(gtx, th, i)
	})
}

// searchHitItem 一条结果：上行页名（微标），下行设置项名。点整行即跳过去。
func (f *settingsForm) searchHitItem(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	h := f.search.hits[i]
	return f.search.hitBtn(i).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{
			Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(6), Right: unit.Dp(4),
		}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					// 页名 + 所属实体名：五家 provider 都有「接口地址」，不标出是哪家，
					// 结果行看起来一模一样。实体名窄了会截断，页名与设置项都得读全。
					txt := pageName(h.page)
					if h.scope != "" {
						txt += " · " + h.scope
					}
					l := material.Label(th, paperMicroSp(th), txt)
					l.Color = paperOf().text3
					l.MaxLines = 1
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, h.label)
					l.Color = paperOf().text
					l.MaxLines = 2
					return l.Layout(gtx)
				}),
			)
		})
	})
}

// searchBox 左栏顶部的过滤框（与历史窗左栏同一个控件：一条下划线，不抢视觉）。
func (f *settingsForm) searchBox(gtx layout.Context, th *material.Theme) layout.Dimensions {
	f.search.ed.SingleLine = true
	return histFilterBox(gtx, th, &f.search.ed, i18n.T("ui.settings.search.hint"))
}
