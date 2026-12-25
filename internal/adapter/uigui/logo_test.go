package uigui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/assets"
)

// TestLogoAssetDecode 内嵌品牌图标可解码（§15.2 logo 实装的前置——解码失败时
// 圆钮退回纯色并记日志）。
func TestLogoAssetDecode(t *testing.T) {
	t.Parallel()
	if len(assets.LogoPNG) == 0 {
		t.Fatal("assets.LogoPNG 未内嵌")
	}
	img, err := png.Decode(bytes.NewReader(assets.LogoPNG))
	if err != nil {
		t.Fatalf("解码: %v", err)
	}
	if b := img.Bounds(); b.Dx() < 32 || b.Dy() < 32 {
		t.Fatalf("图标过小: %v", b)
	}
}

// TestLogoImageSizedToBall D83 回归：图标按**球的实际像素边长**预缩放，不用固定 60px
// —— 100% 缩放下球径 48px，固定 60px 的图标居中后被 48px 的圆裁掉外圈（用户实测：
// logo 边缘被截、看着像被放大裁切）。按（颜色，球径）建缓存，不互相顶掉。
func TestLogoImageSizedToBall(t *testing.T) {
	// 这个用例读写包级缓存表；别的并行 UI 测试经 drawLogo → logoImageOpFor 会并发
	// 改这份缓存。保持串行：并行批次要等串行用例跑完才开。
	brand := lightPalette().brandColor
	if _, ok := logoImageOpFor(48, brand); !ok {
		t.Fatal("图标应可用（assets.LogoPNG 已内嵌）")
	}
	if _, ok := logoCache[logoKey{px: 48, brand: brand}]; !ok {
		t.Fatal("100% 缩放下未缓存 48px 档")
	}
	// 125% 缩放：球径 60px——换档必须重建，且不能把 48px 档挤掉。
	op48 := logoCache[logoKey{px: 48, brand: brand}]
	if _, ok := logoImageOpFor(60, brand); !ok {
		t.Fatal("125% 档应可用")
	}
	if _, ok := logoCache[logoKey{px: 60, brand: brand}]; !ok {
		t.Fatal("125% 缩放下未缓存 60px 档")
	}
	if logoCache[logoKey{px: 48, brand: brand}] != op48 {
		t.Fatal("新档位不应改动旧的 48px 缓存")
	}
	// 非法边长（零/负）不返图，也不污染缓存。
	before := len(logoCache)
	if _, ok := logoImageOpFor(0, brand); ok {
		t.Fatal("零边长不应返回图")
	}
	if len(logoCache) != before {
		t.Fatal("零边长不应改变缓存")
	}
}

// TestTintLogoRegion 重着色：源图牌色底换成目标品牌色、白波纹保持纯白、原 alpha 保留。
func TestTintLogoRegion(t *testing.T) {
	t.Parallel()
	src := image.NewNRGBA(image.Rect(0, 0, 4, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 174, B: 239, A: 255})   // 牌色底
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 255, B: 255, A: 255}) // 白标记
	src.SetNRGBA(2, 0, color.NRGBA{R: 0, G: 174, B: 239, A: 128})   // 半透明边
	src.SetNRGBA(3, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 0})         // 全透明
	brand := color.NRGBA{R: 0xC7, G: 0x69, B: 0x1B, A: 0xFF}
	out := tintLogoRegion(src, brand)
	if got := out.NRGBAAt(0, 0); got != brand {
		t.Errorf("牌色底应换成 brand: got %v want %v", got, brand)
	}
	if got := out.NRGBAAt(1, 0); got.R != 255 || got.G != 255 || got.B != 255 || got.A != 255 {
		t.Errorf("白标记应保持白: %v", got)
	}
	if got := out.NRGBAAt(2, 0); got.A != 128 || got.R != brand.R || got.G != brand.G || got.B != brand.B {
		t.Errorf("半透明边应保留 alpha 并换底: %v", got)
	}
	if got := out.NRGBAAt(3, 0); got.A != 0 {
		t.Errorf("全透明像素应保持透明: %v", got)
	}
}

// TestLogoCacheKeyedByColor 缓存同时按颜色区分：同尺寸不同预设得到不同图，同色同尺寸
// 命中同一 ImageOp；并发调用安全（-race 下运行）。
func TestLogoCacheKeyedByColor(t *testing.T) {
	brandA := lightPalette().brandColor
	brandB := amberLightPalette().brandColor
	opA, okA := logoImageOpFor(48, brandA)
	opB, okB := logoImageOpFor(48, brandB)
	if !okA || !okB {
		t.Fatal("两个品牌的 48px 图标都应可用")
	}
	if opA == opB {
		t.Fatal("不同品牌色应得到不同的预缩放图，不能共用缓存")
	}
	again, _ := logoImageOpFor(48, brandA)
	if again != opA {
		t.Fatal("同色同尺寸应命中缓存")
	}

	var wg sync.WaitGroup
	colors := []color.NRGBA{brandA, brandB, forestLightPalette().brandColor, plumDarkPalette().brandColor}
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if _, ok := logoImageOpFor(32+(i%3)*16, colors[(i+j)%len(colors)]); !ok {
					t.Errorf("goroutine %d: 图标不可用", i)
					return
				}
			}
		}(i)
	}
	wg.Wait()
}

