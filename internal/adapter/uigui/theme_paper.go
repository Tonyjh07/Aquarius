package uigui

// theme_paper.go 次窗的 Paper 视觉方向（D148）：白面 + hairline 分层 + 单层柔阴影 +
// 明确的圆角阶梯，强调色只给主操作与焦点环。
//
// **为什么跟主窗令牌分开**：主窗是 ULW 形裁窗（悬浮胶囊 / 球），主窗的配色与形状
// 位图、亚帧透明度耦合在一起；次窗是普通装饰窗，白面与阴影在系统窗体里才成立。
// 两者共用一个包级令牌槽时，只能取交集——那会让主窗的输入胶囊变白、次窗的卡片
// 仍是窗灰底。故次窗改用**自己的快照**：`palette.paper` 随原子快照一起传播，
// 主窗的包级令牌（brandColor/windowBg/...）完全不动。
//
// **强调色为什么分成两个**：各预设的 brand 上放白字都不到 4.5:1（不达 AA），而按钮必须
// 写字；因此承载文字的实心按钮底与链接文字一律用同色相更深的 `accent`（过 AA），
// `brand` 只做纯标识：焦点环、选中态描边、进度、图标——不与文字叠。

import (
	"image"
	"image/color"
	"sync/atomic"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// paperPalette 次窗 Paper 令牌（浅色）。深色版见 paperDarkPalette。
// 字段与 palette 有意重叠一部分：次窗读自己的令牌，主窗读包级槽。
type paperPalette struct {
	// 面阶：win = 窗体底，card = 卡片/行面，sunken = 次级面（输入框/只读块）。
	win, card, sunken color.NRGBA
	// 描边：hairline 分层（1px）。次窗无形状位图，分层只能靠描边与面阶。
	hairline color.NRGBA
	// 文字三档（层级主力是字号与颜色，不是字重——CJK 只有 Regular/Bold）。
	text, text2, text3 color.NRGBA
	// 强调：accent 承载白字（按钮底），brand 只做标识（焦点环/选中描边）。
	accent, accentFg, brand, brandSoft color.NRGBA
	// 选中项底（导航栏/分段控件）。
	sel color.NRGBA
	// 语义色。
	danger, ok, warn color.NRGBA
	// 浮层（tips / 弹窗遮罩）。
	scrim, tipBg color.NRGBA
	// depth 关系图 4 档深度色带（A2 可解释性：色带就是把「离根多远」画出来）。
	// 4 档必须都在画布上真的出现——图例列了 4 个而画布只现 3 档，读者会把第 4 档
	// 读成「另一种节点类型」，而不是「更深的层级」。
	depth [4]color.NRGBA
	// 圆角阶梯（dp；经 gtx.Dp 消费）。窗体 16 / 卡 12 / 控件 10 / chip 8。
	rWin, rCard, rCtl, rChip int
	// 柔阴影开关与强度：次窗是常规窗，阴影给「浮层/卡片抬升」用；主窗不用。
	shadow bool
	// dark 供关系图色带等需要判明暗的路径使用。
	dark bool
}

// paperLight 默认预设（aqua）的浅色 Paper；既有测试与兜底路径继续用这个入口。
func paperLight() paperPalette { return defaultThemePreset().paperLight }

// paperDark 默认预设（aqua）的深色 Paper（几何与浅色完全一致，只换颜色数据）。
func paperDark() paperPalette { return defaultThemePreset().paperDark }

// resolvePaper 默认预设下的次窗 Paper 解析（既有调用口；新代码走 resolvePaperFor）。
func resolvePaper(mode string, dark bool) paperPalette {
	return resolvePaperFor(port.ThemePresetDefault, mode, dark)
}

// resolvePaperFor 预设 + 档位 → 次窗 Paper：与 palette 同一套选择规则（浅深档 ×
// 配色预设），预设缺失/未知回落 aqua。几何令牌与明暗标注已在数据表收尾时补齐。
func resolvePaperFor(preset, mode string, dark bool) paperPalette {
	pr := themePresetFor(preset)
	switch mode {
	case "light":
		return pr.paperLight
	case "dark":
		return pr.paperDark
	}
	if dark {
		return pr.paperDark
	}
	return pr.paperLight
}

// paperRGB 按十六进制字面量构造不透明色（与既有 palette 的写法同观感）。
func paperRGB(r, g, b uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: 0xFF} }

