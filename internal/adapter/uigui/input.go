package uigui

import (
	"image"
	"image/color"
	"strings"
	"unicode/utf8"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// inputBar 输入栏（§15.2 骨架）：logo（拖拽把手）｜编辑器（确认态 = 提示行）｜
// 发送/停止；确认态整体切换为 [允许/拒绝] 按钮组（非模态）。
// inputBar 输入行（D49 三段式，§15.2）：[logo ⌀48] 12 [输入胶囊] 12 [send ⌀48]——三段等高
// 独立成形（各自 record → vis/羽化，间隙透明且点击穿透），中间胶囊吃掉全部剩余宽度
// （响应式：窗口宽变化只伸缩胶囊，字号/圆钮尺寸不随窗口变）。坐标原点 = 输入行段左上，
// w = 窗口宽（均经 gtx.Dp 换算为物理 px）。D54：绘制顺序 = 胶囊 → 右钮 → logo（动画
// p=0 时 logo 盖住前两者），几何按展开进度插值。
func (u *UI) inputBar(gtx layout.Context, w, absY int) {
	rowH := gtx.Dp(inputRowDp)
	// D106：展开态胶囊原地增高（瞬时切换；动画期照常 48——D76 几何不动）。
	// D184：提问面板按内容算高（inputExtraPx 同源）。
	pillH := rowH
	if extra := u.inputExtraPx(gtx); extra > 0 {
		pillH = rowH + extra
	}
	// 圆钮贴胶囊底缘：展开态下移 extra（常态 extra=0 = D49 原位、D76 不变量不动）。
	logo, pillEnd, sendEnd := inputRowRects(w, gtx.Dp(pillTopDp)+pillH-rowH, rowH,
		gtx.Dp(inputGapDp), gtx.Dp(sideMarginDp))
	// D54/D76 展开/收起几何：send 按 barP 从 logo 插值到终位（p=0 = 收起球、p=1 = D49 终位、
	// 过冲 p>1 越出终位再回落），胶囊按 send 分段导出（缩/长段双间隙恒 12、平移段成圆同步
	// 合球）；send 先收界（D57）、胶囊随夹后 send 导出 → 贴边夹掉后双间隙仍恒 12。
	pill, send := rowRectsFromSend(logo, pillEnd, sendEnd, u.barP(), w)
	if pillH != rowH {
		pill.Min.Y -= pillH - rowH // 胶囊顶缘上移（底缘与圆钮对齐）；圆角恒 24dp
	}
	clipRect := image.Rectangle{Max: u.frameSize}
	inAnim := u.expandAn.active

	// 输入胶囊（**先画**，D54 绘制顺序 = 胶囊 → 右钮 → logo）：内容**按终位整盒排版**
	// （原点 + 终宽都取 pillEnd → 文字图标不挤压、不位移），按当前胶囊矩形裁剪；
	// D77 显隐另走内容 alpha 时间线（动画期隐藏、bar 完成后淡入），裁剪只管几何揭示。
	// α 由 stepExpand 定帧（pillAlpha，两遍 layout 同帧同值）；仅 α<1 压组透明层
	//（胶囊底板不透明 → 位图命中/焦点/手势不变）。展开态（D106）内容盒与原点改取
	// 实际胶囊矩形（多行编辑从顶缘排）。
	contentBox, contentOrigin := pillEnd.Size(), pillEnd.Min
	if pillH != rowH {
		contentBox, contentOrigin = pill.Size(), pill.Min
	}
	// MODE-2：chip 的内容系矩形由 pillContent 记下，这里换成窗口系（浮层锚定与悬停判定）。
	u.modeChipLocal = image.Rectangle{}
	u.modeChipWin = image.Rectangle{}
	u.modeChipBox = image.Rectangle{}
	paint.FillShape(gtx.Ops, tok().pillBg, clip.UniformRRect(pill, rowH/2).Op(gtx.Ops))
	pst := clip.UniformRRect(pill, rowH/2).Push(gtx.Ops)
	inner := op.Offset(contentOrigin).Push(gtx.Ops)
	gtxC := gtx
	gtxC.Constraints = layout.Exact(contentBox)
	if al := u.pillAlpha; al >= 1 {
		u.pillContent(gtxC)
	} else {
		layer := paint.PushOpacity(gtx.Ops, float32(al))
		u.pillContent(gtxC)
		layer.Pop()
	}
	inner.Pop()
	pst.Pop()
	if !u.modeChipLocal.Empty() {
		// 内容系 → 窗口系：contentOrigin + 胶囊内边距（chip 记的是 Inset 内侧的原点）。
		chip := u.modeChipLocal.Add(contentOrigin).Add(image.Pt(gtx.Dp(inputPadDp), 0))
		u.modeChipWin = chip.Add(image.Pt(0, absY))
		u.modeChipBox = chip
		u.record(u.modeChipWin, gtx.Dp(6), tok().popSel, clipRect)
	}
	u.record(pill.Add(image.Pt(0, absY)), rowH/2, tok().pillBg, clipRect)

	// 右圆钮（恒在，几何不随状态变、动画期只平移，D49）：有输入 = 发送、空输入 =
	// 语音输入（D179）、生成中 = 停止——确认态不特判（D86：工具确认发生在 Turn 内，
	// 停止键照常可点，取消整轮语义不变、迟到应答缓冲兜底；/rm 等非生成中确认遇
	// 空输入为语音键，toggleVoice 在确认态不触发）。
	fill, icon, cl := tok().brandColor, iconSend, &u.sendBtn
	switch {
	case u.generating.Load():
		fill, icon, cl = tok().textError, iconStop, &u.stopBtn
	case u.micButton():
		icon = iconMic
		if u.recording.Load() {
			fill, icon = tok().textError, iconStop
		}
	}
	off := op.Offset(send.Min).Push(gtx.Ops)
	gtxS := gtx
	gtxS.Constraints = layout.Exact(send.Size())
	actionCircle(gtxS, cl, fill, icon)
	off.Pop()
	u.record(send.Add(image.Pt(0, absY)), rowH/2, fill, clipRect)

	// logo 圆钮（**最后画**，D54）：p=0 时盖住胶囊/右钮 → 像素与 layoutCollapsed 的球
	// 一致（收尾切收起态无缝）；p=1 三段不重叠、顺序无副作用。悬停 tips、拖动移窗、单击互切。
	shape := u.drawBallHalo(gtx, logo) // 三态光环围绕 logo 球，展开态照常显示
	drawLogo(gtx, logo)
	gst := clip.Rect(logo).Push(gtx.Ops)
	u.logoDrag.Add(gtx.Ops)
	u.logoRight.add(gtx.Ops, logo) // D72：右键热区 = logo 钮矩形
	gst.Pop()
	u.record(shape.Add(image.Pt(0, absY)), shape.Dx()/2, tok().brandColor, clipRect)

	// 悬浮 tips（§15.1 启动提示 / §15.2 发送·停止键）：独立底板元素随位图。
	// 显隐 = 事件态 × 光标直采（D53）：分层窗按像素 alpha 命中，光标移到透明像素/
	// 窗外后零 pointer 事件，Hover 收不到 Leave → 实测移开不消；直采离钮即熄，
	// tipShown 并入 heartbeatNeed 唤帧复评（D50 心跳底座复用）。动画期抑制（D54）。
	shown := false
	if !inAnim {
		cur := u.cursorPos()
		// D85：logo 门控 = 矩形直采 × WindowFromPoint 命中直证（事件态不可靠——
		// Enter 在「窗口出现于静止光标下/首次悬停」场景永不投递，仅 Press 会送）。
		if u.cursorHitsLogo(cur) {
			// D82/S1-1g：事实快照就绪则显多行事实卡，未就绪（零值）回退启动提示。
			if lines := u.factsCard(); len(lines) > 0 {
				u.hoverCard(gtx, absY, lines, false)
			} else {
				u.hoverTip(gtx, absY, startupHint(), false)
			}
			shown = true
		}
		// D104/D186：附件槽 tooltip（D85 直采；收起态有附件 chip = 自示意、不叠 tooltip）。
		// D188：编辑态的已有附件同样占住附件位，规则一致。
		if !shown && u.m.confirm == nil && len(u.chipItems()) == 0 &&
			u.cursorHitsRect(attachSlotRect(pillEnd, gtx.Dp(inputPadDp), rowH,
				gtx.Dp(inputIconDp)).Add(image.Pt(0, absY)), cur) {
			u.hoverTip(gtx, absY, i18n.T("ui.input.tip_attach"), false)
			shown = true
		}
		// MODE-2：旋钮 chip 的说明（D85 直采）。三条横条是缩略刻度，不解释读不出哪条是哪项。
		if !shown && !u.modeChipWin.Empty() && u.cursorHitsRect(u.modeChipWin, cur) {
			unset := i18n.T("ui.common.unset")
			eff := u.currentEffort()
			perm := u.currentPermLevel()
			if eff == "" {
				eff = unset
			}
			if perm == "" {
				perm = unset
			}
			tip := i18n.Tf("ui.input.tip_mode",
				"mode", i18n.T("mode.tier."+lowerTier(u.currentMode())), "effort", eff, "perm", perm)
			if !u.modeEnabled() {
				tip = i18n.Tf("ui.input.tip_knob_nomode", "effort", eff, "perm", perm)
			}
			u.hoverTip(gtx, absY, tip, false)
			shown = true
		}
		if u.m.confirm != nil {
			// D86：确认态三钮 tips（图标无文字，tooltip 承担可发现性）——布局几何
			// 直采 × OS 命中直证（D85 规则；Clickable.Hovered 事件态在本窗不可靠）。
			if txt, ok := u.confirmTipAt(cur); ok {
				u.hoverTip(gtx, absY, txt, true)
				shown = true
			}
		} else if u.sendBtn.Hovered() && !u.generating.Load() &&
			u.overInputBtn(true, cur) {
			txt := i18n.T("ui.input.tip_send")
			if u.micButton() {
				txt = i18n.T("ui.input.tip_voice")
				if u.recording.Load() {
					txt = i18n.T("ui.input.tip_stop_recording")
				}
			}
			u.hoverTip(gtx, absY, txt, true)
			shown = true
		}
		if u.generating.Load() && u.stopBtn.Hovered() &&
			u.overInputBtn(true, cur) {
			// D86：确认态恢复（右圆停止键不再置灰）。
			u.hoverTip(gtx, absY, i18n.T("ui.input.tip_stop"), true)
			shown = true
		}
	}
	u.tipShown = shown
	// D103 补全浮层（tips 之后画——盖住转写区下部，胶囊上方锚定）：chrome 形状整窗
	// 登记不受淡化带作用；行矩形随帧重登记（fade pass 同几何复登，bubbleRects 同构）。
	u.drawCompl(gtx, absY, pill)
	// D282 档位列表：与补全浮层同一锚定（胶囊上方、深色实色卡），压在补全浮层之上——
	// 确认态不会有补全候选，两卡同屏只是理论情形，顺序取「后画的在上」。
	u.drawLevelPick(gtx, absY, pill)
	// MODE-2 运行旋钮面板：锚在 chip 上方，画在最后（压在补全与档位列表之上——一次只
	// 开一个，顺序只为「后画的在上」这条规则不留例外）。
	u.drawKnobPanel(gtx, absY, u.modeChipBox)
}

// inputExtraDp 展开态输入带增高量（D106 单源，dp）：胶囊增高超出常排 48 的部分。
// 动画期恒 0（D76 几何不动）。提问面板（D184）按内容算高，另走 inputExtraPx。
func (u *UI) inputExtraDp() int {
	if !u.expanded || u.expandAn.active {
		return 0
	}
	return int(inputPillExpandDp - inputRowDp)
}

// inputExtraPx 增高量换算（layout 与 inputBar 同帧同值——经同一 gtx.Metric）。
func (u *UI) inputExtraPx(gtx layout.Context) int {
	if u.expandAn.active {
		return 0
	}
	if u.m.ask != nil {
		// 提问面板（D184）：高 = 内容自然高（夹 70% 窗高），与常态展开态不同源。
		if px := u.askPanelPx(gtx); px > gtx.Dp(inputRowDp) {
			return px - gtx.Dp(inputRowDp)
		}
		return 0
	}
	// D186：暂存 chip 换行时胶囊按行数再长高（单行 chip 的高度已含在展开态定高里）。
	extra := gtx.Dp(unit.Dp(u.inputExtraDp()))
	if extra == 0 {
		return 0 // 收起态不受暂存影响（汇总 chip 恒单行）
	}
	return extra + u.attachOverflowPx(gtx)
}

// inputRowRects 三段几何（纯逻辑，可测，D49/§15.2）：拓扑 = 边距 | logo | 间隙 | 胶囊 |
// 间隙 | send | 边距——两圆钮贴边距定宽（⌀ = rowH），胶囊吃掉全部剩余宽度（`grow`）。
// 参数均为已换算的 px。
func inputRowRects(w, top, rowH, gap, margin int) (logo, pill, send image.Rectangle) {
	logo = image.Rect(margin, top, margin+rowH, top+rowH)
	send = image.Rect(w-margin-rowH, top, w-margin, top+rowH)
	pill = image.Rect(margin+rowH+gap, top, w-margin-rowH-gap, top+rowH)
	return
}

// startupHint 启动提示（装配根对 GUI 不再发 Say 启动行，§15.1）。GUI 没有 Ctrl+C
// 取消绑定（选区存续期 Ctrl+C 只做复制），停止生成走右钮方块——提示照实写。
// 取词函数而非包级常量：常量的值在包初始化时定，那时 i18n.Use 还没跑（同 settings_page
// 里 pageName 的注释）。
func startupHint() string { return i18n.T("ui.input.startup_hint") }

// tipBg 悬浮 tips 底色（实色——位图合成下元素必须自带底板）。
var tipBg = color.NRGBA{R: 0x26, G: 0x2A, B: 0x2E, A: 0xFF}

// hoverTip 悬浮提示卡片：画在胶囊上沿之上（输入栏段局部坐标，可为负 → 溢出到
// 转写区之上，无遮挡裁剪）；自带底板并登记形状。rightAlign=右对齐到胶囊内边距
// （发送键），false=左对齐（logo）。单行 = hoverCard 的单行特例（D82）。
func (u *UI) hoverTip(gtx layout.Context, absY int, text string, rightAlign bool) {
	u.hoverCard(gtx, absY, []string{text}, rightAlign)
}

// hoverCard 多行悬浮提示卡（D82/S1-1g，泛化自单行 tips）：texts 逐行左对齐、宽度取
// 最宽行；画在胶囊上沿之上（输入栏段局部坐标，可为负 → 溢出到转写区之上，无遮挡
// 裁剪）；自带底板并登记形状（形状规则同单行）。rightAlign=右对齐到胶囊内边距
// （发送键），false=左对齐（logo）。
func (u *UI) hoverCard(gtx layout.Context, absY int, texts []string, rightAlign bool) {
	if len(texts) == 0 {
		return
	}
	type line struct {
		op op.CallOp
		w  int
		h  int
	}
	lines := make([]line, 0, len(texts))
	w, h := 0, 0
	for _, text := range texts {
		m := op.Record(gtx.Ops)
		cap := material.Caption(u.th, text)
		cap.Color = tok().popText
		dims := cap.Layout(gtx)
		lines = append(lines, line{op: m.Stop(), w: dims.Size.X, h: dims.Size.Y})
		w = max(w, dims.Size.X)
		h += dims.Size.Y
	}
	padX, padY := gtx.Dp(tipsPadXDp), gtx.Dp(tipsPadYDp)
	radius := gtx.Dp(tipsRadiusDp)
	x := gtx.Dp(sideMarginDp)
	if rightAlign {
		x = gtx.Constraints.Max.X - gtx.Dp(sideMarginDp) - w - 2*padX
		if x < 0 {
			x = 0
		}
	}
	y := gtx.Dp(pillTopDp) - h - 2*padY - gtx.Dp(tipsUpGapDp)
	bgRect := image.Rectangle{
		Min: image.Pt(x, y),
		Max: image.Pt(x+w+2*padX, y+h+2*padY),
	}
	// D282：底板改走与补全候选、档位列表同一套浮层令牌（跟主题走，不再固定深色）。
	u.popCard(gtx, bgRect, radius, bgRect.Add(image.Pt(0, absY)))
	ly := bgRect.Min.Y + padY
	for _, ln := range lines {
		inner := op.Offset(image.Pt(bgRect.Min.X+padX, ly)).Push(gtx.Ops)
		ln.op.Add(gtx.Ops)
		inner.Pop()
		ly += ln.h
	}
}

// updateEditor 消费编辑器事件（Enter → SubmitEvent → 提交）。material.Editor.Layout
// 内部也会 Update 但丢弃返回的 SubmitEvent——必须在渲染前自己循环取尽。
// D92：编辑态额外拉取 Esc = 取消（清目标与编辑框；与 D91 选区 Escape 清除同为广播
// 过滤器，同按时二者皆发生——语义相容）。
func (u *UI) updateEditor(gtx layout.Context) {
	if u.m.ask != nil {
		return // D184：提问面板持键盘（面板内的「自己输入」由 updateAsk 消费）
	}
	if u.m.confirm != nil {
		u.updateReasonEditor(gtx) // D86：确认态 = 原因编辑器消费按键（主编辑器隐藏）
		return
	}
	if u.m.editTarget != "" {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
				if u.complEsc { // D103：浮层开启期 Esc 先关浮层（complUpdate 已处理），不取消编辑
					u.complEsc = false
					continue
				}
				u.cancelEdit()
				break
			}
		}
	}
	// D106：展开态 Esc = 收起（文本保留压平）；优先级让浮层（complEsc/complOpenNow）
	// 与编辑态（上方分支）——本过滤器 Focus 限编辑器，编辑器无 Esc 语义无冲突面。
	if u.expanded && u.m.editTarget == "" && !u.complOpenNow && !u.complEsc {
		for {
			ev, ok := gtx.Event(key.Filter{Focus: &u.editor, Name: key.NameEscape})
			if !ok {
				break
			}
			if ke, isKey := ev.(key.Event); isKey && ke.State == key.Press {
				u.setExpanded(false)
				break
			}
		}
	}
	if !u.inFadePass {
		u.caretFocused = gtx.Focused(&u.editor) // 真窗 pass 捕获（fade pass 零 Source 恒 false）
	}
	// 编辑器不再每帧回投常驻焦点（D63）：无条件的 FocusCmd 会与行获焦竞态——
	// Selectable.Focused() 滞后一帧，编辑器会把刚点选的行的焦点抢回（选区隐没、
	// Ctrl+C 失效）。焦点来源收口为：focusPending（呼出/展开，anim.go）、编辑器
	// 自带点击取焦、newUI 初始焦点。
	// D187：剪贴板里有图就抢这一下 Ctrl+V（没图不注册过滤器，按键留给编辑器做文本
	// 粘贴）。必须在 editor.Update 之前——Gio 的事件先取先得，编辑器会把键吞掉。
	u.pasteImageKey(gtx)
	// D272：输入栏三键（ui.keys）。带修饰的那两个必须先于 editor.Update——编辑器对
	// Enter 注册的是「提交」，对 Shift+Enter 注册的是「换行」，两者都要先被本程序认领，
	// 否则「Shift+Enter = 引导」这条就成了空话。纯 Enter 仍走编辑器 SubmitEvent
	//（补全浮层 D103 认领 Enter 的既有路径不变）。
	u.sendKeys(gtx)
	// D250：收起态单行编辑时 ↑↓ 翻输入历史。同样必须先于 editor.Update（编辑器对
	// ↑↓ 注册的是「不在开头就 MoveLines」，单行里编辑器会把光标推到行首行尾）。
	u.historyKeys(gtx)
	for {
		evt, ok := u.editor.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := evt.(widget.SubmitEvent); isSubmit {
			// D250：Enter 只提交，不再兼职补全判定——补全一律走 Tab（readline 的
			// menu-complete 规则：Tab 才是「换一个候选」，Enter 是「就按现在这样发」）。
			u.submitEditor()
		}
	}
}

