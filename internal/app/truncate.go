package app

// truncate.go 上下文管理的截断档（2026-12-03）：按 `context.manage.truncate` 裁剪**本轮请求**，
// 不改会话树。compact 档生成摘要失败时回退到这里，与主动截断读同一份配置。

import (
	"context"
	"fmt"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// defaultToolOutputChars limits.tool_output_chars 的内置默认（与旧配置模板同值）。
const defaultToolOutputChars = 20000

// toolClippedNote 随请求发给模型的省略标注：进入模型上下文的字符串一律英文。
const toolClippedNote = "\n[tool output clipped]"

// truncateNoteFmt 截断后给模型的交代（`context.manage` 截断档）：模型看到的历史从中间
// 开始，而它分不清「宿主裁掉了」与「对话本来就从这开始」。不说这一句，它会把缺失当成
// 事实（否认之前说过的话，或把已经答过的问题再问一遍）。与压缩摘要的
// `[Conversation summary of earlier turns; ...]` 同一个思路：省略要留痕。
const truncateNoteFmt = "\n\n[Host note: %d earlier messages are not shown because they did " +
	"not fit the context window. This conversation does not start at the first message you " +
	"see; if something from before that point matters, ask the user.]"

// appendTruncateNote 把交代拼到首条 system 末尾，并记一段标签给 `/context` 看。
// 不改条数与角色：插入一条独立 system 会在部分端点被判非法，而动 user 消息又会
// 让「这是用户说的」失真，附在 persona 之后是同一处、同一类的追加（与常驻声明同法）。
func appendTruncateNote(req *port.GenerateRequest, marks []sectionMark, omitted int) []sectionMark {
	if omitted <= 0 || len(req.Messages) == 0 || req.Messages[0].Role != port.PromptSystem {
		return marks
	}
	part := len(req.Messages[0].Content)
	req.Messages[0].Content = append(req.Messages[0].Content,
		port.PromptPart{Kind: port.PromptText, Text: fmt.Sprintf(truncateNoteFmt, omitted)})
	return append(marks, sectionMark{Msg: 0, Part: part, Kind: labelTruncated})
}

// applyTruncate 按配置的策略与参数裁一轮请求。cause 非空 = compact 失败后的回退，
// 提示语带上原因；空 = truncate 档主动裁剪。
// 返回 -1 表示裁完仍超上限：与 none 档同法中止本轮（提示而不硬发），消息留在树里。
func (a *Agent) applyTruncate(ctx context.Context, req port.GenerateRequest, marks []sectionMark, est int, cause ...error) (port.GenerateRequest, []sectionMark, int) {
	mg := a.manageConfig()
	maxCtx := a.maxCtxNow()
	target := int(float64(maxCtx)*mg.TargetRatio + 0.5)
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
	// 用户看到的提示只说「裁了多少」；模型那侧还得知道「历史不是从这开始」。
	marks = appendTruncateNote(&req, marks, omitted)

	ne, _ := a.est.Estimate(ctx, req)
	if ne >= maxCtx {
		_ = a.ui.Emit(ctx, port.NoticeEvent{
			Text:      i18n.Tf("compact.manage.still_over", "est", ne, "max", maxCtx),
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
