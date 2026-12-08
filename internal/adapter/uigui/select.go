package uigui

import (
	"encoding/binary"
	"hash"
	"image"
	"image/color"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// selTouchSlopDp 跨块拖选起手 slop（与 Gio gesture 的 touchSlop 同规则：欧氏距离，
// d² > slop² 才算拖动——小于此值留给块内原生点击/拖选）。
const selTouchSlopDp unit.Dp = 3

// D102 拖选贴边自动滚动参数：触发带高（视口上/下缘各一）与满速（dp/s，名义 60fps
// 步长 = 满速/60，带内深度线性 0.35–1.0 加成）。
const (
	selScrollBandDp  unit.Dp = 28
	selScrollSpeedDp unit.Dp = 900
)

// selPoint 跨块选择端点：线性选键 + 键内 rune 偏移（D91 ② 的几何底座）。
type selPoint struct {
	key  int
	rune int
}

// selGeom 单选键几何（D91 ②）：每帧 paint 由量期记录译出写入磁盘、消费者阶段读取
// （一帧陈旧可接受——按下命中与焦点跟随都基于上一帧几何）。origin = 键 widget 原点
// （窗口系）；rect = 各视觉行盒并集（窗口系，命中/最近判定）；lines = 各视觉行盒
// （窗口系、按行单调，caretIn 二分用——Regions 的行带 = 整行高，行内恒定）；
// nrunes = 键文本 rune 数（跨度夹取）。laid=false = 本帧未铺开（折叠 chip 体等），
// rect 空、不参与命中；结构指纹按 laid/text 逐键入哈希（fp 变即清选，D91 ④）。
type selGeom struct {
	laid   bool
	atom   bool   // 键是原子（块级公式图）：选区只有全选/未选，复制文本取 text
	own    bool   // 键是自绘段落：几何与文本来自组装器，不来自 widget.Selectable
	text   string // 原子/自绘键的文本（文本键取 Text() 现值）
	origin image.Point
	rect   image.Rectangle
	lines  []image.Rectangle // 视觉行带（行定位用）
	boxes  []image.Rectangle // 逐 rune 盒（自绘段落；行内定位用）
	atoms  map[int]string    // 自绘段落里第几个 rune 是行内公式（复制换回 LaTeX 源）
	nrunes int
}

// selSpan 键内选区跨度 [start,end)（rune 偏移，已按键文本夹取；空跨度已剔除）。
type selSpan struct {
	key        int
	start, end int
}

// selState 跨块拖选状态（D91）：观察者（&sel 作 event.Tag，窗口系坐标）+ 锚/焦点
// 模型。Press 定候选、越 slop 抢先 grab 激活、Drag 推焦点、Release 保持高亮、
// Cancel/Escape/新按压/焦点让渡放弃。仅事件循环 goroutine 读写。
type selState struct {
	// 候选期（Press 命中可选键、slop 未越——不打扰块内原生手势）。
	cand    bool
	press   image.Point
	candKey int
	pid     pointer.ID
	// 激活期（越 slop 抢先 grab 后；键面 Ctrl+C/Escape 此间生效）。
	active bool
	anchor selPoint
	focus  selPoint
	fp     uint64
	// pressedNow 本批（同帧）处理过 Press：widget 尚未消化按压 → 锚用几何值
	//（否则会读到陈旧选区）。异批激活时改用 widget 选区近端作锚（双击词锚）。
	pressedNow bool
	// cur 最新指针位（Press/Drag 更新，D102）：静止带内自动滚动按该指针位判缘并重算端点。
	cur image.Point
}

// clear 放弃全部选态（新按压/键面/取消/结构自愈共用）。
func (s *selState) clear() { *s = selState{} }

// rowSel 行选几何挂接件（D91 ②）：measure 期逐键记录（块内偏移 + 行盒 + 文本），
// paint 期译成 selGeom 回写 keyRects 并绘制高亮。nil 挂接件 = 测试直通（不建行选
// 状态，sels 恒 nil、note 空转）。
type rowSel struct {
	u    *UI
	base int          // 线性键基址（transcript 按条目 selCount 累计）
	n    int          // 本条目键数（= selCount；折叠时部分键不铺开也占位防漂移）
	keys []selKeyGeom // 按键序（len ≤ n；未 note 的键 = 本帧未铺开）
}

// selKeyGeom 单键量期记录：off 相对行内容原点（bgRect.Min+pad），lines 相对键原点；
// nrunes/text 供 paint 期译几何与结构指纹（text 只入哈希，复制取 Text() 现值）。
//
// atom = 该键不是文本控件而是原子（块级公式图）：几何只有一枚矩形、选区只有「全选/未选」
// 两态，复制取 text 本身（LaTeX 源）。原子与文本键走同一套键序与跨度机制——键的次序不
// 能因为块种类而漂移，否则跨块选择会错位。
type selKeyGeom struct {
	laid   bool
	atom   bool
	own    bool
	off    image.Point
	lines  []widget.Region
	boxes  []image.Rectangle // 自绘段落：逐 rune 盒（键原点系）
	atoms  map[int]string
	nrunes int
	text   string
}

// sel 行选状态取用（nil 挂接件返回 nil——material label 的 State 可空，不可选）。
// D332：铺半隐正文期间（revealQuiet）同样返回 nil——还没长到位的字不该能被选中。
func (r *rowSel) sel(k int) *widget.Selectable {
	if r == nil || r.u.revealQuiet {
		return nil
	}
	return r.u.selFor(r.base + k)
}

// note 量期记录键几何（须在该键 widget Layout 之后调用——Regions 此刻才有效）。
// k 越界防御：键数以 selCount（r.n）为准。
func (r *rowSel) note(k int, off image.Point) {
	if r == nil || r.u.revealQuiet || k < 0 || k >= r.n {
		return
	}
	for len(r.keys) <= k {
		r.keys = append(r.keys, selKeyGeom{})
	}
	s := r.u.selFor(r.base + k)
	txt := s.Text()
	n := utf8.RuneCountInString(txt)
	lines := s.Regions(0, n, nil)
	r.keys[k] = selKeyGeom{
		laid:   true,
		off:    off,
		lines:  append([]widget.Region(nil), lines...),
		nrunes: n,
		text:   txt,
	}
}

// noteAtom 量期记录原子键几何（公式图之类）：at = 图相对键原点的偏移（居中会让它非零），
// sz = 图尺寸，text = 复制与指纹用的文本。原子没有行盒可跑，整块一枚矩形。
func (r *rowSel) noteAtom(k int, off, at, sz image.Point, text string) {
	if r == nil || r.u.revealQuiet || k < 0 || k >= r.n {
		return
	}
	for len(r.keys) <= k {
		r.keys = append(r.keys, selKeyGeom{})
	}
	r.keys[k] = selKeyGeom{
		laid:   true,
		atom:   true,
		off:    off,
		lines:  []widget.Region{{Bounds: image.Rectangle{Min: at, Max: at.Add(sz)}}},
		nrunes: utf8.RuneCountInString(text),
		text:   text,
	}
}

// noteOwn 量期记录自绘段落的几何：lines = 视觉行带、boxes = 逐 rune 盒（都在键原点系），
// text 里的行内公式已折成一个 U+FFFC（atoms 记着换回什么）。
func (r *rowSel) noteOwn(k int, off image.Point, lines []widget.Region, boxes []image.Rectangle, text string, atoms map[int]string) {
	if r == nil || r.u.revealQuiet || k < 0 || k >= r.n {
		return
	}
	for len(r.keys) <= k {
		r.keys = append(r.keys, selKeyGeom{})
	}
	r.keys[k] = selKeyGeom{
		laid:   true,
		own:    true,
		off:    off,
		lines:  append([]widget.Region(nil), lines...),
		boxes:  append([]image.Rectangle(nil), boxes...),
		atoms:  atoms,
		nrunes: utf8.RuneCountInString(text),
		text:   text,
	}
}

// keyAt 本帧已 note 的键几何；未 note 返回零值（laid=false）。
func (r *rowSel) keyAt(k int) selKeyGeom {
	if r == nil || k < 0 || k >= len(r.keys) {
		return selKeyGeom{}
	}
	return r.keys[k]
}

// vstack 手排纵列（D91 ②）：等价 layout.Flex{Axis: Vertical} 的 Rigid 路径——量期
// 即知每子项 y（Flex 的 Offset 在回放期才施加，量期不可知，键几何无法捕获）。
// 子项约束同 Flex（Min=(crossMin,0)、Max=(crossMax, remaining)），间距以 gap 递进，
// 返回 (maxCross, total)——与 Flex 的尺寸规则逐像素一致（既有行高 golden 为闸）。
type vstack struct {
	gtx       layout.Context
	y         int
	remaining int
	maxW      int
}

// beginVStack 以父约束起列（remaining 初值 = Flex 的 mainMax）。
func beginVStack(gtx layout.Context) *vstack {
	return &vstack{gtx: gtx, remaining: gtx.Constraints.Max.Y}
}

// gap 纵向间距（等价 Flex 的 Spacer 子项）。
func (s *vstack) gap(dp unit.Dp) { s.y += s.gtx.Dp(dp) }

// add 在当前 y 处布局子项并推进游标；返回子项原点相对列首的偏移。
func (s *vstack) add(w layout.Widget) image.Point {
	offY := s.y
	cs := s.gtx
	cs.Constraints.Min = image.Pt(cs.Constraints.Min.X, 0)
	if cs.Constraints.Max.Y > s.remaining {
		cs.Constraints.Max.Y = s.remaining
	}
	o := op.Offset(image.Pt(0, offY)).Push(s.gtx.Ops)
	d := w(cs)
	o.Pop()
	s.y += d.Size.Y
	if s.remaining -= d.Size.Y; s.remaining < 0 {
		s.remaining = 0
	}
	if d.Size.X > s.maxW {
		s.maxW = d.Size.X
	}
	return image.Pt(0, offY)
}

// dims 列尺寸（宽 = 最大子宽，高 = 各子累加）。
func (s *vstack) dims() layout.Dimensions {
	return layout.Dimensions{Size: image.Pt(s.maxW, s.y)}
}

// layout 排一个带行选高亮的文本控件（D91 ②③）：先 note 行盒（量期、Layout 刚跑完、
// Regions 缓存新鲜），再录文本宏 → 画高亮 → 回放文本。高亮先于文本落 ops
// （material 同序：选区底垫在字形下）；nil 挂接件直通（测试路径零开销）。
// off = 文本原点相对行内容原点（note → keyRects 窗口译算，vstack 子项须带块偏移）；
// inset = 文本原点相对**当前 ops 变换**的偏移（vstack 的 Offset 已在变换内 → 0；
// mdCode 文本在卡内衬处 → 内衬值——高亮盒按此加，勿与 off 混用）。
func (r *rowSel) layout(gtx layout.Context, w func(layout.Context) layout.Dimensions, k int, off, inset image.Point) layout.Dimensions {
	if r == nil {
		return w(gtx)
	}
	m := op.Record(gtx.Ops)
	d := w(gtx)
	txt := m.Stop()
	r.note(k, off)
	r.paint(gtx, k, inset)
	txt.Add(gtx.Ops)
	return d
}

// paint 画单键选区高亮（量期宏内、文本回放前；局部坐标 = 键原点系）。
// 无选态/本键不在跨度内/未铺开 → 零 ops。色 = material 选区同式 ContrastBg×0x60
// （f32color.MulAlpha 内部包不可引，按公式复刻：A×0x60/0xFF，RGB 不变）。
func (r *rowSel) paint(gtx layout.Context, k int, inset image.Point) {
	if r == nil || r.u.revealQuiet || !r.u.sel.active {
		return
	}
	abs := r.base + k
	sp, ok := r.u.selSpanFor(abs)
	if !ok {
		return
	}
	col := selColor(r.u.th.Palette.ContrastBg)
	if sk := r.keyAt(k); sk.own {
		// 自绘段落：逐 rune 盒直接来自组装器（同一帧，比缓存新）。
		for i := max(sp.start, 0); i < sp.end && i < len(sk.boxes); i++ {
			if b := sk.boxes[i]; !b.Empty() {
				paint.FillShape(gtx.Ops, col, clip.Rect(b.Add(inset)).Op())
			}
		}
		return
	}
	if sk := r.keyAt(k); sk.atom {
		// 原子没有行内几何可分：跨度沾到一点就整块高亮（选区只有全选/未选两态）。
		if sp.end <= sp.start {
			return
		}
		for _, b := range sk.lines {
			if b.Bounds.Empty() {
				continue
			}
			paint.FillShape(gtx.Ops, col, clip.Rect(b.Bounds.Add(inset)).Op())
		}
		return
	}
	s := r.u.selFor(abs)
	n := utf8.RuneCountInString(s.Text())
	if sp.start >= n {
		return
	}
	end := sp.end
	if end > n {
		end = n
	}
	if end <= sp.start {
		return
	}
	r.u.selScratch = s.Regions(sp.start, end, r.u.selScratch[:0])
	for _, b := range r.u.selScratch {
		if b.Bounds.Empty() {
			continue
		}
		paint.FillShape(gtx.Ops, col, clip.Rect(b.Bounds.Add(inset)).Op())
	}
}

// selColor material 选区色公式（f32color.MulAlpha(c, 0x60) 复刻）。
func selColor(c color.NRGBA) color.NRGBA {
	c.A = uint8(uint32(c.A) * 0x60 / 0xFF)
	return c
}

// updateSel 跨块拖选观察者（D91 ①/④）：消费者阶段 pull（measure 之前——行 widget
// 的事件消费在其量期，观察者必先到；键面亦先于 updateEditor 抢 Ctrl+C）。
// fade pass 零 Source、收起态无热区 → 都不消费。
func (u *UI) updateSel(gtx layout.Context) {
	if u.inFadePass || u.collapsed {
		u.selHeartbeat(false) // D102：二次布局/收起期不推进（心跳收敛，防悬空唤帧）
		u.selScrollAcc = 0
		return
	}
	s := &u.sel
	s.pressedNow = false
	// 焦点纪律（D91 ③ 清除源）：编辑器/原因框获焦 = 用户要打字 → 放弃选区。
	if s.active && (gtx.Focused(&u.editor) || gtx.Focused(&u.reasonEd)) {
		u.clearSel()
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{
			Target: &u.sel,
			Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
		})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		pos := e.Position.Round()
		switch e.Kind {
		case pointer.Press:
			// 主键新按压（D91 ④ 清除源；副键留给 S2 右键菜单复用选态，D91 后果⑤）。
			// 触控不参与（保原生点按/滚动；v1 拖选限鼠标）。
			if !e.Buttons.Contain(pointer.ButtonPrimary) || e.Source != pointer.Mouse {
				continue
			}
			// Shift+点击 = 跨块扩选（D101）：选区 active 时保留锚、焦点跳到点击处、
			// 不进候选（无拖拽语义）；无激活选区仍原生（widget 自身扩选，D91 规则）。
			if s.active && e.Modifiers.Contain(key.ModShift) {
				if p, ok := u.pointToCaret(pos); ok {
					s.focus = p
				}
				continue
			}
			if s.active {
				u.clearSel()
			}
			if k, hit := u.keyHit(pos); hit {
				s.cand, s.press, s.candKey, s.pid = true, pos, k, e.PointerID
				s.cur = pos // D102
				s.pressedNow = true
			} else {
				s.cand = false
			}
		case pointer.Drag:
			if !s.cand || e.PointerID != s.pid {
				continue
			}
			s.cur = pos // D102：静止带内判缘/端点随动用最新落点
			if s.active {
				if p, ok := u.pointToCaret(pos); ok {
					s.focus = p
				}
				continue
			}
			// 候选 → 越 slop 激活（D91 ①：先到先得，块内 dragger 随后收 Cancel）。
			if e.Priority >= pointer.Grabbed {
				continue // 已有持有者（防御：同帧内不应发生）
			}
			d := pos.Sub(s.press)
			if slop := gtx.Dp(selTouchSlopDp); d.X*d.X+d.Y*d.Y <= slop*slop {
				continue
			}
			u.selActivate(gtx, e)
		case pointer.Release:
			if e.PointerID == s.pid {
				s.cand = false // 抬手结束指针跟踪；选区保持（armed）
			}
		case pointer.Cancel:
			if e.PointerID == s.pid {
				s.cand = false // 他者接管指针/系统取消：放弃候选，已建选区保留（自愈于下次主键）
			}
		}
	}
	if !s.active {
		u.selSpansBuf = nil
		u.selHeartbeat(false)
		u.selScrollAcc = 0
		return
	}
	// 结构指纹自愈（D91 ④）：键位/铺开/文本任一变化即清——选区不漂移到错块。
	if s.fp != u.keyFp {
		u.clearSel()
		u.selHeartbeat(false)
		u.selScrollAcc = 0
		return
	}
	// 键面条件 pull（D91 ④）：选区存续期独占 Ctrl+C（编辑器焦点过滤器此刻不匹配
	// ——grab 瞬间已清焦）；Escape 放弃。仅 Press 生效（Release 不重触发）。
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "C", Required: key.ModShortcut},
			key.Filter{Name: key.NameEscape},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case "C":
			u.selCopy(gtx)
		case key.NameEscape:
			u.clearSel()
		}
	}
	u.selSpansBuf = u.selSpans()
	// D102 贴边自动滚动：active+cand 且指针在缘带内按帧推进（含端点随动与唤帧心跳）。
	u.selAutoScroll(gtx)
}

