package app

// catalog.go 隐藏工具目录的尾部注入（TSC-4，native 折叠模式）。
//
// 折叠把不常用的工具从声明里摘掉，模型必须知道「还有一批没声明、用 tool_search 调出来」，
// 否则它只会按手上的清单办事、把缺工具当成环境限制。这一段放在所有缓存前缀之后，随激活
// 集合变化，因此与 clock / mode 一样不进前缀稳定性口径（D318）。
//
// 目录文本由工具面自己生成（port.ToolCatalog）：这段给模型看，装配层不参与排版，也不
// 关心折叠规则怎么算。没有隐藏工具时实现方返回空串，这里就不追加消息也不记标签。

import (
	"context"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// toolCatalogStats 折叠目录规模（TSC-5，`/context` 一行）：工具面按会话报，所以先把
// 会话 ID 补进 ctx；能力关掉或没有折叠时报 false（这条线不适用）。
func (a *Agent) toolCatalogStats(ctx context.Context, conv conversation.ID) (port.ToolCatalogStats, bool) {
	if a.tools == nil || !a.cfg.Caps.Tools {
		return port.ToolCatalogStats{}, false
	}
	rep, ok := a.tools.(port.ToolCatalogReporter)
	if !ok {
		return port.ToolCatalogStats{}, false
	}
	if _, ok := port.SessionIDFrom(ctx); !ok {
		ctx = port.WithSessionID(ctx, conv)
	}
	return rep.CatalogStats(ctx)
}

// appendDeferredTail 在请求最末追加隐藏工具目录并记下标签；toolsOn 为 false（本轮不发
// 工具清单，如能力声明关闭或服务端读链接占用了这一轮）时不追加——没有声明就没有「没被
// 声明的工具」这回事。
func (a *Agent) appendDeferredTail(ctx context.Context, toolsOn bool, excluded []string, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	if !toolsOn || a.tools == nil {
		return msgs, marks
	}
	cat, ok := a.tools.(port.ToolCatalog)
	if !ok {
		return msgs, marks
	}
	text, err := cat.Catalog(ctx, excluded)
	if err != nil || text == "" {
		// 目录是辅助信息：读不出来不该挡住本轮对话，装配照旧、只是少一段。
		return msgs, marks
	}
	msgs = append(msgs, port.PromptMessage{
		Role:    port.PromptSystem,
		Content: []port.PromptPart{{Kind: port.PromptText, Text: text}},
	})
	return msgs, append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelDeferred})
}