// activePaper 次窗 Paper 令牌活动槽。
//
// 用**进程级**快照而不是每窗一份：全进程只有一档主题（ui.theme 是全局配置），
// 所有次窗必然同值；每窗一份只会让装配前的独立向导窗（没有 *UI）读不到。
// 写入点只有两处，都在窗口事件循环启动之前或由主窗事件循环独占：
//   - newUI / RunSetupWindow 装配期（goroutine 启动前，无并发）；
//   - applyTheme（仅主窗事件循环 goroutine 调用）。
//
// 读侧是渲染 goroutine，故用原子指针：**只读快照，不共享可变态**。
var activePaper atomic.Pointer[paperPalette]

// applyPaper 写入次窗 Paper 令牌（调用点同 applyTheme 的并发约束）。
func applyPaper(p paperPalette) { activePaper.Store(&p) }

// ---------------------------------------------------------------------------
// 字级阶梯（次窗）
// ---------------------------------------------------------------------------

// Paper 的字号阶梯按**用途**定档，不按 material 的 Body1/Body2 定档。原因：material
// 的比例尺是相对 th.TextSize 的（默认 16），H6=20/16、Subtitle1=16/16、Body1=16/16
// ——分区标题与正文**完全同大**，页面标题只大 25%。设置页此前直接取这三档，渲染出来
// 「标题、分区、正文、说明」四层挤成两层，层级丢失。
//
// 定档规则（相对 th.TextSize 线性缩放，用户调字号时整体跟着走）：
//
//	页标题   +25%   加粗
//	分区标题  −8%   加粗 + 字距微开（靠颜色与"小一号的粗体"与正文分开）
//	正文       0
//	说明      −15%
//	微标      −23%  （磁贴第二行、图例、字数这类辅助信息）
const (
	paperTitleR   = 1.25
	paperSectionR = 0.92
	paperBodyR    = 1.00
	paperNoteR    = 0.85
	paperMicroR   = 0.77
)

// paperTitleSp 页标题字号。
func paperTitleSp(th *material.Theme) unit.Sp { return th.TextSize * paperTitleR }

// paperSectionSp 分区标题字号。
func paperSectionSp(th *material.Theme) unit.Sp { return th.TextSize * paperSectionR }

// paperBodySp 正文字号（= 主题基准；显式取回而不是靠 material 默认，便于一处调档）。
func paperBodySp(th *material.Theme) unit.Sp { return th.TextSize * paperBodyR }

// paperNoteSp 说明文字字号。
func paperNoteSp(th *material.Theme) unit.Sp { return th.TextSize * paperNoteR }

// paperMicroSp 辅助微标字号。
func paperMicroSp(th *material.Theme) unit.Sp { return th.TextSize * paperMicroR }

// paperTitle 页标题：大一号 + 加粗 + 主文字色。
func paperTitle(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, paperTitleSp(th), text)
		l.Font.Weight = font.Bold
		l.Color = paperOf().text
		return l.Layout(gtx)
	}
}

// paperSection 分区标题：小一号的粗体 + 次级色。**不用全大写**：命令名与缩写
// （MCP / TTS / provider）大写后更难扫读，中文也没有大小写这层信息可用。
func paperSection(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, paperSectionSp(th), text)
		l.Font.Weight = font.Bold
		l.Color = paperOf().text2
		return l.Layout(gtx)
	}
}

// paperNote 说明文字：比正文小一档、第三档颜色（不抢正文，但仍要能读清）。
func paperNote(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, paperNoteSp(th), text)
		l.Color = paperOf().text3
		return l.Layout(gtx)
	}
}

