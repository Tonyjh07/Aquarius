package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// SetTitle 修改当前会话标题并落盘（远程多端改名走这里，不经过命令解析）。
func (s *Session) SetTitle(ctx context.Context, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("session: empty title")
	}
	if s.cur == nil {
		return errors.New("session: no current conversation")
	}
	s.cur.Title = title
	s.cur.UpdatedAt = s.clock.Now()
	if err := s.persist(ctx); err != nil {
		return err
	}
	return nil
}

// RecordParticipant 在当前会话元数据里登记参与者（按 DeviceID 合并，更新名字快照与末次
// 出现时间）并落盘。空 DeviceID 忽略。
func (s *Session) RecordParticipant(ctx context.Context, deviceID, name string, at time.Time) error {
	if deviceID == "" || s.cur == nil {
		return nil
	}
	touchParticipant(&s.cur.Participants, deviceID, name, at)
	if err := s.persist(ctx); err != nil {
		return err
	}
	return nil
}

// TouchParticipant 在内存会话里登记参与者但不落盘（批量落盘由调用方负责）。
func TouchParticipant(c *conversation.Conversation, deviceID, name string, at time.Time) {
	if c == nil || deviceID == "" {
		return
	}
	touchParticipant(&c.Participants, deviceID, name, at)
}

func touchParticipant(list *[]conversation.Participant, deviceID, name string, at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	for i := range *list {
		if (*list)[i].DeviceID == deviceID {
			if name != "" {
				(*list)[i].Name = name
			}
			(*list)[i].LastSeen = at
			return
		}
	}
	*list = append(*list, conversation.Participant{DeviceID: deviceID, Name: name, FirstSeen: at, LastSeen: at})
}

// RemoveConversationFiles 把一个会话移入回收站（未配置回收站则直接删），不切换当前会话、
// 不创建继任。供服务器别端删除会话使用；会先撤掉该会话的后台 watcher。
func (s *Session) RemoveConversationFiles(ctx context.Context, id conversation.ID) error {
	s.cancelWatchersFor(id)
	if ts := s.trashStore(); ts != nil {
		return ts.MoveToTrash(ctx, s.trashDir, id)
	}
	if err := s.store.Remove(ctx, id); err != nil {
		return fmt.Errorf("session: %w", err)
	}
	return nil
}

// ConversationExists 检查存储层是否还有这个会话。
func (s *Session) ConversationExists(ctx context.Context, id conversation.ID) (bool, error) {
	sums, err := s.store.List(ctx)
	if err != nil {
		return false, err
	}
	for _, sm := range sums {
		if sm.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// renameConversationFile 载入磁盘会话改标题后写回（非当前会话的改名）。
func (s *Session) renameConversationFile(ctx context.Context, id conversation.ID, title string) error {
	c, err := s.store.Load(ctx, id)
	if err != nil {
		return err
	}
	c.Title = strings.TrimSpace(title)
	c.UpdatedAt = s.clock.Now()
	if err := s.store.Save(ctx, c); err != nil {
		return err
	}
	return nil
}

// VisibleMessages 会话当前可见的历史路径（跳过 Root、persona 与压缩水位之前的节点），
// 与 replayHistory 同一套规则。服务器快照/翻页读取非活槽会话时使用。
func VisibleMessages(c *conversation.Conversation) []conversation.Message {
	if c == nil {
		return nil
	}
	path := c.Path()
	personaIdx, watermarkIdx := waterline(path)
	start := 1
	if personaIdx >= 0 {
		start = personaIdx + 1
	}
	if watermarkIdx >= 0 {
		start = watermarkIdx
	}
	if start >= len(path) {
		return nil
	}
	return path[start:]
}

// GraphFor 纯从磁盘会话构建树只读视图（非活槽会话的 /tree 用）。
func GraphFor(c *conversation.Conversation) (port.TreeGraph, bool) {
	if c == nil {
		return port.TreeGraph{}, false
	}
	return makeTreeSnapshot(c).graph, true
}

// NodeTextFor 纯从磁盘会话取节点正文全文（非活槽会话的 /node 用）。
func NodeTextFor(c *conversation.Conversation, id conversation.MessageID) (string, bool) {
	if c == nil {
		return "", false
	}
	snap := makeTreeSnapshot(c)
	m, ok := snap.msgs[id]
	if !ok {
		return "", false
	}
	return nodeBodyText(m), true
}

// RenameOther 改名非当前会话（服务端多端改名）；当前会话的改名走 SetTitle。
func (s *Session) RenameOther(ctx context.Context, id conversation.ID, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("session: empty title")
	}
	if s.cur != nil && s.cur.ID == id {
		return s.SetTitle(ctx, title)
	}
	if err := s.renameConversationFile(ctx, id, title); err != nil {
		return fmt.Errorf("session: %s: %w", i18n.Tf("err.load_conversation", "id", id), err)
	}
	return nil
}
