package uigui

// relmap_glow.go 树编辑模式的**彩色流动光晕边缘**（§5.6.2）：
// 右图面板内缘一圈连续循环的四色色相，沿周长缓慢顺时针流动，并有一条柔和亮弧循环扫过。
// 贴边布置细亮芯，向内约 24dp 平滑衰减。
//
// 绘制不走「多层描边 + 逐段四边形」：那条路在圆角处会出现一圈圈错位的斜线，直边也会因
// 72 段采样露出等距色带。这里按圆角矩形距离场和周长参数光栅出一张低分辨率 RGBA 贴图，
// 再双线性放大铺满面板，边缘和转角都是一条连续的软边。
//
// 进入 240ms 淡入、退出 160ms 淡出；编辑态持续流动（窗口不可见时由 Gio 停止帧）。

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
)

// 光晕呈现参数：圆角、淡入淡出时长、基础亮度、流动周期、径向衰减档位与贴图分辨率上限
// （§7 可调）。
const (
	relGlowRound   = 10.0 // 面板内缘圆角（dp）
	relGlowIn      = 240  // 进入淡入时长（ms）
	relGlowFade    = 160  // 退出淡出时长（ms）
	relGlowRest    = 0.82 // 编辑态基础亮度
	relGlowFlowMs  = 9000 // 四色色相绕整圈一周的周期（ms）
	relGlowShimmer = 4200 // 亮弧绕整圈一周的周期（ms）

	// 向内径向衰减：贴边细亮芯 + 中段柔光 + 外侧薄雾，三段指数/高斯叠加成连续软边。
	relGlowCoreDp    = 0.9  // 亮芯中心深度（dp）
	relGlowCoreSigma = 0.8  // 亮芯宽度（dp）
	relGlowCoreA     = 0.52 // 亮芯峰值 alpha
	relGlowHaloA     = 0.18 // 中段柔光峰值 alpha
	relGlowHaloTau   = 7.0  // 中段衰减长度（dp）
	relGlowHazeA     = 0.035
	relGlowHazeTau   = 10.5
	relGlowDepth     = 24.0 // 光晕最大可见深度（dp），最外 4dp 平滑收束到 0

	// 光晕贴图目标上限（像素）：光晕是低频软边，缩小后双线性放大足够平滑，同时把每帧
	// CPU 光栅面积限制在约 17 万像素以内。
	relGlowTexW = 480
	relGlowTexH = 360

	// relGlowLightGain 浅色主题的 alpha 增益：白底需要更高不透明度才看得见光晕。
	relGlowLightGain = 1.25
)

// 四色循环色相（紫 → 蓝 → 青 → 金 → 紫），不再绑定到四条边。
var relGlowHues = [4]color.NRGBA{
	{R: 0x8B, G: 0x5C, B: 0xF6, A: 0xFF}, // 紫
	{R: 0x3B, G: 0x82, B: 0xF6, A: 0xFF}, // 蓝
	{R: 0x1F, G: 0xB5, B: 0xB0, A: 0xFF}, // 青
	{R: 0xD9, G: 0x9A, B: 0x2B, A: 0xFF}, // 金
}

// glowState 光晕动画帧态（仅历史窗 goroutine 读写）。
type glowState struct {
	on     bool        // 目标态（= 内核的模式状态；翻转时起淡入/淡出）
	alpha  relTween    // 整体亮度 0..relGlowRest
	origin time.Time   // 首次进入的墙钟起点（流动相位基准）
	tex    *image.RGBA // 复用的低分辨率光晕贴图（尺寸变化时重建）
}

// stepGlow 推进光晕时间线，返回本帧是否还要续帧。
// 编辑态期间始终返回 true（色相与亮弧持续流动）；退出后淡出完成即停。
func (g *relGraph) stepGlow(now time.Time, on bool) bool {
	gl := &g.glow
	if on != gl.on {
		gl.on = on
		if on {
			if gl.origin.IsZero() {
				gl.origin = now
			}
			gl.alpha.retarget(now, relGlowRest, relGlowIn, relEaseOutCubic)
		} else {
			gl.alpha.retarget(now, 0, relGlowFade, inSine)
		}
	}
	gl.alpha.at(now)
	return gl.on || gl.alpha.active()
}

