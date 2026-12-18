package uigui

// halo_test.go 悬浮球三态光环（MA3c）：几何不越窗、呼吸时间线、真合成下的可见性与
// 色相、展开态共存、光环像素不触发收起态单击展开。

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

func setBallActivity(u *UI, state activityState) {
	ss := &statusSnapshot{ball: state, ballSession: "C1", sessions: map[conversation.ID]sessionStatus{}}
	u.activityStatus.Store(ss)
}

func TestHaloGeometryFitsWindowMargins(t *testing.T) {
	t.Parallel()
	size := image.Pt(winWidthDp, winHeightDp)
	logo := ballRect(size, dpId)
	for _, st := range []activityState{activityPending, activityRunning, activityUnread} {
		outer := haloOuterRect(logo, dpId, st)
		if outer.Min.X < 0 || outer.Min.Y < 0 || outer.Max.X > size.X || outer.Max.Y > size.Y {
			t.Fatalf("state %v 光环外接矩形越窗: %v (window %v)", st, outer, size)
		}
		if !logo.In(outer) || outer.Dx() <= logo.Dx() {
			t.Fatalf("state %v 未包住球: outer=%v logo=%v", st, outer, logo)
		}
		// 现有透明边距：左 16dp、下 16dp；外扩 8dp 后仍留 8dp。
		if outer.Min.X < 8 || size.Y-outer.Max.Y < 8 {
			t.Fatalf("state %v 光环吃掉透明边距: outer=%v", st, outer)
		}
	}
	if got := haloOuterRect(logo, dpId, activityIdle); got != logo {
		t.Fatalf("空闲态应无外环：outer=%v logo=%v", got, logo)
	}
}

func TestHaloBreathTimeline(t *testing.T) {
	t.Parallel()
	origin := time.Unix(1000, 0)
	// 待确认与待查看静止：无呼吸周期，相位与透明度不随时间变化。
	for _, st := range []activityState{activityPending, activityUnread} {
		if got := haloPeriod(st); got != 0 {
			t.Fatalf("state %v 应为静止，周期 = %v", st, got)
		}
		if p := haloPulse(st, origin, origin.Add(time.Second)); p != 0 {
			t.Fatalf("state %v 静止态相位 = %v, want 0", st, p)
		}
		r0, g0 := haloAlphas(st, 0)
		r1, g1 := haloAlphas(st, 1)
		if r0 != r1 || g0 != g1 {
			t.Fatalf("state %v 静止态透明度不应变化: (%v,%v)→(%v,%v)", st, r0, g0, r1, g1)
		}
		if r0 <= 0 {
			t.Fatalf("state %v 外环不可见", st)
		}
		if st == activityPending && g0 <= 0 {
			t.Fatal("待确认应带琥珀光晕")
		}
		if st == activityUnread && g0 != 0 {
			t.Fatalf("待查看不应带光晕: %v", g0)
		}
	}
	// 运行中：约 1.8s 呼吸，环与光晕透明度随相位增强且始终可见。
	if got := haloPeriod(activityRunning); got != 1800*time.Millisecond {
		t.Fatalf("运行中周期 = %v, want 1800ms", got)
	}
	if p := haloPulse(activityRunning, origin, origin); p > 1e-6 {
		t.Fatalf("起点相位 = %v, want 0", p)
	}
	if p := haloPulse(activityRunning, origin, origin.Add(haloRunningPeriod/2)); p < 0.999 {
		t.Fatalf("半周期相位 = %v, want ≈1", p)
	}
	if p := haloPulse(activityRunning, origin, origin.Add(haloRunningPeriod)); p > 1e-6 {
		t.Fatalf("整周期相位 = %v, want 0", p)
	}
	if p := haloPulse(activityRunning, time.Time{}, origin); p != 0 {
		t.Fatalf("无起点相位 = %v, want 0", p)
	}
	r0, g0 := haloAlphas(activityRunning, 0)
	r1, g1 := haloAlphas(activityRunning, 1)
	if r0 <= 0 || r1 <= r0 || r1 > 1 {
		t.Fatalf("运行中环透明度应随呼吸增强: %v→%v", r0, r1)
	}
	if g0 <= 0 || g1 <= g0 || g1 > 1 {
		t.Fatalf("运行中光晕透明度应随呼吸增强: %v→%v", g0, g1)
	}
}

func TestHaloReducedMotionStopsBreathing(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	fp := fakeOf(u)
	fp.ReduceMotionNow = true
	t0 := time.Unix(2500, 0)
	if u.stepHalo(t0, activityRunning) {
		t.Fatal("reduced-motion 下运行中光环不应唤帧")
	}
	if !u.halo.static {
		t.Fatal("应记下静止态")
	}
	// 偏好关闭后经刷新入口重新判定，恢复呼吸。
	fp.ReduceMotionNow = false
	u.refreshHaloMotion()
	if !u.stepHalo(t0, activityRunning) {
		t.Fatal("关闭 reduced-motion 后运行中光环应恢复唤帧")
	}
	if u.halo.static {
		t.Fatal("关闭 reduced-motion 后不应保持静止")
	}
}

