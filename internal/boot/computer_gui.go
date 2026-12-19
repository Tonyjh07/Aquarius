//go:build !nogui

package boot

// 桌面操作端口（§5.24）：带图形的构建才可能操作桌面，且要用户显式打开开关。
//
// 无图形产物（nogui）在 computer_nogui.go 里给 nil——服务器产物不注册这两个工具。

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/computerqueue"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// computerAdapter 桌面操作端口：开关关 = nil（工具不注册）；开 = 本平台实现套上串行槽。
func computerAdapter(enabled bool) port.Computer {
	if !enabled {
		return nil
	}
	return computerqueue.Wrap(platformComputer(), computerqueue.New())
}
