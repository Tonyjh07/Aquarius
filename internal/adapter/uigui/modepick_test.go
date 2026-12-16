package uigui

// modepick_test.go 运行旋钮面板（MODE-2）：几何、整帧不崩、点选落到实处。

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
)

// fakeModes 记下界面报来的档位（装配根那一侧的 SetModeTier 另有 app 包测试）。
type fakeModes struct{ got []string }

func (f *fakeModes) SetMode(tier string) (string, error) {
	f.got = append(f.got, tier)
	return "", nil
}

// fakeEfforts 记下界面报来的推理强度（空串 = 恢复默认）。
type fakeEfforts struct{ got []string }

func (f *fakeEfforts) SetEffort(level string) (string, error) {
	f.got = append(f.got, level)
	return "", nil
}

// TestKnobPanelLayout 面板几何：贴在 chip 上方、左缘对齐；两段顺序不重叠、都在卡内；
// 刻度的首末点不出卡。
func TestKnobPanelLayout(t *testing.T) {
	t.Parallel()
	gtx, _ := frameGtxSize(input.Source{}, winWidthDp, winHeightDp)
	chip := image.Rect(160, 400, 182, 422)
	lay := knobPanelLayout(gtx, chip, -400, winWidthDp, true)

	if lay.card.Max.Y > chip.Min.Y {
		t.Fatalf("卡应在 chip 上沿之上：card=%v chip=%v", lay.card, chip)
	}
	if lay.card.Min.X != chip.Min.X {
		t.Fatalf("卡左缘应对齐 chip：card.Min.X=%d chip.Min.X=%d", lay.card.Min.X, chip.Min.X)
	}
	if lay.card.Min.Y < -400 || lay.card.Max.Y > winHeightDp {
		t.Fatalf("卡出窗：%v（窗高 %d）", lay.card, winHeightDp)
	}
	for _, s := range []knobSection{lay.mode, lay.effort, lay.perm} {
		if !s.title.In(lay.card) || !s.track.In(lay.card) || !s.label.In(lay.card) {
			t.Fatalf("段出卡：title=%v track=%v label=%v card=%v", s.title, s.track, s.label, lay.card)
		}
		if s.title.Max.Y > s.track.Min.Y || s.track.Max.Y > s.label.Min.Y {
			t.Fatalf("段内三行顺序错：%v", s)
		}
		if s.track.Dx() <= 0 || s.track.Dy() <= 0 {
			t.Fatalf("刻度带为空：%v", s.track)
		}
	}
	if lay.mode.label.Max.Y > lay.effort.title.Min.Y || lay.effort.label.Max.Y > lay.perm.title.Min.Y {
		t.Fatalf("段交叠：mode/effort/perm 须自上而下不重叠")
	}
	if lay.foot.Min.Y < lay.perm.label.Max.Y || lay.foot.Max.Y > lay.card.Max.Y {
		t.Fatalf("卡底越界：foot=%v card=%v", lay.foot, lay.card)
	}
	if !lay.foot.In(lay.card) {
		t.Fatalf("卡底不在卡内：%v", lay.foot)
	}

	// 窗顶放不下：卡整体下移，首段仍在卡内。
	lay2 := knobPanelLayout(gtx, image.Rect(160, 20, 182, 42), -60, winWidthDp, true)
	if lay2.card.Min.Y < -60 {
		t.Fatalf("夹取后卡仍在窗外：%v", lay2.card)
	}
	if !lay2.mode.title.In(lay2.card) {
		t.Fatalf("夹取后首段在卡外：%v", lay2.mode.title)
	}

	// 极窄窗（设置允许的最小档 420）：卡不越右界，卡底两行仍在卡内。
	gtxN, _ := frameGtxSize(input.Source{}, winMinWidth, winMinHeight)
	layN := knobPanelLayout(gtxN, image.Rect(120, 200, 146, 222), -200, winMinWidth, true)
	if layN.card.Max.X > winMinWidth-gtxN.Dp(4) {
		t.Fatalf("窄窗下卡越右界：card=%v 窗宽=%d", layN.card, winMinWidth)
	}
	if !layN.foot.In(layN.card) || layN.foot.Dy() < gtxN.Dp(knobFootDp) {
		t.Fatalf("窄窗下卡底越界或高度不足：foot=%v card=%v", layN.foot, layN.card)
	}
}

