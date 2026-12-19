package toolbuiltin

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ---------------------------------------------------------------------------
// 测试替身
// ---------------------------------------------------------------------------

// fakeJobs 脚本化 port.JobManager 替身：记录调用、返回预设任务与日志。
type fakeJobs struct {
	started  []port.JobSpec
	jobs     []port.Job
	logs     string
	logsErr  error
	runTails []int
	killed   []port.JobID
	detached []port.JobID
	startErr error
	waitErr  error
	waitJob  *port.Job // 非 nil：Wait 固定返回它（ID 取请求的 id）
}

func (f *fakeJobs) Start(_ context.Context, spec port.JobSpec) (port.Job, error) {
	f.started = append(f.started, spec)
	if f.startErr != nil {
		return port.Job{}, f.startErr
	}
	return port.Job{
		ID:        port.JobID(fmt.Sprintf("j%03d", len(f.started))),
		Spec:      spec,
		Status:    port.JobRunning,
		PID:       42,
		StartedAt: time.Now(),
		Detached:  spec.Detached,
	}, nil
}

func (f *fakeJobs) List(context.Context) ([]port.Job, error) { return f.jobs, nil }

func (f *fakeJobs) Unfinished(context.Context) ([]port.UnfinishedJob, error) { return nil, nil }

func (f *fakeJobs) Settle(context.Context, port.JobID) error { return nil }

func (f *fakeJobs) Status(_ context.Context, id port.JobID) (port.Job, error) {
	for _, j := range f.jobs {
		if j.ID == id {
			return j, nil
		}
	}
	return port.Job{}, fmt.Errorf("no task %s", id)
}

func (f *fakeJobs) Logs(_ context.Context, _ port.JobID, tail int) (string, error) {
	f.runTails = append(f.runTails, tail)
	if f.logsErr != nil {
		return "", f.logsErr
	}
	return f.logs, nil
}

func (f *fakeJobs) Kill(_ context.Context, id port.JobID) error {
	f.killed = append(f.killed, id)
	return nil
}

func (f *fakeJobs) Detach(_ context.Context, id port.JobID) error {
	f.detached = append(f.detached, id)
	return nil
}

// Wait 缺省立即返回成功终态（Start 起的任务直接完成；静态任务按任务表返回）。
func (f *fakeJobs) Wait(_ context.Context, id port.JobID) (port.Job, error) {
	if f.waitErr != nil {
		return port.Job{}, f.waitErr
	}
	if f.waitJob != nil {
		j := *f.waitJob
		j.ID = id
		return j, nil
	}
	for _, j := range f.jobs {
		if j.ID == id {
			return j, nil
		}
	}
	now := time.Now()
	return port.Job{ID: id, Status: port.JobDone, ExitCode: 0, StartedAt: now, EndedAt: now}, nil
}

// newAllTools 用脚本任务管理器注册全部内置工具（测试缺省；无沙盒提示）。
// newAllTools 全量工具（带截屏端口：环境工具要它才注册）。
func newAllTools(mem port.MemoryStore, pathOf PathOf) []port.Tool {
	return New(Deps{Memory: mem, PathOf: pathOf, Jobs: &fakeJobs{}, Capture: &fakeCapture{}})
}

// ---------------------------------------------------------------------------
// job_run
// ---------------------------------------------------------------------------

// TestJobRunShellWrap 命令行包平台 shell 执行（windows=cmd /c，其余=sh -c）。
func TestJobRunShellWrap(t *testing.T) {
	jobs := &fakeJobs{logs: "$ x\nhello\n"}
	jr := &jobRun{jobs: jobs}
	res, err := jr.Execute(context.Background(), call(`{"command":"echo hello"}`))
	if err != nil || !res.OK || !strings.Contains(res.Output, "hello") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if !strings.Contains(res.Output, "job j001 status=done exit=0") {
		t.Fatalf("回执缺统一状态行: %q", res.Output)
	}
	if len(jobs.started) != 1 {
		t.Fatalf("started = %v", jobs.started)
	}
	spec := jobs.started[0]
	wantCmd, wantArg := "cmd", "/c"
	if runtime.GOOS != "windows" {
		wantCmd, wantArg = "/bin/sh", "-c"
	}
	if spec.Command != wantCmd || len(spec.Args) < 2 || spec.Args[0] != wantArg ||
		spec.Args[1] != "echo hello" {
		t.Fatalf("shell spec = %+v, want %s %s 'echo hello'", spec, wantCmd, wantArg)
	}
	if spec.Detached {
		t.Fatalf("job_run 前台启动不应标启动即脱附: %+v", spec)
	}
}

