package uigui

import (
	"image"
	"math"
	"time"

	"gioui.org/unit"
)

// D50 位置行为（§15.1）：可见锚点夹取 + 四边吸附 + 左右停靠隐藏（滑出窄条 + 整窗
// 淡化）+ 悬停召回。几何/判定全部为纯函数（多屏工作区与外侧屏幕由调用方注入），
// 平台数据取自 platformWorkArea / platformMonitorAt（win32 实装；非 Windows 桩返回
// 不可用 → 夹取/吸附/停靠整体退化为不干预，行为与 D50 之前一致）。
//
// 状态机（仅事件循环 goroutine 读写）：
//
//	正常·收起 ─停在可停靠边+曾悬停+光标移开─► 停靠（滑出+淡化，留窄条）
//	停靠 ─悬停窄条─► 召回（滑回复亮） ─无操作光标移开─► 重停靠（同一判定）
//	召回/停靠中 ─点击·按下·呼出（Alt+A/托盘显示）─► 立即脱离（归位复亮）
//	正常·展开 ─抬手贴边─► 仅吸附贴齐（不隐藏——仅收起态可停靠）
//
// 动画 = easeOutCubic p(t) 纯函数 + 16ms ticker → Invalidate 唤帧；进度与插值在
// frame 的 stepAnim 现算（layout 会被 fadeCompose 以零值 Source 二次调用，位置/alpha
// 前推不能放进 layout；且须排在两遍 layout **之前**，D55），ticker goroutine 只读自有
// channel → 无共享可变状态（-race 友好）。

// 常量（物理 px 经 frameMetric.Dp 换算；位置恢复路径按窗口高推比例，见 restoreDock）。
const (
	snapDp       = 12 // 抬手吸附阈值（距任一边 ≤ 该值 → 贴齐）
	dockSliverDp = 8  // 停靠窄条宽（球留在屏内的部分 = 悬停召回区）
	dockDurMs    = 220
)

// dockAlpha 停靠淡化 alpha（semiAlpha=235 → 96 ≈ 41%：窄条"变暗但仍可寻"）。
const dockAlpha byte = 96

// 停靠边取值（posRec.docked 与 dockHint 原子共用）。
const (
	dockNoneInt  = int32(0)
	dockLeftInt  = int32(1)
	dockRightInt = int32(2)
)

// edgeCode 停靠边 → dockHint 编码。
func edgeCode(edge string) int32 {
	switch edge {
	case "left":
		return dockLeftInt
	case "right":
		return dockRightInt
	default:
		return dockNoneInt
	}
}

// edgeName dockHint 编码 → 停靠边。
func edgeName(code int32) string {
	switch code {
	case dockLeftInt:
		return "left"
	case dockRightInt:
		return "right"
	default:
		return ""
	}
}

// clampAnchor 把窗口位置 pos 夹进 work，使 anchor（窗口系）完全落在 work 内。
// 顺序与旧 clampToWorkArea 一致（右/下先、左/上后 → 超尺寸时左上优先）。
func clampAnchor(pos point, anchor image.Rectangle, work rect) point {
	if aR := pos.x + int32(anchor.Max.X); aR > work.right {
		pos.x -= aR - work.right
	}
	if aB := pos.y + int32(anchor.Max.Y); aB > work.bottom {
		pos.y -= aB - work.bottom
	}
	if aL := pos.x + int32(anchor.Min.X); aL < work.left {
		pos.x += work.left - aL
	}
	if aT := pos.y + int32(anchor.Min.Y); aT < work.top {
		pos.y += work.top - aT
	}
	return pos
}

