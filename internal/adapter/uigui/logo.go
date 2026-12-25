package uigui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sync"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"github.com/Tonyjh07/Aquarius/assets"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// logoIconPx 图标预缩放的名义尺寸（= 球径 48dp @ 125% 缩放 = 60px，D49 行高 48）。
// 仅作日志/测试参考：实际绘制按**球的实际像素边长**取预缩放图（见 logoImageOp），
// 否则固定 60px 会在 100% 缩放下被 48px 的球裁掉外圈——图标自带品牌蓝底，裁掉的是
// 图标本体（用户实测：100% 缩放下 logo 边缘被截掉、看起来被放大裁切）。
const logoIconPx = 60

// logoState 解码一次 + 按（目标颜色，目标像素边长）预缩放（帧循环懒调，DPI/尺寸/主题
// 变化才重建）。失败留 nil 并记日志，圆钮退回纯色。
//
// 源图是「纯牌色底 + 白色波纹」的位图；绘制前把底换成当前主题的 brand 色（白波纹与
// alpha 保持），应用内 logo 随配色预设变化，而托盘/窗口图标仍是固定的品牌蓝。
//
// logoMu 守缓存表（logoCache）：主窗与设置窗各自在自己那一侧绘制圆钮，两边都可能撞上
// DPI 或主题变化而重算同一档，裸读写就是数据竞争。解码本身由 logoOnce 守，logoOnce
// 同时把 logoSrc/logoErr 的写变成了对所有调用者可见。
type logoKey struct {
	px    int
	brand color.NRGBA
}

var (
	logoOnce  sync.Once
	logoMu    sync.Mutex
	logoErr   bool        // 源图解码失败（只报一次）
	logoSrc   image.Image // 解码后的源图（128×128）
	logoCache = map[logoKey]paint.ImageOp{}
)

// logoBleedPx 图标相对球径四周多放的出血像素：图标自身的圆边（含 1px 抗锯齿半透明带）
// 必须完整落到球缘外、被 drawLogo 的圆角裁掉，球内到球缘才是全不透明纯色——否则半透明
// 边缘像素在 Gio 的线性光混合里按 sRGB 预乘值参与叠加，会偏暗成一圈深色描边；把圆撑满
// 球径也让图标与球完全贴合（源图 128 框里圆只占 118，留白一圈会露出球底色差）。
func logoBleedPx(ballPx int) int {
	if ballPx <= 0 {
		return 0
	}
	b := 1 + ballPx/110
	if b < 1 {
		b = 1
	}
	return b
}

