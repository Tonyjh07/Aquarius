package uigui

// jobpanel_test.go 后台任务面板（P4-6 JOBUI）：入口何时出现、行的排序与折叠、展开取日志
// 尾部、停止走的是哪一条面、以及这一整块能真的画出帧来。
//
// 这里的数据面都是替身：面板只认 JobsPanel / DelegatePanel 两个接口，替身能直接摆出
// 「三条在跑、两条已结束」这类组合，不必真起进程。

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeJobPanel 任务面板替身：内存表 + 记录 Kill 过谁 + 可注入的日志尾部。
type fakeJobPanel struct {
	mu       sync.Mutex
	jobs     []port.Job
	logs     string
	logErr   error
	killed   []port.JobID
	detached []port.JobID
	watches  int
}

func (f *fakeJobPanel) List(context.Context) ([]port.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.Job(nil), f.jobs...), nil
}

func (f *fakeJobPanel) Status(_ context.Context, id port.JobID) (port.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, j := range f.jobs {
		if j.ID == id {
			return j, nil
		}
	}
	return port.Job{}, errNotFound
}

func (f *fakeJobPanel) Logs(context.Context, port.JobID, int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logs, f.logErr
}

func (f *fakeJobPanel) Wait(ctx context.Context, _ port.JobID) (port.Job, error) {
	<-ctx.Done()
	return port.Job{}, ctx.Err()
}

func (f *fakeJobPanel) Kill(_ context.Context, id port.JobID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.killed = append(f.killed, id)
	return nil
}

func (f *fakeJobPanel) Detach(_ context.Context, id port.JobID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detached = append(f.detached, id)
	return nil
}

func (f *fakeJobPanel) Watch(chan<- struct{}) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.watches++
	return func() {}
}

// fakeDelegatePanel 委派面板替身（同样只记 Kill 过谁）。
type fakeDelegatePanel struct {
	mu     sync.Mutex
	runs   []port.DelegateRunInfo
	killed []port.DelegateID
}

func (f *fakeDelegatePanel) Runs(context.Context) ([]port.DelegateRunInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.DelegateRunInfo(nil), f.runs...), nil
}

func (f *fakeDelegatePanel) Kill(_ context.Context, id port.DelegateID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.killed = append(f.killed, id)
	return nil
}

func (f *fakeDelegatePanel) Watch(chan<- struct{}) func() { return func() {} }

// newJobUI 带任务面板的界面（无窗、无事件循环：只测面板自己的逻辑与绘制）。
func newJobUI(j *fakeJobPanel, d *fakeDelegatePanel) *UI {
	u := newEditUI()
	if j != nil {
		u.opts.Jobs = j
	}
	if d != nil {
		u.opts.DelegateRuns = d
	}
	u.frameSize = image.Pt(600, 460)
	return u
}

// runningJobAt 造一条在跑的任务：起始时刻相对给定 now 往前挪，便于断言时长。
func runningJobAt(now time.Time, id string, since time.Duration) port.Job {
	return port.Job{
		ID: port.JobID("j" + id), Spec: port.JobSpec{Command: "go", Args: []string{"test", "./..."}},
		Status: port.JobRunning, PID: 42, StartedAt: now.Add(-since),
	}
}

// runningJob 造一条在跑的任务（起始时刻相对当前时间往前挪）。
func runningJob(id string, since time.Duration) port.Job {
	return runningJobAt(time.Now(), id, since)
}

func doneJob(id string, since time.Duration, st port.JobStatus) port.Job {
	j := runningJob(id, since)
	j.Status = st
	j.ExitCode = 0
	j.EndedAt = time.Now()
	return j
}

// TestJobChipAbsentWhenIdle 没有活的时候入口不占位（状态行的高度判据也就不该被它撑起来）。
func TestJobChipAbsentWhenIdle(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, &fakeDelegatePanel{})
	if got := u.jobChipText(time.Now()); got != "" {
		t.Fatalf("无任务时入口文本 = %q, want 空串", got)
	}
}

// TestJobChipShowsCountAndOldest 有在跑的：条数 + 最久一条跑了多久。
func TestJobChipShowsCountAndOldest(t *testing.T) {
	t.Parallel()
	now := time.Now()
	j := &fakeJobPanel{}
	u := newJobUI(j, nil)
	j.jobs = []port.Job{runningJobAt(now, "a", 65*time.Second), runningJobAt(now, "b", 5*time.Second)}
	u.jpanel.jobs = j.jobs
	got := u.jobChipText(now)
	if !strings.Contains(got, "2") || !strings.Contains(got, "1:05") {
		t.Fatalf("入口文本 = %q, want 含条数 2 与最久时长 1:05", got)
	}
}