// snapDelta 抬手吸附：锚点距 work 某边 [0, thr] → 返回贴齐位移（取最近边）；
// 不吸 = 零值。仅在屏内侧吸附（已被夹取保证，超边距的负间隙不吸）。
func snapDelta(pos point, anchor image.Rectangle, work rect, thr int32) point {
	aL := pos.x + int32(anchor.Min.X)
	aT := pos.y + int32(anchor.Min.Y)
	aR := pos.x + int32(anchor.Max.X)
	aB := pos.y + int32(anchor.Max.Y)
	best := int32(-1)
	var res point
	consider := func(dist, dx, dy int32) {
		if dist < 0 || dist > thr {
			return
		}
		if best < 0 || dist < best {
			best, res = dist, point{x: dx, y: dy}
		}
	}
	consider(aL-work.left, work.left-aL, 0)
	consider(work.right-aR, work.right-aR, 0)
	consider(aT-work.top, 0, work.top-aT)
	consider(work.bottom-aB, 0, work.bottom-aB)
	return res
}

// dockableEdge 停靠边判定（D50）：锚点贴齐左/右（±thr 容差）**且该边外侧无相邻
// 显示器**（outLeft/outRight 由 platformMonitorAt 探针给出——跨屏接缝不触发，"滑出"
// 才藏得住）。上下边只吸附不停靠（底边窄条会被任务栏遮挡）。
func dockableEdge(pos point, anchor image.Rectangle, work rect, thr int32, outLeft, outRight bool) string {
	if outLeft {
		if d := pos.x + int32(anchor.Min.X) - work.left; d >= -thr && d <= thr {
			return "left"
		}
	}
	if outRight {
		if d := work.right - (pos.x + int32(anchor.Max.X)); d >= -thr && d <= thr {
			return "right"
		}
	}
	return ""
}

// parkPos 贴齐停靠边的亮态位（召回/未滑出的目标位）。
func parkPos(pos point, anchor image.Rectangle, work rect, edge string) point {
	switch edge {
	case "left":
		pos.x = work.left - int32(anchor.Min.X)
	case "right":
		pos.x = work.right - int32(anchor.Max.X)
	}
	return pos
}

// dockSlidePos 停靠位：锚点自贴齐位滑出至仅剩 sliver 宽留在屏内（窄条 = 召回区）。
// 锚点 = 球矩形（ballRect，**左定于 sideMargin**）——滑出位只依赖工作区边缘、球径与
// sliver，与窗宽无关（D90 实证：热改窗宽后停靠位天然有效，无需重锚）。
func dockSlidePos(pos point, anchor image.Rectangle, work rect, edge string, sliver int32) point {
	pos = parkPos(pos, anchor, work, edge)
	d := int32(anchor.Dx())
	switch edge {
	case "left":
		pos.x -= d - sliver
	case "right":
		pos.x += d - sliver
	}
	return pos
}

// easeOutCubic 缓动（停靠/召回共用；展开/收起的非线性曲线接入时统一收编）。
func easeOutCubic(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := 1 - t
	return 1 - u*u*u
}

// lerpInt 线性插值取整。
func lerpInt(a, b int, t float64) int {
	return int(math.Round(float64(a) + float64(b-a)*t))
}

// dockAct 停靠评估动作。
type dockAct int

const (
	dockNoneAct   dockAct = iota
	dockStartAct          // 光标移开 → 滑出停靠
	dockRecallAct         // 悬停窄条 → 滑回召回
)

// dockInputs 停靠评估输入（evalDockFrame 每帧组装；纯判定可测）。
type dockInputs struct {
	docked, collapsed, dragging, over bool
	armed                             bool // 上一帧的布防态
	edge                              string
}

// evalDock D50 状态判定（用户拍板语义）：
//   - 停靠中 + 光标在窄条上 → 召回；
//   - 布防（停在可停靠边 + 光标在球上 + 收起 + 非拖动）→ 下一帧光标移开 → 停靠。
//
// 「曾悬停」前置（armed）使启动恢复不自动滑出，而召回移开、召回后拖回可停靠区移开
// 都走同一判定重停靠；全部按帧直采光标与球矩形的包含关系，不依赖 Hover 进出事件时序。
func evalDock(in dockInputs) (armed bool, act dockAct) {
	if in.docked {
		if in.over && !in.dragging {
			return false, dockRecallAct
		}
		return false, dockNoneAct
	}
	now := in.collapsed && !in.dragging && in.edge != "" && in.over
	if in.armed && !in.over && !in.dragging && in.collapsed && in.edge != "" {
		return false, dockStartAct
	}
	return now, dockNoneAct
}