// TestKnobChipInPill 整帧布局后 chip 有窗口系矩形，且落在窗口内。
func TestKnobChipInPill(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "C"} }
	gtx, _ := frameGtx(input.Source{})
	u.layout(gtx)
	u.layout(gtx)
	if u.modeChipWin.Empty() {
		t.Fatal("折叠态没摆出 chip")
	}
	if !u.modeChipWin.In(image.Rect(0, 0, winWidthDp, winHeightDp)) {
		t.Fatalf("chip 出窗：%v", u.modeChipWin)
	}
	if u.currentMode() != "C" {
		t.Fatalf("当前档 = %q, want C（快照值）", u.currentMode())
	}
	if u.modeIndex() != 2 {
		t.Fatalf("刻度下标 = %d, want 2（C 在最右）", u.modeIndex())
	}
}

// TestKnobPanelNoMode 未启用工作档位：面板不排工作模式段（卡矮一段），chip 仍给强度/权限用。
func TestKnobPanelNoMode(t *testing.T) {
	t.Parallel()
	gtx, _ := frameGtxSize(input.Source{}, winWidthDp, winHeightDp)
	chip := image.Rect(160, 400, 182, 422)
	lay := knobPanelLayout(gtx, chip, -400, winWidthDp, false)
	if lay.mode != (knobSection{}) {
		t.Fatalf("未启用时不该排工作模式段: %+v", lay.mode)
	}
	if !lay.effort.title.In(lay.card) || !lay.perm.title.In(lay.card) {
		t.Fatalf("强度/权限段应在卡内: %+v", lay)
	}
	if lay.effort.title.Max.Y > lay.effort.track.Min.Y || lay.perm.label.Max.Y > lay.foot.Min.Y {
		t.Fatalf("段顺序错：%v / %v / %v", lay.effort, lay.perm, lay.foot)
	}
	full := knobPanelLayout(gtx, chip, -400, winWidthDp, true)
	want := gtx.Dp(knobTitleDp+knobTrackDp+knobLabelDp) + gtx.Dp(knobSectGapDp)
	if got := full.card.Dy() - lay.card.Dy(); got != want {
		t.Fatalf("卡高差 = %d, want %d", got, want)
	}
}

// TestKnobNoModeFrame 未启用时面板照常打开：无模式段，强度段仍可点。
func TestKnobNoModeFrame(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	eff := &fakeEfforts{}
	u.opts.Efforts = eff
	u.opts.Status = func() Status { return Status{Mode: "B", Effort: "high", ModeEnabled: false} }
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	u.modePickOpen = true
	frame()
	frame()
	if !u.modeTrackWin.Empty() {
		t.Fatalf("未启用仍画了模式段: %v", u.modeTrackWin)
	}
	if u.effortTrackWin.Empty() || u.permTrackWin.Empty() {
		t.Fatal("强度/权限段应照常摆出")
	}
	pos := f32.Pt(float32(u.effortTrackWin.Min.X+1), float32(u.effortTrackWin.Min.Y+u.effortTrackWin.Dy()/2))
	q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 31, Source: pointer.Mouse})
	frame()
	q.Queue(pointer.Event{Kind: pointer.Release, Position: pos,
		PointerID: 31, Source: pointer.Mouse})
	frame()
	if len(eff.got) != 1 || eff.got[0] != "minimal" {
		t.Fatalf("强度段仍应可点 = %v, want [minimal]", eff.got)
	}
}

// TestKnobPickModeByTrack 点工作模式刻度带右端 → 选 C、收起，只报一次。
func TestKnobPickModeByTrack(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	modes := &fakeModes{}
	u.opts.Modes = modes
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: "high"} }
	q := new(input.Router)
	u.modePickOpen = true
	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	frame()
	frame()
	if u.modeTrackWin.Empty() || u.effortTrackWin.Empty() {
		t.Fatalf("刻度带没摆出来：mode=%v effort=%v", u.modeTrackWin, u.effortTrackWin)
	}

	pos := f32.Pt(float32(u.modeTrackWin.Max.X-1), float32(u.modeTrackWin.Min.Y+u.modeTrackWin.Dy()/2))
	q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 7, Source: pointer.Mouse})
	frame()
	q.Queue(pointer.Event{Kind: pointer.Release, Position: pos,
		PointerID: 7, Source: pointer.Mouse})
	frame()
	if len(modes.got) != 1 || modes.got[0] != "C" {
		t.Fatalf("选档报给装配根 = %v, want [C]", modes.got)
	}
	if u.modePickOpen {
		t.Fatal("选完应收起面板")
	}
}

