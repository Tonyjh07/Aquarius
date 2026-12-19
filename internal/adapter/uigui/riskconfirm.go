package uigui

// riskconfirm.go 危险档确认卡（MODE-3）：一切 GUI 路径进 full-access 都过这一道门。
//
// 为什么做成共享组件而不是逐个入口各写一遍：这个档位一旦切过去就不再逐次询问，误点
// 的代价是「此后的文件、命令、网络、连接器都直接放行」。共享的卡让每一条 GUI 路径
// （logo 菜单的权限子项、确认态里的档位列表、设置窗的权限选择器）都走同一条确认流程，
// 也让「未勾选时确认钮禁用」「每次打开都从未勾选开始」这两条只有一处实现。
//
// 命令 `/permission full-access` 不拦：完整打出命令是明确意图，拦了自动化和脚本就没法
// 用。那条路不带确认卡，但写回时记一条审计事件（boot 侧）。
//
// 形态照 WorkBuddy / zcode / DeepSeek Harness 收敛出的同一套：疑问句标题 + 警示图标、
// 一句总述、分项能力清单、作用域与风险句、勾选框、取消 + 危险色确认（未勾选时禁用）。

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// 确认卡几何（dp）：宽度要容得下分项清单的一行「标签 + 说明」，高度按内容定并在
// 视口内夹取——矮窗里清单区自己滚，卡片不出窗。
const (
	riskCardWdp   unit.Dp = 460
	riskCardHdp   unit.Dp = 330
	riskCardPadDp unit.Dp = 18
	riskCapWdp    unit.Dp = 62 // 分项标签列宽（文件 / 命令 / 网络 / 连接器）

	// 柔阴影只给设置窗（常规窗）。主窗没有阴影可用：整窗一张 ULW 位图，分层靠面阶与
	// 1dp 描边（D282），且为阴影外扩登记的那一圈保住的其实是画布底色。
	riskShadowDp   unit.Dp = 14 // 投影向外扩的尺寸（每圈 1dp）
	riskShadowDyDp unit.Dp = 8  // 投影下移量
)

// shapeRecorder 登记一块可见形状：整窗合成按登记框推每个像素的 vis（D62），**没登记的
// 像素一律当作没有内容剔掉**。主窗传 `u.record`；设置窗不走这层合成，传 nil。
type shapeRecorder func(abs image.Rectangle, radius int, fill color.NRGBA, clip image.Rectangle)

// riskCaps 分项清单：标签与说明成对，顺序即展示顺序。
var riskCaps = [][2]string{
	{"ui.risk.files", "ui.risk.files_desc"},
	{"ui.risk.cmd", "ui.risk.cmd_desc"},
	{"ui.risk.net", "ui.risk.net_desc"},
	{"ui.risk.conn", "ui.risk.conn_desc"},
}

// riskCap 一条已译好的分项（标签列 + 说明）。
type riskCap struct{ label, desc string }

// riskContent 一张确认卡的正文（全部已译成当前界面语言）。零值不可用；
// 默认由 fullAccessRisk 构造，组合防呆卡由 comboRisk 构造。
type riskContent struct {
	title, lead, scope, hint, check, confirm string
	caps                                     []riskCap
}

// fullAccessRisk 全放行确认卡（MODE-3）：切到 full-access 前把会直接跑的事摆清楚。
func fullAccessRisk() *riskContent {
	caps := make([]riskCap, 0, len(riskCaps))
	for _, p := range riskCaps {
		caps = append(caps, riskCap{label: i18n.T(p[0]), desc: i18n.T(p[1])})
	}
	return &riskContent{
		title: i18n.T("ui.risk.title"), lead: i18n.T("ui.risk.lead"),
		caps: caps, scope: i18n.T("ui.risk.scope"), hint: i18n.T("ui.risk.hint"),
		check: i18n.T("ui.risk.check"), confirm: i18n.T("ui.risk.confirm"),
	}
}

// comboRisk 组合防呆卡（D402）：always-ask 叠加无人值守会让所有需批准的调用当场被拒。
func comboRisk() *riskContent {
	return &riskContent{
		title: i18n.T("ui.risk.combo.title"), lead: i18n.T("ui.risk.combo.lead"),
		caps: []riskCap{
			{label: i18n.T("ui.risk.combo.tools"), desc: i18n.T("ui.risk.combo.tools_desc")},
			{label: i18n.T("ui.risk.combo.exempt"), desc: i18n.T("ui.risk.combo.exempt_desc")},
		},
		scope: i18n.T("ui.risk.combo.scope"), hint: i18n.T("ui.risk.combo.hint"),
		check: i18n.T("ui.risk.check"), confirm: i18n.T("ui.risk.combo.confirm"),
	}
}