// ballRect 收起球几何（= 展开态 logo 位，D49/§15.2 换形不跳动；与 layoutCollapsed 同式）。
func ballRect(size image.Point, dp func(unit.Dp) int) image.Rectangle {
	x := dp(sideMarginDp)
	y := size.Y - dp(inputRowBandDp) + dp(pillTopDp)
	d := dp(inputRowDp)
	return image.Rect(x, y, x+d, y+d)
}

// ballAnchor 收起球锚点（窗口系）；false = 尚无帧（frameSize/frameMetric 未就绪）。
func (u *UI) ballAnchor() (image.Rectangle, bool) {
	if u.frameSize.X <= 0 || u.frameSize.Y <= 0 || u.frameMetric.PxPerDp <= 0 {
		return image.Rectangle{}, false
	}
	return ballRect(u.frameSize, u.frameMetric.Dp), true
}

// rowAnchor 展开态输入栏锚点（窗口系，D52）：三段包围盒 = [sideMargin, 镜像边距] ×
// [行上, 行高 48dp]，与 inputBar 同式（行上取 ballRect 同源式 = 底定高、上 8 下 16）。
// 转写消息区不参与——允许越出桌面上沿，只限制输入栏（§15.1）。
func rowAnchor(size image.Point, dp func(unit.Dp) int) image.Rectangle {
	logo, _, send := inputRowRects(size.X, dp(pillTopDp), dp(inputRowDp), dp(inputGapDp), dp(sideMarginDp))
	top := ballRect(size, dp).Min.Y // 行上 = logo 上（D49 换形不跳动，与 layout 同式）
	return image.Rectangle{Min: image.Pt(logo.Min.X, top), Max: image.Pt(send.Max.X, top+dp(inputRowDp))}
}

// inputBtnRects 输入栏圆钮窗口系矩形（rowAnchor 派生，tips 光标直采判定用，D53）：
// logo = 锚点左上角方块、右钮 = 右上角方块（边长 = 行高 48dp）。
func inputBtnRects(size image.Point, dp func(unit.Dp) int, right bool) image.Rectangle {
	a := rowAnchor(size, dp)
	h := a.Dy()
	if right {
		return image.Rect(a.Max.X-h, a.Min.Y, a.Max.X, a.Max.Y)
	}
	return image.Rect(a.Min.X, a.Min.Y, a.Min.X+h, a.Min.Y+h)
}

// confirmBtnRects 确认态圆钮窗口系矩形（pill 几何推导，D86 tips 直采用）：
// 左→右 = [✗ 拒绝][✓ 允许][🔑 选档位][✓✓ 以后都允许]（后两枚按条件出现），⌀36、
// 间距 8、行内垂直居中；最右钮右缘 = 胶囊右缘 − 12dp（D86 右内边距，含圆形光学校正）。
// 与布局期的 Flex 排布是同一几何的两面（同 inputBtnRects 派生规则，非布局实测）。
func confirmBtnRects(size image.Point, dp func(unit.Dp) int, levelable, persistable bool) []image.Rectangle {
	_, pill, _ := inputRowRects(size.X, dp(pillTopDp), dp(inputRowDp), dp(inputGapDp), dp(sideMarginDp))
	top := ballRect(size, dp).Min.Y // 行上 = logo 上（D49 换形不跳动，同 rowAnchor 规则）
	d := dp(confirmBtnDp)
	gap := dp(confirmBtnGapDp)
	right := pill.Max.X - dp(confirmBtnEdgeDp)
	cy := top + dp(inputRowDp)/2
	n := 2
	if levelable {
		n++
	}
	if persistable {
		n++
	}
	rects := make([]image.Rectangle, n)
	for i := n - 1; i >= 0; i-- { // 从最右（以后都允许/档位/允许）往左回排
		rects[i] = image.Rect(right-d, cy-d/2, right, cy+d/2)
		right -= d + gap
	}
	return rects
}

