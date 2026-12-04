package boot

// 人格模块树装配根侧（S7/D144）：设置窗「对话」页数据面——内置模块展示清单、组合预览
// （未保存的表单现状 → 最终 system 文本，纯计算）；config `prompts` 段的读写见
// settings.go 的 readTextSettings / persistSettingsTextKeys。

import (
	"errors"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui"
	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// builtinModuleLabels 内置模块说明（展示用；名集以 app.BuiltinModuleNames 为准——契约，
// 缺 label 回退引用名）。函数而不是包级 map：语言在 main 里才定，包初始化时取词会冻住。
func builtinModuleLabels() map[string]string {
	return map[string]string{
		"@default":          i18n.T("cmd.prompt.mod.default"),
		"@env":              i18n.T("cmd.prompt.mod.env"),
		"@env.platform":     i18n.T("cmd.prompt.mod.env_platform"),
		"@env.terminal":     i18n.T("cmd.prompt.mod.env_terminal"),
		"@env.sandbox":      i18n.T("cmd.prompt.mod.env_sandbox"),
		"@env.timeout":      i18n.T("cmd.prompt.mod.env_timeout"),
		"@env.date":         i18n.T("cmd.prompt.mod.env_date"),
		"@host":             i18n.T("cmd.prompt.mod.host"),
		"@host.surface":     i18n.T("cmd.prompt.mod.host_surface"),
		"@host.render":      i18n.T("cmd.prompt.mod.host_render"),
		"@host.storage":     i18n.T("cmd.prompt.mod.host_storage"),
		"@host.help":        i18n.T("cmd.prompt.mod.host_help"),
		"@mode":             i18n.T("cmd.prompt.mod.mode"),
		"@mode.a":           i18n.T("cmd.prompt.mod.mode_a"),
		"@mode.b":           i18n.T("cmd.prompt.mod.mode_b"),
		"@mode.c":           i18n.T("cmd.prompt.mod.mode_c"),
		"@char":             i18n.T("cmd.prompt.mod.char"),
		"@char.identity":    i18n.T("cmd.prompt.mod.char_identity"),
		"@char.description": i18n.T("cmd.prompt.mod.char_description"),
		"@char.personality": i18n.T("cmd.prompt.mod.char_personality"),
		"@char.scenario":    i18n.T("cmd.prompt.mod.char_scenario"),
		"@char.system":      i18n.T("cmd.prompt.mod.char_system"),
		"@char.book":        i18n.T("cmd.prompt.mod.char_book"),
	}
}

// builtinModuleViews 内置只读模块展示清单（设置窗展示 + 一键引用）。
func builtinModuleViews() []uigui.BuiltinModuleView {
	names := app.BuiltinModuleNames()
	labels := builtinModuleLabels()
	out := make([]uigui.BuiltinModuleView, 0, len(names))
	for _, n := range names {
		label := labels[n]
		if label == "" {
			label = i18n.T("cmd.prompt.mod.builtin_fallback")
		}
		out = append(out, uigui.BuiltinModuleView{Name: n, Label: label})
	}
	return out
}

// promptViewsOf config `prompts.modules` → 设置窗模块视图（按名排序：JSON map 无序，展示
// 须确定；模块间无顺序语义——顺序只在 persona 引用与 children 列表里）。
func promptViewsOf(p promptsConfig) []uigui.PromptModuleView {
	names := make([]string, 0, len(p.Modules))
	for name := range p.Modules {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]uigui.PromptModuleView, 0, len(names))
	for _, name := range names {
		m := p.Modules[name]
		out = append(out, uigui.PromptModuleView{Name: name, Text: m.Text, Children: append([]string(nil), m.Children...)})
	}
	return out
}

// cleanRefs 引用名清洗（去空白、去空、去重保序）。
func cleanRefs(refs []string) []string {
	out := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, r := range refs {
		name := strings.TrimSpace(r)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// validatePromptModules 用户模块名校验（S7/D144）：空名行跳过（未填完的新增行）；非空名
// 不得以 `@` 开头（保留给内置）、不得重复。
func validatePromptModules(mods []uigui.PromptModuleView) error {
	seen := map[string]bool{}
	for _, m := range mods {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, app.ReservedModulePrefix) {
			return errors.New(i18n.Tf("cmd.prompt.err.reserved_prefix",
				"name", strconv.Quote(name), "prefix", strconv.Quote(app.ReservedModulePrefix)))
		}
		if seen[name] {
			return errors.New(i18n.Tf("cmd.prompt.err.duplicate", "name", strconv.Quote(name)))
		}
		seen[name] = true
	}
	return nil
}

// previewPrompts 组合预览（S7/D144）：设置窗当前（未保存）模块树 + 引用 → 最终 system 文本。
// 与新建会话同规则（环境事实取本次装配、日期取当天），仅纯计算、不写入磁盘。
func (w *wiring) previewPrompts(mods []uigui.PromptModuleView, persona []string, legacy string) string {
	spec := app.PromptSpec{Persona: cleanRefs(persona), Legacy: legacy, UserName: w.cfg.Prompts.UserName}
	if len(mods) > 0 {
		spec.Modules = make(map[string]app.PromptModule, len(mods))
		for _, m := range mods {
			name := strings.TrimSpace(m.Name)
			if name == "" {
				continue
			}
			spec.Modules[name] = app.PromptModule{Text: m.Text, Children: cleanRefs(m.Children)}
		}
	}
	text, _ := app.NewPersonaComposer(spec, w.runtimeEnv(), time.Now).Compose()
	return text
}

// applyPromptTemplate 人格模板窄写回（D154）：只改 config 的 system_prompt 与 prompts
// 两键。历史窗遮罩的「默认模板」页签走这条路——不进全量 SettingsPatch，免得把同时开着的
// 设置窗刚改的主题/限额用旧快照盖回去。校验规则与设置页保存一致（模块名校验）。
func (w *wiring) applyPromptTemplate(p uigui.PromptTemplatePatch) error {
	if err := validatePromptModules(p.Modules); err != nil {
		return err
	}
	return persistConfig(w.cfgPath, func(generic map[string]any) {
		generic["system_prompt"] = p.SystemPrompt
		pSec, _ := generic["prompts"].(map[string]any)
		if pSec == nil {
			pSec = map[string]any{}
			generic["prompts"] = pSec
		}
		mods := map[string]any{}
		for _, m := range p.Modules {
			name := strings.TrimSpace(m.Name)
			if name == "" {
				continue
			}
			node := map[string]any{}
			if strings.TrimSpace(m.Text) != "" {
				node["text"] = m.Text
			}
			if children := cleanRefs(m.Children); len(children) > 0 {
				node["children"] = children
			}
			mods[name] = node
		}
		pSec["modules"] = mods
		pSec["persona"] = cleanRefs(p.Persona)
	})
}

// runtimeEnv 运行环境事实（D37 规则）：平台、终端形态与 TERM、特权沙盒目录，以及缺省调用
// 超时（D38 发现性，保留参数规则）。装配与设置窗预览共用，避免两处漂移。
func (w *wiring) runtimeEnv() app.RuntimeEnv {
	return app.RuntimeEnv{
		Platform:       runtime.GOOS + "/" + runtime.GOARCH,
		TERM:           os.Getenv("TERM"),
		SandboxDir:     w.sandboxDir,
		ToolTimeoutSec: int(w.toolTimeout.Seconds()),
	}
}
