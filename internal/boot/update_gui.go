//go:build !nogui

package boot

// update_gui.go 把版本检查与一键更新接成「关于页」的数据面（UPDATE）。nogui 构建没有设置
// 窗，这一段整块不参与。
//
// 一键更新只做「下载并放到待换位置」：真正的换文件在启动最早期（boot.go），因为 Windows
// 不允许覆盖正在运行的 exe。界面这一侧因此只有一个「装好了，重启后生效」的结论。

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/Tonyjh07/Aquarius/internal/adapter/upgrade"
	"github.com/Tonyjh07/Aquarius/internal/app/update"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/releaseasset"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// updateAdmin 关于页的数据面：把检查器与下载器的结果翻成界面契约类型。
//
// 转换只在这一处：app/update 与 adapter/upgrade 都不认识界面契约。
type updateAdmin struct {
	w       *wiring
	c       *update.Checker
	src     port.ReleaseSource
	inst    *upgrade.Installer
	current string
	// role 这份构建的角色（"" = 全量端）：只接受同名角色的产物。
	role string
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

// Install 下载当前角色与平台的产物、校验、解出可执行文件、放到待换位置。
//
// 没有比当前更新的版本时返回零值且不带错误：界面把它显示成「已是最新」，不是一次失败。
func (a updateAdmin) Install(ctx context.Context) (uiapi.InstallState, error) {
	if msg := a.Blocked(); msg != "" {
		return uiapi.InstallState{}, errors.New(msg)
	}
	rel, err := a.src.Latest(ctx)
	if err != nil {
		return uiapi.InstallState{}, err
	}
	if !update.IsNewer(a.current, rel.Version) {
		return uiapi.InstallState{}, nil
	}
	role := a.role
	goos, goarch := upgrade.CurrentPlatform()
	asset, err := upgrade.Pick(rel, role, goos, goarch)
	if err != nil {
		return uiapi.InstallState{}, err
	}
	archive, err := a.inst.Download(ctx, asset, rel.Version)
	if err != nil {
		return uiapi.InstallState{}, err
	}
	defer func() { _ = os.Remove(archive) }() // 暂存包用完即弃，别在 profile 里堆旧版本
	exe, err := os.Executable()
	if err != nil {
		return uiapi.InstallState{}, err
	}
	binary := archive + ".bin"
	if err := upgrade.Extract(archive, releaseasset.Member(role, goos), binary); err != nil {
		return uiapi.InstallState{}, err
	}
	defer func() { _ = os.Remove(binary) }()
	if err := upgrade.Stage(exe, binary, rel.Version, asset.SHA256); err != nil {
		return uiapi.InstallState{}, err
	}
	return uiapi.InstallState{Version: rel.Version, Staged: true}, nil
}

// Auto 一键更新开关的当前值。
func (a updateAdmin) Auto() bool {
	cfg, err := loadConfig(a.w.cfgPath)
	if err != nil || cfg.Update.Auto == nil {
		return false
	}
	return *cfg.Update.Auto
}

// SetAuto 写回 `update.auto`。
func (a updateAdmin) SetAuto(on bool) error {
	return persistConfig(a.w.cfgPath, func(generic map[string]any) {
		sec, _ := generic["update"].(map[string]any)
		if sec == nil {
			sec = map[string]any{}
			generic["update"] = sec
		}
		sec["auto"] = on
	})
}

// Blocked 一键更新不可用的原因；空 = 可用。
//
// 带内嵌插件的构建**必须**挡住：换掉程序文件等于把它们一起换掉，这件事在按下按钮之前就要
// 说出来。开发构建也挡——版本号都没有，无从谈「更新到哪一版」。
func (a updateAdmin) Blocked() string {
	if len(buildPluginNames()) > 0 {
		return i18n.T("ui.page.about.blocked_plugins")
	}
	if a.current == "" || a.current == update.DevVersion {
		return i18n.T("ui.page.about.blocked_dev")
	}
	return ""
}

// updateManager 装配根给设置窗的那一份；关掉开关时返回 nil（关于页显示「本构建没有接
// 版本检查」而不是一个点了没反应的按钮）。
func (w *wiring) updateManager() uiapi.UpdateManager {
	chk := w.updateChecker()
	if chk == nil {
		return nil
	}
	w.initUpgrade()
	return updateAdmin{w: w, c: chk, src: w.updateSrc, inst: w.updateInst, current: w.version, role: string(procRole)}
}

// initUpgrade 惰性造下载器（暂存目录在 profile 里，与 exe 可能不同盘）。
func (w *wiring) initUpgrade() {
	if w.updateInst != nil || w.profileDir == "" {
		return
	}
	w.updateInst = upgrade.New(filepath.Join(w.profileDir, "update"))
}
