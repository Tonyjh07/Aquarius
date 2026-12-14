//go:build nogui

package boot

// 无图形构建没有屏幕可抓：截屏端口给 nil，工具面里就不出现窗口清单与截屏。

import "github.com/Tonyjh07/Aquarius/internal/port"

// captureAdapter 无图形构建没有截屏能力。
func captureAdapter() port.Capture {
	return nil
}