// riskDialog 一枚确认卡的状态。主窗与设置窗各持一个实例（同一套外观与规则，各自
// 归自己那棵窗的事件循环所有）——跨窗共享状态反而会让「哪个窗的取消生效」说不清。
type riskDialog struct {
	open  bool
	focus bool // 下一帧把键盘焦点夺进卡片（Esc 才落得到卡片上）
	tag   struct{}
	check widget.Bool
	allow widget.Clickable
	deny  widget.Clickable
	list  widget.List // 正文区（矮窗里滚，卡片不出窗）
	card  image.Rectangle
	fit   image.Rectangle // 卡片可落的范围（主窗 = 转写区；空 = 整窗）：卡的阴影只落在内容面上
	bodyH int             // 正文视口高度（0 = 视口没空间，滚也滚不动，此时不卡勾选）

	// reachEnd 正文已读到底（D377）：勾选框在这之前是禁用的，逼着人把风险清单看完。
	// 每帧由正文那次 layout 按 list.Position 重算。
	reachEnd bool

	content *riskContent // 本张卡的正文（nil = 全放行卡，兜底）
	done    func(bool)   // 确认回调（true = 已勾选并点了确认）；在事件循环内执行
	after   func()       // 收卡后（确认/取消都算）执行一次：宿主用来把键盘焦点还回去
}

// ask 打开全放行确认卡。
func (d *riskDialog) ask(done func(bool)) { d.askWith(fullAccessRisk(), done) }

// askWith 打开一张确认卡（正文由 content 给，nil 回落全放行卡）。每次打开都**从未勾选、
// 也没读到底开始**：取消、Esc、点遮罩关掉之后再来一次，必须重新确认——上一次的勾选
// 不能顺延成这一次的同意。
func (d *riskDialog) askWith(content *riskContent, done func(bool)) {
	if content == nil {
		content = fullAccessRisk()
	}
	d.content = content
	d.open = true
	d.focus = true
	d.list.Axis = layout.Vertical // 零值 List 的轴向是横向：不设会让正文排成一行
	d.list.ScrollToEnd = false    // 上一轮若被推到末尾，重开要回到顶部重新读
	d.check.Value = false
	d.card = image.Rectangle{}
	d.list.Position = layout.Position{}
	d.reachEnd = false
	d.bodyH = 0
	d.done = done
}

// close 收卡，不回调（取消、Esc、点遮罩都走这里）。
func (d *riskDialog) close() {
	d.open = false
	d.done = nil
	if f := d.after; f != nil {
		d.after = nil
		f()
	}
}

// frame 画卡并处理交互；返回 true = 卡仍在屏上。
//
// **模态怎么成立**（与遮罩 / 历史窗确认弹窗同一机制）：整窗输入区排在命中链顶，背景
// 控件收不到指针事件；宿主须把本卡画在最后一层。
//
// `rec` 是宿主那层整窗合成的形状登记入口（主窗传 `u.record`，设置窗传 nil）；卡自己不
// 登记就会被合成当成「这里没有内容」剔掉，只剩压在背景形状上的碎片。
func (d *riskDialog) frame(gtx layout.Context, th *material.Theme, rec shapeRecorder) bool {
	if !d.open || d.done == nil {
		return false
	}
	if d.fit.Empty() {
		d.fit = image.Rectangle{Max: gtx.Constraints.Max} // 设置窗不设范围：整窗可用
	}
	area := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	gtx.Event(key.FocusFilter{Target: &d.tag})
	event.Op(gtx.Ops, &d.tag)
	area.Pop()
	if d.focus {
		d.focus = false
		gtx.Execute(key.FocusCmd{Tag: &d.tag}) // 不夺焦点的话，Esc 会落到背景的编辑器上
	}

	for {
		ev, ok := gtx.Event(key.Filter{Focus: &d.tag, Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
			d.close()
			return false
		}
	}
	// 点卡片外收卡（抬起点不在卡内）。card 首帧为零值，此时不判——否则卡会被开出
	// 它自己的那一帧抬手关掉。
	if !d.card.Empty() {
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &d.tag, Kinds: pointer.Release})
			if !ok {
				break
			}
			e, isPtr := ev.(pointer.Event)
			if !isPtr {
				continue
			}
			if p := image.Pt(int(e.Position.X), int(e.Position.Y)); !p.In(d.card) {
				d.close()
				return false
			}
		}
	}

	// 动作先消费再画（本帧点了取消，就不该再按旧状态画一帧）。
	if d.deny.Clicked(gtx) {
		d.close()
		return false
	}
	if d.allow.Clicked(gtx) && d.check.Value { // 没勾选时确认钮是禁用态，这里是兜底
		done := d.done
		d.close()
		done(true)
		return false
	}
	d.draw(gtx, th, rec)
	return true
}

