package uigui

// modepick_test.go 工作档位 chip 与三档列表（MODE-2）：几何、整帧不崩、选档落到实处。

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

// TestModePickRects 列表几何：贴在 chip 上方、左缘对齐 chip，三行互不重叠且都在卡内；
// 窗顶放不下时整体下移。
func TestModePickRects(t *testing.T) {
	t.Parallel()
	gtx, _ := frameGtxSize(input.Source{}, winWidthDp, winHeightDp)
	chip := image.Rect(160, 400, 182, 422)
	card, rows := modePickRects(gtx, chip, -400)

	if len(rows) != len(modeTiers) {
		t.Fatalf("行数 = %d, want %d", len(rows), len(modeTiers))
	}
	if card.Max.Y > chip.Min.Y {
		t.Fatalf("卡应在 chip 上沿之上：card=%v chip=%v", card, chip)
	}
	if card.Min.X != chip.Min.X {
		t.Fatalf("卡左缘应对齐 chip 左缘：card.Min.X=%d chip.Min.X=%d", card.Min.X, chip.Min.X)
	}
	if card.Min.Y < -400 || card.Max.Y > winHeightDp {
		t.Fatalf("卡出窗：%v（窗高 %d）", card, winHeightDp)
	}
	for i, r := range rows {
		if !r.In(card) {
			t.Fatalf("第 %d 行不在卡内：row=%v card=%v", i, r, card)
		}
		if i > 0 && r.Min.Y < rows[i-1].Max.Y {
			t.Fatalf("第 %d 行与上一行重叠：%v / %v", i, rows[i-1], r)
		}
	}

	// 窗顶放不下：卡整体下移，首行仍在卡内。
	card2, rows2 := modePickRects(gtx, image.Rect(160, 20, 182, 42), -60)
	if card2.Min.Y < -60 {
		t.Fatalf("夹取后卡仍在窗外：%v", card2)
	}
	if !rows2[0].In(card2) {
		t.Fatalf("夹取后首行在卡外：row=%v card=%v", rows2[0], card2)
	}
}

// TestModeChipInPill 整帧布局后 chip 有窗口系矩形，且落在窗口内、在胶囊左端。
func TestModeChipInPill(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.opts.Status = func() Status { return Status{Mode: "C"} }
	gtx, ops := frameGtx(input.Source{})
	u.layout(gtx)
	q := new(input.Router)
	_ = q
	u.layout(gtx)
	_ = ops
	if u.modeChipWin.Empty() {
		t.Fatal("折叠态没摆出 chip")
	}
	if !u.modeChipWin.In(image.Rect(0, 0, winWidthDp, winHeightDp)) {
		t.Fatalf("chip 出窗：%v", u.modeChipWin)
	}
	if u.currentMode() != "C" {
		t.Fatalf("当前档 = %q, want C（快照值）", u.currentMode())
	}
}

// TestModePickSelects 点中一行 → 走热路径且只报一次；点卡外收起。
func TestModePickSelects(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	modes := &fakeModes{}
	u.opts.Modes = modes
	u.opts.Status = func() Status { return Status{Mode: "B"} }
	q := new(input.Router)
	u.modePickOpen = true

	frame := func() {
		gtx, ops := frameGtx(q.Source())
		u.layout(gtx)
		q.Frame(ops)
	}
	frame()
	frame() // 第二帧行控件才摆好（与 levelpick 帧测试同规则）
	if len(u.modeRows) != len(modeTiers) {
		t.Fatalf("列表行数 = %d, want %d", len(u.modeRows), len(modeTiers))
	}

	target := u.modeRows[2]
	pos := f32.Pt(float32(target.Min.X+4), float32(target.Min.Y+target.Dy()/2))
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
		t.Fatal("选完应收起列表")
	}
}

// TestModePickClosesOnOutside 卡外的按下 = 收起（列表是模态感的小卡，点别处还不消失
// 会挡住输入框）。
func TestModePickClosesOnOutside(t *testing.T) {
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
	if u.modeCardWin.Empty() {
		t.Fatal("列表卡没摆出来")
	}
	pos := f32.Pt(4, 4) // 窗左上角：远离卡与 chip
	q.Queue(pointer.Event{Kind: pointer.Press, Position: pos,
		Buttons: pointer.ButtonPrimary, PointerID: 9, Source: pointer.Mouse})
	frame()
	if u.modePickOpen {
		t.Fatal("点卡外应收起列表")
	}
}

// TestToggleModePickHiddenInConfirm 确认态胶囊换成原因编辑器，不摆 chip、不弹列表。
func TestToggleModePickHiddenInConfirm(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.m.confirm = &pendingConfirm{}
	u.toggleModePick()
	if u.modePickOpen {
		t.Fatal("确认态不该弹档位列表")
	}
}
