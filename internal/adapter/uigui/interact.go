package uigui

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"

	"image"
	"io"
	"strings"
	"time"

	"gioui.org/gesture"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// frameItems 定稿块 + 实时思考/草稿（流式可见；对齐 D33"流式原样、定稿渲染"规则）。
// 助手定稿块 = 单条目携 markdown 结构块（D66 单回复单气泡），工具块 = 合并 chip
// 携块序（D67），live 草稿原样单行；带分叉的正文块后紧跟一条分叉条（D81）。
func (u *UI) frameItems() []blockView {
	u.resetBlockOff() // TASKUI：块定位偏移每帧复位（工具块在绘制期记录）
	strips := u.branchStrips()
	next := 0 // strips 按块序升序，指针单向前进即对齐
	items := make([]blockView, 0, len(u.m.blocks)+len(strips)+2)
	// Turn 过程折叠（D326）：本轮的过程块折成一行摘要，展开态按原样铺回；开合是动画
	// （D332）。分组每帧重算（turnAnchors 供点击消费期回查）。
	groups := u.scanTurnGroups()
	u.turnAnchors = groups
	shown, childV, openStart, folded := u.turnFramePlan(groups)
	for bi, b := range u.m.blocks {
		if tv, ok := openStart[bi]; ok {
			items = append(items, blockView{kind: blockTurn, turn: tv, bi: tv.slot, id: tv.id})
			if !shown[tv.slot] {
				// 折叠态的组内块不出条目，但锚在它们上的分叉条不能丢（D89：纯工具轮
				// 锚在 chip 上）——顺延到摘要行之后。
				for next < len(strips) && tv.hasBlock(strips[next].blockIdx) {
					s := strips[next]
					items = append(items, blockView{kind: blockBranch, branch: &s})
					next++
				}
			}
		}
		if folded[bi] {
			continue
		}
		switch {
		case b.kind == blockAssistant:
			// D207：纯图段（有图无字）不解析 markdown——mdBlocks("") 会兜底回一个
			// 空段落，白占一行高。
			var md []mdBlock
			if strings.TrimSpace(b.text) != "" {
				md = u.mdBlocks(b.text)
			}
			items = append(items, blockView{
				kind: blockAssistant, md: md, imgs: b.imgs, bi: bi, id: b.id, raw: b.text,
			})
		case b.kind == blockTool && b.chip != nil:
			// bi 同填（D100：chip 右键经 bubbleHit.bi 回查 chip 态；chipIdx = 点击件缓存槽）。
			items = append(items, blockView{kind: blockTool, chip: b.chip, chipIdx: bi, bi: bi})
		default:
			items = append(items, blockView{
				kind: b.kind, text: b.text, ms: b.ms, bi: bi, id: b.id,
				imgs: b.imgs, source: b.source, trigger: b.trigger, inline: b.inline, cmds: b.cmds,
				confirms: b.confirms,
			})
		}
		if next < len(strips) && strips[next].blockIdx == bi {
			s := strips[next] // 拷贝：条目持值，避免共享切片元素
			items = append(items, blockView{kind: blockBranch, branch: &s})
			next++
		}
	}
	if u.m.Think.Len() > 0 {
		items = append(items, blockView{kind: blockThinking, text: u.m.Think.String(), live: true})
	}
	if u.m.Drafting || u.m.Draft.Len() > 0 {
		items = append(items, blockView{
			kind: blockAssistant,
			text: strings.TrimRight(u.m.Draft.String(), "\n"),
			live: true,
		})
	}
	// D272 引导消息：已经说出口、等下一次请求取走的话。引导消息比排队更靠近当下，所以直接
	// 铺在转写区末尾（用户气泡原样），而不是挤在输入栏上方的待发条里——那里只留排队。
	for _, it := range u.pendingSteers() {
		items = append(items, blockView{kind: blockUser, text: it.Text, live: true, pendID: it.ID})
	}
	// 组内子行的整行揭示（D332）：出场/退场都是高度从 0 长到满（或反之）。
	applyReveals(items, childV)
	return items
}

