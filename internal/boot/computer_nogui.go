//go:build nogui

package boot

// 无图形产物不注册桌面操作工具（§5.24）：服务器产物在别的机器上跑、没有界面可操作，
// 而且它通常以服务形态运行——没有任何桌面可给模型碰。

import "github.com/Tonyjh07/Aquarius/internal/port"

// computerAdapter 无图形产物恒为 nil。
func computerAdapter(enabled bool) port.Computer { return nil }
