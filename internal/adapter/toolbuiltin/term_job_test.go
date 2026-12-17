package toolbuiltin

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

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
	forgot   []port.JobID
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

func (f *fakeJobs) Forget(_ context.Context, id port.JobID) error {
	f.forgot = append(f.forgot, id)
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
// term_exec
// ---------------------------------------------------------------------------

// TestTermExecShellWrap 命令行包平台 shell 执行（windows=cmd /c，其余=sh -c）。
func TestTermExecShellWrap(t *testing.T) {
	jobs := &fakeJobs{logs: "$ x\nhello\n"}
	te := &termExec{jobs: jobs}
	res, err := te.Execute(context.Background(), call(`{"command":"echo hello"}`))
	if err != nil || !res.OK || !strings.Contains(res.Output, "hello") {
		t.Fatalf("res = %+v, err = %v", res, err)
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
		t.Fatalf("term_exec 前台启动不应标启动即脱附: %+v", spec)
	}
}

// TestTermExecRejectsEmpty 空命令报错（模型可纠正）。
func TestTermExecRejectsEmpty(t *testing.T) {
	te := &termExec{jobs: &fakeJobs{}}
	if _, err := te.Execute(context.Background(), call(`{"command":"  "}`)); err == nil ||
		!strings.Contains(err.Error(), "command") {
		t.Fatalf("err = %v", err)
	}
	if _, err := te.Execute(context.Background(), call(`not-json`)); err == nil {
		t.Fatal("非法参数应报错")
	}
}

// TestTermExecSpecEncodingNote 工具声明告知模型输出自动转 UTF-8、无须 chcp（D41）。
func TestTermExecSpecEncodingNote(t *testing.T) {
	spec := (&termExec{}).Spec()
	if !strings.Contains(spec.Description, "UTF-8") || !strings.Contains(spec.Description, "chcp") {
		t.Fatalf("description 应提示输出自动转 UTF-8/无须 chcp: %q", spec.Description)
	}
}

// TestTermExecTrimsHeadTail 超长输出保头尾截断（§4.3）。
func TestTermExecTrimsHeadTail(t *testing.T) {
	long := strings.Repeat("A", 10000) + strings.Repeat("B", 10000) + strings.Repeat("C", 30000)
	te := &termExec{jobs: &fakeJobs{logs: long}}
	res, err := te.Execute(context.Background(), call(`{"command":"x"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(res.Output, "AAAA") || !strings.Contains(res.Output, "CCCC") {
		t.Fatalf("头尾未保留: %.120q", res.Output)
	}
	if !strings.Contains(res.Output, "middle") {
		t.Fatalf("缺省略标注: %.120q", res.Output)
	}
	if n := len([]rune(res.Output)); n > maxTermOut+400 { // 状态行/提示前缀与标注行的余量
		t.Fatalf("截断后长度 = %d, 超上限 %d", n, maxTermOut)
	}
}

// TestTermExecNilJobs 未装配任务管理器时明确报错（不 panic）。
func TestTermExecNilJobs(t *testing.T) {
	te := &termExec{}
	if _, err := te.Execute(context.Background(), call(`{"command":"x"}`)); err == nil ||
		!strings.Contains(err.Error(), "not available in this build") {
		t.Fatalf("err = %v", err)
	}
}

// TestTermExecInteractive term_exec 自己管等待上限（到点落后台），不吃 Runner 缺省超时。
func TestTermExecInteractive(t *testing.T) {
	var it port.Interactive = &termExec{}
	if !it.Interactive() {
		t.Fatal("term_exec 应申报 Interactive")
	}
}

// TestTermExecFailureResult 非零退出：OK=false + exit code，输出与状态行同形回填。
func TestTermExecFailureResult(t *testing.T) {
	jobs := &fakeJobs{
		logs:    "boom\n",
		waitJob: &port.Job{Status: port.JobFailed, ExitCode: 3},
	}
	te := &termExec{jobs: jobs}
	res, err := te.Execute(context.Background(), call(`{"command":"false"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "exit code 3") {
		t.Fatalf("res = %+v, want failure exit code 3", res)
	}
	for _, want := range []string{"boom"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output = %q, want 含 %q", res.Output, want)
		}
	}
	if strings.Contains(res.Output, "exit code=") {
		t.Fatalf("日志记账行不该当命令输出回填: %q", res.Output)
	}
	// 结果回填时任务已终态：term_exec 不再碰任务表（纯前台清理由挂接层在 Wait 成功后做）。
	if len(jobs.killed) != 0 {
		t.Fatalf("正常失败退出不该走终止: killed = %v", jobs.killed)
	}
	// 输出已从日志读出，纯前台任务痕迹随即清理。
	if len(jobs.forgot) != 1 || jobs.forgot[0] != "j001" {
		t.Fatalf("交付后应清理纯前台任务痕迹: forgot = %v", jobs.forgot)
	}
}

// waitBlockJobs Wait 一直阻塞到 ctx 结束（模拟等待上限到点时任务仍在跑）。
type waitBlockJobs struct{ *fakeJobs }

func (w *waitBlockJobs) Wait(ctx context.Context, _ port.JobID) (port.Job, error) {
	<-ctx.Done()
	return port.Job{}, ctx.Err()
}

// TestTermExecWaitLimitDetaches 等待上限到点：只解除挂接、不杀进程，回带任务 ID 的
// running 回执（未套装饰器的路径自行标曾脱附）。
func TestTermExecWaitLimitDetaches(t *testing.T) {
	jobs := &waitBlockJobs{&fakeJobs{jobs: []port.Job{{ID: "j001", Status: port.JobRunning}}}}
	te := &termExec{jobs: jobs, waitLimit: 20 * time.Millisecond}
	res, err := te.Execute(context.Background(), call(`{"command":"long"}`))
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.OK || !strings.Contains(res.Output, "j001") || !strings.Contains(res.Output, "still running") {
		t.Fatalf("res = %+v, want running receipt with task id", res)
	}
	if len(jobs.killed) != 0 {
		t.Fatalf("等待上限到点不该杀进程: killed = %v", jobs.killed)
	}
	if len(jobs.detached) != 1 || jobs.detached[0] != "j001" {
		t.Fatalf("等待上限到点应标曾脱附: detached = %v", jobs.detached)
	}
	if len(jobs.forgot) != 0 {
		t.Fatalf("仍在跑的任务不该清理: forgot = %v", jobs.forgot)
	}
}

// ---------------------------------------------------------------------------
// job_*
// ---------------------------------------------------------------------------

// TestJobStartSpecs job_start 参数映射与缺参校验。
func TestJobStartSpecs(t *testing.T) {
	jobs := &fakeJobs{}
	js := &jobStart{jobs: jobs}
	args := `{"command":"srv","args":["--port","1"],"workdir":"/tmp","timeout_sec":5}`
	res, err := js.Execute(context.Background(), call(args))
	if err != nil || !res.OK || !strings.Contains(res.Output, "j001") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	spec := jobs.started[0]
	if spec.Command != "srv" || len(spec.Args) != 2 || spec.WorkDir != "/tmp" ||
		spec.Timeout != 5*time.Second {
		t.Fatalf("spec = %+v", spec)
	}
	if _, err := js.Execute(context.Background(), call(`{}`)); err == nil {
		t.Fatal("缺 command 应报错")
	}
	if !jobs.started[0].Detached {
		t.Fatal("job_start 应启动即脱附（无前台等待方）")
	}
	// §14 M3 遗留：负 timeout_sec 与相对 workdir 拒收。
	if _, err := js.Execute(context.Background(), call(`{"command":"srv","timeout_sec":-1}`)); err == nil ||
		!strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("负 timeout_sec err = %v, want 拒收", err)
	}
	// 上限：防 Duration 乘法溢出（审查修复）。
	if _, err := js.Execute(context.Background(), call(`{"command":"srv","timeout_sec":9999999999}`)); err == nil ||
		!strings.Contains(err.Error(), "exceeds the upper bound") {
		t.Fatalf("超上限 timeout_sec err = %v, want 拒收", err)
	}
	// 校验与启动同值：带尾空格的绝对路径以 trim 后的值启动（审查修复）。
	if _, err := js.Execute(context.Background(), call(`{"command":"srv","workdir":"/tmp "}`)); err != nil {
		t.Fatalf("带尾空格的根起始 workdir 应接受: %v", err)
	}
	if got := jobs.started[len(jobs.started)-1].WorkDir; got != "/tmp" {
		t.Fatalf("WorkDir = %q, want trim 后的 /tmp", got)
	}
	if _, err := js.Execute(context.Background(), call(`{"command":"srv","workdir":"rel/dir"}`)); err == nil ||
		!strings.Contains(err.Error(), "must be an absolute path") {
		t.Fatalf("相对 workdir err = %v, want 拒收", err)
	}
	// 根起始路径（Windows 无盘符规则）仍接受。
	if _, err := js.Execute(context.Background(), call(`{"command":"srv","workdir":"/tmp"}`)); err != nil {
		t.Fatalf("根起始 workdir 应接受: %v", err)
	}
	if len(jobs.started) != 3 {
		t.Fatalf("非法参数不应启动: started=%d, want 3（两次合法 /tmp + 尾空格 trim）", len(jobs.started))
	}
}

// TestJobListOutput job_list 输出格式与空表提示。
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

// TestJobStatusAndPrefixResolve job_status 精确/前缀解析、未知 ID 报错。
func TestJobStatusAndPrefixResolve(t *testing.T) {
	now := time.Now()
	js := &jobStatus{jobs: &fakeJobs{jobs: []port.Job{{
		ID: "j001", Status: port.JobDone, PID: 7, ExitCode: 0,
		StartedAt: now, EndedAt: now.Add(time.Second),
	}}}}
	res, err := js.Execute(context.Background(), call(`{"id":"j0"}`)) // 唯一前缀
	if err != nil || !res.OK || !strings.Contains(res.Output, "status=done") ||
		!strings.Contains(res.Output, "exit=0") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if _, err := js.Execute(context.Background(), call(`{"id":"j999"}`)); err == nil ||
		!strings.Contains(err.Error(), "no task") {
		t.Fatalf("err = %v", err)
	}
	if _, err := js.Execute(context.Background(), call(`{}`)); err == nil {
		t.Fatal("缺 id 应报错")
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

// TestJobWaitReturnsResult job_wait：等到终态就地回填状态行与日志尾部，
// 不传 timeout_sec 一直等（D189）。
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
	for _, want := range []string{"j001 status=done exit=0 duration=1m30s", "untrusted process output", "line one", "line two"} {
		if !strings.Contains(res.Output, want) {
			t.Fatalf("output = %q, want 含 %q", res.Output, want)
		}
	}
	if len(jobs.runTails) != 1 || jobs.runTails[0] != defaultJobLogsTail {
		t.Fatalf("tails = %v, want [%d]", jobs.runTails, defaultJobLogsTail)
	}
	if len(jobs.forgot) != 1 || jobs.forgot[0] != "j001" {
		t.Fatalf("交付后应清理纯前台任务痕迹: forgot = %v", jobs.forgot)
	}
	// 参数校验：缺 id / 负数 / 超上限。
	if _, err := jw.Execute(context.Background(), call(`{}`)); err == nil {
		t.Fatal("缺 id 应报错")
	}
	if _, err := jw.Execute(context.Background(), call(`{"id":"j001","timeout_sec":-1}`)); err == nil ||
		!strings.Contains(err.Error(), "non-negative") {
		t.Fatalf("负 timeout_sec err = %v, want 拒收", err)
	}
	if _, err := jw.Execute(context.Background(), call(`{"id":"j001","timeout_sec":9999999999}`)); err == nil ||
		!strings.Contains(err.Error(), "exceeds the upper bound") {
		t.Fatalf("超上限 timeout_sec err = %v, want 拒收", err)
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
	res, err := jw.Execute(context.Background(), call(`{"id":"j001","timeout_sec":1}`))
	if err != nil || !res.OK {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if !strings.Contains(res.Output, "still running after waiting 1s") {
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
