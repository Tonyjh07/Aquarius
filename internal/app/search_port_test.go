package app

// search_port_test.go 跨会话搜索只读端口（P4-4）：结构化命中（会话 / 节点 / 片段 / 时间）、
// 「只看当前会话」收窄、标题命中不带节点、思考不搜、上限截断、片段截取规则。

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestSearchPortStructuredHits 正文命中带回会话 ID、节点 ID、片段与时间；标题命中节点为空。
func TestSearchPortStructuredHits(t *testing.T) {
	s, _, _, _ := searchSeed(t)

	rep, err := s.SearchConversations(context.Background(), port.SearchQuery{Text: "量子"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(rep.Hits) != 1 {
		t.Fatalf("命中 %d 条, want 1（%+v）", len(rep.Hits), rep.Hits)
	}
	h := rep.Hits[0]
	if h.Title != "闲聊" {
		t.Fatalf("hit.Title = %q, want 闲聊", h.Title)
	}
	if h.Conversation == "" {
		t.Fatal("命中的会话 ID 是空的")
	}
	if h.Message == "" {
		t.Fatal("正文命中的 Message 是空的")
	}
	if !strings.Contains(h.Snippet, "量子") {
		t.Fatalf("片段 %q 不含关键词", h.Snippet)
	}
	if h.At.IsZero() {
		t.Fatal("命中时间未填")
	}
	// 短文本不截断：片段就是正文开头。
	if !strings.HasPrefix(h.Snippet, "聊到量子隧穿") {
		t.Fatalf("片段 = %q, want 正文开头", h.Snippet)
	}
	if h.Role != conversation.RoleUser {
		t.Fatalf("命中角色 = %q, want user", h.Role)
	}

	// 标题命中：首条 Message 为空（会话正文里也含标题字样的那句是另一条正文命中）。
	rep, err = s.SearchConversations(context.Background(), port.SearchQuery{Text: "备忘"})
	if err != nil {
		t.Fatalf("search title: %v", err)
	}
	if len(rep.Hits) == 0 || rep.Hits[0].Title != "工作备忘" || rep.Hits[0].Message != "" {
		t.Fatalf("标题命中 = %+v, want 首条为 Message 为空的「工作备忘」", rep.Hits)
	}

	// 思考分片不作命中来源。
	rep, err = s.SearchConversations(context.Background(), port.SearchQuery{Text: "秘密思考"})
	if err != nil {
		t.Fatalf("search thinking: %v", err)
	}
	if len(rep.Hits) != 0 {
		t.Fatalf("思考命中 = %+v, want 空", rep.Hits)
	}
}

// TestSearchPortOnlyAndLimit 「只看当前会话」只扫那一条；上限截断时 More > 0。
func TestSearchPortOnlyAndLimit(t *testing.T) {
	s, store, _, _ := searchSeed(t)

	all, err := s.SearchConversations(context.Background(), port.SearchQuery{Text: "hi"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(all.Hits) < 2 {
		t.Fatalf("命中 %d 条, want 至少 2（两个会话各一条问候）", len(all.Hits))
	}

	only := conversation.ID(memID(t, store, "工作备忘"))
	rep, err := s.SearchConversations(context.Background(), port.SearchQuery{Text: "hi", Only: only})
	if err != nil {
		t.Fatalf("search only: %v", err)
	}
	if len(rep.Hits) == 0 {
		t.Fatal("只看当前会话没有命中")
	}
	for _, h := range rep.Hits {
		if h.Conversation != only {
			t.Fatalf("Only 收窄后仍命中 %q", h.Conversation)
		}
	}

	rep, err = s.SearchConversations(context.Background(), port.SearchQuery{Text: "hi", Limit: 1})
	if err != nil {
		t.Fatalf("search limit: %v", err)
	}
	if len(rep.Hits) != 1 || rep.More == 0 {
		t.Fatalf("Limit=1 → %d 条, More=%d, want 1 条且 More>0", len(rep.Hits), rep.More)
	}
}

// TestSearchSnippet 片段截取：命中在开头不补前省略号；命中在中间两侧都补；短文本原样。
func TestSearchSnippet(t *testing.T) {
	if got := searchSnippet("楼下咖啡店明天涨价", "咖啡"); got != "楼下咖啡店明天涨价" {
		t.Fatalf("短文本片段 = %q, want 原样", got)
	}
	long := strings.Repeat("甲", 40) + "咖啡" + strings.Repeat("乙", 80)
	got := searchSnippet(long, "咖啡")
	if !strings.Contains(got, "咖啡") {
		t.Fatalf("长文本片段 %q 不含关键词", got)
	}
	if !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") {
		t.Fatalf("长文本片段 %q 应当两端都省略", got)
	}
	if n := len([]rune(got)); n > searchSnippetRunes+4 {
		t.Fatalf("片段长 %d rune, 超过上限 %d", n, searchSnippetRunes+4)
	}
}
