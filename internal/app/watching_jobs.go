package app

import (
	"context"
	"errors"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// watchingJobs 是 port.JobManager 的 watcher 装饰器，也是任务挂接归属的唯一判定处：
// Start 成功即登记 watcher；Wait 先预领终态报告（等待方先拿到就不注入，watcher 先拿到
// 就不重复回填）；等待到上限或界面解除挂接只解除挂接、不杀进程，任务标为曾脱附后由
// watcher 接手；父 ctx 取消（本轮被中止）才终止仍附着的前台任务，已脱附的不受影响。
//
// 终态被等待方当场领走即销账；纯前台任务（从未脱附）交付后清理记录、日志与台账，
// 曾脱附的任务保留。Kill 成功后同样撤销 watcher 并销账。
type watchingJobs struct {
	port.JobManager
	watcher *JobWatcher
	// autoBackground tasks.auto_background：true（缺省）= 等待到上限解除挂接，任务转后台；
	// false = 到点终止并按终态交付（旧前台命令行为）。
	autoBackground bool

	// mu 保护 waiters，并把解除挂接与取消时「是否终止」串行化：否则取消分支刚看到
	// 未脱附、并发的 Detach 又标了曾脱附，前台任务会被误杀。
	mu      sync.Mutex
	waiters map[port.JobID]map[*waitWaiter]struct{}
}

// waitWaiter 一个阻塞中的 Wait 的解除挂接开关：取消即唤醒底层 Wait。
// session 记录等待方所属会话（来自 ctx，INJECT 让位按会话隔离）。
type waitWaiter struct {
	cancel  context.CancelCauseFunc
	session conversation.ID
}

var _ port.JobManager = (*watchingJobs)(nil)

// NewWatchingJobs 给任务管理器套 watcher；jobs 或 watcher 为空时原样返回（测试/未接观察者）。
// autoBackground 可省略，缺省 true（等待上限到点不杀进程）；显式 false 时到点终止任务。
func NewWatchingJobs(jobs port.JobManager, watcher *JobWatcher, autoBackground ...bool) port.JobManager {
	if jobs == nil || watcher == nil {
		return jobs
	}
	enabled := true
	if len(autoBackground) > 0 {
		enabled = autoBackground[0]
	}
	return &watchingJobs{JobManager: jobs, watcher: watcher, autoBackground: enabled}
}

// Start 启动任务并登记 watcher（ctx 里的会话 ID 由 JobWatcher.Watch 取走）。
// 前台任务也登记：等待方没等到终态就脱附时，由同一个 watcher 接手完成报告。
func (w *watchingJobs) Start(ctx context.Context, spec port.JobSpec) (port.Job, error) {
	job, err := w.JobManager.Start(ctx, spec)
	if err != nil {
		return job, err
	}
	w.watcher.Watch(ctx, job.ID, spec)
	return job, nil
}

// Kill 终止任务成功即撤销 watcher：kill 的结果已由调用方拿到，不必再补一条完成报告。
// 已自然结束等 Kill 失败的情况不撤——让 watcher 按终态如实报告。
//
// 撤销前先预领终态：杀进程与 watcher 拿到「任务结束」几乎同时发生，等 Kill 返回再撤，
// 报告可能已经注入并敲醒会话（用户刚叫停的任务又自己多说一轮）。
func (w *watchingJobs) Kill(ctx context.Context, id port.JobID) error {
	release, _ := w.watcher.Claim(id)
	err := w.JobManager.Kill(ctx, id)
	if err != nil {
		release() // 没杀掉：终态仍归 watcher，按实际结果报告
		return err
	}
	w.watcher.Unwatch(id)
	w.watcher.settle(id) // 结果已经回填给调用方，台账不必再提（D264）
	// 曾脱附的任务保留日志与记录（面板与 job_logs 还要查）；纯前台任务被终止后
	// 清理痕迹（Forget 按曾脱附与否自行判断，任务尚在收尾时记下待清）。
	_ = w.JobManager.Forget(context.WithoutCancel(ctx), id)
	return nil
}

// Detach 解除当前等待方的挂接（界面「转后台」）：任务标为曾脱附并继续运行，阻塞中的
// Wait 以运行快照与 ErrJobDetached 立即返回。未知或已终态任务报错。
func (w *watchingJobs) Detach(ctx context.Context, id port.JobID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.JobManager.Detach(ctx, id); err != nil {
		return err
	}
	w.wakeLocked(id)
	return nil
}

// Wait 等终态并预领这次终态报告（D189）：终态当场交给调用方，watcher 不再注入一条内容
// 相同的报告；纯前台任务随即清理痕迹（曾脱附的保留）。
//
// 解除挂接与取消的区别：
//   - 等待上限到点（ctx 期限）或 Detach：只解除挂接、不杀进程，任务转为曾脱附并归还
//     归属（watcher 照常在完成时汇报），返回运行快照与 ErrJobDetached；
//   - 父 ctx 取消（用户中止本轮）：终止仍附着的前台任务（结果随取消不回填、也不注入），
//     已脱附的任务留在后台不受影响，返回 ctx.Err()。
func (w *watchingJobs) Wait(ctx context.Context, id port.JobID) (port.Job, error) {
	if err := ctx.Err(); err != nil {
		return port.Job{}, err
	}
	wctx, wcancel := context.WithCancelCause(ctx)
	defer wcancel(nil)
	sid, _ := port.SessionIDFrom(ctx)
	wl := w.addWaiter(id, wcancel, sid)
	defer w.removeWaiter(id, wl)
	release, claimed := w.watcher.Claim(id)

	j, err := w.JobManager.Wait(wctx, id)
	if err == nil {
		return w.deliverTerminal(j, id, claimed)
	}
	switch {
	case errors.Is(context.Cause(wctx), port.ErrJobDetached):
		return w.detachedSnapshot(id, release, claimed)
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return w.waitLimitReached(id, release, claimed)
	case ctx.Err() != nil:
		return w.cancelWait(ctx, id, release, claimed)
	default:
		release()
		return port.Job{}, err
	}
}

// deliverTerminal 终态已交付：销账并撤销 watcher（纯前台任务的日志/记录/台账由
// 消费结果的一方在读完日志后经 Forget 清理——此时日志还在，不能提前删）。
func (w *watchingJobs) deliverTerminal(j port.Job, id port.JobID, claimed bool) (port.Job, error) {
	// 预领成立表示这次终态不再由 watcher 汇报：结果已经在前台交给模型，销账。
	// 预领没成立（watcher 早一步报过）时那条路径已经自己销过账。
	if claimed {
		w.watcher.settle(id)
	}
	// 终态已定，watcher 不必再等（若任务随后被清理，迟到者不该再记一条等待失败）。
	w.watcher.Unwatch(id)
	return j, nil
}

// detachedSnapshot Detach 已把任务标为曾脱附：以最新快照返回（仍在跑 = 解除挂接；
// 恰好已终态 = 按终态交付，避免这一毫秒的结果两头落空）。
func (w *watchingJobs) detachedSnapshot(id port.JobID, release func(), claimed bool) (port.Job, error) {
	j, err := w.JobManager.Status(context.Background(), id)
	if err != nil {
		release()
		return port.Job{}, err
	}
	if j.Status != port.JobRunning {
		return w.deliverTerminal(j, id, claimed)
	}
	release()
	return j, port.ErrJobDetached
}

// waitLimitReached 等待上限到点：默认标曾脱附（不杀进程）并归还归属，返回运行快照；
// tasks.auto_background=false 时按旧行为终止任务并交付终态。
func (w *watchingJobs) waitLimitReached(id port.JobID, release func(), claimed bool) (port.Job, error) {
	bg := context.Background()
	j, err := w.JobManager.Status(bg, id)
	if err != nil {
		release()
		return port.Job{}, err
	}
	if j.Status != port.JobRunning {
		return w.deliverTerminal(j, id, claimed)
	}
	if !w.autoBackground {
		return w.killAtWaitLimit(id, release, claimed)
	}
	// 经 Detach 统一路径：标曾脱附并唤醒同任务的其他等待方。
	if derr := w.Detach(bg, id); derr != nil {
		// 竞态：到点瞬间任务刚好进入终态——按终态交付。
		if cur, serr := w.JobManager.Status(bg, id); serr == nil && cur.Status != port.JobRunning {
			return w.deliverTerminal(cur, id, claimed)
		}
		release()
		return port.Job{}, derr
	}
	snap, serr := w.JobManager.Status(bg, id)
	if serr != nil {
		release()
		return port.Job{}, serr
	}
	release()
	return snap, port.ErrJobDetached
}

// killAtWaitLimit auto_background=false：等待到点终止仍附着的前台任务，等终态交付。
// 判定与 Kill 在同一把锁内，并发的 Detach 要么先标曾脱附（这里不杀），要么被挡在锁外。
func (w *watchingJobs) killAtWaitLimit(id port.JobID, release func(), claimed bool) (port.Job, error) {
	bg := context.Background()
	w.mu.Lock()
	cur, err := w.JobManager.Status(bg, id)
	if err != nil {
		w.mu.Unlock()
		release()
		return port.Job{}, err
	}
	if cur.Status != port.JobRunning {
		w.mu.Unlock()
		return w.deliverTerminal(cur, id, claimed)
	}
	if cur.Detached {
		w.mu.Unlock()
		return w.detachedSnapshot(id, release, claimed)
	}
	killErr := w.JobManager.Kill(bg, id)
	w.mu.Unlock()
	if killErr != nil {
		if now, serr := w.JobManager.Status(bg, id); serr == nil && now.Status != port.JobRunning {
			return w.deliverTerminal(now, id, claimed)
		}
		release()
		return port.Job{}, killErr
	}
	// 结果由本次等待即时交付：撤销 watcher，别再补一条完成报告。
	w.watcher.Unwatch(id)
	w.watcher.settle(id)
	release()
	j, err := w.JobManager.Wait(bg, id)
	if err != nil {
		return port.Job{}, err
	}
	return j, nil
}

// cancelWait 父 ctx 取消（本轮被中止）：仍附着的前台任务随本轮终止；已脱附的任务
// 留在后台继续，归属归还 watcher。
func (w *watchingJobs) cancelWait(ctx context.Context, id port.JobID, release func(), claimed bool) (port.Job, error) {
	bg := context.Background()
	j, err := w.JobManager.Status(bg, id)
	if err != nil {
		release()
		return port.Job{}, ctx.Err()
	}
	if j.Status != port.JobRunning {
		return w.deliverTerminal(j, id, claimed)
	}
	// 判定与终止在同一把锁里：并发的 Detach 要么先标曾脱附（这里不杀），要么被拦在
	// 锁外（这里已杀，Detach 随后按已终态报错）。
	w.mu.Lock()
	killed := false
	if cur, serr := w.JobManager.Status(bg, id); serr == nil && cur.Status == port.JobRunning && !cur.Detached {
		if kerr := w.JobManager.Kill(bg, id); kerr == nil {
			killed = true
		}
	}
	w.mu.Unlock()
	if !killed {
		release()
		return port.Job{}, ctx.Err()
	}
	// 随本轮终止的任务：结果不回填也不再注入；纯前台痕迹随即清理。
	w.watcher.Unwatch(id)
	w.watcher.settle(id)
	_ = w.JobManager.Forget(bg, id)
	release()
	return port.Job{}, ctx.Err()
}

// addWaiter 登记一个阻塞中的 Wait；解除挂接时经 cancel 唤醒它。
func (w *watchingJobs) addWaiter(id port.JobID, cancel context.CancelCauseFunc, session conversation.ID) *waitWaiter {
	wl := &waitWaiter{cancel: cancel, session: session}
	w.mu.Lock()
	if w.waiters == nil {
		w.waiters = map[port.JobID]map[*waitWaiter]struct{}{}
	}
	set := w.waiters[id]
	if set == nil {
		set = map[*waitWaiter]struct{}{}
		w.waiters[id] = set
	}
	set[wl] = struct{}{}
	w.mu.Unlock()
	return wl
}

// detachSessionWaiters INJECT 让位：对指定会话当前仍在阻塞等待的前台任务解除挂接，
// 唤醒等待方（ErrJobDetached）让 job_wait/job_run 返回带任务 ID 的 running 回执。
// 只处理有等待方、运行中、未脱附的任务；不杀进程，按会话隔离，一次性无宽限。
// 等待方已先领走终态时状态不再是 running，这里跳过（不会重复注入/自触发）。
func (w *watchingJobs) detachSessionWaiters(session conversation.ID) {
	if w == nil || session == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	bg := context.Background()
	for id, set := range w.waiters {
		match := false
		for wl := range set {
			if wl.session == session {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		j, err := w.JobManager.Status(bg, id)
		if err != nil || j.Status != port.JobRunning || j.Detached {
			continue
		}
		if err := w.JobManager.Detach(bg, id); err != nil {
			continue
		}
		w.wakeLocked(id)
	}
}

// removeWaiter 注销等待方（已被唤醒并清掉整组时静默）。
func (w *watchingJobs) removeWaiter(id port.JobID, wl *waitWaiter) {
	w.mu.Lock()
	if set := w.waiters[id]; set != nil {
		delete(set, wl)
		if len(set) == 0 {
			delete(w.waiters, id)
		}
	}
	w.mu.Unlock()
}

// wakeLocked 以 ErrJobDetached 唤醒某任务的全部等待方（调用方持 w.mu）。
func (w *watchingJobs) wakeLocked(id port.JobID) {
	set := w.waiters[id]
	delete(w.waiters, id)
	for wl := range set {
		wl.cancel(port.ErrJobDetached)
	}
}
