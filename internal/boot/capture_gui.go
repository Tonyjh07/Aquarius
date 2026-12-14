//go:build !nogui

package boot

// 环境工具（窗口清单、截屏）要有屏幕才成立：带图形的构建给截屏端口，无图形产物给 nil。

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/screencap"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// captureAdapter 截屏端口（非 Windows 上 screencap 自己报「本平台不支持」）。
func captureAdapter() port.Capture {
	return screencap.New()
}