// turnFramePlan 本帧的 Turn 组布局计划：哪些组算「摊开」（子行出条目、摘要行让位）、
// 每个子块以多大的揭示因子出来、摘要行挂在哪、哪些子块要折着。
//
// 揭示因子在这里**声明**一次（目标变了才起时间线，同帧幂等）：组自身一个，每个子行
// 一个；错峰展开自上而下、收起自下而上，最多 motionStaggerMax 档。
func (u *UI) turnFramePlan(groups map[int]*turnView) (shown map[int]bool, childV map[int]float64, openStart map[int]*turnView, folded []bool) {
	shown = make(map[int]bool, len(groups))
	childV = make(map[int]float64, len(u.m.blocks))
	for slot, tv := range groups {
		open := u.turnIsOpen(tv)
		shown[slot] = u.revealFor(blockKey{blockTurn, slot}, open) > 0
		for i, sub := range tv.blocks {
			d := i
			if !open {
				d = len(tv.blocks) - 1 - i
			}
			if d > motionStaggerMax {
				d = motionStaggerMax
			}
			childV[sub.bi] = u.revealForDelay(blockKey{blockTurn, sub.bi}, open,
				time.Duration(d)*motionStaggerMs*time.Millisecond)
		}
	}
	u.turnShow = shown
	folded = make([]bool, len(u.m.blocks))
	// 摘要行恒挂在组首块前（过程先于结论）：折叠态子块不出条目，摘要就是唯一一行，
	// 位置与贴在正文前时完全一样——开合不再有整行跳位。
	openStart = make(map[int]*turnView, len(groups))
	for slot, tv := range groups {
		if len(tv.blocks) > 0 {
			openStart[tv.start] = tv // 摘要行常驻：折叠态它就是唯一一行
		}
		if shown[slot] {
			continue // 摊开（含动画中）：子行按自己的揭示因子出条目
		}
		for _, sub := range tv.blocks {
			folded[sub.bi] = true
		}
	}
	return shown, childV, openStart, folded
}

// applyReveals 给组内子行挂上整行揭示因子（只挂真正的子行，live 条目不动）。
func applyReveals(items []blockView, childV map[int]float64) {
	for i := range items {
		if items[i].live || items[i].kind == blockTurn {
			continue
		}
		if v, ok := childV[items[i].bi]; ok && v < 1 {
			items[i].anim = true
			items[i].reveal = v
		}
	}
}

// statusText 状态行文本（数据源同 uitui Status 回调：Model/Level/Effort 现取）。
// D185：无人值守开启时「无人值守」标记**常驻**（空闲也显示）——否则用户回来只看到
// 一串「已拒绝」，会当成 bug。
func (u *UI) statusText() string {
	unattended := false
	if u.opts.Status != nil {
		unattended = u.opts.Status().Unattended
	}
	if u.generating.Load() {
		phase := i18n.T("ui.state.generating")
		if u.m.Think.Len() > 0 {
			phase = i18n.T("ui.state.thinking")
		}
		parts := []string{phase}
		if u.opts.Status != nil {
			st := u.opts.Status()
			if st.Model != "" {
				parts = append(parts, st.Model)
			}
			if st.Level != "" {
				parts = append(parts, st.Level)
			}
			if st.Effort != "" {
				parts = append(parts, st.Effort)
			}
		}
		if unattended {
			parts = append(parts, i18n.T("ui.state.unattended"))
		}
		return strings.Join(parts, " · ")
	}
	// D92/D97 编辑态提示（无生成状态时占用状态行；生成优先——编辑可跨生成提交排队）；
	// 方式后缀让当前修订方式在提交前始终可见（D97④）。
	if u.m.editTarget != "" {
		var hint string
		switch u.m.editMode {
		case conversation.Carry:
			hint = i18n.T("ui.state.edit_hint_carry")
		case conversation.Clone:
			hint = i18n.T("ui.state.edit_hint_clone")
		default:
			hint = i18n.T("ui.state.edit_hint")
		}
		if unattended {
			return i18n.Tf("ui.state.unattended_hint", "hint", hint)
		}
		return hint
	}
	if unattended {
		return i18n.T("ui.state.unattended_deny")
	}
	return ""
}

