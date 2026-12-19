package boot

// 提示词预设（PRESET）的设置面：设置窗「预设」页的列表、保存、删除与删除后的会话回落。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// presetsAdmin 把装配根挂在设置窗接口上（方法名比 wiring 内部方法更短，单独一层壳）。
type presetsAdmin struct{ w *wiring }

var _ uiapi.PresetsAdmin = presetsAdmin{}

func (a presetsAdmin) Snapshot() uiapi.PresetsSnapshot { return a.w.presetsSnapshot() }

func (a presetsAdmin) Save(name, userName string, persona []string) error {
	return a.w.presetsSave(name, userName, persona)
}

func (a presetsAdmin) Delete(name string) (uiapi.PresetDeleteResult, error) {
	return a.w.presetsDelete(name)
}

// presetsSnapshot 读盘上的当前配置与内置表，合成管理页快照（不依赖启动期快照）。
func (w *wiring) presetsSnapshot() uiapi.PresetsSnapshot {
	cfg := w.cfg
	if fresh, err := loadConfig(w.cfgPath); err == nil {
		cfg = fresh
	}
	if cfg == nil {
		return uiapi.PresetsSnapshot{}
	}
	byName := map[string]promptPresetConfig{}
	for raw, p := range cfg.Prompts.Presets {
		if n := strings.TrimSpace(raw); n != "" {
			byName[n] = p
		}
	}
	builtin := map[string]bool{}
	for _, bp := range app.BuiltinPresets {
		builtin[bp.Name] = true
	}
	names := make([]string, 0, len(builtin)+len(byName))
	for n := range builtin {
		names = append(names, n)
	}
	for n := range byName {
		if !builtin[n] {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	out := uiapi.PresetsSnapshot{
		GlobalUserName: strings.TrimSpace(cfg.Prompts.UserName),
		GlobalPersona:  cleanRefs(cfg.Prompts.Persona),
	}
	mods := make([]string, 0, len(cfg.Prompts.Modules))
	for raw := range cfg.Prompts.Modules {
		if n := strings.TrimSpace(raw); n != "" {
			mods = append(mods, n)
		}
	}
	sort.Strings(mods)
	out.ModuleNames = mods
	for _, ref := range app.BuiltinModuleNames() {
		out.BuiltinRefs = append(out.BuiltinRefs, ref)
	}
	for _, name := range names {
		p, overridden := byName[name]
		v := uiapi.PresetView{
			Name:       name,
			Builtin:    builtin[name] && !overridden,
			Overridden: builtin[name] && overridden,
		}
		if overridden {
			v.UserName = strings.TrimSpace(p.UserName)
			v.Persona = cleanRefs(p.Persona)
			v.SavedModule = savedModuleOf(name, p, cfg)
		}
		out.Presets = append(out.Presets, v)
	}
	return out
}

// savedModuleOf 找出预设引用里由「存为预设」生成的那一个模块（存在且有文本才报）。
func savedModuleOf(name string, p promptPresetConfig, cfg *fileConfig) string {
	want := app.PresetModuleName(name)
	for _, ref := range cleanRefs(p.Persona) {
		if ref == want {
			if _, ok := cfg.Prompts.Modules[want]; ok {
				return want
			}
		}
	}
	return ""
}

// presetsSave 保存一个用户预设（覆盖内置同名项也走这里），校验后落盘并热刷新目录。
func (w *wiring) presetsSave(name, userName string, persona []string) error {
	name = strings.TrimSpace(name)
	if err := app.ValidatePresetName(name); err != nil {
		return err
	}
	refs := cleanRefs(persona)
	// 校验按盘上当前配置：设置窗刚改过模块树时启动期快照 w.cfg 还没刷新。
	cfgForRefs := w.cfg
	if fresh, err := loadConfig(w.cfgPath); err == nil {
		cfgForRefs = fresh
	}
	if err := validatePresetRefs(cfgForRefs, refs); err != nil {
		return err
	}
	userName = strings.TrimSpace(userName)
	err := persistConfig(w.cfgPath, func(generic map[string]any) {
		pSec := ensureSection(generic, "prompts")
		presets := ensureSection(pSec, "presets")
		entry := map[string]any{}
		if userName != "" {
			entry["user_name"] = userName
		}
		if len(refs) > 0 {
			list := make([]any, 0, len(refs))
			for _, r := range refs {
				list = append(list, r)
			}
			entry["persona"] = list
		}
		presets[name] = entry
	})
	if err != nil {
		return err
	}
	return w.reloadPresets()
}

// validatePresetRefs 引用必须是内置模块或配置里已有的用户模块（防手误静默丢段）。
func validatePresetRefs(cfg *fileConfig, refs []string) error {
	for _, ref := range refs {
		if strings.HasPrefix(ref, app.ReservedModulePrefix) {
			found := false
			for _, b := range app.BuiltinModuleNames() {
				if b == ref {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("%s", i18n.Tf("session.preset.err.ref", "ref", ref))
			}
			continue
		}
		if cfg == nil {
			continue
		}
		if _, ok := cfg.Prompts.Modules[ref]; !ok {
			return fmt.Errorf("%s", i18n.Tf("session.preset.err.ref", "ref", ref))
		}
	}
	return nil
}

// presetsDelete 删除用户预设或内置覆盖；成功后让仍绑定的会话回落跟随全局并列出标题。
func (w *wiring) presetsDelete(name string) (uiapi.PresetDeleteResult, error) {
	name = strings.TrimSpace(name)
	if err := app.ValidatePresetName(name); err != nil {
		return uiapi.PresetDeleteResult{}, err
	}
	_, isBuiltin := app.BuiltinPresetByName(name)
	deleted, err := deletePresetConfig(w.cfgPath, name, isBuiltin)
	if err != nil {
		return uiapi.PresetDeleteResult{}, err
	}
	if !deleted {
		return uiapi.PresetDeleteResult{}, errors.New(i18n.Tf("session.preset.err.missing", "name", name))
	}
	if err := w.reloadPresets(); err != nil {
		return uiapi.PresetDeleteResult{}, err
	}
	affected, ferr := w.fallbackDeletedPreset(name)
	return uiapi.PresetDeleteResult{Affected: affected, RestoredBuiltin: isBuiltin}, ferr
}

// deletePresetConfig 在写锁内删条目：纯内置项报错，生成模块无人引用时一并清掉。
func deletePresetConfig(cfgPath, name string, isBuiltin bool) (bool, error) {
	cfgWriteMu.Lock()
	defer cfgWriteMu.Unlock()
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return false, err
	}
	var generic map[string]any
	if err := json.Unmarshal(data, &generic); err != nil {
		return false, fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.parse_short", "path", cfgPath), err)
	}
	pSec, _ := generic["prompts"].(map[string]any)
	presets, _ := pSec["presets"].(map[string]any)
	if _, ok := presets[name]; !ok {
		if isBuiltin {
			return false, errors.New(i18n.Tf("session.preset.err.builtin", "name", name))
		}
		return false, nil
	}
	delete(presets, name)
	if len(presets) == 0 {
		delete(pSec, "presets")
	}
	module := app.PresetModuleName(name)
	if !presetRefsModule(presets, module) {
		if mods, ok := pSec["modules"].(map[string]any); ok {
			delete(mods, module)
		}
	}
	out, err := json.MarshalIndent(generic, "", "  ")
	if err != nil {
		return false, fmt.Errorf("%s", i18n.T("cmd.config.err.encode"))
	}
	if err := writeConfigFile(cfgPath, append(out, '\n')); err != nil {
		return false, fmt.Errorf("%s: %w", i18n.Tf("cmd.config.err.write", "path", cfgPath), err)
	}
	return true, nil
}

// presetRefsModule 剩下的预设里还有没有人引用这个生成模块。
func presetRefsModule(presets map[string]any, module string) bool {
	for _, raw := range presets {
		pm, _ := raw.(map[string]any)
		list, _ := pm["persona"].([]any)
		for _, v := range list {
			if s, _ := v.(string); strings.TrimSpace(s) == module {
				return true
			}
		}
	}
	return false
}

// fallbackDeletedPreset 让所有仍绑定 name 的会话回落跟随全局：活槽投到各自 runner
// 队列里执行（返回标题立即算好），未打开的会话直接读盘改写并保存。
func (w *wiring) fallbackDeletedPreset(name string) ([]string, error) {
	if w.store == nil {
		return nil, nil
	}
	ctx := context.Background()
	titles := map[conversation.ID]string{}
	if list, err := w.store.List(ctx); err == nil {
		for _, sm := range list {
			t := strings.TrimSpace(sm.Title)
			if t == "" {
				t = i18n.T("session.default_title")
			}
			titles[sm.ID] = t
		}
	}
	livePosted := map[conversation.ID]bool{}
	affected := map[conversation.ID]bool{}
	if w.sessHost != nil {
		for _, r := range w.sessHost.snapshot() {
			if r.sess.SettingsNow().Preset != name {
				continue
			}
			id := r.sess.LiveID()
			affected[id] = true
			if r.postFn(func(c context.Context) {
				if _, err := r.sess.FallbackDeletedPreset(c, name); err != nil {
					_ = r.pres.Emit(c, port.ErrorEvent{Err: err})
				}
			}) {
				livePosted[id] = true
			}
		}
	}
	var firstErr error
	for id := range titles {
		if livePosted[id] {
			continue
		}
		c, err := w.store.Load(ctx, id)
		if err != nil {
			continue
		}
		if c.Settings.Preset != name {
			continue
		}
		affected[id] = true
		text, tail := w.globalPersonaForFallback()
		if _, changed, err := app.ResetPresetConversation(c, text, tail); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		} else if !changed {
			continue
		}
		if err := w.store.Save(ctx, c); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	out := make([]string, 0, len(affected))
	for id := range affected {
		t := titles[id]
		if t == "" {
			t = i18n.T("session.default_title")
		}
		out = append(out, t)
	}
	sort.Strings(out)
	return out, firstErr
}

// globalPersonaForFallback 当前全局人格：优先走活目录，没建目录时按启动配置现算一份。
func (w *wiring) globalPersonaForFallback() (string, string) {
	if w.presetLive != nil {
		if text, tail, ok := w.presetLive.Compose(""); ok {
			return text, tail
		}
	}
	if w.cfg == nil {
		return "", ""
	}
	spec := w.cfg.promptSpec()
	spec.Host = w.hostFacts()
	spec.Host.HelpTool = true
	if modeForm, err := w.cfg.promptModeForm(); err == nil {
		spec.ModeForm = modeForm
	}
	comp := app.NewPersonaComposer(spec, w.runtimeEnv(), time.Now)
	text, _ := comp.Compose()
	return text, comp.ComposeTail()
}
