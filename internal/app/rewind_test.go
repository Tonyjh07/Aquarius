package app

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// answerUnder 报告 head 是不是挂在 user 之下的那条回答。
//
// 中间允许夹一条注入节点：回退提示落在「新消息与回答之间」（它是宿主补的上下文，不改变谁是
// 回答），所以直接断言 `Parent == user` 在这些路径上会误报。
func answerUnder(c *conversation.Conversation, head, user conversation.MessageID) bool {
	m, ok := c.Find(head)
	if !ok || m.Role != conversation.RoleAssistant {
		return false
	}
	for p := m.Parent; p != ""; {
		if p == user {
			return true
		}
		pm, ok := c.Find(p)
		if !ok || pm.Role != conversation.RoleInject {
			return false
		}
		p = pm.Parent
	}
	return false
}

// branchNotes 树上所有回退提示节点（按路径序）。
func branchNotes(c *conversation.Conversation) []conversation.Message {
	var out []conversation.Message
	for _, m := range c.Path() {
		if m.Source == branchNoteSource {
			out = append(out, m)
		}
	}
	return out
}

// plainTree 与 buildTree 同形但不含工具分片：p → u1 → a1 → u2，Head 在 u2。
// 「纯文字分叉没改过工作区」这条判据要靠它——用带工具的夹具测不出「静默」。
func plainTree(t *testing.T, s *Session) *conversation.Conversation {
	t.Helper()
	c := conversation.New(conversation.ID("convP"), "纯文字")
	mk := func(id conversation.MessageID, parent conversation.MessageID, role conversation.Role, text string) {
		t.Helper()
		if err := c.AppendCommitted(conversation.Message{
			ID: id, Parent: parent, Role: role,
			Content: []conversation.Part{{Kind: conversation.PartText, Text: text}},
		}); err != nil {
			t.Fatalf("commit %s: %v", id, err)
		}
	}
	root := conversation.MessageID(c.ID)
	mk("p", root, conversation.RoleSystem, "人格")
	mk("u1", "p", conversation.RoleUser, "问题")
	mk("a1", "u1", conversation.RoleAssistant, "回复")
	mk("u2", "a1", conversation.RoleUser, "追问")
	s.cur = c
	s.publishTree()
	return c
}

// TestRewindNoteSkipsPlainText 纯文字分叉不落提示：没动过工作区，提示只是噪音。
func TestRewindNoteSkipsPlainText(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore(), textStream("新回答"))
	c := plainTree(t, s)

	if _, err := handleCmd(s, "regen", "a1"); err != nil {
		t.Fatalf("/regen: %v", err)
	}
	if got := branchNotes(c); len(got) != 0 {
		t.Fatalf("纯文字回退落了提示: %v", got)
	}
}

// TestRewindNoteAfterEdit 跑过工具的 /edit 落一条提示：挂在新消息与回答之间，来源 branch、
// 信任宿主、不自己起轮（与日期说明同一个呈现面）。
func TestRewindNoteAfterEdit(t *testing.T) {
	s, _, rec := newTestSession(t, newMemStore(), textStream("新回答"))
	c := buildTree(t, s)
	rec.events = nil

	if _, err := handleCmd(s, "edit", "u1", "新问题"); err != nil {
		t.Fatalf("/edit: %v", err)
	}
	notes := branchNotes(c)
	if len(notes) != 1 {
		t.Fatalf("提示 = %d 条, want 1", len(notes))
	}
	note := notes[0]
	if note.Role != conversation.RoleInject || note.Trust != conversation.TrustHost || note.Trigger {
		t.Fatalf("节点 = %+v（角色/信任/触发不对）", note)
	}
	if !strings.Contains(note.Content[0].Text, "rewound") {
		t.Fatalf("正文 = %q", note.Content[0].Text)
	}
	// 位置：新 user 之后、回答之前（挂在新 user 上，回答挂在提示上）。
	n := revisedID(c, "u1")
	if note.Parent != n {
		t.Fatalf("提示父节点 = %q, want 新 user %q", note.Parent, n)
	}
	if !answerUnder(c, c.Head, n) {
		t.Fatalf("Head = %q 不挂在 %q 之下", c.Head, n)
	}
	// 只补一块记录，不当定稿广播（输出装饰器不响应）。回放本身也发 history，所以按来源认。
	var noteHistory int
	for _, ev := range rec.events {
		if h, ok := ev.(port.HistoryEvent); ok && h.Message.Source == branchNoteSource {
			noteHistory++
		}
	}
	if noteHistory != 1 {
		t.Fatalf("提示的 history 事件 = %d, events = %v", noteHistory, eventNames(rec.events))
	}
}

// TestRewindNoteDisabled branch_note 关掉后不落节点、不发事件：这一位修的是事实，不给会话级开关。
func TestRewindNoteDisabled(t *testing.T) {
	s, _, rec := newTestSession(t, newMemStore(), textStream("新回答"))
	c := buildTree(t, s)
	s.agent.cfg.ContextOff.BranchNote = true
	rec.events = nil

	if _, err := handleCmd(s, "edit", "u1", "新问题"); err != nil {
		t.Fatalf("/edit: %v", err)
	}
	if got := branchNotes(c); len(got) != 0 {
		t.Fatalf("关了还落节点: %v", got)
	}
	for _, ev := range rec.events {
		if h, ok := ev.(port.HistoryEvent); ok && h.Message.Source == branchNoteSource {
			t.Fatalf("关了还发提示: %v", eventNames(rec.events))
		}
	}
}