// TestJobChipIdleOnlyWhileOpen 全跑完了、面板还开着 → 给总数（面板需要一个锚点）；
// 面板收起 → 入口消失。
func TestJobChipIdleOnlyWhileOpen(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	u.jpanel.jobs = []port.Job{doneJob("a", time.Minute, port.JobDone)}
	if got := u.jobChipText(time.Now()); got != "" {
		t.Fatalf("收起态无在跑任务时入口 = %q, want 空串", got)
	}
	u.jpanel.open = true
	if got := u.jobChipText(time.Now()); !strings.Contains(got, "1") {
		t.Fatalf("面板开着时入口 = %q, want 含总数 1", got)
	}
}

// TestJobElapsedFormat 时长形态：分:秒，过小时进位。
func TestJobElapsedFormat(t *testing.T) {
	t.Parallel()
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0:00"},
		{5 * time.Second, "0:05"},
		{65 * time.Second, "1:05"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"},
		{-time.Second, "0:00"}, // 时钟回拨/时间戳略超前时不显示负数
	}
	for _, c := range cases {
		if got := jobElapsed(c.d); got != c.want {
			t.Fatalf("jobElapsed(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

// TestJobRowsRunningFirstThenNewest 行序：在跑的排前面（按开始倒序），其余按开始倒序。
func TestJobRowsRunningFirstThenNewest(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, &fakeDelegatePanel{})
	u.jpanel.jobs = []port.Job{doneJob("old", 10*time.Minute, port.JobDone), runningJob("run", 30*time.Second)}
	u.jpanel.runs = []port.DelegateRunInfo{{
		ID: "d1", Agent: "codex", Task: "review", State: "done",
		Started: time.Now().Add(-2 * time.Minute), Ended: time.Now(),
	}}
	rows, more := u.jobRows()
	if more != 0 {
		t.Fatalf("三条不该折叠，more = %d", more)
	}
	if len(rows) != 3 || !rows[0].running || rows[0].id != "jrun" {
		t.Fatalf("行序 = %+v, want 在跑的在最前", rows)
	}
}

// TestJobRowsCappedWithRemainder 超过 jobMaxRows 折成底部一句（面板是「看现在」，不是档案馆）。
func TestJobRowsCappedWithRemainder(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	for i := 0; i < jobMaxRows+3; i++ {
		u.jpanel.jobs = append(u.jpanel.jobs, doneJob(string(rune('a'+i)), time.Duration(i)*time.Minute, port.JobDone))
	}
	rows, more := u.jobRows()
	if len(rows) != jobMaxRows || more != 3 {
		t.Fatalf("行数 = %d, 折叠 = %d, want %d / 3", len(rows), more, jobMaxRows)
	}
}

// TestJobLabelIsSingleLine 行标题是单行：命令行末段 + 参数，过长截断带省略号。
func TestJobLabelIsSingleLine(t *testing.T) {
	t.Parallel()
	got := jobLabel(port.JobSpec{Command: "/usr/bin/go", Args: []string{"test", "./internal/..."}})
	if got != "go test ./internal/..." {
		t.Fatalf("jobLabel = %q", got)
	}
	long := jobLabel(port.JobSpec{Command: "x", Args: []string{strings.Repeat("a", 200)}})
	if !strings.ContainsAny(long, "…") || len([]rune(long)) > 66 {
		t.Fatalf("超长参数未截断: %q", long)
	}
}

// TestJobLogTailOnly 展开取日志只取尾部 jobLogTail 行（整份读进内存与看尾部是两件事）。
func TestJobLogTailOnly(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		b.WriteString("line-" + itoa(i) + "\n")
	}
	u := newJobUI(&fakeJobPanel{logs: b.String()}, nil)
	u.jpanel.rows = []jobRow{{key: "j:j1", id: "j1", title: "go test", state: "running", running: true}}
	u.jpanel.sel = "j:j1"
	u.jpanel.logFor = "j:j1"
	u.jpanel.logText = b.String() // 取回来的那一份（读盘在 startJobLog 里，这里直接摆出来）
	_, body := u.jobLogText()
	if len(body) != jobLogTail {
		t.Fatalf("日志行数 = %d, want %d", len(body), jobLogTail)
	}
	if body[len(body)-1] != "line-40" {
		t.Fatalf("末行 = %q, want line-40（尾部取的是最后几行）", body[len(body)-1])
	}
}

// TestJobLogEmptyAndFailed 空日志与读失败各有一句说明（空白会被读成「还没输出」）。
func TestJobLogEmptyAndFailed(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	u.jpanel.rows = []jobRow{{key: "j:j1", id: "j1", title: "go test"}}
	u.jpanel.sel = "j:j1"
	if _, body := u.jobLogText(); body[0] == "" {
		t.Fatal("空日志应给一句说明")
	}
	u.jpanel.logFailed = true
	if _, body := u.jobLogText(); body[0] == "" {
		t.Fatal("读失败应给一句说明")
	}
}

// TestJobDelegateShowsNoLogNote 委派没有运行日志：展开给一句说明，不发读盘。
func TestJobDelegateShowsNoLogNote(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	u.toggleJobRow(0) // 没有行：提前返回，不该 panic
	u.jpanel.rows = []jobRow{{key: "d:d1", id: "d1", deleg: true, title: "codex · review", state: "running", running: true}}
	u.toggleJobRow(0)
	if u.jpanel.sel != "d:d1" || u.jpanel.logFor != "d:d1" {
		t.Fatalf("委派展开 = %q/%q, want sel/logFor 都落在这一条", u.jpanel.sel, u.jpanel.logFor)
	}
	if _, body := u.jobLogText(); len(body) != 1 || body[0] == "" {
		t.Fatalf("委派展开应给一句「没有运行日志」的说明，got %v", body)
	}
}

// TestJobToggleCollapses 再点一次收回：展开项清空、日志状态归零。
func TestJobToggleCollapses(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	u.jpanel.rows = []jobRow{{key: "j:j1", id: "j1", title: "go test"}}
	u.toggleJobRow(0)
	u.toggleJobRow(0)
	if u.jpanel.sel != "" || u.jpanel.logFor != "" || u.jpanel.logText != "" {
		t.Fatalf("收回后 = %q/%q/%q, want 全空", u.jpanel.sel, u.jpanel.logFor, u.jpanel.logText)
	}
}

// TestJobStopCallsKill 停止走数据面的 Kill，任务与委派各走各的那一条。
func TestJobStopCallsKill(t *testing.T) {
	t.Parallel()
	j, d := &fakeJobPanel{}, &fakeDelegatePanel{}
	u := newJobUI(j, d)
	u.jpanel.rows = []jobRow{
		{key: "j:j1", id: "j1", running: true},
		{key: "d:d1", id: "d1", deleg: true, running: true},
	}
	u.stopJobRow(0)
	u.stopJobRow(1)
	waitUntil(t, "停止调用落地", func() bool {
		j.mu.Lock()
		jn := len(j.killed)
		j.mu.Unlock()
		d.mu.Lock()
		dn := len(d.killed)
		d.mu.Unlock()
		return jn == 1 && dn == 1
	})
	if j.killed[0] != "j1" || d.killed[0] != "d1" {
		t.Fatalf("killed = %v / %v", j.killed, d.killed)
	}
}

// TestJobDetachCallsDetach 运行中且未脱附的普通任务「转后台」走数据面 Detach；
// 已脱附/委派/已结束的行不发。
func TestJobDetachCallsDetach(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{}
	u := newJobUI(j, nil)
	u.jpanel.rows = []jobRow{
		{key: "j:j1", id: "j1", running: true},
		{key: "j:j2", id: "j2", running: true, detached: true},
		{key: "d:d1", id: "d1", running: true, deleg: true},
		{key: "j:j3", id: "j3"},
	}
	u.detachJobRow(0)
	u.detachJobRow(1)
	u.detachJobRow(2)
	u.detachJobRow(3)
	waitUntil(t, "转后台调用落地", func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return len(j.detached) == 1
	})
	if j.detached[0] != "j1" {
		t.Fatalf("detached = %v, want j1", j.detached)
	}
}

// TestChipJobButtonsBindAndGate 工具调用绑定任务后运行中的 chip 才显示任务操作按钮。
func TestChipJobButtonsBindAndGate(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	m := newModel(u)
	m.addToolCall(tool.Call{ID: "c1", Name: "job_run"})
	if u.chipJobButtons(m.blocks[0].chip) {
		t.Fatal("未关联任务前不该显示按钮")
	}
	m.bindJobCall("c1", "j7")
	c := m.blocks[0].chip
	if c.jobID != "j7" || !u.chipJobButtons(c) {
		t.Fatalf("绑定后 jobID = %q, buttons = %v", c.jobID, u.chipJobButtons(c))
	}
	c.done = true
	if u.chipJobButtons(c) {
		t.Fatal("完成后不该显示任务按钮")
	}
}

// TestJobStopSkipsFinished 已结束的行没有「停止」，硬调也不该发出去。
func TestJobStopSkipsFinished(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{}
	u := newJobUI(j, nil)
	u.jpanel.rows = []jobRow{{key: "j:j1", id: "j1"}}
	u.stopJobRow(0)
	time.Sleep(50 * time.Millisecond)
	if len(j.killed) != 0 {
		t.Fatalf("已结束的任务不该被 Kill: %v", j.killed)
	}
}

// TestJobPanelSyncReloadsOnDirty 推送置脏之后帧首会重取快照；没脏、没到点则不取。
func TestJobPanelSyncReloadsOnDirty(t *testing.T) {
	t.Parallel()
	j := &fakeJobPanel{jobs: []port.Job{runningJob("a", time.Minute)}}
	u := newJobUI(j, nil)
	u.jobsDirty.Store(true)
	gtx := testGtx()
	gtx.Now = time.Now()
	u.jobPanelSync(gtx)
	if len(u.jpanel.jobs) != 1 {
		t.Fatalf("置脏后未取快照: %+v", u.jpanel.jobs)
	}
	// 表被清空 → 面板跟着收起（一条都没有就不占位）。
	j.mu.Lock()
	j.jobs = nil
	j.mu.Unlock()
	u.jpanel.open = true
	u.jobsDirty.Store(true)
	u.jobPanelSync(gtx)
	if u.jpanel.open {
		t.Fatal("表空之后面板应自动收起")
	}
}

// TestJobPanelStartWatchOnce 订阅只登记一次（重复调用无副作用）。
func TestJobPanelStartWatchOnce(t *testing.T) {
	t.Parallel()
	j, d := &fakeJobPanel{}, &fakeDelegatePanel{}
	u := newJobUI(j, d)
	u.StartJobWatch()
	u.StartJobWatch()
	if j.watches != 1 {
		t.Fatalf("任务订阅登记了 %d 次", j.watches)
	}
}

// TestJobPanelRenders 整块面板能真的画出帧来（标题、行、日志块、底注都在）。
func TestJobPanelRenders(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, &fakeDelegatePanel{})
	u.th = testTheme()
	u.jpanel.jobs = []port.Job{runningJob("a", 30*time.Second), doneJob("b", 5*time.Minute, port.JobFailed)}
	u.jpanel.open = true
	u.jpanel.sel = "j:ja"
	u.jpanel.logFor = "j:ja"
	u.jpanel.logText = "line-1\nline-2\nline-3"
	u.shapes = u.shapes[:0]
	gtx := testGtx()
	u.jobChip(gtx, 600, 28, 300) // 入口先画（面板锚在它上方）
	u.jobPanel(gtx)
	if len(u.shapes) == 0 {
		t.Fatal("面板没有登记任何形状（底板应当登记）")
	}
	if len(u.jpanel.rows) != 2 {
		t.Fatalf("面板行数 = %d, want 2", len(u.jpanel.rows))
	}
}

