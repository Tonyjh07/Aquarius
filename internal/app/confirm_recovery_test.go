package app

// confirm_recovery_test.go 待确认重启收尾（SRV4b）：标记文件语义由 adapter 测试覆盖，
// 这里测内核恢复规则与 Session 的等待边界钩子。

import (
	"context"
	"sort"
	"sync"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

type memConfirmJournal struct {
	mu sync.Mutex
	m  map[string]port.ConfirmMarker
}

func newMemConfirmJournal() *memConfirmJournal {
	return &memConfirmJournal{m: map[string]port.ConfirmMarker{}}
}

func (j *memConfirmJournal) Mark(sessionID, head string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.m[sessionID] = port.ConfirmMarker{Session: sessionID, Head: head}
	return nil
}

func (j *memConfirmJournal) Clear(sessionID string) error { return j.Remove(sessionID) }

func (j *memConfirmJournal) Remove(sessionID string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.m, sessionID)
	return nil
}

func (j *memConfirmJournal) Pending() []port.ConfirmMarker {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]port.ConfirmMarker, 0, len(j.m))
	for _, m := range j.m {
		out = append(out, m)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Session < out[b].Session })
	return out
}

type recConfirmLost struct{ calls []string }

func (a *recConfirmLost) ConfirmLost(sessionID, oldHead, newHead string) {
	a.calls = append(a.calls, sessionID+"|"+oldHead+"|"+newHead)
}

func savedUserConv(t *testing.T, store *memStore, id conversation.ID) *conversation.Conversation {
	t.Helper()
	c := conversation.New(id, "t")
	if err := c.AppendCommitted(conversation.Message{
		ID:      conversation.MessageID(string(id) + "-u"),
		Parent:  c.Head,
		Role:    conversation.RoleUser,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "go"}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if err := store.Save(context.Background(), c); err != nil {
		t.Fatalf("save: %v", err)
	}
	return c
}

// TestRecoverPendingConfirms 标记命中的会话追加固定错误节点；Head 已前进/会话已不存在只清标记。
func TestRecoverPendingConfirms(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	journal := newMemConfirmJournal()
	audit := &recConfirmLost{}

	c1 := savedUserConv(t, store, "c1")
	if err := journal.Mark("c1", string(c1.Head)); err != nil {
		t.Fatal(err)
	}
	c2 := savedUserConv(t, store, "c2")
	if err := journal.Mark("c2", string(c2.Head)); err != nil {
		t.Fatal(err)
	}
	// c2 的 Head 前进了：不是丢失的等待，不能补错误节点。
	if err := c2.AppendCommitted(conversation.Message{
		ID: "c2-moved", Parent: c2.Head, Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "answered"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, c2); err != nil {
		t.Fatal(err)
	}
	_ = journal.Mark("missing", "m-head")
	before2 := len(c2.Path())

	if err := RecoverPendingConfirms(ctx, ConfirmRecoveryDeps{
		Store: store, IDs: &seqIDs{}, Clock: fixedClock{testTime}, Journal: journal, Audit: audit,
	}); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if got := journal.Pending(); len(got) != 0 {
		t.Fatalf("pending after recovery = %+v", got)
	}
	got1, err := store.Load(ctx, "c1")
	if err != nil {
		t.Fatal(err)
	}
	path := got1.Path()
	last := path[len(path)-1]
	if last.Role != conversation.RoleAssistant || last.Outcome != conversation.OutcomeError ||
		len(last.Content) != 1 || last.Content[0].Text != PendingConfirmLostText {
		t.Fatalf("recovered node = %+v", last)
	}
	if last.Parent != c1.Head {
		t.Fatalf("recovered parent = %q, want %q", last.Parent, c1.Head)
	}
	if len(audit.calls) != 1 || audit.calls[0] != "c1|"+string(c1.Head)+"|"+string(got1.Head) {
		t.Fatalf("audit = %+v", audit.calls)
	}
	got2, err := store.Load(ctx, "c2")
	if err != nil {
		t.Fatal(err)
	}
	if len(got2.Path()) != before2 {
		t.Fatalf("moved head session gained a node: %d → %d", before2, len(got2.Path()))
	}
}

// TestSessionConfirmWaitJournalHook 确认等待边界：Mark 记当前会话与 Head，返回清标记。
func TestSessionConfirmWaitJournalHook(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	journal := newMemConfirmJournal()
	rec := &recorder{}
	s, err := NewSession(ctx, SessionDeps{
		Store:          store,
		Agent:          newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{}),
		IDs:            &seqIDs{},
		Clock:          fixedClock{testTime},
		UI:             rec,
		ConfirmJournal: journal,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if _, err := s.Current().Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "go"}}); err != nil {
		t.Fatal(err)
	}
	wait := sessionConfirmWait{s: s}
	wait.BeforeConfirm(ctx)
	pending := journal.Pending()
	if len(pending) != 1 || pending[0].Session != string(s.Current().ID) || pending[0].Head != string(s.Current().Head) {
		t.Fatalf("marker = %+v, session=%q head=%q", pending, s.Current().ID, s.Current().Head)
	}
	// 等待前已落盘：磁盘上的会话包含当前 Head，重启恢复才能对上。
	saved, err := store.Load(ctx, s.Current().ID)
	if err != nil || saved.Head != s.Current().Head {
		t.Fatalf("persisted head = %q err=%v, want %q", saved.Head, err, s.Current().Head)
	}
	wait.AfterConfirm(ctx)
	if got := journal.Pending(); len(got) != 0 {
		t.Fatalf("after confirm pending = %+v", got)
	}
}

