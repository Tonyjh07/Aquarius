//go:build nogui

package boot

// 无图形构建没有 GUI 前端，界面环境只可能来自 TUI 或 repl。

import v1 "github.com/Tonyjh07/Aquarius/pluginapi"

// guiEnvironment 恒为 false：没有 Gio 就没有「GUI 快照」这回事。
func guiEnvironment(uiFrontend) (v1.UIEnvironment, bool) {
	return v1.UIEnvironment{}, false
}
