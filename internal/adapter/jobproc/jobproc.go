// Package jobproc 实现 port.JobManager（§5.8）：
//   - 后台任务 = 独立进程，stdout/stderr 写入磁盘 <logDir>/<id>.log；
//   - 任务表 v1 内存态（D8），进程内互斥更新（watcher goroutine 写、/jobs 读，过 -race）；
//   - 任务不随会话取消（§10：Start 不绑定调用方 ctx），job_kill 显式终止
//     （Windows 杀进程树 / unix 杀进程组）；Timeout 到点自动终止。
//
// 同步执行 Run（term_exec 路）响应 ctx：取消即终止**直接**子进程并上抛，
// WaitDelay 兜住"孙进程持有输出管道"的拖累（否则会被拖到孙进程退出），
// 输出按 maxRunOutput 限长采集。Run 的 error 只会是 ctx 取消——
// 启动失败/非零退出/管道超时都转 Result{OK:false}（工具侧可回填模型纠正）。
package jobproc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.JobManager = (*Manager)(nil)
var _ port.JobWatcher = (*Manager)(nil)

// logWindow Logs 的读取窗口上限（超大日志只读末尾这一窗口，防爆内存/上下文）。
const logWindow = 1 << 20 // 1MB

// maxRunOutput Run 的输出采集上限：刷屏命令不得吃满内存
// （后续仍有工具保头尾截断与 ToolRunner 的 tool_output_chars 裁剪）。
const maxRunOutput = 4 << 20 // 4MB

// waitDelay Run 等待输出管道关闭的上限：取消后孙进程仍持有管道句柄时，
// 到点强制关管道返回，Run 不会被孙进程拖住。
const waitDelay = 2 * time.Second

// Options 管理器依赖。
type Options struct {
	// Secrets 模型侧密钥读面（SEC-4）：spec 里的密钥引用经它取值。nil = 引用
	// 一律报「用不了」，其余功能照常——任务本身不因为库没装配就跑不起来。
	Secrets port.ModelSecrets
}

// Manager port.JobManager 实现。
type Manager struct {
	logDir  string
	secrets port.ModelSecrets
	mu      sync.Mutex
	byID    map[port.JobID]*jobRec
	seq     int // 任务号序列（日志文件 O_EXCL 占位保证跨进程不撞号）

	// ledgerPath / ledgerMu 未收尾台账（D262）：与日志同目录，进程内串行读写。
	ledgerPath string
	ledgerMu   sync.Mutex

	// watchMu 订阅表（任务面板用）：任务启动与进入终态各广播一次。投递是非阻塞的，
	// 通道满就合并成一次——订阅者慢不该拖住收割者，漏掉的那次由下一次变更补上。
	watchMu  sync.Mutex
	watchers map[chan<- struct{}]struct{}

	closed bool // Close 之后不再接收新任务（台账写入不受影响：收尾要靠台账）
}

// jobRec 单个任务的运行时记录（除日志句柄外，字段均在 Manager.mu 下更新）。
type jobRec struct {
	job      port.Job
	logPath  string
	cmd      *exec.Cmd
	logFile  *os.File
	killed   bool // 显式 Kill（区分自然退出）
	timedOut bool // Timeout 到点终止
	// timer Timeout 的定时器（无超时任务为 nil）。由收割者 Stop：任务早退之后
	// 该定时器已经没有意义，留着只是白占一个 timer。
	timer *time.Timer
	// done 进入终态时关闭（D189）：Wait 阻塞在这个 channel 上，而不是让调用方
	// 定时间去问 Status——收割者本来就知道进程什么时候退出。
	done chan struct{}
}

// New 创建任务管理器并确保日志目录存在。
func New(logDir string, opts Options) (*Manager, error) {
	if strings.TrimSpace(logDir) == "" {
		return nil, errors.New("log directory is empty")
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, fmt.Errorf("create log directory %s: %w", logDir, err)
	}
	return &Manager{
		logDir:     logDir,
		secrets:    opts.Secrets,
		byID:       map[port.JobID]*jobRec{},
		ledgerPath: ledgerPathFor(logDir),
	}, nil
}

