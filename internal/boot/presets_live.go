package boot

// 预设目录的活壳与写侧（PRESET）：启动期建出的 presetCatalog 只读，配置改动后整份换新。
// 会话持有同一个 livePresets 指针，所以设置窗或 `/preset save` 保存后下一条命令立刻看到。

import (
	"errors"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// livePresets 并发安全的目录壳：读锁内取目录指针，写侧整份替换。
type livePresets struct {
	mu   sync.RWMutex
	cat  *presetCatalog
	save func(name, text, base string) error
}

var (
	_ app.PromptPresets     = (*livePresets)(nil)
	_ app.PromptPresetSaver = (*livePresets)(nil)
)

func newLivePresets(cat *presetCatalog, save func(name, text, base string) error) *livePresets {
	return &livePresets{cat: cat, save: save}
}

func (l *livePresets) current() *presetCatalog {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.cat
}

func (l *livePresets) Replace(cat *presetCatalog) {
	if cat == nil {
		return
	}
	l.mu.Lock()
	l.cat = cat
	l.mu.Unlock()
}

func (l *livePresets) Names() []string {
	return l.current().Names()
}

func (l *livePresets) Builtin(name string) bool {
	return l.current().Builtin(name)
}

func (l *livePresets) Compose(name string) (string, string, bool) {
	return l.current().Compose(name)
}

func (l *livePresets) SaveSessionPreset(name, text, base string) error {
	if l.save == nil {
		return errors.New(i18n.T("session.preset.save_unavailable"))
	}
	return l.save(name, text, base)
}

// presetCatalogFor 按一份已载入配置重建目录：宿主自述、档位判据与运行环境每次现算。
func (w *wiring) presetCatalogFor(cfg *fileConfig) (*presetCatalog, error) {
	if _, err := cfg.presetNames(); err != nil {
		return nil, err
	}
	spec := cfg.promptSpec()
	spec.Host = w.hostFacts()
	spec.Host.HelpTool = true
	modeForm, err := cfg.promptModeForm()
	if err != nil {
		return nil, err
	}
	spec.ModeForm = modeForm
	return newPresetCatalog(spec, w.runtimeEnv(), cfg.Prompts.Presets), nil
}

// reloadPresets 写完配置后从磁盘重新读一份并换掉活目录。调用点都在 cfgWriteMu 之外。
func (w *wiring) reloadPresets() error {
	if w.presetLive == nil {
		return nil
	}
	fresh, err := loadConfig(w.cfgPath)
	if err != nil {
		return err
	}
	cat, err := w.presetCatalogFor(fresh)
	if err != nil {
		return err
	}
	w.presetLive.Replace(cat)
	return nil
}

// ensureSection 取或建 JSON 映射里的子段（persistConfig 的回调内用）。
func ensureSection(parent map[string]any, key string) map[string]any {
	sec, _ := parent[key].(map[string]any)
	if sec == nil {
		sec = map[string]any{}
		parent[key] = sec
	}
	return sec
}

// saveSessionPreset 实现 `/preset save <名字>`：文本写进 prompts.modules["preset.<名>"]，
// prompts.presets[名] 记一条引用该模块的预设。user_name 继承当前绑定预设的配置称呼，
// 没有就写会话当前生效的全局称呼；写盘后热刷新目录。
func (w *wiring) saveSessionPreset(name, text, base string) error {
	name = strings.TrimSpace(name)
	if err := app.ValidatePresetName(name); err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return errors.New(i18n.T("session.preset.save_empty"))
	}
	module := app.PresetModuleName(name)
	err := persistConfig(w.cfgPath, func(generic map[string]any) {
		pSec := ensureSection(generic, "prompts")
		mods := ensureSection(pSec, "modules")
		mods[module] = map[string]any{"text": text}
		presets := ensureSection(pSec, "presets")
		user, _ := pSec["user_name"].(string)
		user = strings.TrimSpace(user)
		if base != "" {
			if bm, ok := presets[base].(map[string]any); ok {
				if s, _ := bm["user_name"].(string); strings.TrimSpace(s) != "" {
					user = strings.TrimSpace(s)
				}
			}
		}
		entry := map[string]any{"persona": []any{module}}
		if user != "" {
			entry["user_name"] = user
		}
		presets[name] = entry
	})
	if err != nil {
		return err
	}
	return w.reloadPresets()
}
