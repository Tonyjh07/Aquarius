package app

// search_port.go port.SessionSearcher 的实现（P4-4）：GUI 历史窗的跨会话搜索。
//
// 与 `/search` 共用 searchScan 那一份扫描逻辑，区别只有三点：结果按结构化字段返回（会话、
// 节点、片段、时间）而不是拼好的行；不认 --regex / --tag；**一律读盘**——这个方法在界面
// 起的后台 goroutine 里跑，读 s.cur 会与 /switch 换指针竞态（-race 立刻红）。

import (
	"context"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Session 实现跨会话搜索只读端口：消费方是 UI 适配器、实现方是 app，依赖方向不变。
var _ port.SessionSearcher = (*Session)(nil)

// SearchConversations 逐会话扫标题与正文，返回结构化命中。空查询 = 空结果（不扫全库）。
func (s *Session) SearchConversations(ctx context.Context, q port.SearchQuery) (port.SearchReport, error) {
	text := strings.TrimSpace(q.Text)
	if text == "" || s.store == nil {
		return port.SearchReport{}, nil
	}
	sums, err := s.store.List(ctx)
	if err != nil {
		return port.SearchReport{}, wrapSession("err.list_conversations", err)
	}
	if q.Only != "" {
		kept := sums[:0]
		for _, sm := range sums {
			if sm.ID == q.Only {
				kept = append(kept, sm)
			}
		}
		sums = kept
	}
	limit := q.Limit
	if limit <= 0 {
		limit = searchHitLimit
	}
	needle := strings.ToLower(text)
	match := func(t string) bool { return strings.Contains(strings.ToLower(t), needle) }
	var hits []port.SearchHit
	failed, more := s.searchScan(ctx, sums, s.store.Load, match, limit, func(h searchScanHit) bool {
		if h.title {
			hits = append(hits, port.SearchHit{
				Conversation: h.conv.ID,
				Title:        h.conv.Title,
				Snippet:      h.conv.Title,
				At:           h.conv.UpdatedAt,
			})
			return true
		}
		hits = append(hits, port.SearchHit{
			Conversation: h.conv.ID,
			Title:        h.conv.Title,
			Message:      h.msg.ID,
			Role:         h.msg.Role,
			Snippet:      searchSnippet(h.text, text),
			At:           h.msg.CreatedAt,
		})
		return true
	})
	if ctx.Err() != nil {
		return port.SearchReport{}, ctx.Err()
	}
	return port.SearchReport{Hits: hits, Failed: failed, More: more}, nil
}
