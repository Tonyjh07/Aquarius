package app

// persona_tail_test.go 人格尾注入（PRESET 的 [[tail]]）：拆分、组合、落会话元数据、装配注入。

import (
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestSplitTail(t *testing.T) {
	cases := []struct{ in, head, tail string }{
		{"plain", "plain", ""},
		{"HEAD\n[[tail]]\nTAIL LINE", "HEAD", "TAIL LINE"},
		{"HEAD\n  [[tail]]  \nA\nB", "HEAD", "A\nB"},
		{"[[tail]]\nONLY TAIL", "", "ONLY TAIL"},
		{"HEAD [[tail]] inline", "HEAD [[tail]] inline", ""},
	}
	for _, c := range cases {
		h, tl := splitTail(c.in)
		if strings.TrimSpace(h) != c.head || tl != c.tail {
			t.Errorf("splitTail(%q) = (%q,%q), want (%q,%q)", c.in, h, tl, c.head, c.tail)
		}
	}
}

// TestComposeTailFromModules 尾段来自模块、system_prompt，按引用顺序拼；不进人格首段。
func TestComposeTailFromModules(t *testing.T) {
	spec := PromptSpec{
		Legacy:  "BASE\n[[tail]]\nBASE TAIL",
		Persona: []string{"@default", "me.work", "me.work"},
		Modules: map[string]PromptModule{"me.work": {Text: "WORK\n[[tail]]\nWORK TAIL"}},
	}
	c := NewPersonaComposer(spec, RuntimeEnv{}, fixedNow)
	head, _ := c.Compose()
	tail := c.ComposeTail()
	if strings.Contains(head, "BASE TAIL") || strings.Contains(head, "WORK TAIL") || strings.Contains(head, "[[tail]]") {
		t.Fatalf("首段里混进了尾段: %q", head)
	}
	if !strings.Contains(head, "BASE") || !strings.Contains(head, "WORK") {
		t.Fatalf("首段缺正文: %q", head)
	}
	if !strings.Contains(tail, "BASE TAIL") || !strings.Contains(tail, "WORK TAIL") {
		t.Fatalf("尾段 = %q", tail)
	}
	if strings.Index(tail, "BASE TAIL") > strings.Index(tail, "WORK TAIL") {
		t.Fatalf("尾段顺序不对: %q", tail)
	}
}

// TestNewConversationRecordsPersonaTail 新建会话把尾段写进 PersonaTail 元数据。
func TestNewConversationRecordsPersonaTail(t *testing.T) {
	c, err := NewConversation(NewConversationDeps{
		IDs:   &seqIDs{},
		Clock: fixedClock{testTime},
		Persona: NewPersonaComposer(PromptSpec{
			Legacy: "BASE\n[[tail]]\nTAIL X", Persona: []string{"@default"},
		}, RuntimeEnv{}, nil),
	})
	if err != nil {
		t.Fatalf("new conversation: %v", err)
	}
	if c.PersonaTail != "TAIL X" {
		t.Fatalf("PersonaTail = %q", c.PersonaTail)
	}
	if got := c.Path()[1].Content[0].Text; strings.Contains(got, "TAIL X") || got != "BASE" {
		t.Fatalf("首节点 = %q", got)
	}
}

// TestEditPersonaTailMarker 直接改人格：带 [[tail]] 时首段进节点、尾段写 PersonaTail；
// 不带标记则清空尾段并清掉预设绑定（变成自定义）。
func TestEditPersonaTailMarker(t *testing.T) {
	s, audit := presetSession(t)
	if _, err := handleCmd(s, "preset", "work"); err != nil {
		t.Fatalf("/preset work: %v", err)
	}
	pid := string(s.Current().Path()[1].ID)
	if _, err := handleCmd(s, "edit", pid, "--keep", "NEW HEAD\n[[tail]]\nNEW TAIL"); err != nil {
		t.Fatalf("edit persona with tail: %v", err)
	}
	if got := personaText(s.Current().Path()[1]); got != "NEW HEAD" {
		t.Fatalf("首段 = %q", got)
	}
	if got := s.Current().PersonaTail; got != "NEW TAIL" {
		t.Fatalf("尾段 = %q", got)
	}
	if got := s.Current().Settings.Preset; got != "" {
		t.Fatalf("改人格后绑定应清空，得到 %q", got)
	}
	if !hasAudit(audit, "preset: work -> ") {
		t.Fatalf("审计没记清绑定: %v", audit.lines)
	}
	// 再次按预设切回 work 后不带标记编辑：尾段清空、绑定清空。
	if _, err := handleCmd(s, "preset", "work"); err != nil {
		t.Fatalf("/preset work again: %v", err)
	}
	if _, err := handleCmd(s, "edit", string(s.Current().Path()[1].ID), "--keep", "PLAIN HEAD"); err != nil {
		t.Fatalf("edit persona plain: %v", err)
	}
	if got := s.Current().PersonaTail; got != "" {
		t.Fatalf("不带标记后尾段 = %q, want 空", got)
	}
	if got := s.Current().Settings.Preset; got != "" {
		t.Fatalf("不带标记后绑定 = %q, want 空", got)
	}
}

// TestEditPersonaEmptyHead 只写 [[tail]] 或 [[none]]：首段为空、节点文本空、尾段照写。
func TestEditPersonaEmptyHead(t *testing.T) {
	s, _ := presetSession(t)
	pid := string(s.Current().Path()[1].ID)
	if _, err := handleCmd(s, "edit", pid, "--keep", "[[tail]]\nONLY TAIL"); err != nil {
		t.Fatalf("纯尾段应允许: %v", err)
	}
	if got := personaText(s.Current().Path()[1]); got != "" {
		t.Fatalf("首段 = %q, want 空", got)
	}
	if got := s.Current().PersonaTail; got != "ONLY TAIL" {
		t.Fatalf("尾段 = %q", got)
	}
	if _, err := handleCmd(s, "edit", string(s.Current().Path()[1].ID), "--keep", "[[none]]"); err != nil {
		t.Fatalf("[[none]] 应允许: %v", err)
	}
	if got := personaText(s.Current().Path()[1]); got != "" {
		t.Fatalf("首段 = %q, want 空", got)
	}
	if got := s.Current().PersonaTail; got != "" {
		t.Fatalf("尾段 = %q, want 空", got)
	}
}

// TestComposeNone 文本里单独一行 [[none]]：显式空人格，不回落内置默认人格、标记不进正文；
// 与 [[tail]] 合用时首段空、尾段照留。
func TestComposeNone(t *testing.T) {
	c := NewPersonaComposer(PromptSpec{Legacy: "[[none]]", Persona: []string{"@default"}}, RuntimeEnv{}, nil)
	head, _ := c.Compose()
	if head != "" {
		t.Fatalf("[[none]] 后首段 = %q, want 空", head)
	}
	c2 := NewPersonaComposer(PromptSpec{Legacy: "[[none]]\n[[tail]]\nTAIL ONLY", Persona: []string{"@default"}}, RuntimeEnv{}, nil)
	head2, _ := c2.Compose()
	if head2 != "" || c2.ComposeTail() != "TAIL ONLY" {
		t.Fatalf("head=%q tail=%q", head2, c2.ComposeTail())
	}
}

// TestAssembleSkipsEmptyPersona 人格首节点为空：装配不产出空 system 消息，历史照常。
func TestAssembleSkipsEmptyPersona(t *testing.T) {
	c := conversation.New(conversation.ID("c1"), "")
	if err := c.AppendCommitted(conversation.Message{ID: "p", Parent: c.Head, Role: conversation.RoleSystem,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: ""}}}); err != nil {
		t.Fatalf("append persona: %v", err)
	}
	if _, err := c.Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "hello"}}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	msgs, err := assemblePath(t.Context(), c.Path(), assembleOpts{})
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Role != port.PromptUser {
		t.Fatalf("msgs = %+v, want 只有 user", msgs)
	}
}

// TestAppendPersonaTail 装配注入：有尾段时在末尾追加 system 并带标签；空尾段不追加。
func TestAppendPersonaTail(t *testing.T) {
	a := &Agent{}
	c := &conversation.Conversation{PersonaTail: "TAIL X"}
	msgs, marks := a.appendPersonaTail(c, nil, nil)
	if len(msgs) != 1 || len(marks) != 1 || marks[0].Kind != labelPersonaTail {
		t.Fatalf("msgs=%v marks=%v", msgs, marks)
	}
	if msgs[0].Role != port.PromptSystem || msgs[0].Content[0].Text != "TAIL X" {
		t.Fatalf("msg = %+v", msgs[0])
	}
	msgs2, marks2 := a.appendPersonaTail(&conversation.Conversation{}, nil, nil)
	if len(msgs2) != 0 || len(marks2) != 0 {
		t.Fatalf("空尾段不应追加: %v %v", msgs2, marks2)
	}
}
