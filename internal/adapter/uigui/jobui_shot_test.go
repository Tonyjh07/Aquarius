package uigui

// jobui_shot_test.go 任务输出与等待条离屏出图（TASKUI 目视验收）：工具卡实时/终态输出、
// 日志缺失回退、主窗等待条（浅色/深色/窄窗）、面板「定位」钮与缓存日志块。
//
// 默认跳过，设了 AQ_SHOT=<输出目录> 才跑：
//
//	AQ_SHOT=C:/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestTaskUIShot

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestTaskUIShot 出七张：运行中工具卡、终态带「查看全文」、日志清理回退、浅/深/窄窗
// 等待条、面板定位钮与缓存日志块。
func TestTaskUIShot(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shotTaskCardRunning(t, filepath.Join(dir, "task-card-running.png"), false)
	shotTaskCardRunning(t, filepath.Join(dir, "task-card-running-dark.png"), true)
	shotTaskCardDone(t, filepath.Join(dir, "task-card-done.png"))
	shotTaskCardFallback(t, filepath.Join(dir, "task-card-fallback.png"))
	shotTaskWaitBand(t, filepath.Join(dir, "task-waitband-light.png"), false, 608, 520)
	shotTaskWaitBand(t, filepath.Join(dir, "task-waitband-dark.png"), true, 608, 520)
	shotTaskWaitBand(t, filepath.Join(dir, "task-waitband-narrow.png"), false, 440, 520)
	shotTaskPanelLocate(t, filepath.Join(dir, "task-panel-locate.png"))
}

// shotUI 出图用界面：浅/深主题 + 假任务面板。
func shotUI(dark bool) *UI {
	u := newFrameUI()
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.followTail = false
	u.opts.Jobs = &fakeJobPanel{}
	return u
}

// shotAddTool 追加一块工具卡并返回块序。
func shotAddTool(u *UI, callID, name, args, jobID string, done, ok bool, result string) int {
	bi := len(u.m.blocks)
	u.m.blocks = append(u.m.blocks, block{kind: blockTool, chip: &toolChip{
		id: tool.CallID(callID), name: name, args: args, jobID: port.JobID(jobID),
		done: done, ok: ok, result: result,
	}})
	return bi
}

// shotSeedOut 写入一份已就绪的任务输出状态（不再触发轮询）；正文走与实时路径同一套
// 清洗（去命令头、退出标记、展开制表符）。
func shotSeedOut(u *UI, id port.JobID, j port.Job, text string, trunc, missing bool) {
	if !missing {
		text = jobOutBody(text, j)
	}
	st := u.jobOutGet(id)
	st.hasJob, st.job, st.text, st.trunc, st.missing = true, j, text, trunc, missing
	st.exited, st.terminal = true, true
}

// shotRender 跑几帧后把最后一帧离屏出图。
func shotRender(t *testing.T, u *UI, path string, w, h int) {
	t.Helper()
	q := new(input.Router)
	for i := 0; i < 3; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
		if i == 2 {
			win, err := headless.NewWindow(w, h)
			if err != nil {
				t.Fatalf("headless window: %v", err)
			}
			if err := win.Frame(ops); err != nil {
				win.Release()
				t.Fatalf("frame: %v", err)
			}
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			if err := win.Screenshot(img); err != nil {
				win.Release()
				t.Fatalf("screenshot: %v", err)
			}
			win.Release()
			f, err := os.Create(path)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if err := png.Encode(f, img); err != nil {
				f.Close()
				t.Fatalf("png: %v", err)
			}
			f.Close()
		}
	}
}

// shotLongOutput 构造 25 行带缩进的输出正文（超过预览高度，应出「查看全文」）。
func shotLongOutput() string {
	lines := []string{
		"→ internal/app",
		"TestAgentRun ................ ok (0.31s)",
		"TestTurnBufferCommit ........ ok (0.08s)",
		"TestJobWatchInject .......... ok (0.44s)",
		"TestWatchLimitDetach ........ ok (0.02s)",
		"ok  	github.com/Tonyjh07/Aquarius/internal/app	1.702s",
	}
	var b strings.Builder
	for i := 0; i < 6; i++ {
		b.WriteString(lines[i%len(lines)])
		b.WriteByte('\n')
	}
	for i := 0; i < 19; i++ {
		b.WriteString("ok  	internal/pkg/pkg" + string(rune('a'+i%26)) + "	0.12s")
		b.WriteByte('\n')
	}
	b.WriteString("FAIL	internal/adapter/uigui	3.115s")
	return b.String()
}

// shotTaskCardRunning 运行中的任务工具卡：状态行（实时）+ 长输出末尾 + 「查看全文」+
// 头部「转后台 / 停止」钮。
func shotTaskCardRunning(t *testing.T, path string, dark bool) {
	u := shotUI(dark)
	now := time.Now()
	u.m.add(blockUser, "把测试跑一遍，顺便看看后台还有什么在跑。")
	u.m.add(blockAssistant, "已经在后台跑着了，展开工具卡能看到实时输出。")
	bi := shotAddTool(u, "c1", "job_run", `{"command":"go test ./...","background":true}`, "j1", false, false, "")
	u.chipOpen = map[int]bool{bi: true}
	job := port.Job{
		ID: "j1", Spec: port.JobSpec{Command: "go", Args: []string{"test", "./..."}},
		Status: port.JobRunning, PID: 38214, StartedAt: now.Add(-42 * time.Second),
	}
	shotSeedOut(u, "j1", job, shotLongOutput(), false, false)
	shotRender(t, u, path, 608, 760)
}