// paperBody 正文：主题基准字号 + 主文字色。
func paperBody(th *material.Theme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		l := material.Label(th, paperBodySp(th), text)
		l.Color = paperOf().text
		return l.Layout(gtx)
	}
}

// paperOf 次窗帧内取 Paper 令牌。未初始化时回落浅色预设——宁可白面，也不要零值黑。
func paperOf() paperPalette {
	if pp := activePaper.Load(); pp != nil {
		return *pp
	}
	return paperLight()
}

// applyPaperTheme 把 Paper 令牌投影到 material 主题实例（次窗各自持有 th）。
//
// 只改次窗自己的 th：主窗的 th 与包级令牌槽都不动，所以主窗配色完全保持原样。
// **必须设 ContrastBg/ContrastFg**：material.Button 默认取 Gio 的靛蓝 #3f51b5，
// 不投影的话次窗里每个未显式配色的按钮都会是蓝底白字，与白面 Paper 完全冲突。
func applyPaperTheme(th *material.Theme, pp paperPalette) {
	th.Palette.Fg, th.Palette.Bg = pp.text, pp.win
	th.Palette.ContrastBg, th.Palette.ContrastFg = pp.accent, pp.accentFg
}

// paperCheckBox 次窗复选框：勾选框用品牌色而非 material 默认的 ContrastBg。
//
// 为什么不直接 material.CheckBox：material.CheckBox 的 IconColor 固定取 th.Palette.ContrastBg——
// 也就是「主按钮底色」。在 Paper 里主按钮底是 accent（要压白字），而勾选框是**标识性
// 图形**，按分工该用 brand。两者混用会让勾选框比主按钮还暗一档，与「图示用亮色、
// 文字底用深色」的规则打架（实测：复选框残留 Gio 靛蓝 #3F51B5）。
func paperCheckBox(th *material.Theme, c *widget.Bool, label string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		pp := paperOf()
		b := material.CheckBox(th, c, label)
		b.Color = pp.text
		b.IconColor = pp.brand
		b.TextSize = paperBodySp(th)
		return b.Layout(gtx)
	}
}

// paperChip 候选项 chip（D153）：下沉面 + chip 圆角 + 主文字；点击即选中该项。与按钮
// 的区别是**不做主操作配色**——chip 是一组候选项中的一个。
func paperChip(th *material.Theme, c *widget.Clickable, label string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		pp := paperOf()
		b := material.Button(th, c, label)
		b.TextSize = paperMicroSp(th)
		b.CornerRadius = unit.Dp(pp.rChip)
		b.Inset = layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}
		b.Background, b.Color = pp.brandSoft, pp.text
		return b.Layout(gtx)
	}
}

// paperChipFlow 候选 chip 的流式排布（D153）：说明文字与 chip 同排，**按文字量出自然
// 宽度**再折行。
//
// 为什么不等分（Flexed）铺满一行：两个短名字会被拉成两条横贯整行的长条，看着像分段
// 控件而不是候选项；名字长短不一时等分还会让长名字被截断、短名字空白一片。
// 说明文字为错行首项（行首不留间距），放不下就整行换行。
func paperChipFlow(gtx layout.Context, th *material.Theme, hint string, cands []string, clicks []widget.Clickable) layout.Dimensions {
	pp := paperOf()
	n := len(cands)
	if n > len(clicks) {
		n = len(clicks)
	}
	labels := make([]string, n)
	widths := make([]int, n)
	for i := 0; i < n; i++ {
		labels[i] = trimRunes(cands[i], 24)
		widths[i] = paperTextWidth(gtx, th, labels[i]) + gtx.Dp(16) // chip 左右内衬各 8dp
	}
	gap := gtx.Dp(6)
	avail := gtx.Constraints.Max.X

	type cell struct{ idx int } // idx = -1 → 说明文字
	var rows [][]cell
	var cur []cell
	curW := 0
	if hint != "" {
		cur = append(cur, cell{idx: -1})
		curW = paperTextWidth(gtx, th, hint)
	}
	for i := 0; i < n; i++ {
		if len(cur) > 0 && curW+gap+widths[i] > avail {
			rows = append(rows, cur)
			cur, curW = nil, 0
		}
		if len(cur) > 0 {
			curW += gap
		}
		cur = append(cur, cell{idx: i})
		curW += widths[i]
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}

	kids := make([]layout.FlexChild, 0, len(rows))
	for _, row := range rows {
		row := row
		kids = append(kids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				rowKids := make([]layout.FlexChild, 0, len(row)*2+1)
				for c, cl := range row {
					c, cl := c, cl
					if c > 0 {
						rowKids = append(rowKids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Dimensions{Size: image.Pt(gap, 0)}
						}))
					}
					if cl.idx < 0 {
						rowKids = append(rowKids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperMicroSp(th), hint)
							l.Color = pp.text3
							return l.Layout(gtx)
						}))
						continue
					}
					rowKids = append(rowKids, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return paperChip(th, &clicks[cl.idx], labels[cl.idx])(gtx)
					}))
				}
				rowKids = append(rowKids, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Dimensions{}
				}))
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, rowKids...)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
}

