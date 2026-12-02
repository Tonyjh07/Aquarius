package uigui

// codecard_test.go 代码卡顶栏（D365）：语言标签从围栏信息来、复制交出去的是源码、
// 顶栏只在有语言或有交互态时画。

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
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