// draw 铺遮罩、抬起卡片、画内容。
func (d *riskDialog) draw(gtx layout.Context, th *material.Theme, rec shapeRecorder) {
	pp := paperOf()
	size := gtx.Constraints.Max
	scrim := image.Rectangle{Max: size}
	scrimCol := color.NRGBA{R: pp.scrim.R, G: pp.scrim.G, B: pp.scrim.B, A: overlayScrimAlpha}
	paint.FillShape(gtx.Ops, scrimCol, clip.Rect(scrim).Op())
	card := riskCardBox(gtx, d.fit)
	d.card = card
	rad := gtx.Dp(unit.Dp(pp.rCard))
	if rec != nil {
		// 这一步不能省：整窗合成只保留登记过的形状，没登记的像素会被剔掉——实机表现
		// 就是「卡片只显示在已有形状上面」：押在气泡／转写面板上的那几块在，卡片伸到
		// 转写区以外的部分整块消失。
		//
		// 登记的**就是卡片盒本身**，不许为阴影外扩一圈：那一圈保住的不是阴影，是画布
		// 底色（合成按形状取像素，阴影之外的像素仍是底色），实机上读作「卡后面还有
		// 一张卡」——桌面透出的角上尤其明显。主窗本来也没有阴影可用（D282）。
		// 裁剪区收在 d.fit（转写区）内：卡不落进「内容面与输入栏之间的透明缝隙」。
		rec(card, rad, pp.card, d.fit)
	}
	if rec == nil {
		// 柔阴影只给设置窗：它是常规窗，阴影画在窗口内无妨。主窗是一张 ULW 位图，
		// 浮层阴影没处画（D282：主窗的分层靠面阶与 1dp 描边，不用阴影）。
		paperShadow(gtx, card, rad, int(riskShadowDp), int(riskShadowDyDp), 0x38)
	}
	paperPanel(gtx, card, rad, gtx.Dp(1), pp.card, pp.hairline)
	off := op.Offset(card.Min).Push(gtx.Ops)
	defer off.Pop()
	gtx.Constraints = layout.Exact(card.Size())
	riskCard(gtx, th, d)
}

// askPermRisk 主窗的入口（Logo 菜单 / 托盘菜单的权限子项）：选中 full-access 时先开卡，
// 确认之后才改档。命令 `/permission full-access` 不走这里——手打完整命令是明确意图。
func (u *UI) askPermRisk(level string) {
	// 卡收起后把焦点还给输入栏：焦点停在已经消失的卡片锚点上，键盘会一段时间没处落。
	u.risk.after = func() { u.focusPending = true }
	u.risk.ask(func(ok bool) {
		if !ok {
			return
		}
		u.setLevelHot(level)
	})
}

// riskCardBox 卡片盒：在 fit（可落范围）内定宽定高、居中，再夹取——矮窗里整卡缩小、
// 清单区自滚。主窗的 fit 是转写区：卡与投影都落在内容面上，不会压到内容面与输入栏之间
// 那条透明缝隙（压到了就是一片深色描边）。
func riskCardBox(gtx layout.Context, fit image.Rectangle) image.Rectangle {
	margin := gtx.Dp(overlayCardMargindp)
	avail := fit.Size()
	w := gtx.Dp(riskCardWdp)
	if lim := avail.X - 2*margin; w > lim {
		w = lim
	}
	if w < 1 {
		w = avail.X
	}
	h := gtx.Dp(riskCardHdp)
	if lim := avail.Y - 2*margin; h > lim {
		h = lim
	}
	if h < 1 {
		h = avail.Y
	}
	card := image.Rectangle{Max: image.Pt(w, h)}
	return card.Add(fit.Min.Add(image.Pt((avail.X-w)/2, (avail.Y-h)/2)))
}

