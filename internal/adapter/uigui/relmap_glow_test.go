package uigui

// 树编辑光晕（§5.6.2）测试：色相沿周长连续流动、内缘环形采样闭合、淡入淡出时间线，
// 以及编辑态整帧能画出来（不出边界错）。

import (
	"image/color"
	"math"
	"testing"
	"time"

	"gioui.org/io/input"
)

// TestGlowColorFlowsAndWraps 色相随周长连续、随 flow 顺时针偏移，整圈闭合；四色都出现。
func TestGlowColorFlowsAndWraps(t *testing.T) {
	t.Parallel()
	a0 := relGlowColorAt(0, 0.0, 0.0, 1, false)
	a1 := relGlowColorAt(0, 0.25, 0.0, 1, false)
	if a0 == a1 {
		t.Fatal("flow 改变后颜色应随之变化")
	}
	// 周期闭合：flow=1 与 flow=0 在同一周长位置颜色一致（±1 舍入）。
	c0 := relGlowColorAt(0.23, 0.0, 0.3, 1, false)
	c1 := relGlowColorAt(0.23, 1.0, 0.3, 1, false)
	if absDiff(c0.R, c1.R) > 1 || absDiff(c0.G, c1.G) > 1 || absDiff(c0.B, c1.B) > 1 {
		t.Fatalf("flow 周期不闭合: %v vs %v", c0, c1)
	}
	// 沿周长均匀采样，至少能看到紫/蓝/青/金四个不同主色（RGB 通道分布不单一）。
	seen := map[color.NRGBA]bool{}
	minR, maxR := 255, 0
	for i := 0; i < 64; i++ {
		c := relGlowColorAt(float64(i)/64, 0, 0, 1, false)
		seen[c] = true
		if int(c.R) < minR {
			minR = int(c.R)
		}
		if int(c.R) > maxR {
			maxR = int(c.R)
		}
	}
	if len(seen) < 32 {
		t.Fatalf("沿周长颜色变化不足：只有 %d 种", len(seen))
	}
	if maxR-minR < 70 {
		t.Fatalf("四色变化幅度太小：R 范围 %d..%d", minR, maxR)
	}
	// 亮弧随 shimmer 移动：同一位置在两相位下亮度不同。
	d0 := relGlowColorAt(0.12, 0, 0.0, 1, false)
	d1 := relGlowColorAt(0.12, 0, 0.5, 1, false)
	if d0 == d1 {
		t.Fatal("亮弧不应固定在原位")
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// TestGlowRRectPoint 光晕距离场与周长参数：四边中点参数各占 1/4 圈，圆角外为负距离，
// 顶边左半段接在周长末尾（顺时针从顶边中点起算）。
func TestGlowRRectPoint(t *testing.T) {
	t.Parallel()
	const W, H, R = 400.0, 300.0, 10.0
	cases := []struct {
		name string
		x, y float64
		t    float64
	}{
		{"顶边中点", W / 2, 0, 0},
		{"右边中点", W, H / 2, 0.25},
		{"底边中点", W / 2, H, 0.5},
		{"左边中点", 0, H / 2, 0.75},
	}
	for _, c := range cases {
		d, got := relGlowRRectPoint(W, H, R, c.x, c.y)
		if math.Abs(d) > 0.6 {
			t.Fatalf("%s 距离 = %.3f, want≈0", c.name, d)
		}
		if math.Abs(got-c.t) > 0.01 {
			t.Fatalf("%s 周长参数 = %.3f, want≈%.2f", c.name, got, c.t)
		}
	}
	// 圆角外（面板矩形角点）距离应为负，圆角内的点距离为正。
	if d, _ := relGlowRRectPoint(W, H, R, 1, 1); d >= 0 {
		t.Fatalf("圆角外距离 = %.2f, 应 < 0", d)
	}
	if d, _ := relGlowRRectPoint(W, H, R, W-1, 1); d >= 0 {
		t.Fatalf("右上角外距离 = %.2f, 应 < 0", d)
	}
	if d, _ := relGlowRRectPoint(W, H, R, W-20, 20); d <= 0 {
		t.Fatalf("圆角内应为正距离, got %.2f", d)
	}
	// 顶边左半段接近 1（最后一圈回到顶边中点）。
	if _, got := relGlowRRectPoint(W, H, R, W/4, 0); got < 0.8 || got > 1 {
		t.Fatalf("顶边左半段参数 = %.3f, 应在 0.8..1", got)
	}
}

// TestGlowTextureSmoothAndFitted 贴图径向连续衰减、圆角外透明、预乘 alpha 合法，流动会换色。
func TestGlowTextureSmoothAndFitted(t *testing.T) {
	t.Parallel()
	const W, H = 400, 300
	g := newRelGraph()
	img := g.glowTexture(W, H, 1, 0, 0.5, relGlowRest, false)
	if img.Bounds().Dx() != W || img.Bounds().Dy() != H {
		t.Fatalf("小面板应保持 1:1 贴图，得到 %v", img.Bounds().Size())
	}
	alphaAt := func(x, y int) int {
		return int(img.Pix[y*img.Stride+x*4+3])
	}
	// 顶边中点向内的亮度：亮芯在 1dp 左右最高，之后平滑单调下降，最外深度外归零。
	core := alphaAt(W/2, 1)
	if core < 90 {
		t.Fatalf("亮芯 alpha = %d, 太低", core)
	}
	prev := core
	for _, depth := range []int{3, 6, 10, 15, 20, 23} {
		a := alphaAt(W/2, depth)
		if a > prev+6 {
			t.Fatalf("深度 %d 亮度回升: %d > %d", depth, a, prev)
		}
		prev = a
	}
	if a := alphaAt(W/2, 28); a != 0 {
		t.Fatalf("超过最大光晕深度后 alpha = %d, want 0", a)
	}
	// 圆角之外透明（面板矩形角点不属于圆角矩形）；面板中心也透明。
	if a := alphaAt(0, 0); a != 0 {
		t.Fatalf("圆角外 alpha = %d, want 0", a)
	}
	if a := alphaAt(W/2, H/2); a != 0 {
		t.Fatalf("面板中心 alpha = %d, want 0", a)
	}
	// 四边都有光晕，且 image.RGBA 满足预乘（RGB ≤ A）。
	for _, p := range [][2]int{{W / 2, 2}, {W - 3, H / 2}, {W / 2, H - 3}, {2, H / 2}} {
		o := p[1]*img.Stride + p[0]*4
		r, gr, b, a := img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3]
		if a == 0 {
			t.Fatalf("边 %v 无光晕", p)
		}
		if r > a || gr > a || b > a {
			t.Fatalf("像素 %v 未预乘: %d,%d,%d / a=%d", p, r, gr, b, a)
		}
	}
	// 流动改变相位 → 同一像素颜色改变。
	r0 := img.Pix[(H/2)*img.Stride+(W-2)*4 : (H/2)*img.Stride+(W-2)*4+3]
	before := [3]byte{r0[0], r0[1], r0[2]}
	g.glowTexture(W, H, 1, 0.25, 0.5, relGlowRest, false)
	r1 := img.Pix[(H/2)*img.Stride+(W-2)*4 : (H/2)*img.Stride+(W-2)*4+3]
	if before == [3]byte{r1[0], r1[1], r1[2]} {
		t.Fatal("flow 变化后同一边缘像素颜色应改变")
	}
}

// TestGlowTextureScalesAndReuses 大面板按上限缩小贴图并复用同一缓冲（重绘前清透明）。
func TestGlowTextureScalesAndReuses(t *testing.T) {
	t.Parallel()
	g := newRelGraph()
	img1 := g.glowTexture(1200, 900, 1, 0, 0.2, relGlowRest, false)
	tw, th := img1.Bounds().Dx(), img1.Bounds().Dy()
	if tw > relGlowTexW || th > relGlowTexH {
		t.Fatalf("贴图未按上限缩小: %dx%d", tw, th)
	}
	if tw <= 0 || th <= 0 {
		t.Fatalf("贴图尺寸非法: %dx%d", tw, th)
	}
	// 人为污染一个内部像素，再画一帧同尺寸：应复用缓冲且把中部清回透明。
	mid := (th/2)*img1.Stride + (tw/2)*4
	img1.Pix[mid] = 255
	img1.Pix[mid+3] = 255
	img2 := g.glowTexture(1200, 900, 1, 0.1, 0.2, relGlowRest, false)
	if img2 != img1 {
		t.Fatal("同尺寸应复用同一贴图缓冲")
	}
	if img2.Pix[mid] != 0 || img2.Pix[mid+3] != 0 {
		t.Fatalf("复用前未清透明: RGBA=%d,%d", img2.Pix[mid], img2.Pix[mid+3])
	}
}

// TestGlowTimeline 进入淡入到 rest 并持续流动；退出淡出到 0 后停帧。
func TestGlowTimeline(t *testing.T) {
	t.Parallel()
	g := newRelGraph()
	ms := time.Millisecond
	t0 := time.Now()
	if !g.stepGlow(t0, true) {
		t.Fatal("进入首帧应续帧")
	}
	g.stepGlow(t0.Add(120*ms), true)
	if v := g.glow.alpha.v; v <= 0 || v >= relGlowRest {
		t.Fatalf("120ms 时亮度 = %v，应在淡入中途", v)
	}
	g.stepGlow(t0.Add(240*ms), true)
	if math.Abs(g.glow.alpha.v-relGlowRest) > 1e-9 {
		t.Fatalf("240ms 后亮度 = %v, want %v", g.glow.alpha.v, relGlowRest)
	}
	if !g.stepGlow(t0.Add(5*time.Second), true) {
		t.Fatal("编辑态期间应持续流动（每帧续帧）")
	}
	// 中途退出：从当前亮度接着淡，不跳变。
	g.stepGlow(t0.Add(6*time.Second), false)
	if math.Abs(g.glow.alpha.v-relGlowRest) > 1e-9 {
		t.Fatalf("退出首帧亮度 = %v, want %v", g.glow.alpha.v, relGlowRest)
	}
	g.stepGlow(t0.Add(6*time.Second+120*ms), false)
	if g.glow.alpha.v <= 0 || g.glow.alpha.v >= relGlowRest {
		t.Fatalf("退出中途亮度 = %v", g.glow.alpha.v)
	}
	g.stepGlow(t0.Add(7*time.Second), false)
	if g.glow.alpha.v != 0 {
		t.Fatalf("退出后亮度 = %v, want 0", g.glow.alpha.v)
	}
	if g.stepGlow(t0.Add(8*time.Second), false) {
		t.Fatal("退出落定后不该再续帧")
	}
}

// TestGlowMidFlightReversal 淡入中途退出：保持当前亮度继续淡出。
func TestGlowMidFlightReversal(t *testing.T) {
	t.Parallel()
	g := newRelGraph()
	ms := time.Millisecond
	t0 := time.Now()
	g.stepGlow(t0, true)
	g.stepGlow(t0.Add(100*ms), true)
	lit := g.glow.alpha.v
	g.stepGlow(t0.Add(110*ms), false)
	if g.glow.alpha.v != lit {
		t.Fatalf("反向首帧亮度 = %v, want 保持 %v", g.glow.alpha.v, lit)
	}
	g.stepGlow(t0.Add(400*ms), false)
	if g.glow.alpha.v != 0 {
		t.Fatalf("淡出后亮度 = %v, want 0", g.glow.alpha.v)
	}
}

// TestGlowDrawsInEditMode 编辑态整帧能画出来（多层环带 + 圆角裁剪不越界），且退出后归零。
func TestGlowDrawsInEditMode(t *testing.T) {
	t.Parallel()
	tree := &fakeRelTree{g: relFixtureGraph(), editOn: true}
	u := newHistUI(tree, fakeLister(nil))
	st := newHistoryState(u)
	q := new(input.Router)
	st.graph.glow.alpha.v = relGlowRest
	st.graph.glow.origin = time.Now()
	histFrameFor(q, u, st)
	if st.graph.glow.alpha.v <= 0 {
		t.Fatal("编辑态光晕亮度应为正")
	}
	tree.editOn = false
	st.graph.glow.alpha.v = 0
	histFrameFor(q, u, st)
	if st.graph.glow.alpha.v != 0 {
		t.Fatalf("非编辑态亮度 = %v, want 0", st.graph.glow.alpha.v)
	}
	if len(st.vis.nodes) == 0 {
		t.Fatal("夹具树为空")
	}
}
