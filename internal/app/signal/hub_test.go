package signal

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeSink 订阅者替身：记录收到的信号；可注入失败与延迟。
type fakeSink struct {
	id     conversation.ID
	mu     sync.Mutex
	subs   []port.SignalSubscription
	got    []port.Signal
	fail   int // 前 N 次投递失败（-1 = 永远失败）
	closed bool
}

func (f *fakeSink) SignalSession() conversation.ID { return f.id }

func (f *fakeSink) SignalSubscriptions() []port.SignalSubscription {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.SignalSubscription(nil), f.subs...)
}

func (f *fakeSink) setSubs(subs ...port.SignalSubscription) {
	f.mu.Lock()
	f.subs = subs
	f.mu.Unlock()
}

func (f *fakeSink) DeliverSignal(_ context.Context, sig port.Signal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return errors.New("sink closed")
	}
	if f.fail != 0 {
		if f.fail > 0 {
			f.fail--
		}
		return errors.New("queue full")
	}
	f.got = append(f.got, sig)
	return nil
}

func (f *fakeSink) received() []port.Signal {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]port.Signal(nil), f.got...)
}

func textSig(topic, text string) port.Signal {
	return port.Signal{
		Topic:  topic,
		Source: "test:src",
		Trust:  port.TrustHost,
		Parts:  []conversation.Part{{Kind: conversation.PartText, Text: text}},
	}
}

func newTestHub(t *testing.T) (*Hub, string) {
	t.Helper()
	dir := t.TempDir()
	h := New(Options{Dir: dir, Sleep: func(context.Context, time.Duration) bool { return true }})
	return h, dir
}

func TestPublishDeliversToSubscribedSession(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(sink)

	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	got := sink.received()
	if len(got) != 1 || got[0].Topic != port.SignalJobDone || got[0].Session != "C1" {
		t.Fatalf("received = %+v", got)
	}
	recs, err := h.History(context.Background(), port.SignalQuery{})
	if err != nil || len(recs) != 1 {
		t.Fatalf("history = %+v err=%v", recs, err)
	}
	if recs[0].Hits != 1 || recs[0].Delivered != 1 || recs[0].Text != "job finished" {
		t.Fatalf("record = %+v", recs[0])
	}
}

func TestPublishSkipsUnsubscribed(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalWatchMatch})
	h.Register(sink)

	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(sink.received()) != 0 {
		t.Fatal("未订阅该 topic 的会话不应收到信号")
	}
	recs, _ := h.History(context.Background(), port.SignalQuery{})
	if len(recs) != 1 || recs[0].Hits != 0 || recs[0].Delivered != 0 {
		t.Fatalf("未订阅应只留流水 hits=0：%+v", recs)
	}
}

func TestPublishObserveOnlyRecords(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone, Observe: true})
	h.Register(sink)

	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(sink.received()) != 0 {
		t.Fatal("observe 订阅不应投递")
	}
	recs, _ := h.History(context.Background(), port.SignalQuery{})
	if len(recs) != 1 || !recs[0].Observe || recs[0].Hits != 1 || recs[0].Delivered != 0 {
		t.Fatalf("observe 流水 = %+v", recs)
	}
}

func TestPublishAutoBeatsObserveForSameTopic(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(
		port.SignalSubscription{Topic: port.SignalJobDone, Observe: true},
		port.SignalSubscription{Topic: port.SignalJobDone},
	)
	h.Register(sink)

	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(sink.received()) != 1 {
		t.Fatal("自动订阅（非 observe）应照投")
	}
}