// selAutoScroll D102 拖选贴边自动滚动：指针在转写视口上/下缘 28dp 带内（含拖出窗外）
// → 按帧推进 scrollPx（名义 60fps、满速 900dp/s、带内深度线性 0.35–1.0，分数步长
// 累加器防整除吞步），推进后以指针位重算焦点（端点随动）；followTail 推进期间关闭、
// 向下触底恢复。transH/边界取上一帧值（消费者阶段先于 transcript 量高），一帧陈旧
// 与 keyRects 同规则。
func (u *UI) selAutoScroll(gtx layout.Context) {
	s := &u.sel
	if !s.active || !s.cand || u.transH <= 0 {
		u.selHeartbeat(false)
		u.selScrollAcc = 0
		return
	}
	band := gtx.Dp(selScrollBandDp)
	var dir int
	switch {
	case s.cur.Y <= band:
		dir = -1
	case s.cur.Y >= u.transH-band:
		dir = +1
	default:
		u.selHeartbeat(false)
		u.selScrollAcc = 0
		return
	}
	u.selHeartbeat(true)
	// 深度线性加成：越贴边越快（带缘 0.35×，带外/缘上 1×）。
	dist := s.cur.Y
	if dir > 0 {
		dist = u.transH - s.cur.Y
	}
	if dist < 0 {
		dist = 0
	}
	depth := 1 - float64(dist)/float64(band)
	u.selScrollAcc += float64(gtx.Dp(selScrollSpeedDp)) / 60 * (0.35 + 0.65*depth)
	whole := int(u.selScrollAcc)
	if whole <= 0 {
		return
	}
	u.selScrollAcc -= float64(whole)
	overflow := u.contentH - u.transH
	if overflow <= 0 {
		return
	}
	u.followTail = false // 推进期间关闭贴底钉住（触底时下方恢复）
	u.scrollPx += whole * dir
	if u.scrollPx < 0 {
		u.scrollPx = 0
	}
	if u.scrollPx > overflow {
		u.scrollPx = overflow
	}
	if dir > 0 && u.scrollPx >= overflow {
		u.followTail = true
	}
	// 端点随动：视图滚动后指针下的文档位前移（keyRects 一帧陈旧 → 滞后一帧收敛）。
	if p, ok := u.pointToCaret(s.cur); ok {
		s.focus = p
	}
}

