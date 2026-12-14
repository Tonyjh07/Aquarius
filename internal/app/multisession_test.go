package app

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/adapter/decorate"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 并发探针（多会话装配的地基）：两个会话在同一进程里各跑一轮，共用一个界面。
//
// 锁三条不变量：
//  1. 每条事件都带会话 ID，且事件里的消息 ID 全部属于它标记的那个会话（不串流）；
//  2. 两棵树各自完整，各自落盘；
//  3. -race 干净（每实例一份 Agent / IDGen / 事件出口）。
//
// 装配形状照抄装配根：每个会话一份 Scoped（盖 ID），两条出口共用一个收集器（一个界面）。
// 收集器共用才有意义——各记各的当然不会串，那是把被测对象拆掉了。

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

// syncRecorder 并发安全的收集器：两个会话共用一个，Handle 内部也会从装饰器并发发事件。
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

// TestTwoSessionsRunConcurrently 两个会话并发跑一轮，共用界面互不串流。
func TestTwoSessionsRunConcurrently(t *testing.T) {
	type inst struct {
		sess  *Session
		ids   *atomicIDs
		store *memStore
	}
	shared := &syncRecorder{}
	build := func(tag string) *inst {
		in := &inst{ids: &atomicIDs{tag: tag}, store: newMemStore()}
		// 会话出口：ID 现取（构造期还不知道是哪个会话），与装配根同一形状。
		ui := decorate.Scoped(shared, func() conversation.ID {
			if in.sess == nil {
				return ""
			}
			return in.sess.LiveID()
		})
		llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("回答" + tag)}}
		agent, err := New(Deps{LLM: llm, UI: ui, IDs: in.ids, Clock: fixedClock{testTime}},
			Config{Model: "test-model"})
		if err != nil {
			t.Fatalf("new agent: %v", err)
		}
		in.sess, err = NewSession(context.Background(), SessionDeps{
			Store: in.store, Agent: agent, IDs: in.ids, Clock: fixedClock{testTime}, UI: ui,
		})
		if err != nil {
			t.Fatalf("new session: %v", err)
		}
		return in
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

	// 按事件自带的会话 ID 分桶：分不出来就是寻址字段没盖上。
	buckets := map[conversation.ID][]port.Event{}
	for _, ev := range shared.snapshot() {
		id := port.SessionOf(ev)
		if id == "" {
			t.Fatalf("%T 没有会话 ID（共用一个界面时无法归属）", ev)
		}
		buckets[id] = append(buckets[id], ev)
	}
	if len(buckets) != 2 {
		t.Fatalf("事件分成了 %d 个会话，want 2", len(buckets))
	}

	for _, in := range []*inst{a, b} {
		conv := in.sess.Current()
		if conv == nil {
			t.Fatalf("%s: 没有当前会话", in.ids.tag)
		}
		if got := conv.NodeCount(); got != 4 {
			t.Fatalf("%s: 节点数 = %d，want 4（root+persona+user+assistant）", in.ids.tag, got)
		}
		evs := buckets[conv.ID]
		if len(evs) == 0 {
			t.Fatalf("%s: 事件桶为空（寻址 ID 对不上）", in.ids.tag)
		}
		// 桶里每个 ID 都必须带本实例前缀：反过来就是别家的事件被盖了自家的章。
		own := in.ids.tag
		for _, ev := range evs {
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

// TestNewSessionForOpensByID 同一份 store 上按 ID 打开「指定的那一个」。
//
// 这是多实例装配的前提：NewSession 的语义是「恢复最近的」，两个实例共用一份 store 时
// 后来者会接管前者的会话；NewSessionFor 让每个实例各拿各的。
func TestNewSessionForOpensByID(t *testing.T) {
	store := newMemStore()
	ids := &atomicIDs{tag: "x"}
	ui := &syncRecorder{}                             // 没人读也不要紧：Agent 要一个非空的呈现端口
	clk := &stepClock{t: testTime, step: time.Second} // 同一时刻并列会让「最近」失去定义
	mk := func() *Session {
		agent, err := New(Deps{LLM: &scriptLLM{t: t}, UI: ui, IDs: ids, Clock: clk},
			Config{Model: "test-model"})
		if err != nil {
			t.Fatalf("new agent: %v", err)
		}
		s, err := NewSession(context.Background(), SessionDeps{
			Store: store, Agent: agent, IDs: ids, Clock: clk, UI: ui,
		})
		if err != nil {
			t.Fatalf("new session: %v", err)
		}
		return s
	}
	first := mk()
	firstID := first.Current().ID
	// 再造一个会话：/new 落盘并把当前树换走，store 里于是有两条。
	if _, err := first.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "new"}}); err != nil {
		t.Fatalf("new: %v", err)
	}
	secondID := first.Current().ID
	if secondID == firstID {
		t.Fatal("/new 没有换会话")
	}

	// 不指定 ID = 恢复最近的（现有启动语义没被改掉）。
	latest := mk()
	if latest.Current().ID != secondID {
		t.Fatalf("NewSession 恢复的是 %s，want 最近的 %s", latest.Current().ID, secondID)
	}
	// 指定 ID = 打开那一个，与「最近」无关。
	for _, id := range []conversation.ID{firstID, secondID} {
		agent, err := New(Deps{LLM: &scriptLLM{t: t}, UI: ui, IDs: ids, Clock: clk},
			Config{Model: "test-model"})
		if err != nil {
			t.Fatalf("new agent: %v", err)
		}
		s, err := NewSessionFor(context.Background(), id, SessionDeps{
			Store: store, Agent: agent, IDs: ids, Clock: clk, UI: ui,
		})
		if err != nil {
			t.Fatalf("new session for %s: %v", id, err)
		}
		if got := s.Current().ID; got != id {
			t.Fatalf("NewSessionFor(%s) 打开的是 %s", id, got)
		}
		if got := s.LiveID(); got != id {
			t.Fatalf("LiveID = %q，want %q（寻址镜像没跟上）", got, id)
		}
	}
	// 不存在的 ID 要报错，不能静默退回最近的——那会让「打开 B」变成「打开别的会话」。
	if _, err := NewSessionFor(context.Background(), "no-such", SessionDeps{
		Store: store, Agent: latest.agent, IDs: ids, Clock: clk, UI: ui,
	}); err == nil {
		t.Fatal("打开不存在的会话应当报错")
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