func TestPublishBroadcastPerSubscriber(t *testing.T) {
	h, _ := newTestHub(t)
	a := &fakeSink{id: "A"}
	a.setSubs(port.SignalSubscription{Topic: port.SignalWatchMatch})
	b := &fakeSink{id: "B"}
	b.setSubs(port.SignalSubscription{Topic: port.SignalWatchMatch})
	c := &fakeSink{id: "C"}
	c.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	for _, s := range []port.SignalSink{a, b, c} {
		h.Register(s)
	}
	if err := h.Publish(context.Background(), textSig(port.SignalWatchMatch, "watch hit")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(a.received()) != 1 || len(b.received()) != 1 || len(c.received()) != 0 {
		t.Fatalf("广播投递 = a%d b%d c%d", len(a.received()), len(b.received()), len(c.received()))
	}
	recs, _ := h.History(context.Background(), port.SignalQuery{})
	if len(recs) != 1 || recs[0].Hits != 2 || recs[0].Delivered != 2 {
		t.Fatalf("广播流水 = %+v", recs)
	}
}

func TestPublishRelaysWhenTargetSessionNotOpen(t *testing.T) {
	h, _ := newTestHub(t)
	relay := &fakeSink{id: "OTHER"}
	relay.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(relay)

	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C9" // 没有活槽的目标会话
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	got := relay.received()
	if len(got) != 1 || got[0].Session != "C9" {
		t.Fatalf("应由活槽代收（Session 保留目标会话）：%+v", got)
	}
	recs, _ := h.History(context.Background(), port.SignalQuery{})
	if len(recs) != 1 || recs[0].Hits != 1 || recs[0].Delivered != 1 {
		t.Fatalf("relay 流水 = %+v", recs)
	}
}

func TestPublishRelayUsesDefaultSubs(t *testing.T) {
	h, _ := newTestHub(t)
	relay := &fakeSink{id: "OTHER"}
	relay.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(relay)

	// 目标未打开时按缺省订阅集判断：file.changed 不在自动订阅四类里，不投。
	sig := textSig(port.SignalFileChanged, "changed")
	sig.Session = "C9"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(relay.received()) != 0 {
		t.Fatal("缺省订阅不含该 topic，不应投给代收槽")
	}
	recs, _ := h.History(context.Background(), port.SignalQuery{})
	if len(recs) != 1 || recs[0].Hits != 0 {
		t.Fatalf("未订阅应只留流水：%+v", recs)
	}

	// 装配根补上缺省显式订阅后，同一话题按缺省集命中并代收。
	h2 := New(Options{
		Dir:   t.TempDir(),
		Sleep: func(context.Context, time.Duration) bool { return true },
		DefaultSubs: func() []port.SignalSubscription {
			return []port.SignalSubscription{{Topic: port.SignalFileChanged}}
		},
	})
	relay2 := &fakeSink{id: "OTHER"}
	h2.Register(relay2)
	if err := h2.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if got := relay2.received(); len(got) != 1 || got[0].Session != "C9" {
		t.Fatalf("应按缺省订阅代收：%+v", got)
	}
}

// TestPublishTargetedSkipsEmptyRelay 未绑定 LiveID 的 sink 不能当代收槽（投进去没人排空）。
func TestPublishTargetedSkipsEmptyRelay(t *testing.T) {
	h, _ := newTestHub(t)
	empty := &fakeSink{id: ""}
	empty.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	relay := &fakeSink{id: "C1"}
	relay.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(empty)
	h.Register(relay)

	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C9" // 目标未打开
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	if len(empty.received()) != 0 || len(relay.received()) != 1 {
		t.Fatalf("应由有 LiveID 的槽代收：empty=%d relay=%d", len(empty.received()), len(relay.received()))
	}
}

// TestTruncatePartsSkipsEmptyRemainder 剩余字节装不下一个完整 rune 时不追加空分片。
func TestTruncatePartsSkipsEmptyRemainder(t *testing.T) {
	out, cut := truncateParts([]conversation.Part{
		{Kind: conversation.PartText, Text: "长"},
		{Kind: conversation.PartText, Text: "后面"},
	}, 1)
	if !cut || len(out) != 0 {
		t.Fatalf("截断到装不下首字应丢空分片：out=%+v cut=%v", out, cut)
	}
}

func TestPublishNoSinkWritesDeadLetter(t *testing.T) {
	h, _ := newTestHub(t)
	sig := textSig(port.SignalJobDone, "job finished")
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err == nil {
		t.Fatal("没有活槽时应返回投递错误")
	}
	dl, err := h.DeadLetters(context.Background(), 10)
	if err != nil || len(dl) != 1 {
		t.Fatalf("dead letters = %+v err=%v", dl, err)
	}
	if dl[0].Topic != port.SignalJobDone || dl[0].Session != "C1" || dl[0].Error == "" {
		t.Fatalf("dead letter = %+v", dl[0])
	}
}

func TestPublishRetriesThenDeadLetters(t *testing.T) {
	dir := t.TempDir()
	h := New(Options{
		Dir:      dir,
		Attempts: 3,
		Step:     time.Millisecond,
		Sleep:    func(context.Context, time.Duration) bool { return true },
	})
	sink := &fakeSink{id: "C1", fail: 2}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(sink)

	sig := textSig(port.SignalJobDone, "retry me")
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("第 3 次应成功：%v", err)
	}
	if len(sink.received()) != 1 {
		t.Fatal("重试成功应只投递一次")
	}

	sink.mu.Lock()
	sink.fail = -1
	sink.mu.Unlock()
	if err := h.Publish(context.Background(), sig); err == nil {
		t.Fatal("持续失败应返回错误")
	}
	dl, _ := h.DeadLetters(context.Background(), 10)
	if len(dl) != 1 {
		t.Fatalf("持续失败应落一条 dead letter：%+v", dl)
	}
}