// flushCopy 处理挂起的复制请求（D92，frame 每帧调用）：clipboard.WriteCmd 须在 Gio
// 帧上下文执行——shell 线程分发的 copyMsg 经主循环记账（pendingCopy）到这里写入磁盘。
func (u *UI) flushCopy(gtx layout.Context) {
	if u.pendingCopy == "" {
		return
	}
	t := u.pendingCopy
	u.pendingCopy = ""
	gtx.Execute(clipboard.WriteCmd{
		Type: "application/text", // Gio 自家 Selectable 复制同款 MIME（selCopy 同款）
		Data: io.NopCloser(strings.NewReader(t)),
	})
}

// updateClicks 控件行为：发送/停止/允许/拒绝（logo 手势与悬停在 updateLogo）。
// D54：动画期间几何在动（右钮半程在飞），不接受点击。
func (u *UI) updateClicks(gtx layout.Context) {
	if u.expandAn.active {
		return
	}
	// 发送键（D272）：生成中不再是「发出去」而是「排一条」；按住 Shift 点击 = 引导。
	// 取 Click 而不是 bool——修饰键只有 Click 里带。
	if c, ok := u.sendBtn.Update(gtx); ok {
		switch {
		case u.micButton():
			u.toggleVoice() // 空输入：右钮是语音键（D179）
		case u.generating.Load():
			d := port.DeliveryQueue
			if c.Modifiers.Contain(key.ModShift) {
				d = port.DeliverySteer
			}
			u.submitLine(d)
		default:
			u.submitEditor()
		}
	}
	if u.stopBtn.Clicked(gtx) {
		u.interruptNow() // 生成中发送键变停止键（§15.2）
	}
	if u.allowBtn.Clicked(gtx) {
		u.m.replyConfirm(port.ConfirmAnswer{Allow: true})
	}
	if u.denyBtn.Clicked(gtx) {
		u.m.replyConfirm(port.ConfirmAnswer{Reason: u.confirmReason()})
	}
	if u.elevateBtn.Clicked(gtx) {
		u.toggleLevelPick() // D282：开/收档位列表（选完由 runner 按新档重判）
	}
	if u.persistBtn.Clicked(gtx) && u.confirmPersistable() {
		// D282：放行这一次 + 让判定侧把范围写进策略表。范围（工具级还是目录级）由
		// runner 算，界面只说「别再问这个」。
		u.m.replyConfirm(port.ConfirmAnswer{Allow: true, Persist: true})
	}
	if u.m.confirm != nil && u.levelPickOpen {
		for i := range u.levelBtns {
			if i < len(permLevels) && u.levelBtns[i].Clicked(gtx) {
				u.pickLevel(permLevels[i])
				break
			}
		}
	}
	if u.attachBtn.Clicked(gtx) {
		u.plat.RequestFileDialog() // D104：附件槽 → shell 线程文件选择框（模态泵不嵌 Gio 泵）
	}
	if u.modeBtn.Clicked(gtx) {
		u.toggleModePick() // MODE-2：开/收运行旋钮面板
	}
	u.knobClicks(gtx) // 面板的点选与「点卡外收起」
	u.jobClicks(gtx)  // JOBUI：任务入口 chip 与面板点击（停止在后台执行）
	u.waitClicks(gtx) // TASKUI：等待条上的转后台/停止/定位与「还有 N 个」
	if u.attachClear.Clicked(gtx) {
		u.m.clearAttach() // D186：收起态汇总 chip 点击 = 清空全部暂存
	}
	// D188：编辑态已有附件的 chip 点击 = 标记删除/恢复（提交时翻成 --drop N）。
	if u.m.editTarget != "" {
		for _, att := range u.m.editAtts {
			if u.editAttClick(att.Index).Clicked(gtx) {
				u.m.toggleEditAtt(att.Index)
				break
			}
		}
	}
	for i := range u.m.stagedFiles {
		if u.attachClick(i).Clicked(gtx) {
			u.m.unstageAttach(i) // D186：展开态 chip 点击 = 移除该项
			break
		}
	}
	if u.expandBtn.Clicked(gtx) {
		u.setExpanded(!u.expanded) // D106：展开/收起切换
	}
	u.updateAskClicks(gtx) // D184：提问面板控件（进度段/选项/底部按钮/最小化）
	// 工具 chip 头部点击 → 折叠/展开（D67；m.blocks 只增，块序即 chipIdx）。
	for i, b := range u.m.blocks {
		if b.kind == blockTool && b.chip != nil {
			c := b.chip
			if u.chipClick(i).Clicked(gtx) {
				if u.chipOpen == nil {
					u.chipOpen = map[int]bool{}
				}
				u.chipOpen[i] = !u.chipOpen[i]
				continue
			}
			if u.chipJobButtons(c) {
				ctl := u.chipJobCtl(i)
				switch {
				case ctl.detach.Clicked(gtx):
					u.detachJobID(c.jobID)
					continue
				case ctl.stop.Clicked(gtx):
					u.killJobID(c.jobID)
					continue
				}
			}
			// TASKUI：输出块「查看全文」（只在展开态画出时才会登记点击）。
			if c.jobID != "" && u.chipIsOpen(i, c) && u.chipJobCtl(i).full.Clicked(gtx) {
				u.requestJobFull(c.jobID)
				continue
			}
		}
	}
	// 思考块折叠行点击 → 展开/收起（D182；定稿默认折叠，流式条目没有折叠行）。
	for i, b := range u.m.blocks {
		if b.kind == blockThinking && u.thinkClick(i).Clicked(gtx) {
			if u.thinkOpen == nil {
				u.thinkOpen = map[int]bool{}
			}
			u.thinkOpen[i] = !u.thinkOpen[i]
		}
	}
	// Turn 过程摘要行点击 → 展开/收起（D326；开合按 turnID 记，跨块序稳定；
	// turnAnchors 是 frameItems 每帧重算的分组，槽位恒取组尾 assistant 块序——
	// 展开态摘要行铺在组首块前，行内的点击件也用这个槽，两态才连得上。
	for _, tv := range u.turnAnchors {
		if u.turnClick(tv.slot).Clicked(gtx) {
			if u.turnOpen == nil {
				u.turnOpen = map[conversation.MessageID]bool{}
			}
			u.turnOpen[tv.id] = !u.turnOpen[tv.id]
		}
	}
	// 命令折叠条点击 → 展开/收起（D265；整条都是热区，默认折叠只留一行文案）。
	for i, b := range u.m.blocks {
		if b.kind == blockCommand && u.cmdClick(i).Clicked(gtx) {
			if u.cmdOpen == nil {
				u.cmdOpen = map[int]bool{}
			}
			u.cmdOpen[i] = !u.cmdOpen[i]
		}
	}
	// 权限确认折叠条点击 → 展开/收起（整条都是热区，默认只报数与成败）。
	for i, b := range u.m.blocks {
		if b.kind == blockConfirm && u.confirmClick(i).Clicked(gtx) {
			if u.confirmOpen == nil {
				u.confirmOpen = map[int]bool{}
			}
			u.confirmOpen[i] = !u.confirmOpen[i]
		}
	}
	// 注入块折叠行点击 → 展开/收起（D166 形态修订；默认折叠只留「类别 · 来源」一行）。
	for i, b := range u.m.blocks {
		if b.kind == blockInject && u.injectClick(i).Clicked(gtx) {
			if u.injectOpen == nil {
				u.injectOpen = map[int]bool{}
			}
			u.injectOpen[i] = !u.injectOpen[i]
		}
	}
	// 分叉条左右切换（D81）：投递 `/goto <兄弟id>` 经输入通道（与键入同路径，壳内不
	// 旁路）；已在边界则不环绕（按钮置暗且不投递）。
	for _, s := range u.branchStrips() {
		switch {
		case u.branchClick(s.slot, false).Clicked(gtx):
			u.gotoBranch(s, -1)
		case u.branchClick(s.slot, true).Clicked(gtx):
			u.gotoBranch(s, +1)
		}
	}
	// 转写区图片格点击 → 图片预览次窗（D207）。展开的 chip 与气泡共用一套格序键：
	// 一个块要么是 chip、要么带正文图，键空间不会撞。
	for bi := range u.m.blocks {
		b := &u.m.blocks[bi]
		refs := b.imgs
		if b.chip != nil {
			if !u.chipIsOpen(bi, b.chip) {
				continue // 折叠时格子没铺开，点击件也不会记录点击
			}
			refs = imgRefOfChip(b.chip.images)
		}
		for ii, r := range refs {
			if u.imgClick(imgClickKey{bi: bi, ii: ii}).Clicked(gtx) {
				u.openImage(r)
				break
			}
		}
	}
}

