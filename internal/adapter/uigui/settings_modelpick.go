package uigui

// settings_modelpick.go 设置窗的**分组**模型选择器（D383）。
//
// 与 settings_select.go 的扁平枚举选择器是两份东西，不是一份的两个档：枚举的选项是
// 一组平权的键值（选哪档就是哪个值），模型候选有分组层级——组标题只在视觉上分组，
// 不参与选择。硬塞进扁平选择器的做法（组标题当一项空值）会让 Tab 与点击都能落到
// 一个填不出东西的行上，故选型另起一份，扁平那份保持原样。
//
// 模态机制与枚举选择器相同（整窗输入区排在命中链顶 + 居中卡片），理由见那边头注。

import (
	"context"
	"image"
	"image/color"
	"strings"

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
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// modelPickRow 弹层里的一行：provider 非空 = 组标题（可折叠，不可选），否则是一个模型。
type modelPickRow struct {
	provider string
	model    string
	label    string // 展示名（`provider/model` 或裸名，按 scope 定）
	// 组标题行专用：本组（按当前查询过滤后）的模型数与是否收起。收起时只留标题，
	// 模型行不占高度——五家 provider 各十几条时，全展开一屏只能看两家。
	//
	// foldable 只在无查询时为真：查询态折叠被忽略（见 rebuild），画个箭头点了没反应
	// 会让人以为界面坏了，所以那时连箭头一起收掉。
	count    int
	folded   bool
	foldable bool
}

// modelPickState 分组选择器的帧状态（全窗唯一；零值可用）。
type modelPickState struct {
	open  bool
	title string
	// scope 限定到某一 provider（provider 模型行、降级链、语音页借来的服务）；
	// 空 = 全部。
	scope string
	// full 填 `provider/model` 全串（只有模型页那个字段认这个形态，D382）；否则填裸名
	// （降级链与 provider 模型行都挂在各自的 provider 上，再带前缀就成了另一个名字）。
	full bool
	ed   *widget.Editor // 选中后回填的编辑档
	// groups 是 scope 过滤后的原始分组；rows 是它按「查询 + 折叠」摊平后的结果。
	// 两者分开存：查询每帧都可能变，而重建 rows 时不能把远端清单丢掉。
	groups []port.ModelGroup
	rows   []modelPickRow
	// query 弹层内的过滤框。焦点在它身上（打开即可打字），Esc 由弹层接（见 frame）。
	query widget.Editor
	// qText 上一次重建 rows 时的查询串：变了才重建。
	qText string
	// collapsed 按 provider 记收起状态。**跨次打开保留**：对某一家不感兴趣就让它一直收着，
	// 比每次打开都全展开再点一遍省事。查询非空时一律展开（用户在找某一条，不是逛清单）。
	collapsed map[string]bool
	// hdBtns 组标题的点击件（按 provider 名常驻）。不跟 rows 下标走：折叠/搜索都会让
	// 同一行换内容，按下标复用会让点击落到另一个组上。
	hdBtns map[string]*widget.Clickable
	// buttons 按行下标常驻（组标题那几行也占一个，点它不做事——比维护一张下标映射
	// 更不容易错位）。
	buttons []widget.Clickable
	cancel  widget.Clickable
	list    widget.List
	tag     struct{}
	card    image.Rectangle
	focus   bool
	// waiting 远端清单在途（标题右侧给一句「正在拉取」，避免用户以为列表就这么多）。
	waiting bool
}

// openModelPick 打开分组选择器：先摆本地候选（同步、离线可用），同时踢一次远端拉取。
func (f *settingsForm) openModelPick(title string, ed *widget.Editor, scope string, full bool) {
	if f.cand == nil || ed == nil {
		return
	}
	f.closePicker() // 两张模态不并存：都抢整窗输入区，叠在一起谁都点不准
	p := &f.mp
	p.open, p.title, p.scope, p.full, p.ed = true, title, scope, full, ed
	p.card = image.Rectangle{}
	// 轴向必须显式给：widget.List 零值是横向，按视口宽迭代——一组候选只画得下第一行，
	// 其余全被排到卡片右侧外面（离屏出图时一眼就能看见：卡片里只剩组标题）。
	p.list.Axis = layout.Vertical
	p.list.Position = layout.Position{}
	// 查询每次打开都清空（上一次搜的词留着，会让人以为清单只剩这几条）；折叠状态相反，
	// 跨次保留（见 collapsed 的注释）。
	p.query.SingleLine = true
	p.query.SetText("")
	p.qText = ""
	p.focus = true
	f.setModelPickGroups(f.cand.Local())
	f.kickModelPick()
}

// closeModelPick 收起弹层（不改任何字段）。
func (f *settingsForm) closeModelPick() {
	f.mp.open = false
	f.mp.ed = nil
}

// modelPickOpen 弹层是否开着（帧首收事件时用）。
func (f *settingsForm) modelPickOpen() bool { return f.mp.open }

// setModelPickGroups 换一份分组清单（本地或远端）：先按 scope 收窄，再摊成行。
func (f *settingsForm) setModelPickGroups(groups []port.ModelGroup) {
	p := &f.mp
	kept := make([]port.ModelGroup, 0, len(groups))
	for _, g := range groups {
		if p.scope != "" && g.Provider != p.scope {
			continue
		}
		if len(g.Models) == 0 {
			continue
		}
		kept = append(kept, g)
	}
	p.groups = kept
	f.rebuildModelPickRows()
}

// rebuildModelPickRows 按「查询 + 折叠」把 groups 摊成扁平行：组标题一行，展开的组再逐条
// 跟一行模型。
//
// 查询命中 provider 名时整组通过；否则只留命中的模型。查询非空时**忽略折叠**——收起状态
// 是逛清单时的选择，搜索时用户明确要找某一条，替他收着只会让人以为没这条。
func (f *settingsForm) rebuildModelPickRows() {
	p := &f.mp
	p.qText = p.query.Text()
	q := normSearch(p.qText)
	p.rows = p.rows[:0]
	for _, g := range p.groups {
		all := g.Models
		models := all
		if q != "" && !strings.Contains(normSearch(g.Provider), q) {
			models = nil
			for _, m := range all {
				if strings.Contains(normSearch(m), q) {
					models = append(models, m)
				}
			}
		}
		if len(models) == 0 {
			continue
		}
		show := q != "" || !p.collapsed[g.Provider]
		p.rows = append(p.rows, modelPickRow{
			provider: g.Provider, count: len(models), folded: !show, foldable: q == "",
		})
		if !show {
			continue
		}
		for _, m := range models {
			label := m
			if p.full && p.scope == "" {
				label = g.Provider + "/" + m
			}
			p.rows = append(p.rows, modelPickRow{model: m, label: label})
		}
	}
}

// hdBtn 某 provider 组标题的点击件（get-or-create）。
func (f *settingsForm) hdBtn(provider string) *widget.Clickable {
	p := &f.mp
	if p.hdBtns == nil {
		p.hdBtns = map[string]*widget.Clickable{}
	}
	btn := p.hdBtns[provider]
	if btn == nil {
		btn = new(widget.Clickable)
		p.hdBtns[provider] = btn
	}
	return btn
}

// toggleModelPickGroup 收起/展开一个 provider 组。
func (f *settingsForm) toggleModelPickGroup(provider string) {
	p := &f.mp
	if p.collapsed == nil {
		p.collapsed = map[string]bool{}
	}
	if p.collapsed[provider] {
		delete(p.collapsed, provider)
	} else {
		p.collapsed[provider] = true
	}
	f.rebuildModelPickRows()
}

// modelPickResult 一次远端拉取的结果。失败也要回投：只有成功才投的话，那一次的 waiting
// 就永远挂着——标题右侧的「正在拉取」不下线，下一次打开也不再重试。
type modelPickResult struct {
	groups []port.ModelGroup
	err    error
}

// kickModelPick 异步拉一次服务端清单；结果到达后经旁路通道回灌（drainModelPick）。
// 失败静默：本地候选已经够用，弹层里挂一条错误提示只会让人以为整个选择器坏了。
func (f *settingsForm) kickModelPick() {
	if f.cand == nil || f.mp.waiting {
		return
	}
	if f.pickCh == nil {
		f.pickCh = make(chan modelPickResult, 1)
	}
	f.mp.waiting = true
	src, ch, win := f.cand, f.pickCh, f.win
	go func() {
		groups, err := src.Fetch(context.Background())
		select {
		case ch <- modelPickResult{groups: groups, err: err}:
		default:
		}
		if win != nil {
			win.Invalidate()
		}
	}()
}

// drainModelPick 帧首收远端结果：弹层开着就顺带刷新行（用户可能已经在里面挑了一会儿）。
func (f *settingsForm) drainModelPick() {
	if f.pickCh == nil {
		return
	}
	select {
	case r := <-f.pickCh:
		f.mp.waiting = false // 失败也是这一轮跑完了：收起提示，下次打开可以再试
		if f.mp.open && r.err == nil {
			f.setModelPickGroups(r.groups)
		}
	default:
	}
}

// syncModelPickQuery 查询框这帧收到输入就重建行。放在查询框排版之后、列表之前：
// 同一帧内完成过滤，不要等下一帧（否则打字时列表一行一行地掉）。
func (f *settingsForm) syncModelPickQuery() {
	p := &f.mp
	if p.query.Text() != p.qText {
		f.rebuildModelPickRows()
		p.list.Position = layout.Position{} // 换了查询：结果回到顶部
	}
}

// applyModelPickRow 选中第 i 行并收起弹层（组标题行与越界 no-op）。
func (f *settingsForm) applyModelPickRow(i int) {
	p := &f.mp
	if i < 0 || i >= len(p.rows) || p.rows[i].provider != "" || p.ed == nil {
		return
	}
	label := p.rows[i].label
	p.ed.SetText(label)
	// SetCaret 收 rune 下标：光标停在末尾，用户接着改也不会跳到开头。
	n := len([]rune(label))
	p.ed.SetCaret(n, n)
	f.closeModelPick()
}

// modelPickFrame 分组选择器单帧：未打开 = 零尺寸空操作。**须画在设置窗最后一层**。
func (f *settingsForm) modelPickFrame(gtx layout.Context, th *material.Theme) (layout.Dimensions, bool) {
	p := &f.mp
	if !p.open || p.ed == nil {
		return layout.Dimensions{}, false
	}
	// 整窗命中区 + 路由锚点（模态主机制，同枚举选择器）。
	area := clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops)
	gtx.Event(key.FocusFilter{Target: &p.tag})
	event.Op(gtx.Ops, &p.tag)
	area.Pop()
	if p.focus {
		p.focus = false
		// 焦点给查询框：打开就能打字过滤，比「先点一下搜索框」少一步。
		gtx.Execute(key.FocusCmd{Tag: &p.query})
	}
	for {
		// Focus 留空：焦点在查询框上（不是 p.tag），带 Focus 的过滤器一个也收不到 Esc。
		// Esc 分两级——有查询先清空（用户只是在收窄清单），清空后再关弹层。
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
			if p.query.Text() != "" {
				p.query.SetText("")
				f.rebuildModelPickRows()
				continue
			}
			f.closeModelPick()
			return layout.Dimensions{}, false
		}
	}
	// 先消费点击再画：本帧点了某一项就不该再按旧状态画一帧。
	n := len(p.rows)
	if n > len(p.buttons) {
		p.buttons = append(p.buttons, make([]widget.Clickable, n-len(p.buttons))...)
	}
	for i := 0; i < n; i++ {
		if r := p.rows[i]; r.provider != "" {
			// 组标题：点一下收起/展开。查询态不接（那时折叠被忽略，见 rebuild）——
			// 箭头也已经收掉了，再收点击等于给一个看不见的开关。
			if !r.foldable {
				continue
			}
			if f.hdBtn(r.provider).Clicked(gtx) {
				f.toggleModelPickGroup(r.provider)
				return layout.Dimensions{}, false
			}
			continue
		}
		if p.buttons[i].Clicked(gtx) {
			f.applyModelPickRow(i)
			return layout.Dimensions{}, false
		}
	}
	if p.cancel.Clicked(gtx) {
		f.closeModelPick()
		return layout.Dimensions{}, false
	}
	if !p.card.Empty() {
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &p.tag, Kinds: pointer.Release})
			if !ok {
				break
			}
			e, isPtr := ev.(pointer.Event)
			if !isPtr {
				continue
			}
			pt := image.Pt(int(e.Position.X), int(e.Position.Y))
			if !pt.In(p.card) {
				f.closeModelPick()
				return layout.Dimensions{}, false
			}
		}
	}

	// 卡片高度按行数算：行比枚举选择器密（一行 34dp），一屏最多 70% 视口。
	card := modelPickCardBox(gtx, len(p.rows))
	p.card = card
	pp := paperOf()
	paint.FillShape(gtx.Ops, color.NRGBA{R: pp.scrim.R, G: pp.scrim.G, B: pp.scrim.B, A: overlayScrimAlpha},
		clip.Rect{Max: gtx.Constraints.Max}.Op())
	paperShadow(gtx, card, gtx.Dp(unit.Dp(pp.rCard)), 14, 8, 0x38)
	paperPanel(gtx, card, gtx.Dp(unit.Dp(pp.rCard)), gtx.Dp(1), pp.card, pp.hairline)

	stack := op.Offset(card.Min).Push(gtx.Ops)
	defer stack.Pop()
	gtx.Constraints = layout.Exact(card.Size())
	f.modelPickCard(gtx, th)
	return layout.Dimensions{Size: card.Size()}, true
}