// Start 后台启动任务：独立进程 + 日志写入磁盘，返回即刻快照（Status=running）。
// 不绑定调用方 ctx（§10：会话取消不影响后台任务）；spec.Timeout>0 到点自动终止。
func (m *Manager) Start(ctx context.Context, spec port.JobSpec) (port.Job, error) {
	if err := ctx.Err(); err != nil {
		return port.Job{}, err
	}
	if strings.TrimSpace(spec.Command) == "" {
		return port.Job{}, errors.New("missing command")
	}
	// 引用在锁外解析：读库是文件 IO，不该占着登记表；解析失败也不该留下一个空日志文件。
	resolved, err := m.resolveSpec(ctx, spec)
	if err != nil {
		return port.Job{}, err
	}
	// 关停闸门与登记在同一个临界区里：Close 之后不再起新进程（工具调用都发生在主循环
	// 里，关停后不该再有），而「放行检查」与「登记进 byID」隔开就会留一个窗口——Close
	// 正好落在中间时，管理器已关闭、进程却在跑且无人收尸（台账写进一个正在收尾的目录）。
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return port.Job{}, errors.New("job manager is closed")
	}
	id, logPath, logFile, err := m.allocLog()
	if err != nil {
		m.mu.Unlock()
		return port.Job{}, err
	}
	cmd := exec.Command(resolved.Command, resolved.Args...)
	applySpec(cmd, resolved)
	setupProc(cmd) // unix 独立进程组（killTree 连子进程终止）；windows 控制台窗压制（D118）+ cmd/c 原始命令行
	cmd.Stdout, cmd.Stderr = logFile, logFile
	// 日志头行先于启动写入（§14 M3 遗留：Start 后写会排在子进程输出之后）。
	_, _ = fmt.Fprintf(logFile, "$ %s\n", commandLine(spec))
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		_ = logFile.Close()
		_ = os.Remove(logPath)
		return port.Job{}, fmt.Errorf("start %s: %w", spec.Command, err)
	}
	rec := &jobRec{
		job:     port.Job{ID: id, Spec: spec, Status: port.JobRunning, PID: cmd.Process.Pid, StartedAt: time.Now()},
		logPath: logPath,
		cmd:     cmd,
		logFile: logFile,
		done:    make(chan struct{}),
	}
	if spec.Timeout > 0 {
		// 定时器交给收割者 Stop：任务早退后不该再留一个必然空转的 timer。
		rec.timer = time.AfterFunc(spec.Timeout, func() { m.expire(rec) })
	}
	m.byID[id] = rec
	m.mu.Unlock()
	sid, _ := port.SessionIDFrom(ctx)
	entry := ledgerEntry{
		ID:        id,
		Session:   sid,
		Command:   spec.Command,
		Args:      spec.Args,
		WorkDir:   spec.WorkDir,
		StartedAt: rec.job.StartedAt,
		PID:       cmd.Process.Pid,
		LogPath:   logPath,
	}
	if spec.Timeout > 0 {
		entry.Deadline = rec.job.StartedAt.Add(spec.Timeout)
	}
	// 台账先于收割写：极短任务可能立刻进终态，晚写会留下一条永远抹不掉的假条目。
	m.addLedger(entry)
	go m.wait(rec)
	m.notify() // 任务表多了一条：面板据此重取快照（不等下一次轮询）
	return m.snap(rec), nil
}

