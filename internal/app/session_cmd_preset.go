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

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
)

// PromptPresets 提示词预设目录（PRESET）。装配根按 config `prompts.presets` 实现：
// Names 返回预设名（已排序）；Compose 把预设名展开成最终 system 文本，
// name 为空表示「跟随全局」。名字不认识时 ok=false。
type PromptPresets interface {
	Names() []string
	Compose(name string) (text string, ok bool)
}

// execPreset 实现 /preset：无参列预设与当前绑定；`/preset <名字>` 切换到该预设；
// `/preset global` 回到跟随全局。
func (s *Session) execPreset(ctx context.Context, args []string) (string, error) {
	if s.presets == nil {
		return "", errors.New(i18n.T("session.preset.unavailable"))
	}
	if len(args) == 0 {
		return s.presetReport(), nil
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
	text, ok := s.presets.Compose(target)
	if !ok {
		return "", errors.New(i18n.Tf("session.preset.unknown", "name", raw,
			"names", strings.Join(s.presets.Names(), ", ")))
	}
	path := s.cur.Path()
	if len(path) < 2 || path[1].Role != conversation.RoleSystem {
		return "", errors.New(i18n.T("session.preset.no_persona"))
	}
	pid := path[1].ID
	if strings.TrimSpace(text) == "" {
		text = defaultSystem
	}
	cur := s.EffectiveSettings().Preset
	if cur == target && strings.TrimSpace(personaText(path[1])) == strings.TrimSpace(text) {
		return i18n.Tf("session.preset.already", "name", presetLabel(target)), nil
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
		b.WriteString(mark + n + "\n")
	}
	if cur == "" {
		b.WriteString(i18n.T("session.preset.current_global"))
	} else {
		b.WriteString(i18n.Tf("session.preset.current", "name", cur))
	}
	return strings.TrimRight(b.String(), "\n")
}

// presetLabel 绑定的展示名：空 = 跟随全局。
func presetLabel(name string) string {
	if name == "" {
		return i18n.T("session.preset.global")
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