// modelPickChromeDp 卡片固定部分的高度：上下内边距 + 标题 + 提示 + 查询框 + 底行按钮。
// 估少了会把列表的最后一行压到卡片外面（离屏出图里就是半截行贴着卡片下沿）。
const modelPickChromeDp = 172

// modelPickCardBox 卡片盒（居中、限宽、按行数定高并在视口内夹取）。
func modelPickCardBox(gtx layout.Context, rows int) image.Rectangle {
	margin := gtx.Dp(overlayCardMargindp)
	avail := gtx.Constraints.Max
	w := gtx.Dp(460)
	if lim := avail.X - 2*margin; w > lim {
		w = lim
	}
	if w < gtx.Dp(240) {
		w = avail.X
	}
	h := gtx.Dp(modelPickChromeDp) + rows*gtx.Dp(34)
	if maxH := int(float64(avail.Y) * 0.7); h > maxH {
		h = maxH
	}
	if lim := avail.Y - 2*margin; h > lim {
		h = lim
	}
	if h < 1 {
		h = avail.Y
	}
	card := image.Rect(0, 0, w, h)
	return card.Add(image.Pt((avail.X-card.Dx())/2, (avail.Y-card.Dy())/2))
}

// modelPickCard 卡片内容：标题 + 操作说明 + 候选列表（可滚）+ 底行「取消」。
func (f *settingsForm) modelPickCard(gtx layout.Context, th *material.Theme) layout.Dimensions {
	p := &f.mp
	pp := paperOf()
	return layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						l := material.Label(th, paperBodySp(th), p.title)
						l.Font.Weight = font.Bold
						l.Color = pp.text
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !p.waiting {
							return layout.Dimensions{}
						}
						return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperMicroSp(th), i18n.T("ui.settings.form.model_pick_loading"))
							l.Color = pp.text3
							return l.Layout(gtx)
						})
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(th, paperMicroSp(th), i18n.T("ui.settings.form.model_pick_hint"))
				l.Color = pp.text3
				return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(8)}.Layout(gtx, l.Layout)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, editorBox(th, &p.query,
					i18n.T("ui.settings.form.model_pick_search")))
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				// 查询框刚在这帧里收过输入：先按新词重建，本帧的列表就是过滤后的
				// （等下一帧再建会让列表慢半拍，打字时一行一行地掉）。
				f.syncModelPickQuery()
				if len(p.rows) == 0 {
					msg := i18n.T("ui.settings.form.model_pick_empty")
					if p.qText != "" {
						msg = i18n.T("ui.settings.form.model_pick_nomatch")
					}
					l := material.Label(th, paperMicroSp(th), msg)
					l.Color = pp.text3
					return l.Layout(gtx)
				}
				cur := p.ed.Text()
				return p.list.Layout(gtx, len(p.rows), func(gtx layout.Context, i int) layout.Dimensions {
					r := p.rows[i]
					if r.provider != "" {
						return modelPickHeader(gtx, th, r, f.hdBtn(r.provider))
					}
					return modelPickOption(gtx, th, &p.buttons[i], r.label, modelPickSelected(r, cur))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, layout.Spacer{}.Layout),
						layout.Rigid(paperButton(th, &p.cancel, i18n.T("ui.common.cancel"), paperBtnSecondary, true)),
					)
				})
			}),
		)
	})
}

