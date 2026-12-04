package app

// truncate.go 上下文管理的截断档（2026-12-03）：按 `context.manage.truncate` 裁剪**本轮请求**，
// 不改会话树。compact 档生成摘要失败时回退到这里，与主动截断读同一份配置。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// defaultToolOutputChars limits.tool_output_chars 的内置默认（与旧配置模板同值）。
const defaultToolOutputChars = 20000

// toolClippedNote 随请求发给模型的省略标注：进入模型上下文的字符串一律英文。
const toolClippedNote = "\n[tool output clipped]"

// applyTruncate 按配置的策略与参数裁一轮请求。cause 非空 = compact 失败后的回退，
// 提示语带上原因；空 = truncate 档主动裁剪。
// 返回 -1 表示裁完仍超上限：与 none 档同法中止本轮（提示而不硬发），消息留在树里。
func (a *Agent) applyTruncate(ctx context.Context, req port.GenerateRequest, marks []sectionMark, est int, cause ...error) (port.GenerateRequest, []sectionMark, int) {
	mg := a.manageConfig()
	target := int(float64(a.maxCtx)*mg.TargetRatio + 0.5)
	msgs := req.Messages
	if mg.Strategy == TruncateToolFirst {
		limit := a.cfg.ToolOutputChars
		if limit <= 0 {
			limit = defaultToolOutputChars
		}
		// 再压一档 = 压到工具结果上限的一半，而不是重复套同一个上限（Runner 已做过一次，
		// 照原上限再压等于没压）。不够再走 oldest 丢整条消息。
		msgs = compressToolOutputs(msgs, limit/2)
	}
	lead := 0
	for lead < len(msgs) && msgs[lead].Role == port.PromptSystem {
		lead++
	}
	kept, omitted := a.est.trimWithFloor(ctx, msgs, target, recentTurnFloor(msgs, mg.KeepRecentTurns), req.Tools...)
	marks = shiftMarks(marks, lead, omitted)
	req.Messages = kept

	text := i18n.Tf("compact.manage.truncated", "n", omitted, "target", target)
	if len(cause) > 0 && cause[0] != nil {
		text = i18n.Tf("compact.auto_failed", "err", cause[0]) + text
	}
	// 裁剪改变了本轮模型看到的内容 → 必须立刻可见。
	_ = a.ui.Emit(ctx, port.NoticeEvent{Text: text, Attention: true})

	ne, _ := a.est.Estimate(ctx, req)
	if ne >= a.maxCtx {
		_ = a.ui.Emit(ctx, port.NoticeEvent{
			Text:      i18n.Tf("compact.manage.still_over", "est", ne, "max", a.maxCtx),
			Attention: true,
		})
		return req, marks, -1
	}
	return req, marks, ne
}

// recentTurnFloor 最近 N 轮（按 user 消息数）的起始下标，floor 及其后的消息不参与裁剪。
// N<=0 = 按 token 目标自动（0，整段可裁）；不足 N 轮 = len(msgs)（全保护，宁可发不出去
// 也不丢用户刚说的话）。
func recentTurnFloor(msgs []port.PromptMessage, n int) int {
	if n <= 0 {
		return 0
	}
	seen := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != port.PromptUser {
			continue
		}
		seen++
		if seen == n {
			return i
		}
	}
	return len(msgs)
}

// compressToolOutputs 把超长工具结果的正文压到 limit 字符内并标注省略，返回新切片。
// 只改消息内容不改条数，段标签下标因此不受影响。
func compressToolOutputs(msgs []port.PromptMessage, limit int) []port.PromptMessage {
	if limit <= 0 {
		return msgs
	}
	out := append([]port.PromptMessage(nil), msgs...)
	for i := range out {
		if out[i].Role != port.PromptTool {
			continue
		}
		// Content 也得深拷贝：消息是值，切片是引用，改它就是在改调用方的原件。
		out[i].Content = append([]port.PromptPart(nil), out[i].Content...)
		for j := range out[i].Content {
			p := &out[i].Content[j]
			runes := []rune(p.Text)
			if len(runes) <= limit {
				continue
			}
			p.Text = string(runes[:limit]) + toolClippedNote
		}
	}
	return out
}