// selHeartbeat D102③ 自动滚动唤帧心跳：指针静止带内无事件无帧、推进停摆——按 30ms
// 主动 Invalidate 唤帧（armHeartbeat 同模式）。need 由 selAutoScroll 判定；出带/松手/
// 失活/收起即收敛关停，无泄漏。headless（w=nil）不启动。
func (u *UI) selHeartbeat(need bool) {
	if need && u.w != nil {
		if u.selTick != nil {
			return
		}
		ch := make(chan struct{})
		u.selTick = ch
		go func() {
			t := time.NewTicker(30 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					u.w.Invalidate() // 并发安全（armHeartbeat 同模式）
				case <-ch:
					return
				case <-u.done:
					return
				}
			}
		}()
		return
	}
	if u.selTick != nil {
		close(u.selTick)
		u.selTick = nil
	}
}

// selActivate 越 slop 激活（D91 ①②③）：抢先 grab + 清焦 + 定锚推焦点。
func (u *UI) selActivate(gtx layout.Context, e pointer.Event) {
	s := &u.sel
	gtx.Execute(pointer.GrabCmd{Tag: &u.sel, ID: e.PointerID})
	gtx.Execute(key.FocusCmd{Tag: nil}) // 焦点纪律：widget 失焦即不绘 caret/原生选区、其 Focus: 键过滤失效
	s.active = true
	s.fp = u.keyFp
	// 锚 = 起始键近端（D91 ②）：Press 已被 widget 消费 → 选区近端（双击选词后拖拽
	// 自动锚词首）；同批 Press 尚未消费 → 几何落点（widget 侧 Selection 还是旧值）。
	if s.pressedNow {
		if p, ok := u.pointToCaret(s.press); ok && p.key == s.candKey {
			s.anchor = p
		} else {
			s.anchor = selPoint{key: s.candKey}
		}
	} else {
		st, _ := u.selFor(s.candKey).Selection()
		s.anchor = selPoint{key: s.candKey, rune: st}
	}
	if p, ok := u.pointToCaret(e.Position.Round()); ok {
		s.focus = p
	} else {
		s.focus = s.anchor
	}
	u.selSpansBuf = u.selSpans()
}

