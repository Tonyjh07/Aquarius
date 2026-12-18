package uigui

// confirm_call.go 会话归属确认的「是否在前台」门控：
// UI.Confirm 在等待期间只在当前确认确实处于前台（activate 后）时读取共享输入通道，
// 后台停放/已换台时绝不抢走别的会话的键入。active 是权威状态，wake 只用于把
// 阻塞 select 叫醒重新判断。

import (
	"sync/atomic"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

type confirmCall struct {
	reply  chan port.ConfirmAnswer
	active atomic.Bool
	wake   chan struct{}
}

func newConfirmCall(reply chan port.ConfirmAnswer) *confirmCall {
	return &confirmCall{reply: reply, wake: make(chan struct{}, 1)}
}

// setActive 由模型事件循环在确认上台/下台时调用（任意 goroutine 可安全调用原子状态）。
func (c *confirmCall) setActive(active bool) {
	if c == nil {
		return
	}
	c.active.Store(active)
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
