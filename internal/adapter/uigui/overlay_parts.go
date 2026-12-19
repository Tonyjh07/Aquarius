package uigui

// overlay_parts.go 遮罩的「分片」页签（D378，HIST-1）：按节点 `Content` 原序逐片铺开
// 思考、正文、工具调用与结果、附件、服务端块。
//
// 为什么单独一页而不是改「呈现」：呈现页的源码是 `NodeText`（PartText 拼成的一段），
// 思考与工具分片在那里**根本不存在**——想看出「它先想了什么、调了什么、拿到什么」，
// 只有按分片还原这一条路。
//
// 为什么只读：保存路径是 `/edit <id> <整段正文>`，结构一旦拼平成一段文本，工具调用与
// 思考分片就没了（D107 缺省合段的语义）。所以本页不提供编辑器，也不参与提交——想改
// 仍切回「源码」页，那里改的是正文那一段，不会损坏分片结构。
//
// 开合状态按**节点**缓存在 historyState.partFolds（关掉遮罩再开仍保持）：思考与工具
// 详情默认收起是本页的常态，逐片点开是用户的视图选择，不该被一次关闭清掉。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// prepareParts 开卡时定型分片页的状态：控件按片数定长、正文分片预解析、开合表挂到
// 节点缓存上。另外把「没有正文只有分片」的节点（纯工具轮、纯图消息）直接开在本页——
// 那种节点的呈现页是一张空卡。
func (ov *overlayState) prepareParts(st *historyState) {
	ov.partRows = make([]*widget.Clickable, len(ov.parts))
	ov.partBlocks = make([][]mdBlock, len(ov.parts))
	for i, p := range ov.parts {
		ov.partRows[i] = new(widget.Clickable)
		if p.Text != "" {
			// 正文与文档提取文本都按 markdown 铺（与呈现页同一套规则）。思考/转写不走
			// 这里：它们是模型的中间产物，按纯文本铺更忠实，也不该把 `#` 当标题。
			if p.Kind == conversation.PartText || p.Kind == conversation.PartDoc {
				ov.partBlocks[i] = mdBlocksCached(p.Text, &ov.cache)
			}
		}
	}
	if len(ov.parts) > 0 {
		ov.folds = st.partFolds[ov.id]
		if ov.folds == nil {
			ov.folds = map[int]bool{}
			st.partFolds[ov.id] = ov.folds
		}
	}
	if ov.page == overlayPageRendered && strings.TrimSpace(ov.src) == "" && ov.hasPartsTab() {
		ov.page = overlayPageParts
	}
}

// hasPartsTab 分片页签是否出现：一条消息只有一个正文分片时，「分片」与「呈现」是同一
// 份内容——多一个页签只是噪音；有任何别的分片（思考/工具/附件/服务端），或者正文本身
// 分了好几片，才值得单独一页。
func (ov *overlayState) hasPartsTab() bool {
	if len(ov.parts) > 1 {
		return true
	}
	return len(ov.parts) == 1 && ov.parts[0].Kind != conversation.PartText
}

// partClicks 分片页的逐片开合与图片点击（只处理可折叠的片；正文与附件行不参与开合）。
func (ov *overlayState) partClicks(gtx layout.Context, u *UI) {
	changed := false
	for i, c := range ov.partRows {
		if i >= len(ov.parts) || !partFoldable(ov.parts[i]) {
			continue
		}
		if c.Clicked(gtx) {
			ov.folds[i] = !ov.folds[i]
			changed = true
		}
	}
	ov.partImageClick(gtx, u) // 图片格：点开预览次窗（投主窗，见 overlay_partimg.go）
	if changed {
		wakeFrame(gtx)
	}
}

// partFoldable 该片是否带「收起 / 展开」的详情：思考正文、工具的参数与结果、文档提取
// 文本或音频转写、服务端块原文。正文与图片/纯附件行没有可收的东西。
func partFoldable(p port.PartView) bool {
	switch {
	case p.Kind == conversation.PartThinking, p.Kind == conversation.PartTool,
		p.Kind == conversation.PartServer, p.Kind == conversation.PartInject:
		return true
	case p.Att != nil && p.Text != "":
		return true
	}
	return false
}

// partsBody 分片页的内容区（竖向可滚；每片之间留 8dp）。
func (ov *overlayState) partsBody(gtx layout.Context, th *material.Theme, u *UI) layout.Dimensions {
	if len(ov.parts) == 0 {
		l := material.Caption(th, i18n.T("ui.overlay.parts.empty"))
		l.Color = paperOf().text2
		return l.Layout(gtx)
	}
	return ov.partList.Layout(gtx, len(ov.parts), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return ov.partItem(gtx, th, u, i)
		})
	})
}