// sendKeys 输入栏三键（D272 / ui.keys）：认领「带修饰的 Enter」这一类组合。
//
// 为什么必须在 editor.Update 之前：编辑器自己注册了 Enter = 提交、Shift+Enter = 换行。
// 本程序要把 Shift+Enter 抽走当「引导」、把 Ctrl+Enter 抽走当「换行」，就只能先到先得。
// 纯 Enter 不在这里处理——补全浮层（D103）认领 Enter 的路径不能动，Enter 照旧产出 SubmitEvent。
//
// **两个键名都要认**：Gio 把主回车报成 `key.NameReturn`（"⏎"），小键盘的才是
// `key.NameEnter`（"⌤"）。只认后者的话，真实键盘上的 Shift+Enter 会从本程序手里漏过去，
// 被编辑器当换行吃掉（单行胶囊里看不见，用户看到的就是「按了没反应」）。
func (u *UI) sendKeys(gtx layout.Context) {
	if u.m.confirm != nil || u.m.ask != nil || u.inFadePass {
		return // 确认态/提问态：键入是应答，不是消息（§15.2）；淡出源不消费事件
	}
	if u.collapsed || !gtx.Focused(&u.editor) {
		return
	}
	type bound struct {
		b    uicommon.Binding
		what int // 0 = send、1 = steer、2 = newline
	}
	list := []bound{{u.keys.Send, 0}, {u.keys.Steer, 1}, {u.keys.Newline, 2}}
	for _, x := range list {
		if x.b.Key != "Enter" || x.b.Mods == 0 {
			continue // 只认领带修饰的 Enter（纯 Enter 归编辑器的 SubmitEvent）
		}
		want := gioMods(x.b.Mods)
		filters := []event.Filter{
			key.Filter{Focus: &u.editor, Name: key.NameReturn, Required: want},
			key.Filter{Focus: &u.editor, Name: key.NameEnter, Required: want},
		}
		for {
			ev, ok := gtx.Event(filters...)
			if !ok {
				break
			}
			ke, isKey := ev.(key.Event)
			if !isKey || ke.State != key.Press {
				continue
			}
			if gioMods(gioEventMods(ke.Modifiers)) != want {
				continue // Ctrl+Shift+Enter 之类：不认领，留给编辑器（换行）
			}
			switch x.what {
			case 1:
				u.submitLine(port.DeliverySteer) // 空闲时与发送等价（§5.19）
			case 2:
				// 换行顺带展开成多行（gui-design §15.2）：单行胶囊里塞了换行只会被裁掉，
				// 用户看不见自己刚换了一行。
				if !u.expanded {
					u.setExpanded(true)
				}
				u.editor.Insert("\n")
			default:
				u.submitEditor()
			}
		}
	}
}

