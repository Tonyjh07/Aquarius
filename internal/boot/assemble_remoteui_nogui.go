//go:build nogui

package boot

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// runRemoteUI 无图形构建没有窗口可开：界面角色必须用带 GUI 的产物。
func (w *wiring) runRemoteUI(ctx context.Context) int {
	_ = ctx
	return w.abort("%s", i18n.T("cmd.boot.err.ui_needs_gui"))
}
