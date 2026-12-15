//go:build !nogui && windows

package boot

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/computerwin"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// platformComputer Windows 实现：S0 只接了桌面可用性探测，读树在 1.7（S1）。
func platformComputer() port.Computer { return computerwin.New() }
