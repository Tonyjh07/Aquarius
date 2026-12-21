package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 任务完成报告参数（D189）：终态取最后 50 行日志，注入重试参数见 injectretry.go。
const (
	jobReportLogTail = 50
)

// JobWatcher 后台任务收尾观察者（D150/D189）：把「任务结束」变成一条 job: 注入，
// 并在界面空闲时敲醒会话。
//
// 这里**没有轮询、没有退避**：任务何时结束是确定事件，JobManager.Wait 由进程收割者
// 在写终态时唤醒（D189）。需要「定时看某个外部状态」的是观察器，不是这里。
//
// 并发（§7.5）：Watch/Unwatch/Claim/CancelSession 可在会话 goroutine 调用；每条
// watcher 在自己的 goroutine 里只等 Wait 并读 Status/Logs，**不碰会话树**——实现仍经
// port.Injector 回到会话 goroutine。Close 取消全部并等待，避免测试/长驻场景泄漏。
type JobWatcher struct {
	jobs   port.JobReader
	inject func() port.Injector
	// bus 信号总线（BUS）：非 nil 时终态报告经总线发布（按订阅投递、写流水，Await 等写盘
	// 回执）；nil 时保持旧直接注入路径（测试与未接总线的装配）。
	bus    port.SignalBus
	wake   func()
	landed func(port.JobID)
	log    port.Log
	// Notify 是否注入完成报告（tasks.notify；nil = 开）。关 = 后台完成不注入，
	// 任务记录仍留表供 job_wait / job_list / job_logs 查询。
	notify *bool

	sleep func(ctx context.Context, d time.Duration) bool

	root   context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	watches map[port.JobID]*jobEntry
	closed  bool
	wg      sync.WaitGroup
}

// jobEntry 一条 watcher 的运行时状态。
type jobEntry struct {
	session conversation.ID // 启动任务的会话；空 = 不绑定（测试/直接装配）
	cancel  context.CancelFunc

	mu      sync.Mutex
	claimed bool // 前台 job_wait 已预领这次终态报告
	taken   bool // 终态归属已定（watcher 报 or 前台领走），只判一次
}

// claim 预领终态报告（前台 job_wait 用）：返回 false = 归属已定（watcher 已经
// 报过了），前台照常拿结果即可。
func (e *jobEntry) claim() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.taken {
		return false
	}
	e.claimed = true
	return true
}

// release 归还预领（前台没等到终态就放弃了，报告仍该由 watcher 发）。
func (e *jobEntry) release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.taken {
		e.claimed = false
	}
}

// discard 无条件判定「不必再报」：叫停成功后结果已由调用方拿到，即使 watcher 恰好
// 也等到了终态（进程被杀与撤销 watcher 挨得很近），也不能再注入一条完成报告。
func (e *jobEntry) discard() {
	e.mu.Lock()
	e.taken = true
	e.mu.Unlock()
}

// takeByWatcher 判 watcher 是否该发报告：被前台预领或已被别人定过归属时不发。
func (e *jobEntry) takeByWatcher() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.taken || e.claimed {
		e.taken = true
		return false
	}
	e.taken = true
	return true
}

// JobWatcherOptions 依赖（全部由装配根注入）。
type JobWatcherOptions struct {
	Jobs port.JobReader
	// Injector 延迟取注入端口（会话在工具装配之后才建好）；返回 nil = 正在退出，丢弃。
	Injector func() port.Injector
	// Bus 信号总线（BUS）：非 nil 时终态报告经总线发布（订阅、流水、dead letter）；nil 走旧注入。
	Bus port.SignalBus
	// Wake 完成报告注入后的空闲唤醒（D167）；nil = 只注入不唤醒（测试/无 UI）。
	Wake func()
	// Landed 报告已送达并写入磁盘后的回调（D264）：装配根用该回调从台账销账。nil = 不销账
	// （测试、未接对账的装配），条目会留给下次启动对账。
	Landed func(id port.JobID)
	// Notify tasks.notify（TASK）：nil = 开（注入完成报告）；显式 false = 不注入，
	// 终态仍留在任务表供查询，同时把台账清零（不再报告）。
	Notify *bool
	// Log watcher 失败、报告未送达等运行日志（D276，上下文固定 job）；nil = 丢弃。
	Log port.Log
	// Sleep 覆盖注入重试的等待（测试用；nil = 可取消的 time.Sleep）。
	Sleep func(ctx context.Context, d time.Duration) bool
}

// NewJobWatcher 创建任务收尾观察者。
func NewJobWatcher(opts JobWatcherOptions) *JobWatcher {
	sleep := opts.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	root, cancel := context.WithCancel(context.Background())
	return &JobWatcher{
		jobs:    opts.Jobs,
		inject:  opts.Injector,
		bus:     opts.Bus,
		wake:    opts.Wake,
		landed:  opts.Landed,
		log:     opts.Log,
		notify:  opts.Notify,
		sleep:   sleep,
		root:    root,
		cancel:  cancel,
		watches: map[port.JobID]*jobEntry{},
	}
}

