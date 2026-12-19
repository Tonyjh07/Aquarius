package uigui

// diagramcard.go 图块右上角的「让 AI 重画」（MERMAID-2 手动入口，D368）。
//
// 自动回写只在「这一轮新写的图解析不了」时动手，且连续两次不成即停手。图语法过得了
// 解析、画出来却不对（同一个节点挂两条边、方向反了），或者自动回写已经停手，用户就
// 没有入口了——这枚按钮补的就是这个缺口：同一条注入，由用户点名，立刻起一轮。
//
// 为什么不做悬停显隐：本窗的 Hover 事件态不可靠（D85 实测 Enter 在 Move 下永不投递），
// 直采光标又要求按钮先有一块可见几何。悬停检测换来的是「有时显示有时不显示」，比
// 一枚常驻的小按钮更让人困惑，所以常驻、压得很淡。

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// diagFixInsetDp 按钮离块边角的距离：贴着角，但不压在框线上。
const diagFixInsetDp unit.Dp = 6

// diagCard 一块图的交互态：按钮 + 点击后要执行的动作（由转写区在构建时给出
// 节点 ID 与块序，界面这一层不认会话树）。
type diagCard struct {
	btn   *widget.Clickable
	onFix func()
}

// diagBtns 一个窗口里各图块的按钮态。键按块序（同 codeCard 规则）：块只增不减，
// 序即身份；清屏时整表丢掉，避免新内容继承旧按压态。
type diagBtns struct {
	m map[codeKey]*widget.Clickable
}

// btn 取（必要时新建）某块的按钮。主窗与设置窗各持一份，互不串。
func (d *diagBtns) btn(k codeKey) *widget.Clickable {
	if d.m == nil {
		d.m = map[codeKey]*widget.Clickable{}
	}
	if c := d.m[k]; c != nil {
		return c
	}
	c := new(widget.Clickable)
	d.m[k] = c
	return c
}

// reset 清屏时清空（同 codeCards.reset）。
func (d *diagBtns) reset() { d.m = nil }

// diagramOrdinals 给一条消息里每个 mermaid 围栏块编号（1 起，按文档顺序），非图块记 0。
//
// 口径必须与 app 侧 mermaidFences 一致：画成的图与不支持的图（落成带说明的源码卡）都
// 算一张。后者没有按钮，但照样占号——否则一条消息里 mindmap 排在 flowchart 前面时，
// 按钮传的 N 会让 /redraw 重画到前一块。
//
// 已知边界：引用块里的图两侧仍会错开（那份文本带 `> ` 前缀，app 侧扫不到）；自动回写
// 对引用块里的图同样扫不到，属同一条既有边界，不在这里单独补。
func diagramOrdinals(blocks []mdBlock) []int {
	out := make([]int, len(blocks))
	n := 0
	for i, b := range blocks {
		if b.kind == mdDiagram || (b.kind == mdCode && mdMermaidLang(b.lang)) {
			n++
			out[i] = n
		}
	}
	return out
}

// diagFixButton 画按钮并处理点击。dc 为 nil（离屏、公式源码回落、无节点 ID 的
// 草稿）时不画——点了也不知道该重画哪一条。
//
// 自己画底与描边而不是直接用 material.Button：浅色主题下二级面（#F4F6F9）与气泡底
// （近白）几乎同色，纯文字看着不像能点。1dp 描边是唯一在两种主题下都成立的分界，
// 又不至于把图上的一角压得很重。
func diagFixButton(gtx layout.Context, th *material.Theme, dc *diagCard) layout.Dimensions {
	if dc == nil || dc.btn == nil {
		return layout.Dimensions{}
	}
	if dc.btn.Clicked(gtx) && dc.onFix != nil {
		dc.onFix()
	}
	pp := paperOf()
	label := material.Caption(th, i18n.T("ui.diagram.redraw"))
	label.Color = pp.text2
	label.TextSize = paperNoteSp(th)
	inset := layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(9), Right: unit.Dp(9)}
	return dc.btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		macro := op.Record(gtx.Ops)
		d := inset.Layout(gtx, label.Layout)
		call := macro.Stop()
		r := gtx.Dp(unit.Dp(pp.rCtl))
		box := image.Rect(0, 0, d.Size.X, d.Size.Y)
		rr := clip.RRect{Rect: box, NW: r, NE: r, SW: r, SE: r}
		paint.FillShape(gtx.Ops, pp.sunken, rr.Op(gtx.Ops))
		p := rr.Path(gtx.Ops)
		paint.FillShape(gtx.Ops, pp.hairline,
			clip.Stroke{Path: p, Width: float32(gtx.Dp(unit.Dp(1)))}.Op())
		call.Add(gtx.Ops)
		return d
	})
}
