package uigui

// halo.go 悬浮球外沿的三态光环（MA3c，几何收紧到贴球）：待确认 = 警示色实环 + 静止
// 琥珀光晕，运行中 = 品牌色实环 + 1.8s 呼吸光晕，待查看 = 品牌色虚线环（静止），空闲 = 不画。
//
// 环与光晕都贴紧 logo 球：2dp 实环内沿直接落在球缘（不留空隙，略压球缘由 logo 盖住），
// 外侧再 2dp 径向淡出（球外最多 4dp）；光晕只在这圈淡出带里，不再向外铺开。不改变球径、
// 停靠锚点与几何，并只在现有透明边距内绘制。与输入栏展开态共存：它围绕的始终是同一颗
// logo 球。运行中动画由主窗 layout 里的定时唤帧推进；静止态与空闲态不排下一帧。
// 系统 reduced-motion 下呼吸也停止。

import (
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

const (
	haloFrameInterval = 33 * time.Millisecond
	haloRunningPeriod = 1800 * time.Millisecond

	haloOuterPadDp    unit.Dp = 4   // 球外沿之外的透明边距（全部光环落在这 4dp 内）
	haloRingCenterDp  unit.Dp = 1   // 环心离球外沿 1dp：2dp 描边内沿贴球缘（无空隙）
	haloRingWidthDp   unit.Dp = 2   // 实环描边
	haloUnreadWidthDp unit.Dp = 1.5 // 待查看虚线/空心环描边略细
	haloGlowMaxAlpha          = 0.45
	// haloGlowRatio 光晕起点在球缘到外沿之间的比例：外沿 4dp 的 37.5% = 球缘外 1.5dp，
	// 即从环描边下起、在环外沿（2dp）到 4dp 之间淡到 0（2dp 淡出带）。
	haloGlowRatio = 0.375
)

// haloKey 光晕贴图缓存键：状态、颜色、纹理直径与球径任一变化都要重建。
type haloKey struct {
	state activityState
	rgb   [3]uint8
	d     int
	ball  int
}

// haloAnim 光环帧态（仅事件循环 goroutine 读写；贴图缓存同一生命周期）。
type haloAnim struct {
	state  activityState
	origin time.Time
	static bool // 系统 reduced-motion：停止呼吸，只画静止环与光晕
	tex    *image.RGBA
	texKey haloKey
}

// haloColor 三态光环颜色：两套主题都取各自已有的语义色（待确认 = 警示/提示色，
// 运行中/待查看 = 品牌色），不新增独立色值。
func haloColor(state activityState) color.NRGBA {
	switch state {
	case activityPending:
		return tok().textNotice
	case activityRunning, activityUnread:
		return tok().brandColor
	default:
		return color.NRGBA{}
	}
}

// haloPeriod 各态呼吸周期：只有运行中呼吸，待确认与待查看静止。
func haloPeriod(state activityState) time.Duration {
	if state == activityRunning {
		return haloRunningPeriod
	}
	return 0
}

// haloPulse 0..1 呼吸相位（cos 起落）；origin 为零值（无帧循环的测试）视为相位 0。
func haloPulse(state activityState, origin, now time.Time) float64 {
	period := haloPeriod(state)
	if period <= 0 || origin.IsZero() {
		return 0
	}
	d := now.Sub(origin) % period
	if d < 0 {
		d += period
	}
	return 0.5 - 0.5*math.Cos(2*math.Pi*float64(d)/float64(period))
}

// haloAlphas 由呼吸相位派生环与光晕的不透明度：任何相位下都保持可见，呼吸只改变强弱。
func haloAlphas(state activityState, pulse float64) (ring, glow float64) {
	if pulse < 0 {
		pulse = 0
	} else if pulse > 1 {
		pulse = 1
	}
	switch state {
	case activityPending:
		return 0.88, 0.72
	case activityRunning:
		return 0.55 + 0.35*pulse, 0.35 + 0.45*pulse
	case activityUnread:
		return 0.62, 0
	default:
		return 0, 0
	}
}

// stepHalo 推进光环状态（layout 前调用）；返回是否需要继续唤帧（只有非 reduced-motion
// 的运行中态需要）。
func (u *UI) stepHalo(now time.Time, state activityState) bool {
	if u.halo.state != state {
		u.halo.state = state
		u.halo.origin = now
		u.halo.static = false
		if state == activityIdle {
			u.halo.origin = time.Time{}
		} else if u.plat != nil {
			u.halo.static = u.plat.ReduceMotion()
		}
	}
	return state == activityRunning && !u.halo.static
}

// refreshHaloMotion 系统动效偏好变化后调用：让下一帧 stepHalo 按新偏好重新判定呼吸。
func (u *UI) refreshHaloMotion() {
	u.halo.state = activityIdle
	u.halo.origin = time.Time{}
}

// haloOuterRect 光环外接矩形：球矩形向外扩 haloOuterPadDp；空闲态只返回球矩形。
func haloOuterRect(logo image.Rectangle, dp func(unit.Dp) int, state activityState) image.Rectangle {
	if state == activityIdle {
		return logo
	}
	pad := dp(haloOuterPadDp)
	return logo.Inset(-pad)
}

// drawBallHalo 在 logo 周围画当前三态光环，返回应登记的合成形状矩形（含球与光环；
// 空闲态即球本身）。绘制本身不改球径与位置，也不登记 pointer 事件；hit 手势仍由
// 调用方的 ballRect/logo 矩形门控。
func (u *UI) drawBallHalo(gtx layout.Context, logo image.Rectangle) image.Rectangle {
	state := u.sessionActivity().ball
	outer := haloOuterRect(logo, gtx.Dp, state)
	if state == activityIdle || logo.Dx() <= 0 {
		return outer
	}
	cx := float32(logo.Min.X) + float32(logo.Dx())/2
	cy := float32(logo.Min.Y) + float32(logo.Dy())/2
	pulse := 0.0
	if state == activityRunning && !u.halo.static {
		pulse = haloPulse(state, u.halo.origin, gtx.Now)
	}
	ringA, glowA := haloAlphas(state, pulse)
	col := haloColor(state)

	if glowA > 0.01 {
		if tex := u.haloGlowTexture(state, col, outer.Dx(), logo.Dx()); tex != nil {
			opacity := paint.PushOpacity(gtx.Ops, float32(glowA))
			off := op.Offset(outer.Min).Push(gtx.Ops)
			paint.NewImageOp(tex).Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
			off.Pop()
			opacity.Pop()
		}
	}

	ringR := float32(logo.Dx())/2 + float32(gtx.Dp(haloRingCenterDp))
	rc := col
	rc.A = uint8(math.Round(math.Max(0, math.Min(1, ringA)) * 255))
	if state == activityUnread {
		w := float32(gtx.Dp(haloUnreadWidthDp))
		if w < 1 {
			w = 1
		}
		drawDashedRing(gtx, cx, cy, ringR, w, rc, 6)
	} else {
		w := float32(gtx.Dp(haloRingWidthDp))
		if w < 1 {
			w = 1
		}
		r := int(math.Round(float64(ringR)))
		box := image.Rect(int(math.Round(float64(cx)))-r, int(math.Round(float64(cy)))-r,
			int(math.Round(float64(cx)))+r, int(math.Round(float64(cy)))+r)
		paint.FillShape(gtx.Ops, rc,
			clip.Stroke{Path: clip.UniformRRect(box, r).Path(gtx.Ops), Width: w}.Op())
	}
	return outer
}

// haloGlowTexture 生成并缓存当前状态/主题/像素尺寸下的径向光晕贴图（预乘 RGBA）。
// 光晕从球缘外 1.5dp 起向外二次衰减到透明（环外沿到 4dp 之间是 2dp 淡出带），
// 落在 haloOuterPadDp 内，不覆盖球体。
func (u *UI) haloGlowTexture(state activityState, col color.NRGBA, outerD, ballD int) *image.RGBA {
	if outerD <= 0 || ballD <= 0 || outerD <= ballD {
		return nil
	}
	key := haloKey{state: state, rgb: [3]uint8{col.R, col.G, col.B}, d: outerD, ball: ballD}
	if u.halo.tex != nil && u.halo.texKey == key && u.halo.tex.Bounds().Dx() == outerD {
		return u.halo.tex
	}
	img := image.NewRGBA(image.Rect(0, 0, outerD, outerD))
	ballR := float64(ballD) / 2
	outerR := float64(outerD) / 2
	// 光晕从环描边下起算（环描边盖住起点），向外平滑衰减到 0；环外只剩 2dp 淡出带。
	start := ballR + (outerR-ballR)*haloGlowRatio
	maxA := haloGlowMaxAlpha
	for y := 0; y < outerD; y++ {
		dy := float64(y) + 0.5 - float64(outerD)/2
		for x := 0; x < outerD; x++ {
			dx := float64(x) + 0.5 - float64(outerD)/2
			dist := math.Hypot(dx, dy)
			if dist <= start || dist >= outerR {
				continue
			}
			t := (dist - start) / (outerR - start)
			fall := (1 - t) * (1 - t)
			a := uint8(math.Round(maxA * fall * 255))
			if a == 0 {
				continue
			}
			af := uint32(a)
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(uint32(col.R) * af / 255),
				G: uint8(uint32(col.G) * af / 255),
				B: uint8(uint32(col.B) * af / 255),
				A: a,
			})
		}
	}
	u.halo.tex = img
	u.halo.texKey = key
	return img
}

// drawDashedRing 虚线/空心圆环（待查看态的状态环）：n 段圆弧等距留缝，整体按当前
// 透明度绘制。
func drawDashedRing(gtx layout.Context, cx, cy, r, width float32, col color.NRGBA, dashes int) {
	if dashes < 1 {
		dashes = 1
	}
	const steps = 5
	span := float32(2*math.Pi) / float32(dashes)
	on := span * 0.62
	var p clip.Path
	p.Begin(gtx.Ops)
	for i := 0; i < dashes; i++ {
		a0 := float32(i) * span
		for j := 0; j <= steps; j++ {
			a := a0 + on*float32(j)/float32(steps)
			pt := f32.Pt(cx+r*float32(math.Cos(float64(a))), cy+r*float32(math.Sin(float64(a))))
			if j == 0 {
				p.MoveTo(pt)
			} else {
				p.LineTo(pt)
			}
		}
	}
	paint.FillShape(gtx.Ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}
