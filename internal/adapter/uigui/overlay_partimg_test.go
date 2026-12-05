package uigui

// overlay_partimg_test.go 分片页的图片（D379，HIST-2）：片→图引用映射、缩略图格的点击
// 投递、预览窗「另存为」的对话框参数与写盘。

import (
	"context"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// byteBlobs 只读字节的附件库替身（写盘用例只需要 Get）。
type byteBlobs struct{ data []byte }

func (b *byteBlobs) Put(context.Context, io.Reader, string, string) (conversation.BlobRef, error) {
	return conversation.BlobRef{}, nil
}
func (b *byteBlobs) Get(context.Context, conversation.BlobRef) (io.ReadCloser, error) {
	return io.NopCloser(bytesReader(b.data)), nil
}
func (b *byteBlobs) Stat(context.Context, conversation.BlobRef) (bool, error) { return true, nil }
func (b *byteBlobs) GC(context.Context, map[string]bool) error                { return nil }

func bytesReader(b []byte) io.Reader { return &sliceReader{b: b} }

type sliceReader struct{ b []byte }

func (r *sliceReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.b)
	r.b = r.b[n:]
	return n, nil
}

// ovImgParts 图片夹具：第 0 片是附件图，第 1 片是带两张图的工具结果，第 2 片是文档。
func ovImgParts() []port.PartView {
	return []port.PartView{
		{Kind: conversation.PartImage, Att: &port.AttachmentPartView{
			Kind: conversation.PartImage, Hash: "h1", MIME: "image/png", Name: "a.png", Size: 2048,
		}},
		{Kind: conversation.PartTool, Tool: &port.ToolPartView{
			Name: "screenshot", Done: true, OK: true, Result: "ok",
			Images: []port.ImageRefView{
				{Hash: "h2", MIME: "image/png", Name: "s1.png", Size: 100},
				{Hash: "h3", MIME: "image/png", Name: "s2.png", Size: 200},
			},
		}},
		{Kind: conversation.PartDoc, Att: &port.AttachmentPartView{
			Kind: conversation.PartDoc, Hash: "h4", MIME: "text/plain", Name: "b.txt", Size: 10,
		}, Text: "提取文本"},
	}
}

// TestPartImgRefOf 片→图引用映射：附件片只有第 0 张，工具片按结果里的出现序；文档片没有图。
func TestPartImgRefOf(t *testing.T) {
	t.Parallel()
	ov := &overlayState{parts: ovImgParts()}

	if ref, ok := ov.imgRefOf(0, 0); !ok || ref.blob == nil || ref.blob.Hash != "h1" || ref.name != "a.png" {
		t.Fatalf("附件图 = %+v, %v", ref, ok)
	}
	if _, ok := ov.imgRefOf(0, 1); ok {
		t.Fatal("附件片没有第二张图")
	}
	if ref, ok := ov.imgRefOf(1, 1); !ok || ref.blob.Hash != "h3" || ref.name != "s2.png" {
		t.Fatalf("工具第 2 张 = %+v, %v", ref, ok)
	}
	if _, ok := ov.imgRefOf(1, 2); ok {
		t.Fatal("工具片越界应 ok=false")
	}
	if _, ok := ov.imgRefOf(2, 0); ok {
		t.Fatal("文档片不是图，不该有引用")
	}
	if n := ov.imageCount(0); n != 1 {
		t.Fatalf("附件片图数 = %d, want 1", n)
	}
	if n := ov.imageCount(1); n != 2 {
		t.Fatalf("工具片图数 = %d, want 2", n)
	}
	if n := ov.imageCount(2); n != 0 {
		t.Fatalf("文档片图数 = %d, want 0", n)
	}
}

// TestOpenImageMsgDispatch 分片页点缩略图投的桥接消息必须真的落进预览内容槽：
// 开窗动作归主窗事件循环，消息分派是这条链的接缝。
func TestOpenImageMsgDispatch(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	ref := imgRef{blob: &conversation.BlobRef{Hash: "h1", MIME: "image/png", Name: "a.png"}, name: "a.png"}
	if !u.apply(openImageMsg{ref: ref}) {
		t.Fatal("apply(openImageMsg) 不应请求退出")
	}
	c := u.imageView.Load()
	if c == nil || c.ref.blob == nil || c.ref.blob.Hash != "h1" || c.title != "a.png" {
		t.Fatalf("预览内容槽 = %+v", c)
	}
}

