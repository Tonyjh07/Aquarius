package boot

// memoryselect.go 记忆来源的装配与用户面（D372）：启动时解析 `memory.source`，把结果交给
// 路由器；设置窗改选与「用户停用了当前选中的插件」两条写路径也在这里收口。

import (
	"fmt"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/plugin/tierone"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// resolveMemorySource 解析记忆来源并交给路由器。
//
// 键缺失时的迁移口径（D372 决策 6）：恰好一个记忆插件已启用 → 视为选中它，升级前后行为
// 一致；零个或多个 → 内置。猜一个错的比回退内置更坏：回退是可见的，猜错是「记忆内容悄悄
// 换了来源」。这里不写回配置——迁移是读时的解释，不是用户的决定。
func (w *wiring) resolveMemorySource() error {
	src, err := w.cfg.memorySource()
	if err != nil {
		return err
	}
	if src == "" {
		src = memorySourceBuiltin
		if one := w.enabledMemoryPlugins(); len(one) == 1 {
			src = memorySourcePlugin + one[0]
			w.note(logging.LevelInfo, logging.Plugin, "log.plugin.memory_source_inferred",
				"log.act.ready", "name", one[0])
		}
	}
	if w.memRoute != nil {
		w.memRoute.SetSource(src)
	}
	return nil
}

// enabledMemoryPlugins 已启用的记忆插件（config 启停态 ∩ 清单的 provides: memory）。
func (w *wiring) enabledMemoryPlugins() []string {
	if w.plugins1 == nil {
		return nil
	}
	var out []string
	for _, rec := range w.plugins1.List() {
		if rec.Err != nil || !hasPort(rec.Provides, tierone.PortMemory) {
			continue
		}
		if !w.cfg.Plugins[rec.Name].IsEnabled() {
			continue
		}
		out = append(out, rec.Name)
	}
	return out
}

// memoryState 会话读的记忆来源状态（/context 头部与 /memory 无参）。
func (w *wiring) memoryState() app.MemoryState {
	if w.memRoute == nil {
		return app.MemoryState{}
	}
	st := w.memRoute.State()
	return app.MemoryState{Source: st.Source, Active: st.Active, Fallback: st.Fallback, Plugins: st.Plugins}
}

// memoryAdmin 设置窗「记忆」页的数据面。
type memoryAdmin struct{ w *wiring }

// MemoryOptions 当前来源与候选。插件列表只含已启用的记忆插件——未启用的选了也用不了，
// 放进候选里只会让用户选到一个必然回退的项。
func (a memoryAdmin) MemoryOptions() uiapi.MemoryOptions {
	if a.w == nil || a.w.memRoute == nil {
		return uiapi.MemoryOptions{Source: memorySourceBuiltin, Active: memorySourceBuiltin}
	}
	st := a.w.memRoute.State()
	return uiapi.MemoryOptions{
		Source: st.Source, Active: st.Active, Fallback: st.Fallback, Plugins: st.Plugins,
	}
}

// SetMemorySource 切换来源：先校验、再写回配置、最后热生效。
// 顺序是「配置先落盘」——写盘失败就不该改运行态，否则重启后悄悄换回旧来源。
func (a memoryAdmin) SetMemorySource(source string) error {
	if a.w == nil || a.w.memRoute == nil {
		return fmt.Errorf("%s", i18n.T("ui.settings.memory.not_wired"))
	}
	src, err := normalizeMemorySource(source)
	if err != nil {
		return err
	}
	if name, ok := pluginNameOf(src); ok {
		found := false
		for _, p := range a.w.memRoute.Plugins() {
			if p == name {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.memory.plugin_not_ready", "name", name))
		}
	}
	if err := a.w.persist.persistMemorySource(src); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("ui.settings.memory.persist_failed"), err)
	}
	a.w.memRoute.SetSource(src)
	if a.w.cfg != nil {
		v := src
		a.w.cfg.Memory.Source = &v
	}
	a.w.syncMemorySurfaces()
	return nil
}

// normalizeMemorySource 校验并归一设置窗提交的值。
func normalizeMemorySource(v string) (string, error) {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case memorySourceOff:
		return memorySourceOff, nil
	case memorySourceBuiltin:
		return memorySourceBuiltin, nil
	}
	if name, ok := pluginNameOf(v); ok {
		return memorySourcePlugin + name, nil
	}
	return "", fmt.Errorf("%s", i18n.Tf("ui.settings.memory.bad_source", "value", v))
}
