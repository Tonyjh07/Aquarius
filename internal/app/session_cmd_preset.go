package app

// session_cmd_preset.go /preset：提示词预设（PRESET）的命令面。
//
// 预设就是「一个称呼 + 一组 persona 模块引用」的命名组合，定义在 config 的
// `prompts.presets` 里。切换预设走的是改人格已有的那条路——修订会话首 system 节点
// （Carry，历史整体转移）：树里的 persona 节点始终是事实，装配仍按 §7.1 读它。
// 代价是前缀缓存失效一次，这是已知限制（会掉缓存的操作另由 CACHEWARN 告知）。
//
// 绑定名记进会话级设置 `preset`：它只回答「这个会话选的哪个预设」，
// 不参与装配；真正的文本在 persona 节点里。

import (
	"context"
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// PromptPresets 提示词预设目录（PRESET）。装配根按内置五个预设 + config `prompts.presets`
// 实现：Names 返回预设名（已排序）；Compose 把预设名展开成最终 system 首段与尾注入段，
// name 为空表示「跟随全局」。名字不认识时 ok=false。
type PromptPresets interface {
	Names() []string
	Compose(name string) (text, tail string, ok bool)
	// Builtin 该名字是否来自内置预设（/preset 列表里带标记；同名配置覆盖后算用户预设）。
	Builtin(name string) bool
}

// PromptPresetSaver 可选写侧：/preset save <名字> 把当前人格文本落到 prompts.modules
// 并登记一条引用它的预设。未实现 = 只读预设目录，命令报「不能保存」。
type PromptPresetSaver interface {
	SaveSessionPreset(name, text, base string) error
}

// execPreset 实现 /preset：无参列预设与当前绑定；`/preset <名字>` 切换到该预设；
// `/preset global` 回到跟随全局；`/preset save <名字>` 把当前人格文本存为预设。
func (s *Session) execPreset(ctx context.Context, args []string) (string, error) {
	if s.presets == nil {
		return "", errors.New(i18n.T("session.preset.unavailable"))
	}
	if len(args) == 0 {
		return s.presetReport(), nil
	}
	if strings.EqualFold(args[0], "save") {
		return s.savePreset(args)
	}
	if len(args) != 1 {
		return "", errors.New(i18n.T("usage.preset"))
	}
	raw := strings.TrimSpace(args[0])
	target := raw
	switch strings.ToLower(raw) {
	case "global", "default":
		target = ""
	}
	text, tail, ok := s.presets.Compose(target)
	if !ok {
		return "", errors.New(i18n.Tf("session.preset.unknown", "name", raw,
			"names", strings.Join(s.presets.Names(), ", ")))
	}
	path := s.cur.Path()
	if len(path) < 2 || path[1].Role != conversation.RoleSystem {
		return "", errors.New(i18n.T("session.preset.no_persona"))
	}
	pid := path[1].ID
	tail = strings.TrimSpace(tail)
	cur := s.EffectiveSettings().Preset
	if cur == target && strings.TrimSpace(personaText(path[1])) == strings.TrimSpace(text) &&
		strings.TrimSpace(s.cur.PersonaTail) == tail {
		return i18n.Tf("session.preset.already", "name", presetLabel(target)), nil
	}
	// CACHEWARN：切换预设修订人格（路径第 1 条）并保留其后全部历史——前缀缓存失效一次。
	if len(path) > 2 {
		ok, cerr := s.confirm(ctx, i18n.Tf("cachewarn.preset_prompt", "n", len(path)-2))
		if cerr != nil {
			return "", cerr
		}
		if !ok {
			return i18n.T("cachewarn.canceled"), nil
		}
	}
	oldHead := s.cur.Head
	prev := s.cur.Settings.Clone()
	next, err := patchSettings(prev, SessionSettingsPatch{Preset: &target}, s.resolve(prev).PermCeiling)
	if err != nil {
		return "", err
	}
	m, err := s.cur.Revise(pid, []conversation.Part{{Kind: conversation.PartText, Text: text}}, conversation.Carry)
	if err != nil {
		return "", wrapSession("preset.revise", err)
	}
	s.cur.Settings = next
	s.cur.PersonaTail = tail
	if err := s.persist(ctx); err != nil {
		return "", err
	}
	s.pendingSettings.Store(nil)
	s.paintSettings(next)
	s.auditSettings(prev, next)
	s.markRewind(oldHead, m.ID)
	if err := s.emitClear(ctx); err != nil {
		return "", err
	}
	if _, err := s.replayHistory(ctx, "replay.verb.preset"); err != nil {
		return "", err
	}
	return i18n.Tf("session.preset.switched", "name", presetLabel(target)), nil
}

// savePreset 实现 `/preset save <名字>`：当前人格首段与尾段拼回文本（尾段写回
// `[[tail]]` 标记之后），文本落进 prompts.modules，预设引用该模块。当前会话不改绑。
func (s *Session) savePreset(args []string) (string, error) {
	if len(args) != 2 {
		return "", errors.New(i18n.T("usage.preset"))
	}
	name := strings.TrimSpace(args[1])
	if err := ValidatePresetName(name); err != nil {
		return "", err
	}
	saver, ok := s.presets.(PromptPresetSaver)
	if !ok {
		return "", errors.New(i18n.T("session.preset.save_unavailable"))
	}
	path := s.cur.Path()
	if len(path) < 2 || path[1].Role != conversation.RoleSystem {
		return "", errors.New(i18n.T("session.preset.no_persona"))
	}
	head := strings.TrimSpace(personaText(path[1]))
	tail := strings.TrimSpace(s.cur.PersonaTail)
	text := head
	if tail != "" {
		text += "\n[[tail]]\n" + tail
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New(i18n.T("session.preset.save_empty"))
	}
	if err := saver.SaveSessionPreset(name, text, s.EffectiveSettings().Preset); err != nil {
		return "", err
	}
	return i18n.Tf("session.preset.saved", "name", name, "module", PresetModuleName(name)), nil
}

// ValidatePresetName 预设名校验（命令面与设置面共用）：空名与 @ 前缀拒绝。
func ValidatePresetName(name string) error {
	n := strings.TrimSpace(name)
	if n == "" || strings.HasPrefix(n, ReservedModulePrefix) {
		return errors.New(i18n.T("session.preset.err.name"))
	}
	return nil
}

// PresetModuleName 存为预设时生成的用户模块名（不以 @ 开头，避开内置保留前缀）。
func PresetModuleName(name string) string { return "preset." + strings.TrimSpace(name) }

// presetReport 列出可用预设与当前绑定。
func (s *Session) presetReport() string {
	cur := s.EffectiveSettings().Preset
	var b strings.Builder
	b.WriteString(i18n.T("session.preset.head") + "\n")
	names := s.presets.Names()
	if len(names) == 0 {
		b.WriteString("  " + i18n.T("session.preset.none") + "\n")
	}
	for _, n := range names {
		mark := "  "
		if n == cur {
			mark = "* "
		}
		line := mark + presetLabel(n)
		if s.presets.Builtin(n) {
			line += "  " + i18n.T("session.preset.builtin_tag")
		}
		b.WriteString(line + "\n")
	}
	if cur == "" {
		b.WriteString(i18n.T("session.preset.current_global"))
	} else {
		b.WriteString(i18n.Tf("session.preset.current", "name", cur))
		if tail := strings.TrimSpace(s.cur.PersonaTail); tail != "" {
			b.WriteString("\n" + i18n.T("session.preset.tail_head") + " " + tail)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// presetLabel 绑定的展示名：空 = 跟随全局；内置预设另给本地化名（direct → 直接）。
func presetLabel(name string) string {
	if name == "" {
		return i18n.T("session.preset.global")
	}
	if _, ok := BuiltinPresetByName(name); ok {
		if local := i18n.T("session.preset.builtin." + name); local != "session.preset.builtin."+name {
			return i18n.Tf("session.preset.label.builtin", "name", name, "local", local)
		}
	}
	return name
}

// personaText 取人格节点里的正文（只读首段文本）。
func personaText(m conversation.Message) string {
	for _, p := range m.Content {
		if p.Kind == conversation.PartText {
			return p.Text
		}
	}
	return ""
}