// Run 同步执行（term_exec 路）：限长采集合并输出，ctx 取消即终止直接子进程。
// 退出码非 0 / 启动失败 / 输出管道被孙进程拖到 WaitDelay → Result{OK:false}
// （§10 交模型自行纠正）；error 只留给 ctx 取消（装配级，Runner/Agent 据此归类）。
func (m *Manager) Run(ctx context.Context, spec port.JobSpec) (tool.Result, error) {
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	if strings.TrimSpace(spec.Command) == "" {
		return tool.Result{OK: false, Err: "missing command"}, nil
	}
	resolved, rerr := m.resolveSpec(ctx, spec)
	if rerr != nil {
		return tool.Result{}, rerr // 引用用不了：整条不执行，错误点名到具体密钥
	}
	cmd := exec.CommandContext(ctx, resolved.Command, resolved.Args...)
	applySpec(cmd, resolved)
	setupProc(cmd)
	cmd.WaitDelay = waitDelay
	buf := &capBuffer{max: maxRunOutput}
	cmd.Stdout, cmd.Stderr = buf, buf // 同一实例：exec 保证对可比较 writer 串行 Write
	// 取消只终止直接子进程（如 cmd/sh），孙进程可能残留——v1 接受，整树终止由
	// Start + killTree 承担；但孙进程持有输出管道不再拖住返回（WaitDelay 兜底）。
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return tool.Result{}, ctxErr
	}
	out := buf.String()
	if err != nil {
		// 直接子进程已退出、管道被孙进程拖到 WaitDelay：按进程退出状态结算。
		if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil {
			if cmd.ProcessState.Success() {
				return tool.Result{OK: true, Output: out}, nil
			}
			return tool.Result{
				OK:     false,
				Output: out,
				Err:    fmt.Sprintf("exit code %d", cmd.ProcessState.ExitCode()),
			}, nil
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return tool.Result{
				OK:     false,
				Output: out,
				Err:    fmt.Sprintf("exit code %d", ee.ExitCode()),
			}, nil
		}
		return tool.Result{OK: false, Output: out, Err: "start: " + err.Error()}, nil
	}
	return tool.Result{OK: true, Output: out}, nil
}