// drawGlow 光晕单帧：光栅贴图并按面板尺寸双线性铺开，外缘按圆角矩形裁剪。
func (g *relGraph) drawGlow(gtx layout.Context) {
	level := g.glow.alpha.v
	if level <= 0.002 || g.viewW <= 0 || g.viewH <= 0 {
		return
	}
	W, H := int(math.Round(g.viewW)), int(math.Round(g.viewH))
	if W <= 0 || H <= 0 {
		return
	}
	light := !paperOf().dark
	flow, shimmer := 0.0, 0.0
	if !g.glow.origin.IsZero() {
		el := float64(gtx.Now.Sub(g.glow.origin)) / float64(time.Millisecond)
		flow = el / relGlowFlowMs
		shimmer = el / relGlowShimmer
		flow -= math.Floor(flow)
		shimmer -= math.Floor(shimmer)
	}
	dpx := g.dpx
	if dpx <= 0 {
		dpx = 1
	}
	img := g.glowTexture(W, H, dpx, flow, shimmer, level, light)
	if img == nil {
		return
	}
	round := int(math.Round(relGlowRound * dpx))
	defer clip.UniformRRect(image.Rect(0, 0, W, H), round).Push(gtx.Ops).Pop()
	tw, th := img.Bounds().Dx(), img.Bounds().Dy()
	sx := float32(W) / float32(tw)
	sy := float32(H) / float32(th)
	defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(sx, sy))).Push(gtx.Ops).Pop()
	paint.NewImageOp(img).Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// glowTexture 生成/复用当前帧的光晕贴图。W/H 是面板像素尺寸；dpx 是每 dp 的像素数。
func (g *relGraph) glowTexture(W, H int, dpx, flow, shimmer, level float64, light bool) *image.RGBA {
	tw, th := relGlowTexSize(W, H)
	img := g.glow.tex
	if img == nil || img.Bounds().Dx() != tw || img.Bounds().Dy() != th {
		img = image.NewRGBA(image.Rect(0, 0, tw, th))
		g.glow.tex = img
	} else {
		clear(img.Pix) // 上一帧贴图复用，先清成透明；贴图在上一帧提交后才允许改写
	}
	sx := float64(W) / float64(tw)
	sy := float64(H) / float64(th)
	Wf, Hf := float64(W), float64(H)
	rPx := math.Min(relGlowRound*dpx, math.Min(Wf, Hf)/2)
	// 距离场深度用面板像素计；加 2 个贴图步长给双线性采样留过渡，避免边缘出现截断。
	band := relGlowDepth*dpx + 2*math.Max(sx, sy)
	for ty := 0; ty < th; ty++ {
		y := (float64(ty) + 0.5) * sy
		row := img.Pix[ty*img.Stride:]
		insideY := y > band && y < Hf-band
		for tx := 0; tx < tw; tx++ {
			x := (float64(tx) + 0.5) * sx
			if insideY && x > band && x < Wf-band {
				continue // 面板中部远离光晕，保持透明
			}
			dPx, t := relGlowRRectPoint(Wf, Hf, rPx, x, y)
			if dPx <= 0 {
				continue // 圆角以外或面板之外
			}
			dDp := dPx / dpx
			a := relGlowAlphaAt(dDp)
			if a <= 0.002 {
				continue
			}
			a *= level
			if light {
				a *= relGlowLightGain
			}
			if a > 1 {
				a = 1
			}
			c := relGlowColorAt(t, flow, shimmer, a, light)
			// image.RGBA 是**预乘 alpha**：先乘 A 再入库，否则浅底上颜色会偏亮偏灰。
			A := uint32(c.A)
			o := tx * 4
			row[o+0] = uint8(uint32(c.R) * A / 255)
			row[o+1] = uint8(uint32(c.G) * A / 255)
			row[o+2] = uint8(uint32(c.B) * A / 255)
			row[o+3] = c.A
		}
	}
	return img
}

// relGlowTexSize 按上限等比缩小的贴图尺寸（尽量保持宽高比一致，减少双线性拉伸）。
func relGlowTexSize(W, H int) (int, int) {
	f := 1
	if W > relGlowTexW {
		f = (W + relGlowTexW - 1) / relGlowTexW
	}
	if hf := (H + relGlowTexH - 1) / relGlowTexH; hf > f {
		f = hf
	}
	if f < 1 {
		f = 1
	}
	tw := (W + f - 1) / f
	th := (H + f - 1) / f
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	return tw, th
}

// relGlowAlphaAt 深度 dDp（距面板内缘的 dp 数）处的径向 alpha：亮芯 + 柔光 + 薄雾，
// 最外 4dp 用 smoothstep 收束到 0，避免出现一圈可辨的硬边。
func relGlowAlphaAt(dDp float64) float64 {
	if dDp < 0 || dDp >= relGlowDepth {
		return 0
	}
	core := relGlowCoreA * math.Exp(-math.Pow((dDp-relGlowCoreDp)/relGlowCoreSigma, 2))
	off := math.Max(0, dDp-relGlowCoreDp)
	a := core +
		relGlowHaloA*math.Exp(-off/relGlowHaloTau) +
		relGlowHazeA*math.Exp(-off/relGlowHazeTau)
	if dDp > relGlowDepth-4 {
		u := (relGlowDepth - dDp) / 4
		a *= u * u * (3 - 2*u)
	}
	if a < 0 {
		return 0
	}
	if a > 1 {
		return 1
	}
	return a
}