// Watch 登记一条后台任务（D189）：ctx 只用来取启动会话，watcher 自身用脱离 Turn
// 的 context——job_run 的 ctx 在轮末会被取消，直接沿用会立刻停摆。
func (p *JobWatcher) Watch(ctx context.Context, id port.JobID, _ port.JobSpec) {
	if p == nil || p.jobs == nil || id == "" {
		return
	}
	sid, _ := port.SessionIDFrom(ctx)
	wctx, cancel := context.WithCancel(p.root)
	e := &jobEntry{session: sid, cancel: cancel}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		cancel()
		return
	}
	if old, ok := p.watches[id]; ok {
		old.cancel() // 重复登记：旧 watcher 让位（正常路径不会发生）
	}
	p.watches[id] = e
	p.wg.Add(1)
	p.mu.Unlock()
	go p.run(wctx, id, e)
}

// Unwatch 撤销一条 watcher；未知任务静默。job_kill 成功后由 JobManager 装饰器调用。
func (p *JobWatcher) Unwatch(id port.JobID) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if w, ok := p.watches[id]; ok {
		delete(p.watches, id)
		w.discard() // 定归属：watcher 若已取到终态也不再注入
		w.cancel()
	}
	p.mu.Unlock()
}

// Claim 预领某任务的终态报告（D189，前台 job_wait 用）：前台自己会把这个结果交给
// 模型，watcher 就不必再补一条重复的完成报告。返回值 claimed 为 false 表示归属已定
// （watcher 先一步报了，或预领失败），release 是归还函数——前台没等到终态
// （超时/取消）时应调用该归还函数，让 watcher 照常汇报。
func (p *JobWatcher) Claim(id port.JobID) (release func(), claimed bool) {
	if p == nil {
		return func() {}, false
	}
	p.mu.Lock()
	e, ok := p.watches[id]
	p.mu.Unlock()
	if !ok || !e.claim() {
		return func() {}, false
	}
	return e.release, true
}

// CancelSession 撤销某会话的全部 watcher（D262）：删除会话与关停时调用。切换不撤——
// 报告按归属异地送达，watcher 的生命周期跟任务走（D261）。空 id 不动作。
func (p *JobWatcher) CancelSession(id conversation.ID) {
	if p == nil || id == "" {
		return
	}
	p.mu.Lock()
	for jid, w := range p.watches {
		if w.session == id {
			delete(p.watches, jid)
			w.cancel()
		}
	}
	p.mu.Unlock()
}

// Close 取消全部 watcher 并等待退出（幂等）。装配根在 UI 关闭之前 defer 调用。
func (p *JobWatcher) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	for jid, w := range p.watches {
		delete(p.watches, jid)
		w.cancel()
	}
	p.mu.Unlock()
	p.cancel()
	p.wg.Wait()
}

// run 一条 watcher：阻塞等终态，到了才投递一条 job: 注入——不轮询、不猜节奏。
func (p *JobWatcher) run(ctx context.Context, id port.JobID, e *jobEntry) {
	defer p.wg.Done()
	defer p.forget(id, e)
	j, err := p.jobs.Wait(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			return // 撤销/关停：不再汇报
		}
		p.logf(port.LogWarn, "log.job.wait_failed", "log.act.stop_watch", "id", id, "err", err)
		return
	}
	if !e.takeByWatcher() {
		return // 前台 job_wait 已经把这个结果交给模型了
	}
	if !p.notifyEnabled() {
		p.settle(id) // 不再注入：台账清零，但任务表与日志保留供查询
		return
	}
	p.report(ctx, id, j, e.session)
}

// forget 从表里移除自己（只删指针身份相同的项，防旧 watcher 误删新登记）。
func (p *JobWatcher) forget(id port.JobID, e *jobEntry) {
	p.mu.Lock()
	if cur, ok := p.watches[id]; ok && cur == e {
		delete(p.watches, id)
	}
	p.mu.Unlock()
}

