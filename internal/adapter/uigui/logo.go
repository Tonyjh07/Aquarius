package uigui

import (
	"bytes"
	"image"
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

// logoState 解码一次 + 按目标像素边长预缩放（缓存最近一档；帧循环懒调，DPI/尺寸变化
// 才重建）。失败留 nil 并记日志，圆钮退回纯色。
//
// logoMu 守缓存档位（logoPx/logoOp/logoOK）：主窗与设置窗各自在自己那一侧绘制圆钮，
// 两边都可能撞上 DPI 变化而重算同一档，裸读写就是数据竞争。解码本身由 logoOnce 守，
// logoOnce 同时把 logoSrc/logoErr 的写变成了对所有调用者可见。
var (
	logoOnce sync.Once
	logoMu   sync.Mutex
	logoErr  bool          // 源图解码失败（只报一次）
	logoSrc  image.Image   // 解码后的源图（128×128）
	logoPx   int           // 当前缓存对应的球径（px）
	logoOp   paint.ImageOp // 该球径的预缩放图
	logoOK   bool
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

// logoImageOp 取目标球径 pxPx 的预缩放图标（缺失/失败 → ok=false）。图标裁掉透明留白、
// 缩放到「球径 + 两侧出血」并居中铺在球上（出血部分由球圆角裁掉）。绘制只做纯平移——
// 不用每帧仿射缩放（实证渲染不稳），ImageOp 单实例缓存纹理键稳定。
func logoImageOp(pxPx int) (paint.ImageOp, bool) {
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
	if logoOK && logoPx == pxPx {
		return logoOp, true
	}
	trim := logoTrimSource(logoSrc)
	body := image.NewRGBA(image.Rectangle{Max: trim.Size()})
	draw.Draw(body, body.Bounds(), logoSrc, trim.Min, draw.Src)
	full := pxPx + 2*logoBleedPx(pxPx)
	op := paint.NewImageOp(scaleBox(body, image.Pt(full, full)))
	logoOp, logoPx, logoOK = op, pxPx, true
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
	paint.Fill(gtx.Ops, tok().brandColor) // 图标透明处露出品牌蓝底
	// 球为正方形时图标按边长取；非方（理论上不会有）取短边，避免越界。
	side := box.Dx()
	if box.Dy() < side {
		side = box.Dy()
	}
	if im, ok := logoImageOp(side); ok {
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