// updateDrag 拖动定位（§15.6 铁律 2：按下记「窗口左上角 + 光标屏幕坐标」按差值
// 定位——窗口移动会改变指针本地坐标，本地增量法与移动互为反馈会回弹）。
// 背景把手 = 输入栏空白/状态行/收起态整窗（气泡区是滚动区，§15.1）；
// 收起态单击球（位移小于阈值）= 再展开。
func (u *UI) updateDrag(gtx layout.Context) {
	for {
		ev, ok := u.drag.Update(gtx.Metric, gtx.Source, gesture.Both)
		if !ok {
			break
		}
		switch ev.Kind {
		case pointer.Press:
			// 收起态只有球矩形是有效命中区（MA3c 光环像素在球外，不参与展开/拖动）。
			if u.collapsed && !u.expandAn.active {
				ball := ballRect(gtx.Constraints.Max, gtx.Dp)
				if !ev.Position.Round().In(ball) {
					u.dragBall = false
					continue
				}
			}
			u.dragBall = u.collapsed
			u.undockInstant() // D50：按下即脱离停靠（拖动/点击都从贴齐亮态起）
			u.beginDrag()
		case pointer.Drag:
			u.moveDrag()
		case pointer.Release, pointer.Cancel:
			was := u.dragging
			u.endDrag()
			// 收起态：单击球 = 再展开；移动 = 拖窗（§15.1）。
			// D54：动画中本把手与 logo 钮重叠，展开语义归 logo 的互切（防背景误触发反向）。
			if ev.Kind == pointer.Release && was && u.collapsed && u.dragBall &&
				!u.expandAn.active && u.clickHeld() {
				u.beginExpand() // 展开即入焦点（含）
			}
			u.dragBall = false
		}
	}
}

