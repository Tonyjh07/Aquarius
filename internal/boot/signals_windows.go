package boot

import "os"

// stopSignals 运行端需要接住的停止信号：Windows 控制台只派发 Ctrl+C，
// 退出走同一条取消路径完成 defer 收尾。
func stopSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