// shotTaskCardDone 终态工具卡：完成状态行 + 截断标记 + 「查看全文」钮（缓存行数不多）。
func shotTaskCardDone(t *testing.T, path string) {
	u := shotUI(false)
	now := time.Now()
	u.m.add(blockUser, "跑完把最后几行贴给我。")
	u.m.add(blockAssistant, "跑完了，失败的用例在工具卡里。")
	bi := shotAddTool(u, "c2", "job_wait", `{"id":"j2","wait_sec":30}`, "j2", true, true, "job j2 status=failed exit=1")
	u.chipOpen = map[int]bool{bi: true}
	job := port.Job{
		ID: "j2", Spec: port.JobSpec{Command: "go", Args: []string{"test", "./..."}},
		Status: port.JobFailed, ExitCode: 1, PID: 38290,
		StartedAt: now.Add(-95 * time.Second), EndedAt: now.Add(-52 * time.Second),
	}
	text := "--- FAIL: TestTaskWaitBand (0.02s)\n" +
		"    waitband_test.go:92: 等待条行数超出两行时应折成「还有 N 个等待任务」\n" +
		"FAIL\tinternal/adapter/uigui\t3.115s\n" +
		"exit status 1"
	shotSeedOut(u, "j2", job, text, true, false)
	shotRender(t, u, path, 608, 560)
}

// shotTaskCardFallback 日志已清理：回退到已保存的完成报告并明说来源。
func shotTaskCardFallback(t *testing.T, path string) {
	u := shotUI(false)
	u.m.add(blockUser, "昨天那个构建怎么样了？")
	u.m.add(blockAssistant, "记录还在聊天里，展开工具卡就能看到当时保存的结果。")
	bi := shotAddTool(u, "c3", "job_run", `{"command":"go build ./...","background":true}`, "j3", true, true, "job j3 status=done")
	u.chipOpen = map[int]bool{bi: true}
	u.m.noteJobReport("job:j3", "任务 j3 已完成（退出码 0，耗时 12s）。\n日志尾部：\nok  internal/app 0.31s\nok  internal/domain/conversation 0.08s\nbuild ok")
	shotSeedOut(u, "j3", port.Job{ID: "j3", Status: port.JobDone}, "", false, true)
	shotRender(t, u, path, 608, 460)
}

// shotTaskWaitBandBase 三条等待（两行 + 更多行），其中 j2 已转后台；j3 命令很长。
func shotTaskWaitBandBase(t *testing.T, dark bool) *UI {
	u := shotUI(dark)
	now := time.Now()
	j := &fakeJobPanel{jobs: []port.Job{
		{ID: "j1", Spec: port.JobSpec{Command: "go", Args: []string{"test", "./internal/...", "-run", "TestTask(Output|WaitBand)Shot", "-count=1", "-v"}}, Status: port.JobRunning, PID: 38214, StartedAt: now.Add(-42 * time.Second)},
		{ID: "j2", Spec: port.JobSpec{Command: "pnpm", Args: []string{"build", "--mode", "production"}}, Status: port.JobRunning, PID: 38290, StartedAt: now.Add(-18 * time.Second), Detached: true},
		{ID: "j3", Spec: port.JobSpec{Command: "pwsh", Args: []string{"-c", "Get-ChildItem -Recurse | Select-String TODO | Measure-Object"}}, Status: port.JobRunning, PID: 38301, StartedAt: now.Add(-7 * time.Second)},
	}}
	u.opts.Jobs = j
	u.m.focusSession = "s1"
	u.m.add(blockUser, "同时跑测试、构建和扫描，哪个先完先告诉我。")
	u.m.add(blockAssistant, "三个都在跑，正在等测试结果；等待条上可以随时转后台或停止。")
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "w1", job: j.jobs[0], waiting: true})
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "w2", job: j.jobs[1], waiting: true})
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "w3", job: j.jobs[2], waiting: true})
	return u
}

// shotTaskWaitBand 出等待条整窗图（浅/深/窄窗）。
func shotTaskWaitBand(t *testing.T, path string, dark bool, w, h int) {
	shotRender(t, shotTaskWaitBandBase(t, dark), path, w, h)
}

// shotTaskPanelLocate 面板行带「定位」钮，展开项用跟随器缓存日志。
func shotTaskPanelLocate(t *testing.T, path string) {
	u := shotUI(false)
	j := u.opts.Jobs.(*fakeJobPanel)
	now := time.Now()
	j.jobs = []port.Job{
		{ID: "j1", Spec: port.JobSpec{Command: "go", Args: []string{"test", "./..."}}, Status: port.JobRunning, PID: 38214, StartedAt: now.Add(-95 * time.Second)},
		{ID: "j2", Spec: port.JobSpec{Command: "go", Args: []string{"build", "./..."}}, Status: port.JobDone, PID: 38290, StartedAt: now.Add(-8 * time.Minute), EndedAt: now.Add(-7 * time.Minute)},
	}
	shotAddTool(u, "c1", "job_run", `{"command":"go test ./...","background":true}`, "j1", false, false, "")
	shotAddTool(u, "c2", "job_run", `{"command":"go build ./..."}`, "j2", true, true, "ok")
	shotSeedOut(u, "j1", j.jobs[0], "ok  internal/app\t1.702s\nok  internal/domain/conversation\t0.902s\nFAIL internal/adapter/uigui\t3.115s", false, false)
	u.jpanel.jobs = j.jobs
	u.jpanel.open = true
	u.jpanel.sel = "j:j1"
	u.jpanel.logFor = "j:j1"
	u.jpanel.loaded = true
	u.jpanel.at = now
	shotRender(t, u, path, 608, 520)
}