// TestImageSaveRequest 另存为的对话框参数：用途走专用通道、原名缺扩展名时按媒体类型补、
// 过滤器只留这一档。
func TestImageSaveRequest(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	fp := u.plat.(*fakePlat)
	st := newImageViewState(nil, nil)
	st.applied = &imageContent{title: "shot", ref: imgRef{
		blob: &conversation.BlobRef{Hash: "h1", MIME: "image/png", Name: "shot"},
		name: "shot",
	}}
	st.requestSave(u)

	if len(fp.SaveRequests) != 1 {
		t.Fatalf("保存框请求 = %d, want 1", len(fp.SaveRequests))
	}
	req := fp.SaveRequests[0]
	if req.Purpose != platform.PurposeImageSave {
		t.Fatalf("Purpose = %v, want PurposeImageSave", req.Purpose)
	}
	if req.Name != "shot.png" || req.DefExt != "png" {
		t.Fatalf("预填名 = %q / defExt = %q, want shot.png / png", req.Name, req.DefExt)
	}
	if len(req.Filters) != 1 || req.Filters[0].Pattern != "*.png" {
		t.Fatalf("过滤器 = %+v", req.Filters)
	}
}

// TestWriteImageFile 另存写出的是**原始字节**（不解码重编码）：读回来的内容与附件库一致。
func TestWriteImageFile(t *testing.T) {
	t.Parallel()
	data := []byte("png-bytes-should-be-copied-verbatim")
	u := newFrameUI()
	u.opts.Blobs = &byteBlobs{data: data}
	path := filepath.Join(t.TempDir(), "out.png")
	ref := imgRef{blob: &conversation.BlobRef{Hash: "h1", MIME: "image/png", Name: "a.png"}}
	if err := writeImageFile(u, ref, path); err != nil {
		t.Fatalf("writeImageFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("写出内容 = %q, want 原字节", got)
	}
}

// TestImgExtOfMIME 媒体类型补扩展名（认不出返回空，调用方回落到 *.*）。
func TestImgExtOfMIME(t *testing.T) {
	t.Parallel()
	cases := []struct {
		mime, want string
	}{
		{"image/png", ".png"},
		{"image/jpeg", ".jpg"},
		{"image/webp", ".webp"},
		{"application/octet-stream", ""},
	}
	for _, tc := range cases {
		ref := imgRef{blob: &conversation.BlobRef{Hash: "h", MIME: tc.mime}}
		if got := imgExtOfMIME(ref); got != tc.want {
			t.Errorf("%s → %q, want %q", tc.mime, got, tc.want)
		}
	}
}

// TestOvThumbsCaches 缩略图缓存（D379）：首次调起后台解码拿不到图，落地后同一键直接命中；
// 完成后要请本窗重绘一次，否则占位会一直挂着。
func TestOvThumbsCaches(t *testing.T) {
	t.Parallel()
	store := &byteBlobs{data: pngBytes(t, 40, 40, color.NRGBA{R: 0x20, G: 0x80, B: 0xc0, A: 0xff})}
	th := newOvThumbs()
	ref := imgRef{blob: &conversation.BlobRef{Hash: "h1", MIME: "image/png", Name: "a.png"}, name: "a.png"}
	var invals atomic.Int32
	inval := func() { invals.Add(1) }

	if got := th.get(ref, store, inval); got != nil {
		t.Fatal("首次调用应返回 nil（解码在后台）")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := th.get(ref, store, inval); got != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("缩略图迟迟没落地")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if invals.Load() == 0 {
		t.Fatal("解码完成后没请本窗重绘（占位会一直挂着）")
	}
	if got := th.get(ref, store, inval); got == nil {
		t.Fatal("落地后同一键应直接命中")
	}
}
