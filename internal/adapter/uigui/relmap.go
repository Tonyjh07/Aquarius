package uigui

// 会话树关系图——UI 侧派生层（D120⑤，relation-map-design §6.2/§6.3）。
//
// 分工纪律（§6.1）：`port` 只给树事实（`TreeGraph`）；Level/Depth/InPath/权重/预算/标签/
// 扇区/坐标/配色**一律在 UI 侧派生**。本文件实现**确定性的纯函数**（可逐个单测）：
//
//	deriveLevels / deriveDepth / InPath / 子树规模 / 权重查表
//	budgetFilter（A1b/A6/A7）· paletteOf（A2）· shapeOf（类别→形状）
//	weightOf（A4：独立于 degree）· labelVisible（A5）· statementOf（§3.4）
//
// 坐标求解（不确定、只断言不变量）在 relmap_layout.go（第 4 步）。渲染符号
// （visibleNodes/visibleAssertions/…）与帧在 relmap_frame.go（第 7 步）。

import (
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// relNode 派生展示节点（与 port.GraphNode 同序；UI 私有，不入 port）。
type relNode struct {
	id       conversation.MessageID
	role     conversation.Role
	snippet  string
	edgeKind port.EdgeKind
	sibIdx   int
	sibCount int
	parent   int // -1 = 结构根
	level    int // 到结构根跳数（根 = 0，几何 y 与颜色的唯一依据）
	depth    int // 到锚点跳数（锚点 = 0；只用于预算/权重，不用于几何）
	inPath   bool
	subtree  int
	weight   float64
	// source/trigger 仅注入节点有值（D166）：遮罩来源行用；图侧只用形状区分角色。
	source  string
	trigger bool
}

// relModel 由整树快照派生的展示模型。
type relModel struct {
	nodes    []relNode
	index    map[conversation.MessageID]int
	children [][]int
	anchor   int // 锚点索引；-1 = 锚点不在图内
	total    int // A7「共 N」
}

// relWeight 档位（§2.2；必须写死并被测试钉住——A4：与 degree 无关）。
const (
	relW3 = 1.30 // 锚点（Head）
	relW2 = 1.00 // 主干（InPath）
	relW1 = 0.85 // 分叉位点（有兄弟版本）
	relW0 = 0.70 // 其余
)

// relPalettePeriod 深度色带的周期（Level mod 4，A2）。
const relPalettePeriod = 4

// relDefaultBudget 关系图默认呈现节点数（预算，A5/A7；「−/＋」调整，第 7 步接入按钮）。
const relDefaultBudget = 120

// relNewModel 从整树快照派生模型：结构校验（唯一根）通过才算成功。ok=false = 快照非法
// （空树 / 无根 / 多根 / 父缺失）——UI 侧安全回退为「解析中」态（§5.3）。
func relNewModel(g port.TreeGraph) (*relModel, bool) {
	n := len(g.Nodes)
	if n == 0 {
		return nil, false
	}
	m := &relModel{
		nodes:    make([]relNode, n),
		index:    make(map[conversation.MessageID]int, n),
		children: make([][]int, n),
		total:    g.Total,
		anchor:   -1,
	}
	for i := range g.Nodes {
		m.index[g.Nodes[i].ID] = i
	}
	root := -1
	for i, gn := range g.Nodes {
		nr := relNode{
			id:       gn.ID,
			role:     gn.Role,
			snippet:  gn.Snippet,
			edgeKind: gn.EdgeKind,
			sibIdx:   gn.SiblingIdx,
			sibCount: gn.SiblingCount,
			parent:   -1,
			source:   gn.Source,
			trigger:  gn.Trigger,
		}
		if gn.Parent != "" {
			p, ok := m.index[gn.Parent]
			if !ok || p == i { // 父缺失/自环 = 非法
				return nil, false
			}
			nr.parent = p
			m.children[p] = append(m.children[p], i)
		} else {
			if root >= 0 { // 多根 = 非法
				return nil, false
			}
			root = i
		}
		m.nodes[i] = nr
	}
	if root < 0 {
		return nil, false
	}

	// Level：自根 BFS（根 = 0）。
	order := make([]int, 0, n)
	queue := []int{root}
	m.nodes[root].level = 0
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		order = append(order, i)
		for _, c := range m.children[i] {
			m.nodes[c].level = m.nodes[i].level + 1
			queue = append(queue, c)
		}
	}
	if len(order) != n { // 环（结构上不可达）
		return nil, false
	}

	// 子树规模：逆 BFS 聚合。
	for i := range m.nodes {
		m.nodes[i].subtree = 1
	}
	for k := len(order) - 1; k >= 0; k-- {
		i := order[k]
		if p := m.nodes[i].parent; p >= 0 {
			m.nodes[p].subtree += m.nodes[i].subtree
		}
	}

	// 锚点。
	if g.Anchor != "" {
		if a, ok := m.index[g.Anchor]; ok {
			m.anchor = a
		}
	}

	m.deriveDepth()
	m.deriveInPath()
	m.deriveWeights()
	return m, true
}