// overInputBtn 光标是否在输入栏圆钮上（cur = 光标屏幕坐标，生产传 cursorPos 直采）。
// 分层窗按像素 alpha 命中穿透：光标到透明像素/窗外后零 pointer 事件，Hover 收不到
// Leave（实测 tips 移开不消，D53）——显隐判定在事件态之上叠光标直采，与停靠悬停同规则。
func (u *UI) overInputBtn(right bool, cur point) bool {
	if u.frameSize.X <= 0 || u.frameMetric.PxPerDp <= 0 {
		return false
	}
	r := inputBtnRects(u.frameSize, u.frameMetric.Dp, right)
	return insideRect(r.Add(image.Pt(int(u.x), int(u.y))), cur)
}

// cursorHitsLogo 光标命中 logo 钮（D85，tips 门控的最终判定）：矩形直采（上）×
// OS 命中直证——WindowFromPoint 是鼠标路由的同一份真相，窗口出现在静止光标下、
// 首次悬停等零事件场景照常成立，且天然排除被遮挡（命中他窗）与矩形圆角外穿透像素。
// gesture.Hover 的事件态不可靠（D85 实测：Enter 在 Move 下永不投递，仅 Press 会送），
// 故不再参与本判定。无窗口句柄（headless）退化为纯矩形直采。
func (u *UI) cursorHitsLogo(cur point) bool {
	return u.cursorHitsRect(inputBtnRects(u.frameSize, u.frameMetric.Dp, false), cur)
}

// cursorHitsRect 通用钮命中直证（D85 规则）：矩形直采 × WindowFromPoint——OS 命中是
// 鼠标路由的同一份真相，零事件场景照常成立、被遮挡与圆角外穿透像素天然排除；
// 无窗口句柄（headless）退化为纯矩形直采。logo（D85）与确认态三钮 tips（D86）共用。
func (u *UI) cursorHitsRect(r image.Rectangle, cur point) bool {
	if !insideRect(r.Add(image.Pt(int(u.x), int(u.y))), cur) {
		return false
	}
	if u.hwnd == 0 {
		return true
	}
	return u.windowFromPoint(cur) == u.hwnd
}

// anchorFor 当前状态的可见锚点（夹取/吸附共用规则，D50/D52）：收起 = 球、
// 展开 = 输入栏包围盒（转写消息区可越出上沿）。
func (u *UI) anchorFor() (image.Rectangle, bool) {
	if u.collapsed {
		return u.ballAnchor()
	}
	if u.frameSize.X <= 0 || u.frameSize.Y <= 0 || u.frameMetric.PxPerDp <= 0 {
		return image.Rectangle{}, false
	}
	return rowAnchor(u.frameSize, u.frameMetric.Dp), true
}

// anchorCenter 锚点中心（屏幕系）——最近显示器判定用。
func anchorCenter(pos point, a image.Rectangle) point {
	return point{
		x: pos.x + int32(a.Min.X+a.Max.X)/2,
		y: pos.y + int32(a.Min.Y+a.Max.Y)/2,
	}
}

// insideRect 点是否落在矩形内（含 Min、不含 Max）。
func insideRect(r image.Rectangle, p point) bool {
	return p.x >= int32(r.Min.X) && p.x < int32(r.Max.X) &&
		p.y >= int32(r.Min.Y) && p.y < int32(r.Max.Y)
}

// clampPos 状态锚点夹取（平台无数据/未就绪 = 原样返回）。
//
// 判据是「锚点整体还在桌面里」，不是「整体落在最近那一台屏内」：后者在拖到两台屏
// 接缝时会立刻把窗口拉回原屏，跨屏拖动根本走不出去。锚点每一像素都还被某台显示器
// 工作区盖住 = 合法（可跨屏）；整块滑出桌面才按最近屏夹回。单显示器时并集就是那一块，
// 与既有口径逐字等价（越界即夹回贴缘）。
func (u *UI) clampPos(x, y int32) (int32, int32) {
	a, ok := u.anchorFor()
	if !ok {
		return x, y
	}
	c := u.clampIfOffDesktop(point{x: x, y: y}, a)
	return c.x, c.y
}