// TestScaleBox 面积平均缩放（logo 预缩放路径）：尺寸正确、纯色保持。
func TestScaleBox(t *testing.T) {
	t.Parallel()
	// 纯色不透明 → 缩放后仍纯色。
	src := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 10, G: 200, B: 30, A: 255})
		}
	}
	dst := scaleBox(src, image.Pt(logoIconPx, logoIconPx))
	if b := dst.Bounds(); b.Dx() != logoIconPx || b.Dy() != logoIconPx {
		t.Fatalf("尺寸 = %v, want %d", b, logoIconPx)
	}
	if c := dst.RGBAAt(10, 10); c.R != 10 || c.G != 200 || c.B != 30 || c.A != 255 {
		t.Fatalf("纯色保持失败: %+v", c)
	}

	// 半透明区平均后仍带 alpha（预乘值经 16 位平均回写）。
	half := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			half.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 128})
		}
	}
	got := scaleBox(half, image.Pt(4, 4))
	if c := got.RGBAAt(2, 2); c.A == 0 {
		t.Fatalf("半透明缩放后 alpha 丢失: %+v", c)
	}
}

// TestLogoTrimSource 源图 128 框里圆只占 118（四周各 5px 透明留白）：裁框应贴到圆外沿，
// 否则图标缩到球径后圆比球小一圈、露出底色差，边缘抗锯齿也落在球内。
func TestLogoTrimSource(t *testing.T) {
	t.Parallel()
	img, err := png.Decode(bytes.NewReader(assets.LogoPNG))
	if err != nil {
		t.Fatalf("解码: %v", err)
	}
	trim := logoTrimSource(img)
	if trim.Dx() != 118 || trim.Dy() != 118 {
		t.Fatalf("裁框 = %v（%dx%d），want 118x118 圆本体", trim, trim.Dx(), trim.Dy())
	}
}

// TestLogoBleedCoversAntiAlias 出血带必须把缩放后的 1px 抗锯齿带完整推出球缘
// （进到球圆角外被裁掉）：留白裁掉后圆的抗锯齿带占源图 1/118，缩放后为 full/118。
func TestLogoBleedCoversAntiAlias(t *testing.T) {
	t.Parallel()
	for _, ball := range []int{32, 48, 60, 96, 192, 384} {
		b := logoBleedPx(ball)
		full := ball + 2*b
		if b < 1 || float64(b) < float64(full)/118 {
			t.Fatalf("球径 %d：出血 %d 不足以推出抗锯齿带（缩放图 %d，源圆 118）", ball, b, full)
		}
	}
	if logoBleedPx(0) != 0 {
		t.Fatalf("非正球径出血应为 0")
	}
}

// TestLogoEdgeNoDarkRing 回归（用户报障：logo 与球不贴合、边缘一圈更深）：
// 直接铺 128 整图时圆比球小一圈；缩小时半透明的圆边像素又在 Gio 的线性光混合里按
// sRGB 预乘值参与叠加，叠加后偏暗成深色描边。现在裁掉留白、缩到「球径 + 出血」由球
// 圆角裁边：球内到球缘（球缘 1.5px 的抗锯齿除外）只能有品牌蓝或白色图案，不出现
// 半透明像素，也没有比品牌蓝更暗的蓝系像素。
func TestLogoEdgeNoDarkRing(t *testing.T) {
	storeTokens(lightPalette())
	const scale, ballDp, padDp = 2, 48, 4
	ballPx := ballDp * scale
	winPx := (ballDp + 2*padDp) * scale
	var q input.Router
	var ops op.Ops
	gtx := layout.Context{
		Ops:         &ops,
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(image.Pt(winPx, winPx)),
		Source:      q.Source(),
	}
	off := padDp * scale
	box := image.Rect(off, off, off+ballPx, off+ballPx)
	drawLogo(gtx, box)
	w, err := headless.NewWindow(winPx, winPx)
	if err != nil {
		t.Skipf("离屏渲染不可用: %v", err)
	}
	defer w.Release()
	if err := w.Frame(&ops); err != nil {
		skipNoGL(t, err)
		t.Fatalf("渲染: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, winPx, winPx))
	if err := w.Screenshot(img); err != nil {
		skipNoGL(t, err)
		t.Fatalf("截图: %v", err)
	}
	cx := float64(box.Min.X) + float64(ballPx)/2
	cy := float64(box.Min.Y) + float64(ballPx)/2
	r := float64(ballPx) / 2
	brand := tok().brandColor
	checked := 0
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d > r-1.5 {
				continue // 球缘 1.5px 由圆角抗锯齿与球外背景混合
			}
			c := img.RGBAAt(x, y)
			checked++
			if c.A != 255 {
				t.Fatalf("球内 (%d,%d) 半透明: %v（图标边缘抗锯齿未被圆角裁掉）", x, y, c)
			}
			if c.R == brand.R && c.G == brand.G && c.B == brand.B {
				continue
			}
			if c.R <= brand.R || c.G < brand.G || c.B < brand.B {
				t.Fatalf("球内 (%d,%d) 出现比品牌蓝更暗的像素: %v（深色圈）", x, y, c)
			}
		}
	}
	if checked < 100 {
		t.Fatalf("球内采样太少: %d", checked)
	}
}
