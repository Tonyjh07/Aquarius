package app

import (
	"context"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// injectionQueue 注入待实现队列（INJECT）：外部生产者从任意 goroutine 非阻塞入队，
// 会话 goroutine 在轮外排空点或 Turn 请求边界按投递档位取用。用互斥切片而不是 channel：
// 轮内取用需要**按档位筛选**（只取 steer、保留 queue 的到达序），channel 做不到不丢序的筛选。
type injectionQueue struct {
	mu    sync.Mutex
	items []pendingInjection
}

func newInjectionQueue() *injectionQueue { return &injectionQueue{} }

// push 非阻塞入队；满（injectQueueCap）立即失败，由调用方退避重试。
func (q *injectionQueue) push(item pendingInjection) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) >= injectQueueCap {
		return false
	}
	q.items = append(q.items, item)
	return true
}

// popFront 取最早的一条；空返回 false。
func (q *injectionQueue) popFront() (pendingInjection, bool) {
	if q == nil {
		return pendingInjection{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return pendingInjection{}, false
	}
	it := q.items[0]
	q.items = q.items[1:]
	return it, true
}

// len 当前待实现条数（测试与容量断言用）。
func (q *injectionQueue) len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// takeSteer 取走全部 steer 档项（保持到达序）；queue 项原样留队。
func (q *injectionQueue) takeSteer() []pendingInjection {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	var out, rest []pendingInjection
	for _, it := range q.items {
		if it.delivery == port.DeliverySteer {
			out = append(out, it)
			continue
		}
		rest = append(rest, it)
	}
	if len(out) == 0 {
		return nil
	}
	q.items = rest
	return out
}

// hasSteerFor 是否有目标为当前会话（含未指定目标）的待发 steer 项。
func (q *injectionQueue) hasSteerFor(session conversation.ID) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range q.items {
		if it.delivery != port.DeliverySteer {
			continue
		}
		if it.session == "" || it.session == session {
			return true
		}
	}
	return false
}

// requeueFront 把尚未送达的项按原到达序放回队首（失败退回用）：它们比在途期间新到的
// 项更早到达，必须排在新项前面。不受 injectQueueCap 限制——退回是安全性兜底，不能因
// 为期间队列被填满就把已取走的注入丢掉。
func (q *injectionQueue) requeueFront(items []pendingInjection) {
	if q == nil || len(items) == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	next := make([]pendingInjection, 0, len(items)+len(q.items))
	next = append(next, items...)
	next = append(next, q.items...)
	q.items = next
}

// turnInjectBridge Session 向 Agent 提供的轮内注入接缝（INJECT）：请求边界取 steer 项、
// 段提交后持久化并确认回执、失败退回队列。Agent 不直接持有 Session，避免装配耦合。
type turnInjectBridge interface {
	// takeTurnInjections 取走当前会话待发 steer 注入（目标非当前会话的就地异地落节点）。
	takeTurnInjections(ctx context.Context) ([]pendingInjection, error)
	// requeueTurnInjections 将尚未送达的项放回队列（不确认回执）。
	requeueTurnInjections(items []pendingInjection)
	// segmentCommitted 含注入的段提交后调用：写盘成功确认回执，失败退回队列并返回错误。
	segmentCommitted(ctx context.Context, node conversation.Message, items []pendingInjection) error
	// hasSteerInjections 当前会话是否还有待发 steer 注入（收场前判断是否续跑同一轮）。
	hasSteerInjections() bool
}
