package uigui

import (
	"image"
	"math"

	"gioui.org/gesture"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// layout 悬浮窗布局：背景（兜底 + 整窗拖动）| 转写区（手工布局 + 滚动）/ 状态行 /
// 输入栏——自底向上定高，全部绝对坐标登记形状（§15.1/D44/D62）。
// 本函数也被 fadeCompose 以零值 Source 二次调用（纯渲染，无事件消费）；移窗不在这里
// 下发——帧内只记账，由 commitWinGeom 统一 flush（D55）。
func (u *UI) layout(gtx layout.Context) layout.Dimensions {
	// 三态光环：推进呼吸相位的起点；活跃态每 33ms 继续唤帧，空闲态自然停下。
	haloOn := u.stepHalo(gtx.Now, u.sessionActivity().ball)
	if haloOn && !u.inFadePass {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(haloFrameInterval)})
	}
	if u.focusPending && !u.collapsed && u.m.ask == nil {
		u.focusPending = false
		gtx.Execute(key.FocusCmd{Tag: &u.editor}) // 唤出（托盘/快捷键）后焦点进输入栏
	}
	if !u.collapsed {
		u.updateSel(gtx)    // D91 跨块拖选消费者：先于编辑器（Ctrl+C 抢先，焦点纪律同帧生效）
		u.updateCompl(gtx)  // D103 补全浮层消费者：先于编辑器（Enter 接管 SubmitEvent、Esc 让渡）
		u.updateAsk(gtx)    // D184 提问面板：先于编辑器（面板持键盘时主编辑器不吃键）
		u.updateEditor(gtx) // 收起态不消费按键（编辑器不可见，防隐形收字）
	}
	u.updateClicks(gtx)
	u.updateDrag(gtx)
	u.updateLogo(gtx)
	if !u.collapsed {
		u.updateBubbleRight(gtx) // D92：气泡右键消费者（事件仅展开态注册，收起态无）
	}
	// D71 滚轮手势钉点复评：收起/停靠/光标移位 = 手势结束 → 解除钉点、恢复逐像素
	// 穿透。事件静默时无帧可跑：钉点残留原像素至下一帧，任意本窗事件到达即自愈。
	if u.wheelCap && (u.collapsed || u.docked || u.cursorPos() != u.wheelAnchor) {
		u.wheelCap = false
	}
	switch {
	case u.expandAn.active:
		// D54：动画期间不做停靠评估（球位在动）。布防只在**展开方向**清；收起方向
		// 保留 endDrag 抬手时的布防证据（「曾悬停」，§15.1）——收起动画 540ms 内
		// 光标通常已移开，清掉则动画结束首帧重新布防要求光标在球上 → 不悬停就
		// 永不停靠（收回后不自动吸附/停靠的实测缺陷）。
		if u.expandAn.expand {
			u.dockArm = false
		}
	case u.collapsed || u.docked:
		u.evalDockFrame() // D50：收起/停靠态逐帧评估停靠（光标直采，layout 前置状态已更新）
	default:
		u.dockArm = false // 展开态不可停靠：清布防残留（防收起瞬间误触发滑出）
	}
	u.armHeartbeat() // D50：布防心跳（移出球后无指针事件 → 主动唤帧完成移开判定）
	// JOBUI：面板事务（认领日志回投、按推送重取快照）+ 已运行时长时钟。放在算状态行
	// 高度之前——入口是否占位取决于这一拍拿到的那张表。
	u.jobPanelSync(gtx)
	u.jobOutputSync(gtx) // TASKUI：展开工具卡的任务输出跟随器（每秒节拍）
	u.armJobTick()

	size := gtx.Constraints.Max
	u.frameMetric = gtx.Metric
	u.frameSize = size
	u.shapes = u.shapes[:0]
	// D54：淡出带缺省 = §15.3 静息顶带（收起态无转写区，带只作兜底规则）。
	u.bandTop, u.bandBottom = 0, gtx.Dp(fadeBandDp)
	// D79：底部矮带缺省**关**（收起态无转写区）——区间空即无带；展开路径按转写区底重设。
	u.bandLowTop, u.bandLowEnd = size.Y, size.Y

	// D54：collapsed 是逻辑态、即时翻转；动画中走全量 layout 带几何插值（收尾 barP=0
	// 时几何 == layoutCollapsed 的球，切换无缝）。
	if u.collapsed && !u.expandAn.active {
		u.layoutCollapsed(gtx, size)
		return layout.Dimensions{Size: size}
	}

	// 输入行带（D90 单源）+ 展开态增高（D106：与 inputBar 共用 inputExtra 单源，两遍
	// layout 同帧一致）；statusH 照旧在带之上。
	inputH := gtx.Dp(inputRowBandDp) + u.inputExtraPx(gtx)
	statusH := 0
	if u.statusText() != "" || u.jobChipText(gtx.Now) != "" {
		statusH = gtx.Dp(statusChipDp + statusGapDp)
	}
	// TASKUI 等待条：模型阻塞等待任务时的一排常驻操作，夹在状态行与输入栏之间；
	// 没有等待任务时高度为 0（布局与没有它时一致）。
	waitH := u.waitBandPx(gtx)
	// D272 待发条：状态行与输入栏之间的一条薄带，没有待发时高度为 0（布局与今天一致）。
	pendingH := u.pendingBandPx(gtx)
	transH := size.Y - inputH - statusH - waitH - pendingH
	if transH < 0 {
		transH = 0
	}
	// D54 消息揭示带：msgP 驱动带顶从 transH（全隐）升到 0（静息，与 §15.3 顶带重合），
	// 带底夹在 transH 内（不压状态行/输入行）。静态读，两遍 layout 同帧同值。
	_, msgP := u.expandProgress()
	bandPx, lowPx := u.bandHeightsClamped(gtx, transH) // D90：极矮窗带高夹 ≤ transH/4
	u.bandTop, u.bandBottom = revealBand(msgP, transH, bandPx)
	// D79 底部矮带：**常驻转写区底缘** [transH−带高, transH)——底缘内容渐隐不硬切；
	// 带止于 transH（状态行/输入栏在其下，不受淡化）。揭示动画（D54）期间照常驻留。
	u.bandLowTop, u.bandLowEnd = transH-lowPx, transH
	// 危险档确认卡的可落范围 = 转写区（MODE-3）：卡与投影都落在内容面上，不压内容面与
	// 输入栏之间那条透明缝隙（压到了就是一道深色描边）。卡自己按 flat 登记（recordFlat），
	// 不随淡出带渐变——所以带照旧保留，卡的边缘不会跟着背景一起淡。
	u.risk.fit = image.Rect(0, u.bandBottom, size.X, transH)

	dims := layout.Stack{Alignment: layout.N}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			// 兜底背景（非 Windows 降级形态——Windows 上位图以 alpha 表达间隙，
			// 淡出源渲染跳过底色）+ 拖动把手带 = 状态行 + 输入栏（[transH, 窗底)）。
			// **转写区不注册拖层**（§15.3 只滚不拖窗；D63：gesture.Drag 超出 slop
			// 即 pointer.Grab 且先到先得——拖层若覆盖气泡，会在行选手势前抢走
			// Drag/Release 事件，选区永远无法延伸）。
			if !u.inFadePass {
				paint.Fill(gtx.Ops, tok().windowBg)
			}
			st := clip.Rect{Min: image.Pt(0, transH), Max: size}.Push(gtx.Ops)
			u.drag.Add(gtx.Ops)
			st.Pop()
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if transH > 0 {
				u.transcript(gtx, size.X, transH)
			}
			if statusH > 0 {
				so := op.Offset(image.Pt(0, transH)).Push(gtx.Ops)
				u.jobChip(gtx, size.X, statusH, transH) // JOBUI：入口在左端，状态 chip 在右端
				u.statusChip(gtx, size.X, statusH, transH)
				so.Pop()
			}
			if waitH > 0 {
				wo := op.Offset(image.Pt(0, transH+statusH)).Push(gtx.Ops)
				u.waitBand(gtx, size.X, transH+statusH)
				wo.Pop()
			}
			if pendingH > 0 {
				po := op.Offset(image.Pt(0, transH+statusH+waitH)).Push(gtx.Ops)
				u.pendingBand(gtx, size.X, transH+statusH+waitH)
				po.Pop()
			}
			off := op.Offset(image.Pt(0, transH+statusH+waitH+pendingH)).Push(gtx.Ops)
			u.inputBar(gtx, size.X, transH+statusH+waitH+pendingH)
			off.Pop()
			return layout.Dimensions{Size: size}
		}),
		// JOBUI：任务面板画在输入栏之上、确认卡之下——面板是常驻浮层，确认卡是模态，
		// 卡要压住面板（一次确认比「看任务」更要紧）。
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			u.jobPanel(gtx)
			return layout.Dimensions{Size: size}
		}),
		// 危险档确认卡画在最后一层（MODE-3）：整窗命中区排在命中链顶，背景的输入栏与
		// 菜单在这一层之下收不到指针事件。登记走 recordFlat：卡不随淡出带渐变。
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			u.risk.frame(gtx, u.th, u.recordFlat)
			return layout.Dimensions{Size: size}
		}),
	)
	return dims
}

