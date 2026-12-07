package mcpgate

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Tonyjh07/Aquarius/internal/adapter/blobfs"
	"github.com/Tonyjh07/Aquarius/internal/adapter/imagefit"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/plugin"
)

// pngBytes 造一张纯色 PNG（宽高由调用方定；纯色让编码结果可预期且小）。
func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 90, B: 160, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

// imageServer 返回带各种内容类型的假 server：小图、超大图、解不了的图、内嵌资源、资源链接。
func imageServer(t *testing.T) *mcp.Server {
	t.Helper()
	small := pngBytes(t, 8, 6)
	big := pngBytes(t, imagefit.Edge+400, imagefit.Edge+400)
	s := mcp.NewServer(&mcp.Implementation{Name: "img-mcp", Version: "0.1.0"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "pic", Description: "text and one image"},
		func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: "the chart is below"},
				&mcp.ImageContent{Data: small, MIMEType: "image/png"},
			}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "big", Description: "one oversized image"},
		func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{Data: big, MIMEType: "image/png"},
			}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "weird", Description: "undecodable but small"},
		func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{Data: []byte{1, 2, 3, 4}, MIMEType: "image/x-nonsense"},
			}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "res", Description: "embedded resources and a link"},
		func(context.Context, *mcp.CallToolRequest, any) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
					URI: "fake://notes", MIMEType: "text/plain", Text: "buy milk",
				}},
				&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
					URI: "fake://chart.png", MIMEType: "image/png", Blob: small,
				}},
				&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
					URI: "fake://blob", MIMEType: "application/octet-stream", Blob: []byte{9, 9, 9},
				}},
				&mcp.ResourceLink{URI: "fake://elsewhere", Name: "elsewhere"},
			}}, nil, nil
		})
	return s
}