// bubbleHit 右键命中的气泡底板矩形（D92）：rect = 气泡底板（窗口系，与形状登记同一
// bgRect——padding 区也是气泡的一部分）；bi/id/kind 定位块，keyBase/keyN = 该块的
// 行选键区间（整条复制按键区间取渲染文本）。随帧复位、消费者阶段读上一帧（一帧陈旧）。
type bubbleHit struct {
	rect          image.Rectangle
	bi            int
	id            conversation.MessageID
	kind          blockKind
	keyBase, keyN int
}

// bubbleRight 气泡右键手势（D92，D72 logoRight 同款）：Secondary 按下武装、同指针
// 抬起 = fire（携按下/抬起两点——是否「原位」由消费方按气泡粒度判定）；Cancel/非
// 右键 = 放弃。gesture 系跳过非主键按下，与 D63/D91 主键选态零冲突。按下与抬起
// 分属两批事件，按下位置必须持久化在手势态里（Press/Release 事件各成一批送达）。
type bubbleRight struct {
	armed bool
	pid   pointer.ID
	press image.Point // 按下位置（窗口系；抬起时与抬起点比对定「原位」）
}

// add 注册右键手势（转写视口 clip 内、与 D91 观察者同组命中链；事件坐标 = 窗口系）。
func (r *bubbleRight) add(ops *op.Ops) { event.Op(ops, r) }