// modelPickHeader 组标题行：折叠箭头 + provider 名 + 模型数，整行可点（收起/展开）。
//
// 箭头与数量都要给：只靠名字颜色变淡看不出「这一组还能点」，也看不出收起了几条。
func modelPickHeader(gtx layout.Context, th *material.Theme, r modelPickRow, btn *widget.Clickable) layout.Dimensions {
	pp := paperOf()
	h := gtx.Dp(34)
	arrow := "▾ "
	if r.folded {
		arrow = "▸ "
	}
	if !r.foldable {
		arrow = "" // 查询态：折叠没意义，箭头也不画
	}
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Stack{Alignment: layout.W}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Constraints.Max.X, h)
				paint.FillShape(gtx.Ops, pp.hairline,
					clip.Rect(image.Rect(gtx.Dp(4), h-gtx.Dp(1), size.X-gtx.Dp(4), h)).Op())
				return layout.Dimensions{Size: size}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.Y = h
				return layout.Inset{Left: unit.Dp(4), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperMicroSp(th), arrow+r.provider)
							l.Font.Weight = font.Bold
							l.Color = pp.text3
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(th, paperMicroSp(th),
								i18n.Tf("ui.settings.form.model_pick_count", "n", r.count))
							l.Color = pp.text3
							return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, l.Layout)
						}),
					)
				})
			}),
		)
	})
}

