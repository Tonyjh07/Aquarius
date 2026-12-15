//go:build !nogui

package boot

// update_gui.go 把版本检查接成「关于页」的数据面（UPDATE）。nogui 构建没有设置窗，
// 这一段整块不参与。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/app/update"
	"github.com/Tonyjh07/Aquarius/internal/uiapi"
)

// updateAdmin 关于页的版本检查面：把检查器的结果翻成界面契约类型。
//
// 转换只在这一处：app/update 不认识界面契约，界面契约不认识检查器的缓存与来源。
type updateAdmin struct {
	c       *update.Checker
	current string
}

// Check 查一次（调用方在自己的 goroutine 里调）。
func (a updateAdmin) Check(ctx context.Context, force bool) (uiapi.UpdateState, error) {
	st, err := a.c.Check(ctx, a.current, force)
	return uiapi.UpdateState{
		Current:   st.Current,
		Latest:    st.Latest,
		CheckedAt: st.CheckedAt,
		Available: st.Available,
		Notes:     st.Notes,
		URL:       st.URL,
		Dev:       st.Dev,
	}, err
}

// updateManager 装配根给设置窗的那一份；关掉开关时返回 nil（关于页显示「本构建没有接
// 版本检查」而不是一个点了没反应的按钮）。
func (w *wiring) updateManager() uiapi.UpdateManager {
	chk := w.updateChecker()
	if chk == nil {
		return nil
	}
	return updateAdmin{c: chk, current: w.version}
}