// TestJobRunRejectsInvalid job_run 参数校验：空命令、非法 JSON、background 与
// wait_sec 冲突、负/超上限、相对 workdir 全部拒收且不启动。
func TestJobRunRejectsInvalid(t *testing.T) {
	jobs := &fakeJobs{}
	jr := &jobRun{jobs: jobs}
	if _, err := jr.Execute(context.Background(), call(`{"command":"  "}`)); err == nil ||
		!strings.Contains(err.Error(), "command") {
		t.Fatalf("空命令 err = %v", err)
	}
	if _, err := jr.Execute(context.Background(), call(`not-json`)); err == nil {
		t.Fatal("非法参数应报错")
	}
	cases := []struct {
		args string
		want string
	}{
		{`{"command":"x","background":true,"wait_sec":1}`, "cannot be used together"},
		{`{"command":"x","timeout_sec":-1}`, "timeout_sec must be non-negative"},
		{`{"command":"x","timeout_sec":9999999999}`, "timeout_sec exceeds the upper bound"},
		{`{"command":"x","wait_sec":-1}`, "wait_sec must be non-negative"},
		{`{"command":"x","wait_sec":9999999999}`, "wait_sec exceeds the upper bound"},
		{`{"command":"x","workdir":"rel/dir"}`, "must be an absolute path"},
	}
	for _, c := range cases {
		if _, err := jr.Execute(context.Background(), call(c.args)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: err = %v, want 含 %q", c.args, err, c.want)
		}
	}
	if len(jobs.started) != 0 {
		t.Fatalf("非法参数不应启动: started = %v", jobs.started)
	}
	if _, err := (&jobRun{}).Execute(context.Background(), call(`{"command":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "not available in this build") {
		t.Fatalf("未装配任务管理器 err = %v", err)
	}
}

// TestJobRunSpecEncodingNote 工具声明告知模型输出自动转 UTF-8、无须 chcp（D41），
// 并声明统一参数。
func TestJobRunSpecEncodingNote(t *testing.T) {
	spec := (&jobRun{}).Spec()
	if spec.Name != "job_run" {
		t.Fatalf("name = %q", spec.Name)
	}
	if !strings.Contains(spec.Description, "UTF-8") || !strings.Contains(spec.Description, "chcp") {
		t.Fatalf("description 应提示输出自动转 UTF-8/无须 chcp: %q", spec.Description)
	}
	for _, want := range []string{"background", "wait_sec", "auto-background", "job_wait", "job_list", "job_logs", "job_kill"} {
		if !strings.Contains(spec.Description, want) {
			t.Fatalf("description 缺 %q: %s", want, spec.Description)
		}
	}
	for _, prop := range []string{"command", "env", "workdir", "background", "timeout_sec", "wait_sec"} {
		if !strings.Contains(string(spec.Schema), `"`+prop+`"`) {
			t.Fatalf("schema 缺参数 %q: %s", prop, spec.Schema)
		}
	}
}

// TestJobRunTrimsHeadTail 超长输出保头尾截断（§4.3），回执共用 16K 上限。
func TestJobRunTrimsHeadTail(t *testing.T) {
	long := strings.Repeat("A", 10000) + strings.Repeat("B", 10000) + strings.Repeat("C", 30000)
	jr := &jobRun{jobs: &fakeJobs{logs: long}}
	res, err := jr.Execute(context.Background(), call(`{"command":"x"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(res.Output, "AAAA") || !strings.Contains(res.Output, "CCCC") {
		t.Fatalf("头尾未保留: %.120q", res.Output)
	}
	if !strings.Contains(res.Output, "middle") {
		t.Fatalf("缺省略标注: %.120q", res.Output)
	}
	if n := len([]rune(res.Output)); n > maxJobOut+400 { // 状态行/提示前缀与标注行的余量
		t.Fatalf("截断后长度 = %d, 超上限 %d", n, maxJobOut)
	}
}

// TestJobRunInteractive job_run 自己管等待上限（到点落后台），不吃 Runner 缺省超时。
func TestJobRunInteractive(t *testing.T) {
	var it port.Interactive = &jobRun{}
	if !it.Interactive() {
		t.Fatal("job_run 应申报 Interactive")
	}
}

// TestJobRunFailureResult 非零退出：OK=false + exit code，统一状态行带退出码与耗时。
func TestJobRunFailureResult(t *testing.T) {
	jobs := &fakeJobs{
		logs: "$ false\nboom\n[exit code=3 status=failed]",
		waitJob: &port.Job{Status: port.JobFailed, ExitCode: 3,
			StartedAt: time.Unix(100, 0), EndedAt: time.Unix(102, 0)},
	}
	jr := &jobRun{jobs: jobs}
	res, err := jr.Execute(context.Background(), call(`{"command":"false"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "exit code 3") {
		t.Fatalf("res = %+v, want failure exit code 3", res)
	}
	for _, want := range []string{"job j001 status=failed exit=3 duration=2s", "boom", "untrusted process output"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output = %q, want 含 %q", res.Output, want)
		}
	}
	if strings.Contains(res.Output, "[exit code=3") {
		t.Fatalf("日志记账行不该当命令输出回填: %q", res.Output)
	}
	if res.JobID != "j001" {
		t.Fatalf("JobID = %q, want j001（回执随工具结果落盘供工具卡认回任务）", res.JobID)
	}
}

// TestJobRunBackground background:true 立即返回 running 回执，任务启动即脱附，
// workdir 用 trim 后的绝对路径。
func TestJobRunBackground(t *testing.T) {
	jobs := &fakeJobs{}
	jr := &jobRun{jobs: jobs}
	res, err := jr.Execute(context.Background(), call(`{"command":"srv","background":true,"workdir":" /tmp ","timeout_sec":5}`))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if !strings.Contains(res.Output, "job j001 status=running") || !strings.Contains(res.Output, "started") {
		t.Fatalf("background 回执 = %q", res.Output)
	}
	if len(jobs.started) != 1 {
		t.Fatalf("started = %v", jobs.started)
	}
	spec := jobs.started[0]
	if !spec.Detached || spec.WorkDir != "/tmp" || spec.Timeout != 5*time.Second {
		t.Fatalf("spec = %+v", spec)
	}
	if res.JobID != "j001" {
		t.Fatalf("JobID = %q, want j001", res.JobID)
	}
}

// waitBlockJobs Wait 一直阻塞到 ctx 结束（模拟等待上限到点时任务仍在跑）。
type waitBlockJobs struct{ *fakeJobs }

func (w *waitBlockJobs) Wait(ctx context.Context, _ port.JobID) (port.Job, error) {
	<-ctx.Done()
	return port.Job{}, ctx.Err()
}

// TestJobRunWaitLimitDetaches 等待上限到点：只解除挂接、不杀进程，回带任务 ID 的
// running 回执（未套装饰器的路径自行标曾脱附）。
func TestJobRunWaitLimitDetaches(t *testing.T) {
	jobs := &waitBlockJobs{&fakeJobs{jobs: []port.Job{{ID: "j001", Status: port.JobRunning}}}}
	jr := &jobRun{jobs: jobs, waitLimit: 20 * time.Millisecond}
	res, err := jr.Execute(context.Background(), call(`{"command":"long"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.OK || !strings.Contains(res.Output, "job j001 status=running") ||
		!strings.Contains(res.Output, "still running") {
		t.Fatalf("res = %+v, want running receipt with task id", res)
	}
	if len(jobs.killed) != 0 {
		t.Fatalf("等待上限到点不该杀进程: killed = %v", jobs.killed)
	}
	if len(jobs.detached) != 1 || jobs.detached[0] != "j001" {
		t.Fatalf("等待上限到点应标曾脱附: detached = %v", jobs.detached)
	}
}

// TestJobRunWaitSecZeroReturnsRunning 显式 wait_sec:0 立即解除挂接并回 running。
func TestJobRunWaitSecZeroReturnsRunning(t *testing.T) {
	jobs := &waitBlockJobs{&fakeJobs{jobs: []port.Job{{ID: "j001", Status: port.JobRunning}}}}
	jr := &jobRun{jobs: jobs, waitLimit: time.Hour}
	res, err := jr.Execute(context.Background(), call(`{"command":"long","wait_sec":0}`))
	if err != nil || !res.OK || !strings.Contains(res.Output, "status=running") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if len(jobs.detached) != 1 || jobs.detached[0] != "j001" {
		t.Fatalf("detached = %v", jobs.detached)
	}
}

// killLimitJobs Kill 把任务送进 killed 终态，Status/Wait 反映该终态。
type killLimitJobs struct {
	*fakeJobs
	status port.JobStatus
}

func (k *killLimitJobs) Kill(ctx context.Context, id port.JobID) error {
	if err := k.fakeJobs.Kill(ctx, id); err != nil {
		return err
	}
	k.status = port.JobKilled
	for i := range k.jobs {
		if k.jobs[i].ID == id {
			k.jobs[i].Status = port.JobKilled
		}
	}
	return nil
}

func (k *killLimitJobs) Status(_ context.Context, id port.JobID) (port.Job, error) {
	return port.Job{ID: id, Status: k.status}, nil
}

func (k *killLimitJobs) Wait(ctx context.Context, id port.JobID) (port.Job, error) {
	if k.status == port.JobRunning {
		<-ctx.Done()
		return port.Job{}, ctx.Err()
	}
	return k.Status(ctx, id)
}

// TestJobRunWaitLimitKillsWhenAutoBackgroundOff tasks.auto_background=false：
// 等待上限到点终止任务并回终态回执（不留在后台）。
func TestJobRunWaitLimitKillsWhenAutoBackgroundOff(t *testing.T) {
	jobs := &killLimitJobs{fakeJobs: &fakeJobs{}, status: port.JobRunning}
	off := false
	jr := &jobRun{jobs: jobs, waitLimit: 20 * time.Millisecond, autoBackground: &off}
	res, err := jr.Execute(context.Background(), call(`{"command":"long"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.OK || !strings.Contains(res.Output, "status=killed") {
		t.Fatalf("res = %+v, want failed killed receipt", res)
	}
	if len(jobs.killed) != 1 {
		t.Fatalf("等待上限到点应终止任务: killed = %v", jobs.killed)
	}
	if len(jobs.detached) != 0 {
		t.Fatalf("auto_background=false 不该转后台: detached = %v", jobs.detached)
	}
}

// TestJobRunWaitSecZeroStillDetachesWithAutoBackgroundOff 显式 wait_sec:0 是调用方
// 明确要求立即脱附，不受 auto_background=false 影响。
func TestJobRunWaitSecZeroStillDetachesWithAutoBackgroundOff(t *testing.T) {
	jobs := &waitBlockJobs{&fakeJobs{jobs: []port.Job{{ID: "j001", Status: port.JobRunning}}}}
	off := false
	jr := &jobRun{jobs: jobs, waitLimit: time.Hour, autoBackground: &off}
	res, err := jr.Execute(context.Background(), call(`{"command":"long","wait_sec":0}`))
	if err != nil || !res.OK || !strings.Contains(res.Output, "status=running") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if len(jobs.killed) != 0 {
		t.Fatalf("显式 wait_sec:0 不该杀任务: killed = %v", jobs.killed)
	}
	if len(jobs.detached) != 1 {
		t.Fatalf("显式 wait_sec:0 应脱附: detached = %v", jobs.detached)
	}
}

// ---------------------------------------------------------------------------
// job_* 管理面
// ---------------------------------------------------------------------------

// TestJobListOutput job_list 无 id 时列任务与空表提示。
func TestJobListOutput(t *testing.T) {
	jl := &jobList{jobs: &fakeJobs{}}
	res, err := jl.Execute(context.Background(), call(`{}`))
	if err != nil || !strings.Contains(res.Output, "no entries") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	jl = &jobList{jobs: &fakeJobs{jobs: []port.Job{{
		ID: "j001", Status: port.JobRunning, PID: 7, StartedAt: time.Now(),
		Spec: port.JobSpec{Command: "srv"},
	}}}}
	res, err = jl.Execute(context.Background(), call(`{}`))
	if err != nil || !strings.Contains(res.Output, "j001") ||
		!strings.Contains(res.Output, "running") || !strings.Contains(res.Output, "srv") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

// TestJobListSingleID job_list 带 id 吸收旧 job_status：前缀解析、统一状态行、
// 未知 ID 报错。
func TestJobListSingleID(t *testing.T) {
	now := time.Unix(200, 0)
	jl := &jobList{jobs: &fakeJobs{jobs: []port.Job{{
		ID: "j001", Status: port.JobDone, PID: 7, ExitCode: 0,
		StartedAt: now, EndedAt: now.Add(time.Second),
		Spec: port.JobSpec{Command: "sh", Args: []string{"-c", "true"}},
	}}}}
	res, err := jl.Execute(context.Background(), call(`{"id":"j0"}`)) // 唯一前缀
	if err != nil || !res.OK || !strings.Contains(res.Output, "job j001 status=done exit=0 duration=1s") ||
		!strings.Contains(res.Output, "pid=7") || !strings.Contains(res.Output, "command=sh -c true") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if _, err := jl.Execute(context.Background(), call(`{"id":"j999"}`)); err == nil ||
		!strings.Contains(err.Error(), "no task") {
		t.Fatalf("err = %v", err)
	}
}

// TestJobLogsTail job_logs 缺省 tail=50、显式 tail 透传、空日志提示。
func TestJobLogsTail(t *testing.T) {
	jobs := &fakeJobs{logs: "line", jobs: []port.Job{{ID: "j001"}}}
	jl := &jobLogs{jobs: jobs}
	res, err := jl.Execute(context.Background(), call(`{"id":"j001"}`))
	if err != nil || res.Output != "line" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if len(jobs.runTails) != 1 || jobs.runTails[0] != defaultJobLogsTail {
		t.Fatalf("tails = %v, want [%d]", jobs.runTails, defaultJobLogsTail)
	}
	if _, err := jl.Execute(context.Background(), call(`{"id":"j001","tail":3}`)); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if jobs.runTails[1] != 3 {
		t.Fatalf("tails = %v, want 透传 3", jobs.runTails)
	}
	jobs.logs = "  \n"
	res, err = jl.Execute(context.Background(), call(`{"id":"j001"}`))
	if err != nil || !strings.Contains(res.Output, "no entries") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

// TestJobKill job_kill 前缀解析并转发终止。
func TestJobKill(t *testing.T) {
	jobs := &fakeJobs{jobs: []port.Job{{ID: "j001"}}}
	jk := &jobKill{jobs: jobs}
	res, err := jk.Execute(context.Background(), call(`{"id":"j0"}`))
	if err != nil || !res.OK || !strings.Contains(res.Output, "j001") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if len(jobs.killed) != 1 || jobs.killed[0] != "j001" {
		t.Fatalf("killed = %v", jobs.killed)
	}
}

// TestJobWaitReturnsResult job_wait：等到终态就地回填统一状态行与日志尾部，
// 不传 wait_sec 一直等（D189）。
func TestJobWaitReturnsResult(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	jobs := &fakeJobs{
		logs: "line one\nline two\n",
		jobs: []port.Job{{
			ID: "j001", Status: port.JobDone, ExitCode: 0,
			StartedAt: now, EndedAt: now.Add(90 * time.Second),
		}},
	}
	jw := &jobWait{jobs: jobs}
	res, err := jw.Execute(context.Background(), call(`{"id":"j0"}`))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	for _, want := range []string{"job j001 status=done exit=0 duration=1m30s", "untrusted process output", "line one", "line two"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output = %q, want 含 %q", res.Output, want)
		}
	}
	if len(jobs.runTails) != 1 || jobs.runTails[0] != 0 {
		t.Fatalf("tails = %v, want [0] 全窗口", jobs.runTails)
	}
	if res.JobID != "j001" {
		t.Fatalf("JobID = %q, want j001", res.JobID)
	}
	// 参数校验：缺 id / 负数 / 超上限。
	if _, err := jw.Execute(context.Background(), call(`{}`)); err == nil {
		t.Fatal("缺 id 应报错")
	}
	if _, err := jw.Execute(context.Background(), call(`{"id":"j001","wait_sec":-1}`)); err == nil ||
		!strings.Contains(err.Error(), "must be non-negative") {
		t.Fatalf("负 wait_sec err = %v, want 拒收", err)
	}
	if _, err := jw.Execute(context.Background(), call(`{"id":"j001","wait_sec":9999999999}`)); err == nil ||
		!strings.Contains(err.Error(), "exceeds the upper bound") {
		t.Fatalf("超上限 wait_sec err = %v, want 拒收", err)
	}
}

// TestJobReceiptSharedShape job_run 与 job_wait 对同一终态任务产出同一份回执正文。
func TestJobReceiptSharedShape(t *testing.T) {
	now := time.Unix(300, 0)
	job := port.Job{ID: "j001", Status: port.JobDone, ExitCode: 0, StartedAt: now, EndedAt: now.Add(time.Second)}
	runJobs := &fakeJobs{logs: "same\n", waitJob: &job}
	waitJobs := &fakeJobs{logs: "same\n", jobs: []port.Job{job}}
	r1, err := (&jobRun{jobs: runJobs}).Execute(context.Background(), call(`{"command":"x"}`))
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	r2, err := (&jobWait{jobs: waitJobs}).Execute(context.Background(), call(`{"id":"j001"}`))
	if err != nil {
		t.Fatalf("wait: %v", err)
	}
	if r1.Output != r2.Output {
		t.Fatalf("回执不同形:\nrun:  %q\nwait: %q", r1.Output, r2.Output)
	}
}

// blockingJobs 等不到终态的任务管理器：Wait 阻塞到 ctx 结束（测 job_wait 的
// 「仍在跑」回填与「不吃默认工具超时」的规则）。
type blockingJobs struct {
	fakeJobs
}

func (b *blockingJobs) Wait(ctx context.Context, _ port.JobID) (port.Job, error) {
	<-ctx.Done()
	return port.Job{}, ctx.Err()
}

func (b *blockingJobs) Status(context.Context, port.JobID) (port.Job, error) {
	return port.Job{ID: "j001", Status: port.JobRunning}, nil
}

// TestJobWaitTimeoutKeepsTaskRunning 自己等超时只回填「仍在跑」，不是错误：
// 任务继续跑，收尾时仍由观察者汇报。
func TestJobWaitTimeoutKeepsTaskRunning(t *testing.T) {
	jobs := &blockingJobs{fakeJobs: fakeJobs{jobs: []port.Job{{ID: "j001", Status: port.JobRunning}}}}
	jw := &jobWait{jobs: jobs}
	start := time.Now()
	res, err := jw.Execute(context.Background(), call(`{"id":"j001","wait_sec":1}`))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if !strings.Contains(res.Output, "job j001 status=running") ||
		!strings.Contains(res.Output, "still running after waiting 1s") {
		t.Fatalf("output = %q", res.Output)
	}
	if el := time.Since(start); el < 900*time.Millisecond {
		t.Fatalf("应等满约 1s，实际 %v", el)
	}
	// 用户中断（父 ctx 取消）照常上抛，不吞成「仍在跑」。
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := jw.Execute(ctx, call(`{"id":"j001"}`)); err == nil {
		t.Fatal("父 ctx 取消应上抛")
	}
}

// TestJobWaitNotInteractiveChain job_wait 申报 Interactive（不吃缺省工具超时），
// 否则「等到任务结束」会被 limits.tool_timeout_sec 拦腰截断。
func TestJobWaitNotInteractiveChain(t *testing.T) {
	var it port.Interactive = &jobWait{}
	if !it.Interactive() {
		t.Fatal("job_wait 应申报 Interactive")
	}
}

// ---------------------------------------------------------------------------
// 界面通知：onCall 绑定任务、onWait 报等待开始/结束
// ---------------------------------------------------------------------------

// waitEvent 一次 onWait 上报的快照。
type waitEvent struct {
	session conversation.ID
	callID  tool.CallID
	jobID   port.JobID
	waiting bool
}

// TestJobRunNotifiesCallAndWait background=true 也先绑定任务（调用返回不回填
// job_id 之外的东西）；前台等待开始/结束各报一次 onWait，带会话与调用 ID；
// wait_sec:0 立即返回，不上报等待。
func TestJobRunNotifiesCallAndWait(t *testing.T) {
	var calls []port.JobID
	var waits []waitEvent
	rec := func(callID tool.CallID, j port.Job) {
		if callID != "c1" {
			t.Fatalf("onCall callID = %q, want c1", callID)
		}
		calls = append(calls, j.ID)
	}
	jr := &jobRun{
		jobs:   &fakeJobs{},
		onCall: rec,
		onWait: func(sid conversation.ID, callID tool.CallID, j port.Job, waiting bool) {
			waits = append(waits, waitEvent{sid, callID, j.ID, waiting})
		},
	}

	// background=true：绑定即可，不上报等待。
	res, err := jr.Execute(sessCtx("s1"), call(`{"command":"srv","background":true}`))
	if err != nil || !res.OK || res.JobID != "j001" {
		t.Fatalf("background res = %+v, err = %v", res, err)
	}
	if len(calls) != 1 || calls[0] != "j001" {
		t.Fatalf("background onCall = %v", calls)
	}
	if len(waits) != 0 {
		t.Fatalf("background 不该上报等待: %+v", waits)
	}

	// wait_sec:0：立即脱附返回，也不上报等待。
	calls, waits = nil, nil
	res, err = jr.Execute(sessCtx("s1"), call(`{"command":"srv","wait_sec":0}`))
	if err != nil || !res.OK || res.JobID != "j002" {
		t.Fatalf("wait_sec:0 res = %+v, err = %v", res, err)
	}
	if len(calls) != 1 || calls[0] != "j002" || len(waits) != 0 {
		t.Fatalf("wait_sec:0 calls = %v, waits = %+v", calls, waits)
	}

	// 前台等待：onCall 后 true→false 各一次，带会话与任务 ID。
	calls, waits = nil, nil
	res, err = jr.Execute(sessCtx("s1"), call(`{"command":"echo hi"}`))
	if err != nil || !res.OK || res.JobID != "j003" {
		t.Fatalf("foreground res = %+v, err = %v", res, err)
	}
	if len(calls) != 1 || calls[0] != "j003" {
		t.Fatalf("foreground onCall = %v", calls)
	}
	if len(waits) != 2 || waits[0].session != "s1" || !waits[0].waiting || waits[0].jobID != "j003" ||
		waits[1].waiting || waits[1].callID != "c1" {
		t.Fatalf("foreground waits = %+v", waits)
	}
}

// TestJobWaitNotifiesWaiting job_wait 只在任务仍在运行时上报等待（开始/结束各一次）；
// 任务已是终态时不报等待，仍绑定任务。
func TestJobWaitNotifiesWaiting(t *testing.T) {
	var calls int
	var waits []waitEvent
	onCall := func(tool.CallID, port.Job) { calls++ }
	onWait := func(sid conversation.ID, callID tool.CallID, j port.Job, waiting bool) {
		waits = append(waits, waitEvent{sid, callID, j.ID, waiting})
	}
	jobs := &blockingJobs{fakeJobs: fakeJobs{jobs: []port.Job{{ID: "j001", Status: port.JobRunning}}}}
	jw := &jobWait{jobs: jobs, onCall: onCall, onWait: onWait}
	res, err := jw.Execute(sessCtx("s2"), call(`{"id":"j001","wait_sec":1}`))
	if err != nil || !res.OK || res.JobID != "j001" {
		t.Fatalf("running res = %+v, err = %v", res, err)
	}
	if calls != 1 || len(waits) != 2 || waits[0].session != "s2" || !waits[0].waiting ||
		waits[1].waiting || waits[1].jobID != "j001" {
		t.Fatalf("running calls = %d, waits = %+v", calls, waits)
	}

	// 终态任务：只绑定，不上报等待。
	calls, waits = 0, nil
	done := &fakeJobs{jobs: []port.Job{{ID: "j002", Status: port.JobDone}}}
	jw = &jobWait{jobs: done, onCall: onCall, onWait: onWait}
	res, err = jw.Execute(sessCtx("s2"), call(`{"id":"j002"}`))
	if err != nil || !res.OK || res.JobID != "j002" {
		t.Fatalf("done res = %+v, err = %v", res, err)
	}
	if calls != 1 || len(waits) != 0 {
		t.Fatalf("done calls = %d, waits = %+v", calls, waits)
	}
}

// TestTrimHeadTailOddMax §14 M3 遗留：max 为奇数时省略计数按实际保留量（2×keep）计——
// keep=max/2 使头尾合计 max-1，按 len-max 会少报 1。
func TestTrimHeadTailOddMax(t *testing.T) {
	s := strings.Repeat("a", 100)
	out := trimHeadTail(s, 11) // keep=5，实际保留 10，省略 90（旧规则报 89）
	if !strings.Contains(out, "middle 90 chars omitted") {
		t.Fatalf("奇数上限省略计数错: %q", out)
	}
	if !strings.Contains(out, "100 chars total") {
		t.Fatalf("原长标注错: %q", out)
	}
	if head := strings.SplitN(out, "\n", 2)[0]; head != "aaaaa" {
		t.Fatalf("头部保留 = %q, want 5 字符", head)
	}
	// 偶数上限：不变式（2×keep = max）。
	if out := trimHeadTail(s, 10); !strings.Contains(out, "middle 90 chars omitted") {
		t.Fatalf("偶数上限省略计数错: %q", out)
	}
	// 未超限原样返回。
	if out := trimHeadTail("short", 10); out != "short" {
		t.Fatalf("未超限应原样: %q", out)
	}
}