// paperTextWidth 一行小字的自然宽度（只量不画：Recording 取尺寸后丢弃）。
func paperTextWidth(gtx layout.Context, th *material.Theme, text string) int {
	macro := op.Record(gtx.Ops)
	m := gtx
	m.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	d := material.Label(th, paperMicroSp(th), text).Layout(m)
	macro.Stop()
	return d.Size.X
}

// paperBtnKind 次窗按钮的三档语义（Paper 里只有这三种，不设第四档灰按钮）。
type paperBtnKind int

const (
	paperBtnSecondary paperBtnKind = iota // 次要：下沉面 + 主文字（默认形态）
	paperBtnPrimary                       // 主操作：深一档强调底 + 白字（AA 达标）
	paperBtnDanger                        // 破坏性：危险色实底 + 强调前景（删除类动作一律醒目——白面红字读不出是按钮）
)

// paperButton 次窗通用按钮：统一圆角、内衬与三档配色。
//
// 为什么不用 material.Button 的默认外观：material.Button 的默认底色是 Gio 的靛蓝 ContrastBg，
// 圆角 4dp 也与 Paper 的阶梯（控件 10dp）不符。这里只覆盖样式、点击语义仍走
// material.Button（焦点环、涟漪、禁用态都由 material.Button 提供）。
func paperButton(th *material.Theme, c *widget.Clickable, label string, kind paperBtnKind, enabled bool) layout.Widget {
	pp := paperOf()
	var bg, fg color.NRGBA
	switch kind {
	case paperBtnPrimary:
		bg, fg = pp.accent, pp.accentFg
	case paperBtnDanger:
		// 前景借 accentFg：两套主题里它都是「强底上的对比字」（浅色 = 白、深色 = 近黑），
		// 危险色实底在两套下都过得了 AA。
		bg, fg = pp.danger, pp.accentFg
	default:
		bg, fg = pp.sunken, pp.text
	}
	return paperButtonTint(th, c, label, bg, fg, enabled)
}

// paperButtonTint 指定两色的按钮。给「动作暂时不满足条件」的态用淡底 + 彩字：
// gtx.Disabled() 会把填的实底向亮度灰混 80%、再压到 75% 不透明，一整块危险红被洗成
// 灰红，读起来像按钮坏了（实机验收反馈）。颜色自己给就绕得开这层变换——注意这时
// 按钮的「不可点」靠调用方拦点击，不靠 gtx.Disabled()。
func paperButtonTint(th *material.Theme, c *widget.Clickable, label string, bg, fg color.NRGBA, enabled bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		pp := paperOf()
		b := material.Button(th, c, label)
		b.TextSize = paperNoteSp(th)
		b.CornerRadius = unit.Dp(pp.rCtl)
		b.Inset = layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(14), Right: unit.Dp(14)}
		b.Background, b.Color = bg, fg
		if !enabled {
			gtx = gtx.Disabled()
		}
		return b.Layout(gtx)
	}
}