// TestKnobPickEffortByTrack 点推理强度刻度带最左 → minimal；点「恢复默认」→ 空串。
func TestKnobPickEffortByTrack(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	eff := &fakeEfforts{}
	u.opts.Efforts = eff
	effort := "high"
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: effort} }
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	press := func(pt image.Point) {
		pos := f32.Pt(float32(pt.X), float32(pt.Y))
		q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
			Buttons: pointer.ButtonPrimary, PointerID: 8, Source: pointer.Mouse})
		frame()
		q.Queue(pointer.Event{Kind: pointer.Release, Position: pos,
			PointerID: 8, Source: pointer.Mouse})
		frame()
	}
	u.modePickOpen = true
	frame()
	frame()
	if u.effortIndex() != 3 {
		t.Fatalf("当前强度下标 = %d, want 3（high）", u.effortIndex())
	}

	press(u.effortTrackWin.Min.Add(image.Pt(1, u.effortTrackWin.Dy()/2)))
	if len(eff.got) != 1 || eff.got[0] != "minimal" {
		t.Fatalf("点左端 = %v, want [minimal]", eff.got)
	}

	// 恢复默认：重新开面板（上次点选已收起），点卡底右端。
	u.modePickOpen = true
	frame()
	frame()
	if u.knobCardWin.Empty() {
		t.Fatal("面板卡没摆出来")
	}
	press(image.Pt(u.knobCardWin.Max.X-30, u.knobCardWin.Max.Y-25))
	if len(eff.got) != 2 || eff.got[1] != "" {
		t.Fatalf("恢复默认 = %v, want [..., \"\"]", eff.got)
	}
}

// TestKnobOutsideCloses 卡外的按下 = 收起（面板是模态感的小卡，点别处还不消失
// 会挡住输入框）。
func TestKnobOutsideCloses(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B"} }
	q := new(input.Router)
	u.modePickOpen = true
	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	frame()
	frame()
	if u.knobCardWin.Empty() {
		t.Fatal("面板卡没摆出来")
	}
	pos := f32.Pt(4, 4) // 窗左上角：远离卡与 chip
	q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 9, Source: pointer.Mouse})
	frame()
	if u.modePickOpen {
		t.Fatal("点卡外应收起面板")
	}
}

// TestKnobHiddenInConfirm 确认态胶囊换成原因编辑器，不摆 chip、不弹面板。
func TestKnobHiddenInConfirm(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.m.confirm = &pendingConfirm{}
	u.toggleModePick()
	if u.modePickOpen {
		t.Fatal("确认态不该弹旋钮面板")
	}
}

// TestKnobNarrowChipStillCloses 极窄窗（420×240）上面板高过可用空间，会压住 chip 自己。
// 这时点 chip 位置仍要能收起——否则面板没有出口（卡外区域被挤成零高）。
func TestKnobNarrowChipStillCloses(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "C", Effort: "high", Level: "strict"} }
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtxSize(q.Source(), winMinWidth, winMinHeight)
		u.layout(gtx)
		q.Frame(ops)
	}
	frame()
	frame()
	chip := u.modeChipWin
	if chip.Empty() {
		t.Fatal("折叠态没摆出 chip")
	}
	u.modePickOpen = true
	frame()
	frame()
	if u.knobCardWin.Empty() {
		t.Fatal("面板卡没摆出来")
	}
	if u.knobCardWin.Max.Y < chip.Min.Y {
		t.Skip("这一档窗高面板没有压住 chip，不在本条约束的范围内")
	}
	pos := f32.Pt(float32(chip.Min.X+chip.Dx()/2), float32(chip.Min.Y+chip.Dy()/2))
	q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 21, Source: pointer.Mouse})
	frame()
	q.Queue(pointer.Event{Kind: pointer.Release, Position: pos,
		PointerID: 21, Source: pointer.Mouse})
	frame()
	if u.modePickOpen {
		t.Fatal("点被面板盖住的 chip 没能收起面板：面板失去了出口")
	}
}

