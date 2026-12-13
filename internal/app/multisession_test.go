package app

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 并发探针（2.0 的 MA1 前置）：两个会话在同一进程里各跑一轮。
//
// 锁三条不变量：
//  1. 一个会话的事件里不出现另一个会话的任何 ID；
//  2. 两棵树各自完整，各自落盘；
//  3. -race 干净（每实例一份 Agent / presenter / IDGen）。
//
// 事件本身没有会话字段（port.Event 不带 SessionID），所以判据只能用 ID 前缀：
// 这正是 MA2 要补的缺口，补上之后这里改成按事件字段断言。
//
// 两个实例各用一份 store，是因为 NewSession 的构造语义是「恢复最近会话，没有才新建」
// （见 restoreOrCreate）。共用一份 store 时第二个实例会接管第一个的会话——那不是缺陷，
// 是启动语义；MA1 要新增「按会话 ID 打开」的入口，而不是改掉这一条。

// atomicIDs 每实例一份的 ID 生成器，前缀区分实例。
type atomicIDs struct {
	tag string
	n   atomic.Int64
}

func (g *atomicIDs) ConversationID() conversation.ID {
	return conversation.ID(fmt.Sprintf("%sc%d", g.tag, g.n.Add(1)))
}

func (g *atomicIDs) MessageID() conversation.MessageID {
	return conversation.MessageID(fmt.Sprintf("%sm%d", g.tag, g.n.Add(1)))
}

func (g *atomicIDs) CallID() tool.CallID {
	return tool.CallID(fmt.Sprintf("%sk%d", g.tag, g.n.Add(1)))
}

// syncRecorder 并发安全的收集器：每会话一个，但 Handle 内部也可能从装饰器并发发事件。
type syncRecorder struct {
	mu     sync.Mutex
	events []port.Event
}

func (r *syncRecorder) Emit(_ context.Context, ev port.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
	return nil
}

func (r *syncRecorder) snapshot() []port.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]port.Event(nil), r.events...)
}

// TestTwoSessionsRunConcurrently 两个会话并发跑一轮，互不串流。
func TestTwoSessionsRunConcurrently(t *testing.T) {
	type inst struct {
		sess  *Session
		rec   *syncRecorder
		ids   *atomicIDs
		store *memStore
	}
	build := func(tag string) *inst {
		rec := &syncRecorder{}
		ids := &atomicIDs{tag: tag}
		store := newMemStore()
		llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("回答" + tag)}}
		agent, err := New(Deps{LLM: llm, UI: rec, IDs: ids, Clock: fixedClock{testTime}},
			Config{Model: "test-model"})
		if err != nil {
			t.Fatalf("new agent: %v", err)
		}
		sess, err := NewSession(context.Background(), SessionDeps{
			Store: store, Agent: agent, IDs: ids, Clock: fixedClock{testTime}, UI: rec,
		})
		if err != nil {
			t.Fatalf("new session: %v", err)
		}
		return &inst{sess: sess, rec: rec, ids: ids, store: store}
	}

	a, b := build("a"), build("b")

	var wg sync.WaitGroup
	for _, in := range []*inst{a, b} {
		in := in
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := in.sess.Handle(context.Background(), port.UserInput{Text: "你好"}); err != nil {
				t.Errorf("handle: %v", err)
			}
		}()
	}
	wg.Wait()

	for _, in := range []*inst{a, b} {
		conv := in.sess.Current()
		if conv == nil {
			t.Fatalf("%s: 没有当前会话", in.ids.tag)
		}
		if got := conv.NodeCount(); got != 4 {
			t.Fatalf("%s: 节点数 = %d，want 4（root+persona+user+assistant）", in.ids.tag, got)
		}
		// 事件里出现的每个 ID 都必须带本实例前缀。
		own := in.ids.tag
		for _, ev := range in.rec.snapshot() {
			for _, id := range eventIDs(ev) {
				if len(id) < len(own)+2 || id[:len(own)] != own {
					t.Fatalf("%s: 收到别的会话的事件 ID %q（串流）", in.ids.tag, id)
				}
			}
		}
		// 各自落盘，且只有自己这一条。
		list, err := in.store.List(context.Background())
		if err != nil {
			t.Fatalf("%s: list: %v", in.ids.tag, err)
		}
		if len(list) != 1 || string(list[0].ID) != string(conv.ID) {
			t.Fatalf("%s: 存储里 = %+v，want 只有自己这条 %s", in.ids.tag, list, conv.ID)
		}
	}

	if a.sess.Current().ID == b.sess.Current().ID {
		t.Fatalf("两个实例拿到了同一个会话 %s", a.sess.Current().ID)
	}
}

// eventIDs 事件里携带的会话内标识，用于判断事件归属。
func eventIDs(ev port.Event) []string {
	switch e := ev.(type) {
	case port.DeltaEvent:
		return []string{string(e.MessageID)}
	case port.ToolCallEvent:
		return []string{string(e.MessageID)}
	case port.CommittedEvent:
		return []string{string(e.Message.ID)}
	case port.HistoryEvent:
		return []string{string(e.Message.ID)}
	}
	return nil
}