// TestJobPanelHiddenWhenClosed 面板收起时既不画也不登记行。
func TestJobPanelHiddenWhenClosed(t *testing.T) {
	t.Parallel()
	u := newJobUI(&fakeJobPanel{}, nil)
	u.th = testTheme()
	u.jpanel.jobs = []port.Job{runningJob("a", time.Minute)}
	u.shapes = u.shapes[:0]
	u.jobPanel(testGtx())
	if len(u.jpanel.rows) != 0 || len(u.shapes) != 0 {
		t.Fatalf("收起态画了东西: rows=%d shapes=%d", len(u.jpanel.rows), len(u.shapes))
	}
}

// TestJobPanelAbsentWithoutData 两条数据面都没注入时，整个面板面不出现（TUI 等前端不受影响）。
func TestJobPanelAbsentWithoutData(t *testing.T) {
	t.Parallel()
	u := newEditUI()
	u.jpanel.jobs = []port.Job{runningJob("a", time.Minute)}
	u.jpanel.open = true
	if u.panelAvailable() {
		t.Fatal("没有数据面时不该报可用")
	}
	if got := u.jobChipText(time.Now()); got != "" {
		t.Fatalf("没有数据面时入口 = %q, want 空串", got)
	}
}

// errNotFound 替身用的「查不到」错误。
var errNotFound = errString("no such job")

// errString 最简错误类型（避免为一行错误再定义一个包）。
type errString string

func (e errString) Error() string { return string(e) }

// waitUntil 等条件成立（最多 5s）。
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待 %s 超时", what)
}
