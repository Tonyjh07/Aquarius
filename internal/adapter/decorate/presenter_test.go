package decorate

import (
	"context"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// sink 收集事件（装饰器测试只看「过没过」）。
type sink struct{ got []port.Event }

func (s *sink) Emit(_ context.Context, ev port.Event) error {
	s.got = append(s.got, ev)
	return nil
}

func fixedID(id conversation.ID) func() conversation.ID {
	return func() conversation.ID { return id }
}

// allEvents 十一个事件类型各一份（加类型时这里不补，Scoped 的覆盖测试就会漏）。
func allEvents() []port.Event {
	return []port.Event{
		port.DeltaEvent{},
		port.ToolCallEvent{},
		port.ToolResultEvent{},
		port.CommittedEvent{},
		port.HistoryEvent{},
		port.ClearEvent{},
		port.ErrorEvent{},
		port.NoticeEvent{},
		port.TextViewEvent{},
		port.OpenViewEvent{},
		port.CloseViewEvent{},
	}
}

// TestScopedStampsEveryEventType Scoped 给每个事件类型都盖上 ID（漏一个就是那个事件
// 在界面上分不清是谁的）。
func TestScopedStampsEveryEventType(t *testing.T) {
	t.Parallel()
	for _, ev := range allEvents() {
		out := &sink{}
		if err := Scoped(out, fixedID("s1")).Emit(context.Background(), ev); err != nil {
			t.Fatalf("%T: emit: %v", ev, err)
		}
		if len(out.got) != 1 {
			t.Fatalf("%T: 事件数 = %d，want 1", ev, len(out.got))
		}
		if got := port.SessionOf(out.got[0]); got != "s1" {
			t.Fatalf("%T: 会话 ID = %q，want s1", ev, got)
		}
	}
}

// TestScopedEmptyIDLeavesEventAlone 取不到 ID（会话还没就绪）时不盖章：盖成空串与
// 不盖等价，但显式跳过省得下游把「空」当成一个会话。
func TestScopedEmptyIDLeavesEventAlone(t *testing.T) {
	t.Parallel()
	out := &sink{}
	if err := Scoped(out, fixedID("")).Emit(context.Background(), port.NoticeEvent{Text: "boot note"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got := port.SessionOf(out.got[0]); got != "" {
		t.Fatalf("会话 ID = %q，want 空", got)
	}
}

// TestFocusGateDropsOtherSessions 焦点门只放焦点会话的；不带 ID 的（启动提示、插件级
// 通知）照过——那道门管串流，不管全局提示。
func TestFocusGateDropsOtherSessions(t *testing.T) {
	t.Parallel()
	out := &sink{}
	gate := FocusGate(out, fixedID("a"))
	for _, ev := range []port.Event{
		port.DeltaEvent{Session: "a"},
		port.DeltaEvent{Session: "b"},
		port.NoticeEvent{Text: "全局"},
		port.CommittedEvent{Session: "b"},
	} {
		if err := gate.Emit(context.Background(), ev); err != nil {
			t.Fatalf("emit: %v", err)
		}
	}
	if len(out.got) != 2 {
		t.Fatalf("放行 %d 条，want 2（a 的增量 + 全局提示）", len(out.got))
	}
	if id := port.SessionOf(out.got[0]); id != "a" {
		t.Fatalf("首条属于 %q，want a", id)
	}
}

// TestFocusGatePassesWhenNoFocus 焦点为空（会话尚未就绪、切换空档）时全放：宁可短暂
// 多显示，也不能在启动期把界面挡成白的。
func TestFocusGatePassesWhenNoFocus(t *testing.T) {
	t.Parallel()
	out := &sink{}
	gate := FocusGate(out, fixedID(""))
	if err := gate.Emit(context.Background(), port.DeltaEvent{Session: "b"}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if len(out.got) != 1 {
		t.Fatalf("焦点为空时应放行，实际放行 %d 条", len(out.got))
	}
}

// TestFocusGateOutsideScopedLeaks 顺序反了的反例：门在外、盖章在内时门读到的是空 ID，
// 于是别的会话的增量照样进界面。注释里写的「scoped 最内层」靠这条钉住。
func TestFocusGateOutsideScopedLeaks(t *testing.T) {
	t.Parallel()
	out := &sink{}
	wrong := FocusGate(Scoped(out, fixedID("b")), fixedID("a"))
	if err := wrong.Emit(context.Background(), port.DeltaEvent{}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if len(out.got) != 1 {
		t.Fatal("这条测试的前提是错序仍会漏——漏不出来了说明实现变了，重新审视注释")
	}
}

// TestWithSessionKeepsOtherFields WithSession 只碰 Session 字段：其余字段（含错误对象、
// 附件载荷）必须原样带过，否则装饰器就成了有损转发。
func TestWithSessionKeepsOtherFields(t *testing.T) {
	t.Parallel()
	ev := port.DeltaEvent{MessageID: "m1", Delta: port.Delta{Text: "chunk"}, Summary: true}
	got, ok := port.WithSession(ev, "s9").(port.DeltaEvent)
	if !ok {
		t.Fatal("类型变了")
	}
	if got.MessageID != "m1" || got.Delta.Text != "chunk" || !got.Summary || got.Session != "s9" {
		t.Fatalf("字段被改坏：%+v", got)
	}
}
