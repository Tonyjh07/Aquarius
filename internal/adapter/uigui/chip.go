package uigui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// chipJobCtl 运行中工具卡的「转后台 / 停止」与输出块「查看全文」点击件（按块序缓存）。
type chipJobCtl struct {
	detach widget.Clickable
	stop   widget.Clickable
	full   widget.Clickable
}

// chipJobCtl 第 i 块工具卡的按钮点击件 get-or-create。
func (u *UI) chipJobCtl(i int) *chipJobCtl {
	if u.chipJobCtls == nil {
		u.chipJobCtls = map[int]*chipJobCtl{}
	}
	c := u.chipJobCtls[i]
	if c == nil {
		c = &chipJobCtl{}
		u.chipJobCtls[i] = c
	}
	return c
}

// chipJobButtons 该工具卡是否显示任务操作按钮：仍未完成且已关联任务（TASK）。
func (u *UI) chipJobButtons(c *toolChip) bool {
	return c != nil && !c.done && c.jobID != "" && u.opts.Jobs != nil
}

// chipJobBtn 工具卡头部右侧的小字钮。
func (u *UI) chipJobBtn(gtx layout.Context, cl *widget.Clickable, label string, col color.NRGBA) layout.Dimensions {
	return cl.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Caption(u.th, label)
		l.Color = col
		l.MaxLines = 1
		return l.Layout(gtx)
	})
}

// chipClick 工具 chip 头部点击控件 get-or-create（D67：按块序缓存，块只增不减）。
func (u *UI) chipClick(i int) *widget.Clickable {
	for len(u.chipClicks) <= i {
		u.chipClicks = append(u.chipClicks, new(widget.Clickable))
	}
	return u.chipClicks[i]
}

// chipIsOpen chip 展开态（D67）：用户开合按块序缓存；正在被问的那块 chip 强制展开
// （权限问句不可折叠隐藏），应答后回落用户选择。排队等着的其它确认不展开——一次
// 十几条并行调用会把整屏铺满问句，正文全被挤出去。
func (u *UI) chipIsOpen(idx int, c *toolChip) bool {
	if c != nil && c.confirmQ != "" && c.confirmA == "" && u.m.confirm != nil && u.m.confirmChip == idx {
		return true
	}
	return u.chipOpen[idx]
}

// chipHeaderText chip 头部行（D67）：▸/▾ 开合指示 + 🔧 名称 + 参数首行预览 + 状态
// （… 运行中 / 待确认 / ✓ / ✗）。
func chipHeaderText(c *toolChip, open bool) string {
	arrow, status := "▸", "…"
	if open {
		arrow = "▾"
	}
	if c.done {
		status = "✓"
		if !c.ok {
			status = "✗"
		}
	} else if c.confirmQ != "" && c.confirmA == "" {
		// 待确认只在「问到这一块、还没答」时成立：答过但结果未回的这段是运行中，
		// 继续写待确认会让用户以为还有个按钮没点。
		status = i18n.T("ui.chat.chip_pending")
	}
	args := strings.TrimSpace(c.args)
	if i := strings.IndexByte(args, '\n'); i >= 0 {
		args = args[:i]
	}
	if r := []rune(args); len(r) > 40 {
		args = string(r[:40]) + "…"
	}
	line := "🔧 " + c.name
	if args != "" {
		line += " · " + args
	}
	// D207：折叠态也要能看出这次调用带了图（否则展开才发现的图等于被藏起来）。
	if n := len(c.images); n > 0 {
		line += fmt.Sprintf(" · 🖼%d", n)
	}
	return arrow + " " + line + " · " + status
}

// chipCopyText chip 的复制文本（D100④）：工具名 + 参数 + 结果——与展开体同源数据，
// 剔除箭头/状态/问答着色等 UI 修饰。关联任务的最终输出也一并带上（后台调用回执里
// 本没有输出，输出块的内容只能从这里取）。
func (u *UI) chipCopyText(c *toolChip) string {
	var b strings.Builder
	b.WriteString(c.name)
	if s := strings.TrimSpace(c.args); s != "" {
		b.WriteString("\n")
		b.WriteString(s)
	}
	if c.done && c.result != "" {
		mark := i18n.T("ui.chat.chip_result_ok")
		if !c.ok {
			mark = i18n.T("ui.chat.chip_result_fail")
		}
		b.WriteString("\n")
		b.WriteString(mark)
		b.WriteString("\n")
		b.WriteString(c.result)
	}
	if out := u.chipJobOutput(c); out != "" && !strings.Contains(b.String(), out) {
		b.WriteString("\n")
		b.WriteString(out)
	}
	return b.String()
}

