package uigui

// settings_session_shot_test.go 「本会话」页离屏出图（人眼验收用）：确认七项一屏排得下、
// 分段不挤、来源说明与控件对齐、部署上限那两句在屏上不突兀。
//
// 与其它 shot 测试同一套：默认跳过，设了 AQ_SHOT=<输出目录> 才跑。
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestSessionShot

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
)

// TestSessionShot 出三张：浅色、深色、窄窗（窄窗用来确认分段与来源说明不会互相挤压）。
func TestSessionShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotSessionPage(t, filepath.Join(dir, "session-light.png"), 720, 620, false)
	shotSessionPage(t, filepath.Join(dir, "session-dark.png"), 720, 620, true)
	shotSessionPage(t, filepath.Join(dir, "session-narrow.png"), 520, 460, false)
}

// shotSessionPage 一屏七项铺好后整窗出图（含一条反馈行与上限说明）。
func shotSessionPage(t *testing.T, path string, w, h int, dark bool) {
	t.Helper()
	view := wiredSessionView()
	view.MaxCtx, view.MaxCtxHint = "", "跟随默认 · 现为 32000"
	view.Threshold = "0.7"
	admin := &fakeSessionAdmin{view: view}
	f, u := newSessionForm(t, admin)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	f.page = pageSession
	f.sess.status, f.sess.err = "已在本会话生效", false
	f.refreshSessionSnapshot()

	src := new(input.Router).Source()
	gtx, ops := frameGtxSize(src, w, h)
	settingsFrame(gtx, testTheme(), u, f)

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
	out, err := os.Create(path)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer out.Close()
	if err := png.Encode(out, img); err != nil {
		t.Fatalf("png: %v", err)
	}
}