// blockingConfirm 卡在确认上的替身：进入时关 entered，等 release 或取消。
type blockingConfirm struct {
	entered chan struct{}
	release chan struct{}
}

var _ port.Confirmer = (*blockingConfirm)(nil)

func (c *blockingConfirm) Confirm(ctx context.Context, _ port.ConfirmRequest) (port.ConfirmAnswer, error) {
	close(c.entered)
	select {
	case <-c.release:
		return port.ConfirmAnswer{Allow: true}, nil
	case <-ctx.Done():
		return port.ConfirmAnswer{}, ctx.Err()
	}
}

// TestCommandConfirmUsesJournal 用户命令的确认等待也落盘+标记，返回后清标记；
// 覆盖 /rmconv 等走 Session.confirmer 的确认路径。
func TestCommandConfirmUsesJournal(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	journal := newMemConfirmJournal()
	conf := &blockingConfirm{entered: make(chan struct{}), release: make(chan struct{})}
	s, err := NewSession(ctx, SessionDeps{
		Store:          store,
		Agent:          newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{}),
		IDs:            &seqIDs{},
		Clock:          fixedClock{testTime},
		Confirmer:      conf,
		ConfirmJournal: journal,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if _, err := s.Current().Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "go"}}); err != nil {
		t.Fatal(err)
	}
	type result struct {
		ok  bool
		err error
	}
	done := make(chan result, 1)
	go func() {
		ok, err := s.confirm(ctx, "rm?")
		done <- result{ok, err}
	}()
	<-conf.entered

	pending := journal.Pending()
	if len(pending) != 1 || pending[0].Session != string(s.Current().ID) || pending[0].Head != string(s.Current().Head) {
		t.Fatalf("command confirm marker = %+v, session=%q head=%q", pending, s.Current().ID, s.Current().Head)
	}
	saved, err := store.Load(ctx, s.Current().ID)
	if err != nil || saved.Head != s.Current().Head {
		t.Fatalf("persisted head = %q err=%v, want %q", saved.Head, err, s.Current().Head)
	}
	close(conf.release)
	select {
	case r := <-done:
		if r.err != nil || !r.ok {
			t.Fatalf("confirm = %+v", r)
		}
	case <-ctx.Done():
		t.Fatal("confirm did not return")
	}
	if got := journal.Pending(); len(got) != 0 {
		t.Fatalf("after command confirm pending = %+v", got)
	}
}

// TestConfirmWaitKeepsMarkerOnCancel 确认等待被 ctx 取消（停止键 / 优雅退出 / 超时）时保留标记：
// 不能当作已有答案清掉，否则重启后 Head 未前进的那一轮会静默留半轮。
func TestConfirmWaitKeepsMarkerOnCancel(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	journal := newMemConfirmJournal()
	rec := &recorder{}
	s, err := NewSession(ctx, SessionDeps{
		Store:          store,
		Agent:          newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{}),
		IDs:            &seqIDs{},
		Clock:          fixedClock{testTime},
		UI:             rec,
		ConfirmJournal: journal,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if _, err := s.Current().Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "go"}}); err != nil {
		t.Fatal(err)
	}
	wait := sessionConfirmWait{s: s}
	cctx, cancel := context.WithCancel(ctx)
	wait.BeforeConfirm(cctx)
	if len(journal.Pending()) != 1 {
		t.Fatalf("pending before = %+v", journal.Pending())
	}
	cancel()
	wait.AfterConfirm(cctx)
	if got := journal.Pending(); len(got) != 1 || got[0].Head != string(s.Current().Head) {
		t.Fatalf("marker after cancel = %+v, want kept at head %q", got, s.Current().Head)
	}
	// 真正返回答案时清掉。
	wait.AfterConfirm(ctx)
	if got := journal.Pending(); len(got) != 0 {
		t.Fatalf("marker after resolved = %+v, want cleared", got)
	}
}
