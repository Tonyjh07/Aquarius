package uigui

// halo_shot_test.go 视觉走查出图（默认跳过，设 AQ_SHOT=<目录> 才跑）：
//   - 悬浮球三态光环收紧后的实际帧（浅/深底、待确认/运行中），球周边 2x 裁图；
//   - 待确认折叠条展开时长问句全文折行（确认条 + 输入栏确认态一帧）。
//
//	AQ_SHOT=<目录> go test ./internal/adapter/uigui -run "TestHaloShot|TestConfirmStripShot"

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestHaloShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		dark bool
		st   activityState
	}{
		{"halo-pending-light.png", false, activityPending},
		{"halo-pending-dark.png", true, activityPending},
		{"halo-running-light.png", false, activityRunning},
		{"halo-running-dark.png", true, activityRunning},
		{"halo-unread-light.png", false, activityUnread},
	} {
		shotCollapsedHalo(t, filepath.Join(dir, tc.name), tc.dark, tc.st)
	}
}

// shotCollapsedHalo 收起态整窗帧（2x）→ 合成位图 → 球周边裁图 → 2x 最近邻放大。
func shotCollapsedHalo(t *testing.T, path string, dark bool, st activityState) {
	t.Helper()
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.collapsed = true
	setBallActivity(u, st)
	const scale = 2
	wpx, hpx := winWidthDp*scale, winHeightDp*scale
	var q input.Router
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(image.Pt(wpx, hpx)),
		Source:      q.Source(),
		Now:         time.Now(),
	}
	u.inFadePass = true
	u.layout(gtx)
	u.inFadePass = false
	q.Frame(ops)
	win, err := headless.NewWindow(wpx, hpx)
	if err != nil {
		t.Fatalf("headless: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, wpx, hpx))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	out := make([]byte, wpx*hpx*4)
	fadeFrame(img, u.shapes,
		fadeBands{top: u.bandTop, bottom: u.bandBottom, lowTop: u.bandLowTop, lowEnd: u.bandLowEnd},
		u.frameMetric, out, image.Pt(wpx, hpx))
	ball := ballRect(image.Pt(wpx, hpx), gtx.Dp)
	pad := 12 * scale // dp
	crop := image.Rect(ball.Min.X-pad, ball.Min.Y-pad, ball.Max.X+pad, ball.Max.Y+pad)
	bg := color.NRGBA{0xE8, 0xED, 0xF2, 0xFF}
	if dark {
		bg = color.NRGBA{0x20, 0x22, 0x26, 0xFF}
	}
	const zoom = 2
	dst := image.NewRGBA(image.Rect(0, 0, crop.Dx()*zoom, crop.Dy()*zoom))
	for y := 0; y < crop.Dy(); y++ {
		for x := 0; x < crop.Dx(); x++ {
			sx, sy := crop.Min.X+x, crop.Min.Y+y
			oi := (sy*wpx + sx) * 4
			a := float64(out[oi+3]) / 255
			r := uint8(float64(out[oi+2]) + float64(bg.R)*(1-a))
			g := uint8(float64(out[oi+1]) + float64(bg.G)*(1-a))
			b := uint8(float64(out[oi+0]) + float64(bg.B)*(1-a))
			for dy := 0; dy < zoom; dy++ {
				for dx := 0; dx < zoom; dx++ {
					di := dst.PixOffset(x*zoom+dx, y*zoom+dy)
					dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = r, g, b, 255
				}
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, dst); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmStripShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	u := newFrameUI()
	u.wins = newWinHost(nil)
	u.applyTheme("light")
	prompt := i18n.T("session.combo.always_ask_unattended")
	u.m.add(blockUser, "切换权限档看看待确认文字是否完整")
	u.m.blocks = append(u.m.blocks, block{
		kind: blockAssistant, part: -1,
		text: "同时启用「总是询问」(always-ask) 与无人值守后，所有需要批准的调用都会当场拒绝。",
	})
	u.m.blocks = append(u.m.blocks, block{
		kind: blockConfirm, part: -1,
		confirms: []confirmEntry{{q: prompt}},
	})
	u.m.confirm = &pendingConfirm{
		prompt: prompt,
		req:    port.ConfirmRequest{Prompt: prompt},
		bi:     2, ci: 0,
	}
	const scale = 2
	wpx, hpx := 640*scale, 300*scale
	var q input.Router
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Metric:      unit.Metric{PxPerDp: scale, PxPerSp: scale},
		Constraints: layout.Exact(image.Pt(wpx, hpx)),
		Source:      q.Source(),
		Now:         time.Now(),
	}
	for i := 0; i < 2; i++ {
		u.layout(gtx)
		q.Frame(ops)
	}
	win, err := headless.NewWindow(wpx, hpx)
	if err != nil {
		t.Fatalf("headless: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, wpx, hpx))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, "confirm-fulltext.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
