package boot

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/Tonyjh07/Aquarius/internal/adapter/confirmjournal"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// envLogf 适配器日志出口（envhub/envclient 只要一行诊断文本）。
func (w *wiring) envLogf(format string, args ...any) {
	w.noteText(logging.LevelInfo, logging.Boot, "log.boot.runtime", "log.act.continue", fmt.Sprintf(format, args...))
}

// envBindAudit kind=bind 留痕（SessionDeps.EnvAudit）。
type envBindAudit struct{ w *wiring }

func (a envBindAudit) EnvBind(sessionID, envID, source, actor, client string) {
	if a.w == nil {
		return
	}
	a.w.audit.EnvBind(sessionID, envID, source, actor, client)
}

// openConfirmJournal 打开待确认标记 sidecar（失败只记日志并降级为 nil，不拦启动）。
func (w *wiring) openConfirmJournal() {
	j, err := confirmjournal.Open(filepath.Join(w.profileDir, "pending-confirms.json"))
	if err != nil {
		w.note(logging.LevelWarn, logging.Boot, "log.boot.confirm_journal", "log.act.dropped", "err", err)
		return
	}
	w.confirmJournal = j
}

// recoverPendingConfirms 启动时给上一进程死在确认等待里的会话补收尾节点。
func (w *wiring) recoverPendingConfirms(ctx context.Context) error {
	if w.confirmJournal == nil {
		return nil
	}
	return app.RecoverPendingConfirms(ctx, app.ConfirmRecoveryDeps{
		Store: w.store, IDs: systemIDGen{}, Clock: systemClock{}, Journal: w.confirmJournal, Audit: w.audit,
	})
}

// envRuntimeHandler 返回挂到 httplink /runtime/ 下的运行端协议处理器；非服务器角色为 nil。
func (w *wiring) envRuntimeHandler() http.Handler {
	if w.envHub == nil {
		return nil
	}
	return w.envHub.Handler()
}

// envDirectory 返回环境目录（SRV4b 只在服务器角色启用；全量端本地模式返回 nil）。
func (w *wiring) envDirectory() port.EnvDirectory {
	if w.envHub == nil {
		return nil
	}
	return w.envHub
}