// TestKnobBarLen 条长 = 档位在满档里的比例；末档正好满，未设（-1）为 0——只剩底轨，
// 与最低档那一小截区分开。这是 chip 的读数规则，改动会让三条读错档。
func TestKnobBarLen(t *testing.T) {
	t.Parallel()
	const max = 16
	for _, tc := range []struct {
		name       string
		idx, count int
		want       int
	}{
		{"模式最低档 1/3", 0, 3, 5},
		{"模式中档 2/3", 1, 3, 11},
		{"模式满档 3/3", 2, 3, 16},
		{"强度最低档 1/4", 0, 4, 4},
		{"强度第二档 2/4", 1, 4, 8},
		{"强度满档 4/4", 3, 4, 16},
		{"强度未设", -1, 4, 0},
		{"权限最低档 1/4", 0, 4, 4},
	} {
		if got := knobBarLen(tc.idx, tc.count, max); got != tc.want {
			t.Errorf("%s: len(%d/%d) = %d, want %d", tc.name, tc.idx+1, tc.count, got, tc.want)
		}
	}
	// 越界不 panic：档位读数异常时宁可画 0 长度，也不越出 chip 面。
	if got := knobBarLen(9, 4, max); got != max {
		t.Errorf("超范围下标应夹到满档，得 %d", got)
	}
	if got := knobBarLen(0, 0, max); got != 0 {
		t.Errorf("档数为 0 应得 0，得 %d", got)
	}
}

// TestKnobChipIsWide chip 比标准方 chip 宽 4dp（26×22）：三行横条要横向长度可比，
// 22×22 里最长的条只剩 12dp，三档的差别读不出来。
func TestKnobChipIsWide(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: "medium", Level: "strict"} }
	gtx, _ := frameGtx(input.Source{})
	u.layout(gtx)
	u.layout(gtx)
	if u.modeChipWin.Empty() {
		t.Fatal("折叠态没摆出 chip")
	}
	if u.modeChipWin.Dx()*22 != u.modeChipWin.Dy()*26 {
		t.Fatalf("chip 应为 26×22，实得 %v", u.modeChipWin)
	}
}

// TestKnobPickPermByTrack 面板里点权限档（D376）：普通档直接走热路径报给装配根；
// 最高档不直接改——弹确认卡（D375），换了入口不免确认，取消则档位不动。
func TestKnobPickPermByTrack(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	perms := &fakeLevelSwitcher{}
	u.opts.Perms = perms
	u.opts.Status = func() Status { return Status{ModeEnabled: true, Mode: "B", Effort: "medium", Level: "read-only"} }
	q := new(input.Router)
	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	press := func(pt image.Point) {
		pos := f32.Pt(float32(pt.X), float32(pt.Y))
		q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
			Buttons: pointer.ButtonPrimary, PointerID: 12, Source: pointer.Mouse})
		frame()
		q.Queue(pointer.Event{Kind: pointer.Release, Position: pos,
			PointerID: 12, Source: pointer.Mouse})
		frame()
	}
	midY := func(track image.Rectangle) int { return track.Min.Y + track.Dy()/2 }

	u.modePickOpen = true
	frame()
	frame()
	if u.permTrackWin.Empty() {
		t.Fatal("权限刻度带没摆出来（面板要有第三段）")
	}

	// 第三档 permissive：直接改，面板收起。
	press(image.Pt(u.permTrackWin.Min.X+u.permTrackWin.Dx()*2/3, midY(u.permTrackWin)))
	if len(perms.levels) != 1 || perms.levels[0] != "permissive" {
		t.Fatalf("点权限第三档 = %v, want [permissive]", perms.levels)
	}
	if u.modePickOpen {
		t.Fatal("选完应收起面板")
	}

	// 最右档 full-access：弹确认卡，确认前不改档。
	u.modePickOpen = true
	frame()
	frame()
	press(image.Pt(u.permTrackWin.Max.X-1, midY(u.permTrackWin)))
	if !u.risk.open {
		t.Fatal("进 full-access 要弹确认卡（换入口不免确认）")
	}
	if len(perms.levels) != 1 {
		t.Fatalf("确认前不该改档：%v", perms.levels)
	}
	u.risk.close() // 取消
	if len(perms.levels) != 1 {
		t.Fatalf("取消后档位不该变：%v", perms.levels)
	}
}
