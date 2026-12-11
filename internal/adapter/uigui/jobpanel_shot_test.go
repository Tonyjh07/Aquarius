package uigui

// jobpanel_shot_test.go 任务面板离屏出图（人眼验收用）：确认入口 chip 不压状态 chip、
// 面板不越窗、行与「停止」不重叠、展开的日志块不溢出卡片。
//
// 与 showcase_test.go 同一套：默认跳过，设了 AQ_SHOT=<输出目录> 才跑。
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestJobPanelShot

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestJobPanelShot 出三张：展开的面板、收起后只剩入口、深色主题下的面板。
func TestJobPanelShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotJobPanel(t, filepath.Join(dir, "jobs-open.png"), false, true, true)
	shotJobPanel(t, filepath.Join(dir, "jobs-chip.png"), false, false, false)
	shotJobPanel(t, filepath.Join(dir, "jobs-dark.png"), true, true, true)
}

// shotJobPanel 一帧整窗出图。open 决定面板是否展开，withLog 决定是否展开一条日志。
func shotJobPanel(t *testing.T, path string, dark, open, withLog bool) {
	t.Helper()
	const w, h = 608, 460
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.followTail = false
	j := &fakeJobPanel{}
	u.opts.Jobs = j
	u.opts.DelegateRuns = &fakeDelegatePanel{}
	u.m.add(blockUser, "把测试跑一遍，顺便看看后台还有什么在跑。")
	u.m.add(blockAssistant, "已经在后台跑着了，右边状态行能看到条数与时长；点开能看每一条的日志尾部。")

	now := time.Now()
	u.jpanel.jobs = []port.Job{
		{ID: "j1", Spec: port.JobSpec{Command: "go", Args: []string{"test", "./internal/..."}},
			Status: port.JobRunning, PID: 38214, StartedAt: now.Add(-95 * time.Second)},
		{ID: "j2", Spec: port.JobSpec{Command: "pnpm", Args: []string{"build", "--mode", "production"}},
			Status: port.JobRunning, PID: 38290, StartedAt: now.Add(-12 * time.Second)},
		{ID: "j3", Spec: port.JobSpec{Command: "pwsh", Args: []string{"-c", "Get-ChildItem -Recurse"}},
			Status: port.JobFailed, PID: 38120, ExitCode: 1,
			StartedAt: now.Add(-6 * time.Minute), EndedAt: now.Add(-5 * time.Minute)},
		{ID: "j4", Spec: port.JobSpec{Command: "go", Args: []string{"vet", "./..."}},
			Status: port.JobDone, PID: 37988, StartedAt: now.Add(-9 * time.Minute), EndedAt: now.Add(-8 * time.Minute)},
	}
	u.jpanel.runs = []port.DelegateRunInfo{{
		ID: "d1", Agent: "codex", Task: "review the diff and list risky spots",
		State: "running", Started: now.Add(-3 * time.Minute),
	}}
	u.jpanel.loaded = true
	u.jpanel.at = now
	u.jpanel.open = open
	if withLog {
		u.jpanel.sel = "j:j1"
		u.jpanel.logFor = "j:j1"
		u.jpanel.logText = "$ go test ./internal/...\n" +
			"ok  	internal/app	2.418s\n" +
			"ok  	internal/domain/conversation	0.902s\n" +
			"--- FAIL: TestJobPanelShot (0.00s)\n" +
			"    jobpanel_shot_test.go:42: 这一行故意写长一些，看看日志块里的窄行会不会溢出卡片右缘\n" +
			"FAIL	internal/adapter/uigui	3.115s\n"
	}
	q := new(input.Router)
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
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