func TestStepHaloResetsOriginOnStateChange(t *testing.T) {
	t.Parallel()
	var u UI
	t0 := time.Unix(2000, 0)
	if u.stepHalo(t0, activityPending) {
		t.Fatal("待确认静止态不应唤帧")
	}
	if u.halo.origin != t0 {
		t.Fatalf("首次活跃 origin = %v, want %v", u.halo.origin, t0)
	}
	t1 := t0.Add(time.Second)
	_ = u.stepHalo(t1, activityPending)
	if u.halo.origin != t0 {
		t.Fatal("同态不应重置呼吸起点")
	}
	if !u.stepHalo(t1, activityRunning) {
		t.Fatal("运行中态应唤帧")
	}
	if u.halo.origin != t1 {
		t.Fatal("态切换应重置呼吸起点")
	}
	if u.stepHalo(t1.Add(time.Second), activityIdle) {
		t.Fatal("空闲态不应继续唤帧")
	}
	if !u.halo.origin.IsZero() {
		t.Fatal("空闲态应清掉呼吸起点")
	}
}

func haloAnnulusPixels(c composed, cx, cy, r0, r1 float64) []color.RGBA {
	var out []color.RGBA
	for y := int(cy-r1) - 1; y <= int(cy+r1)+1; y++ {
		for x := int(cx-r1) - 1; x <= int(cx+r1)+1; x++ {
			if c.alphaAt(x, y) == 0 {
				continue
			}
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d >= r0 && d <= r1 {
				out = append(out, c.content.RGBAAt(x, y))
			}
		}
	}
	return out
}

func TestHaloVisibleOnlyWhenActive(t *testing.T) {
	t.Parallel()
	const w, h = winWidthDp, winHeightDp
	r := ballRect(image.Pt(w, h), dpId)
	cx := float64(r.Min.X+r.Max.X) / 2
	cy := float64(r.Min.Y+r.Max.Y) / 2
	ballR := float64(r.Dx()) / 2
	for _, tc := range []struct {
		st   activityState
		warm bool // 待确认用警示色（暖）；运行中/待查看用品牌蓝
	}{
		{activityPending, true},
		{activityRunning, false},
		{activityUnread, false},
	} {
		u := newFrameUI()
		u.collapsed = true
		setBallActivity(u, tc.st)
		c := composeFrame(t, u, w, h)
		if len(u.shapes) != 1 || u.shapes[0].outline != haloOuterRect(r, dpId, tc.st) {
			t.Fatalf("state %v 记号形状 = %+v, want 外接矩形 %v", tc.st, u.shapes, haloOuterRect(r, dpId, tc.st))
		}
		px := haloAnnulusPixels(c, cx, cy, ballR+0.5, ballR+4)
		if len(px) == 0 {
			t.Fatalf("state %v 球外光环区域在合成后全透明", tc.st)
		}
		match := 0
		for _, c := range px {
			if tc.warm {
				if int(c.R) > int(c.B)+20 {
					match++
				}
			} else if int(c.B) > int(c.R)+20 {
				match++
			}
		}
		if match == 0 {
			t.Fatalf("state %v 光环颜色不对（样例 %+v）", tc.st, px[0])
		}
		// 外接矩形以外必须保持透明（不得扩大命中面/吃边距）。
		if a := c.alphaAt(2, 2); a != 0 {
			t.Fatalf("state %v 窗外透明区 alpha = %d", tc.st, a)
		}
	}

	u := newFrameUI()
	u.collapsed = true
	setBallActivity(u, activityIdle)
	c := composeFrame(t, u, w, h)
	if len(u.shapes) != 1 || u.shapes[0].outline != r {
		t.Fatalf("空闲态形状 = %+v, want 球矩形 %v", u.shapes, r)
	}
	if px := haloAnnulusPixels(c, cx, cy, ballR+0.5, ballR+4); len(px) != 0 {
		t.Fatalf("空闲态球外出现 %d 个像素", len(px))
	}
}

func TestHaloCoexistsWithExpandedInputBar(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.m.add(blockAssistant, "展开态里光环也围绕 logo 球")
	u.collapsed = false
	setBallActivity(u, activityRunning)
	gtx, _ := frameGtx(input.Source{})
	u.layout(gtx)
	want := haloOuterRect(ballRect(image.Pt(winWidthDp, winHeightDp), dpId), dpId, activityRunning)
	found := false
	for _, s := range u.shapes {
		if s.outline == want && s.radius == want.Dx()/2 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("展开态未登记含光环的 logo 形状（want %v）", want)
	}
}

func TestHaloOutsideBallDoesNotExpandCollapsed(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.hwnd = 1
	u.x, u.y = 0, 0
	u.collapsed = true
	setBallActivity(u, activityPending)
	fp := fakeOf(u)
	var q input.Router
	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	frame()
	r := ballRect(image.Pt(winWidthDp, winHeightDp), dpId)
	cy := float32((r.Min.Y + r.Max.Y) / 2)
	haloPt := f32.Pt(float32(r.Min.X)-6, cy) // 球外、光环内
	fp.Cursor = platform.Point{X: int32(haloPt.X), Y: int32(haloPt.Y)}
	q.Queue(pointer.Event{Kind: pointer.Press, Position: haloPt, Buttons: pointer.ButtonPrimary, PointerID: 1})
	frame()
	q.Queue(pointer.Event{Kind: pointer.Release, Position: haloPt, PointerID: 1})
	frame()
	if !u.collapsed || u.expandAn.active {
		t.Fatal("点球外光环像素不应触发收起态展开")
	}
	// 点球本身仍照常展开。
	ballPt := f32.Pt(float32((r.Min.X+r.Max.X)/2), cy)
	fp.Cursor = platform.Point{X: int32(ballPt.X), Y: int32(ballPt.Y)}
	q.Queue(pointer.Event{Kind: pointer.Press, Position: ballPt, Buttons: pointer.ButtonPrimary, PointerID: 2})
	frame()
	q.Queue(pointer.Event{Kind: pointer.Release, Position: ballPt, PointerID: 2})
	frame()
	if u.collapsed {
		t.Fatal("点球中心仍应展开")
	}
}