// relGlowRRectPoint 求面板内一点到圆角矩形内缘的距离（dPx，正 = 在面板内）及该点在
// 周长上的参数 t∈[0,1)（从顶边中点顺时针起算，与流动方向一致）。
func relGlowRRectPoint(W, H, R, x, y float64) (dPx, t float64) {
	cx, cy := W/2, H/2
	X, Y := x-cx, y-cy
	r := math.Min(R, math.Min(W, H)/2)
	if r < 0 {
		r = 0
	}
	a, b := W/2-r, H/2-r
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	qx := math.Abs(X) - a
	qy := math.Abs(Y) - b
	sd := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
	dPx = -sd
	per := 4*a + 4*b + 2*math.Pi*r
	if per <= 0 {
		return dPx, 0
	}
	var s float64
	inCornerX := math.Abs(X) > a
	inCornerY := math.Abs(Y) > b
	switch {
	case inCornerX && inCornerY:
		switch {
		case X >= 0 && Y <= 0: // 右上角
			th := math.Atan2(Y+b, X-a) // -π/2..0
			s = a + (th+math.Pi/2)*r
		case X >= 0 && Y > 0: // 右下角
			th := math.Atan2(Y-b, X-a) // 0..π/2
			s = a + math.Pi*r/2 + 2*b + th*r
		case X < 0 && Y > 0: // 左下角
			th := math.Atan2(Y-b, X+a) // π/2..π
			s = a + math.Pi*r + 2*b + 2*a + (th-math.Pi/2)*r
		default: // 左上角
			th := math.Atan2(Y+b, X+a)
			if th < 0 {
				th += 2 * math.Pi
			}
			s = a + 1.5*math.Pi*r + 4*b + 2*a + (th-math.Pi)*r
		}
	case math.Abs(Y) >= math.Abs(X):
		if Y < 0 { // 顶边：从顶边中点向右，左半段在周长末尾
			if X >= 0 {
				s = X
			} else {
				s = per + X
			}
		} else { // 底边：从右向左
			s = a + math.Pi*r + 2*b + (a - X)
		}
	default:
		if X >= 0 { // 右边：从上向下
			s = a + math.Pi*r/2 + (Y + b)
		} else { // 左边：从下向上
			s = a + 1.5*math.Pi*r + 2*b + 2*a + (b - Y)
		}
	}
	t = s / per
	t -= math.Floor(t)
	return dPx, t
}

// relGlowColorAt 周长参数 t∈[0,1) 处的颜色：四色色相随 flow 顺时针流动，叠一条更快的亮弧。
func relGlowColorAt(t, flow, shimmer, a float64, light bool) color.NRGBA {
	p := t - flow
	p -= math.Floor(p)
	s := p * float64(len(relGlowHues))
	idx := int(math.Floor(s)) % len(relGlowHues)
	frac := s - math.Floor(s)
	frac = frac * frac * (3 - 2*frac) // smoothstep，避免色相分段接缝
	c := relGlowMix(relGlowHues[idx], relGlowHues[(idx+1)%len(relGlowHues)], frac)
	// 亮弧：中心沿周长顺时针走一圈，高斯宽度约 9% 周长。
	d := t - (0.12 + shimmer)
	d -= math.Floor(d + 0.5)
	hi := math.Exp(-(d * d) / (2 * 0.09 * 0.09))
	if hi > 0.001 {
		c = relGlowMix(c, color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}, 0.35*hi)
		a *= 1 + 0.22*hi
		if a > 1 {
			a = 1
		}
	}
	return glowShade(c, a, light)
}

// relGlowMix 两色线性混合（只混 RGB，alpha 由调用方控制）。
func relGlowMix(a, b color.NRGBA, t float64) color.NRGBA {
	m := func(x, y uint8) uint8 {
		return uint8(float64(x)*(1-t) + float64(y)*t + 0.5)
	}
	return color.NRGBA{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: 0xFF}
}

// glowShade 上 alpha + 浅色主题降一档饱和（白底上强化 alpha、稍降饱和，深色反之）。
func glowShade(c color.NRGBA, a float64, light bool) color.NRGBA {
	if light {
		gray := float64(c.R)*0.299 + float64(c.G)*0.587 + float64(c.B)*0.114
		lerp := func(v uint8) uint8 {
			return uint8(float64(v)*0.82 + gray*0.18 + 0.5)
		}
		c = color.NRGBA{R: lerp(c.R), G: lerp(c.G), B: lerp(c.B), A: c.A}
	}
	if a < 0 {
		a = 0
	}
	if a > 1 {
		a = 1
	}
	c.A = uint8(a*255 + 0.5)
	return c
}