// clearSel 放弃选区（清除源共用；D91 ④）。
func (u *UI) clearSel() {
	u.sel.clear()
	u.selSpansBuf = nil
}

// keyHit 主键按压候选：严格命中某键行盒并集（D91 ①——未命中即不接管，
// 块内空白处的拖拽仍归原生手势）。
func (u *UI) keyHit(p image.Point) (int, bool) {
	for i := range u.keyRects {
		if u.keyRects[i].laid && p.In(u.keyRects[i].rect) {
			return i, true
		}
	}
	return 0, false
}

// pointToCaret 窗口系坐标 → 跨块选择点（D91 ②）：块 rect 命中取之，块外取最近键
// （行缘夹取）；caretIn 在键内做视觉行 + 行内二分。
func (u *UI) pointToCaret(p image.Point) (selPoint, bool) {
	best, bestD := -1, 0
	for i := range u.keyRects {
		g := &u.keyRects[i]
		if !g.laid || g.rect.Empty() {
			continue
		}
		if p.In(g.rect) {
			return selPoint{key: i, rune: u.caretIn(i, p)}, true
		}
		if d := distRectSq(g.rect, p); best < 0 || d < bestD {
			best, bestD = i, d
		}
	}
	if best < 0 {
		return selPoint{}, false
	}
	return selPoint{key: best, rune: u.caretIn(best, p)}, true
}