// clampIfOffDesktop 整块锚点滑出桌面才夹到最近屏，否则原样返回。拖动与重启恢复共用
// （多显示器下已有的跨屏位置不该被拉回某一台屏）。
func (u *UI) clampIfOffDesktop(pos point, a image.Rectangle) point {
	work, ok := u.workArea(anchorCenter(pos, a))
	if !ok {
		return pos
	}
	ar := a.Add(image.Pt(int(pos.x), int(pos.y)))
	if rectWithin(ar, work) {
		return pos // 快速路径：整块在最近屏内（拖动绝大多数帧走这里，不枚举）
	}
	if works, ok := u.workAreas(); ok && rectsCover(ar, works) {
		return pos // 跨接缝：锚点被多台屏拼起来盖住
	}
	return clampAnchor(pos, a, work)
}

// rectWithin r 是否完全落在 w 内（含边界）。
func rectWithin(r image.Rectangle, w rect) bool {
	return int(r.Min.X) >= int(w.left) && int(r.Min.Y) >= int(w.top) &&
		int(r.Max.X) <= int(w.right) && int(r.Max.Y) <= int(w.bottom)
}

// rectsCover r 是否被 works 完全覆盖（矩形差集为空）——多显示器下的「没滑出桌面」。
func rectsCover(r image.Rectangle, works []rect) bool {
	if r.Empty() {
		return true
	}
	remains := []image.Rectangle{r}
	for _, w := range works {
		wr := image.Rect(int(w.left), int(w.top), int(w.right), int(w.bottom))
		var next []image.Rectangle
		for _, c := range remains {
			next = append(next, subtractRect(c, wr)...)
		}
		remains = next
		if len(remains) == 0 {
			return true
		}
	}
	return false
}

// subtractRect a - b：矩形差最多四块（上下按整宽、左右只在中段高度）；不相交原样返回。
func subtractRect(a, b image.Rectangle) []image.Rectangle {
	if a.Empty() {
		return nil
	}
	if b.Empty() || !a.Overlaps(b) {
		return []image.Rectangle{a}
	}
	i := a.Intersect(b)
	if i == a {
		return nil
	}
	var out []image.Rectangle
	if i.Min.Y > a.Min.Y {
		out = append(out, image.Rect(a.Min.X, a.Min.Y, a.Max.X, i.Min.Y))
	}
	if i.Max.Y < a.Max.Y {
		out = append(out, image.Rect(a.Min.X, i.Max.Y, a.Max.X, a.Max.Y))
	}
	if i.Min.X > a.Min.X {
		out = append(out, image.Rect(a.Min.X, i.Min.Y, i.Min.X, i.Max.Y))
	}
	if i.Max.X < a.Max.X {
		out = append(out, image.Rect(i.Max.X, i.Min.Y, a.Max.X, i.Max.Y))
	}
	return out
}

// evalDockFrame 每帧停靠评估（layout 在 updateLogo 之后、仅收起/停靠态调用）。
// 光标位置直采（GetCursorPos 查询类，铁律 1 不限）；平台无数据直接返回。
func (u *UI) evalDockFrame() {
	u.edgeNow = "" // 缺省不可停靠；下述算出后回写（armHeartbeat 心跳判据）
	a, ok := u.ballAnchor()
	if !ok {
		return
	}
	pos := point{x: u.x, y: u.y}
	center := anchorCenter(pos, a)
	work, wok := u.workArea(center)
	if !wok {
		return
	}
	edge := ""
	{
		outL := !u.monitorAt(point{x: work.left - 2, y: center.y})
		outR := !u.monitorAt(point{x: work.right + 2, y: center.y})
		edge = dockableEdge(pos, a, work, int32(u.frameMetric.Dp(snapDp)), outL, outR)
	}
	// 召回滑行中：目标边即停靠边（中段不贴齐，dockableEdge 会落空——沿用停靠边
	// 才能实现"滑行中光标移开 → 反向重停"）。
	if edge == "" && u.dockAn.active && !u.dockAn.toDock {
		edge = edgeName(u.dockHint.Load())
	}
	u.edgeNow = edge // 当帧可停靠边（心跳判据，见 armHeartbeat）
	over := insideRect(a.Add(image.Pt(int(u.x), int(u.y))), u.cursorPos())
	armed, act := evalDock(dockInputs{
		docked:    u.docked,
		collapsed: u.collapsed,
		dragging:  u.dragging,
		over:      over,
		armed:     u.dockArm,
		edge:      edge,
	})
	u.dockArm = armed
	switch act {
	case dockStartAct:
		u.startDock(edge, pos, a, work)
	case dockRecallAct:
		u.startUndock(pos, a, work)
	}
}

