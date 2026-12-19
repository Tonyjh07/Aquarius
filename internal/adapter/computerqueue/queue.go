// Package computerqueue 桌面串行槽（§5.24）：进程内只有一条权威队列，读写都排它。
//
// 为什么要有它：鼠标键盘与前台窗口是整台机器共享的一份资源。两个会话同时操作，不排队就会
// 出现「A 拿到快照、B 把窗口换了、A 按在了别处」这类竞态；读与写也走同一条队列，否则读到的
// 快照在写的间隙里就过期了（错误码 STALE_SNAPSHOT 管单份快照，管不了交叉执行）。
//
// 定位：装饰器。装配处把实现包一层再交给工具层，工具与实现互不知道队列存在。
package computerqueue

import (
	"context"
	"encoding/json"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Queue 一条先进先出的互斥队列。
//
// 用 channel 而不是 sync.Mutex：排队的人能带 ctx 取消——界面端断开、用户点了停止时，等待中的
// 调用应该立刻返回，而不是卡到前一个调用自己结束。零值可用。
type Queue struct {
	token chan struct{}
}

// New 新建队列（一个进程一个，装配根持有）。
func New() *Queue { return &Queue{token: make(chan struct{}, 1)} }

// Do 排队执行 fn；排队期间 ctx 取消则直接返回 ctx.Err()。
//
// 不允许嵌套：fn 里再调 Do 会死等（这里就是那个「不死锁」的反面，所以入口只有这一处，
// 装饰器保证实现方法内部不会再排队）。
func (q *Queue) Do(ctx context.Context, fn func()) error {
	select {
	case q.token <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-q.token }()
	if err := ctx.Err(); err != nil {
		return err
	}
	fn()
	return nil
}

// Wrap 给实现套上串行槽，返回同一个端口。c 为 nil 时原样返回 nil。
func Wrap(c port.Computer, q *Queue) port.Computer {
	if c == nil {
		return nil
	}
	if q == nil {
		q = New()
	}
	return &serial{next: c, q: q}
}

// serial 串行化的 Computer：每个方法经队列执行，参数与返回值原样透传。
type serial struct {
	next port.Computer
	q    *Queue
}

func (s *serial) Capabilities() port.ComputerCapabilities { return s.next.Capabilities() }

func (s *serial) Apps(ctx context.Context) (apps []port.ComputerApp, err error) {
	err = s.q.Do(ctx, func() { apps, err = s.next.Apps(ctx) })
	return apps, err
}

func (s *serial) Windows(ctx context.Context, app port.ComputerAppID) (wins []port.ComputerWindow, err error) {
	err = s.q.Do(ctx, func() { wins, err = s.next.Windows(ctx, app) })
	return wins, err
}

func (s *serial) Snapshot(ctx context.Context, req port.ComputerSnapshotRequest) (snap port.ComputerSnapshot, err error) {
	err = s.q.Do(ctx, func() { snap, err = s.next.Snapshot(ctx, req) })
	return snap, err
}

func (s *serial) Act(ctx context.Context, id port.ComputerSnapshotID, el port.ComputerElementID, action string, arg json.RawMessage) (res port.ComputerActResult, err error) {
	err = s.q.Do(ctx, func() { res, err = s.next.Act(ctx, id, el, action, arg) })
	return res, err
}

func (s *serial) Screenshot(ctx context.Context, win port.ComputerWindowID) (img port.Image, err error) {
	err = s.q.Do(ctx, func() { img, err = s.next.Screenshot(ctx, win) })
	return img, err
}

func (s *serial) Screen(ctx context.Context) (img port.Image, err error) {
	err = s.q.Do(ctx, func() { img, err = s.next.Screen(ctx) })
	return img, err
}

var _ port.Computer = (*serial)(nil)