// distRectSq 点到矩形轴向距离平方（负值区取 0）。
func distRectSq(r image.Rectangle, p image.Point) int {
	dx := max(max(r.Min.X-p.X, 0), p.X-r.Max.X)
	dy := max(max(r.Min.Y-p.Y, 0), p.Y-r.Max.Y)
	return dx*dx + dy*dy
}

// caretIn 键内坐标 → rune caret（D91 ② 两级二分）：先按行带（Regions 整行高、
// 行内恒定、行间单调）定位视觉行，再在行内对单 rune 盒（Regions(mid,mid+1) =
// 该 rune 的步进盒）二分；落点在前一 rune 盒中线取前界。越界夹到首/末行缘。
func (u *UI) caretIn(k int, p image.Point) int {
	g := &u.keyRects[k]
	if g.nrunes == 0 || len(g.lines) == 0 {
		return 0
	}
	if g.atom {
		// 原子只有两个 caret 位：落在左半 → 块前（0），右半 → 块后（n）。中间不存在
		// 「选了半个公式」这种位置，拖到哪都是整块进出。
		if p.X < (g.rect.Min.X+g.rect.Max.X)/2 {
			return 0
		}
		return g.nrunes
	}
	n := g.nrunes
	if !g.own {
		if nc := utf8.RuneCountInString(u.selFor(k).Text()); nc < n {
			n = nc // 流式缩水防越界（指纹下帧自愈）
		}
	}
	if n == 0 {
		return 0
	}
	local := p.Sub(g.origin)
	box := func(m int) image.Rectangle { return u.runeBox(k, m) }
	// ① 视觉行：首个行带底越过 p.Y 的行（行带写入磁盘即窗口系，与 p 同系；越出底部取
	// 末行、顶部取首行）——定行后转 widget 系与 Regions 盒（widget 系）同系比较。
	li := sort.Search(len(g.lines), func(i int) bool { return g.lines[i].Max.Y > p.Y })
	if li == len(g.lines) {
		li = len(g.lines) - 1
	}
	line := g.lines[li].Sub(g.origin)
	// ② 行内 rune 区间 [f, e)：行顶（box.Min.Y）按行严格递增，f 以本行顶为门槛；
	// e 的门槛取**下一行顶**而非本行底——行盒按 ascent/descent 各自取整，相邻行带
	// 可交叠 ~1px（实测行0底 > 行1顶），用行底会把下一行 rune 混入区间、Min.X 谓词
	// 跨行非单调（行首 x 归零），二分落点随机漂到下一行（D91 更正，S1c「有时无法
	// 跨行选择」的根因）。
	f := sort.Search(n, func(m int) bool { return box(m).Min.Y >= line.Min.Y })
	if f >= n {
		return n
	}
	nextTop := 1 << 30
	if li+1 < len(g.lines) {
		nextTop = g.lines[li+1].Min.Y - g.origin.Y
	}
	e := sort.Search(n, func(m int) bool { return box(m).Min.Y >= nextTop })
	if e < f {
		e = f
	}
	// ③ 行内 x：首个步进盒左缘越过 local.X 的 rune；前一 rune 盒中线取界。
	r := f + sort.Search(e-f, func(j int) bool { return box(f+j).Min.X > local.X })
	if r > f {
		b := box(r - 1)
		if local.X < (b.Min.X+b.Max.X)/2 {
			r--
		}
	}
	if r > n {
		r = n
	}
	return r
}