// deriveDepth 无向 BFS：每节点到锚点的跳数（锚点 = 0）。锚点缺失时全部置 -1。
func (m *relModel) deriveDepth() {
	for i := range m.nodes {
		m.nodes[i].depth = -1
	}
	if m.anchor < 0 {
		return
	}
	m.nodes[m.anchor].depth = 0
	// 父子双向遍历（无向）：从锚点向外。
	queue := []int{m.anchor}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		next := m.nodes[i].depth + 1
		relVisit := func(j int) {
			if m.nodes[j].depth < 0 {
				m.nodes[j].depth = next
				queue = append(queue, j)
			}
		}
		if p := m.nodes[i].parent; p >= 0 {
			relVisit(p)
		}
		for _, c := range m.children[i] {
			relVisit(c)
		}
	}
}

// deriveInPath 根 → 锚点唯一路径（A11）：自锚点沿 parent 上溯至根。
func (m *relModel) deriveInPath() {
	if m.anchor < 0 {
		return
	}
	for i := m.anchor; i >= 0; i = m.nodes[i].parent {
		m.nodes[i].inPath = true
	}
}

// deriveWeights 权重查表（A4：只依赖 inPath/锚点/是否分叉，与 degree 无关）。
func (m *relModel) deriveWeights() {
	for i := range m.nodes {
		switch {
		case i == m.anchor:
			m.nodes[i].weight = relW3
		case m.nodes[i].inPath:
			m.nodes[i].weight = relW2
		case m.nodes[i].sibCount > 1:
			m.nodes[i].weight = relW1
		default:
			m.nodes[i].weight = relW0
		}
	}
}

// relPaletteIndex 深度色带下标：Level mod 4（A2：颜色是封闭可枚举量的纯投影）。
func relPaletteIndex(level int) int {
	p := level % relPalettePeriod
	if p < 0 {
		p += relPalettePeriod
	}
	return p
}

// relShape 类别 → 形状（封闭四值，A2 把类别移交形状通道）。
type relShape int

const (
	relShapeCircle   relShape = iota // assistant
	relShapeSquare                   // user
	relShapeDiamond                  // system（人格 / 压缩摘要）
	relShapeRing                     // root（空心圆 = 结构根）
	relShapeTriangle                 // inject（D166：注入上下文，与其余四形不混）
)

// relShapeOf 由 Role 查形状（纯查表，无散落分支）。
func relShapeOf(role conversation.Role) relShape {
	switch role {
	case conversation.RoleRoot:
		return relShapeRing
	case conversation.RoleUser:
		return relShapeSquare
	case conversation.RoleSystem:
		return relShapeDiamond
	case conversation.RoleInject:
		return relShapeTriangle
	default:
		return relShapeCircle
	}
}

// 标签预算阈值（A5；全部为偶然实现档位，§7 可调）。
const (
	relZoomLabelMin  = 0.75 // 标签可见的 zoom 下限（低于即全隐）
	relZoomLabelRef  = 1.50 // 阈值参考 zoom（= 上限）
	relLabelWBase    = 0.70 // 参考 zoom 下的权重阈值（= w0：全显）
	relLabelWSlope   = 0.20 // zoom 每降 1.0 权重阈值上抬量
	relStatementNone = ""
)

