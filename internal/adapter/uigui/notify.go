package uigui

// 进程内系统通知（D415）：前端实现 port.Notifier，通知输出器与插件通知共用同一条路。
// 平台能力经 u.plat 触达——Windows 走托盘气泡/系统 toast，其它平台降级为不支持。

import (
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var _ port.Notifier = (*UI)(nil)

// CanNotify 当前平台能否在进程内发系统通知（启动期装配根据此决定是否挂通知输出器）。
func (u *UI) CanNotify() bool { return u.plat.NotifySupported() }

// Notify 发一条系统通知：交给平台托盘气泡；session 作为点击标记，用户点气泡时经
// platHost.NotificationClicked 回到该会话（空 = 只呼出窗口）。发送失败只返回错误。
func (u *UI) Notify(title, body string, session conversation.ID) error {
	return u.plat.Notify(title, body, string(session))
}