// runeBox 键内第 m 个 rune 的盒（键原点系）：自绘段落取量期快照（同一帧刚记下），
// 文本键问 Selectable。caretIn 与几何测试共用这一处，两条来源才不会各算一套。
func (u *UI) runeBox(k, m int) image.Rectangle {
	g := &u.keyRects[k]
	if g.own {
		if m < 0 || m >= len(g.boxes) {
			return image.Rectangle{}
		}
		return g.boxes[m]
	}
	u.selScratch = u.selFor(k).Regions(m, m+1, u.selScratch[:0])
	if len(u.selScratch) == 0 {
		return image.Rectangle{}
	}
	return u.selScratch[0].Bounds
}

// selSpanFor 本帧选区跨度按绝对键取用（measure/paint 期读消费者阶段预计算的缓冲）。
func (u *UI) selSpanFor(key int) (selSpan, bool) {
	for _, sp := range u.selSpansBuf {
		if sp.key == key {
			return sp, true
		}
	}
	return selSpan{}, false
}

// selSpans 当前选区逐键跨度（消费者阶段末算，从上帧 keyRects 取 rune 数）。
func (u *UI) selSpans() []selSpan {
	s := &u.sel
	if !s.active {
		return nil
	}
	return selSpansOf(s.anchor, s.focus, func(k int) int {
		if k >= 0 && k < len(u.keyRects) {
			return u.keyRects[k].nrunes
		}
		return 0
	})
}