// partItem 单个分片：按种类选铺法。顺序就是节点里的原序，不加任何分组。
func (ov *overlayState) partItem(gtx layout.Context, th *material.Theme, u *UI, i int) layout.Dimensions {
	p := ov.parts[i]
	switch p.Kind {
	case conversation.PartThinking:
		return ov.partSection(gtx, th, i, ov.thinkTitle(i, p), func(gtx layout.Context) layout.Dimensions {
			l := material.Body2(th, p.Text)
			l.Color = paperOf().text2
			return l.Layout(gtx)
		})
	case conversation.PartTool:
		if p.Tool == nil {
			return layout.Dimensions{}
		}
		return ov.toolPart(gtx, th, u, i, p.Tool)
	case conversation.PartServer:
		if p.Server == nil {
			return layout.Dimensions{}
		}
		return ov.serverPart(gtx, th, i, p.Server)
	case conversation.PartInject:
		if p.Inject == nil {
			return layout.Dimensions{}
		}
		return ov.injectPart(gtx, th, i, p.Inject)
	}
	if p.Att != nil {
		return ov.attPart(gtx, th, u, i, p)
	}
	return ov.textPart(gtx, th, i)
}

// textPart 正文分片：与呈现页同一套 markdown 渲染（代码卡按 1000+片序 缓存，避免与
// 呈现页的块序撞键）。
func (ov *overlayState) textPart(gtx layout.Context, th *material.Theme, i int) layout.Dimensions {
	blocks := ov.partBlocks[i]
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		flexItems(blocks, func(gtx layout.Context, j int) layout.Dimensions {
			var cc *codeCard
			if blocks[j].kind == mdCode {
				cc = ov.cards.card(codeKey{bi: 1000 + i, i: j})
			}
			w := mdBlockWidgetTh(th, blocks[j], nil, 0, image.Point{}, cc, nil)
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, w)
		})...)
}

// flexItems 把逐块渲染器包成 Rigid 子项序列（layout.Flex 不接受回调列表）。
func flexItems[T any](items []T, fn func(gtx layout.Context, i int) layout.Dimensions) []layout.FlexChild {
	out := make([]layout.FlexChild, len(items))
	for i := range items {
		i := i
		out[i] = layout.Rigid(func(gtx layout.Context) layout.Dimensions { return fn(gtx, i) })
	}
	return out
}

// partSection 标题行 +（展开时）正文：「思考」与「文档提取 / 音频转写」共用。
// 收起时只留标题行，展开才铺正文——长思考不该把后面几条分片全挤出视野。
func (ov *overlayState) partSection(gtx layout.Context, th *material.Theme, i int, title string,
	body layout.Widget) layout.Dimensions {
	open := ov.folds[i]
	cl := ov.partRows[i]
	head := cl.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Caption(th, title)
		l.Color = paperOf().text2
		return l.Layout(gtx)
	})
	if !open {
		return head
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return head }),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, body)
		}),
	)
}

// thinkTitle 思考片的标题行：「▸ 思考 · 123 字」（▾ = 已展开）。
func (ov *overlayState) thinkTitle(i int, p port.PartView) string {
	arrow := "▸"
	if ov.folds[i] {
		arrow = "▾"
	}
	return arrow + " " + i18n.Tf("ui.overlay.parts.thinking", "n", runeLen(p.Text))
}