// relLabelThreshold zoom → 权重阈值：zoom 越大阈值越低（标签更多），保证 A5 的单调性
// （zoom 单调下降 ⇒ 可见标签数单调不增）。
func relLabelThreshold(zoom float64) float64 {
	th := relLabelWBase + (relZoomLabelRef-zoom)*relLabelWSlope
	if th < 0 {
		th = 0
	}
	return th
}

// relLabelVisible 标签是否显形（A5：weight 预算 + zoom 下限）。
func relLabelVisible(weight, zoom float64) bool {
	if zoom < relZoomLabelMin {
		return false
	}
	return weight >= relLabelThreshold(zoom)
}

// relLabelText 标签文案 = 摘要原文（**不带 Role 前缀**）：角色由节点图形（四形）区分，
// 前缀是把已经画出来的信息用文字再说一遍，只会吃掉标签宽度、挤掉真正的摘要（2026-10-19
// 用户批注「看形状看得出来，不用前缀」）。标签不可见时返回 ""。
func relLabelText(m *relModel, i int, zoom float64) string {
	if !relLabelVisible(m.nodes[i].weight, zoom) {
		return ""
	}
	return m.nodes[i].snippet
}

// relVersionGlyph 分叉位点的版本下标（D120 §2.2 的 `i/n`：先只落 `i`，`n` 待定——
// n 是兄弟总数、读起来要回查；i 是「这是第几个版本」，直接消歧）。非分叉位点恒为 ""。
//
// 画在**节点图形内部**（不在标签里）：节点图形是被缩放/预算裁剪后仍然认得出的那部分，
// 版本下标属于「我是哪一个版本」的身份信息，不是「这条消息说了什么」的内容。
func relVersionGlyph(m *relModel, i int) string {
	if m.nodes[i].sibCount <= 1 {
		return ""
	}
	return itoa(m.nodes[i].sibIdx + 1)
}

// relStatementOf 悬停一句话关系陈述（§3.4，必须自足）。convTitle 供会话根陈述。
func relStatementOf(m *relModel, i int, convTitle string) string {
	n := m.nodes[i]
	switch {
	case n.role == conversation.RoleRoot:
		return i18n.Tf("ui.relmap.stmt_root", "title", convTitle, "n", m.total)
	case n.role == conversation.RoleSystem:
		if p := n.parent; p >= 0 && m.nodes[p].role == conversation.RoleRoot {
			return i18n.T("ui.relmap.stmt_persona")
		}
		return i18n.T("ui.relmap.stmt_compact")
	case i == m.anchor:
		return i18n.Tf("ui.relmap.stmt_anchor", "role", relRoleName(n.role))
	case n.inPath:
		return i18n.Tf("ui.relmap.stmt_trunk", "role", relRoleName(n.role))
	case n.sibCount > 1:
		return i18n.Tf("ui.relmap.stmt_version", "role", relRoleName(n.role),
			"i", n.sibIdx+1, "n", n.sibCount)
	default:
		return i18n.Tf("ui.relmap.stmt_branch", "role", relRoleName(n.role))
	}
}

// relRoleName 陈述用角色名。
func relRoleName(role conversation.Role) string {
	switch role {
	case conversation.RoleUser:
		return i18n.T("ui.relmap.role.user")
	case conversation.RoleSystem:
		return i18n.T("ui.relmap.role.system")
	case conversation.RoleRoot:
		return i18n.T("ui.relmap.role.root")
	default:
		return i18n.T("ui.relmap.role.assistant")
	}
}

// itoa 小整数转字符串（避免 fmt 依赖，保持纯函数轻量）。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// relInjectGroup 折叠后的注入链：连续、单链、长度 ≥ 3 的 inject 节点合成一个可展开组。
// 组节点保留链首的真实节点（id/role/level 不变），其余成员只参与计数与展开时还原。
type relInjectGroup struct {
	Count   int
	Members []int // 全局模型索引（首项 = 组节点自身）
}

