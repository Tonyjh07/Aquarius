//go:build !nogui && windows

package boot

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/computerwin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// platformComputer Windows 实现：接入 computerwin（桌面可用性探测、UIA 读树与动作、截屏）。
func platformComputer() port.Computer { return computerwin.New() }
