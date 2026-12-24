//go:build !windows

package boot

import (
	"os"
	"syscall"
)

// stopSignals 运行端需要接住的停止信号：终端中断与服务管理器常见的 SIGTERM
// 都转入同一条取消路径，退出前完成 defer 收尾。
func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
