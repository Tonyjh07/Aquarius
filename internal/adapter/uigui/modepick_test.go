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
	lay := knobPanelLayout(gtx, chip, -400, winWidthDp)

	if lay.card.Max.Y > chip.Min.Y {
		t.Fatalf("卡应在 chip 上沿之上：card=%v chip=%v", lay.card, chip)
	}
	if lay.card.Min.X != chip.Min.X {
		t.Fatalf("卡左缘应对齐 chip：card.Min.X=%d chip.Min.X=%d", lay.card.Min.X, chip.Min.X)
	}
	if lay.card.Min.Y < -400 || lay.card.Max.Y > winHeightDp {
		t.Fatalf("卡出窗：%v（窗高 %d）", lay.card, winHeightDp)
	}
	for _, s := range []knobSection{lay.mode, lay.effort} {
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
	if lay.mode.label.Max.Y > lay.effort.title.Min.Y {
		t.Fatalf("两段重叠：mode.label=%v effort.title=%v", lay.mode.label, lay.effort.title)
	}
	if lay.foot.Min.Y < lay.effort.label.Max.Y || lay.foot.Max.Y > lay.card.Max.Y {
		t.Fatalf("卡底越界：foot=%v card=%v", lay.foot, lay.card)
	}
	if !lay.foot.In(lay.card) {
		t.Fatalf("卡底不在卡内：%v", lay.foot)
	}

	// 窗顶放不下：卡整体下移，首段仍在卡内。
	lay2 := knobPanelLayout(gtx, image.Rect(160, 20, 182, 42), -60, winWidthDp)
	if lay2.card.Min.Y < -60 {
		t.Fatalf("夹取后卡仍在窗外：%v", lay2.card)
	}
	if !lay2.mode.title.In(lay2.card) {
		t.Fatalf("夹取后首段在卡外：%v", lay2.mode.title)
	}
}

// TestKnobChipInPill 整帧布局后 chip 有窗口系矩形，且落在窗口内。
func TestKnobChipInPill(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Status = func() Status { return Status{Mode: "C"} }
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

// TestKnobPickModeByTrack 点工作模式刻度带右端 → 选 C、收起，只报一次。
func TestKnobPickModeByTrack(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	modes := &fakeModes{}
	u.opts.Modes = modes
	u.opts.Status = func() Status { return Status{Mode: "B", Effort: "high"} }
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
	u.opts.Status = func() Status { return Status{Mode: "B", Effort: effort} }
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
	u.opts.Status = func() Status { return Status{Mode: "B"} }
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
