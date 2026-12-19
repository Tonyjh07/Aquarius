package boot

// update.go 版本检查（UPDATE）在装配根的这一侧：配置读成一条来源，后台查一次，结果
// 交给关于页或一条启动通知。
//
// 三条边界：
//   - **只在版本号非 dev 时联网**（判断在 app/update 里）：开发构建反复启动不该有网络行为；
//   - **一台机器一份缓存**：结果落在 profile 下的 update.json，跨启动复用，24 小时内不再查；
//   - **失败静默**：查不到就什么都不说。版本提示是有用信息，不是必须成功的事情——把它做成
//     启动时的报错项，等于让一个可选功能决定启动体验。
//
// 来源是 GitHub 的 releases API：附件命名守约定（`docs/releases/README.md`），哈希由 API
// 的 `digest` 给，所以发布侧不需要另做一份清单文件。

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/releasegh"
	"github.com/Tonyjh07/Aquarius/internal/app/update"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// defaultUpdateRepo 缺省发布源：项目仓库。API 地址由它派生，换镜像/私有仓只改这一处。
const defaultUpdateRepo = "https://github.com/Tonyjh07/Aquarius"

// updateChecker 取（必要时创建）版本检查器；关掉开关或地址写错时返回 nil。
//
// 惰性创建：没有 profile 目录、开关关掉、或这份构建根本不查时，不占启动时间也不碰磁盘。
func (w *wiring) updateChecker() *update.Checker {
	w.updateOnce.Do(func() {
		if !w.cfg.updateEnabled() || w.profileDir == "" {
			return
		}
		src, err := releasegh.New(w.cfg.updateRepo(), nil)
		if err != nil {
			// 地址不守约定：检查功能整体不可用，但启动照常（这是可选功能）。
			w.note(logging.LevelWarn, logging.Boot, "log.boot.update_bad_repo",
				"log.act.continue", "err", err)
			return
		}
		w.updateSrc = src
		w.updateChk = update.New(src, filepath.Join(w.profileDir, "update.json"))
	})
	return w.updateChk
}

// checkUpdateOnStartup 启动后台查一次（走缓存），有新版本就发一条通知。
//
// 在 presenter 就位之后调用：通知要落到界面上，而界面晚于装配早期才有。不阻塞启动——
// 一次 GET 不该让窗口晚出来。
func (w *wiring) checkUpdateOnStartup() {
	chk := w.updateChecker()
	if chk == nil {
		return
	}
	go func() {
		st, err := chk.Check(context.Background(), w.version, false)
		if err != nil || !st.Available {
			return
		}
		w.emitNotice(context.Background(), i18n.Tf("ui.notice.update_available", "version", st.Latest))
	}()
}

// buildPluginNames 编译进这份二进制的 Tier-1 插件名（按声明序）。
//
// 关于页用它提示「更新会替换整个程序」：插件是编进二进制的，换一个 exe 就等于换掉插件
// 集合——这件事必须在使用者按下升级之前说出来。
func buildPluginNames() []string {
	if len(extFactories) == 0 {
		return nil
	}
	names := make([]string, 0, len(extFactories))
	for _, f := range extFactories {
		if f == nil {
			continue
		}
		if name := strings.TrimSpace(f.Manifest().Name); name != "" {
			names = append(names, name)
		}
	}
	return names
}
