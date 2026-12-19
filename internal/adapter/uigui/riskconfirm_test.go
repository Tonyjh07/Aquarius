package uigui

// riskconfirm_test.go 危险档确认卡（MODE-3）：门禁、勾选、重置与三条 GUI 入口。

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// newRiskUI 带桥接通道的 UI：菜单分发要经 post 投消息，未走 New 的夹具没有这两条
// 通道（会卡在 select 上）。
func newRiskUI() *UI {
	u := newFrameUI()
	u.inbox = make(chan uiMsg, 8)
	u.done = make(chan struct{})
	return u
}

// riskFrame 单帧画卡（只画组件本身：这些用例验的是卡的规则，不是主窗排版）。
func riskFrame(u *UI, q *input.Router) bool {
	gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
	open := u.risk.frame(gtx, u.th, u.record)
	q.Frame(ops)
	return open
}

// drainRisk 把菜单投来的确认请求交给事件循环（等价于 apply 那一条分支）。
func drainRisk(t *testing.T, u *UI) {
	t.Helper()
	select {
	case m := <-u.inbox:
		if _, ok := m.(riskMsg); !ok {
			t.Fatalf("菜单应投 riskMsg，实得 %T", m)
		}
		u.apply(m)
	default:
		t.Fatal("菜单没投出确认请求")
	}
	if !u.risk.open {
		t.Fatal("确认卡没打开")
	}
}

// TestRiskMenuGateFullAccess 菜单点「完全访问」→ 先开卡，勾选前不动档位。
func TestRiskMenuGateFullAccess(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	sw := &fakeLevelSwitcher{}
	u.opts.Perms = sw
	u.opts.Status = func() Status { return Status{Level: "strict"} }
	q := new(input.Router)

	menuDispatch(u, cmdPermBase+uintptr(permIndex("full-access")))
	drainRisk(t, u)
	if len(sw.levels) != 0 {
		t.Fatalf("确认前不该改档：%v", sw.levels)
	}

	// 未勾选点确认：禁用态，卡不关、档不动。
	u.risk.allow.Click()
	if !riskFrame(u, q) {
		t.Fatal("未勾选时点确认不该收卡")
	}
	if len(sw.levels) != 0 {
		t.Fatalf("未勾选时确认钮应无效：%v", sw.levels)
	}

	u.risk.check.Value = true
	u.risk.allow.Click()
	if riskFrame(u, q) {
		t.Fatal("勾选后点确认应收卡")
	}
	if len(sw.levels) != 1 || sw.levels[0] != "full-access" {
		t.Fatalf("确认后改档 = %v, want [full-access]", sw.levels)
	}
}

// TestRiskRegistersShapes 卡片必须登记成形状，而且登记的**就是卡片盒本身**：整窗合成
// 只保留登记过的像素（D62），漏登记 = 实机上的「卡片只显示在已有形状上面」；多登记一圈
// 外扩 = 那一圈保住的不是阴影而是画布底色，实机上读成「卡后面还有一张卡」。
func TestRiskRegistersShapes(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	u.risk.ask(func(bool) {})
	q := new(input.Router)
	gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
	u.layout(gtx)
	q.Frame(ops)

	card := u.risk.card
	if card.Empty() {
		t.Fatal("卡没画出来")
	}
	var plate image.Rectangle
	for _, s := range u.shapes {
		// 卡片整块都得落在同一个登记框里，缺一角那角就会在合成时消失。
		if card.In(s.outline) {
			plate = s.outline
		}
	}
	if plate.Empty() {
		t.Fatalf("卡片没登记形状（card = %v），合成时会整块剔掉", card)
	}
	if plate != card {
		t.Fatalf("登记框 %v 比卡片盒 %v 大：外扩那圈会把画布底色留成第二张卡", plate, card)
	}
}

