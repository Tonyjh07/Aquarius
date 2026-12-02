package uigui

// codecard_test.go 代码卡顶栏（D365）：语言标签从围栏信息来、复制交出去的是源码、
// 顶栏只在有语言或有交互态时画。

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
)

// TestCodeCardHeadOnlyWhenNeeded 顶栏的高度只留给「有语言标签」或「有复制钮」的卡：
// 两种都没有（公式排不出来的源码回落卡）时，卡就是原来那张纯正文小卡。
func TestCodeCardHeadOnlyWhenNeeded(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	gtx, _ := frameGtx(input.Source{})
	gtx.Constraints = layout.Constraints{Max: image.Pt(400, 400)}

	plain := mdCodeCard(gtx, u.th, mdBlock{kind: mdCode, text: "x := 1"}, nil, 0, image.Point{}, nil)
	tagged := mdCodeCard(gtx, u.th, mdBlock{kind: mdCode, lang: "go", text: "x := 1"}, nil, 0,
		image.Point{}, nil)
	if d := tagged.Size.Y - plain.Size.Y; d != 31 {
		t.Fatalf("顶栏 + 分隔线 = %d 行高, want 31（顶栏 30 + hairline 1）", d)
	}
	if tagged.Size.X < plain.Size.X {
		t.Fatalf("带语言的卡宽 %d 小于纯正文 %d", tagged.Size.X, plain.Size.X)
	}

	// 空语言 + 有交互态：顶栏仍在（复制钮要有一个落脚处）。
	btnOnly := mdCodeCard(gtx, u.th, mdBlock{kind: mdCode, text: "x := 1"}, nil, 0,
		image.Point{}, u.codeCards.card(codeKey{}))
	if btnOnly.Size.Y != tagged.Size.Y {
		t.Fatalf("只有复制钮的卡高 %d, want %d", btnOnly.Size.Y, tagged.Size.Y)
	}
}

// TestCodeCardCopyButton 真指针点右上角的复制钮：剪贴板拿到的是**源码**（没有围栏、
// 没有渲染标记），点一次只交一次。
func TestCodeCardCopyButton(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	src := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}"
	u.m.addMsg(blockAssistant, "```go\n"+src+"\n```", "a1")
	var got []string
	u.codeCards.write = func(_ layout.Context, text string) { got = append(got, text) }

	q := new(input.Router)
	bubbleFrame(q, u)
	if len(u.keyRects) != 1 {
		t.Fatalf("代码块应占 1 枚行选键, got %d", len(u.keyRects))
	}

	// 正文原点 + 按钮相对偏移 = 按钮在窗口里的位置（顶栏高度不必在测试里重算）。
	cc := u.codeCards.card(codeKey{bi: 0, i: 0})
	if cc == nil || cc.hit.Empty() {
		t.Fatalf("复制钮没有落到几何上: %+v", cc)
	}
	at := rectCenterI(cc.hit.Add(u.keyRects[0].rect.Min))
	q.Queue(ovPointer(pointer.Move, at.X, at.Y))
	q.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(at.X), float32(at.Y)),
		PointerID: 9, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary})
	q.Queue(ovPointer(pointer.Release, at.X, at.Y))
	bubbleFrame(q, u)
	bubbleFrame(q, u)

	if len(got) != 1 || got[0] != src {
		t.Fatalf("复制内容 = %q（%d 次）, want 源码原文", got, len(got))
	}
}

// TestCodeCardLangFromFence 语言标签取围栏信息：写了就有、没写就空（缩进代码块没有
// 围栏信息，不该被补成某个默认值）。
func TestCodeCardLangFromFence(t *testing.T) {
	t.Parallel()
	blocks := parseMarkdown("```python\nprint(1)\n```\n\n    indented\n")
	if len(blocks) != 2 {
		t.Fatalf("块数 = %d, want 2", len(blocks))
	}
	if blocks[0].kind != mdCode || blocks[0].lang != "python" {
		t.Fatalf("围栏块 = %+v, want lang=python", blocks[0])
	}
	if blocks[1].kind != mdCode || blocks[1].lang != "" {
		t.Fatalf("缩进块 = %+v, want 空语言", blocks[1])
	}
}

