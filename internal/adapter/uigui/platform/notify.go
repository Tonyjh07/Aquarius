package platform

import "errors"

// 进程内系统通知的错误出口（D415）：错误串只进运行日志，面向用户的文案由装配根本地化。
var (
	// ErrNotifyUnsupported 本平台没有进程内系统通知能力（非 Windows 降级实现）。
	ErrNotifyUnsupported = errors.New("in-process desktop notifications are unsupported on this platform")
	// ErrNotifyUnavailable 托盘图标尚未就绪或已移除，气泡发不出去。
	ErrNotifyUnavailable = errors.New("tray icon is not available")
)