// selSpansOf 锚/焦点 → 逐键 [lo,hi)（D91 ②：同键取区间、两键之间全选；
// 方向不敏感——反向拖选归一到 lo≤hi）。
func selSpansOf(a, f selPoint, nrunes func(key int) int) []selSpan {
	lo, hi := a, f
	if hi.key < lo.key || (hi.key == lo.key && hi.rune < lo.rune) {
		lo, hi = hi, lo
	}
	var out []selSpan
	for k := lo.key; k <= hi.key; k++ {
		n := nrunes(k)
		if n <= 0 {
			continue // 空键/未铺开键不贡献跨度（键间空隙照常跨过）
		}
		s0, e0 := 0, n
		if k == lo.key {
			s0 = min(max(lo.rune, 0), n)
		}
		if k == hi.key {
			e0 = min(max(hi.rune, 0), n)
		}
		if e0 > s0 {
			out = append(out, selSpan{key: k, start: s0, end: e0})
		}
	}
	return out
}

// selText 当前选区文本（D91/D92）：逐键 Text() rune 切片、键间 `\n` 拼接；空选区 = ""。
// selCopy 与气泡右键「复制选区」（D92 复用 D91 选态）共用此拼接规则。
// 原子按整块复制（`$$\frac{a}{b}$$`）：它没有「选了一部分」的状态，切片会切出半截 LaTeX。
func (u *UI) selText() string {
	var parts []string
	for _, sp := range u.selSpansBuf {
		if u.isAtomKey(sp.key) {
			if t := u.keyText(sp.key); t != "" {
				parts = append(parts, t)
			}
			continue
		}
		if u.isOwnKey(sp.key) {
			if t := u.ownSlice(sp.key, sp.start, sp.end); t != "" {
				parts = append(parts, t)
			}
			continue
		}
		r := []rune(u.selFor(sp.key).Text())
		if sp.start >= len(r) {
			continue
		}
		end := sp.end
		if end > len(r) {
			end = len(r)
		}
		if end <= sp.start {
			continue
		}
		parts = append(parts, string(r[sp.start:end]))
	}
	return strings.Join(parts, "\n")
}