// toolPart 工具片：头部与主窗 chip 同一套文案（▸ 🔧 名称 · 参数首行 · 状态），展开体
// = 参数全文 + 结果。与主窗的区别只有一处：这里不挂「运行中」的动画与确认问答——
// 历史节点是定稿后的样子，不承载进行中的交互。
func (ov *overlayState) toolPart(gtx layout.Context, th *material.Theme, u *UI, i int, tp *port.ToolPartView) layout.Dimensions {
	open := ov.folds[i]
	c := &toolChip{name: tp.Name, args: tp.Args, done: tp.Done, ok: tp.OK, result: tp.Result}
	title := chipHeaderText(c, open)
	return ov.partSection(gtx, th, i, title, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{}
		if strings.TrimSpace(tp.Args) != "" {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return overlayMono(th, tp.Args, paperOf().text2).Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout))
		}
		mark := i18n.T("ui.chat.chip_result_ok")
		if !tp.Done {
			mark = i18n.T("ui.overlay.parts.tool_unrun")
		} else if !tp.OK {
			mark = i18n.T("ui.chat.chip_result_fail")
		}
		children = append(children,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Caption(th, mark)
				l.Color = paperOf().text3
				return l.Layout(gtx)
			}))
		if tp.Done {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Body2(th, tp.Result)
					l.Color = paperOf().text2
					return l.Layout(gtx)
				}))
		}
		// 工具产出的图（D169）：排在结果之后，点开看原图（D379）。
		if ov.imageCount(i) > 0 {
			children = append(children,
				layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return ov.imageFlow(gtx, th, u, i, imgChipCellDp)
				}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

// injectPart 轮内注入分片：标题行与注入卡同款类别文案，展开体铺载荷文本。
func (ov *overlayState) injectPart(gtx layout.Context, th *material.Theme, i int, ip *port.InjectPartView) layout.Dimensions {
	arrow := "▸"
	if ov.folds[i] {
		arrow = "▾"
	}
	return ov.partSection(gtx, th, i, arrow+" "+injectTitle(ip.Source), func(gtx layout.Context) layout.Dimensions {
		if strings.TrimSpace(ip.Text) == "" {
			return layout.Dimensions{}
		}
		l := material.Body2(th, ip.Text)
		l.Color = paperOf().text2
		return l.Layout(gtx)
	})
}

// serverPart 服务端工具块（D310）：标题行写工具名与标题，展开体 = 链接 + 原文。
// 原文原样铺（等宽），不做任何美化——它是回传给服务端的那段加密块的可见外壳。
func (ov *overlayState) serverPart(gtx layout.Context, th *material.Theme, i int, sp *port.ServerPartView) layout.Dimensions {
	arrow := "▸"
	if ov.folds[i] {
		arrow = "▾"
	}
	title := arrow + " " + i18n.Tf("ui.overlay.parts.server", "tool", sp.Tool)
	if sp.Title != "" {
		title += " · " + sp.Title
	}
	return ov.partSection(gtx, th, i, title, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{}
		if sp.URL != "" {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					l := material.Caption(th, sp.URL)
					l.Color = paperOf().text2
					return l.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return overlayMono(th, prettyRaw(sp.Raw), paperOf().text3).Layout(gtx)
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

// attPart 附件片：图片 = 缩略图 + 名字/大小两行（点缩略图看原图，D379）；其余 = 一行
// 「种类 · 名字 · 大小」，文档提取文本与音频转写按同「思考」的规则可展开（默认收起——
// 提取文本动辄上万字）。
func (ov *overlayState) attPart(gtx layout.Context, th *material.Theme, u *UI, i int, p port.PartView) layout.Dimensions {
	a := p.Att
	row := func(gtx layout.Context) layout.Dimensions {
		l := material.Caption(th, i18n.Tf("ui.overlay.parts.attach",
			"kind", i18n.T("ui.overlay.parts.kind."+string(a.Kind)), "name", a.Name,
			"size", partSizeLabel(a.Size)))
		l.Color = paperOf().text2
		return l.Layout(gtx)
	}
	if ov.imageCount(i) > 0 && p.Text == "" {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return ov.imageCell(gtx, th, u, partImgKey{part: i}, gtx.Dp(imgChipCellDp), gtx.Dp(imgCornerDp))
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				name := material.Caption(th, a.Name)
				name.Color = paperOf().text2
				name.MaxLines, name.Truncator = 1, "…"
				meta := material.Caption(th, i18n.Tf("ui.overlay.parts.attach_meta",
					"kind", i18n.T("ui.overlay.parts.kind."+string(a.Kind)), "mime", a.MIME,
					"size", partSizeLabel(a.Size)))
				meta.Color = paperOf().text3
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(name.Layout),
					layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
					layout.Rigid(meta.Layout))
			}))
	}
	if p.Text == "" {
		return row(gtx)
	}
	open := ov.folds[i]
	head := ov.partRows[i].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				arrow := "▸"
				if open {
					arrow = "▾"
				}
				l := material.Caption(th, arrow)
				l.Color = paperOf().text2
				return layout.Inset{Right: unit.Dp(4)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(row))
	})
	if !open {
		return head
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return head }),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return ov.partTextBody(gtx, th, p, i)
			})
		}),
	)
}

// partTextBody 附件片附带文本的铺法：文档按 markdown（提取文本就是正文的形态），
// 音频转写按纯文本（ASR 输出里的换行不是 markdown 结构）。
func (ov *overlayState) partTextBody(gtx layout.Context, th *material.Theme, p port.PartView, i int) layout.Dimensions {
	if p.Kind != conversation.PartDoc {
		l := material.Body2(th, p.Text)
		l.Color = paperOf().text2
		return l.Layout(gtx)
	}
	blocks := ov.partBlocks[i]
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, flexItems(blocks,
		func(gtx layout.Context, j int) layout.Dimensions {
			var cc *codeCard
			if blocks[j].kind == mdCode {
				cc = ov.cards.card(codeKey{bi: 1000 + i, i: j})
			}
			return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx,
				mdBlockWidgetTh(th, blocks[j], nil, 0, image.Point{}, cc, nil))
		})...)
}

// overlayMono 等宽小字（参数、原始 JSON）：与主窗 chip 展开体同一档字号。
func overlayMono(th *material.Theme, text string, c color.NRGBA) material.LabelStyle {
	s := material.Body2(th, text)
	s.Font = codeFont()
	s.TextSize = th.TextSize * 13.0 / 16.0
	s.Color = c
	return s
}

// prettyRaw 原始 JSON 缩进后展示；不是合法 JSON 就原样返回（不吞内容）。
func prettyRaw(raw string) string {
	if !json.Valid([]byte(raw)) {
		return raw
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err != nil {
		return raw
	}
	return buf.String()
}

// runeLen 字符数（思考标题用；按 rune 数而不是字节数，中文才不会被算成三倍）。
func runeLen(s string) int { return len([]rune(strings.TrimSpace(s))) }

// partSizeLabel 附件大小的人读写法（1.2 MB / 340 KB / 512 B）。
func partSizeLabel(n int64) string {
	switch {
	case n <= 0:
		return "-"
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
}