// modelPickSelected 该行是不是当前值。
//
// 字段里存的可能是全串（模型页写 `provider/model`），也可能是裸名（降级链 / provider 行 /
// 语音页，以及从落盘配置读出来的形态）。两种都认——只认全串的话，打开选择器看不出自己
// 现在选的是哪一个。裸名恰好两家都声明时两边都打勾：那正是名字不带前缀的歧义本身，藏
// 起来不如照实说。
func modelPickSelected(r modelPickRow, cur string) bool {
	if cur == "" { // 空字段不该让「名字为空」的行（组标题）看着像选中
		return false
	}
	return r.label == cur || r.model == cur
}

// modelPickOption 一个模型选项：整行可点，当前值用勾号标出。
func modelPickOption(gtx layout.Context, th *material.Theme, btn *widget.Clickable, label string, selected bool) layout.Dimensions {
	pp := paperOf()
	h := gtx.Dp(34)
	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sz := image.Pt(gtx.Constraints.Max.X, h)
		mark := "   "
		if selected {
			mark = "✓ "
		}
		l := material.Label(th, paperBodySp(th), mark+label)
		l.Color = pp.text
		// 行高由这一行自己报，不跟着字号走：只让文字报尺寸的话，34dp 的间距会塌成一个
		// 正文行高——相邻选项贴在一起，可点范围也只有字那么高（离屏出图一眼可见）。
		return layout.Stack{Alignment: layout.W}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				if selected {
					r := image.Rectangle{Max: sz}.Inset(gtx.Dp(2))
					paint.FillShape(gtx.Ops, pp.brandSoft,
						clip.UniformRRect(r, gtx.Dp(unit.Dp(pp.rChip))).Op(gtx.Ops))
				}
				return layout.Dimensions{Size: sz}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = h // 文字在整行高度里居中
				return layout.Inset{Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(l.Layout))
				})
			}),
		)
	})
}

