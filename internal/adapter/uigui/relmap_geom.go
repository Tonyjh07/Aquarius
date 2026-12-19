package uigui

// relmap_geom.go 右图几何与命中：卡片/标签盒、徽标盒、命中测试（含容差）。
// 盒定义与绘制共用同一份来源，避免「按 A 排、按 B 装、按 C 点」。
//
// 卡片不再参与布局：布局只按徽标半径排（relGeo），这里按固定优先级给节点分配屏上卡片位，
// 放不下的节点退回裸徽标。这样缩放只改变「长出多少张卡」，不会改布局或让卡片相叠。

import (
	"image"
	"math"
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// relCardHalf 布局输入里的节点半宽/半高（dp）。与布局同源：现在就是徽标半径，
// 不再携带标签/卡片尺寸。
func relCardHalf(gn relGeoNode) (float64, float64) {
	return gn.HalfW, gn.HalfH
}

// relBadgeBox 形状徽标盒（屏幕坐标）：节点直径 = weight × 基准（A4，与 degree 无关），
// 中心锚点即节点坐标——边连的也正是该锚点。
func relBadgeBox(xs, ys, r float32) image.Rectangle {
	return image.Rect(int(xs-r), int(ys-r), int(xs+r), int(ys+r))
}

// labelBlock 标签文本块的**像素**几何（nodeCardBox 与 drawNodeCard 共用一份）：宽 = 估宽
// （封顶 relLabelMaxDp × z）、行数 = ⌈估宽 ÷ 盒宽⌉（钳 [1, relLabelLines]）、块高 = 行数 ×
// 行高。行高 = labelFont × spx × relLabelLineLead——**与 drawNodeCard 里显式设置的
// LineHeight 同值**：估的和画的必须一致，否则卡片装不下自己的文字。
func (g *relGraph) labelBlock(txt string) (w, h float32, lines int) {
	est := relEstTextW(txt, float64(g.labelFont())) * g.spx
	max := float32(relLabelMaxDp * g.z)
	w = float32(est)
	if w > max {
		w = max
	}
	lines = int(math.Ceil(float64(est) / float64(max)))
	if lines < 1 {
		lines = 1
	}
	if lines > relLabelLines {
		lines = relLabelLines
	}
	return w, float32(lines) * g.labelLineH(), lines
}

// labelLineH 一行标签的像素高 = 字号 × PxPerSp × 行高系数（与显式 LineHeight 同值）。
func (g *relGraph) labelLineH() float32 {
	return g.labelFont() * float32(g.spx) * relLabelLineLead
}

// nodeLabelText 节点标签候选（含注入组汇总文案）：权重预算与 zoom 下限未过时返回 ""。
func (g *relGraph) nodeLabelText(gi int) string {
	if g.model == nil || gi < 0 || gi >= len(g.model.nodes) {
		return ""
	}
	if !relLabelVisible(g.model.nodes[gi].weight, g.zoom) {
		return ""
	}
	if grp, ok := g.vis.groups[gi]; ok {
		return i18n.Tf("ui.relmap.inject_group", "n", grp.Count)
	}
	return g.model.nodes[gi].snippet
}

// rawCardBox 按给定标签文案计算卡片盒；txt=="" 时为裸徽标盒。
func (g *relGraph) rawCardBox(gi int, xs, ys float32, txt string) image.Rectangle {
	m := g.model.nodes[gi]
	r := float32(g.nodeRadius(&m) * g.z)
	badge := relBadgeBox(xs, ys, r)
	if txt == "" {
		return badge
	}
	lw, lh, _ := g.labelBlock(txt)
	gap := int(relCardGapDp * g.z)
	pad := int(relCardPadDp * g.z)
	pv := int(relCardPadV * g.z)
	half := lh / 2
	if h := float32(badge.Dy()) / 2; h > half {
		half = h // 徽标比标签块高时以徽标为准（粗节点）
	}
	return image.Rect(badge.Min.X-pad, int(ys-half)-pv,
		badge.Max.X+gap+int(lw)+pad, int(ys+half)+pv)
}

// refreshCards 屏上卡片准入：固定优先级 + 不与已接受卡片/其他徽标相交。
// 优先级：锚点 → 主干 → weight 降序 → level 升序 → ID 升序（确定性，与平移无关）。
// 卡片尺寸随 zoom 相对缩小，所以放大时接受集合单调增加；布局坐标不因缩放移动。
func (g *relGraph) refreshCards() {
	ok := map[int]bool{}
	if g.model == nil || g.sol == nil || len(g.vis.nodes) == 0 {
		g.cardOK = ok
		g.cardSol, g.cardZoom, g.cardZ = g.sol, g.zoom, g.z
		return
	}
	type cand struct {
		li, gi int
		box    image.Rectangle
	}
	n := len(g.vis.nodes)
	badges := make([]image.Rectangle, n)
	cands := make([]cand, 0, n)
	for li, gi := range g.vis.nodes {
		if li >= len(g.sol.Pos) {
			continue
		}
		xs, ys := g.toScreen(g.sol.Pos[li])
		m := g.model.nodes[gi]
		r := float32(g.nodeRadius(&m) * g.z)
		badges[li] = relBadgeBox(xs, ys, r)
		txt := g.nodeLabelText(gi)
		if txt == "" {
			continue
		}
		cands = append(cands, cand{li: li, gi: gi, box: g.rawCardBox(gi, xs, ys, txt)})
	}
	sort.SliceStable(cands, func(a, b int) bool {
		ca, cb := cands[a], cands[b]
		am, bm := g.model.nodes[ca.gi], g.model.nodes[cb.gi]
		if (ca.li == g.anchor) != (cb.li == g.anchor) {
			return ca.li == g.anchor
		}
		if am.inPath != bm.inPath {
			return am.inPath
		}
		return g.model.better(ca.gi, cb.gi)
	})
	var accepted []image.Rectangle
	for _, c := range cands {
		clash := false
		for li, b := range badges {
			if li == c.li || b.Empty() {
				continue
			}
			if c.box.Overlaps(b.Inset(-1)) {
				clash = true
				break
			}
		}
		if !clash {
			for _, a := range accepted {
				if c.box.Overlaps(a.Inset(-1)) {
					clash = true
					break
				}
			}
		}
		if clash {
			continue
		}
		ok[c.gi] = true
		accepted = append(accepted, c.box)
	}
	g.cardOK = ok
	g.cardSol, g.cardZoom, g.cardZ = g.sol, g.zoom, g.z
}

// ensureCards 在 zoom / 解变化后惰性刷新准入集合（调用点不必记住时序）。
func (g *relGraph) ensureCards() {
	if g.cardOK == nil || g.cardSol != g.sol || g.cardZoom != g.zoom || g.cardZ != g.z {
		g.refreshCards()
	}
}

// cardAccepted 节点本帧是否以卡片形态呈现。
func (g *relGraph) cardAccepted(gi int) bool {
	g.ensureCards()
	return g.cardOK[gi]
}

// nodeCardBox 节点呈现盒（屏幕坐标；命中判定与绘制**共用**同一几何）：
// 准入通过时 = [徽标 | 标签] 卡盒；否则退化为裸徽标盒。
func (g *relGraph) nodeCardBox(gi int, xs, ys float32) image.Rectangle {
	g.ensureCards()
	txt := ""
	if g.cardOK[gi] {
		txt = g.nodeLabelText(gi)
	}
	return g.rawCardBox(gi, xs, ys, txt)
}

// hitTest 屏幕点 → 命中的可见节点（本地索引；-1 无）。按节点呈现盒 + relHitSlop 外扩判定
// （卡片含标签，故点文字也算点中这个节点）。
func (g *relGraph) hitTest(sx, sy float32) int {
	return g.hitTestSlop(sx, sy, relHitSlop)
}

// hitTestSlop 同 hitTest，外扩量可指定（抓手判定用更宽的 relGrabSlop，见 update）。
func (g *relGraph) hitTestSlop(sx, sy float32, slopDp float64) int {
	if g.sol == nil {
		return -1
	}
	g.ensureCards()
	slop := int(slopDp * g.z)
	for li, gi := range g.vis.nodes {
		xs, ys := g.toScreen(g.sol.Pos[li])
		box := g.nodeCardBox(gi, xs, ys).Inset(-slop)
		if image.Pt(int(sx), int(sy)).In(box) {
			return li
		}
	}
	return -1
}