// TestCodeCardScrollsLongLines 长行不折行：卡宽夹在可用宽里，多出来的部分靠横向滚动。
// Shift + 竖轮按浏览器的约定当横向（Windows 鼠标只有竖轮），不按 Shift 的竖轮不横向动。
func TestCodeCardScrollsLongLines(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	long := "var veryLongVariableName = someFunction(aaaaaaaaaa, bbbbbbbbbb, cccccccccc, dddddddddd)"
	u.m.addMsg(blockAssistant, "```go\n"+long+"\n```", "a1")

	q := new(input.Router)
	bubbleFrame(q, u)
	cc := u.codeCards.card(codeKey{bi: 0, i: 0})
	if cc == nil || cc.maxX <= 0 {
		t.Fatalf("长行应产生可滚动量, maxX = %d", cc.maxX)
	}
	if n := len(u.keyRects); n != 1 || len(u.keyRects[0].boxes) == 0 {
		t.Fatalf("代码块应有自产几何, keyRects = %d", n)
	}
	at := rectCenterI(u.keyRects[0].rect)
	before := u.keyRects[0].boxes[0].Min.X

	// 竖轮、不按 Shift：不动横向（那是转写区的滚动）。
	q.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(float32(at.X), float32(at.Y)),
		Scroll: f32.Pt(0, 30), PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	if cc.scrollX != 0 {
		t.Fatalf("不按 Shift 的竖轮不该横向滚动, scrollX = %d", cc.scrollX)
	}

	// Shift + 竖轮：横向滚，内容左移，几何跟着走。
	q.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(float32(at.X), float32(at.Y)),
		Scroll: f32.Pt(0, 30), Modifiers: key.ModShift, PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	if cc.scrollX <= 0 {
		t.Fatalf("Shift+竖轮应横向滚动, scrollX = %d", cc.scrollX)
	}
	if after := u.keyRects[0].boxes[0].Min.X; after >= before {
		t.Fatalf("滚动后几何没跟着左移: %d → %d", before, after)
	}
	if cc.scrollX > cc.maxX {
		t.Fatalf("滚动量越界: %d > %d", cc.scrollX, cc.maxX)
	}

	// 反向滚回去：夹在 0，不出现负偏移。
	for i := 0; i < 3; i++ {
		q.Queue(pointer.Event{Kind: pointer.Scroll, Position: f32.Pt(float32(at.X), float32(at.Y)),
			Scroll: f32.Pt(-200, 0), PointerID: 9, Source: pointer.Mouse})
		bubbleFrame(q, u)
	}
	if cc.scrollX != 0 {
		t.Fatalf("回滚到底应停在 0, scrollX = %d", cc.scrollX)
	}
}

// TestCodeCardSelectionCopies 换成自产几何（D366）之后，代码块的拖选与复制照旧：
// 键文本就是显示出来的那段源码（Tab 按显示规则展开成空格），点哪一行就落在哪一行。
func TestCodeCardSelectionCopies(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	src := "func main() {\n\tprintln(42)\n}"
	u.m.addMsg(blockAssistant, "```go\n"+src+"\n```", "a1")
	q := new(input.Router)
	selFrame(q, u)

	g := u.keyRects[0]
	if !g.own || g.rect.Empty() {
		t.Fatalf("代码键几何 = %+v, want 自绘且铺开", g)
	}
	want := "func main() {\n    println(42)\n}" // Tab 展开成 4 个空格（显示规则）
	if got := u.keyText(0); got != want {
		t.Fatalf("键文本 = %q, want %q", got, want)
	}

	u.sel.active = true
	u.sel.anchor = selPoint{key: 0, rune: 0}
	u.sel.focus = selPoint{key: 0, rune: g.nrunes}
	u.selSpansBuf = u.selSpans()
	if got := u.selText(); got != want {
		t.Fatalf("整块复制 = %q, want %q", got, want)
	}

	// caret：第一行行首的盒子里点一下，落点是 0；第二行的盒子不参与这一下。
	if got := u.caretIn(0, image.Pt(g.boxes[0].Min.X+1, g.boxes[0].Min.Y+1)); got != 0 {
		t.Fatalf("第一行行首落点 = %d, want 0", got)
	}
}

