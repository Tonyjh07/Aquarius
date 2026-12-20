package app

// confirm_recovery.go 待确认请求的跨重启收尾（SRV4b）。
//
// 等待确认前把会话落盘并记一条 sidecar 标记（会话 ID + 当时 Head）；确认返回后清标记。
// 重启时仍有标记且会话 Head 未前进，说明上一进程死在确认等待里：追加一个 OutcomeError
// 的 assistant 节点，正文固定为 pending confirm lost after restart。不恢复、不静默放行。

import (
	"context"
	"errors"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// PendingConfirmLostText 重启后丢失待确认请求时的收尾正文（模型与界面都看这一句）。
const PendingConfirmLostText = "pending confirm lost after restart"

// ConfirmRecoveryAudit 重启收尾的审计面；nil = 不记。
type ConfirmRecoveryAudit interface {
	ConfirmLost(sessionID, oldHead, newHead string)
}

// ConfirmRecoveryDeps 启动恢复依赖。
type ConfirmRecoveryDeps struct {
	Store   port.ConversationStore
	IDs     port.IDGen
	Clock   port.Clock
	Journal port.ConfirmRecoveryJournal
	Audit   ConfirmRecoveryAudit
}

// RecoverPendingConfirms 扫描标记并给丢失确认的会话收尾。
func RecoverPendingConfirms(ctx context.Context, d ConfirmRecoveryDeps) error {
	if d.Journal == nil || d.Store == nil || d.IDs == nil {
		return nil
	}
	for _, m := range d.Journal.Pending() {
		if m.Session == "" || m.Head == "" {
			_ = d.Journal.Remove(m.Session)
			continue
		}
		c, err := d.Store.Load(ctx, conversation.ID(m.Session))
		if err != nil {
			if errors.Is(err, port.ErrConversationNotFound) {
				_ = d.Journal.Remove(m.Session)
				continue
			}
			return err
		}
		if string(c.Head) != m.Head {
			// Head 已经前进（确认其实已答完/进程继续写过）：不是丢失的等待，只清标记。
			if err := d.Journal.Remove(m.Session); err != nil {
				return err
			}
			continue
		}
		node := conversation.Message{
			ID:        d.IDs.MessageID(),
			Parent:    c.Head,
			Role:      conversation.RoleAssistant,
			Outcome:   conversation.OutcomeError,
			Content:   []conversation.Part{{Kind: conversation.PartText, Text: PendingConfirmLostText}},
			CreatedAt: d.Clock.Now(),
		}
		if err := c.AppendCommitted(node); err != nil {
			return err
		}
		if err := d.Store.Save(ctx, c); err != nil {
			return err
		}
		if err := d.Journal.Remove(m.Session); err != nil {
			return err
		}
		if d.Audit != nil {
			d.Audit.ConfirmLost(m.Session, m.Head, string(c.Head))
		}
	}
	return nil
}

// sessionConfirmWait 把等待边界接到当前会话：落盘 + Mark，返回时 Clear。
type sessionConfirmWait struct{ s *Session }

var _ port.ConfirmWait = sessionConfirmWait{}

func (w sessionConfirmWait) BeforeConfirm(ctx context.Context) {
	s := w.s
	if s == nil || s.cur == nil || s.confirmJournal == nil {
		return
	}
	if err := s.persist(ctx); err != nil {
		s.confirmLog(err)
		return
	}
	if err := s.confirmJournal.Mark(string(s.cur.ID), string(s.cur.Head)); err != nil {
		s.confirmLog(err)
	}
}

func (s *Session) confirmLog(err error) {
	if s != nil && s.log != nil {
		s.log(port.LogWarn, "Session", "log.session.confirm_journal", "log.act.dropped", "err", err)
	}
}

func (w sessionConfirmWait) AfterConfirm(ctx context.Context) {
	s := w.s
	if s == nil || s.cur == nil || s.confirmJournal == nil {
		return
	}
	// ctx 被取消（停止键 / 进程优雅退出 / 工具超时）不算确认已有答案：保留标记，
	// 由下次启动按 Head 是否前进清理——Head 未前进就补明确错误节点，不静默留半轮。
	if ctx.Err() != nil {
		return
	}
	if err := s.confirmJournal.Clear(string(s.cur.ID)); err != nil {
		s.confirmLog(err)
	}
}

// sessionJournalConfirmer 把会话命令的确认等待也套上同一套标记（落盘 → Mark → Clear）。
// 只包 s.confirmer（用户命令路径）；模型工具链由 toolrun 的 ConfirmWait 钩子负责，不重复包。
type sessionJournalConfirmer struct {
	s     *Session
	inner port.Confirmer
}

var _ port.Confirmer = sessionJournalConfirmer{}

func (c sessionJournalConfirmer) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	w := sessionConfirmWait{s: c.s}
	w.BeforeConfirm(ctx)
	defer w.AfterConfirm(ctx)
	return c.inner.Confirm(ctx, req)
}
