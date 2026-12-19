package app

// manage.go 上下文管理三态（2026-12-03）：none 不处理、truncate 截断、compact 自动压缩。
//
// 这一层只管「本轮请求怎么装配」，不改会话树。已入树的摘要、日期说明与工具产出不因
// 模式切换而回溯清理——树是回溯与审计的依据，删节点等于改写历史。
//
// 配置由装配根解析后传入；`Config.Manage` 零值（直接构造 Agent 的测试与嵌入方）走
// `CompactThreshold` 的旧行为，请求体与引入本配置之前逐字节相同。

import (
	"context"
	"errors"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 上下文管理的三个档位与两种截断策略。字符串与 `context.manage` 的配置值逐字一致，
// 命令面与视图都直接用它们，不另起一套叫法。
const (
	ManageNone     = "none"
	ManageTruncate = "truncate"
	ManageCompact  = "compact"

	TruncateOldest    = "oldest"
	TruncateToolFirst = "tool_first"
)

// ManageConfig 上下文管理的生效配置（装配根解析后的值，不含原始 JSON 形态）。
type ManageConfig struct {
	Mode            string  // none | truncate | compact
	WarnAt          float64 // none：到这个比例先提示（默认 0.85）
	Strategy        string  // oldest | tool_first
	KeepRecentTurns int     // 0 = 按 token 目标自动裁剪
	TargetRatio     float64 // 裁到上限的这个比例（默认 0.6）
	Threshold       float64 // 触发比例（默认 0.7）
	Prompt          string  // 自定义压缩提示词；空 = 内置模板
}

// defaultManage 直接构造 Agent 的缺省：三态里的 compact，与旧 `CompactThreshold` 同值。
func defaultManage(threshold float64) ManageConfig {
	return ManageConfig{
		Mode: ManageCompact, WarnAt: 0.85, Strategy: TruncateOldest,
		TargetRatio: 0.6, Threshold: threshold,
	}
}

// manageConfig 当前生效配置。存的是不可变快照指针：热切换整份换掉，读的人不会看到半新半旧。
func (a *Agent) manageConfig() ManageConfig {
	p := a.manage.Load()
	if p == nil {
		return defaultManage(a.compactThreshold())
	}
	return *p
}

// compactThreshold 旧字段的兜底值（直接构造 Agent 时才有意义）。
func (a *Agent) compactThreshold() float64 {
	if a.cfg.CompactThreshold > 0 {
		return a.cfg.CompactThreshold
	}
	return DefaultCompactThreshold
}

// manageMode 当前档位。
func (a *Agent) manageMode() string { return a.manageConfig().Mode }

// setManageMode 会话内切换档位（`/context mode`）。只换档位，其余参数保持装配时的值——
// 用户说「先别处理了」不该顺手把调好的截断参数也重置掉。
// 告警状态跟着重置：切到同一比例不该因为上次已经提示过就保持沉默。
func (a *Agent) setManageMode(mode string) error {
	switch mode {
	case ManageNone, ManageTruncate, ManageCompact:
	default:
		return errors.New(i18n.Tf("session.ctx.mode_bad", "value", mode))
	}
	next := a.manageConfig()
	next.Mode = mode
	a.manage.Store(&next)
	a.warned.Store(false)
	return nil
}

// warnOnce none 模式的提前提示：一个档位周期只提示一次。到上限的阻断提示不受此限。
func (a *Agent) warnOnce() bool { return a.warned.CompareAndSwap(false, true) }

// applyManagement 按档位处理本轮请求。四个返回值的后两个：blocked = 预算闸拦下、本轮不发；
// tried = 本轮真的动过请求（摘要或截断），调用方据此置 autoTried——每次 Run 至多一次。
func (a *Agent) applyManagement(ctx context.Context, c *conversation.Conversation, req port.GenerateRequest, marks []sectionMark, est int, buf *turnBuffer, autoTried bool) (port.GenerateRequest, []sectionMark, int, bool, bool) {
	if a.manageMode() == ManageNone {
		return req, marks, est, a.guardBudget(ctx, est) < 0, false
	}
	if autoTried || est < a.compactAtNow() {
		return req, marks, est, false, false
	}
	if a.manageMode() == ManageTruncate {
		req, marks, est = a.applyTruncate(ctx, req, marks, est)
		return req, marks, est, est < 0, true
	}
	req, marks, est = a.autoCompact(ctx, c, req, marks, est, buf)
	return req, marks, est, false, true
}

// dropCompactTool none 档下从工具面摘掉 context_compact：用户明确选了「不处理」，
// 模型就不该自助生成摘要。`/compact` 是用户的动作，走独立轨，不受这一步影响。
// 返回新切片，不改 runner 给的原件（原件可能被别处共用）。
func dropCompactTool(specs []tool.Spec, mode string) []tool.Spec {
	if mode != ManageNone || len(specs) == 0 {
		return specs
	}
	out := make([]tool.Spec, 0, len(specs))
	for _, sp := range specs {
		if sp.Name == "context_compact" {
			continue
		}
		out = append(out, sp)
	}
	return out
}