// TestRiskStaysInContentArea 卡在屏时：淡出带照旧（内容面顶部继续柔化）、卡的落位收在
// 转写区内（不压内容面与输入栏之间那条透明缝隙）、卡按 flat 登记（不随带淡化）。
func TestRiskStaysInContentArea(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	u.risk.ask(func(bool) {})
	q := new(input.Router)
	gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
	u.layout(gtx)
	q.Frame(ops)

	if u.bandBottom == 0 {
		t.Fatal("卡在屏时顶带被撤了：内容面顶部的柔边会变成硬边")
	}
	card, fit := u.risk.card, u.risk.fit
	if card.Empty() || fit.Empty() {
		t.Fatalf("卡或可落范围为空（card = %v, fit = %v）", card, fit)
	}
	if !card.In(fit) {
		t.Fatalf("卡 %v 超出可落范围 %v：会落到缝隙上", card, fit)
	}
	var flat bool
	for _, s := range u.shapes {
		if s.flat && card.In(s.outline) {
			flat = true
		}
	}
	if !flat {
		t.Fatal("卡没按 flat 登记：顶带的渐变会把它淡化")
	}
}

// TestRiskFadePass 淡出源那遍布局（零值 Source）里画卡不得 panic：整窗合成每帧都会
// 用禁用的 Source 重跑同一份 layout。
func TestRiskFadePass(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.risk.ask(func(bool) {})
	gtx, _ := frameGtxSize(input.Source{}, winWidthDp, winHeightDp)
	if !u.risk.frame(gtx, u.th, u.record) {
		t.Fatal("零值 Source 的那遍也该照常画卡")
	}
}

// TestRiskNeedsScrollToEnd 勾选闸（D377）：正文没读到底时勾选框按禁用态画（Source 被
// disabled，指针事件根本送不进去），读到底那帧才放开；已经勾上之后收回同意永远允许。
func TestRiskNeedsScrollToEnd(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	q := new(input.Router)
	// 走主窗那遍布局：卡的落位收在转写区里（fit），这才是实机上看到的高度。
	frame := func() {
		gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
		u.layout(gtx)
		q.Frame(ops)
	}
	u.risk.ask(func(bool) {})
	for i := 0; i < 3; i++ {
		frame()
	}
	if u.risk.reachEnd {
		t.Fatal("刚开卡就说读到底了：这张卡的正文在默认窗里放不下")
	}
	if u.risk.bodyH <= 0 {
		t.Fatalf("正文视口高度 = %d，这个用例要在能滚的窗口里跑", u.risk.bodyH)
	}
	if u.risk.consentReady() {
		t.Fatal("没读到底不该允许勾选")
	}
	// 未勾选点确认：无效（勾选闸与这里的条件互为兜底）。
	u.risk.allow.Click()
	frame()
	if !u.risk.open {
		t.Fatal("未勾选时点确认不该收卡")
	}

	// 滚到底：下一帧起放开。
	u.risk.list.ScrollToEnd = true
	u.risk.list.Position.BeforeEnd = false
	frame()
	frame()
	if !u.risk.reachEnd {
		t.Fatalf("滚到底仍报没读到底（bodyH=%d pos=%+v）", u.risk.bodyH, u.risk.list.Position)
	}
	if !u.risk.consentReady() {
		t.Fatal("读到底后应允许勾选")
	}

	// 勾上之后滚回顶部：不再锁——收回同意不该被拦住。
	u.risk.check.Value = true
	u.risk.list.ScrollToEnd = false
	u.risk.list.Position = layout.Position{}
	frame()
	frame()
	if !u.risk.consentReady() {
		t.Fatal("已勾选时滚回顶部仍被锁：收回同意被拦住了")
	}
}

// TestRiskNoScrollNoGate 极矮窗里正文一行都排不下（视口高度 0）：不设闸——滚都滚不动的
// 地方再卡勾选就是死局，这档卡就永远确认不了。
func TestRiskNoScrollNoGate(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	q := new(input.Router)
	u.risk.ask(func(bool) {})
	for i := 0; i < 3; i++ {
		gtx, ops := frameGtxSize(q.Source(), 420, 240)
		u.risk.frame(gtx, u.th, u.record)
		q.Frame(ops)
	}
	if u.risk.bodyH != 0 {
		t.Skipf("这个尺寸下正文还排得下（bodyH=%d），用例前提不成立", u.risk.bodyH)
	}
	if !u.risk.consentReady() {
		t.Fatal("正文一行都排不下时不该卡勾选（确认不了就成死局）")
	}
}

