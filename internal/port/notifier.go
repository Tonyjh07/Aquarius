package port

import "github.com/Tonyjh07/Aquarius/internal/domain/conversation"

// Notifier 进程内系统通知口（D415）：由桌面前端实现，装配根拿它挂通知输出器或插件通知。
//
// 「进程内」是硬要求：不拉起外部命令/子进程。Windows 上走托盘图标的系统气泡（Windows 10+
// 由系统呈现为 toast）；其它平台或没有托盘的前端可以不实现/CanNotify 返回 false，由调用方
// 跳过并记一行日志，不报错打断主流程。
type Notifier interface {
	// CanNotify 当前前端与平台能否在进程内发系统通知（启动期据此决定是否挂通知输出器）。
	CanNotify() bool
	// Notify 发一条系统通知。title/body 由调用方整理成单行摘要；session 非空表示点击
	// 通知应回到该会话，空 = 不属于任何会话（点击只呼出窗口）。发送失败只返回错误，
	// 由调用方记日志；不打断主流程。
	Notify(title, body string, session conversation.ID) error
}