// capBuffer 限长输出缓冲：写满即丢弃后续数据并置截断标记。
// Stdout/Stderr 为同一实例时，exec 保证 Write 串行调用，无需加锁。
type capBuffer struct {
	buf       strings.Builder
	max       int
	truncated bool
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.truncated {
		return len(p), nil
	}
	if remain := b.max - b.buf.Len(); len(p) > remain {
		b.buf.Write(p[:remain])
		b.truncated = true
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}

// String 采集到的内容（按 D41 解码为 UTF-8）；发生截断时附标注
// （不可信输出只作文本回填，§9）。
func (b *capBuffer) String() string {
	out := decodeOutput(b.buf.String())
	if b.truncated {
		return out + "\n...[output exceeded the capture cap, truncated]"
	}
	return out
}

// List 按启动时间升序返回全部任务快照。
func (m *Manager) List(ctx context.Context) ([]port.Job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	out := make([]port.Job, 0, len(m.byID))
	for _, r := range m.byID {
		out = append(out, r.job)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Status 返回任务快照；未知任务报错。
func (m *Manager) Status(ctx context.Context, id port.JobID) (port.Job, error) {
	if err := ctx.Err(); err != nil {
		return port.Job{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		return port.Job{}, fmt.Errorf("no task %s", id)
	}
	return r.job, nil
}

// Logs 返回任务日志：tail>0 取末尾 N 行；tail<=0 取末尾 logWindow 字节窗口。
// 任务在表内但日志尚未写入（极小窗口）返回空串。
func (m *Manager) Logs(ctx context.Context, id port.JobID, tail int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	r, ok := m.byID[id]
	path := ""
	if ok {
		path = r.logPath
	}
	m.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("no task %s", id)
	}
	text, truncated, err := readLogWindow(path)
	if err != nil {
		return "", fmt.Errorf("read log %s: %w", id, err)
	}
	if tail > 0 {
		text = tailLines(text, tail, truncated)
	}
	if truncated {
		text = "...[log exceeds the read window, tail only]\n" + text
	}
	return text, nil
}

// readLogWindow 读日志末尾窗口（超过 logWindow 只读尾部），返回按 D41 解码的文本与
// 是否被窗口截断；文件不存在返回空串。
func readLogWindow(path string) (text string, truncated bool, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	size := fi.Size()
	if size == 0 {
		return "", false, nil
	}
	var start int64
	if size > logWindow {
		start = size - logWindow
	}
	buf := make([]byte, size-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return "", false, err
	}
	return decodeOutput(string(buf)), start > 0, nil
}

// tailLines 取文本末尾 n 行。truncated 表示窗口起点截断了一行，先丢掉被截断的那行再数。
func tailLines(text string, n int, truncated bool) string {
	// 先去掉行尾换行，避免 split 出空尾行挤占名额。
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n")
	if truncated && len(lines) > 0 {
		lines = lines[1:]
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// Kill 显式终止任务（杀进程树/组）；未知任务或已结束报错。
func (m *Manager) Kill(ctx context.Context, id port.JobID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	r, ok := m.byID[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("no task %s", id)
	}
	if r.job.Status != port.JobRunning {
		m.mu.Unlock()
		return fmt.Errorf("task %s already finished (%s)", id, r.job.Status)
	}
	r.killed = true // 先置位：killTree 成功与 wait 收割存在竞态，须让 wait 看见
	m.mu.Unlock()
	if err := killTree(r.cmd); err != nil {
		m.mu.Lock()
		st := r.job.Status
		if st == port.JobRunning {
			r.killed = false // 终止失败：撤销标记，按进程自然结局记状态
		}
		m.mu.Unlock()
		if st != port.JobRunning {
			return nil // 检查后进程已自然结束：终止目的已达（幂等成功）
		}
		return fmt.Errorf("kill %s: %w", id, err)
	}
	return nil
}

// closeGrace Close 等收割者收尾的总上限：收割剩下的只是「写一行日志 + 写一次台账」，
// 正常是毫秒级；给到秒级只为兜住磁盘卡顿，超时就不再等（下次启动对账兜底）。
const closeGrace = 3 * time.Second

// Close 关停任务管理器（幂等）：**不杀仍在跑的任务**（§10：任务不随会话/程序退出而终止，
// 下次启动按台账对账），只等已经进入终态的收割者把手上的事做完再返回。
//
// 不等仍在跑的任务：该任务的收割者还挂在 cmd.Wait 上，等该任务等于把「退出」拖成「任务时长」。
// 台账里那条 running 正是下次启动要说的事实，不需要在这里补。
//
// 等这一步的理由是**退出后不能再写 jobs 目录**：收割者在 cmd.Wait 返回之后才写退出行、
// 关日志句柄、标台账终态（D264），而关停往往就在这一刻发生——不等，写盘会落在 Close
// 返回之后（测试里表现为 TempDir 清理报「目录非空」，真机上则是把台账写进一个已经在
// 收尾的目录）。
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	// 只收已进终态的记录：这些记录的收割者正在收尾，done 马上就会关（wait 里 close 在
	// markFinished 之后，所以等到 done 就等于台账已写盘）。
	pending := make([]chan struct{}, 0, len(m.byID))
	for _, r := range m.byID {
		if r.job.Status != port.JobRunning {
			pending = append(pending, r.done)
		}
	}
	m.mu.Unlock()
	if len(pending) == 0 {
		return
	}

	deadline := time.After(closeGrace)
	for _, ch := range pending {
		select {
		case <-ch:
		case <-deadline:
			return
		}
	}
}

// allocLog 分配任务号并以 O_EXCL 原子占位日志文件：
// 序号跨进程重启从 1 重来时遇到旧日志自动跳号，且并发进程互不撞号。
//
// **调用方须持有 m.mu**（Start 把关停闸门、占位与登记放在同一个临界区里）：
// 这里只管文件占位，不再自己加锁。
func (m *Manager) allocLog() (port.JobID, string, *os.File, error) {
	for {
		m.seq++
		id := port.JobID(fmt.Sprintf("j%03d", m.seq))
		p := filepath.Join(m.logDir, string(id)+".log")
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // 日志可能含敏感命令输出：仅属主可读
		if errors.Is(err, fs.ErrExist) {
			continue // 上一进程留下的同号日志：跳号
		}
		if err != nil {
			return "", "", nil, fmt.Errorf("reserve log %s: %w", p, err)
		}
		return id, p, f, nil
	}
}

// expire Timeout 到点终止（终态记 failed；已结束则不动作）；
// 终止失败写入日志（否则任务会永远显示 running 且无人知晓超时未生效）。
func (m *Manager) expire(r *jobRec) {
	m.mu.Lock()
	if r.job.Status != port.JobRunning {
		m.mu.Unlock()
		return
	}
	r.timedOut = true
	m.mu.Unlock()
	if err := killTree(r.cmd); err != nil {
		_, _ = fmt.Fprintf(r.logFile, "[failed to kill on timeout: %v]\n", err)
	}
}

// wait 收割子进程：置终态与退出码、写退出标记行、关闭日志句柄。
// 终态优先级：超时(failed) > 显式 Kill(killed) > 退出码（0=done，非 0=failed）。
func (m *Manager) wait(r *jobRec) {
	err := r.cmd.Wait()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = -1
		}
	}
	status := port.JobDone
	if code != 0 {
		status = port.JobFailed
	}
	m.mu.Lock()
	switch {
	case r.timedOut:
		status = port.JobFailed
	case r.killed:
		status = port.JobKilled
	}
	r.job.Status = status
	r.job.ExitCode = code
	r.job.EndedAt = time.Now()
	done := r.done
	timer := r.timer
	m.mu.Unlock()
	// 进程已经退出：超时定时器不必再触发（触发后被 Status 守卫吃掉，纯属空转）。
	if timer != nil {
		timer.Stop()
	}
	_, _ = fmt.Fprintf(r.logFile, "[exit code=%d status=%s]\n", code, status)
	_ = r.logFile.Close()
	// 只标状态不抹条目（D264）：删的条件是报告送达，不是进程退出。
	m.markFinished(r.job.ID, status, code, r.job.EndedAt)
	// 终态已写进 job 并释放锁：此处关闭 = 唤醒所有 Wait（close 是同步点，
	// 醒来后取快照必然看得到终态）。
	close(done)
	m.notify() // 状态变了：面板按事件刷新，任务表本身仍是唯一事实源
}

// Watch 登记任务表变更订阅（port.JobWatcher）：任务启动与进入终态各投一次信号。
//
// 投递在 watchMu 内非阻塞完成：订阅者是一个界面帧循环，它卡住不该让收割者的
// 退出收尾（写日志、写台账、关 done）跟着卡。返回的 cancel 幂等。
func (m *Manager) Watch(ch chan<- struct{}) (cancel func()) {
	if ch == nil {
		return func() {}
	}
	m.watchMu.Lock()
	if m.watchers == nil {
		m.watchers = make(map[chan<- struct{}]struct{}, 1)
	}
	m.watchers[ch] = struct{}{}
	m.watchMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			m.watchMu.Lock()
			delete(m.watchers, ch)
			m.watchMu.Unlock()
		})
	}
}