// relVisible 预算切片结果（A6/A7）：节点索引集 + 断言（两端均可见的父子边）。
// groups 只在注入链被折叠时非空，键 = 组节点全局索引；边已按折叠后的可见父子重接。
type relVisible struct {
	nodes  []int
	edges  [][2]int
	groups map[int]relInjectGroup
}

// relBudget 预算切片（A1b/A6/A7）：以**锚点为中心**的连通洪泛，按权重优先生长——
// 保证「主干完整 + 分叉位点优先 + 远端按层消失」，且结果连通（布局可单根）。
//
//   - 锚点恒在（maxCount ≥ 1）；maxCount=1 → 仅锚点（A1b）。
//   - 逆于「逐个按 weight 全局截断」：全局截断会切断父子链 → 悬空边（违反 A6）。
//   - maxCount 上限钳到 relHardCap（§5.4.3；由 spike 定档的呈现上限）。
//   - 边 = 两端都在可见集里的父子边（A6）。
func relBudget(m *relModel, maxCount int) relVisible {
	return relBudgetExpanded(m, maxCount, nil)
}

// relBudgetExpanded 同 relBudget；expanded 里的组链首 ID 保持展开，不折叠（点击注入组展开）。
func relBudgetExpanded(m *relModel, maxCount int, expanded map[conversation.MessageID]bool) relVisible {
	n := len(m.nodes)
	if maxCount > relHardCap {
		maxCount = relHardCap
	}
	if maxCount <= 0 {
		maxCount = 1
	}
	vis := make([]bool, n)
	out := relVisible{}
	if m.anchor < 0 { // 锚点缺失（异常数据）：退化为按权重取前 maxCount，仅作兜底
		order := m.byWeightDesc()
		for k := 0; k < maxCount && k < len(order); k++ {
			vis[order[k]] = true
		}
	} else if maxCount >= n {
		for i := range vis {
			vis[i] = true
		}
	} else {
		// 连通洪泛：从锚点出发，前沿按 (weight 降序, level 升序, ID 升序) 取。
		vis[m.anchor] = true
		cand := make([]bool, n)
		kept := 1
		addFrontier := func(i int) {
			if p := m.nodes[i].parent; p >= 0 && !vis[p] {
				cand[p] = true
			}
			for _, c := range m.children[i] {
				if !vis[c] {
					cand[c] = true
				}
			}
		}
		addFrontier(m.anchor)
		for kept < maxCount {
			best := -1
			for i := 0; i < n; i++ {
				if !cand[i] {
					continue
				}
				if best < 0 || m.better(i, best) {
					best = i
				}
			}
			if best < 0 {
				break
			}
			cand[best] = false
			vis[best] = true
			kept++
			addFrontier(best)
		}
	}
	for i := 0; i < n; i++ {
		if !vis[i] {
			continue
		}
		out.nodes = append(out.nodes, i)
		if p := m.nodes[i].parent; p >= 0 && vis[p] {
			out.edges = append(out.edges, [2]int{p, i})
		}
	}
	return relFoldInject(m, out, expanded)
}

