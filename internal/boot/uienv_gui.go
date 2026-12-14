//go:build !nogui

package boot

// GUI 前端的界面环境快照：只有带 Gio 的构建能回答主题、DPI 与字体。

import (
	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// guiEnvironment GUI 的界面环境；不是 GUI 前端就报 ok=false，交回调用方继续试 TUI/repl。
func guiEnvironment(ui uiFrontend) (v1.UIEnvironment, bool) {
	gui, ok := ui.(*uigui.UI)
	if !ok {
		return v1.UIEnvironment{}, false
	}
	return toV1UIEnvironment(gui.Environment()), true
}