// TestRewindNoteLandsOnFirstInputAfterGoto /goto 不发言，提示攒到第一次开口才落，且只落一次：
// 当场写节点会在分叉点下多出一个兄弟，「看历史」就成了有副作用的动作。
func TestRewindNoteLandsOnFirstInputAfterGoto(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore(), textStream("好的"), textStream("再来"))
	c := buildTree(t, s)

	if _, err := handleCmd(s, "goto", "u1"); err != nil {
		t.Fatalf("/goto: %v", err)
	}
	if got := branchNotes(c); len(got) != 0 {
		t.Fatalf("移动 Head 当场落了节点: %v", got)
	}
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "carry on"}); err != nil {
		t.Fatalf("input: %v", err)
	}
	notes := branchNotes(c)
	if len(notes) != 1 {
		t.Fatalf("提示 = %d 条, want 1", len(notes))
	}
	// 位置：回退点之后、用户这句话之前。
	path := c.Path()
	var idxNote, idxUser = -1, -1
	for i, m := range path {
		if m.Source == branchNoteSource {
			idxNote = i
		}
		if m.Role == conversation.RoleUser && m.Content[0].Text == "carry on" {
			idxUser = i
		}
	}
	if idxNote < 0 || idxUser < 0 || idxNote > idxUser {
		t.Fatalf("位置不对: note=%d user=%d", idxNote, idxUser)
	}
	// 再开口一次不会再落第二条。
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "one more"}); err != nil {
		t.Fatalf("input2: %v", err)
	}
	if got := branchNotes(c); len(got) != 1 {
		t.Fatalf("提示 = %d 条, want 仍 1 条", len(got))
	}
}

// TestRewindNoteSkipsForwardGoto 跳过之后又跳回来，被放弃的那段重新回到路径上：提示作废。
func TestRewindNoteSkipsForwardGoto(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore(), textStream("好的"))
	c := buildTree(t, s)

	if _, err := handleCmd(s, "goto", "u1"); err != nil {
		t.Fatalf("/goto u1: %v", err)
	}
	if _, err := handleCmd(s, "goto", "u2"); err != nil { // 回到原 Head
		t.Fatalf("/goto u2: %v", err)
	}
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "go on"}); err != nil {
		t.Fatalf("input: %v", err)
	}
	if got := branchNotes(c); len(got) != 0 {
		t.Fatalf("回到原处还落了提示: %v", got)
	}
}

// TestRewindNoteOnCrossSessionFork 跨会话 /fork：判定在源会话上做一次（分叉点之后那段动过
// 工具），提示落到新会话的第一条消息之前。
func TestRewindNoteOnCrossSessionFork(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore(), textStream("好的"))
	c := buildTree(t, s)
	src := c.ID

	if _, err := handleCmd(s, "fork", "u1"); err != nil {
		t.Fatalf("/fork: %v", err)
	}
	if s.cur.ID == src {
		t.Fatal("分叉后应切到新会话")
	}
	if got := branchNotes(s.cur); len(got) != 0 {
		t.Fatalf("分叉当场落了节点: %v", got)
	}
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "start here"}); err != nil {
		t.Fatalf("input: %v", err)
	}
	if got := branchNotes(s.cur); len(got) != 1 {
		t.Fatalf("新会话提示 = %d 条, want 1", len(got))
	}
}

// TestAbandonedHasTool 判据本身：退回祖先是回退（方向容易写反），旧路径取不到时静默。
func TestAbandonedHasTool(t *testing.T) {
	c := conversation.New(conversation.ID("convA"), "判据")
	mk := func(id conversation.MessageID, parent conversation.MessageID, role conversation.Role, tool bool) {
		t.Helper()
		parts := []conversation.Part{{Kind: conversation.PartText, Text: "x"}}
		if tool {
			parts = append(parts, conversation.Part{Kind: conversation.PartTool, Tool: &conversation.ToolPart{CallID: "k", Name: "echo"}})
		}
		if err := c.AppendCommitted(conversation.Message{ID: id, Parent: parent, Role: role, Content: parts}); err != nil {
			t.Fatalf("commit %s: %v", id, err)
		}
	}
	root := conversation.MessageID(c.ID)
	mk("u1", root, conversation.RoleUser, false)
	mk("a1", "u1", conversation.RoleAssistant, true)
	mk("u2", "a1", conversation.RoleUser, false)
	mk("a2", "u2", conversation.RoleAssistant, false)

	if !abandonedHasTool(c, "a2", "u1") {
		t.Error("退回祖先也算回退：被放弃段里有 a1，判据漏了这一类")
	}
	if abandonedHasTool(c, "u2", "a1") {
		t.Error("被放弃的只有 u2（无工具），不该提示")
	}
	if abandonedHasTool(c, "u1", "u2") {
		t.Error("往前走不是回退")
	}
	if abandonedHasTool(c, "u1", "u1") {
		t.Error("Head 没动不是回退")
	}
	if abandonedHasTool(c, "ghost", "u2") {
		t.Error("旧路径取不到时应静默，不猜")
	}
}