// update 消费手势事件：同指针按下后抬起返回 (按下点, 抬起点, true)；移出后抬起、
// Cancel、非右键按下均解除武装。pressed = 本批消费到了一次右键按下（携带按下点）——
// 消费方要在**按下那一刻**的气泡几何里解析命中（D324：流式期间几何逐帧上移，抬起时
// 再解析按下点已经对不上用户看到的气泡）。
func (r *bubbleRight) update(q input.Source) (press, release image.Point, fire, pressed bool) {
	for {
		ev, ok := q.Event(pointer.Filter{
			Target: r,
			Kinds:  pointer.Press | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			r.armed = e.Buttons.Contain(pointer.ButtonSecondary)
			r.pid = e.PointerID
			r.press = e.Position.Round()
			press = r.press // 按下消费帧也要拿到按下点（D324：此刻解析命中）
			pressed = r.armed
		case pointer.Release:
			if r.armed && e.PointerID == r.pid {
				release = e.Position.Round()
				press = r.press
				fire = true
			}
			r.armed = false
		case pointer.Cancel:
			r.armed = false
		}
	}
	return press, release, fire, pressed
}

// hitBubble 点落在哪个气泡底板（D92）；未命中返回 -1。
func (u *UI) hitBubble(p image.Point) int {
	for i := range u.bubbleRects {
		if p.In(u.bubbleRects[i].rect) {
			return i
		}
	}
	return -1
}

// menuSlopDp 右键「原位」的位移阈值：按下→抬起位移小于此值视为原位（D324 修正）。
const menuSlopDp = 10

// updateBubbleRight 气泡右键消费者（D92）：命中解析 + 菜单请求。bubbleRects 一帧
// 陈旧（与 keyRects 同规则）——命中基于上一帧气泡矩形。
//
// 命中在**按下消费帧**解析（D324 修正）：Turn 流式期间每条增量都让底锚内容整体上移
// 一截，抬起时按下点在最新几何里往往已落在别的行（甚至落在无登记的流式草稿上）——
// 旧判定（按下降点与抬起点各自命中同一气泡）会把这种正常右键误判成「跨气泡」，刚
// 发出去的消息右键常常没反应。按下时记下命中气泡的**块序**，抬起时在当前矩形表里
// 按块序找回目标（气泡还在就弹，按下的那一刻看到的是哪个气泡就弹哪个）；拖走超过
// 阈值不弹（防误触的初衷不变）。
func (u *UI) updateBubbleRight(gtx layout.Context) {
	press, release, fire, pressed := u.bubbleRight.update(gtx.Source)
	if pressed {
		// 按下消费帧的矩形 ≈ 用户按下时看到的几何：此刻记块序，抬起时按它找回。
		u.pressHitBI = -1
		if pi := u.hitBubble(press); pi >= 0 {
			u.pressHitBI = u.bubbleRects[pi].bi
		}
		return
	}
	if !fire {
		return
	}
	if d := release.Sub(press); d.X*d.X+d.Y*d.Y > menuSlopDp*menuSlopDp {
		return // 按下后拖走了：不弹
	}
	for i := range u.bubbleRects {
		if u.bubbleRects[i].bi == u.pressHitBI { // 块还在：弹出该气泡的菜单
			u.requestBubbleMenu(u.bubbleCtx(i))
			return
		}
	}
}

// bubbleMenuCtx 气泡右键菜单上下文（D92/D97/D99/D100/D107）：Gio 线程命中时组好、
// atomic.Pointer 过线程到 shell；edit = 编辑预填文本（user/assistant 块原文，D97 开放
// 助手编辑），part = 编辑目标正文分片序号（D107②，-1 = 缺省合段），copy = 复制文本
// （选区优先，否则按块角色取），raw = 查看原文内容（D99/D100：标题 + 原始文本/JSON）。
type bubbleMenuCtx struct {
	id   conversation.MessageID
	kind blockKind
	edit string
	part int
	copy string
	raw  rawContent
	// graph 该上下文来自消息管理面的图节点右键（D132）——项集与分发据此切换到
	// nodeMenuItems（气泡七项 + 图侧四项）。两个生产方（主界面气泡 / 图节点）共用
	// 同一呈现与同一分发，差别只有这一位与 edit/copy/raw 的取数规则。
	graph bool
	// canSummary 目标节点能否「插入摘要」（D152；仅图侧置位）：会话根与会话首节点人格
	// 之外都可以——前者根前无处可插，后者之前插摘要会让摘要顶到路径第二位（被装配当 persona）。
	canSummary bool
	// frozen 树编辑模式期开出的图侧菜单（D258/§5.6.5）：会改结构的项一律置灰，只留
	// 只读项。**菜单打开那一刻定格**——菜单在屏期间用户不可能再切模式，而把判断放在
	// 项集组装处，则「打开时灰、之后变亮」这种自相矛盾不会发生。
	frozen bool
}

// bubbleCtx 组装菜单上下文（D92/D97/D99/D100）：复制文本此刻定——选区激活取选区
// （D91 后果⑤：副键留菜单复用选态），否则按块角色（chip 用其态字段，见 D100④；
// thinking 定稿折叠后键未铺开，见 D182——两者都不是行选键能取到的文本；其余逐键
// Text 拼接与 selCopy 同规则）；编辑预填仅 user/assistant；raw 按块角色组装。
func (u *UI) bubbleCtx(h int) *bubbleMenuCtx {
	it := u.bubbleRects[h]
	ctx := &bubbleMenuCtx{id: it.id, kind: it.kind}
	chip := u.chipOf(it) // D100：chip 态取自所源块（bubbleHit 不携指针）
	switch {
	case u.sel.active:
		ctx.copy = u.selText()
	case chip != nil:
		ctx.copy = u.chipCopyText(chip)
	case it.kind == blockThinking:
		// D182：思考块定稿默认折叠，正文不铺开 → 行选键里没有文本（D100④ 同款问题）。
		// 复制规则改取所源块原文，与「思考原文」窗同源。
		ctx.copy = u.m.blocks[it.bi].text
	default:
		ctx.copy = u.blockText(it.keyBase, it.keyN)
		if strings.TrimSpace(ctx.copy) == "" && it.bi < len(u.m.blocks) {
			// D207：纯图气泡没有可选文本——复制落到图片名上，总比复制空串强。
			ctx.copy = imgNames(u.m.blocks[it.bi].imgs)
		}
	}
	if (it.kind == blockUser || it.kind == blockAssistant) && it.bi < len(u.m.blocks) {
		ctx.edit = u.m.blocks[it.bi].text
		ctx.part = u.m.blocks[it.bi].part // D107②：编辑目标正文分片序号
	}
	switch {
	case chip != nil:
		ctx.raw = u.chipRaw(chip)
	case it.kind == blockThinking && it.bi < len(u.m.blocks):
		ctx.raw = rawContent{title: i18n.Tf("ui.chat.thinking_raw_title", "id", shortID(string(it.id))), text: u.m.blocks[it.bi].text}
	case it.bi < len(u.m.blocks):
		b := u.m.blocks[it.bi]
		txt := b.text
		if strings.TrimSpace(txt) == "" && len(b.imgs) > 0 {
			// D207：纯图块没有正文——原文窗至少要能读出「这条消息带的是哪几张图」。
			names := make([]string, 0, len(b.imgs))
			for _, r := range b.imgs {
				names = append(names, i18n.Tf("attach.image_named", "name", r.name))
			}
			txt = strings.Join(names, "\n")
		}
		ctx.raw = rawContent{title: i18n.Tf("ui.relmap.raw_title", "id", shortID(string(it.id))), text: txt}
	}
	return ctx
}

// chipOf 命中矩形对应的 chip（D100）：经块序回查 model 块（越界/非工具块 = nil）。
func (u *UI) chipOf(it bubbleHit) *toolChip {
	if it.kind != blockTool || it.bi >= len(u.m.blocks) {
		return nil
	}
	return u.m.blocks[it.bi].chip
}

// requestBubbleMenu 请求弹出气泡右键菜单（D92）：测试经 bubbleMenuHook 回执；生产
// 存上下文原子槽并投 shell 线程呈现（TrackPopupMenu 不嵌 Gio 泵，D72 同款）。
func (u *UI) requestBubbleMenu(ctx *bubbleMenuCtx) {
	if u.bubbleMenuHook != nil {
		u.bubbleMenuHook(ctx)
		return
	}
	u.bubbleMenu.Store(ctx)
	u.plat.PostMenu(platform.MenuBubble)
}

// beginDrag 记录拖动基准（窗口左上角 + 光标位置，铁律 2 绝对跟踪；按下时窗口未
// 就绪则忽略本次触发）。基点取逻辑位 u.x/u.y 而非 windowRectPx——停靠态按下先
// undockInstant 记账（D55，SetWindowPos 帧末才发），此刻 OS 矩形还是滑出位；按旧值
// 起基，点击期间 ≥1px 抖动的 moveDrag 会把贴齐位回退成滑出位（离边超 snapDp →
// 布防/停靠断链，§15.1 实测缺陷）。
func (u *UI) beginDrag() {
	if u.hwnd != 0 {
		u.dragWin0 = point{x: u.x, y: u.y}
		u.dragCur0 = u.cursorPos()
		u.dragging = true
	}
}

// moveDrag 主窗跟随光标（拖动中，铁律 2 绝对跟踪）；可见锚点实时夹取（D50 不出桌面）。
func (u *UI) moveDrag() {
	if !u.dragging {
		return
	}
	cur := u.cursorPos()
	x := u.dragWin0.x + (cur.x - u.dragCur0.x)
	y := u.dragWin0.y + (cur.y - u.dragCur0.y)
	u.x, u.y = u.clampPos(x, y)
	u.requestMove() // D55：commitWinGeom 一拍提交（本帧内只记账）
}

// endDrag 抬起/取消收尾：锚点夹取 + 四边吸附贴齐（D50）+ 持久化位置。
// 按下时已脱离停靠（undockInstant），故写入磁盘恒为未停靠。
// 纯点击（位移 ≤ dragClickSlackPx）跳过夹取/吸附：「点击脱离停靠」把窗口落在半出屏
// 贴边位（球锚点越界合法），若再按抬手时的态夹一次，展开态整窗锚点会把窗口推离边缘、
// 收起后球离边超 snapDp → 布防/停靠断链（D50 实测缺陷修订，§15.1）。
func (u *UI) endDrag() {
	if u.dragging {
		if !u.clickHeld() {
			u.x, u.y = u.clampPos(u.x, u.y)
			if a, ok := u.anchorFor(); ok {
				pos := point{x: u.x, y: u.y}
				if work, wok := u.workArea(anchorCenter(pos, a)); wok {
					if d := snapDelta(pos, a, work, int32(u.frameMetric.Dp(snapDp))); d != (point{}) {
						u.x += d.x
						u.y += d.y
					}
				}
			}
			u.requestMove() // D55：吸附后落位记账，commitWinGeom 一拍提交
		}
		// 抬手（点击/拖动）=「曾悬停」的证据：直接布防（D50 拍板"拖到可停靠区移开也重停"），
		// 贴边由下一瞬的 evalDockFrame 校验 edge，不贴边/展开态自然清掉。
		u.dockArm = true
		u.savePosRec("")
	}
	u.dragging = false
}

// clickHeld 抬起时位移小于阈值 = 单击（与拖窗判定互斥）。
func (u *UI) clickHeld() bool {
	cur := u.cursorPos()
	dx, dy := cur.x-u.dragCur0.x, cur.y-u.dragCur0.y
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx <= dragClickSlackPx && dy <= dragClickSlackPx
}
