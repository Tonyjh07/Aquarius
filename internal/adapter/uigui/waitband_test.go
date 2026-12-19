package uigui

// waitband_test.go 主窗等待条（TASKUI）：等待上报的增删、会话隔离与快照刷新、高度换算
// （最多两行 + 「还有 N 个」）、绘制与点击（转后台/不等待、停止、整行定位、更多开面板）。

import (
	"image"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// waitUI 带任务数据面的等待条测试界面（无窗、无事件循环）。
func waitUI(j *fakeJobPanel) *UI {
	u := newEditUI()
	u.inbox = make(chan uiMsg, 8)
	u.opts.Jobs = j
	u.frameSize = image.Pt(600, 460)
	return u
}

// waitJob 一条任务快照。
func waitJob(id string, st port.JobStatus, start time.Time) port.Job {
	return port.Job{ID: port.JobID(id), Spec: port.JobSpec{Command: "go", Args: []string{"test"}}, Status: st, StartedAt: start}
}

// TestApplyJobWaitEntriesSessionAndSnapshot 等待上报按调用 ID 记账、按焦点会话隔离、
// 按开始时间排序；用面板快照刷新任务态（脱附/终态）；结束上报删除条目并回收点击件。
func TestApplyJobWaitEntriesSessionAndSnapshot(t *testing.T) {
	t.Parallel()
	u := waitUI(&fakeJobPanel{})
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c1", job: waitJob("j1", port.JobRunning, t0.Add(2*time.Second)), waiting: true})
	u.applyJobWait(jobWaitMsg{session: "s2", callID: "c2", job: waitJob("j2", port.JobRunning, t0), waiting: true})
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "", waiting: true})    // 空调用 ID：忽略
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c9", waiting: false}) // 删除不存在的：无副作用
	if len(u.jobWait) != 2 {
		t.Fatalf("等待条目 = %d, want 2", len(u.jobWait))
	}
	// 焦点会话 s1：只看到 c1。
	u.m.focusSession = "s1"
	entries := u.waitEntries()
	if len(entries) != 1 || entries[0].callID != "c1" {
		t.Fatalf("s1 焦点 entries = %+v", entries)
	}
	// 无焦点会话：全部显示，按开始时间升序（j2 先于 j1）。
	u.m.focusSession = ""
	entries = u.waitEntries()
	if len(entries) != 2 || entries[0].job.ID != "j2" || entries[1].job.ID != "j1" {
		t.Fatalf("全部 entries 排序 = %+v", entries)
	}
	// 面板快照刷新任务态：j1 已转后台。
	u.jpanel.jobs = []port.Job{{ID: "j1", Status: port.JobRunning, Detached: true}}
	entries = u.waitEntries()
	if entries[1].job.ID != "j1" || !entries[1].job.Detached {
		t.Fatalf("快照未刷新任务态: %+v", entries[1].job)
	}
	// 等待结束：条目与点击件一起回收。
	u.waitCtlFor("c1")
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c1", waiting: false})
	_, still := u.jobWait["c1"]
	if len(u.jobWait) != 1 || still || u.waitCtls["c1"] != nil {
		t.Fatalf("结束后残留：entries=%d c1保留=%v ctl=%v", len(u.jobWait), still, u.waitCtls["c1"])
	}
	// 没有数据面：不显示任何条目（不凭空铺带）。
	u.opts.Jobs = nil
	if len(u.waitEntries()) != 0 || u.waitBandPx(testGtx()) != 0 {
		t.Fatal("没有任务数据面时不该有等待条")
	}
}

// TestWaitBandPx 高度：收起态/无等待 = 0；每行 waitRowDp + 底缝；超过两行折成
// 「还有 N 个」第三行。
func TestWaitBandPx(t *testing.T) {
	t.Parallel()
	u := waitUI(&fakeJobPanel{})
	gtx := testGtx()
	rowGap := gtx.Dp(waitRowDp) + gtx.Dp(waitGapDp)
	if got := u.waitBandPx(gtx); got != 0 {
		t.Fatalf("无等待时高 = %d, want 0", got)
	}
	for i := 0; i < 3; i++ {
		u.applyJobWait(jobWaitMsg{session: "s1", callID: tool.CallID("c" + string(rune('1'+i))), job: waitJob("j"+string(rune('1'+i)), port.JobRunning, time.Now()), waiting: true})
	}
	if got := u.waitBandPx(gtx); got != 3*gtx.Dp(waitRowDp)+gtx.Dp(waitGapDp) {
		t.Fatalf("3 条等待高 = %d, want 两行+更多行 = %d", got, 3*gtx.Dp(waitRowDp)+gtx.Dp(waitGapDp))
	}
	// 只剩一条：单行高。
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c2", waiting: false})
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c3", waiting: false})
	if got := u.waitBandPx(gtx); got != rowGap {
		t.Fatalf("单条等待高 = %d, want %d", got, rowGap)
	}
	// 收起态（球）：不占高。
	u.collapsed = true
	if got := u.waitBandPx(gtx); got != 0 {
		t.Fatalf("收起态高 = %d, want 0", got)
	}
}

