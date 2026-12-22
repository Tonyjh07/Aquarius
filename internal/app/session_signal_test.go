package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	appsignal "github.com/Tonyjh07/Aquarius/internal/app/signal"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// newSignalHub 测试用总线：目录落临时目录，重试等待不真睡。
func newSignalHub(t *testing.T) *appsignal.Hub {
	t.Helper()
	return appsignal.New(appsignal.Options{
		Dir:   t.TempDir(),
		Sleep: func(context.Context, time.Duration) bool { return true },
	})
}

// TestSessionSignalDeliveryAndSubscriptions 会话登记为订阅者后：定向信号按订阅投递、
// 落树；observe 订阅只记流水不投递；Await 等写盘回执（唤醒后完成）。
func TestSessionSignalDeliveryAndSubscriptions(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	llm := &scriptLLM{t: t}
	a := newAgent(t, llm, rec, Deps{}, Config{})
	hub := newSignalHub(t)
	var sess *Session
	s, err := NewSession(ctx, SessionDeps{
		Store: newMemStore(), Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime}, UI: rec,
		Signals: hub, SignalTopics: []string{"file.changed"}, SignalAuto: false, SignalLog: hub,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	sess = s
	// 先不接 Wake（避免空转 goroutine 抢在断言前排空）；Await 那一步再接上。
	wake := func() {
		go func() { _, _ = sess.Handle(context.Background(), port.UserInput{Wake: true}) }()
	}

	subs := s.SignalSubscriptions()
	if len(subs) != 5 {
		t.Fatalf("订阅集 = %+v，期望 4 自动 + 1 显式", subs)
	}
	for _, sub := range subs[:4] {
		if sub.Observe {
			t.Fatalf("自动订阅不应是 observe：%+v", sub)
		}
	}
	if subs[4].Topic != "file.changed" || !subs[4].Observe {
		t.Fatalf("显式订阅在非 auto 模式应标 observe：%+v", subs[4])
	}

	// 1) 自动订阅的 job.done：投递并落树（Trigger 显式 false，不开轮）。
	noTrigger := false
	if err := hub.Publish(ctx, port.Signal{
		Topic:   port.SignalJobDone,
		Source:  "job:j1",
		Trust:   port.TrustHost,
		Parts:   []conversation.Part{{Kind: conversation.PartText, Text: "job finished"}},
		Session: s.LiveID(),
		Trigger: &noTrigger,
	}); err != nil {
		t.Fatalf("publish job.done: %v", err)
	}
	if s.injectQ.len() != 1 {
		t.Fatalf("投递后队列 = %d，期望 1", s.injectQ.len())
	}
	if _, err := s.Handle(ctx, port.UserInput{Wake: true}); err != nil {
		t.Fatalf("wake drain: %v", err)
	}
	path := s.cur.Path()
	last := path[len(path)-1]
	if last.Role != conversation.RoleInject || last.Source != "job:j1" || last.Trust != conversation.TrustHost {
		t.Fatalf("落树节点 = %+v", last)
	}
	if last.Trigger {
		t.Fatal("Trigger 显式 false 不应起轮")
	}

	// 2) 显式订阅的 file.changed 当前是 observe：只记流水，不投递。
	if err := hub.Publish(ctx, port.Signal{
		Topic:   port.SignalFileChanged,
		Source:  "file:doc.md",
		Trust:   port.TrustExternal,
		Parts:   []conversation.Part{{Kind: conversation.PartText, Text: "changed on disk"}},
		Session: s.LiveID(),
	}); err != nil {
		t.Fatalf("publish file.changed: %v", err)
	}
	if s.injectQ.len() != 0 {
		t.Fatalf("observe 订阅不应入队：len=%d", s.injectQ.len())
	}
	recs, err := hub.History(ctx, port.SignalQuery{})
	if err != nil || len(recs) != 2 {
		t.Fatalf("流水 = %+v err=%v", recs, err)
	}
	if !recs[0].Observe || recs[0].Hits != 1 || recs[0].Delivered != 0 {
		t.Fatalf("observe 记录 = %+v", recs[0])
	}
	if recs[1].Delivered != 1 || recs[1].Hits != 1 || recs[1].Observe {
		t.Fatalf("投递记录 = %+v", recs[1])
	}

	// 3) Await：等写盘回执；唤醒由会话自身的 Wake 完成。
	s.wake = wake
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := hub.Publish(pctx, port.Signal{
		Topic:   port.SignalJobDone,
		Source:  "job:j2",
		Trust:   port.TrustHost,
		Parts:   []conversation.Part{{Kind: conversation.PartText, Text: "second job"}},
		Session: s.LiveID(),
		Trigger: &noTrigger,
		Await:   true,
	}); err != nil {
		t.Fatalf("publish await: %v", err)
	}
	path = s.cur.Path()
	if last := path[len(path)-1]; last.Source != "job:j2" {
		t.Fatalf("Await 应等节点已落树：%+v", last)
	}
}

// TestAgentSignalSubscriptionsNote 订阅清单进 system（只列可投递话题、稳定排序），
// `context.disabled` 的 signals 位关掉后整段不出现。
func TestAgentSignalSubscriptionsNote(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	subs := []port.SignalSubscription{
		{Topic: "job.done"},
		{Topic: "watch.match"},
		{Topic: "file.changed", Observe: true},
		{Topic: "job.done"},
	}
	a.setSignalSubs(func() []port.SignalSubscription { return subs })
	baseMsgs := func() []port.PromptMessage {
		return []port.PromptMessage{{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "base"}}}}
	}
	c := conversation.New("C1", "t")
	sysText := func(ms []port.PromptMessage) string {
		var b strings.Builder
		for _, p := range ms[0].Content {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	out, _ := a.attachSystemNotes(ctx, c, baseMsgs(), nil)
	want := modeltext.SignalSubscriptionsNote([]string{"job.done", "watch.match"}, false)
	if !strings.Contains(sysText(out), want) {
		t.Fatalf("system 缺订阅清单：%q\nwant 含 %q", sysText(out), want)
	}
	if strings.Contains(sysText(out), "file.changed") {
		t.Fatal("observe 订阅不应出现在清单里")
	}
	if strings.Contains(sysText(out), "signal_history") {
		t.Fatalf("未声明工具时不应提示 signal_history：%q", sysText(out))
	}

	// 配置了 signals.agent（工具已声明）才追加查询提示句。
	a.cfg.SignalTool = true
	out, _ = a.attachSystemNotes(ctx, c, baseMsgs(), nil)
	if !strings.Contains(sysText(out), modeltext.SignalSubscriptionsNote([]string{"job.done", "watch.match"}, true)) ||
		!strings.Contains(sysText(out), "signal_history") {
		t.Fatalf("工具已声明时应提示 signal_history：%q", sysText(out))
	}

	a.cfg.ContextOff.Signals = true
	out, _ = a.attachSystemNotes(ctx, c, baseMsgs(), nil)
	if strings.Contains(sysText(out), "subscribed to these signals") {
		t.Fatalf("关闭 signals 位后仍注入了订阅清单：%q", sysText(out))
	}
	a.cfg.SignalTool = false

	// 未接总线（signalSubs nil）：不加这一段。
	plain := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	out, _ = plain.attachSystemNotes(ctx, c, baseMsgs(), nil)
	if strings.Contains(sysText(out), "subscribed to these signals") {
		t.Fatalf("未接总线不应声明订阅：%q", sysText(out))
	}
}

// fakeSignalHistory 流水查询替身（/signal 命令测试用）。
type fakeSignalHistory struct {
	recs []port.SignalRecord
	dls  []port.SignalDeadLetter
}

func (f *fakeSignalHistory) History(context.Context, port.SignalQuery) ([]port.SignalRecord, error) {
	return f.recs, nil
}

func (f *fakeSignalHistory) DeadLetters(context.Context, int) ([]port.SignalDeadLetter, error) {
	return f.dls, nil
}

// TestExecSignal 命令输出：订阅清单、最近流水（含 observe 标记）与 dead letter。
func TestExecSignal(t *testing.T) {
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	hist := &fakeSignalHistory{
		recs: []port.SignalRecord{
			{At: testTime, Topic: port.SignalJobDone, Source: "job:j1", Hits: 1, Delivered: 1, Text: "job finished"},
			{At: testTime.Add(-time.Minute), Topic: port.SignalFileChanged, Source: "file:a", Hits: 1, Observe: true, Text: "changed"},
		},
		dls: []port.SignalDeadLetter{
			{At: testTime, Topic: port.SignalJobFailed, Source: "job:j2", Error: "queue full", Text: "boom"},
		},
	}
	s, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(), Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime},
		SignalTopics: []string{"file.changed"}, SignalLog: hist,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "signal"}})
	if err != nil {
		t.Fatalf("signal cmd: %v", err)
	}
	for _, want := range []string{"file.changed", "job finished", "changed", "queue full", "boom"} {
		if !strings.Contains(out, want) {
			t.Fatalf("/signal 输出缺 %q：\n%s", want, out)
		}
	}

	// 未接流水面：命令报未接入。
	a2 := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	s2, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(), Agent: a2, IDs: &seqIDs{}, Clock: fixedClock{testTime},
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if _, err := s2.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "signal"}}); err == nil {
		t.Fatal("未接信号流水时 /signal 应报错")
	}
}

