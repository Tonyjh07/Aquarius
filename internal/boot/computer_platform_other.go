//go:build !nogui && !windows

package boot

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/computerstub"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// platformComputer 其他平台：桩（能力协商报 unavailable，工具不注册）。
//
// macOS 的实现（S2）按计划只做预留：手上没有机器，写不出能验收的东西。端口形状已定，
// 到时补一个同签名的构造即可。
func platformComputer() port.Computer { return computerstub.New() }