// selCopy Ctrl+C（D91 ④）：选区文本写系统剪贴板。
func (u *UI) selCopy(gtx layout.Context) {
	t := u.selText()
	if t == "" {
		return
	}
	gtx.Execute(clipboard.WriteCmd{
		Type: "application/text", // Gio 自家 Selectable 复制同款 MIME
		Data: io.NopCloser(strings.NewReader(t)),
	})
}

// isAtomKey 该键是否原子（未铺开/越界按非原子处理，交回文本路径）。
func (u *UI) isAtomKey(k int) bool {
	return k >= 0 && k < len(u.keyRects) && u.keyRects[k].atom
}

// isOwnKey 该键是否自绘段落（几何来自组装器）。
func (u *UI) isOwnKey(k int) bool {
	return k >= 0 && k < len(u.keyRects) && u.keyRects[k].own
}

// ownSlice 自绘段落的 [start,end) rune 文本：行内公式按 atoms 换回 LaTeX 源（它在段落
// 文本里只占一个占位符，直接切会切出 U+FFFC）。
func (u *UI) ownSlice(k, start, end int) string {
	g := &u.keyRects[k]
	r := []rune(g.text)
	if start < 0 {
		start = 0
	}
	if end > len(r) {
		end = len(r)
	}
	if start >= end {
		return ""
	}
	var b strings.Builder
	for i := start; i < end; i++ {
		if src, ok := g.atoms[i]; ok {
			b.WriteString(src)
			continue
		}
		b.WriteRune(r[i])
	}
	return b.String()
}

// keyText 键的复制文本：原子取量期记下的源，自绘段落展开行内公式，文本键取 Selectable
// 现值（流式改文本帧与跨度可能差一帧，取现值才是用户在屏幕上看到的那份）。
func (u *UI) keyText(k int) string {
	switch {
	case u.isAtomKey(k):
		return u.keyRects[k].text
	case u.isOwnKey(k):
		return u.ownSlice(k, 0, u.keyRects[k].nrunes)
	}
	return u.selFor(k).Text()
}

// blockText 整条气泡的渲染文本（D92）：[base, base+n) 行选键逐键文本、键间
// `\n` 拼接（与 selCopy 同拼接规则；未铺开键无文本、跳过）。
func (u *UI) blockText(base, n int) string {
	var parts []string
	for k := base; k < base+n; k++ {
		if t := u.keyText(k); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

// writeKeyRects 量期记录 → 窗口系几何写入磁盘（paint 期、行原点已定）+ 结构指纹流式
// 喂哈希（逐键 laid/text，行序即键序）。geom = 是否写视觉几何：视口外的行只写文本与
// rune 数（跨度计算要用），行盒与逐 rune 盒留给可见行——那里才需要命中与高亮。
// 尾截由 transcript 收口（结构缩小时清尾）。
func (u *UI) writeKeyRects(rs *rowSel, content image.Point, h hash.Hash64, geom bool) {
	for k := 0; k < rs.n; k++ {
		idx := rs.base + k
		for len(u.keyRects) <= idx {
			u.keyRects = append(u.keyRects, selGeom{})
		}
		g := &u.keyRects[idx]
		g.laid, g.atom, g.own, g.text = false, false, false, ""
		g.rect, g.nrunes, g.lines, g.boxes, g.atoms = image.Rectangle{}, 0, g.lines[:0], g.boxes[:0], nil
		var sk selKeyGeom
		if k < len(rs.keys) {
			sk = rs.keys[k]
		}
		if sk.laid {
			g.laid = true
			g.atom, g.own, g.text = sk.atom, sk.own, sk.text
			g.nrunes = sk.nrunes
			g.origin = content.Add(sk.off)
			if geom {
				g.boxes = append(g.boxes, sk.boxes...)
				g.atoms = sk.atoms
				for _, lb := range sk.lines {
					r := lb.Bounds.Add(g.origin)
					g.lines = append(g.lines, r)
					g.rect = g.rect.Union(r)
				}
			}
			// 指纹 = 逐键 (laid, len(text), text)：长度前缀防拼接碰撞；
			// 铺开态（chip 开合）与文本（流式改文）任一变化即改值（D91 ④）。
			h.Write([]byte{1})
			var lb [8]byte
			binary.LittleEndian.PutUint64(lb[:], uint64(len(sk.text)))
			h.Write(lb[:])
			io.WriteString(h, sk.text)
		} else {
			h.Write([]byte{0})
		}
	}
}