// tipBandSlackDp 输入行带上方余量（D84）：光标自转写区贴近输入行的 approach 过渡带，
// 让贴着输入行徘徊的直采门控提前进入帧驱动。
const tipBandSlackDp = 12

// heartbeatInterval 停靠/收起态心跳的唤帧节拍（D50 底座；判据不变，节拍见 D237）。
// 悬停召回、布防、移开停靠、tips 显隐全靠「帧 + 光标直采」，节拍直接决定识别延迟上限：
// 100ms 对鼠标操作已是即时感；而停靠与输入是长期停留状态，每拍都是一次整窗合成与提交，
// 减半即省一半。不要再往回调密——50ms 是当年发现「窄条悬停零帧」时的临时节拍，不是精度
// 要求；真需要更快判定应该加事件源，而不是把常驻轮询调密。
const heartbeatInterval = 100 * time.Millisecond

// heartbeatNeed 心跳判据（状态读取；光标项现取 cursorPos）：停靠中 / 布防中 / 收起态
// 球停在可停靠边（edgeNow 由当帧 evalDockFrame 写入）/ tips 在显（D53：光标直采判定
// 需帧驱动，事件静默时按心跳节拍复评）/ 光标在输入行带内（D84）→ 需要主动唤帧；否则静默
// 零帧。
func (u *UI) heartbeatNeed() bool {
	return u.heartbeatNeedAt(u.cursorPos())
}

// heartbeatNeedAt 同 heartbeatNeed，光标项参数化（可测，D84）。
func (u *UI) heartbeatNeedAt(cur point) bool {
	return u.docked || u.dockArm || (u.collapsed && u.edgeNow != "") || u.tipShown ||
		u.cursorInInputBand(cur)
}

// cursorInInputBand 光标是否在输入行带内（D84，窗口系直采）：带 = 窗口全宽 ×
// [输入行块顶 − slack, 窗底]，输入行块含上下透明边距。ULW 位图 alpha=0 即穿透
// （D62）——光标停在边距条上零事件零帧，所有直采门控（tips/布防）失聪，故带内恒
// 心跳供帧。frameMetric/frameSize 未就绪 = false。
func (u *UI) cursorInInputBand(cur point) bool {
	if u.frameSize.X <= 0 || u.frameSize.Y <= 0 || u.frameMetric.PxPerDp <= 0 {
		return false
	}
	dp := u.frameMetric.Dp
	top := u.frameSize.Y - dp(inputRowBandDp) - dp(tipBandSlackDp)
	r := image.Rect(0, top, u.frameSize.X, u.frameSize.Y).Add(image.Pt(int(u.x), int(u.y)))
	return insideRect(r, cur)
}

// armHeartbeat 收起/停靠态心跳（D50 实测修订）：悬停/移开判定 = 帧 + 光标直采，而
// 位图窄条上的指针悬停可能零帧（窄条悬停 2s 无一帧 → 召回永不触发、点击必有帧才唤出）。
// 故按 heartbeatNeed 以心跳节拍主动 Invalidate 唤帧，让悬停召回 / 布防 / 移开停靠按帧
// 直采跑起来。停靠/召回动画期间另有动画 ticker 唤帧；need 不看动画态：召回收尾帧后
// 动画 ticker 已停，心跳须能接续。展开态 layout 先清 dockArm 再来本函数 → 天然收敛
// 关停，无泄漏。
func (u *UI) armHeartbeat() {
	if need := u.heartbeatNeed(); need && u.w != nil {
		if u.armTick != nil {
			return
		}
		ch := make(chan struct{})
		u.armTick = ch
		go func() {
			t := time.NewTicker(heartbeatInterval)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					u.w.Invalidate() // 并发安全（与 dockAnim ticker 同模式）
				case <-ch:
					return
				case <-u.done:
					return
				}
			}
		}()
		return
	}
	if u.armTick != nil {
		close(u.armTick)
		u.armTick = nil
	}
}