// notify 广播一次「任务表变了」：每个订阅者投一次非阻塞信号，通道满即合并。
func (m *Manager) notify() {
	m.watchMu.Lock()
	defer m.watchMu.Unlock()
	for ch := range m.watchers {
		select {
		case ch <- struct{}{}:
		default: // 已有一个未消费的信号：这一次与它合并，不必排队
		}
	}
}

// Wait 阻塞到任务进入终态并返回最终快照（D189）；已结束立即返回。
// 不设端口级超时——等待时长由 ctx 决定，取消返回 ctx.Err()。
func (m *Manager) Wait(ctx context.Context, id port.JobID) (port.Job, error) {
	if err := ctx.Err(); err != nil {
		return port.Job{}, err
	}
	m.mu.Lock()
	r, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return port.Job{}, fmt.Errorf("no task %s", id)
	}
	select {
	case <-r.done:
		return m.snap(r), nil
	case <-ctx.Done():
		return port.Job{}, ctx.Err()
	}
}

// snap 在锁内取任务快照。
func (m *Manager) snap(r *jobRec) port.Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return r.job
}

// applySpec 应用 JobSpec：env 追加（键排序保证确定性）、cwd 缺省家目录
// （§5.8：进程 cwd，不是"工作区"）。
func applySpec(cmd *exec.Cmd, spec port.JobSpec) {
	if len(spec.Env) > 0 {
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		env := os.Environ()
		for _, k := range keys {
			env = append(env, k+"="+spec.Env[k])
		}
		cmd.Env = env
	}
	dir := spec.WorkDir
	if dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dir = home
		}
	}
	cmd.Dir = dir
}

// commandLine 日志头的命令行展示（含参数引用）。
func commandLine(spec port.JobSpec) string {
	parts := make([]string, 0, 1+len(spec.Args))
	parts = append(parts, spec.Command)
	for _, a := range spec.Args {
		if strings.ContainsAny(a, " \t\"") {
			parts = append(parts, strconv.Quote(a))
		} else {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ")
}