// gioMods 端口规则的修饰键位集 → Gio 的 key.Modifiers。
func gioMods(m uicommon.Mods) key.Modifiers {
	var out key.Modifiers
	if m&uicommon.ModCtrl != 0 {
		out |= key.ModCtrl
	}
	if m&uicommon.ModShift != 0 {
		out |= key.ModShift
	}
	if m&uicommon.ModAlt != 0 {
		out |= key.ModAlt
	}
	if m&uicommon.ModSuper != 0 {
		out |= key.ModSuper
	}
	return out
}

// gioEventMods 事件里的修饰键折回端口规则（只保留本程序认识的四位）。
func gioEventMods(m key.Modifiers) uicommon.Mods {
	var out uicommon.Mods
	if m&key.ModCtrl != 0 {
		out |= uicommon.ModCtrl
	}
	if m&key.ModShift != 0 {
		out |= uicommon.ModShift
	}
	if m&key.ModAlt != 0 {
		out |= uicommon.ModAlt
	}
	if m&key.ModSuper != 0 {
		out |= uicommon.ModSuper
	}
	return out
}

// historyKeys ↑↓ 翻输入历史（D250）：只在收起态、主编辑器持焦、无编辑态时生效——展开态
// （Shift+Enter 多行）方向键要留给光标，编辑既有消息时也不该被历史打断。没有历史时不抢
// 这两个键（否则编辑器的行内跳转也一起没了）。命中即改编辑框内容并把光标放到末尾。
func (u *UI) historyKeys(gtx layout.Context) {
	if u.expanded || u.m.editTarget != "" || len(u.ihist.lines) == 0 || !gtx.Focused(&u.editor) {
		return
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &u.editor, Name: key.NameUpArrow},
			key.Filter{Focus: &u.editor, Name: key.NameDownArrow},
		)
		if !ok {
			return
		}
		ke, isKey := ev.(key.Event)
		if !isKey || ke.State != key.Press {
			continue
		}
		var line string
		var hit bool
		switch ke.Name {
		case key.NameUpArrow:
			line, hit = u.ihist.prev(u.editor.Text())
		case key.NameDownArrow:
			line, hit = u.ihist.next()
		}
		if !hit {
			continue
		}
		u.editor.SetText(line)
		n := utf8.RuneCountInString(line)
		u.editor.SetCaret(n, n)
	}
}