// modelPickBtn 某用途的「选」按钮（get-or-create：控件随表单常驻，不能每帧新建）。
func (f *settingsForm) modelPickBtn(key string) *widget.Clickable {
	if f.mpBtns == nil {
		f.mpBtns = map[string]*widget.Clickable{}
	}
	btn := f.mpBtns[key]
	if btn == nil {
		btn = new(widget.Clickable)
		f.mpBtns[key] = btn
	}
	return btn
}

// modelPickTrigger 行上的「选」按钮。候选面未接线时返回空 widget——按钮点了没反应，
// 不如不出现。
func (f *settingsForm) modelPickTrigger(th *material.Theme, key string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if f.cand == nil {
			return layout.Dimensions{}
		}
		return paperButton(th, f.modelPickBtn(key), i18n.T("ui.settings.form.model_pick"),
			paperBtnSecondary, true)(gtx)
	}
}

// modelPickClicked 消费「选」按钮的点击（键为 key）：命中即打开分组选择器。
// 各页 Events 里调（未渲染的控件 Clicked 恒假，代价可忽略）。
func (f *settingsForm) modelPickClicked(gtx layout.Context, key, title string, ed *widget.Editor, scope string, full bool) {
	if f.cand == nil || ed == nil {
		return
	}
	for f.modelPickBtn(key).Clicked(gtx) {
		f.openModelPick(title, ed, scope, full)
	}
}

// editorPick 单行编辑档 + 「选」按钮并排：编辑档仍然是编辑档（手填未声明的名字照旧），
// 按钮只是把「去别处抄一个名字」变成点两下。
func (f *settingsForm) editorPick(th *material.Theme, ed *widget.Editor, hint, key string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, editorBox(th, ed, hint)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if f.cand == nil {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: unit.Dp(8)}.Layout(gtx, f.modelPickTrigger(th, key))
			}),
		)
	}
}
