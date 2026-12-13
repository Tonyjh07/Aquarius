package uigui

// 多显示器夹取（跨屏拖动的回归钉）：旧规则「锚点整体落在最近那一台屏内」在拖动时
// 把锚点中心永远钉在原屏里——center 最大只能到 work 边上（clampAnchor 夹住锚点边缘后，
// 中心必然还在屏内），work 于是永不换成另一台屏，窗口因此跨不过接缝。判据改成
// 「锚点整体落在所有显示器工作区的并集内」后，锚点跨接缝时不再被拉回。

import (
	"image"
	"testing"

	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
)

// twoSideBySide 并排双屏（1920×1080 各一）与上下双屏（1920×1080 各一）。
func twoSideBySide() []platform.Rect {
	return []platform.Rect{
		{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		{Left: 1920, Top: 0, Right: 3840, Bottom: 1080},
	}
}

func twoStacked() []platform.Rect {
	return []platform.Rect{
		{Left: 0, Top: 0, Right: 1920, Bottom: 1080},
		{Left: 0, Top: 1080, Right: 1920, Bottom: 2160},
	}
}

// expandedUI 展开态 760×575 的 headless UI（锚点 = 输入栏包围盒，D52）。
func expandedUI(t *testing.T, works []platform.Rect) (*UI, *fakePlat) {
	t.Helper()
	u := newHeadless(t, Options{})
	fp := fakeOf(u)
	fp.Works = works
	u.frameSize = image.Pt(760, 575)
	u.frameMetric = unit.Metric{PxPerDp: 1, PxPerSp: 1}
	u.collapsed = false
	return u, fp
}

// dragBy 从 pos 起按每步 step 拖动（模拟逐帧 Drag 事件），返回每一步的落点。
func dragBy(u *UI, fp *fakePlat, from point, dx, dy, steps int32) []point {
	u.dragging = true
	u.dragWin0 = from
	u.dragCur0 = point{}
	u.x, u.y = from.x, from.y
	var out []point
	for i := int32(1); i <= steps; i++ {
		fp.Cursor = platform.Point{X: dx * i, Y: dy * i}
		u.moveDrag()
		out = append(out, point{x: u.x, y: u.y})
	}
	return out
}

// TestDragCrossesHorizontalMonitors 并排双屏：窗口从 A 逐帧拖进 B，每一步都必须
// 跟着光标走（旧规则会在 A 右缘钉死，center 永远出不了 A）。
func TestDragCrossesHorizontalMonitors(t *testing.T) {
	t.Parallel()
	u, fp := expandedUI(t, twoSideBySide())
	const start = 1000
	got := dragBy(u, fp, point{x: start, y: 300}, 100, 0, 11)
	for i, p := range got {
		if want := start + int32(i+1)*100; p.x != want {
			t.Fatalf("第 %d 步窗口 x=%d, want %d（跨屏被夹回）", i+1, p.x, want)
		}
	}
	// 终点整块在 B（2000+760 < 3840）。
	if last := got[len(got)-1].x; last != 2100 {
		t.Fatalf("终点 x=%d, want 2100", last)
	}
}

// TestDragCrossesVerticalMonitors 上下双屏同理：锚点在窗口底部，向下拖必须能进下屏。
func TestDragCrossesVerticalMonitors(t *testing.T) {
	t.Parallel()
	u, fp := expandedUI(t, twoStacked())
	const start = 100
	got := dragBy(u, fp, point{x: 400, y: start}, 0, 100, 8)
	for i, p := range got {
		if want := start + int32(i+1)*100; p.y != want {
			t.Fatalf("第 %d 步窗口 y=%d, want %d（跨屏被夹回）", i+1, p.y, want)
		}
	}
}

// TestDragStillClampedOutsideDesktop 拖到所有显示器之外仍要夹回最近屏（「不出桌面」
// 这条规则没被放宽掉）。锚点 744 宽，右夹后贴到 B 的右缘。
func TestDragStillClampedOutsideDesktop(t *testing.T) {
	t.Parallel()
	u, _ := expandedUI(t, twoSideBySide())
	got, _ := u.clampPos(5000, 300)
	if got == 5000 {
		t.Fatal("夹取未生效：整块锚点已滑出桌面")
	}
	if want := int32(3840 - 744); got != want {
		t.Fatalf("整块出桌面应夹到右缘 x=%d, want %d", got, want)
	}
}

// TestClampPosSingleMonitorUnchanged 单屏口径逐字不变：越界即夹回贴缘（既有 D50
// 行为，TestExpandedClampRowEdge 锁的是同一件事，这里从多屏入口再确认一遍并集退化）。
func TestClampPosSingleMonitorUnchanged(t *testing.T) {
	t.Parallel()
	u, _ := expandedUI(t, nil) // Works 为空 = 单屏（走 Work/WorkOK）
	margin := int32(dpId(sideMarginDp))
	if x, _ := u.clampPos(-margin-24, 628); x != -margin {
		t.Fatalf("单屏过左应夹回贴缘 x=%d, want %d", x, -margin)
	}
}

// TestRectsCover 并集覆盖判定：跨接缝、整块在内、整块在外、越出上沿（错位布局的空白）。
func TestRectsCover(t *testing.T) {
	t.Parallel()
	works := []rect{
		{left: 0, top: 0, right: 1920, bottom: 1080},
		{left: 1920, top: 0, right: 3840, bottom: 1080},
	}
	cases := []struct {
		name string
		r    image.Rectangle
		want bool
	}{
		{"整块在左屏", image.Rect(10, 10, 700, 500), true},
		{"整块在右屏", image.Rect(2000, 10, 2800, 500), true},
		{"跨接缝", image.Rect(1800, 500, 2400, 560), true},
		{"越右屏", image.Rect(3700, 500, 3900, 560), false},
		{"接缝上下错位的空白", image.Rect(1900, 900, 2000, 1200), false},
		{"跨屏且越下沿", image.Rect(1800, 1000, 2000, 1200), false},
	}
	for _, c := range cases {
		if got := rectsCover(c.r, works); got != c.want {
			t.Fatalf("%s：rectsCover(%v) = %v, want %v", c.name, c.r, got, c.want)
		}
	}
	// 空矩形恒被覆盖（无面积 = 没有露出桌面的部分）。
	if !rectsCover(image.Rectangle{}, works) {
		t.Fatal("空矩形应视为覆盖")
	}
}

// TestSubtractRect 矩形差：不相交原样、内含为空、部分相交最多四块且面积守恒。
func TestSubtractRect(t *testing.T) {
	t.Parallel()
	a := image.Rect(0, 0, 100, 100)
	if got := subtractRect(a, image.Rect(200, 200, 300, 300)); len(got) != 1 || got[0] != a {
		t.Fatalf("不相交应原样返回，got %v", got)
	}
	if got := subtractRect(a, image.Rect(-10, -10, 110, 110)); len(got) != 0 {
		t.Fatalf("被包含应为空，got %v", got)
	}
	if got := subtractRect(a, image.Rect(50, -10, 60, 110)); len(got) != 2 {
		t.Fatalf("竖切应得两块，got %v", got)
	}
	// 左上角挖一块：上/左/下/右四块中的三块（角上挖漏只切出三块）。
	got := subtractRect(a, image.Rect(0, 0, 40, 40))
	var area int
	for _, r := range got {
		area += r.Dx() * r.Dy()
	}
	if area != 100*100-40*40 {
		t.Fatalf("挖角后面积 %d, want %d（%v）", area, 100*100-40*40, got)
	}
	for _, r := range got {
		if r != r.Canon() {
			t.Fatalf("差集块必须规范（Min ≤ Max）：%v", r)
		}
	}
}
