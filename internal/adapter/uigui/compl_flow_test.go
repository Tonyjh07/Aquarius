package uigui

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// newInputRouter 帧事件路由（complFrame 的输入源）。
func newInputRouter() *input.Router { return new(input.Router) }

// TestComplOverlayFlow 浮层帧流（headless，D250）：空格进入参数相而不是关闭、命令相
// 前缀过滤、Esc 搁置与文本变更重开、未声明参数的命令也给一行提示。
func TestComplOverlayFlow(t *testing.T) {
	t.Parallel()
	u, q := complFixtureUI()

	u.editor.SetText("/e")
	complFrame(q, u)
	if !u.complOpenNow || len(u.complList) != 3 || u.complList[0].insert != "/edit" {
		t.Fatalf("浮层未按 /e 开启: open=%v list=%+v", u.complOpenNow, u.complList)
	}
	if u.complSel != 0 {
		t.Fatalf("初始高亮 = %d, want 0", u.complSel)
	}
	if len(u.complRows) != 3 {
		t.Fatalf("行矩形未登记: %d", len(u.complRows))
	}

	// 空格 → 参数相（仍在），首位参数是自由文本 = 一行不可填的提示。
	u.editor.SetText("/edit ")
	complFrame(q, u)
	if !u.complOpenNow {
		t.Fatal("空格后浮层应留在参数相")
	}
	if got := u.complRowsText(); len(got) != 3 || strings.Contains(strings.Join(got, ","), "<id>") {
		t.Fatalf("自由文本提示行不该登记命中矩形: %v", got)
	}
	if len(u.complList) != 4 { // 3 个开关 + <id> 提示行
		t.Fatalf("参数相候选 = %+v", u.complList)
	}

	// Esc 搁置（文本不动）；文本变更即重开。
	q.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	complFrame(q, u)
	if u.complOpenNow || u.editor.Text() != "/edit " || !u.complDismissed {
		t.Fatalf("Esc 未搁置: open=%v text=%q dismissed=%v", u.complOpenNow, u.editor.Text(), u.complDismissed)
	}
	u.editor.SetText("/edit --k")
	complFrame(q, u)
	if !u.complOpenNow || len(u.complList) != 1 || u.complList[0].insert != "--keep" {
		t.Fatalf("文本变更未重开浮层: open=%v list=%+v", u.complOpenNow, u.complList)
	}
	if len(u.complRows) != 1 {
		t.Fatalf("可填行应登记命中矩形: %v", u.complRowsText())
	}
}

// TestComplTabRotation Tab 轮换（D250）：首按锁定候选并填第一项，此后每按依次替换同一
// 段 token，候选表不随文本变窄；换行时高亮跟着走。
func TestComplTabRotation(t *testing.T) {
	t.Parallel()
	u, q := complFixtureUI()
	u.editor.SetText("/e")
	complFrame(q, u)

	q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	for _, want := range []struct {
		text string
		sel  int
	}{
		{"/edit", 0},   // 第一项
		{"/effort", 1}, // 第二项
		{"/exit", 2},   // 第三项（与首项不同的候选，证明候选没被文本拖窄）
		{"/edit", 0},   // 环回
	} {
		complFrame(q, u)
		if got := u.editor.Text(); got != want.text {
			t.Fatalf("Tab 后文本 = %q, want %q", got, want.text)
		}
		if u.complSel != want.sel {
			t.Fatalf("Tab 后高亮 = %d, want %d", u.complSel, want.sel)
		}
		if len(u.complList) != 3 {
			t.Fatalf("轮换期候选被重算成 %d 条", len(u.complList))
		}
		q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	}
	complFrame(q, u) // 吃掉最后一帧排队的那下 Tab（环回到 /effort）

	// 用户敲别的字符 → 退出轮换，下一次 Tab 重新起一轮。
	u.editor.SetText("/ex")
	complFrame(q, u)
	if u.cycle.on {
		t.Fatal("文本变更后仍在轮换")
	}
	q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	complFrame(q, u)
	if u.editor.Text() != "/exit" || !u.cycle.on {
		t.Fatalf("新的一轮 = %q, on=%v", u.editor.Text(), u.cycle.on)
	}
}

// TestComplTabArgs 参数相 Tab 只替换末尾 token，不吞掉前面已写好的参数（含中文参数
// 名——按 rune 换算光标才不偏）。
func TestComplTabArgs(t *testing.T) {
	t.Parallel()
	u, q := complFixtureUI()
	u.editor.SetText("/effort m")
	complFrame(q, u)
	q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	complFrame(q, u)
	if got := u.editor.Text(); got != "/effort minimal" {
		t.Fatalf("参数相 Tab = %q, want /effort minimal", got)
	}
	q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	complFrame(q, u)
	if got := u.editor.Text(); got != "/effort medium" {
		t.Fatalf("参数相 Tab 第二次 = %q, want /effort medium", got)
	}
	// 全部候选都轮过一遍后回到首项。
	for i := 0; i < 3; i++ {
		q.Queue(key.Event{Name: key.NameTab, State: key.Press})
		complFrame(q, u)
	}
	if got := u.editor.Text(); got != "/effort minimal" {
		t.Fatalf("环回 = %q, want /effort minimal", got)
	}
}