// bandHeightsClamped 当前帧顶/底带高（D90）：极矮窗（transH ≯ 0 或带高 > transH/4）时
// 带高夹 ≤ transH/4——防整片转写区被带吞掉（fade 层 clampedLowBand 预留的尺寸约束
// 归口在此收口）。带写入（layout bandTop/bandBottom/bandLowTop/bandLowEnd）与头部/
// 尾部留白（transcript pad/lowPad）同源取值，两遍 layout 同帧同值。
func (u *UI) bandHeightsClamped(gtx layout.Context, transH int) (top, low int) {
	if transH <= 0 {
		return 0, 0
	}
	top, low = gtx.Dp(fadeBandDp), gtx.Dp(fadeBandBottomDp)
	if maxBand := transH / 4; top > maxBand {
		top = maxBand
	}
	if maxBand := transH / 4; low > maxBand {
		low = maxBand
	}
	return top, low
}

// layoutCollapsed 收起态（§15.1 单组件"左键 logo 收起回球"）：只渲染 logo 悬浮球——
// 球位 = 展开态（无状态行）的 logo 位置（换形不跳动），窗口尺寸不变，球外区域位图
// alpha=0 透明且点击穿透；拖动把手 = 整窗背景层（事件只能落在球像素上），单击球
// （位移小于 dragClickSlackPx）再展开、移动则拖窗。
func (u *UI) layoutCollapsed(gtx layout.Context, size image.Point) {
	if !u.inFadePass {
		paint.Fill(gtx.Ops, tok().windowBg)
	}
	dst := clip.Rect{Max: size}.Push(gtx.Ops)
	u.drag.Add(gtx.Ops)
	// D72：收起态热区 = 球矩形（注册整窗 clip——事件本只落球像素，D62；抬起按球
	// 矩形门控，拖到窗内透明处/窗外不弹）。
	u.logoRight.add(gtx.Ops, ballRect(size, gtx.Dp))
	dst.Pop()

	// 球 = 展开态 logo 圆钮本身（D49 三段式：⌀ = 行高、x = 侧边距、y = 行内 logo 位）
	// → 换形不跳动；窗口尺寸不变，球外区域位图 alpha=0 透明。D50：ballRect 与停靠锚点同源。
	r := ballRect(size, gtx.Dp)
	shape := u.drawBallHalo(gtx, r) // 三态光环画在球外沿，始终位于现有透明边距内
	drawLogo(gtx, r)                // §15.2 logo 实装（品牌色圆钮 + 内嵌图标）
	u.record(shape, shape.Dx()/2, tok().brandColor, image.Rectangle{Max: u.frameSize})
}

