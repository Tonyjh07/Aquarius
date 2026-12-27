package app

// budget.go 每日花费预算闸门（BUDGET）。
//
// 闸门放在**模型请求边界**：每次请求前查一次当日台账，到软线（默认上限的 80%）或硬线就
// 不再发请求，先把已累积的半轮提交进树，再挂一条 RoleInject 的可见记录（Source=budget）
// 说明哪一档触发了停止。记录同时留在会话树里，重启/回放/下一轮上下文都看得到。
//
// 每轮生成结束把本轮 usage 记进共享台账（带会话 ID），落盘由 budget 适配器原子写；
// 所有会话共享同一份当日台账，所以服务器角色多槽并发时全局上限也成立。

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ErrBudgetBlocked 每日预算到线：本轮在原请求发出前停住，已写可见记录，不是故障。
var ErrBudgetBlocked = errors.New("agent: daily budget blocked")

// ErrRunBudgetBlocked 任务单次运行预算到线：本轮在下一请求发出前停住并已写可见记录；
// 不是基础设施故障，但任务运行按失败记（超预算）。
var ErrRunBudgetBlocked = errors.New("agent: run budget blocked")

// runBudgetGateChecked 任务单次运行预算闸门（AUTO limits.budget_per_run_usd）：
// 按本轮新增节点与当前缓冲累计的花费判断；到线先提交已生成部分，再落一条宿主事实记录。
func (a *Agent) runBudgetGateChecked(ctx context.Context, c *conversation.Conversation, buf *turnBuffer, start int) error {
	limit := port.RunBudgetUSD(ctx)
	if limit <= 0 {
		return nil
	}
	spent := buf.usage.CostUSD
	path := c.Path()
	if start >= 0 && start < len(path) {
		for _, m := range path[start:] {
			spent += m.Usage.CostUSD
		}
	}
	if spent < limit {
		return nil
	}
	if buf.onlyInjects() {
		a.dropInjectsNoCommit(buf)
	} else if !buf.empty() {
		if _, err := a.finishTurn(ctx, c, buf, conversation.OutcomeDone); err != nil {
			return fmt.Errorf("%s: %w", i18n.T("agent.err_commit"), err)
		}
	}
	note := conversation.Message{
		ID:        a.ids.MessageID(),
		Parent:    c.Head,
		Role:      conversation.RoleInject,
		Content:   []conversation.Part{{Kind: conversation.PartText, Text: modeltext.RunBudgetStopNote(fmtMoney(spent, "USD"), fmtMoney(limit, "USD"))}},
		Source:    "task.budget",
		Trust:     conversation.TrustHost,
		CreatedAt: a.clock.Now(),
	}
	if err := c.AppendCommitted(note); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("agent.err_commit"), err)
	}
	_ = a.ui.Emit(ctx, port.HistoryEvent{Message: note})
	return ErrRunBudgetBlocked
}

// budgetStopSource 预算停止记录的注入来源（展示用，不匹配触发默认表里的任何前缀）。
const budgetStopSource = "budget"

// budgetGate 在模型请求前检查预算；stop 时收场并落可见记录，返回 ErrBudgetBlocked。
func (a *Agent) budgetGate(ctx context.Context, c *conversation.Conversation, buf *turnBuffer) error {
	if a.dayBudget == nil {
		return nil
	}
	_, stop, err := a.dayBudget.Check(c.ID)
	if err != nil {
		return fmt.Errorf("budget: %w", err)
	}
	if stop == nil {
		return nil
	}
	return a.stopForBudget(ctx, c, buf, stop)
}

// budgetGateChecked 请求边界闸门；台账自身报错（如日文件损坏）时先把未提交的半轮按
// error 收场再上抛，避免成功生成的半段内容留在内存缓冲里无声丢掉。
func (a *Agent) budgetGateChecked(ctx context.Context, c *conversation.Conversation, buf *turnBuffer) error {
	err := a.budgetGate(ctx, c, buf)
	if err == nil || errors.Is(err, ErrBudgetBlocked) {
		return err
	}
	if !buf.empty() {
		if _, cerr := a.finishTurn(ctx, c, buf, conversation.OutcomeError); cerr != nil {
			return fmt.Errorf("%w (commit failed: %v)", err, cerr)
		}
	}
	return err
}

// stopForBudget 预算到线时收场：先把已有半轮以 done 提交（有内容才提交），再挂一条
// 可见的预算记录节点（RoleInject、TrustHost、不触发新轮）并通知界面。
func (a *Agent) stopForBudget(ctx context.Context, c *conversation.Conversation, buf *turnBuffer, stop *port.BudgetStop) error {
	if buf.onlyInjects() {
		// 只有 steer 注入、还没有任何生成内容：退回队列不提交空 assistant 节点
		// （与上下文预算阻断同一口径）。
		a.dropInjectsNoCommit(buf)
	} else if !buf.empty() {
		if _, err := a.finishTurn(ctx, c, buf, conversation.OutcomeDone); err != nil {
			return fmt.Errorf("%s: %w", i18n.T("agent.err_commit"), err)
		}
	}
	note := conversation.Message{
		ID:        a.ids.MessageID(),
		Parent:    c.Head,
		Role:      conversation.RoleInject,
		Content:   []conversation.Part{{Kind: conversation.PartText, Text: budgetStopText(stop)}},
		Source:    budgetStopSource,
		Trust:     conversation.TrustHost,
		CreatedAt: a.clock.Now(),
	}
	if err := c.AppendCommitted(note); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("agent.err_commit"), err)
	}
	_ = a.ui.Emit(ctx, port.HistoryEvent{Message: note})
	return ErrBudgetBlocked
}

// budgetStopText 预算记录正文（模型面英文）：说明哪一档、软线还是硬线、已花与上限。
func budgetStopText(stop *port.BudgetStop) string {
	scope := "global daily"
	if stop.Scope == port.BudgetScopeSession {
		scope = "session daily"
	}
	line := "hard limit"
	if stop.Level == port.BudgetLevelSoft {
		line = "soft threshold"
	}
	return modeltext.BudgetStopNote(scope, line,
		fmtMoney(stop.Spent, stop.Currency), fmtMoney(stop.Limit, stop.Currency))
}

// recordDayBudget 记录一轮生成的用量到当日台账；写盘失败只提示，不打断已经完成的回答。
func (a *Agent) recordDayBudget(ctx context.Context, id conversation.ID, u conversation.Usage) {
	if a.dayBudget == nil {
		return
	}
	if err := a.dayBudget.Record(id, u); err != nil {
		_ = a.ui.Emit(ctx, port.NoticeEvent{
			Text:      i18n.Tf("session.budget.record_failed", "err", err),
			Attention: true,
		})
	}
}
