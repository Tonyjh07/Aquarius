package uigui

// history_usage_shot_test.go 用量视图离屏出图（人眼验收用）：确认三段分节、金额列不压名字、
// 明细行不折行、脚注不被行表挤掉。
//
// 与 showcase_test.go 同一套：默认跳过，设了 AQ_SHOT=<输出目录> 才跑。
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestUsageShot

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestUsageShot 出四张：常规宽浅色、深色、窄窗、只有本会话（分项为空）。
func TestUsageShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotUsageView(t, filepath.Join(dir, "usage-light.png"), 720, 560, false, usageFixture())
	shotUsageView(t, filepath.Join(dir, "usage-dark.png"), 720, 560, true, usageFixture())
	shotUsageView(t, filepath.Join(dir, "usage-narrow.png"), 520, 380, false, usageFixture())
	shotUsageView(t, filepath.Join(dir, "usage-empty.png"), 720, 560, false,
		port.UsageSnapshot{MonthLabel: "2026-12"})
}

// shotUsageView 一帧整窗出图（历史窗 + 右栏换成账目）。
func shotUsageView(t *testing.T, path string, w, h int, dark bool, snap port.UsageSnapshot) {
	t.Helper()
	u, st, q := newUsageHistUI(&fakeUsage{snap: snap})
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	st.usage.on = true
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && !st.usage.have {
		histFrameFor(q, u, st)
		time.Sleep(2 * time.Millisecond)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	historyFrame(gtx, u.th, u, st)
	q.Frame(ops)

	win, err := headless.NewWindow(w, h)
	if err != nil {
		t.Fatalf("headless window: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("png: %v", err)
	}
}
