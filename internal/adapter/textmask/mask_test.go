package textmask

import (
	"image"
	"image/color"
	"testing"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	gtexfonts "github.com/luo-studio/go-tex/tex/fonts"
)

// TestRectFill 矩形填满：内部不透明、外部全透（上色的 alpha 只由覆盖率决定）。
func TestRectFill(t *testing.T) {
	t.Parallel()
	m := New(20, 12)
	m.Rect(4, 3, 16, 9)
	img := m.Image(color.NRGBA{R: 255, A: 255})
	if got := img.RGBAAt(10, 6).A; got != 255 {
		t.Fatalf("矩形内部 alpha = %d, want 255", got)
	}
	if got := img.RGBAAt(1, 1).A; got != 0 {
		t.Fatalf("矩形外部 alpha = %d, want 0", got)
	}
}

// TestRectReversed 反序坐标自动交换（调用方算包围盒时顺序不定）。
func TestRectReversed(t *testing.T) {
	t.Parallel()
	m := New(20, 12)
	m.Rect(16, 9, 4, 3)
	if got := m.Image(color.NRGBA{A: 255}).RGBAAt(10, 6).A; got != 255 {
		t.Fatalf("反序矩形未填: alpha = %d", got)
	}
}

// TestStroke 粗线：线段中点处有墨、垂直线段外没墨。
func TestStroke(t *testing.T) {
	t.Parallel()
	m := New(40, 40)
	m.Stroke(10, 20, 30, 20, 4)
	img := m.Image(color.NRGBA{A: 255})
	if got := img.RGBAAt(20, 20).A; got == 0 {
		t.Fatal("线段中点应有墨")
	}
	if got := img.RGBAAt(20, 8).A; got != 0 {
		t.Fatalf("离线段够远处不应有墨: alpha = %d", got)
	}
}

// TestSegmentsGlyph 字形轮廓能落进掩码，且内孔是空的（非零环绕规则生效）。
func TestSegmentsGlyph(t *testing.T) {
	t.Parallel()
	ttf, err := gtexfonts.TTF("Main-Regular")
	if err != nil {
		t.Fatalf("取字体: %v", err)
	}
	f, err := sfnt.Parse(ttf)
	if err != nil {
		t.Fatalf("解析字体: %v", err)
	}
	var buf sfnt.Buffer
	idx, err := f.GlyphIndex(&buf, 'o')
	if err != nil || idx == 0 {
		t.Fatalf("取字形: idx=%v err=%v", idx, err)
	}
	segs, err := f.LoadGlyph(&buf, idx, fixed.Int26_6(48*64), nil)
	if err != nil {
		t.Fatalf("取轮廓: %v", err)
	}
	m := New(64, 64)
	m.Segments(segs, 16, 48)
	img := m.Image(color.NRGBA{A: 255})
	// 墨迹包围盒（拿来定位中心：字形原点在 (16, 48)，不该靠猜）。
	box := image.Rectangle{}
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if img.RGBAAt(x, y).A > 0 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if box.Empty() {
		t.Fatal("字形未落进掩码")
	}
	if got := img.RGBAAt(box.Min.X+box.Dx()/2, box.Min.Y+box.Dy()/2).A; got != 0 {
		t.Fatalf("字母 o 的中心应是孔（非零环绕被填平了）: %v alpha=%d", box, got)
	}
}

// TestImageTint 上色：RGB 取给定色，alpha 由覆盖率乘出来。
func TestImageTint(t *testing.T) {
	t.Parallel()
	m := New(8, 8)
	m.Rect(0, 0, 8, 8)
	c := color.NRGBA{R: 10, G: 20, B: 30, A: 255}
	px := m.Image(c).RGBAAt(4, 4)
	if px.R != 10 || px.G != 20 || px.B != 30 || px.A != 255 {
		t.Fatalf("上色结果 = %v, want %v", px, c)
	}
}

// TestDegenerateSize 非正尺寸按 1×1 处理，不 panic。
func TestDegenerateSize(t *testing.T) {
	t.Parallel()
	for _, sz := range [][2]int{{0, 0}, {-3, 5}, {5, -3}} {
		m := New(sz[0], sz[1])
		if got := m.Size(); got.X < 1 || got.Y < 1 {
			t.Fatalf("New(%d,%d) 尺寸 = %v", sz[0], sz[1], got)
		}
		m.Rect(0, 0, 1, 1)
		_ = m.Image(color.NRGBA{A: 255})
	}
}
