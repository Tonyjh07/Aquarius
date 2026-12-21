package app

// runsettle.go Turn 循环的收场分派（从 Run 拆出，避免一个函数里同时装编排与四种终态）。
//
// 这里只搬代码不改语义：取消不报错误、工具故障先提交再上抛、无调用时收场或接着跑。

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
)

// finishWithError 落 error 节点后把错误带标签上抛；提交也失败时两个原因都保留。
func (a *Agent) finishWithError(ctx context.Context, c *conversation.Conversation, buf *turnBuffer, cause error, label string) error {
	if _, cerr := a.finishTurn(ctx, c, buf, conversation.OutcomeError); cerr != nil {
		return fmt.Errorf("%s: %w (commit failed: %v)", i18n.T(label), cause, cerr)
	}
	return fmt.Errorf("%s: %w", i18n.T(label), cause)
}

// finishCanceled 按取消收场：已生成部分入树，返回 nil（可 /edit 重试）。
func (a *Agent) finishCanceled(ctx context.Context, c *conversation.Conversation, buf *turnBuffer, label string) error {
	if _, cerr := a.finishTurn(ctx, c, buf, conversation.OutcomeCancelled); cerr != nil {
		return fmt.Errorf("%s: %w", i18n.T(label), cerr)
	}
	return nil
}

// settleRound 一轮生成之后的收场分派。mid/buf 走指针是因为切段会换掉两者。
// 返回 cont=true = 还有调用或刚切了段，Run 继续下一轮；false = Run 返回 err（可能为 nil）。
func (a *Agent) settleRound(ctx context.Context, c *conversation.Conversation, mid *conversation.MessageID, buf **turnBuffer, calls []tool.Call, recvErr, toolErr error, sentEstimate int) (bool, error) {
	// 服务端实测 usage 回校估算（D26①→③）：raw 与 actual 必须同请求，逐轮校准。
	ru := (*buf).round
	if ru.InputTokens > 0 {
		a.est.Calibrate(sentEstimate, ru.InputTokens)
	}
	// BUDGET：每轮生成结束把本轮用量记进当日台账（异常/取消轮有实测用量也照记）。
	a.recordDayBudget(ctx, c.ID, ru)
	(*buf).sealRound()

	switch {
	case recvErr != nil:
		if errors.Is(recvErr, context.Canceled) || errors.Is(recvErr, context.DeadlineExceeded) {
			return false, a.finishCanceled(ctx, c, *buf, "agent.err_commit_cancel")
		}
		return false, a.finishWithError(ctx, c, *buf, recvErr, "agent.err_generate")
	case toolErr != nil:
		// 装配级故障：失败结果已填进分片，提交 Turn 节点后上抛。
		// 取消（Ctrl+C / 超时）按取消收场，不作为错误呈现（§10）。
		if _, cerr := a.finishTurn(ctx, c, *buf, conversation.OutcomeDone); cerr != nil {
			return false, fmt.Errorf("%w (commit failed: %v)", toolErr, cerr)
		}
		if errors.Is(toolErr, context.Canceled) || errors.Is(toolErr, context.DeadlineExceeded) {
			return false, nil
		}
		return false, toolErr
	case len(calls) == 0:
		// 本可收场——但收尾之前再看一眼引导（D273）：有人插话就不收场，接着跑。
		var cut bool
		var cerr error
		if *mid, *buf, cut, cerr = a.cutSegment(ctx, c, *mid, *buf); cerr != nil {
			return false, fmt.Errorf("%s: %w", i18n.T("agent.err_segment"), cerr)
		}
		if cut {
			return true, nil
		}
		// 本来要收场：还有待发 steer 注入就续跑同一 Turn（不记 owedTurn、不起新 Turn；
		// 下一次循环顶部的请求边界会把它们取进缓冲）。
		if ctx.Err() == nil && a.injects != nil && a.injects.hasSteerInjections() {
			return true, nil
		}
		if _, cerr := a.finishTurn(ctx, c, *buf, conversation.OutcomeDone); cerr != nil {
			return false, fmt.Errorf("%s: %w", i18n.T("agent.err_commit"), cerr)
		}
		return false, nil
	}
	return true, nil
}
