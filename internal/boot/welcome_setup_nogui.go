//go:build nogui

package boot

// 无图形构建没有向导窗：固定角色（服务器、runtime）启动前不弹窗，缺配置由内核装配
// 阶段的报错说清楚。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// setupWindowRunner 无图形构建没有向导窗宿主。保留这个注入点只为让同一批测试编得过：
// 桩不看它，设了也不生效。
var setupWindowRunner func(uiapi.SetupRequest) (uiapi.SetupOutcome, error)

// setupWizard 无图形构建恒不接管，直接放行给后续装配。
func (w *wiring) setupWizard(ctx context.Context, dataDir, profileFlag, modelName, baseURL string) (int, bool) {
	return 0, false
}
