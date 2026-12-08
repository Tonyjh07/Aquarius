package uigui

// rowmemo_test.go 排版记忆（PERF）的语义：命中只复用尺寸，绘制前补排；内容变即换键；
// 有交互态的块不进缓存；视口外的行只留文本与 rune 数，视觉几何交给可见行。

import (
	"testing"

	"gioui.org/io/input"
)

// memoRow 造一条助手条目（原文与 md 一致）。
func memoRow(u *UI, bi int, src string) blockView {
	return blockView{kind: blockAssistant, bi: bi, raw: src, md: u.mdBlocks(src)}
}

// TestRowMemoHitsOnSecondFrame 同一行第二帧应命中：尺寸相同，且标记为 memo（宏还没录）。
func TestRowMemoHitsOnSecondFrame(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	gtx, _ := frameGtxSize(input.Source{}, 900, 700)
	it := memoRow(u, 0, "第一段。\n\n第二段。")

	first := u.measureMemo(gtx, it, 900, &rowSel{u: u, n: it.selCount()})
	if first.memo {
		t.Fatal("首帧应真排版（缓存还没建）")
	}
	second := u.measureMemo(gtx, it, 900, &rowSel{u: u, n: it.selCount()})
	if !second.memo {
		t.Fatal("次帧应命中排版记忆")
	}
	if second.dims != first.dims {
		t.Fatalf("命中尺寸 = %v，want %v", second.dims, first.dims)
	}
}

// TestRowMemoInvalidatesOnContentChange 原文变了就换键——同长替换也不能命中旧高度。
func TestRowMemoInvalidatesOnContentChange(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	gtx, _ := frameGtxSize(input.Source{}, 900, 700)
	src := "一行字"
	u.measureMemo(gtx, memoRow(u, 3, src), 900, &rowSel{u: u, n: 1})

	// 同一块序、同一长度、只改内容：键里的原文不同，必须重排。
	changed := memoRow(u, 3, "另一行")
	got := u.measureMemo(gtx, changed, 900, &rowSel{u: u, n: 1})
	if got.memo {
		t.Fatal("内容变了仍命中排版记忆")
	}
}

// TestRowMemoSkipsStatefulBlocks 有开合状态的块不进缓存：思考（折叠/展开）、工具 chip、
// 命令条、Turn 摘要——它们的行高随交互态变，状态漏在键外就是一张错的行高。
func TestRowMemoSkipsStatefulBlocks(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	for _, it := range []blockView{
		{kind: blockThinking, bi: 0, text: "想了很久"},
		{kind: blockTool, bi: 1, chip: &toolChip{name: "shell"}},
		{kind: blockCommand, bi: 2, cmds: []cmdEntry{{cmd: "/help"}}},
		{kind: blockTurn, bi: 3, turn: &turnView{slot: 3}},
		{kind: blockAssistant, bi: 4, raw: "流式草稿", live: true},
	} {
		if _, ok := u.memoKey(it, 900); ok {
			t.Fatalf("kind=%d 不该进排版记忆", it.kind)
		}
	}
}

// TestOffscreenRowsKeepTextOnlyGeometry 视口外的行只写文本与 rune 数：跨度计算与整条
// 复制仍可用，行盒/逐 rune 盒留给可见行（否则上帧的盒会留在滚动后的新位置上）。
func TestOffscreenRowsKeepTextOnlyGeometry(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	for i := 0; i < 12; i++ {
		u.m.add(blockAssistant, perfAssistText(i))
	}
	gtx, _ := frameGtxSize(input.Source{}, 600, 320)
	u.layout(gtx)

	var offscreenText, onscreenGeom int
	for i := range u.keyRects {
		g := &u.keyRects[i]
		if !g.laid || g.text == "" {
			continue
		}
		if g.rect.Empty() {
			offscreenText++
			if len(g.lines) != 0 {
				t.Fatalf("视口外键 %d 不该留行盒（%d 条）", i, len(g.lines))
			}
			continue
		}
		onscreenGeom++
	}
	if offscreenText == 0 {
		t.Fatal("这份夹具应有视口外的键（否则测不到裁剪）")
	}
	if onscreenGeom == 0 {
		t.Fatal("视口内应有带几何的键")
	}
}