// updateScroll 滚动手势 + 当帧边界钳制 + 尾随（§15.3 流式内容贴底）。
// d>0 = 向下滚（往新内容）；d<0 = 上滚离开底部 → 停止尾随；滚回底部 → 恢复。
// 边界由本函数钳制（含 fling 溢出）——不交给 ScrollRange（见下方滞后说明）。
//
// D333：尾随不再硬赋值 scrollPx = overflow，而是「声明目标 + 读追及位置」——
// scrollPx 取 stepScroll 推进过的 pos，内容长多快就滚多平滑。手滚与键盘一律当帧生效
// 并把 pos 对齐（追及只服务尾随），整屏级的跳变由 stepScroll 直接落定。
func (u *UI) updateScroll(gtx layout.Context, viewH, total int) {
	overflow := total - viewH
	if overflow < 0 {
		overflow = 0
	}
	u.scrollLagPx = gtx.Dp(scrollLagMaxDp)
	u.scrollKeys(gtx, viewH, overflow) // D333：PageUp/PageDown/Home/End（先于手势）
	// 滚动范围按**轴向**绑定（gesture.Scroll.Update 的 scrollx/scrolly 两参）：垂直手势
	// 累加 e.Scroll.Y，夹取范围必须给 scrolly——Gio 自家 layout/list.go 即此法
	//（`Axis==Vertical` 时把 bounds 换到 Y）。绑到 scrollx 会被 Y 侧 {0,0} 夹成 0，
	// 滚轮永不生效（实测缺陷：手工滚动从未生效）。
	// 范围只按 overflow 取、**不随 scrollPx 走**：过滤器在事件到来时取的是上一帧登记的
	// 边界，随位置走会滞后一帧——边界处反向的首格会被旧边界误夹成 0 而丢失；反正边界
	// 由下面的钳制负责，过滤器只需够宽（|d| ≤ overflow 一格不可能超过）。
	d := u.transcriptScroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Vertical,
		pointer.ScrollRange{}, // 横向不滚（X 夹到 0）
		pointer.ScrollRange{Min: -overflow, Max: overflow})
	if d != 0 {
		// D71 滚轮手势钉点：真有增量 = 手势进行中；锚点随当前光标刷新（本帧顶部
		// 复评若已因移位解除，此处即在新位置重挂）。钉点由 fadePresent 落笔。
		u.wheelCap = true
		u.wheelAnchor = u.cursorPos()
	}
	u.scrollPx += d
	if u.scrollPx < 0 {
		u.scrollPx = 0
	}
	if u.scrollPx > overflow {
		u.scrollPx = overflow
	}
	if d != 0 {
		u.snapScroll() // 手滚当帧生效：追及位置跟上，回底按钮的定长缓动一并打断
	}
	if d < 0 {
		u.followTail = false
	} else if d > 0 && u.scrollPx >= overflow {
		u.followTail = true
	}
	u.scrollTarget = overflow
	if !u.followTail {
		return
	}
	if u.motionInstant { // 测试夹具：没有帧循环推动画，直接贴底
		u.scrollAn.pos = float64(overflow)
		u.scrollAn.run, u.scrollAn.jump = false, false
		u.scrollPx = overflow
		return
	}
	// 首次量高 / 整屏级跳变（恢复长历史、清屏后重建、一大块结果落地）：不是流式增长，
	// 当帧落定——否则第一帧会把整段历史从上往下「扫」一遍。
	if lag := float64(overflow) - u.scrollAn.pos; lag > float64(viewH) || u.scrollAn.pos > float64(overflow) {
		u.scrollAn.pos = float64(overflow)
		u.scrollAn.run, u.scrollAn.jump = false, false
	}
	u.scrollPx = int(math.Round(u.scrollAn.pos))
	if u.scrollPx < 0 {
		u.scrollPx = 0
	}
	if u.scrollPx > overflow {
		u.scrollPx = overflow
	}
	if u.scrollPx < overflow && !u.scrollAn.jump { // 还没追上：起表（定长缓动在跑就让它跑）
		u.scrollAn.run = true
	}
	if u.scrollAn.run {
		u.startMotionTicker()
	}
}