// logoTrimSource 裁掉源图四周的透明留白，只留图标本体（alpha>0 的像素外接框，
// 即圆的完整外沿）。空图或全透明时退回原图。
func logoTrimSource(src image.Image) image.Rectangle {
	b := src.Bounds()
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
	found := false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			found = true
			if x < minX {
				minX = x
			}
			if x > maxX {
				maxX = x
			}
			if y < minY {
				minY = y
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if !found || maxX <= minX || maxY <= minY {
		return b
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

// tintLogoRegion 把源图牌色底换成目标品牌色：源图底 R=0、白色标记 R=255，按红通道
// 取出「白度」w，输出 lerp(brand, white, w) 并保留原 alpha——不透明底整体换成目标色，
// 白波纹保持白，透明外沿与抗锯齿半透明带不丢。
func tintLogoRegion(src image.Image, brand color.NRGBA) *image.NRGBA {
	b := src.Bounds()
	out := image.NewNRGBA(image.Rectangle{Max: b.Size()})
	lerp := func(x, y uint8, w float64) uint8 {
		return uint8(math.Round(float64(x)*(1-w) + float64(y)*w))
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			w := float64(c.R) / 255
			out.SetNRGBA(x-b.Min.X, y-b.Min.Y, color.NRGBA{
				R: lerp(brand.R, 0xFF, w),
				G: lerp(brand.G, 0xFF, w),
				B: lerp(brand.B, 0xFF, w),
				A: c.A,
			})
		}
	}
	return out
}

// logoImageOpFor 取目标品牌色与球径下的预缩放图标（缺失/失败 → ok=false）。图标先按
// 主题色重着色、裁掉透明留白、缩放并铺在球上（出血部分由球圆角裁掉）。缓存按
// （颜色，球径）区分——切换预设后同尺寸也要得到新图，不能串用上一套的缓存。
func logoImageOpFor(pxPx int, brand color.NRGBA) (paint.ImageOp, bool) {
	if pxPx <= 0 {
		return paint.ImageOp{}, false
	}
	logoOnce.Do(func() {
		if len(assets.LogoPNG) == 0 {
			logf(port.LogWarn, "log.ui.logo_missing", "log.act.default_icon")
			logoErr = true
			return
		}
		img, err := png.Decode(bytes.NewReader(assets.LogoPNG))
		if err != nil {
			logf(port.LogWarn, "log.ui.logo_decode_failed", "log.act.default_icon", "err", err)
			logoErr = true
			return
		}
		logoSrc = img
		sz := img.Bounds().Size()
		logf(port.LogInfo, "log.ui.logo_ready", "log.act.continue", "w", sz.X, "h", sz.Y)
	})
	if logoErr || logoSrc == nil {
		return paint.ImageOp{}, false
	}
	logoMu.Lock()
	defer logoMu.Unlock()
	key := logoKey{px: pxPx, brand: brand}
	if op, ok := logoCache[key]; ok {
		return op, true
	}
	tinted := tintLogoRegion(logoSrc, brand)
	trim := logoTrimSource(tinted)
	body := image.NewRGBA(image.Rectangle{Max: trim.Size()})
	draw.Draw(body, body.Bounds(), tinted, trim.Min, draw.Src)
	full := pxPx + 2*logoBleedPx(pxPx)
	op := paint.NewImageOp(scaleBox(body, image.Pt(full, full)))
	logoCache[key] = op
	return op, true
}

// scaleBox 面积平均缩放（纯 Go）：源按 16 位预乘值平均后直存（image.RGBA 即预乘语义）。
func scaleBox(src image.Image, dstSz image.Point) *image.RGBA {
	sb := src.Bounds()
	dst := image.NewRGBA(image.Rectangle{Max: dstSz})
	if sb.Empty() || dstSz.X <= 0 || dstSz.Y <= 0 {
		return dst
	}
	sx := float64(sb.Dx()) / float64(dstSz.X)
	sy := float64(sb.Dy()) / float64(dstSz.Y)
	for y := 0; y < dstSz.Y; y++ {
		y0, y1 := float64(y)*sy, float64(y+1)*sy
		for x := 0; x < dstSz.X; x++ {
			x0, x1 := float64(x)*sx, float64(x+1)*sx
			var r, g, b, a, n float64
			for iy := int(y0); iy < int(math.Ceil(y1)); iy++ {
				for ix := int(x0); ix < int(math.Ceil(x1)); ix++ {
					pr, pg, pb, pa := src.At(sb.Min.X+ix, sb.Min.Y+iy).RGBA() // 16 位预乘
					r += float64(pr)
					g += float64(pg)
					b += float64(pb)
					a += float64(pa)
					n++
				}
			}
			if n == 0 {
				continue
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i+0] = byte((r / n) / 257)
			dst.Pix[i+1] = byte((g / n) / 257)
			dst.Pix[i+2] = byte((b / n) / 257)
			dst.Pix[i+3] = byte((a / n) / 257)
		}
	}
	return dst
}

// drawLogo 品牌色圆钮 + 内嵌品牌图标（§15.1 单组件悬浮球、§15.2 logo 实装）。
// 图标先裁进圆（带不透明角也保圆轮廓），按**球的实际像素边长**预缩放后平移居中
// （D83：固定 60px 只在 125% 缩放恰好合球，100% 下会被 48px 的圆裁掉外圈）。
// 预缩放图比球四周多一圈出血（logoBleedPx），图标的圆边与抗锯齿带被圆角裁掉，
// 球内不留半透明过渡像素、圆与球缘重合。
func drawLogo(gtx layout.Context, box image.Rectangle) {
	if box.Dx() <= 0 || box.Dy() <= 0 {
		return
	}
	st := clip.UniformRRect(box, box.Dx()/2).Push(gtx.Ops)
	brand := tok().brandColor  // 一帧只取一次：底与外圈/图标用同一快照，防切换中途串色
	paint.Fill(gtx.Ops, brand) // 图标透明处露出当前预设品牌色底
	// 球为正方形时图标按边长取；非方（理论上不会有）取短边，避免越界。
	side := box.Dx()
	if box.Dy() < side {
		side = box.Dy()
	}
	if im, ok := logoImageOpFor(side, brand); ok {
		sz := im.Size()
		x := box.Min.X + (box.Dx()-sz.X)/2
		y := box.Min.Y + (box.Dy()-sz.Y)/2
		ts := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		// ImageOp.Add 只设材质不落绘制——须紧跟 PaintOp（paint.Fill = ColorOp +
		// PaintOp 的实证规则）：缺则图标永不显形，只剩品牌蓝底。
		im.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		ts.Pop()
	}
	st.Pop()
}
