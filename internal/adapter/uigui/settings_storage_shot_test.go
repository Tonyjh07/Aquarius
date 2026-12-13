package uigui

// settings_storage_shot_test.go 「存储」页离屏出图（人眼验收用）：确认三段层次（汇总 /
// 按会话 / 明细）、明细两行不挤、二次确认在屏时的样子。
//
// 与其它 shot 测试同一套：默认跳过，设了 AQ_SHOT=<输出目录> 才跑。
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestStorageShot

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
)

// TestStorageShot 出三张：浅色、深色、窄窗（并在屏上展开二次确认）。
func TestStorageShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotStoragePage(t, filepath.Join(dir, "storage-light.png"), 720, 620, false)
	shotStoragePage(t, filepath.Join(dir, "storage-dark.png"), 720, 620, true)
	shotStoragePage(t, filepath.Join(dir, "storage-narrow.png"), 520, 460, false)
}

// shotStoragePage 一行扫描结果铺好后整窗出图（confirm=true 时确认块也在屏上）。
func shotStoragePage(t *testing.T, path string, w, h int, dark bool) {
	t.Helper()
	st := newStorageFixture()
	st.usage.HeldFiles, st.usage.HeldBytes = 1, 50
	st.usage.Truncated = true
	u, f := storageUI(t, st)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	waitScan(t, u, f)
	f.stor.clean.Click() // 展开二次确认：这张图要能看清「删几个、释放多少」
	// 滚到底：动作行、二次确认块与状态行都在明细之后。
	for i := 0; i < 60; i++ {
		f.pages[pageStorage].ScrollBy(120)
	}
	storageFrame(t, u, f)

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