// TestComplShiftTabReverse Shift+Tab 与 Tab 同一套轮换、方向相反（D250）：首按落到末项，
// 此后后退并环回；Tab 接着按仍往前走。
func TestComplShiftTabReverse(t *testing.T) {
	t.Parallel()
	u, q := complFixtureUI()
	u.editor.SetText("/e")
	complFrame(q, u)

	// 真机上窗口把 Tab / Shift+Tab 包成 SystemEvent（焦点导航保留键），过滤器得能接住。
	shiftTab := input.SystemEvent{Event: key.Event{Name: key.NameTab, State: key.Press, Modifiers: key.ModShift}}
	q.Queue(shiftTab)
	complFrame(q, u)
	if got := u.editor.Text(); got != "/exit" {
		t.Fatalf("Shift+Tab 首按 = %q, want /exit（末项）", got)
	}
	if u.complSel != 2 {
		t.Fatalf("Shift+Tab 首按高亮 = %d, want 2", u.complSel)
	}
	q.Queue(shiftTab)
	complFrame(q, u)
	if got := u.editor.Text(); got != "/effort" {
		t.Fatalf("Shift+Tab 第二次 = %q, want /effort（后退）", got)
	}
	q.Queue(shiftTab)
	complFrame(q, u)
	if got := u.editor.Text(); got != "/edit" {
		t.Fatalf("Shift+Tab 第三次 = %q, want /edit", got)
	}
	if got := u.editor.Text(); !u.cycle.on || got != "/edit" {
		t.Fatalf("Shift+Tab 后轮换状态: on=%v text=%q", u.cycle.on, got)
	}
	// 反向接着按 Tab：方向掉头，从 /edit 往前走到 /effort。
	q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	complFrame(q, u)
	if got := u.editor.Text(); got != "/effort" {
		t.Fatalf("反向转向前进 = %q, want /effort", got)
	}
	// 逆向环回：从首项再退一步落到末项。
	u.editor.SetText("/e")
	complFrame(q, u)
	q.Queue(shiftTab)
	complFrame(q, u)
	if got := u.editor.Text(); got != "/exit" {
		t.Fatalf("新的一轮 Shift+Tab = %q, want /exit", got)
	}
}

// complManyCatalog 造 n 条同名族命令（c00…），用来把候选撑过一屏。
func complManyCatalog(n int) []port.CommandInfo {
	out := make([]port.CommandInfo, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, port.CommandInfo{Names: []string{fmt.Sprintf("c%02d", i)}, Desc: "样例"})
	}
	return out
}

// TestComplTabPagesWindow 翻页（D103）：候选多于一屏时，窗口跟着 Tab 的高亮走——高亮
// 不会跑到可见区外面，屏幕上那 8 行始终包含当前选中的项。
func TestComplTabPagesWindow(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Commands = fakeCatalog{list: complManyCatalog(12)}
	u.focusPending = true
	q := newInputRouter()
	complFrame(q, u)

	u.editor.SetText("/c")
	complFrame(q, u)
	if len(u.complList) != 12 || u.complTop != 0 {
		t.Fatalf("初始候选 %d 条、窗口首行 %d，want 12 / 0", len(u.complList), u.complTop)
	}

	// 一路按到第 11 项（下标 10）：窗口翻到第 3 行起，高亮落在最后一行。
	for i := 0; i < 11; i++ {
		q.Queue(key.Event{Name: key.NameTab, State: key.Press})
		complFrame(q, u)
	}
	if u.complSel != 10 {
		t.Fatalf("高亮 = %d, want 10", u.complSel)
	}
	if want := u.complSel - complMaxRows + 1; u.complTop != want {
		t.Fatalf("窗口首行 = %d, want %d（高亮该停在末行）", u.complTop, want)
	}
	rows := u.complRowsText()
	if len(rows) != complMaxRows || rows[len(rows)-1] != u.complList[u.complSel].label {
		t.Fatalf("可见行 %v 不含高亮项 %q", rows, u.complList[u.complSel].label)
	}

	// 环回首项：窗口跟着回到顶上。
	for i := 0; i < 2; i++ {
		q.Queue(key.Event{Name: key.NameTab, State: key.Press})
		complFrame(q, u)
	}
	if u.complSel != 0 || u.complTop != 0 {
		t.Fatalf("环回后高亮 %d、窗口首行 %d，want 0 / 0", u.complSel, u.complTop)
	}
}