// chipJobOutput 工具卡关联任务当前缓存到的输出正文（无任务/无缓存/记录缺失时为空）。
func (u *UI) chipJobOutput(c *toolChip) string {
	if c == nil || c.jobID == "" {
		return ""
	}
	st := u.jobOuts[c.jobID]
	if st == nil || st.missing {
		return ""
	}
	return st.text
}

// chipRaw chip 的查看原文内容（D100④）：调用/结果组为 JSON（参数为合法 JSON 时内嵌
// 原值，否则降级为字符串字段）；关联任务另带任务 ID 与已缓存的输出。
func (u *UI) chipRaw(c *toolChip) rawContent {
	payload := struct {
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments,omitempty"`
		ArgsText  string          `json:"arguments_text,omitempty"`
		Done      bool            `json:"done"`
		OK        bool            `json:"ok,omitempty"`
		Result    string          `json:"result,omitempty"`
		JobID     string          `json:"job_id,omitempty"`
		JobOutput string          `json:"job_output,omitempty"`
	}{
		Tool: c.name, Done: c.done, OK: c.ok, Result: c.result,
		JobID: string(c.jobID), JobOutput: u.chipJobOutput(c),
	}
	if json.Valid([]byte(c.args)) {
		payload.Arguments = json.RawMessage(c.args)
	} else {
		payload.ArgsText = c.args
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		b = []byte(c.name + "\n" + c.args + "\n" + c.result)
	}
	return rawContent{title: i18n.Tf("ui.chat.chip_raw_title", "name", c.name), text: string(b)}
}

func (u *UI) toolChipHeader(gtx layout.Context, cl *widget.Clickable, c *toolChip, chipIdx int, header string) layout.Dimensions {
	head := func(gtx layout.Context) layout.Dimensions {
		return cl.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			l := material.Caption(u.th, header)
			l.Color = tok().textMuted
			l.MaxLines = 1
			return l.Layout(gtx)
		})
	}
	if !u.chipJobButtons(c) {
		return head(gtx)
	}
	ctl := u.chipJobCtl(chipIdx)
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, head),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.chipJobBtn(gtx, &ctl.detach, i18n.T("ui.jobs.detach"), tok().textMuted)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.chipJobBtn(gtx, &ctl.stop, i18n.T("ui.jobs.stop"), tok().textError)
		}),
	)
}

