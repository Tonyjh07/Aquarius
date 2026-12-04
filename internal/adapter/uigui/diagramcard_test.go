package uigui

// diagramcard_test.go 图块重画钮（MERMAID-2 手动入口）：点击能落到实处，叠了按钮
// 也不改变块宽（否则气泡宽度会跟着变，图的居中偏移也跟着漂）。

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/widget"
)

// TestDiagFixButtonClick 按下再抬起 → onFix 恰好一次。
func TestDiagFixButtonClick(t *testing.T) {
	t.Parallel()
	th := testTheme()
	src := new(input.Router)
	gtx, ops := frameGtxSize(src.Source(), 200, 60)
	n := 0
	dc := &diagCard{btn: new(widget.Clickable), onFix: func() { n++ }}
	frame := func() {
		ops.Reset()
		diagFixButton(gtx, th, dc)
		src.Frame(ops)
	}
	pos := f32.Pt(40, 16)
	frame()
	src.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 3, Source: pointer.Mouse})
	frame()
	src.Queue(pointer.Event{Kind: pointer.Release, Position: pos,
		PointerID: 3, Source: pointer.Mouse})
	frame()
	if n != 1 {
		t.Fatalf("点击触发 %d 次，want 1", n)
	}
}

// TestDiagFixButtonNilSafe 没有交互态（离屏、草稿、公式源码回落）时不画也不崩。
func TestDiagFixButtonNilSafe(t *testing.T) {
	t.Parallel()
	th := testTheme()
	src := new(input.Router)
	gtx, _ := frameGtxSize(src.Source(), 200, 60)
	if d := diagFixButton(gtx, th, nil); d.Size != (image.Point{}) {
		t.Fatalf("nil 交互态应返回空尺寸，得到 %v", d.Size)
	}
}

// TestDiagramOrdinals 序号与 app 侧 mermaidFences 同口径：不支持的图（落成源码卡）也占号，
// 普通代码块与正文不占。错号会让按钮重画到前一块。
func TestDiagramOrdinals(t *testing.T) {
	t.Parallel()
	blocks := []mdBlock{
		{kind: mdPara, text: "前言"},
		{kind: mdDiagram, lang: "mermaid", text: diagramFlow},
		{kind: mdCode, lang: "go", text: "fmt.Println()"},
		{kind: mdCode, lang: "mermaid", text: "mindmap\n  root((x))", note: "unsupported"},
		{kind: mdCode, lang: "mmd", text: ""},
	}
	want := []int{0, 1, 0, 2, 3}
	got := diagramOrdinals(blocks)
	if len(got) != len(want) {
		t.Fatalf("长度 = %d，want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 块序号 = %d，want %d（全部：%v）", i, got[i], want[i], got)
		}
	}
}

// TestDiagramBlockWidthWithFix 叠上按钮后块宽仍按可用宽报——按钮是叠加层，
// 不参与宽度计算（参与的话气泡会被按钮撑宽，居中偏移随之漂移）。
func TestDiagramBlockWidthWithFix(t *testing.T) {
	t.Parallel()
	th := testTheme()
	src := new(input.Router)
	gtx, _ := frameGtxSize(src.Source(), 400, 300)
	dc := &diagCard{btn: new(widget.Clickable)}
	d := mdDiagramLayout(gtx, th, diagramFlow, nil, 0, image.Point{}, dc)
	if d.Size.X != gtx.Constraints.Max.X {
		t.Fatalf("块宽 = %d，应占满可用宽 %d", d.Size.X, gtx.Constraints.Max.X)
	}
	if d.Size.Y <= 0 {
		t.Fatal("块高应大于 0")
	}
}