// TestWaitBandRenders 等待条能真的画出帧来（行底板形状登记、超过两行画出「更多」行）。
func TestWaitBandRenders(t *testing.T) {
	t.Parallel()
	u := waitUI(&fakeJobPanel{})
	u.th = testTheme()
	now := time.Now()
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c1", job: waitJob("j1", port.JobRunning, now.Add(-3*time.Second)), waiting: true})
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c2", job: waitJob("j2", port.JobRunning, now.Add(-time.Second)), waiting: true})
	u.applyJobWait(jobWaitMsg{session: "s1", callID: "c3", job: waitJob("j3", port.JobRunning, now), waiting: true})
	u.shapes = u.shapes[:0]
	gtx := testGtx()
	u.waitBand(gtx, 600, 0)
	if len(u.shapes) != 2 {
		t.Fatalf("两行底板应登记 2 条形状，实际 %d", len(u.shapes))
	}
	// 收起态/空条目：什么都不画。
	u.shapes = u.shapes[:0]
	u.collapsed = true
	u.waitBand(gtx, 600, 0)
	if len(u.shapes) != 0 {
		t.Fatalf("收起态画了 %d 条形状", len(u.shapes))
	}
}

// TestWaitClicksActions 点击语义：转后台/不等待走 Detach、停止走 Kill、处理中重复点击
// 忽略；整行点击定位并展开对应工具卡（滚动到块偏移前三分之一屏）；「还有 N 个」开面板。
func TestWaitClicksActions(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{}
	u := waitUI(j)
	u.th = testTheme()
	u.transH = 120
	now := time.Now()
	u.m.blocks = []block{{kind: blockTool, chip: &toolChip{id: "c1", name: "job_run", jobID: "j1"}}}
	u.blockOff = []int{300}
	for i, id := range []string{"c1", "c2", "c3"} {
		u.applyJobWait(jobWaitMsg{session: "s1", callID: tool.CallID(id), job: waitJob("j"+string(rune('1'+i)), port.JobRunning, now), waiting: true})
	}
	gtx := testGtx()
	gtx.Now = now

	// 转后台：Detach 一次；处理中再点忽略。
	ctl1 := u.waitCtlFor("c1")
	ctl1.detach.Click()
	u.waitClicks(gtx)
	waitUntil(t, "转后台落地", func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return len(j.detached) == 1 && j.detached[0] == "j1"
	})
	ctl1.detach.Click()
	u.waitClicks(gtx)
	time.Sleep(30 * time.Millisecond)
	j.mu.Lock()
	nDetach := len(j.detached)
	j.mu.Unlock()
	if nDetach != 1 {
		t.Fatalf("处理中重复点击不该再发 Detach，实际 %d 次", nDetach)
	}

	// 停止：Kill。
	u.waitCtlFor("c2").stop.Click()
	u.waitClicks(gtx)
	waitUntil(t, "停止落地", func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return len(j.killed) == 1 && j.killed[0] == "j2"
	})

	// 整行点击：定位到对应工具卡并滚到块偏移 - transH/3。
	u.waitCtlFor("c1").row.Click()
	u.waitClicks(gtx)
	if !u.chipOpen[0] || u.scrollPx != 300-120/3 {
		t.Fatalf("定位后 open=%v scrollPx=%d, want true/%d", u.chipOpen[0], u.scrollPx, 300-120/3)
	}
	if u.followTail {
		t.Fatal("定位后应停止自动跟随底部")
	}

	// 「还有 1 个」：打开任务面板并置脏重取快照。
	u.waitMoreBtn.Click()
	u.waitClicks(gtx)
	if !u.jpanel.open || !u.jobsDirty.Load() {
		t.Fatalf("更多按钮后 open=%v dirty=%v", u.jpanel.open, u.jobsDirty.Load())
	}
}