// report 组装并投递终态报告。正文进模型上下文，按硬规则用英文；日志段是不可信
// 进程输出，在正文里单独围栏（D167，投影层仍按 job: → system）。
func (p *JobWatcher) report(ctx context.Context, id port.JobID, j port.Job, session conversation.ID) {
	source := "job:" + string(id)
	ended := j.EndedAt
	if ended.IsZero() {
		ended = time.Now()
	}
	dur := time.Duration(0)
	if !j.StartedAt.IsZero() {
		dur = ended.Sub(j.StartedAt)
		if dur < 0 {
			dur = 0
		}
	}
	var b strings.Builder
	b.WriteString(modeltext.JobReport(string(id), string(j.Status), j.ExitCode, dur.Round(time.Second).String()))
	logs, err := p.jobs.Logs(ctx, id, jobReportLogTail)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		p.logf(port.LogWarn, "log.job.log_unreadable", "log.act.report_without_log",
			"id", id, "err", err)
		logs = ""
	}
	logs = strings.TrimRight(logs, "\n")
	if strings.TrimSpace(logs) == "" {
		b.WriteString(modeltext.JobLogEmpty)
	} else {
		b.WriteString(modeltext.JobLogNote)
		b.WriteString(modeltext.InjectFenceOpen(modeltext.EscapeFenceAttr(source)) + "\n")
		// 日志是外部进程写的：正文里的闭合标签必须中和，否则一行日志就能提前收尾，
		// 把后面伪装成宿主说明（D170）。报告整体是宿主事实，装配层不会再包一层。
		b.WriteString(modeltext.NeutralizeFence(logs))
		b.WriteString("\n" + modeltext.InjectFenceClose)
	}
	if ctx.Err() != nil {
		return // 关停已撤销 watcher：报告不再实现
	}
	parts := []conversation.Part{{Kind: conversation.PartText, Text: b.String()}}
	if p.bus != nil {
		// 总线路径（BUS）：按任务终态发 job.done / job.failed；Await 等写盘回执再销账。
		sig := port.Signal{
			Topic:   jobSignalTopic(j.Status),
			Source:  source,
			Trust:   port.TrustHost, // 状态/退出码/耗时是宿主事实（D170）；日志段已在正文里单独围栏
			Parts:   parts,
			At:      ended,
			Session: session,
			Await:   true,
		}
		if !p.publishSignal(ctx, id, sig) {
			return
		}
		p.settle(id)
		return
	}
	in := port.Injection{
		Source:  source,
		Trust:   port.TrustHost, // 状态/退出码/耗时是宿主事实（D170）；日志段已在正文里单独围栏
		Parts:   parts,
		Session: session,
	}
	if !p.deliver(ctx, id, in) {
		return
	}
	// 报告已送达并写入磁盘，这时才从台账销账（D264）：销早了，退出时那一段「任务已结束、
	// 报告还在路上」就既没有报告、也没有对账。
	p.settle(id)
	if p.wake != nil {
		p.wake()
	}
}

// notifyEnabled 后台完成注入是否开启（键缺失 = 开）。
func (p *JobWatcher) notifyEnabled() bool {
	return p.notify == nil || *p.notify
}

// settle 报告送达后抹掉台账条目（D264）；未接台账（测试/无对账装配）时跳过。
func (p *JobWatcher) settle(id port.JobID) {
	if p.landed != nil {
		p.landed(id)
	}
}

// deliver 投递报告；队列满时做有限重试（任务已结束，丢一条就没人再报）。
func (p *JobWatcher) deliver(ctx context.Context, id port.JobID, in port.Injection) bool {
	if p.inject == nil {
		p.logf(port.LogWarn, "log.job.report_no_injector", "log.act.dropped", "id", id)
		return false
	}
	inj := p.inject()
	if inj == nil {
		p.logf(port.LogInfo, "log.job.report_closed", "log.act.dropped", "id", id)
		return false
	}
	// 有回执能力的实现就等送达（D264），否则退回「入队即算送走」——测试替身与旧装配
	// 都没有回执，行为与改动前一致。
	r := injectRetry{
		getInj:   func() port.Injector { return inj },
		lander:   true,
		attempts: injectAttempts,
		step:     injectRetryStep,
		sleep:    p.sleep,
	}
	ok, err := r.deliver(ctx, in)
	if !ok && err != nil {
		p.logf(port.LogWarn, "log.job.report_failed", "log.act.dropped", "id", id, "err", err)
	}
	return ok
}

// jobSignalTopic 任务终态对应的话题：正常完成 job.done，其余（失败/被终止）job.failed。
func jobSignalTopic(status port.JobStatus) string {
	if status == port.JobDone {
		return port.SignalJobDone
	}
	return port.SignalJobFailed
}

// publishSignal 经总线发布一条任务收尾信号：投递失败按既有次数与步进退避重试，耗尽记
// 运行日志（与旧注入路径同一个日志键，消费方不用改）。
func (p *JobWatcher) publishSignal(ctx context.Context, id port.JobID, sig port.Signal) bool {
	var err error
	for attempt := 0; attempt < injectAttempts; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		err = p.bus.Publish(ctx, sig)
		if err == nil {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		if attempt+1 < injectAttempts && !p.sleep(ctx, time.Duration(attempt+1)*injectRetryStep) {
			return false
		}
	}
	if err != nil {
		p.logf(port.LogWarn, "log.job.report_failed", "log.act.dropped", "id", id, "err", err)
	}
	return false
}

// logf 一条运行日志：上下文固定 job（任务观察者只管任务收尾）。
func (p *JobWatcher) logf(lv port.LogLevel, event, act string, kv ...any) {
	if p.log == nil {
		return
	}
	p.log(lv, "job", event, act, kv...)
}

// sleepCtx 可被 ctx 提前唤醒的等待。
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
