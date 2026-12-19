//go:build windows

package computerwin

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// defaultUIAWatchdog 外层看门狗：单次 UIA 操作（含排队）的最长等待。
// IUIAutomation2 的连接/事务超时是 500ms / 2000ms，这条兜底防 provider 忽略超时。
const defaultUIAWatchdog = 4 * time.Second

// errRequestAbandoned 请求已超时或取消：排队的请求不再执行，已进入闭包的实现
// 在提交状态或发动作前看到它时直接放弃，不产生副作用。
var errRequestAbandoned = errors.New("desktop request abandoned")

type uiaRequest struct {
	fn        func(*uiaClient, func() bool) error
	done      chan struct{}
	err       error
	abandoned atomic.Bool
}

// uiaWorker 一条专用线程加一条串行请求队列。COM 套间是 per-thread 的，goroutine 会迁移，
// 所以初始化、对象创建与所有 UIA 调用都固定在这一条线程上。
type uiaWorker struct {
	ch       chan *uiaRequest
	watchdog time.Duration
}

func newUIAWorker(watchdog time.Duration) *uiaWorker {
	if watchdog <= 0 {
		watchdog = defaultUIAWatchdog
	}
	w := &uiaWorker{ch: make(chan *uiaRequest), watchdog: watchdog}
	go w.loop()
	return w
}

func (w *uiaWorker) loop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var client *uiaClient
	var initErr error
	if err := comInitThread(); err != nil {
		initErr = fmt.Errorf("initialize COM for UI Automation: %w", err)
	} else {
		defer comUninitThread()
		client, initErr = newUIAClient()
		if initErr != nil {
			initErr = fmt.Errorf("create UI Automation client: %w", initErr)
		}
	}
	// 创建失败也要把具体错误回给每个请求，而不是让调用方等到看门狗。
	for req := range w.ch {
		if req.abandoned.Load() {
			req.err = errRequestAbandoned
		} else if initErr != nil {
			req.err = initErr
		} else {
			req.err = req.fn(client, func() bool { return req.abandoned.Load() })
		}
		close(req.done)
	}
}

// do 提交一条 UIA 请求并等待结果；ctx 取消或看门狗到点返回，并把请求标成已放弃。
// 排队等待也在看门狗内：线程卡死在一次 COM 调用上时，后续调用不会一直堵在队列里等到
// ctx 取消。卡在 COM 里的那一次无法中断（不假设取消能打断阻塞调用），但调用方不必等它。
func (w *uiaWorker) do(ctx context.Context, fn func(*uiaClient, func() bool) error) error {
	if err := ctx.Err(); err != nil {
		return ctxErr(err)
	}
	req := &uiaRequest{fn: fn, done: make(chan struct{})}
	timer := time.NewTimer(w.watchdog)
	defer timer.Stop()
	select {
	case w.ch <- req:
	case <-ctx.Done():
		return ctxErr(ctx.Err())
	case <-timer.C:
		return port.ErrComputerUnresponsive
	}
	select {
	case <-req.done:
		return req.err
	case <-ctx.Done():
		req.abandoned.Store(true)
		return ctxErr(ctx.Err())
	case <-timer.C:
		req.abandoned.Store(true)
		return port.ErrComputerUnresponsive
	}
}

func ctxErr(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return port.ErrComputerUnresponsive
	}
	return err
}