// drawEditorSelection 淡出源渲染的**选区高亮**自绘（D133）：material.Editor 的选区与 caret
// 同受 gtx.Focused 门控（paintSelection 里 `if !gtx.Focused(e) { return }`），而淡出源的
// Source 是零值（disabled）⇒ 恒 false ⇒ 输入栏拖选出的选区**从不进位图**（用户报障
// 2026-10-13：光标跟手、看不见选区）。D62 只补了 caret，这里补选区：经 Editor.Regions
// 取 [start,end) 的行盒、按 selection 色铺（与转写区行选区同规则 selColor）。
//
// **必须在 ed.Layout 之前调用**：选区要在文字**底下**（Gio 的顺序是 paintSelection →
// paintText）；而 Regions 读的是上一次量期结果——淡出源与真窗 pass 同帧同几何同文本
// （本函数只在 fade pass 调），量期结果一致；首帧无结果则本帧不画（下一帧即有）。
func (u *UI) drawEditorSelection(gtx layout.Context, ed *widget.Editor) {
	start, end := ed.Selection()
	if start == end {
		return
	}
	if start > end {
		start, end = end, start
	}
	u.edSelRegions = ed.Regions(start, end, u.edSelRegions[:0])
	for _, r := range u.edSelRegions {
		if r.Bounds.Empty() {
			continue
		}
		a := clip.Rect(r.Bounds).Push(gtx.Ops) // 只裁选区盒——paint.Fill 覆盖整个当前裁剪区
		paint.Fill(gtx.Ops, selColor(u.th.Palette.ContrastBg))
		a.Pop()
	}
}

