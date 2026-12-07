package imagefit

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// pngOf 生成一张实色 PNG（纯色最省字节，测试只关心尺寸与格式）。
func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, h/2, color.RGBA{R: 0x30, G: 0x60, B: 0x90, A: 0xff})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func edgeOf(t *testing.T, data []byte) (w, h int) {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode result: %v", err)
	}
	b := img.Bounds()
	return b.Dx(), b.Dy()
}

// TestFitPassesCompliantUntouched 合规的图必须原样返回：重编码只会掉质量，还会让
// 内容哈希变掉（缓存前缀失效）。
func TestFitPassesCompliantUntouched(t *testing.T) {
	src := pngOf(t, 640, 480)
	out, mime, err := Fit(src, "image/png")
	if err != nil {
		t.Fatalf("fit: %v", err)
	}
	if mime != "image/png" || !bytes.Equal(out, src) {
		t.Fatalf("合规图被改动了：mime=%q, bytes=%d/%d", mime, len(out), len(src))
	}
	if &out[0] != &src[0] {
		t.Fatal("合规图应共享同一份切片（不复制、不重编码）")
	}
}

// TestFitShrinksOversize 整页截图那种「宽正常、高上万」的图收进 Edge 边。
func TestFitShrinksOversize(t *testing.T) {
	src := pngOf(t, 400, 3200)
	out, mime, err := Fit(src, "image/png")
	if err != nil {
		t.Fatalf("fit: %v", err)
	}
	if mime != "image/png" {
		t.Fatalf("mime = %q, want image/png（PNG 留 PNG）", mime)
	}
	w, h := edgeOf(t, out)
	if max(w, h) != Edge {
		t.Fatalf("收边后 = %dx%d, want 最长边 %d", w, h, Edge)
	}
	if w != 200 || h != Edge { // 400:3200 = 1:8
		t.Fatalf("比例没保住: %dx%d", w, h)
	}
}

// TestFitKeepsJPEGMime JPEG 源仍出 JPEG：转 PNG 会把照片类内容撑大好几倍。
func TestFitKeepsJPEGMime(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2400, 600))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	out, mime, err := Fit(buf.Bytes(), "image/jpeg")
	if err != nil {
		t.Fatalf("fit: %v", err)
	}
	if mime != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", mime)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "jpeg" {
		t.Fatalf("收边后格式 = %q, err = %v", format, err)
	}
	if max(cfg.Width, cfg.Height) != Edge {
		t.Fatalf("收边后 = %dx%d", cfg.Width, cfg.Height)
	}
}

// TestFitUndecodableSmallPassesThrough 解不了的格式不归这里管：字节没超就原样过，
// 用户看图那条链路自己认得格式。
func TestFitUndecodableSmallPassesThrough(t *testing.T) {
	src := []byte("not-an-image")
	out, mime, err := Fit(src, "application/octet-stream")
	if err != nil {
		t.Fatalf("fit: %v", err)
	}
	if !bytes.Equal(out, src) || mime != "application/octet-stream" {
		t.Fatalf("out = %q, mime = %q", out, mime)
	}
}