// TestCodeCardBarDrag 拖动卡底滚动条：按在右端 = 滚到底，按在左端 = 回到 0，
// 命中面比 3dp 的条本身高（按不准的条等于不能拖）。
func TestCodeCardBarDrag(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	long := "var veryLongVariableName = someFunction(aaaaaaaaaa, bbbbbbbbbb, cccccccccc, dddddddddd)"
	u.m.addMsg(blockAssistant, "```go\n"+long+"\n```", "a1")
	q := new(input.Router)
	bubbleFrame(q, u)

	cc := u.codeCards.card(codeKey{bi: 0, i: 0})
	if cc == nil || cc.barHit.Empty() {
		t.Fatalf("滚动条没落到几何上: %+v", cc)
	}
	bar := cc.barHit.Add(u.keyRects[0].rect.Min)
	mid := (bar.Min.Y + bar.Max.Y) / 2

	q.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(bar.Max.X-2), float32(mid)),
		Buttons: pointer.ButtonPrimary, PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	if cc.scrollX != cc.maxX {
		t.Fatalf("按在条右端应滚到底: scrollX = %d, maxX = %d", cc.scrollX, cc.maxX)
	}
	q.Queue(pointer.Event{Kind: pointer.Release, Position: f32.Pt(float32(bar.Max.X-2), float32(mid)),
		PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)

	q.Queue(pointer.Event{Kind: pointer.Press, Position: f32.Pt(float32(bar.Min.X+2), float32(mid)),
		Buttons: pointer.ButtonPrimary, PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	if cc.scrollX != 0 {
		t.Fatalf("按在条左端应回到 0: scrollX = %d", cc.scrollX)
	}
}

// TestCodeCardMiddleDrag 中键按住拖动 = 抓住内容平移：向左拖看到右边，向右拖回来。
// 主键不参与（那是选择的地盘），抬手后状态复位。
func TestCodeCardMiddleDrag(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	long := "var veryLongVariableName = someFunction(aaaaaaaaaa, bbbbbbbbbb, cccccccccc, dddddddddd)"
	u.m.addMsg(blockAssistant, "```go\n"+long+"\n```", "a1")
	q := new(input.Router)
	bubbleFrame(q, u)

	cc := u.codeCards.card(codeKey{bi: 0, i: 0})
	if cc == nil || cc.maxX <= 0 {
		t.Fatalf("长行应可横向滚, maxX = %d", cc.maxX)
	}
	at := rectCenterI(u.keyRects[0].rect)
	start := f32.Pt(float32(at.X), float32(at.Y))

	q.Queue(pointer.Event{Kind: pointer.Press, Position: start,
		Buttons: pointer.ButtonTertiary, PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	// 往左拖 40px：内容跟着手走，看到右边。
	// 拖动由 Move 合成（Drag 不能直接入队：Gio 的路由只接受原始输入事件）。
	q.Queue(pointer.Event{Kind: pointer.Move, Position: start.Sub(f32.Pt(40, 0)),
		Buttons: pointer.ButtonTertiary, PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	if cc.scrollX != 40 {
		t.Fatalf("中键左拖 40px 应滚 40px, scrollX = %d", cc.scrollX)
	}
	q.Queue(pointer.Event{Kind: pointer.Release, Position: start.Sub(f32.Pt(40, 0)),
		PointerID: 9, Source: pointer.Mouse})
	bubbleFrame(q, u)
	if cc.pan {
		t.Fatal("抬手后应退出拖动态")
	}
}
