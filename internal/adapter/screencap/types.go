package screencap

import "github.com/Tonyjh07/Aquarius/internal/port"

// WindowInfo 一个可抓取的顶层窗口。
type WindowInfo struct {
	Handle     uintptr // 平台句柄（不透明；仅回传给 Window 截图用）
	PID        int
	Title      string
	App        string // 可执行文件名（进程已退出/无权限时为空）
	Rect       port.Rect
	Foreground bool
	Minimized  bool
}