// relFoldInject 折叠连续单链注入节点（≥3）：降低注入通知把整棵树拉成超长主干的噪声。
// 只折「中间节点均只有一个子节点」的 inject 链；链尾可以带分支或非注入子节点，挂到组节点上。
// 展开状态（expanded）按链首 ID 记，展开后恢复原链与原始边。
func relFoldInject(m *relModel, vis relVisible, expanded map[conversation.MessageID]bool) relVisible {
	if len(vis.nodes) == 0 {
		return vis
	}
	inSet := make(map[int]bool, len(vis.nodes))
	for _, gi := range vis.nodes {
		inSet[gi] = true
	}
	parent := make(map[int]int, len(vis.nodes))
	children := make(map[int][]int, len(vis.nodes))
	for _, e := range vis.edges {
		parent[e[1]] = e[0]
		children[e[0]] = append(children[e[0]], e[1])
	}
	// 链首：不是「单子注入节点的唯一孩子」的 inject 节点。
	isStart := func(gi int) bool {
		if m.nodes[gi].role != conversation.RoleInject {
			return false
		}
		p, ok := parent[gi]
		if !ok || m.nodes[p].role != conversation.RoleInject {
			return true
		}
		return len(children[p]) != 1
	}
	consumed := make(map[int]bool)
	headOf := make(map[int]int)
	groups := make(map[int]relInjectGroup)
	for _, gi := range vis.nodes {
		if m.nodes[gi].role != conversation.RoleInject || consumed[gi] || !isStart(gi) {
			continue
		}
		chain := []int{gi}
		cur := gi
		for {
			kids := children[cur]
			if len(kids) != 1 || consumed[kids[0]] || m.nodes[kids[0]].role != conversation.RoleInject {
				break
			}
			cur = kids[0]
			chain = append(chain, cur)
		}
		if len(chain) < 3 {
			continue
		}
		head := chain[0]
		if expanded != nil && expanded[m.nodes[head].id] {
			continue
		}
		for _, k := range chain {
			headOf[k] = head
			if k != head {
				consumed[k] = true
			}
		}
		groups[head] = relInjectGroup{Count: len(chain), Members: chain}
	}
	if len(groups) == 0 {
		return vis
	}
	out := relVisible{groups: groups}
	for _, gi := range vis.nodes {
		if !consumed[gi] {
			out.nodes = append(out.nodes, gi)
		}
	}
	for _, gi := range out.nodes {
		p, ok := parent[gi]
		if ok {
			if h, folded := headOf[p]; folded {
				p = h
			}
		}
		if !ok || consumed[p] || !inSet[p] {
			continue
		}
		out.edges = append(out.edges, [2]int{p, gi})
	}
	return out
}

// better 优先级：weight 降序，其次 level 升序（浅层优先），再 ID 升序（确定性）。
func (m *relModel) better(a, b int) bool {
	wa, wb := m.nodes[a].weight, m.nodes[b].weight
	if wa != wb {
		return wa > wb
	}
	if m.nodes[a].level != m.nodes[b].level {
		return m.nodes[a].level < m.nodes[b].level
	}
	return m.nodes[a].id < m.nodes[b].id
}

// byWeightDesc 全节点按 better 排序后的索引序（兜底路径用）。
func (m *relModel) byWeightDesc() []int {
	order := make([]int, len(m.nodes))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return m.better(order[a], order[b]) })
	return order
}

// relGeo 把可见节点映射为布局输入（紧凑索引）+ 锚点在其中的局部下标。
// 父不在可见集时该节点视为根（连通洪泛下仅锚点缺失兜底路径可能出现）。
//
// 布局占位只认**小图形徽标**（HalfW/HalfH = 半径），不接收标签/卡片尺寸：卡片是缩放后的
// 屏上呈现，放不下就退回徽标，不参与物理间距。这样同一套布局在总览与放大态都稳定，
// 也不会再出现「按卡片撑开的间距 / 实际只画徽标」的错位（R3：缩放不改布局）。
func relGeo(m *relModel, vis relVisible) (nodes []relGeoNode, anchorLocal int) {
	local := make([]int, len(m.nodes))
	for i := range local {
		local[i] = -1
	}
	for k, gi := range vis.nodes {
		local[gi] = k
	}
	parentOf := make(map[int]int, len(vis.edges))
	for _, e := range vis.edges {
		parentOf[e[1]] = e[0]
	}
	nodes = make([]relGeoNode, len(vis.nodes))
	anchorLocal = -1
	for k, gi := range vis.nodes {
		p := -1
		if gp, ok := parentOf[gi]; ok {
			p = local[gp]
		} else if gp := m.nodes[gi].parent; gp >= 0 {
			p = local[gp] // 非折叠且边缺失时沿用原始父（预算兜底路径）
		}
		r := m.nodes[gi].weight * relNodeBaseDp / 2 // 徽标半径（= 节点半径，dp）
		nodes[k] = relGeoNode{
			Parent: p, Level: m.nodes[gi].level, Weight: m.nodes[gi].weight,
			HalfW: r, HalfH: r,
		}
		if gi == m.anchor {
			anchorLocal = k
		}
	}
	return nodes, anchorLocal
}
