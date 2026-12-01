package uigui

import (
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// TestMathImageOK 常见公式三种都排得出来：分式、根号、多行 aligned。
func TestMathImageOK(t *testing.T) {
	t.Parallel()
	for _, src := range []string{
		`\frac{a}{b}`,
		`\sqrt{x^2+1}`,
		"\\begin{aligned}a &= b \\\\ c &= d\\end{aligned}",
		`\text{Attention}(Q,K,V)=\mathrm{softmax}\left(\frac{QK^\top}{\sqrt{d_k}}\right)V`,
	} {
		img, sz, ok := mathImage(src, 16, 400, color.NRGBA{A: 255})
		if !ok {
			t.Fatalf("%q 应能渲染", src)
		}
		if sz.X <= 0 || sz.Y <= 0 {
			t.Fatalf("%q 尺寸 = %v", src, sz)
		}
		if got := img.Size(); got != sz {
			t.Fatalf("%q 纹理尺寸 %v ≠ 返回尺寸 %v", src, got, sz)
		}
	}
}

// TestMathImageBroken 排不出来时报 false（调用方回落源码），且结果被缓存住——坏公式
// 不该每帧重解析一次。
func TestMathImageBroken(t *testing.T) {
	// 不走 t.Parallel：断言的是包级缓存的条数，并行用例会同时往里写。
	src := `\notAMacro{x}`
	if _, _, ok := mathImage(src, 16, 400, color.NRGBA{A: 255}); ok {
		t.Fatal("未知宏应报失败")
	}
	key := mathKey{src: src, em: 16, maxW: 400, tint: mathTintKey(color.NRGBA{A: 255})}
	mathCache.Lock()
	e, hit := mathCache.m[key]
	mathCache.Unlock()
	if !hit {
		t.Fatal("失败结果应入缓存（否则每帧重试一次解析）")
	}
	if e.ok {
		t.Fatal("缓存里的失败项 ok 应为 false")
	}
}

// TestMathImageClampWidth 超宽时等比缩到可用宽以内；窄到超过 0.6 的下限就停在 0.6
// （再窄不缩，交给裁切——plan 的边界）。
func TestMathImageClampWidth(t *testing.T) {
	t.Parallel()
	moderate := `\frac{a+b+c}{d+e+f}+g`
	_, mw, ok := mathImage(moderate, 16, 0, color.NRGBA{A: 255})
	if !ok {
		t.Fatal("公式应能渲染")
	}
	_, fit, ok := mathImage(moderate, 16, float64(mw.X*8/10), color.NRGBA{A: 255})
	if !ok {
		t.Fatal("收窄后应仍能渲染")
	}
	if fit.X > mw.X*8/10 {
		t.Fatalf("收窄后宽 = %d, want ≤ %d", fit.X, mw.X*8/10)
	}

	extreme := `\frac{a+b+c+d+e+f+g+h+i+j+k+l+m+n+o+p}{q+r+s+t+u+v+w+x+y+z}`
	_, wide, ok := mathImage(extreme, 16, 0, color.NRGBA{A: 255})
	if !ok {
		t.Fatal("极宽公式应能渲染")
	}
	_, floor, ok := mathImage(extreme, 16, 120, color.NRGBA{A: 255})
	if !ok {
		t.Fatal("极宽公式收窄到 120 也应能渲染")
	}
	if floor.X >= wide.X {
		t.Fatalf("收窄后应变小: %d ≥ %d", floor.X, wide.X)
	}
	if floor.X > int(0.6*float64(wide.X))+3 {
		t.Fatalf("缩放不该突破 0.6 下限: %d > 0.6×%d", floor.X, wide.X)
	}
}

// TestMathImageCacheKey 字色与字号进键：换主题/缩放不能拿到上一张的图。
func TestMathImageCacheKey(t *testing.T) {
	// 串行：直接看缓存表。
	src := `x^2`
	a := mathCacheLen()
	mathImage(src, 16, 300, color.NRGBA{R: 255, A: 255})
	b := mathCacheLen()
	mathImage(src, 16, 300, color.NRGBA{R: 0, A: 255}) // 换字色
	c := mathCacheLen()
	mathImage(src, 20, 300, color.NRGBA{R: 0, A: 255}) // 换字号
	d := mathCacheLen()
	if b <= a || c <= b || d <= c {
		t.Fatalf("三种键应各占一条缓存: %d → %d → %d → %d", a, b, c, d)
	}
	// 同一个键再要一次：命中，不新增。
	mathImage(src, 20, 300, color.NRGBA{R: 0, A: 255})
	if e := mathCacheLen(); e != d {
		t.Fatalf("同键应命中: %d → %d", d, e)
	}
}

func mathCacheLen() int {
	mathCache.Lock()
	defer mathCache.Unlock()
	return len(mathCache.m)
}

// TestMathImageProbe 非断言用例：把几张公式写成 PNG，人工看渲染结果（设 AQ_MATH_PROBE=1）。
func TestMathImageProbe(t *testing.T) {
	dir := os.Getenv("AQ_MATH_PROBE")
	if dir == "" {
		t.Skip("设 AQ_MATH_PROBE=<目录> 才导出")
	}
	srcs := []string{
		`\frac{a}{b}+\sqrt{x^2+1}`,
		`\text{Attention}(Q,K,V)=\mathrm{softmax}\left(\frac{QK^\top}{\sqrt{d_k}}\right)V`,
		"\\begin{aligned}L &= -\\sum_{i} y_i \\log \\hat{y}_i \\\\ \\frac{\\partial L}{\\partial w} &= \\frac{1}{N}\\sum_{i=1}^{N}(x_i - \\mu)\\end{aligned}",
	}
	for i, src := range srcs {
		img, ok := mathDraw(src, 16, 520, color.NRGBA{A: 255})
		if !ok {
			t.Fatalf("%q 渲染失败", src)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, "math"+string(rune('a'+i))+".png")
		f, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("→ %s %v", name, img.Bounds().Size())
	}
}

// BenchmarkMathDraw 冷路径（解析 + 排版 + 光栅 + 上色）。缓存之后每条只查一次表，
// 这个数只决定「一个新公式出现时要卡多久」——plan 的门槛是别让人看出停顿。
func BenchmarkMathDraw(b *testing.B) {
	src := `\frac{a}{b}+\sqrt{x^2+1}`
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := mathDraw(src, 16, 400, color.NRGBA{A: 255}); !ok {
			b.Fatal("渲染失败")
		}
	}
}

// TestMdMathCenter 居中偏移：可用宽减去图宽的一半；图比可用宽宽、或无界约束时不动。
func TestMdMathCenter(t *testing.T) {
	t.Parallel()
	cases := []struct{ avail, w, want int }{
		{600, 200, 200},
		{600, 600, 0},
		{600, 700, 0}, // 已缩到 0.6 仍超宽：左缘对齐，不往左溢出
		{0, 200, 0},   // 无界约束
		{1 << 21, 200, 0},
	}
	for _, c := range cases {
		if got := mdMathCenter(c.avail, c.w); got != c.want {
			t.Fatalf("mdMathCenter(%d, %d) = %d, want %d", c.avail, c.w, got, c.want)
		}
	}
}