// savePosRec 持久化当前位置（TopMost 现查；docked = 停靠边，"" = 未停靠）。
// 停靠态存的 X/Y 仅为回退值——恢复时只要 docked 非空即按当前工作区重算停靠位。
func (u *UI) savePosRec(docked string) {
	if u.opts.PosFile == "" {
		return
	}
	tm := u.plat.TopMost()
	savePos(u.opts.PosFile, posRec{X: u.x, Y: u.y, TopMost: &tm, Docked: docked})
}

// startDock 进入停靠：滑出 + 淡化（记忆先存贴齐位 + 停靠边）。
func (u *UI) startDock(edge string, pos point, a image.Rectangle, work rect) {
	if u.w == nil || edge == "" {
		return
	}
	to := dockSlidePos(pos, a, work, edge, int32(u.frameMetric.Dp(dockSliverDp)))
	u.docked = true
	u.dockArm = false
	u.dockHint.Store(edgeCode(edge))
	u.savePosRec(edge)
	u.beginDockAnim(true, to, dockAlpha)
}

// startUndock 召回：滑回贴齐位 + 复亮（停靠边记忆保留到动画完成，供滑行中的
// 重停判定与中途脱离计算落位）。
func (u *UI) startUndock(pos point, a image.Rectangle, work rect) {
	if u.w == nil {
		return
	}
	edge := edgeName(u.dockHint.Load())
	to := parkPos(pos, a, work, edge)
	u.docked = false
	u.dockArm = false // 下帧重算（光标在球上 → 重新布防）
	u.beginDockAnim(false, to, semiAlpha)
}

// undockInstant 立即脱离停靠（按下拖动/点击展开/呼出）：停动画、落回贴齐位、复亮。
// 锚点须按收起球算，调用方须在 collapsed 翻转之前调用。
func (u *UI) undockInstant() {
	if !u.docked && !u.dockAn.active {
		return
	}
	if u.dockAn.active && !u.dockAn.toDock {
		// 召回滑行中：直接跳到窗口本要落的贴齐位。
		u.x, u.y = u.dockAn.toPos.x, u.dockAn.toPos.y
	} else if edge := edgeName(u.dockHint.Load()); edge != "" {
		if a, ok := u.ballAnchor(); ok {
			if work, wok := u.workArea(anchorCenter(point{x: u.x, y: u.y}, a)); wok {
				p := parkPos(point{x: u.x, y: u.y}, a, work, edge)
				u.x, u.y = p.x, p.y
			}
		}
	}
	was := u.docked || u.dockAn.active
	u.stopDockAnim()
	u.docked = false
	u.dockArm = false
	u.dockHint.Store(dockNoneInt)
	u.requestMove() // D55：帧内只记账，commitWinGeom 一拍提交
	u.alpha = semiAlpha
	if was {
		u.savePosRec("")
	}
}

// dockAnim 停靠/召回动画（事件循环 goroutine 独占；ticker goroutine 只持有 stop）。
type dockAnim struct {
	active             bool
	toDock             bool      // true = 滑出停靠；false = 滑回召回
	start              time.Time // 起始时刻（进度 = time.Since(start)/dockDurMs）
	fromPos            point     // 起点窗口位（含中途 retarget 的当前位）
	toPos              point     // 终点窗口位
	fromAlpha, toAlpha byte
	stop               chan struct{} // 关闭 = 唤帧循环退出
}