// riskCard 卡片内容：标题行 + 可滚正文（总述 / 分项 / 作用域 / 提示）+ 勾选 + 底行按钮。
func riskCard(gtx layout.Context, th *material.Theme, d *riskDialog) layout.Dimensions {
	return layout.UniformInset(unit.Dp(riskCardPadDp)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		pp := paperOf()
		// 这一帧的准入：正文读到底之后才允许勾（D377）。Rigid 兄弟在 Flexed 正文之
		// 前排，所以这里读到的是上一帧算出的 reachEnd——差一帧，肉眼不可见。
		allowCheck := d.consentReady()
		content := d.content
		if content == nil {
			content = fullAccessRisk()
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return riskWarnIcon(gtx, th, unit.Dp(18))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.X = 0
						l := material.Label(th, paperSectionSp(th), content.title)
						l.Font.Weight = font.Bold
						l.Color = paperOf().text
						return l.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				n := len(content.caps) + 3
				dims := d.list.Layout(gtx, n, func(gtx layout.Context, i int) layout.Dimensions {
					switch {
					case i == 0:
						return riskNote(gtx, th, content.lead, pp.text2, paperNoteSp(th), 3)
					case i <= len(content.caps):
						cap := content.caps[i-1]
						return riskCapRow(gtx, th, cap.label, cap.desc)
					case i == len(content.caps)+1:
						return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return riskNote(gtx, th, content.scope, pp.text, paperNoteSp(th), 3)
						})
					default:
						return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return riskNote(gtx, th, content.hint, pp.text3, paperNoteSp(th), 2)
						})
					}
				})
				d.noteBody(dims.Size.Y, n)
				return dims
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !allowCheck {
							gtx = gtx.Disabled() // 没读到底：勾选框不可点（禁用态是这里唯一的正当用法）
						}
						return paperCheckBox(th, &d.check, "")(gtx)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, paperNoteSp(th), content.check)
						l.Color = pp.text
						if !allowCheck {
							l.Color = pp.text3 // 与禁用态的勾选框同档，别再读成「可以点」
						}
						l.MaxLines = 2
						return l.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if allowCheck {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(2), Left: unit.Dp(28)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return riskNote(gtx, th, i18n.T("ui.risk.scroll_hint"), pp.text3, paperMicroSp(th), 2)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, layout.Spacer{}.Layout),
					layout.Rigid(paperButton(th, &d.deny, i18n.T("ui.common.cancel"), paperBtnSecondary, true)),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						// 恒红（D377）：勾上 = 危险色实底 + 白字，没勾上 = 淡红底 + 危险色字。
						// 不走 gtx.Disabled()——那会把实底向亮度灰混 80%、压到 75% 不透明，
						// 红被洗成灰红（实机上读作「按钮坏了」）；不可点由 frame 里的勾选闸拦。
						bg, fg := pp.danger, pp.accentFg
						if !d.check.Value {
							bg, fg = mixColor(pp.danger, pp.card, 0.86), pp.danger
						}
						return paperButtonTint(th, &d.allow, content.confirm, bg, fg, true)(gtx)
					}),
				)
			}),
		)
	})
}

// noteBody 记下正文视口高度，并按本帧的滚动位置判定「读到底」。
//
// 判据用的是 gio 的 Position：Count 是这一帧实际排进去的行数，OffsetLast 是「离视口
// 底边还剩多少」——负值表示下面还有内容压着没露出来。所以「读到底」= 所有行都排过
// （First+Count 覆盖到最后一行）且最后一行没被切（OffsetLast ≥ 0）。
func (d *riskDialog) noteBody(h, n int) {
	p := d.list.Position
	d.bodyH = h
	d.reachEnd = p.Count > 0 && p.First+p.Count >= n && p.OffsetLast >= 0
}

// consentReady 勾选框能不能点：读到底才许点；已经勾上之后要放行（收回同意永远该允许）。
// 视口高度为 0（极矮窗里正文一行都排不下）也不卡——那地方滚都滚不动，卡住就是死局。
func (d *riskDialog) consentReady() bool {
	return d.check.Value || d.bodyH <= 0 || d.reachEnd
}

// riskNote 一段说明文字（可折行，行数上限防矮窗里无限长）。
func riskNote(gtx layout.Context, th *material.Theme, text string, col color.NRGBA, size unit.Sp, max int) layout.Dimensions {
	l := material.Label(th, size, text)
	l.MaxLines = max
	l.Color = col
	return l.Layout(gtx)
}

// riskCapRow 一行分项：标签列定宽加粗，说明折行。
func riskCapRow(gtx layout.Context, th *material.Theme, label, desc string) layout.Dimensions {
	pp := paperOf()
	return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := gtx.Dp(riskCapWdp)
				gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, gtx.Constraints.Max.Y)}
				l := material.Label(th, paperNoteSp(th), label)
				l.Font.Weight = font.Bold
				l.Color = pp.text
				return l.Layout(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				l := material.Label(th, paperNoteSp(th), desc)
				l.MaxLines = 2
				l.Color = pp.text2
				return l.Layout(gtx)
			}),
		)
	})
}

// riskWarnIcon 警示圆标：危险色实底 + 感叹号。不用 emoji——各平台字形不一，且与
// 主窗的图标体系不搭。
func riskWarnIcon(gtx layout.Context, th *material.Theme, size unit.Dp) layout.Dimensions {
	pp := paperOf()
	d := gtx.Dp(size)
	box := image.Rect(0, 0, d, d)
	paint.FillShape(gtx.Ops, pp.danger, clip.Ellipse{Min: box.Min, Max: box.Max}.Op(gtx.Ops))
	l := material.Label(th, unit.Sp(float32(size)*0.62), "!")
	l.Font.Weight = font.Bold
	l.Color = pp.accentFg
	gtx.Constraints = layout.Exact(box.Size())
	return layout.Center.Layout(gtx, l.Layout)
}
