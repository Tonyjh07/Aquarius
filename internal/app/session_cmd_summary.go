package app

// session_cmd_summary.go /summary 命令（D152，§7.3）：
//
//	/summary <id> <文本>   手写摘要，直接插到 id 之前（无模型调用）
//	/summary <id>          让当前模型总结 id 之上的历史后插入（失败只报错、树无损）
//
// 插入 = 领域 InsertBefore/InsertCommitted：摘要占 id 的原位置、id 及其子树整体后移一位，
// Head 不变。摘要成为新的压缩水位（装配只回传到摘要），故插入后清屏回放——转写区恒与 Head 一致。

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// execSummary 实现 /summary。
func (s *Session) execSummary(ctx context.Context, cmd port.Command) (string, error) {
	if len(cmd.Args) == 0 {
		return "", errors.New(i18n.T("usage.summary"))
	}
	id, err := s.resolveNode(cmd.Args[0])
	if err != nil {
		return "", err
	}
	if err := s.summaryTarget(id); err != nil {
		return "", err
	}

	if text := joinArgs(cmd.Args[1:]); text != "" {
		// 手写档：内容由用户给，不调模型、不记用量。
		if _, err := s.cur.InsertBefore(id, conversation.RoleSystem,
			[]conversation.Part{{Kind: conversation.PartText, Text: text}}); err != nil {
			return "", wrapSession("compact.err_insert", err)
		}
		if err := s.persist(ctx); err != nil {
			return "", err
		}
		return s.summaryAfterInsert(ctx, i18n.Tf("compact.inserted_manual", "id", id))
	}

	// 模型档：总结 id 之上的祖先链后插入（失败只报错，会话树不动）。
	node, err := s.agent.SummarizeBefore(ctx, s.cur, id)
	if errors.Is(err, ErrNoHistoryAbove) {
		return i18n.T("compact.no_history"), nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return i18n.T("compact.canceled"), nil
	}
	if err != nil {
		return "", err
	}
	if err := s.persist(ctx); err != nil {
		return "", err
	}
	return s.summaryAfterInsert(ctx, i18n.Tf("compact.inserted_tokens", "id", id,
		"in", node.Usage.InputTokens, "out", node.Usage.OutputTokens))
}

// summaryTarget 校验摘要目标：不能是 Root，也不能是会话首节点（父 = Root，即人格快照）——
// 摘要插在那里会顶到路径第二位、被装配当成 persona（persona 与压缩水位都按位置认），
// 水位语义随之失效；会话首节点之上本来也没有可总结的历史。
//
// 另拦一类**插了也不生效**的目标：装配的水位取路径上**最后一个** system，若目标之下每条
// 分支都已遇到 system（旧摘要），新摘要在任何路径上都会被旧摘要盖住——树里多一个节点、回执说
// 成功，上下文却一点没变（模型档还花了 token）。要重新总结，得把摘要插到旧摘要之后的节点
// 之前，让新摘要成为最后一个 system。
func (s *Session) summaryTarget(id conversation.MessageID) error {
	m, ok := s.cur.Find(id)
	if !ok {
		return errors.New(i18n.Tf("compact.no_such_node", "id", fmt.Sprintf("%q", id)))
	}
	if m.Role == conversation.RoleRoot || m.Parent == conversation.MessageID(s.cur.ID) {
		return errors.New(i18n.T("compact.root_target"))
	}
	if s.summaryCovered(id) {
		return errors.New(i18n.T("compact.covered"))
	}
	return nil
}

// summaryCovered 报告 id 之下（含自身）的**每条**路径是否都已遇到 system 节点：是 = 在
// 这里插摘要后，任何后代路径上的最后一个 system 都不会是新摘要。
func (s *Session) summaryCovered(id conversation.MessageID) bool {
	m, ok := s.cur.Find(id)
	if !ok {
		return false
	}
	if m.Role == conversation.RoleSystem {
		return true
	}
	kids := s.cur.ChildIDs(id)
	if len(kids) == 0 {
		return false
	}
	for _, k := range kids {
		if !s.summaryCovered(k) {
			return false
		}
	}
	return true
}

// summaryAfterInsert 插入摘要后的收尾：清屏回放（水位随之可见，转写区恒与 Head 一致）。
func (s *Session) summaryAfterInsert(ctx context.Context, line string) (string, error) {
	if err := s.emitClear(ctx); err != nil {
		return "", err
	}
	if _, err := s.replayHistory(ctx, line+i18n.T("session.compact.replay_suffix")); err != nil {
		return "", err
	}
	return line, nil
}