// TestComplWheelScrollsWindow 滚轮（D103）：拨开窗口看别处，不改选中项也不落笔；之后
// 按 Tab 改选，窗口回到跟随高亮的位置。
func TestComplWheelScrollsWindow(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Commands = fakeCatalog{list: complManyCatalog(20)}
	u.focusPending = true
	q := newInputRouter()
	complFrame(q, u)

	u.editor.SetText("/c")
	complFrame(q, u)
	pos := u.complRows[0].rect.Min.Add(image.Pt(4, 4))
	row := float32(complRowDp + 2) // 1dp = 1px（frameGtx 的 Metric）

	q.Queue(pointer.Event{
		Kind: pointer.Scroll, Position: f32.Pt(float32(pos.X), float32(pos.Y)),
		Scroll: f32.Pt(0, 3*row), PointerID: 3, Source: pointer.Mouse,
	})
	complFrame(q, u)
	if u.complTop != 3 {
		t.Fatalf("滚轮后窗口首行 = %d, want 3", u.complTop)
	}
	if u.complSel != 0 || u.editor.Text() != "/c" {
		t.Fatalf("滚轮不该改选中项或落笔: sel=%d text=%q", u.complSel, u.editor.Text())
	}
	if got := u.complRowsText(); len(got) != complMaxRows || got[0] != u.complList[3].label {
		t.Fatalf("可见行 %v 与窗口首行 3 不符", got)
	}

	// 不足一行的残量攒着：再滚半行不动，攒够一行才走。
	q.Queue(pointer.Event{
		Kind: pointer.Scroll, Position: f32.Pt(float32(pos.X), float32(pos.Y)),
		Scroll: f32.Pt(0, row/2), PointerID: 3, Source: pointer.Mouse,
	})
	complFrame(q, u)
	if u.complTop != 3 {
		t.Fatalf("半行残量不该翻页: 窗口首行 = %d", u.complTop)
	}
	q.Queue(pointer.Event{
		Kind: pointer.Scroll, Position: f32.Pt(float32(pos.X), float32(pos.Y)),
		Scroll: f32.Pt(0, row), PointerID: 3, Source: pointer.Mouse,
	})
	complFrame(q, u)
	if u.complTop != 4 {
		t.Fatalf("残量相加该走一行: 窗口首行 = %d, want 4", u.complTop)
	}

	// 改选恢复跟随：Shift+Tab 落到末项，窗口直接翻到末尾那一屏。
	q.Queue(input.SystemEvent{Event: key.Event{Name: key.NameTab, State: key.Press, Modifiers: key.ModShift}})
	complFrame(q, u)
	if u.complSel != len(u.complList)-1 {
		t.Fatalf("Shift+Tab 高亮 = %d, want %d", u.complSel, len(u.complList)-1)
	}
	if want := len(u.complList) - complMaxRows; u.complTop != want {
		t.Fatalf("改选后窗口没跟上: 首行 = %d, want %d", u.complTop, want)
	}
}

// TestComplEnterSubmits Enter 恒提交（D250）：浮层开着也直接发出去，不补全。
func TestComplEnterSubmits(t *testing.T) {
	t.Parallel()
	u := newEditUI() // inCh 可断言
	u.opts.Commands = fakeCatalog{list: complFixture()}
	u.focusPending = true
	q := newInputRouter()
	complFrame(q, u)

	u.editor.SetText("/edit")
	complFrame(q, u)
	if !u.complOpenNow {
		t.Fatal("浮层未开启，本测试前提不成立")
	}
	q.Queue(key.Event{Name: key.NameEnter, State: key.Press})
	complFrame(q, u)
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != "edit" || len(in.Command.Args) != 0 {
			t.Fatalf("inCh = %+v, want /edit 命令（未补全）", in)
		}
	default:
		t.Fatal("Enter 未提交")
	}
	if u.editor.Text() != "" {
		t.Fatalf("提交后编辑框未清空: %q", u.editor.Text())
	}
}

// TestComplNoTabInText 补全落笔不带尾随空白（D250）：带空格的话下一次 Tab 就从「新参数
// 开头」重新起一轮，轮换再也接不上。
func TestComplNoTabInText(t *testing.T) {
	t.Parallel()
	u, q := complFixtureUI()
	u.editor.SetText("/e")
	complFrame(q, u)
	q.Queue(key.Event{Name: key.NameTab, State: key.Press})
	complFrame(q, u)
	if strings.ContainsAny(u.editor.Text(), " \t") {
		t.Fatalf("命令相落笔带了空白: %q", u.editor.Text())
	}
}