// beginDockAnim 启动（或反向重定）动画：从当前位/当前 alpha 插值到目标。
func (u *UI) beginDockAnim(toDock bool, toPos point, toAlpha byte) {
	u.stopDockAnim()
	a := dockAnim{
		active:    true,
		toDock:    toDock,
		start:     time.Now(),
		fromPos:   point{x: u.x, y: u.y},
		toPos:     toPos,
		fromAlpha: u.alpha,
		toAlpha:   toAlpha,
	}
	if u.w == nil {
		u.dockAn = a // headless：状态到位即可（停靠本不会发生，防御）
		return
	}
	ch := make(chan struct{})
	a.stop = ch
	u.dockAn = a
	go func() {
		t := time.NewTicker(16 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				u.w.Invalidate() // 并发安全（gui.go post 侧同用）
			case <-ch:
				return
			case <-u.done:
				return
			}
		}
	}()
}

// stopDockAnim 终止动画（幂等；终值由调用方负责落位）。
func (u *UI) stopDockAnim() {
	if u.dockAn.stop != nil {
		close(u.dockAn.stop)
	}
	u.dockAn = dockAnim{}
}

// stepAnim 每帧推进停靠动画（frame 调，置于两遍 layout 之前；layout 被 headless 二次
// 调用，位置/alpha 前推只能每帧一次）。完成时收尾：召回侧清停靠记忆并写入磁盘。
func (u *UI) stepAnim() {
	a := &u.dockAn
	if !a.active {
		return
	}
	t := float64(time.Since(a.start)) / float64(dockDurMs*time.Millisecond)
	p := easeOutCubic(t)
	u.x = int32(lerpInt(int(a.fromPos.x), int(a.toPos.x), p))
	u.y = int32(lerpInt(int(a.fromPos.y), int(a.toPos.y), p))
	u.requestMove() // D55：帧内只记账，commitWinGeom 一拍提交
	if al := byte(lerpInt(int(a.fromAlpha), int(a.toAlpha), p)); al != u.alpha {
		u.alpha = al // D62：alpha 随下一帧 ULW 位图同拍提交
	}
	if t >= 1 {
		toDock := a.toDock
		u.stopDockAnim()
		if !toDock {
			// 召回完成：写入磁盘亮态贴齐位 + 未停靠（滑出侧在 startDock 已写入磁盘）。
			u.dockHint.Store(dockNoneInt)
			u.savePosRec("")
		}
	}
}

// restoreDock 位置记忆的停靠恢复（D50）：停靠位按当前工作区重算（存的 X/Y 忽略）；
// 外侧边判定失效（接缝/分辨率变化）→ 返回 false 落回普通恢复（贴边可见）。
// dp→px 比例由 platformWindowDPI 对主窗直查（D90；此刻 frameMetric 未就绪）。
func (u *UI) restoreDock(p posRec, rc rect) bool {
	hPx := rc.bottom - rc.top
	if hPx <= 0 {
		return false
	}
	px := u.restorePx(u.hwnd)
	bx := px(sideMarginDp)
	by := hPx - px(inputRowBandDp) + px(pillTopDp)
	bd := px(inputRowDp)
	anchor := image.Rect(int(bx), int(by), int(bx+bd), int(by+bd))
	pos := point{x: p.X, y: p.Y}
	center := anchorCenter(pos, anchor)
	work, ok := u.workArea(center)
	if !ok {
		return false
	}
	outL := !u.monitorAt(point{x: work.left - 2, y: center.y})
	outR := !u.monitorAt(point{x: work.right + 2, y: center.y})
	if (p.Docked == "left" && !outL) || (p.Docked == "right" && !outR) {
		return false
	}
	slide := dockSlidePos(pos, anchor, work, p.Docked, px(dockSliverDp))
	u.moveWindowTo(slide.x, slide.y)
	u.x, u.y = slide.x, slide.y
	u.alpha = dockAlpha // D62：随首帧 ULW 生效（restoreDock 在首帧前，无需单独下发）
	u.docked = true
	u.dockArm = false
	u.dockHint.Store(edgeCode(p.Docked))
	u.collapsed = true // 停靠只属于收起态（§15.1）
	return true
}
