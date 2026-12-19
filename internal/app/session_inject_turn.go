package app

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// session_inject_turn.go INJECT 的会话侧接缝：Agent 在模型请求边界取当前会话的 steer
// 注入，段提交后由会话持久化并确认回执；steer 入队时让本会话阻塞等待中的前台任务让位。

// takeTurnInjections 取走当前会话待发 steer 注入（INJECT）；目标非当前会话的就地异地
// 落成 RoleInject 节点（已写盘即确认回执）。失败时把尚未处理的项按原序放回队首。
func (s *Session) takeTurnInjections(ctx context.Context) ([]pendingInjection, error) {
	items := s.injectQ.takeSteer()
	if len(items) == 0 {
		return nil, nil
	}
	var current []pendingInjection
	for i, item := range items {
		if item.session != "" && item.session != s.cur.ID {
			if err := s.landElsewhere(ctx, item); err != nil {
				rest := make([]pendingInjection, 0, len(current)+len(items)-i)
				rest = append(rest, current...)
				rest = append(rest, items[i:]...)
				s.injectQ.requeueFront(rest)
				return nil, err
			}
			confirmInjectDone(item.done, nil)
			continue
		}
		current = append(current, item)
	}
	return current, nil
}

// requeueTurnInjections 把尚未送达（未提交/未写盘失败）的项放回队首，不确认回执。
func (s *Session) requeueTurnInjections(items []pendingInjection) {
	s.injectQ.requeueFront(items)
}

// segmentCommitted 含注入的段提交后调用（INJECT）：写入磁盘成功才确认回执；写盘失败
// 把注入放回队列（之后按轮外 RoleInject 节点落）。取消场景也用非取消上下文落盘：
// 已提交段与已随段提交的注入必须保留。
func (s *Session) segmentCommitted(ctx context.Context, _ conversation.Message, items []pendingInjection) error {
	if len(items) == 0 {
		return nil
	}
	if err := s.persist(context.WithoutCancel(ctx)); err != nil {
		s.injectQ.requeueFront(items)
		return err
	}
	for _, it := range items {
		confirmInjectDone(it.done, nil)
	}
	return nil
}

// hasSteerInjections 当前会话是否还有待发 steer 注入（收场前判断是否续跑同一轮）。
func (s *Session) hasSteerInjections() bool {
	return s.injectQ.hasSteerFor(s.cur.ID)
}

// steerWaiterYielder watchingJobs 的可选接口：让某会话当前阻塞等待的前台任务让位。
type steerWaiterYielder interface {
	detachSessionWaiters(conversation.ID)
}

// yieldSteerWaiters 有 steer 项入队（用户引导/改档/steer 注入）时调用：让本会话当前
// 阻塞等待中的前台任务解除挂接后转入后台（不杀进程、一次性无宽限）。按当前会话 ID
// 隔离，不波及其他会话；可在界面线程/生产者 goroutine 调用（不碰 s.cur）。
func (s *Session) yieldSteerWaiters() {
	if s.jobs == nil {
		return
	}
	y, ok := s.jobs.(steerWaiterYielder)
	if !ok {
		return
	}
	id := s.LiveID()
	if id == "" {
		return
	}
	y.detachSessionWaiters(id)
}
