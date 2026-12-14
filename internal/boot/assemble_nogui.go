//go:build nogui

package boot

// 不带图形界面的构建（服务器、runtime）：GUI 分支不存在，`gui` 档回落到行式前端。

import (
	"io"

	"github.com/Tonyjh07/Aquarius/internal/adapter/repl"
)

// newGUIUI 无图形构建里没有 Gio 可造：固定角色本就把界面档压成 repl（newUI 里那道
// 判断），这里只是让 `ui.kind=gui` 的配置在无图形产物里也有个能跑一轮的落点。
func (w *wiring) newGUIUI(stdin io.Reader, stdout io.Writer) uiFrontend {
	return repl.New(stdin, stdout)
}

// setPlaceholder 无图形构建没有输入栏可换字，空实现。
func (w *wiring) setPlaceholder(string) {}
