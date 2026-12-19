package app

// session_preset_reset.go 删除预设后的回落：文本换回全局人格，清空会话绑定。
// 命令面（/preset global）会先问缓存提示；这里由删除动作强制触发，不问。
// 落盘、清屏与回放由 Session 与装配根各自的调用点负责。

import (
	"context"
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// ResetPresetConversation 把一份已载入会话的人格换成给定的全局文本与尾段，并清掉
// settings.preset。返回新人格节点 ID 与是否真的改过；无 persona 节点时返回错误。
func ResetPresetConversation(c *conversation.Conversation, text, tail string) (conversation.MessageID, bool, error) {
	if c == nil {
		return "", false, errors.New(i18n.T("session.preset.no_persona"))
	}
	path := c.Path()
	if len(path) < 2 || path[1].Role != conversation.RoleSystem {
		return "", false, errors.New(i18n.T("session.preset.no_persona"))
	}
	prev := c.Settings.Clone()
	empty := ""
	next, err := patchSettings(prev, SessionSettingsPatch{Preset: &empty}, "")
	if err != nil {
		return "", false, err
	}
	m, err := c.Revise(path[1].ID,
		[]conversation.Part{{Kind: conversation.PartText, Text: text}}, conversation.Carry)
	if err != nil {
		return "", false, wrapSession("preset.revise", err)
	}
	c.Settings = next
	c.PersonaTail = strings.TrimSpace(tail)
	return m.ID, true, nil
}

// FallbackDeletedPreset 删除预设时，若本会话正绑定该预设，就回落「跟随全局」：
// 改写人格快照、清空绑定、落盘并重放历史。未绑定返回 false。
func (s *Session) FallbackDeletedPreset(ctx context.Context, name string) (bool, error) {
	if s.cur == nil || s.cur.Settings.Preset == "" || s.cur.Settings.Preset != name {
		return false, nil
	}
	text, tail := s.globalPersona()
	oldHead := s.cur.Head
	prev := s.cur.Settings.Clone()
	id, changed, err := ResetPresetConversation(s.cur, text, tail)
	if err != nil || !changed {
		return false, err
	}
	if err := s.persist(ctx); err != nil {
		return false, err
	}
	next := s.cur.Settings.Clone()
	s.pendingSettings.Store(nil)
	s.paintSettings(next)
	s.auditSettings(prev, next)
	s.markRewind(oldHead, id)
	if err := s.emitClear(ctx); err != nil {
		return false, err
	}
	if _, err := s.replayHistory(ctx, "replay.verb.preset"); err != nil {
		return false, err
	}
	return true, nil
}

// globalPersona 当前全局人格的展开结果：优先走预设目录（配置已热重载），目录缺失时
// 退回启动期组合器。
func (s *Session) globalPersona() (string, string) {
	if s.presets != nil {
		if text, tail, ok := s.presets.Compose(""); ok {
			return text, tail
		}
	}
	if s.persona != nil {
		text, _ := s.persona.Compose()
		return text, s.persona.ComposeTail()
	}
	return modeltext.DefaultSystem, ""
}