func TestPublishTruncatesOversizedPayload(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(sink)

	big := strings.Repeat("长", port.SignalPayloadLimit) // 每字 3 字节，远超 64KiB
	sig := textSig(port.SignalJobDone, big)
	sig.Session = "C1"
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("publish: %v", err)
	}
	got := sink.received()
	if len(got) != 1 {
		t.Fatal("截断后仍应投递")
	}
	text := got[0].Parts[0].Text
	if len(text) > port.SignalPayloadLimit {
		t.Fatalf("投递载荷未截断：%d 字节", len(text))
	}
	if len(text) == 0 || strings.ContainsRune(text, '\uFFFD') {
		t.Fatalf("截断不能切坏 UTF-8：%q", text[max(0, len(text)-3):])
	}
	recs, _ := h.History(context.Background(), port.SignalQuery{})
	if len(recs) != 1 || !recs[0].Truncated {
		t.Fatalf("流水应标 truncated：%+v", recs)
	}
}

func TestPublishRejectsUnknownTopic(t *testing.T) {
	h, _ := newTestHub(t)
	if err := h.Publish(context.Background(), textSig("not.a.topic", "x")); err == nil {
		t.Fatal("未知 topic 应被拒绝")
	}
}

func TestPublishDropsOverHopLimit(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone})
	h.Register(sink)
	sig := textSig(port.SignalJobDone, "too deep")
	sig.Session = "C1"
	sig.Hop = port.SignalMaxHop + 1
	if err := h.Publish(context.Background(), sig); err != nil {
		t.Fatalf("超 hop 应按丢弃处理（返回 nil）：%v", err)
	}
	if len(sink.received()) != 0 {
		t.Fatal("超 hop 不应投递")
	}
}

func TestHistoryOrderAndFilter(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone}, port.SignalSubscription{Topic: port.SignalWatchMatch})
	h.Register(sink)
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	for i, tc := range []struct {
		topic string
		text  string
	}{
		{port.SignalJobDone, "alpha report"},
		{port.SignalWatchMatch, "beta match"},
		{port.SignalJobDone, "gamma report"},
	} {
		sig := textSig(tc.topic, tc.text)
		sig.Session = "C1"
		sig.At = base.Add(time.Duration(i) * time.Second)
		if err := h.Publish(context.Background(), sig); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}
	all, _ := h.History(context.Background(), port.SignalQuery{})
	if len(all) != 3 || all[0].Text != "gamma report" || all[2].Text != "alpha report" {
		t.Fatalf("应按时间倒序：%+v", all)
	}
	byTopic, _ := h.History(context.Background(), port.SignalQuery{Topic: port.SignalJobDone})
	if len(byTopic) != 2 {
		t.Fatalf("topic 过滤 = %d 条", len(byTopic))
	}
	byText, _ := h.History(context.Background(), port.SignalQuery{Text: "BETA"})
	if len(byText) != 1 || byText[0].Topic != port.SignalWatchMatch {
		t.Fatalf("text 过滤 = %+v", byText)
	}
	recent, _ := h.History(context.Background(), port.SignalQuery{Since: base.Add(2 * time.Second)})
	if len(recent) != 1 || recent[0].Text != "gamma report" {
		t.Fatalf("since 过滤 = %+v", recent)
	}
	lim, _ := h.History(context.Background(), port.SignalQuery{Limit: 1})
	if len(lim) != 1 || lim[0].Text != "gamma report" {
		t.Fatalf("limit 过滤 = %+v", lim)
	}
}

func TestConcurrentPublish(t *testing.T) {
	h, _ := newTestHub(t)
	sink := &fakeSink{id: "C1"}
	sink.setSubs(port.SignalSubscription{Topic: port.SignalJobDone}, port.SignalSubscription{Topic: port.SignalWatchMatch})
	h.Register(sink)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				topic := port.SignalJobDone
				if i%2 == 1 {
					topic = port.SignalWatchMatch
				}
				sig := textSig(topic, "concurrent")
				sig.Session = "C1"
				if err := h.Publish(context.Background(), sig); err != nil {
					t.Errorf("publish: %v", err)
				}
			}
		}(i)
	}
	wg.Wait()
	if got := len(sink.received()); got != 160 {
		t.Fatalf("received = %d, want 160", got)
	}
}