// drawCaret 淡出源渲染的 caret 自绘（D62）：material.Editor 的 caret 由 gtx.Focused
// 门控（零值 Source 恒 false，见 editor.layout），fade pass 里编辑器不画 caret——按
// CaretCoords（相对编辑器原点、y = 基线）补画一根 2px 实心杆，高度按行高近似
// （CaretInfo 未导出，asc/desc 用 0.8/0.2 行高拆分）。常显不闪：闪烁由真窗 pass 的
// InvalidateCmd 驱动，fade pass 无事件源、帧率随唤帧走，跟闪会冻在半相位。
func (u *UI) drawCaret(gtx layout.Context, dims layout.Dimensions) {
	c := u.editor.CaretCoords()
	rect := caretRect(c, u.caretLineH(gtx))
	rect.Min.X = max(rect.Min.X, 0) // 空文本时 caret 贴原点，杆宽一半越出编辑器盒
	if rect.Empty() {
		return
	}
	cl := clip.Rect(rect).Push(gtx.Ops) // 只裁 caret 杆——paint.Fill 覆盖整个当前裁剪区
	paint.Fill(gtx.Ops, u.th.Palette.Fg)
	cl.Pop()
}

// caretRect 光标杆矩形（D106 修订⑴）：基线 c.Y、按行高 lineH 的 0.8/0.2 拆分——
// 高度只随**行高**、不随内容高（原实现用编辑器内容高，多行下光标正比于行数伸长）。
func caretRect(c f32.Point, lineH int) image.Rectangle {
	asc := int(float64(lineH) * 0.8)
	return image.Rect(int(c.X)-1, int(c.Y)-asc, int(c.X)+1, int(c.Y)-asc+lineH)
}