// toolChipRow 工具合并 chip（D67）：头部行可点击折叠/展开；展开体 = 参数（等宽全文）+
// 权限问答（暗色）+ 结果全文。头部为点击热区不挂行选；参数/结果可选
// （键位固定 2 = selCount，开合不漂移后续行序号）。手排纵列（D91 ②：量期知块偏移；
// 折叠时参数/结果不铺开 → note 不落，指纹随开合变化即清选）。
func (u *UI) toolChipRow(it blockView, rs *rowSel, cardR int) (layout.Widget, color.NRGBA, int, bool, bool) {
	c := it.chip
	cl := u.chipClick(it.chipIdx)
	expanded := u.chipIsOpen(it.chipIdx, c)
	header := chipHeaderText(c, expanded)
	// D332：展开体按揭示因子铺（「正在问的那条强制展开」同样走动画，规则在 chipIsOpen）。
	v := u.revealFor(blockKey{blockTool, it.chipIdx}, expanded)
	return func(gtx layout.Context) layout.Dimensions {
		vs := beginVStack(gtx)
		vs.add(func(gtx layout.Context) layout.Dimensions {
			return u.toolChipHeader(gtx, cl, c, it.chipIdx, header)
		})
		u.revealBody(vs, v, mdBlockGapDp, func(base image.Point) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				body := beginVStack(gtx)
				add := func(k int, w layout.Widget) {
					body.gap(mdBlockGapDp)
					off := base.Add(image.Pt(0, body.y)) // 键几何 = 行内容原点系（D91 ②）
					body.add(func(gtx layout.Context) layout.Dimensions {
						return rs.layout(gtx, w, k, off, image.Point{})
					})
				}
				line := func(w layout.Widget) {
					body.gap(mdBlockGapDp)
					body.add(w)
				}
				if strings.TrimSpace(c.args) != "" {
					add(0, func(gtx layout.Context) layout.Dimensions {
						s := material.Body2(u.th, c.args)
						s.Font = codeFont()
						s.TextSize = u.th.TextSize * 13.0 / 16.0
						s.State = rs.sel(0)
						return s.Layout(gtx)
					})
				}
				if c.confirmQ != "" {
					qa := c.confirmQ
					if c.confirmA != "" {
						qa += " → " + c.confirmA
					}
					line(func(gtx layout.Context) layout.Dimensions {
						l := material.Caption(u.th, qa)
						l.Color = tok().textDim
						return l.Layout(gtx)
					})
				}
				if c.jobID != "" && u.opts.Jobs != nil {
					// 任务输出块替换普通结果区（回执里的状态行与输出就在这里，别再铺两份）。
					line(func(gtx layout.Context) layout.Dimensions {
						return u.jobOutView(gtx, it.chipIdx, c)
					})
				} else {
					switch {
					case c.done:
						mark := i18n.T("ui.chat.chip_result_ok")
						if !c.ok {
							mark = i18n.T("ui.chat.chip_result_fail")
						}
						line(func(gtx layout.Context) layout.Dimensions {
							l := material.Caption(u.th, mark)
							l.Color = tok().textDim
							return l.Layout(gtx)
						})
						add(1, func(gtx layout.Context) layout.Dimensions {
							s := material.Body2(u.th, c.result)
							s.Color = tok().textMuted
							s.State = rs.sel(1)
							return s.Layout(gtx)
						})
					case c.confirmQ == "": // 运行中且无待确认（展开查看时）
						line(func(gtx layout.Context) layout.Dimensions {
							l := material.Caption(u.th, i18n.T("ui.chat.chip_running"))
							l.Color = tok().textDim
							return l.Layout(gtx)
						})
					}
				}
				// D207：工具产出的图（截屏、内联图）排在结果之后，按小一档的方格铺。
				if imgs := imgRefOfChip(c.images); len(imgs) > 0 {
					body.gap(mdBlockGapDp)
					body.add(u.imgFlow(it.bi, imgs, imgChipCellDp))
				}
				return body.dims()
			}
		})
		return vs.dims()
	}, tok().cardTool, cardR, false, false
}

// statusChip 状态行 chip（§15.1：仅生成时显示"思考中/生成中 · 模型 · 权限档"），
// 右对齐小胶囊（自带底板 → 位图可见 + 可作拖拽把手）。
func (u *UI) statusChip(gtx layout.Context, w, h, absY int) {
	txt := u.statusText()
	if txt == "" {
		return
	}
	label := func(gtx layout.Context) layout.Dimensions {
		s := material.Caption(u.th, txt)
		s.Color = tok().textMuted
		return s.Layout(gtx)
	}
	m := op.Record(gtx.Ops)
	dims := label(gtx)
	txtOp := m.Stop()
	padX := gtx.Dp(statusPadXDp)
	chipH := gtx.Dp(statusChipDp)
	x := w - gtx.Dp(sideMarginDp) - dims.Size.X - 2*padX
	y := (h - chipH) / 2
	bgRect := image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+dims.Size.X+2*padX, y+chipH)}
	st := clip.UniformRRect(bgRect, chipH/2).Push(gtx.Ops)
	paint.Fill(gtx.Ops, tok().pillBg)
	inner := op.Offset(image.Pt(bgRect.Min.X+padX, bgRect.Min.Y+(chipH-dims.Size.Y)/2)).Push(gtx.Ops)
	txtOp.Add(gtx.Ops)
	inner.Pop()
	st.Pop()
	u.record(bgRect.Add(image.Pt(0, absY)), chipH/2, tok().pillBg, image.Rectangle{Max: u.frameSize})
}
