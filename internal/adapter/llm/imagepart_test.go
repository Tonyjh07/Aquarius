package llm

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/adapter/imagefit"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// pngOf 生成一张实色 PNG（测试只关心尺寸）。
func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, 0, color.RGBA{R: 0x20, G: 0x40, B: 0x80, A: 0xff})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// TestImagePartShrinksOversize 整页截图（宽 1280、高上万）在发射前收进 1600 边：
// 厂商的硬限是 8192，但 1600 才是全局口径（截图与 MCP 都按它入库）。
func TestImagePartShrinksOversize(t *testing.T) {
	src := pngOf(t, 400, 4000)
	mime, b64 := imagePart(src, "image/png")
	if mime != "image/png" {
		t.Fatalf("mime = %q", mime)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("base64: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if max(cfg.Width, cfg.Height) > imagefit.Edge {
		t.Fatalf("发出去的图 = %dx%d，超过 %d 边", cfg.Width, cfg.Height, imagefit.Edge)
	}
}

// TestImagePartFastPathUntouched 合规的图一个字节都不动（缓存前缀靠它）。
func TestImagePartFastPathUntouched(t *testing.T) {
	src := pngOf(t, 320, 200)
	_, b64 := imagePart(src, "image/png")
	if want := base64.StdEncoding.EncodeToString(src); b64 != want {
		t.Fatal("合规图被重编码了：base64 与原字节不一致")
	}
}

// TestImagePartCachesOversize 缩过的图按内容哈希复用：同一张图每轮都要重发，
// 重缩一遍等于给每轮加几百毫秒。
func TestImagePartCachesOversize(t *testing.T) {
	src := pngOf(t, 400, 4000)
	first, _ := fitImagePart(src, "image/png")
	second, _ := fitImagePart(src, "image/png")
	if len(first) == 0 || &first[0] != &second[0] {
		t.Fatal("第二次应直接拿到缓存里的同一份切片")
	}
}

// TestImagePartUndecodablePasses 解不了的字节原样发：静默换掉用户的图比一次 400 更难查。
func TestImagePartUndecodablePasses(t *testing.T) {
	src := []byte{0x01, 0x02, 0x03}
	mime, b64 := imagePart(src, "image/jpeg")
	if mime != "image/jpeg" || b64 != base64.StdEncoding.EncodeToString(src) {
		t.Fatalf("mime = %q, b64 = %q", mime, b64)
	}
}

// TestBuildContentShrinksImage 三条协议共用同一套收口：内容分片过 buildContent 之后
// 的 data URL 里不该再有超限的图。
func TestBuildContentShrinksImage(t *testing.T) {
	src := pngOf(t, 400, 4000)
	out, err := buildContent([]port.PromptPart{
		{Kind: port.PromptText, Text: "看图"},
		{Kind: port.PromptImage, MIME: "image/png", Data: src},
	})
	if err != nil {
		t.Fatalf("buildContent: %v", err)
	}
	parts := out.([]chatContentPart)
	if len(parts) != 2 || parts[1].ImageURL == nil {
		t.Fatalf("parts = %+v", parts)
	}
	url := parts[1].ImageURL.URL
	prefix := "data:image/png;base64,"
	if !strings.HasPrefix(url, prefix) {
		t.Fatalf("url 前缀 = %q", url[:min(len(url), len(prefix))])
	}
	raw, err := base64.StdEncoding.DecodeString(url[len(prefix):])
	if err != nil {
		t.Fatalf("base64: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if max(cfg.Width, cfg.Height) > imagefit.Edge {
		t.Fatalf("请求体里的图 = %dx%d", cfg.Width, cfg.Height)
	}
}