// imageDial 拨一个带附件库的连接（附件库落临时目录）。
func imageDial(t *testing.T) (*Server, *blobfs.Store) {
	t.Helper()
	store, err := blobfs.New(t.TempDir())
	if err != nil {
		t.Fatalf("blob store: %v", err)
	}
	srv := imageServer(t)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	hs := httptest.NewServer(handler)
	t.Cleanup(hs.Close)
	s, err := Dial(context.Background(), nil, store, plugin.Decl{
		Name: "img",
		MCPConfig: plugin.MCPConfig{
			Transport: plugin.TransportHTTP,
			URL:       hs.URL,
		},
		Source: plugin.SourceConfig,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, store
}

// callTool 按名字取工具并执行一次（无参数）。
func callTool(t *testing.T, s *Server, name string) (string, []tool.ImageRef) {
	t.Helper()
	tools, err := s.Tools(context.Background())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}
	for _, tl := range tools {
		if tl.Spec().Name != "mcp:img:"+name {
			continue
		}
		res, err := tl.Execute(context.Background(), tool.Call{Name: tl.Spec().Name})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res.Output, res.Images
	}
	t.Fatalf("找不到工具 %s", name)
	return "", nil
}

// blobRef 图片引用 → 附件库引用。
func blobRef(ref tool.ImageRef) conversation.BlobRef {
	return conversation.BlobRef{Hash: ref.Hash, MIME: ref.MIME, Name: ref.Name, Size: ref.Size}
}

// TestImageContentBecomesAttachment 图片落库并回填引用，正文里不再留「已省略」占位行。
func TestImageContentBecomesAttachment(t *testing.T) {
	t.Parallel()
	s, store := imageDial(t)
	out, images := callTool(t, s, "pic")
	if strings.Contains(out, "omitted") || strings.Contains(out, "image content") {
		t.Fatalf("正文仍有图片占位行：%q", out)
	}
	if out != "the chart is below" {
		t.Fatalf("正文 = %q，want 只留文本", out)
	}
	if len(images) != 1 {
		t.Fatalf("图片引用 = %d 条，want 1", len(images))
	}
	if images[0].MIME != "image/png" || images[0].Size <= 0 || images[0].Name == "" {
		t.Fatalf("引用 = %+v", images[0])
	}
	// 字节真的进了附件库且能解回原尺寸。
	rc, err := store.Get(context.Background(), blobRef(images[0]))
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer rc.Close()
	cfg, _, err := image.DecodeConfig(rc)
	if err != nil || cfg.Width != 8 || cfg.Height != 6 {
		t.Fatalf("落库图片 = %dx%d（%v），want 8x6", cfg.Width, cfg.Height, err)
	}
}

// TestImageContentOversizedIsShrunk 超过边长上限的图缩到上限内再落库，调用仍成功。
func TestImageContentOversizedIsShrunk(t *testing.T) {
	t.Parallel()
	s, store := imageDial(t)
	out, images := callTool(t, s, "big")
	if len(images) != 1 {
		t.Fatalf("图片引用 = %d 条，want 1（缩不下来才会退回一行说明，正文=%q）", len(images), out)
	}
	rc, err := store.Get(context.Background(), blobRef(images[0]))
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer rc.Close()
	cfg, _, err := image.DecodeConfig(rc)
	if err != nil {
		t.Fatalf("decode config: %v", err)
	}
	if cfg.Width != imagefit.Edge || cfg.Height != imagefit.Edge {
		t.Fatalf("落库尺寸 = %dx%d，want %dx%d", cfg.Width, cfg.Height, imagefit.Edge, imagefit.Edge)
	}
}

// TestImageContentUndecodableSmallPassesThrough 解不了的格式只要不超字节上限就原样落库。
func TestImageContentUndecodableSmallPassesThrough(t *testing.T) {
	t.Parallel()
	s, _ := imageDial(t)
	_, images := callTool(t, s, "weird")
	if len(images) != 1 {
		t.Fatalf("图片引用 = %d 条，want 1（原样落库）", len(images))
	}
	if images[0].MIME != "image/x-nonsense" || images[0].Size != 4 {
		t.Fatalf("引用 = %+v，want 原字节与源 MIME", images[0])
	}
}

// TestImageContentWithoutStoreKeepsCallUsable 没有附件库时正文给一句原因，不报错、不丢文本。
func TestImageContentWithoutStoreKeepsCallUsable(t *testing.T) {
	t.Parallel()
	srv := imageServer(t)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	hs := httptest.NewServer(handler)
	t.Cleanup(hs.Close)
	s, err := Dial(context.Background(), nil, nil, plugin.Decl{
		Name: "img",
		MCPConfig: plugin.MCPConfig{
			Transport: plugin.TransportHTTP,
			URL:       hs.URL,
		},
		Source: plugin.SourceConfig,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	tools, err := s.Tools(context.Background())
	if err != nil {
		t.Fatalf("tools: %v", err)
	}
	for _, tl := range tools {
		if tl.Spec().Name != "mcp:img:pic" {
			continue
		}
		res, err := tl.Execute(context.Background(), tool.Call{Name: tl.Spec().Name})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if len(res.Images) != 0 {
			t.Fatalf("无附件库却回填了 %d 条引用", len(res.Images))
		}
		if !strings.Contains(res.Output, "attachment store") {
			t.Fatalf("正文 = %q，want 一句「没有附件库」的原因", res.Output)
		}
		if !strings.Contains(res.Output, "the chart is below") {
			t.Fatalf("正文 = %q，文本部分被一起丢了", res.Output)
		}
		return
	}
	t.Fatal("找不到工具 mcp:img:pic")
}

// TestEmbeddedResourcesExpand embedded 文本展开进正文、图片落库、非图片二进制与链接只留一行。
func TestEmbeddedResourcesExpand(t *testing.T) {
	t.Parallel()
	s, _ := imageDial(t)
	out, images := callTool(t, s, "res")
	if !strings.Contains(out, "buy milk") {
		t.Fatalf("正文 = %q，want 展开内嵌文本", out)
	}
	if len(images) != 1 {
		t.Fatalf("图片引用 = %d 条，want 1（内嵌图片）", len(images))
	}
	if images[0].Name != "chart.png" {
		t.Fatalf("内嵌图片名 = %q，want 取 URI 末段", images[0].Name)
	}
	if !strings.Contains(out, "fake://blob") || !strings.Contains(out, "3 B") {
		t.Fatalf("正文 = %q，want 非图片二进制留一行体量说明", out)
	}
	if !strings.Contains(out, "fake://elsewhere") {
		t.Fatalf("正文 = %q，want 资源链接保留 URI", out)
	}
}
