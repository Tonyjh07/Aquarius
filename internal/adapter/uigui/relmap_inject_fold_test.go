package uigui

import (
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// relInjectFoldGraph 注入折叠夹具：
//
//	r→u1→i1→i2→i3→i4→{a1→m, a2}（单链 4 个注入，链尾分叉）
//	u1→j1→j2→s1（短链 2 个注入，不折叠）
//	u1→b1→{b2, b3}（分叉注入：b1 不折叠）
func relInjectFoldGraph() port.TreeGraph {
	mk := func(id, parent string, role conversation.Role) port.GraphNode {
		return port.GraphNode{
			ID: conversation.MessageID(id), Parent: conversation.MessageID(parent),
			Role: role, Snippet: id, EdgeKind: port.EdgeSeq,
		}
	}
	nodes := []port.GraphNode{
		mk("r", "", conversation.RoleRoot),
		mk("u1", "r", conversation.RoleUser),
		mk("i1", "u1", conversation.RoleInject),
		mk("i2", "i1", conversation.RoleInject),
		mk("i3", "i2", conversation.RoleInject),
		mk("i4", "i3", conversation.RoleInject),
		mk("a1", "i4", conversation.RoleAssistant),
		mk("m", "a1", conversation.RoleUser),
		mk("a2", "i4", conversation.RoleAssistant),
		mk("j1", "u1", conversation.RoleInject),
		mk("j2", "j1", conversation.RoleInject),
		mk("s1", "j2", conversation.RoleAssistant),
		mk("b1", "u1", conversation.RoleInject),
		mk("b2", "b1", conversation.RoleInject),
		mk("b3", "b1", conversation.RoleInject),
	}
	return port.TreeGraph{Anchor: "m", Nodes: nodes, Total: len(nodes)}
}

func relNodeIndexByID(m *relModel, id conversation.MessageID) int {
	for i := range m.nodes {
		if m.nodes[i].id == id {
			return i
		}
	}
	return -1
}

func TestRelFoldInjectSingleChain(t *testing.T) {
	t.Parallel()
	m, ok := relNewModel(relInjectFoldGraph())
	if !ok {
		t.Fatal("夹具模型非法")
	}
	vis := relBudget(m, 100)
	if len(vis.groups) != 1 {
		t.Fatalf("应只折叠一条注入链，得到 %d 组", len(vis.groups))
	}
	head := relNodeIndexByID(m, "i1")
	grp, ok := vis.groups[head]
	if !ok {
		t.Fatal("组节点应为链首 i1")
	}
	if grp.Count != 4 || len(grp.Members) != 4 {
		t.Fatalf("组规模应为 4，得到 count=%d members=%d", grp.Count, len(grp.Members))
	}
	// i2/i3/i4 折入组；链首、短链与分叉注入节点均留在可见集。
	in := make(map[int]bool, len(vis.nodes))
	for _, gi := range vis.nodes {
		in[gi] = true
	}
	for _, id := range []string{"i2", "i3", "i4"} {
		if in[relNodeIndexByID(m, conversation.MessageID(id))] {
			t.Fatalf("%s 应被折入组", id)
		}
	}
	for _, id := range []string{"i1", "j1", "j2", "b1", "b2", "b3"} {
		if !in[relNodeIndexByID(m, conversation.MessageID(id))] {
			t.Fatalf("%s 不应被折叠", id)
		}
	}
	// 边：u1→i1，链尾的两个孩子改挂到组节点 i1。
	edges := make(map[[2]int]bool, len(vis.edges))
	for _, e := range vis.edges {
		edges[e] = true
	}
	u1, a1, a2 := relNodeIndexByID(m, "u1"), relNodeIndexByID(m, "a1"), relNodeIndexByID(m, "a2")
	if !edges[[2]int{u1, head}] || !edges[[2]int{head, a1}] || !edges[[2]int{head, a2}] {
		t.Fatalf("折叠后边未重接: %v", vis.edges)
	}
	// 布局父关系按折叠后的边重接：a1/a2 直接挂在组节点 i1 下（层级不再被链中节点撑长）；
	// Level 保留真实结构深度供配色使用。
	geo, _ := relGeo(m, vis)
	local := make(map[conversation.MessageID]relGeoNode, len(vis.nodes))
	localIdx := make(map[conversation.MessageID]int, len(vis.nodes))
	for k, gi := range vis.nodes {
		local[m.nodes[gi].id] = geo[k]
		localIdx[m.nodes[gi].id] = k
	}
	if local["a1"].Parent != localIdx["i1"] || local["a2"].Parent != localIdx["i1"] {
		t.Fatalf("折叠后父关系未重接: a1.parent=%d a2.parent=%d i1=%d",
			local["a1"].Parent, local["a2"].Parent, localIdx["i1"])
	}
	if local["i1"].Level != m.nodes[head].level {
		t.Fatalf("组节点配色层级应保留真实深度: %d != %d", local["i1"].Level, m.nodes[head].level)
	}
}

func TestRelFoldInjectExpandRestores(t *testing.T) {
	t.Parallel()
	m, _ := relNewModel(relInjectFoldGraph())
	folded := relBudget(m, 100)
	if len(folded.nodes) != len(m.nodes)-3 {
		t.Fatalf("折叠后节点数应少 3（4 节点链留 1 个组节点）: %d/%d", len(folded.nodes), len(m.nodes))
	}
	head := m.nodes[relNodeIndexByID(m, "i1")]
	expanded := relBudgetExpanded(m, 100, map[conversation.MessageID]bool{head.id: true})
	if len(expanded.groups) != 0 {
		t.Fatalf("展开后不应再有组: %v", expanded.groups)
	}
	if len(expanded.nodes) != len(m.nodes) {
		t.Fatalf("展开后应恢复全部节点: %d/%d", len(expanded.nodes), len(m.nodes))
	}
	if len(expanded.edges) != len(m.nodes)-1 {
		t.Fatalf("展开后边数应为 n-1: %d/%d", len(expanded.edges), len(m.nodes))
	}
}

func TestRelInjectGroupClickExpandAndChipCollapse(t *testing.T) {
	t.Parallel()
	u := newHistUI(fakeRelTree{g: relInjectFoldGraph()}, fakeLister(nil))
	st := newHistoryState(u)
	q := new(input.Router)
	relGFrame(q, u, st)
	relDriveQuiet(q, u, st, relSettleFrames*2)
	head := relNodeIndexByID(st.model, "i1")
	grp, ok := st.vis.groups[head]
	if !ok || grp.Count != 4 {
		t.Fatalf("应折叠 i1 组: %+v", st.vis.groups)
	}
	li := st.graph.localOf(st.model.nodes[head].id)
	if li < 0 || !st.graph.isInjectGroup(li) {
		t.Fatalf("组节点应可识别: local=%d", li)
	}
	// 原位点击组节点 = 展开（不应打开消息遮罩）。
	x, y := st.graph.toScreen(st.graph.sol.Pos[li])
	q.Queue(relPointer(pointer.Press, f32.Pt(x, y), true))
	relGFrame(q, u, st)
	q.Queue(relPointer(pointer.Release, f32.Pt(x, y), false))
	relGFrame(q, u, st)
	if len(st.vis.groups) != 0 || len(st.vis.nodes) != len(st.model.nodes) {
		t.Fatalf("点击组节点应展开: groups=%d nodes=%d", len(st.vis.groups), len(st.vis.nodes))
	}
	if st.ov != nil {
		t.Fatal("点击组节点不应打开消息遮罩")
	}
	// 展开后出现「收起注入」胶囊，点击即恢复折叠。
	relGFrame(q, u, st)
	chip := st.graph.expandChip
	if chip.Empty() {
		t.Fatal("展开后应显示收起胶囊")
	}
	cx, cy := float32(chip.Min.X+chip.Dx()/2), float32(chip.Min.Y+chip.Dy()/2)
	q.Queue(relPointer(pointer.Press, f32.Pt(cx, cy), true))
	relGFrame(q, u, st)
	q.Queue(relPointer(pointer.Release, f32.Pt(cx, cy), false))
	relGFrame(q, u, st)
	if len(st.vis.groups) != 1 {
		t.Fatalf("点击收起胶囊应恢复折叠: groups=%d", len(st.vis.groups))
	}
}

func TestRelLocateAutoExpandsInjectGroup(t *testing.T) {
	t.Parallel()
	u := newHistUI(fakeRelTree{g: relInjectFoldGraph()}, fakeLister(nil))
	st := newHistoryState(u)
	q := new(input.Router)
	relGFrame(q, u, st)
	if _, ok := st.vis.groups[relNodeIndexByID(st.model, "i1")]; !ok {
		t.Fatal("夹具应默认折叠注入组")
	}
	st.search.locate = &histLocate{conv: "", msg: "i2"} // 目标藏在折叠链中段
	gtx, _ := frameGtxSize(q.Source(), 500, 500)
	st.tryLocate(gtx)
	if len(st.vis.groups) != 0 || len(st.vis.nodes) != len(st.model.nodes) {
		t.Fatalf("定位折叠成员应自动展开所在组: groups=%d nodes=%d", len(st.vis.groups), len(st.vis.nodes))
	}
	if st.graph.localOf("i2") < 0 {
		t.Fatal("展开后目标节点应可定位")
	}
}