// caretLineH 编辑器单行行高（D106 修订⑴）：同字号单行量测——多行下内容高 = 整块高
// 不可用。字号与 pillContent 的编辑器设置（15sp）保持一致。
func (u *UI) caretLineH(gtx layout.Context) int {
	_, dims := complMeasure(gtx, func(gtx layout.Context) layout.Dimensions {
		s := material.Body2(u.th, "行")
		s.TextSize = unit.Sp(15)
		return s.Layout(gtx)
	})
	return dims.Size.Y
}

// updateReasonEditor 消费确认态原因编辑器事件（D86）：Enter → SubmitEvent → 拒绝
// （附原因；允许/提升必经按钮）。焦点一次性让入（reasonFocus，主编辑器确认态隐藏
// ——不转移则键入落空），沿 D63 规则不回投常驻焦点。
func (u *UI) updateReasonEditor(gtx layout.Context) {
	if !u.inFadePass {
		u.caretFocused = gtx.Focused(&u.reasonEd) // 真窗 pass 捕获（同主编辑器）
	}
	if u.reasonFocus {
		u.reasonFocus = false
		gtx.Execute(key.FocusCmd{Tag: &u.reasonEd})
	}
	for {
		evt, ok := u.reasonEd.Update(gtx)
		if !ok {
			break
		}
		if _, isSubmit := evt.(widget.SubmitEvent); isSubmit {
			u.m.replyConfirm(port.ConfirmAnswer{Reason: u.confirmReason()})
		}
	}
}