// TestExecSignalDedupesTopics 订阅清单去重：显式 observe 订阅与自动订阅同话题时只列在
// 可投递一列，observe 行不再重复出现同一话题。
func TestExecSignalDedupesTopics(t *testing.T) {
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	s, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(), Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime},
		SignalTopics: []string{"job.done", "file.changed"}, SignalLog: &fakeSignalHistory{},
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	out, err := s.Handle(context.Background(), port.UserInput{Command: &port.Command{Name: "signal"}})
	if err != nil {
		t.Fatalf("signal cmd: %v", err)
	}
	if n := strings.Count(out, "job.done"); n != 1 {
		t.Fatalf("job.done 应只出现一次（可投递列），出现 %d 次：\n%s", n, out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "file.changed") {
			if strings.Contains(line, "job.done") {
				t.Fatalf("observe 行不应重复列出 job.done：%q", line)
			}
			break
		}
	}
}

// TestSessionSignalRegistrationSkipsFailedOpen 打开会话失败时不登记订阅者：不会留下
// 空 LiveID 的 sink 当别人的代收槽。
func TestSessionSignalRegistrationSkipsFailedOpen(t *testing.T) {
	ctx := context.Background()
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	hub := newSignalHub(t)
	_, err := NewSessionFor(ctx, "missing", SessionDeps{
		Store: newMemStore(), Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime},
		Signals: hub, SignalLog: hub,
	})
	if !errors.Is(err, port.ErrConversationNotFound) {
		t.Fatalf("打开不存在的会话应报 NotFound，得到 %v", err)
	}
	// 没有活槽：定向信号应报错并落 dead letter，而不是交给未成功构造的会话。
	sig := port.Signal{
		Topic: port.SignalJobDone, Source: "job:j1", Trust: port.TrustHost,
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "done"}}, Session: "missing",
	}
	if err := hub.Publish(ctx, sig); err == nil {
		t.Fatal("没有成功打开的会话时定向发布应返回错误")
	}
	dls, err := hub.DeadLetters(ctx, 5)
	if err != nil || len(dls) != 1 {
		t.Fatalf("dead letters = %+v err=%v", dls, err)
	}
}
