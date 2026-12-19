package boot

// 提示词预设（PRESET）装配根侧：内置五个预设 + config `prompts.presets` → app.PromptPresets。
//
// 预设只保存「称呼 + persona 顶层引用」，模块文本仍在 prompts.modules 里；展开走与
// 新建会话同一个 PersonaComposer（同样的宿主自述、档位判据落位与运行环境），
// 所以预设展开出来的文本与「把全局配置改成那一套再新建会话」逐字相同。
// 尾注入段（[[tail]]）由 ComposeTail 一并展开。

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// presetCatalog 由启动期配置快照构造；Compose 每次现建一个组合器（@env.date 取当天）。
type presetCatalog struct {
	// base 全局那套规格（prompts.modules / persona / user_name / host / mode_form）。
	base app.PromptSpec
	env  app.RuntimeEnv
	// names 排序后的预设名（内置 + 用户）；specs 名字 → 覆盖后的规格。
	names []string
	specs map[string]app.PromptSpec
	// builtin 仍是内置（未被同名配置覆盖）的名字。
	builtin map[string]bool
}

// app.PromptPresets 接口断言（编译期）。
var _ app.PromptPresets = (*presetCatalog)(nil)

// presetNames 校验并取排序后的预设名。规则与用户模块名同一条：空名忽略，不得以 @ 开头。
// 校验发生在启动期（buildPersona 内），名字不守约定直接让启动报错。
func (c *fileConfig) presetNames() ([]string, error) {
	names := make([]string, 0, len(c.Prompts.Presets))
	for raw := range c.Prompts.Presets {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, app.ReservedModulePrefix) {
			return nil, fmt.Errorf("%s", i18n.Tf("cmd.config.err.preset_name", "name", raw))
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// newPresetCatalog 按基础规格、内置预设表与用户预设表建目录。同名时用户条目整条覆盖内置。
func newPresetCatalog(base app.PromptSpec, env app.RuntimeEnv, presets map[string]promptPresetConfig) *presetCatalog {
	cat := &presetCatalog{base: base, env: env, specs: map[string]app.PromptSpec{}, builtin: map[string]bool{}}
	for _, bp := range app.BuiltinPresets {
		spec := base
		spec.Persona = app.BuiltinPresetRefs(bp.Name)
		cat.specs[bp.Name] = spec
		cat.builtin[bp.Name] = true
	}
	for raw, p := range presets {
		name := strings.TrimSpace(raw)
		if name == "" || strings.HasPrefix(name, app.ReservedModulePrefix) {
			continue
		}
		spec := base
		spec.Persona = cleanRefs(p.Persona)
		if len(spec.Persona) == 0 {
			// 空引用 = 默认顶层引用（与 prompts.persona 为空同一条兜底）。
			spec.Persona = nil
		}
		if u := strings.TrimSpace(p.UserName); u != "" {
			// 省略 user_name = 继承全局称呼。
			spec.UserName = u
		}
		cat.specs[name] = spec
		cat.builtin[name] = false
	}
	names := make([]string, 0, len(cat.specs))
	for n := range cat.specs {
		names = append(names, n)
	}
	sort.Strings(names)
	cat.names = names
	return cat
}

// Names 排序后的预设名（内置 + 用户）。
func (c *presetCatalog) Names() []string { return append([]string(nil), c.names...) }

// Builtin 该名字仍是内置预设（未被同名配置覆盖）。
func (c *presetCatalog) Builtin(name string) bool { return c.builtin[name] }

// Compose 展开预设：name 为空 = 全局规格；返回人格首段与尾注入段；未知名字 ok=false。
func (c *presetCatalog) Compose(name string) (string, string, bool) {
	spec := c.base
	if name != "" {
		s, ok := c.specs[name]
		if !ok {
			return "", "", false
		}
		spec = s
	}
	comp := app.NewPersonaComposer(spec, c.env, time.Now)
	text, _ := comp.Compose()
	return text, comp.ComposeTail(), true
}