// drawReasonCaret 原因编辑器 fade pass caret 自绘（drawCaret 的 reasonEd 版，D86）。
func (u *UI) drawReasonCaret(gtx layout.Context, dims layout.Dimensions) {
	c := u.reasonEd.CaretCoords()
	asc := int(float64(dims.Size.Y) * 0.8)
	rect := image.Rect(int(c.X)-1, int(c.Y)-asc, int(c.X)+1, int(c.Y)+dims.Size.Y-asc)
	rect.Min.X = max(rect.Min.X, 0)
	if rect.Empty() {
		return
	}
	cl := clip.Rect(rect).Push(gtx.Ops)
	paint.Fill(gtx.Ops, u.th.Palette.Fg)
	cl.Pop()
}

// confirmReason 取原因文本（TrimSpace + 控制序列消毒，同确认问句规则）。
func (u *UI) confirmReason() string {
	return sanitizeControl(strings.TrimSpace(u.reasonEd.Text()))
}

// submitEditor 提交编辑器内容（发送键与 Enter 同路）；确认态无动作——D86：应答经
// 三钮/原因框 Enter，拦截以防主编辑器旧草稿被 submit 误当 y/N 应答。
func (u *UI) submitEditor() { u.submitLine(port.DeliveryQueue) }

// submitLine 提交编辑器内容，按档位决定「现在发」还是「进待发清单」（D272）。
//
// 生成中 + 纯文本新消息 → 进清单（排队或引导），编辑器清空、界面上多一行待发条；
// 其余情形（空闲、编辑既有消息、带附件、命令）照旧走输入通道——那不是「插话」，
// 是一条要按原路走的消息（附件与命令都不进清单，见 §5.19 边界）。
func (u *UI) submitLine(d port.Delivery) {
	if u.m.confirm != nil || u.m.ask != nil {
		return // D86/D184：确认态与提问态都不走主编辑器提交
	}
	text := strings.TrimSpace(u.editor.Text())
	// D188：编辑态带附件操作（删已有 / 加新的）时，空文本也照常提交——那是「只改附件」。
	if text == "" && !u.m.editHasAttachOp() {
		if u.m.editTarget != "" { // D92：编辑态空提交 = 取消
			u.cancelEdit()
		}
		return
	}
	// D272：生成中的纯文本新消息进待发清单——本轮还卡在 Handle 里，走输入通道等于
	// 「等本轮结束才有人取」。清单由会话持有、界面直接写，内核在下一个请求边界取用。
	if u.generating.Load() { // 只在生成中：空闲时插话键与发送等价（§5.19）
		// 命令不进清单：斜杠命令是「对会话做的事」（切会话、改设置、取消任务），把斜杠命令
		// 塞进待发条再等一轮结束才执行，只会让用户以为没生效。照旧走输入通道排队。
		isCmd := strings.HasPrefix(text, "/")
		if !isCmd && u.m.editTarget == "" && len(u.m.stagedFiles) == 0 && u.pending() != nil {
			if u.addPending(text, d) {
				u.editor.SetText("")
				if u.m.editTarget == "" {
					u.rememberInput(text)
					u.clearDraft() // DRAFT（D397）：这句已经在待发条上了，草稿不该再带回来
				}
				if u.expanded {
					u.setExpanded(false)
				}
				return
			}
			// 收不下（满/超长）：提示已由 addPending 给出，别把这行再塞进输入通道——
			// 那会变成「既在待发条上又在队列里」的两份。
			return
		}
	}
	u.editor.SetText("")
	// D250：进输入历史。编辑既有消息走的也是这里（submitEditor），但那不是「用户打的
	// 一句话」，翻历史时翻回来只会是一条被改过的旧正文，故只在普通输入时记。
	if u.m.editTarget == "" {
		u.rememberInput(text)
		u.clearDraft() // DRAFT（D397）：发送成功即清草稿（编辑既有消息不算：那份草稿是另起的头）
	}
	u.m.submit(text)
	// D106 修订⑥：发送后自动收起——长文输完即走，胶囊回常态（编辑态与仅附件提交同路；
	// 文本已清、焦点随 setExpanded 保持）。
	if u.expanded {
		u.setExpanded(false)
	}
}

// cancelEdit 退出编辑态（D92）：清目标节点与编辑框（Esc / 空提交共用）；分片序号随收
// （D107② 生命周期与 editTarget 同步）。D188：已有附件快照与删除标记一起清，新增暂存
// 保留（用户在选择文件时已经花过力气，Esc 不该把新增暂存一起扔掉）。
func (u *UI) cancelEdit() {
	u.m.editTarget = ""
	u.m.editMode = conversation.Fresh
	u.m.editPart = -1
	u.m.editAtts = nil
	u.m.editDropped = nil
	u.editor.SetText("")
}

// setExpanded 切换展开态（D106；修订⑶ 收起保留换行）：编辑器 SingleLine 随动、焦点
// 保持；切换不触 buffer——已有 \n 原样保留（单行胶囊内显示溢出裁剪可接受，数据保真
// 优先：提交恒发真实文本，重新展开即完整多行）。
func (u *UI) setExpanded(on bool) {
	if u.expanded == on {
		return
	}
	u.expanded = on
	u.editor.SingleLine = !on
	u.focusPending = true
}