// TestRiskMenuOtherLevelNoCard 其它档照旧直接走命令通道，不弹卡。
func TestRiskMenuOtherLevelNoCard(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	u.opts.Status = func() Status { return Status{Level: "strict"} }
	menuDispatch(u, cmdPermBase+uintptr(permIndex("permissive")))
	select {
	case m := <-u.inbox:
		in, ok := m.(inputMsg)
		if !ok {
			t.Fatalf("非全放行档应直接投命令，实得 %T", m)
		}
		if in.text != "/permission permissive" {
			t.Fatalf("命令 = %q", in.text)
		}
	default:
		t.Fatal("没投出命令")
	}
	if u.risk.open {
		t.Fatal("非全放行档不该弹确认卡")
	}
}

// TestRiskAlreadyFullAccessNoCard 已经是全放行档时再点它，不改任何东西，也不该弹卡。
func TestRiskAlreadyFullAccessNoCard(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	u.opts.Status = func() Status { return Status{Level: "full-access"} }
	menuDispatch(u, cmdPermBase+uintptr(permIndex("full-access")))
	select {
	case m := <-u.inbox:
		if _, ok := m.(riskMsg); ok {
			t.Fatal("同一档位不该再确认一次")
		}
	default:
		t.Fatal("没投出命令")
	}
}

// TestRiskCancelResetsCheck 取消后再开，勾选必须回到未勾选。
func TestRiskCancelResetsCheck(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	q := new(input.Router)
	sw := &fakeLevelSwitcher{}
	u.opts.Perms = sw

	u.risk.ask(func(bool) { t.Error("取消不该回调确认") })
	if u.risk.check.Value {
		t.Fatal("新开的卡必须从未勾选开始")
	}
	u.risk.check.Value = true
	u.risk.deny.Click()
	if riskFrame(u, q) {
		t.Fatal("点取消应收卡")
	}
	if len(sw.levels) != 0 {
		t.Fatalf("取消不该改档：%v", sw.levels)
	}

	// 第二次打开：上一轮的勾选不得顺延。
	u.risk.ask(func(bool) {})
	if u.risk.check.Value {
		t.Fatal("重开时勾选没有重置")
	}
}

// TestRiskEscAndOutsideClose Esc 与点击卡外都只收卡，不确认。
func TestRiskEscAndOutsideClose(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	q := new(input.Router)

	u.risk.ask(func(ok bool) {
		if ok {
			t.Fatal("Esc 不该确认")
		}
	})
	riskFrame(u, q)
	riskFrame(u, q)
	q.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	if riskFrame(u, q) {
		t.Fatal("Esc 应收卡")
	}

	// 卡外按下并抬起：卡片自己那一帧之后的抬手才判定（首帧 card 还是零值）。
	u.risk.ask(func(ok bool) {
		if ok {
			t.Fatal("点卡外不该确认")
		}
	})
	riskFrame(u, q)
	riskFrame(u, q)
	if u.risk.card.Empty() {
		t.Fatal("卡片盒没记录（点卡外无法判定）")
	}
	pos := f32.Pt(4, 4)
	q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 31, Source: pointer.Mouse})
	riskFrame(u, q)
	q.Queue(pointer.Event{Kind: pointer.Release, Position: pos, PointerID: 31, Source: pointer.Mouse})
	if riskFrame(u, q) {
		t.Fatal("点卡外应收卡")
	}
}

// TestRiskConfirmStateGate 确认态里的档位列表：选全放行同样先过卡，确认后才答复跑批。
func TestRiskConfirmStateGate(t *testing.T) {
	t.Parallel()
	u := newRiskUI()
	sw := &fakeLevelSwitcher{}
	u.opts.Perms = sw
	u.opts.Status = func() Status { return Status{Level: "strict"} }
	reply := make(chan port.ConfirmAnswer, 1)
	u.m.confirm = &pendingConfirm{
		req:   port.ConfirmRequest{Origin: port.OriginTool},
		reply: reply,
	}
	q := new(input.Router)

	u.pickLevel("full-access")
	if !u.risk.open {
		t.Fatal("确认态的选档也要先过卡")
	}
	if len(sw.levels) != 0 {
		t.Fatalf("确认前不该改档：%v", sw.levels)
	}
	select {
	case a := <-reply:
		t.Fatalf("确认前不该答复跑批：%+v", a)
	default:
	}

	u.risk.check.Value = true
	u.risk.allow.Click()
	riskFrame(u, q)
	if len(sw.levels) != 1 || sw.levels[0] != "full-access" {
		t.Fatalf("确认后改档 = %v", sw.levels)
	}
	select {
	case a := <-reply:
		if a.Level != "full-access" {
			t.Fatalf("答复 = %+v", a)
		}
	default:
		t.Fatal("确认后应把档位报给跑批")
	}
	if u.m.confirm != nil {
		t.Fatal("答复后确认态应收起")
	}
}

