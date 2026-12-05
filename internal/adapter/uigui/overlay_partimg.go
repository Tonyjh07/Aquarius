package uigui

// overlay_partimg.go 分片页里的图片（D379，HIST-2）：附件图与工具产出的图都出缩略图，
// 点击走主窗那份预览次窗（D207：适配窗口 + 滚轮缩放 + 拖动平移 + 另存）。
//
// 缩略图**不复用主窗那份缓存**：`u.ensureImg` / `u.imgLookup` 是主窗事件循环独占的
// map，从本窗 goroutine 读写就是数据竞争。这里自带一份 `ovThumbs`：后台 goroutine 只
// 读字节、只解码，结果经互斥锁存进表，完成后请本窗重绘（`winmgr` 注入的 `invalidate`）。
// 缓存挂在 `historyState` 上，关遮罩再开不必重解同一张图。
//
// 开预览窗不能在本窗 goroutine 里直接做（`u.imageView` 的原子槽可以写，但 `wins.openWin`
// 归主窗事件循环）：点格子只投一条 `openImageMsg`。

import (
	"context"
	"image"
	"sync"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// partImgKey 分片页里一张图的身份：片序 + 该片内的图序（附件片恒 0，工具片按结果里的
// 出现序）。只在本窗内做点击件缓存键，不出帧。
type partImgKey struct{ part, img int }

// ovThumbs 分片页的缩略图缓存（D379）：规则与主窗那份同源（内容寻址键、在途去重、
// 失败留墓碑以免每帧重解），差别只在锁——本窗没有「事件循环独占」的便利。
type ovThumbs struct {
	mu      sync.Mutex
	done    map[string]*thumbSrc
	loading map[string]bool
}

func newOvThumbs() *ovThumbs {
	return &ovThumbs{done: map[string]*thumbSrc{}, loading: map[string]bool{}}
}

// get 取缩略图；未就绪则起一次后台解码并返回 nil（本帧画占位）。
// inval = 本窗重绘请求：解码完成（成功或失败）后调用，否则占位会一直挂着。
func (t *ovThumbs) get(r imgRef, blobs port.AttachmentStore, inval func()) *thumbSrc {
	key := r.key()
	t.mu.Lock()
	if v, ok := t.done[key]; ok {
		t.mu.Unlock()
		return v
	}
	if t.loading[key] {
		t.mu.Unlock()
		return nil
	}
	t.loading[key] = true
	t.mu.Unlock()
	go func() {
		src := decodePartThumb(r, blobs)
		t.mu.Lock()
		delete(t.loading, key)
		if _, ok := t.done[key]; !ok {
			t.done[key] = src // nil 也存：解码不出来的图不再每帧重试
		}
		t.mu.Unlock()
		if inval != nil {
			inval()
		}
	}()
	return nil
}

// decodePartThumb 读字节 + 解码成方图（后台 goroutine；只读不可变输入）。
// 分片页的图一律已入库（历史节点里没有「还没入库的暂存路径项」）。
func decodePartThumb(r imgRef, blobs port.AttachmentStore) *thumbSrc {
	if r.blob == nil || r.blob.Hash == "" || blobs == nil {
		return nil
	}
	rc, err := blobs.Get(context.Background(), *r.blob)
	if err != nil || rc == nil {
		return nil
	}
	defer rc.Close()
	return loadThumbSide(rc, imgDecodePx, thumbMaxPixels)
}

// imgRefOf 分片页第 part 片的第 img 张图 → 转写区引用；不是图或越界 = ok false。
func (ov *overlayState) imgRefOf(part, img int) (imgRef, bool) {
	if part < 0 || part >= len(ov.parts) {
		return imgRef{}, false
	}
	p := ov.parts[part]
	if p.Att != nil {
		if img != 0 || p.Att.Kind != conversation.PartImage || p.Att.Hash == "" {
			return imgRef{}, false
		}
		a := p.Att
		return imgRef{
			blob: &conversation.BlobRef{Hash: a.Hash, MIME: a.MIME, Name: a.Name, Size: a.Size},
			name: a.Name,
		}, true
	}
	if p.Tool != nil && img >= 0 && img < len(p.Tool.Images) {
		im := p.Tool.Images[img]
		if im.Hash == "" {
			return imgRef{}, false
		}
		return imgRef{
			blob: &conversation.BlobRef{Hash: im.Hash, MIME: im.MIME, Name: im.Name, Size: im.Size},
			name: im.Name,
		}, true
	}
	return imgRef{}, false
}

// imageCount 第 part 片有几张图可铺（附件片 0 或 1，工具片 = 结果里的图片数）。
func (ov *overlayState) imageCount(part int) int {
	if part < 0 || part >= len(ov.parts) {
		return 0
	}
	p := ov.parts[part]
	if p.Att != nil {
		if p.Att.Kind == conversation.PartImage && p.Att.Hash != "" {
			return 1
		}
		return 0
	}
	if p.Tool != nil {
		return len(p.Tool.Images)
	}
	return 0
}

// partImageClick 消费图片格的点击（分片页动作；点开预览次窗的主窗投递在这里）。
func (ov *overlayState) partImageClick(gtx layout.Context, u *UI) {
	for k, cl := range ov.imgClicks {
		if !cl.Clicked(gtx) {
			continue
		}
		ref, ok := ov.imgRefOf(k.part, k.img)
		if !ok {
			continue
		}
		if u != nil && u.inbox != nil {
			u.post(openImageMsg{ref: ref})
		}
	}
}

// imgClick 图片格点击件 get-or-create（按片序/图序缓存）。
func (ov *overlayState) imgClick(k partImgKey) *widget.Clickable {
	if ov.imgClicks == nil {
		ov.imgClicks = map[partImgKey]*widget.Clickable{}
	}
	if cl, ok := ov.imgClicks[k]; ok {
		return cl
	}
	cl := new(widget.Clickable)
	ov.imgClicks[k] = cl
	return cl
}

// imageCell 单张缩略图（方图 + 圆角裁剪；未就绪/解码失败 = 底板 + 名字占位）。
// 点击热区由本函数自己的点击件承载（与主窗 imgCell 同构，只是取图走本窗缓存）。
func (ov *overlayState) imageCell(gtx layout.Context, th *material.Theme, u *UI,
	k partImgKey, cell, radius int) layout.Dimensions {
	ref, ok := ov.imgRefOf(k.part, k.img)
	if !ok {
		return layout.Dimensions{}
	}
	var blobs port.AttachmentStore
	if u != nil {
		blobs = u.opts.Blobs
	}
	var inval func()
	if ov.inval != nil {
		inval = ov.inval
	}
	box := image.Rect(0, 0, cell, cell)
	return ov.imgClick(k).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		st := clip.UniformRRect(box, radius).Push(gtx.Ops)
		paint.Fill(gtx.Ops, paperOf().sunken)
		var thumb *thumbSrc
		if ov.thumbs != nil {
			thumb = ov.thumbs.get(ref, blobs, inval)
		}
		if thumb != nil {
			if src, ok := thumb.imageOp(); ok {
				drawFitted(gtx, box, src)
			}
		}
		st.Pop()
		if thumb == nil {
			l := material.Caption(th, imgPlaceholder(ref.name))
			l.Color = paperOf().text3
			l.MaxLines, l.Truncator = 1, "…"
			cs := gtx
			cs.Constraints = layout.Exact(box.Size())
			layout.Center.Layout(cs, l.Layout)
		}
		return layout.Dimensions{Size: box.Size()}
	})
}

// imageFlow 多张图自动换行（工具结果里的图）：与主窗 imgFlow 同一套排法，格子自带点击件。
func (ov *overlayState) imageFlow(gtx layout.Context, th *material.Theme, u *UI, part int, cellDp unit.Dp) layout.Dimensions {
	n := ov.imageCount(part)
	if n == 0 {
		return layout.Dimensions{}
	}
	cell := gtx.Dp(cellDp)
	gap := gtx.Dp(imgGapDp)
	radius := gtx.Dp(imgCornerDp)
	per := 1
	if maxW := gtx.Constraints.Max.X; maxW > cell {
		per = (maxW + gap) / (cell + gap)
	}
	if per > n {
		per = n
	}
	rows := (n + per - 1) / per
	for i := 0; i < n; i++ {
		x := (i % per) * (cell + gap)
		y := (i / per) * (cell + gap)
		off := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		ov.imageCell(gtx, th, u, partImgKey{part: part, img: i}, cell, radius)
		off.Pop()
	}
	return layout.Dimensions{Size: image.Pt(
		per*cell+(per-1)*gap, rows*cell+(rows-1)*gap)}
}