// TestRiskSettingsPicker 设置窗：选择器点全放行先过卡，确认后才写进表单。
func TestRiskSettingsPicker(t *testing.T) {
	t.Parallel()
	f := &settingsForm{}
	f.perm.displays, f.perm.values = permLevels, permLevels
	f.perm.setValue("strict")
	if !f.riskNeeded(&f.perm, permIndex("full-access")) {
		t.Fatal("从别的档切全放行应先确认")
	}
	if f.riskNeeded(&f.perm, permIndex("permissive")) {
		t.Fatal("非全放行档不该确认")
	}
	other := selectField{values: permLevels, displays: permLevels}
	if f.riskNeeded(&other, permIndex("full-access")) {
		t.Fatal("只有权限字段需要确认")
	}

	f.askPermRisk(&f.perm, "full-access")
	if f.perm.value() != "strict" {
		t.Fatalf("确认前表单值不该变：%q", f.perm.value())
	}
	q := new(input.Router)
	cardFrame := func() bool {
		gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
		open := f.risk.frame(gtx, testTheme(), nil)
		q.Frame(ops)
		return open
	}
	cardFrame()
	f.risk.check.Value = true
	f.risk.allow.Click()
	if cardFrame() {
		t.Fatal("确认后应收卡")
	}
	if f.perm.value() != "full-access" {
		t.Fatalf("确认后应写进表单：%q", f.perm.value())
	}

	// 已在全放行档：再点同一项不弹卡。
	if f.riskNeeded(&f.perm, permIndex("full-access")) {
		t.Fatal("同一档位不该再确认")
	}
}

// TestRiskSettingsPickerClick 走一遍真实的选择器点击：点全放行不直接改值，先开卡。
func TestRiskSettingsPickerClick(t *testing.T) {
	t.Parallel()
	f := &settingsForm{}
	f.perm.displays, f.perm.values = permLevels, permLevels
	f.perm.setValue("strict")
	f.pick.open = true
	f.pick.title = i18n.T("ui.page.general.perm_label")
	f.pick.field = &f.perm
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
		f.pickerFrame(gtx, testTheme())
		q.Frame(ops)
	}
	frame()
	idx := permIndex("full-access")
	if idx < 0 || idx >= len(f.pick.buttons) {
		t.Fatalf("选择器没渲染出全放行项：idx=%d buttons=%d", idx, len(f.pick.buttons))
	}
	f.pick.buttons[idx].Click()
	frame()
	if !f.risk.open {
		t.Fatal("点全放行应开确认卡")
	}
	if f.perm.value() != "strict" {
		t.Fatalf("确认前不该改值：%q", f.perm.value())
	}
	if !f.pick.open {
		t.Fatal("取消的退路在选择器上，它得留着")
	}
	f.risk.check.Value = true
	f.risk.allow.Click()
	gtx, ops := frameGtxSize(q.Source(), winWidthDp, winHeightDp)
	f.risk.frame(gtx, testTheme(), nil)
	q.Frame(ops)
	if f.perm.value() != "full-access" {
		t.Fatalf("确认后应写进表单：%q", f.perm.value())
	}
	if f.pick.open {
		t.Fatal("确认后应收起选择器")
	}
}

// permIndex 档名在 permLevels 里的下标（-1 = 不在表里）。
func permIndex(lv string) int {
	for i, x := range permLevels {
		if x == lv {
			return i
		}
	}
	return -1
}
