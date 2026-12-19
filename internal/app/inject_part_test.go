package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func textPart(s string) conversation.Part {
	return conversation.Part{Kind: conversation.PartText, Text: s}
}

func injectPayloadPart(source string, trust conversation.InjectTrust, text string) conversation.Part {
	return conversation.Part{
		Kind: conversation.PartInject,
		Inject: &conversation.InjectPart{
			Source: source, Trust: trust,
			Parts: []conversation.Part{textPart(text)},
		},
	}
}

func appendAssistantInject(t *testing.T, c *conversation.Conversation, parent conversation.MessageID, parts ...conversation.Part) conversation.Message {
	t.Helper()
	m := conversation.Message{
		ID:        conversation.NewMessageID(),
		Parent:    parent,
		Role:      conversation.RoleAssistant,
		Content:   parts,
		Outcome:   conversation.OutcomeDone,
		CreatedAt: time.Now(),
	}
	if err := c.AppendCommitted(m); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	return m
}

func appendUserPart(t *testing.T, c *conversation.Conversation, text string) conversation.Message {
	t.Helper()
	m := conversation.Message{
		ID:        conversation.NewMessageID(),
		Parent:    c.Head,
		Role:      conversation.RoleUser,
		Content:   []conversation.Part{textPart(text)},
		CreatedAt: time.Now(),
	}
	if err := c.AppendCommitted(m); err != nil {
		t.Fatalf("append user: %v", err)
	}
	return m
}

// steerInjectTool 工具执行时入队一条注入，可同时往待发清单加一条 steer 用户引导。
type steerInjectTool struct {
	sess        *Session
	source      string
	trust       port.TrustLevel
	delivery    port.Delivery
	text        string
	pendingUser string
}

func (r *steerInjectTool) Specs(context.Context) ([]tool.Spec, error) {
	return []tool.Spec{{Name: "probe", Description: "探针"}}, nil
}

func (r *steerInjectTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	in := port.Injection{Source: r.source, Trust: r.trust, Parts: injectPart(r.text)}
	if r.delivery != "" {
		in.Delivery = r.delivery
	}
	if err := r.sess.Inject(ctx, in); err != nil {
		return tool.Result{}, err
	}
	if r.pendingUser != "" {
		if _, err := r.sess.pendingQ.Add(r.pendingUser, port.DeliverySteer); err != nil {
			return tool.Result{}, err
		}
	}
	return tool.Result{CallID: call.ID, OK: true, Output: "done"}, nil
}

// TestInjectPartSteerAtRequestBoundary 轮内到达的 steer 注入在下一次模型请求边界进入当前缓冲：
// 作为 PartInject 落在同一 assistant 节点内（工具分片之后、答复正文之前），下一次请求能看见
// 注入消息，并发出实时 InjectPartEvent；树不再新增 RoleInject 节点。
func TestInjectPartSteerAtRequestBoundary(t *testing.T) {
	s, llm, rec := injectableSession(t, newMemStore(), toolCallStream("c1", "probe"), textStream("最终答复"))
	newSetTools(t, s, &steerInjectTool{
		sess: s, source: "job:j1", trust: port.TrustHost,
		delivery: port.DeliverySteer, text: "后台任务完成",
	})
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "开始"}); err != nil {
		t.Fatalf("handle: %v", err)
	}
	path := s.Current().Path()
	if len(path) != 4 {
		t.Fatalf("path = %v，want root+persona+user+assistant（不再落独立 inject 节点）", roles(path))
	}
	node := path[len(path)-1]
	if node.Role != conversation.RoleAssistant {
		t.Fatalf("末节点 role = %s, want assistant", node.Role)
	}
	var kinds []string
	injectAt, textAt, toolAt := -1, -1, -1
	for i, p := range node.Content {
		kinds = append(kinds, string(p.Kind))
		switch p.Kind {
		case conversation.PartInject:
			injectAt = i
			if p.Inject == nil || p.Inject.Source != "job:j1" || p.Inject.Trust != conversation.TrustHost ||
				len(p.Inject.Parts) != 1 || p.Inject.Parts[0].Text != "后台任务完成" {
				t.Fatalf("注入分片 = %+v", p.Inject)
			}
		case conversation.PartText:
			textAt = i
		case conversation.PartTool:
			toolAt = i
		}
	}
	if toolAt < 0 || injectAt < 0 || textAt < 0 || !(toolAt < injectAt && injectAt < textAt) {
		t.Fatalf("part 序 = %v，want 工具 < 注入 < 正文", kinds)
	}
	// 第一轮请求看不到注入；第二轮请求带着它，宿主任务报告按 system 投影。
	if msgContains(llm.requests[0].Messages, "后台任务完成") {
		t.Fatal("第一轮请求不应包含尚未取用的注入")
	}
	hostMsg := findPromptMessage(llm.requests[1].Messages, "后台任务完成")
	if hostMsg == nil || hostMsg.Role != port.PromptSystem {
		t.Fatalf("第二轮请求的注入消息 = %+v，want system", hostMsg)
	}
	// 实时事件在正文增量之前发出。
	names := eventNames(rec.events)
	if !containsSeq(names, "inject_part", "delta", "committed") {
		t.Fatalf("事件序列缺实时注入块: %v", names)
	}
	var ev *port.InjectPartEvent
	for _, e := range rec.events {
		if ie, ok := e.(port.InjectPartEvent); ok {
			cp := ie
			ev = &cp
		}
	}
	if ev == nil || ev.MessageID != node.ID || ev.Part.Source != "job:j1" || len(ev.Part.Parts) != 1 {
		t.Fatalf("InjectPartEvent = %+v, want message=%s source=job:j1", ev, node.ID)
	}
}

// TestInjectDefaultDelivery 来源默认投递档位；显式档位优先。
func TestInjectDefaultDelivery(t *testing.T) {
	cases := []struct {
		source string
		in     port.Delivery
		want   port.Delivery
	}{
		{"job:j1", "", port.DeliverySteer},
		{"delegate:claude", "", port.DeliverySteer},
		{"tool:think", "", port.DeliveryQueue},
		{"plugin:x", "", port.DeliveryQueue},
		{"poller:p1", "", port.DeliveryQueue},
		{"user", "", port.DeliveryQueue},
		{"tool:think", port.DeliverySteer, port.DeliverySteer},
		{"job:j1", port.DeliveryQueue, port.DeliveryQueue},
	}
	for _, tc := range cases {
		if got := resolveInjectDelivery(tc.source, tc.in); got != tc.want {
			t.Fatalf("resolveInjectDelivery(%q,%q) = %q, want %q", tc.source, tc.in, got, tc.want)
		}
	}
}

// TestInjectQueueSkipsSteer queue 项不挡 steer：按类筛选、类内保到达序。
func TestInjectQueueSkipsSteer(t *testing.T) {
	q := newInjectionQueue()
	mk := func(src string, d port.Delivery) pendingInjection {
		return pendingInjection{source: src, delivery: d, parts: injectPart(src)}
	}
	q.push(mk("q1", port.DeliveryQueue))
	q.push(mk("s1", port.DeliverySteer))
	q.push(mk("q2", port.DeliveryQueue))
	q.push(mk("s2", port.DeliverySteer))
	got := q.takeSteer()
	if len(got) != 2 || got[0].source != "s1" || got[1].source != "s2" {
		t.Fatalf("takeSteer = %+v，want [s1 s2]（类内到达序）", got)
	}
	if q.len() != 2 {
		t.Fatalf("len = %d, want 2（queue 留队）", q.len())
	}
	if a, _ := q.popFront(); a.source != "q1" {
		t.Fatalf("首项 = %q, want q1", a.source)
	}
	if b, _ := q.popFront(); b.source != "q2" {
		t.Fatalf("次项 = %q, want q2", b.source)
	}
}

// TestInjectQueueVsUserSteer 同边界用户引导优先切段：引导写成 user 节点先入路径，
// steer 注入随后进新缓冲并成为新段开头的 PartInject；queue 注入留到轮末落 RoleInject。
func TestInjectQueueVsUserSteer(t *testing.T) {
	s, llm, _ := injectableSession(t, newMemStore(), toolCallStream("c1", "probe"), textStream("答复"))
	newSetTools(t, s, &steerInjectTool{
		sess: s, source: "job:j1", trust: port.TrustHost,
		text: "引导注入", pendingUser: "用户插话",
	})
	// 同一工具里再排一条 queue 注入（tool: 默认 queue）。
	base := s.agent.tools
	newSetTools(t, s, &queueTooTool{inner: base.(*steerInjectTool), sess: s, text: "排队注入"})
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "开始"}); err != nil {
		t.Fatalf("handle: %v", err)
	}
	path := s.Current().Path()
	// [root persona user assistant1(tool) user2(插话) assistant2(inject+text) inject(tool:probe)]
	if len(path) != 7 {
		t.Fatalf("path = %v，want 7 段", roles(path))
	}
	user2 := path[4]
	if user2.Role != conversation.RoleUser {
		t.Fatalf("path[4] = %s，want 用户引导先落节点", user2.Role)
	}
	var hasGuide bool
	for _, p := range user2.Content {
		if p.Kind == conversation.PartText && p.Text == "用户插话" {
			hasGuide = true
		}
	}
	if !hasGuide {
		t.Fatalf("用户引导节点 = %+v", user2.Content)
	}
	a2 := path[5]
	if a2.Role != conversation.RoleAssistant || len(a2.Content) < 2 ||
		a2.Content[0].Kind != conversation.PartInject || a2.Content[0].Inject == nil ||
		a2.Content[0].Inject.Source != "job:j1" || a2.Content[len(a2.Content)-1].Text != "答复" {
		t.Fatalf("新段 = %+v，want 开头 PartInject + 正文", a2.Content)
	}
	last := path[6]
	if last.Role != conversation.RoleInject || last.Source != "tool:probe" {
		t.Fatalf("轮末节点 = %+v, want queue 注入落 RoleInject", last)
	}
	// 第二轮请求：用户引导在注入消息之前。
	reqMsgs := llm.requests[len(llm.requests)-1].Messages
	ui := messageIndex(reqMsgs, func(m port.PromptMessage) bool {
		return m.Role == port.PromptUser && messageHasText(m, "用户插话")
	})
	ii := messageIndex(reqMsgs, func(m port.PromptMessage) bool { return messageHasText(m, "引导注入") })
	if ui < 0 || ii < 0 || ui >= ii {
		t.Fatalf("请求序 = user@%d inject@%d，want 用户引导先于注入", ui, ii)
	}
	if msgContains(reqMsgs, "排队注入") {
		t.Fatal("queue 注入不应进入本轮请求")
	}
}

// queueTooTool 在 steerInjectTool 之后追加一条 queue 注入。
type queueTooTool struct {
	inner *steerInjectTool
	sess  *Session
	text  string
}

func (r *queueTooTool) Specs(ctx context.Context) ([]tool.Spec, error) { return r.inner.Specs(ctx) }
func (r *queueTooTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	res, err := r.inner.Execute(ctx, call)
	if err != nil {
		return res, err
	}
	if ierr := r.sess.Inject(ctx, port.Injection{
		Source: "tool:probe", Parts: injectPart(r.text),
	}); ierr != nil {
		return res, ierr
	}
	return res, nil
}

// TestInjectOnlyNoOutputRequeues 第一条请求前取到 steer 注入但请求发起失败：
// 只有注入、无任何模型产出 -> 不提交空节点，注入按原序退回队首，不确认回执，不发实时块。
func TestInjectOnlyNoOutputRequeues(t *testing.T) {
	s, llm, rec := injectableSession(t, newMemStore())
	llm.genErr = errors.New("provider down")
	before := s.Current().NodeCount()
	done := make(chan error, 1)
	if !s.injectQ.push(pendingInjection{
		source: "job:j9", trust: conversation.TrustHost, parts: injectPart("报告"),
		delivery: port.DeliverySteer, trigger: true, done: done,
	}) {
		t.Fatal("push failed")
	}
	err := s.agent.Run(port.WithSessionID(context.Background(), s.Current().ID), s.Current())
	if err == nil {
		t.Fatal("Run 应返回请求发起错误")
	}
	if s.Current().NodeCount() != before {
		t.Fatalf("节点数 = %d, want %d（只有注入不得提交空节点）", s.Current().NodeCount(), before)
	}
	if s.injectQ.len() != 1 {
		t.Fatalf("队列长度 = %d, want 1（注入退回）", s.injectQ.len())
	}
	if it, _ := s.injectQ.popFront(); it.source != "job:j9" {
		t.Fatalf("退回项 = %+v, want job:j9", it)
	}
	select {
	case e := <-done:
		t.Fatalf("未送达不得确认回执: %v", e)
	default:
	}
	for _, ev := range rec.events {
		if _, ok := ev.(port.InjectPartEvent); ok {
			t.Fatal("请求未发出不应铺实时注入块")
		}
	}
}

// TestInjectSegmentReceiptWaitsPersist 含注入段必须写盘成功才确认回执；写盘失败退回队首。
func TestInjectSegmentReceiptWaitsPersist(t *testing.T) {
	store := newMemStore()
	s, _, _ := injectableSession(t, store)
	done := make(chan error, 1)
	item := pendingInjection{
		source: "job:j10", trust: conversation.TrustHost, parts: injectPart("写盘测试"),
		delivery: port.DeliverySteer, done: done,
	}
	store.err = errors.New("disk full")
	if err := s.segmentCommitted(context.Background(), conversation.Message{}, []pendingInjection{item}); err == nil {
		t.Fatal("写盘失败应返回错误")
	}
	if s.injectQ.len() != 1 {
		t.Fatalf("写盘失败后队列长度 = %d, want 1", s.injectQ.len())
	}
	select {
	case e := <-done:
		t.Fatalf("写盘失败不得确认回执: %v", e)
	default:
	}
	store.err = nil
	if err := s.segmentCommitted(context.Background(), conversation.Message{}, []pendingInjection{item}); err != nil {
		t.Fatalf("写盘成功仍报错: %v", err)
	}
	select {
	case e := <-done:
		if e != nil {
			t.Fatalf("回执 = %v, want nil", e)
		}
	default:
		t.Fatal("写盘成功应确认回执")
	}
}

// TestInjectWatchingJobsYieldBySession steer 注入入队让当前会话阻塞等待的前台任务让位：
// 不杀进程、只影响本会话，其他会话等待不受影响。
func TestInjectWatchingJobsYieldBySession(t *testing.T) {
	mj := newWaitJobs()
	mj.jobs["jA"] = port.Job{ID: "jA", Status: port.JobRunning}
	mj.waits["jA"] = make(chan struct{})
	mj.jobs["jB"] = port.Job{ID: "jB", Status: port.JobRunning}
	mj.waits["jB"] = make(chan struct{})
	watcher := NewJobWatcher(JobWatcherOptions{Jobs: mj})
	defer watcher.Close()
	wj := NewWatchingJobs(mj, watcher).(*watchingJobs)

	s, _, _ := injectableSession(t, newMemStore())
	s.jobs = wj
	ctxA := port.WithSessionID(context.Background(), s.LiveID())
	ctxB := port.WithSessionID(context.Background(), conversation.ID("other-session"))
	resA, resB := make(chan error, 1), make(chan error, 1)
	go func() { _, err := wj.Wait(ctxA, "jA"); resA <- err }()
	<-mj.entered
	go func() { _, err := wj.Wait(ctxB, "jB"); resB <- err }()
	<-mj.entered

	if err := s.Inject(context.Background(), port.Injection{
		Source: "user", Delivery: port.DeliverySteer, Parts: injectPart("用户插入"),
	}); err != nil {
		t.Fatalf("inject: %v", err)
	}
	select {
	case err := <-resA:
		if !errors.Is(err, port.ErrJobDetached) {
			t.Fatalf("本会话等待方 err = %v, want ErrJobDetached", err)
		}
	case <-time.After(time.Second):
		t.Fatal("本会话等待方应被唤醒让位")
	}
	select {
	case err := <-resB:
		t.Fatalf("其他会话等待方不应被唤醒: %v", err)
	default:
	}
	if len(mj.killed) != 0 {
		t.Fatalf("让位不得杀进程: killed=%v", mj.killed)
	}
	mj.finish(port.Job{ID: "jB", Status: port.JobDone})
	select {
	case err := <-resB:
		if err != nil {
			t.Fatalf("其他会话任务自然结束 err = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("其他会话任务应正常结束")
	}
}

// TestInjectUserSteerPendingTriggersYield 待发清单 steer 入队/改档同样触发本会话等待让位。
func TestInjectUserSteerPendingTriggersYield(t *testing.T) {
	mj := newWaitJobs()
	mj.jobs["j1"] = port.Job{ID: "j1", Status: port.JobRunning}
	mj.waits["j1"] = make(chan struct{})
	watcher := NewJobWatcher(JobWatcherOptions{Jobs: mj})
	defer watcher.Close()
	wj := NewWatchingJobs(mj, watcher).(*watchingJobs)
	s, _, _ := injectableSession(t, newMemStore())
	s.jobs = wj
	res := make(chan error, 1)
	go func() {
		_, err := wj.Wait(port.WithSessionID(context.Background(), s.LiveID()), "j1")
		res <- err
	}()
	<-mj.entered
	if it, err := s.pendingQ.Add("先排队", port.DeliveryQueue); err != nil {
		t.Fatalf("add: %v", err)
	} else if !s.pendingQ.SetDelivery(it.ID, port.DeliverySteer) {
		t.Fatal("SetDelivery 失败")
	}
	select {
	case err := <-res:
		if !errors.Is(err, port.ErrJobDetached) {
			t.Fatalf("改档 steer 后等待方 err = %v, want ErrJobDetached", err)
		}
	case <-time.After(time.Second):
		t.Fatal("改档为 steer 应触发等待让位")
	}
}

// TestInjectPartProjectionAndContext 注入分片投影：先落已积攒的 assistant 段，再按信任位
// 投影独立消息（宿主 system / 外部 user + 围栏），之后正文开新段；上下文视图标类别与来源
// 明细，用量计入投影消息。
func TestInjectPartProjectionAndContext(t *testing.T) {
	c := conversation.New(conversation.NewID(), "t")
	u1 := appendUserPart(t, c, "问")
	appendAssistantInject(t, c, u1.ID,
		injectPayloadPart("tool:think", conversation.TrustHost, "HOST_INJ"),
		textPart("答1"))
	u2 := appendUserPart(t, c, "再问")
	appendAssistantInject(t, c, u2.ID,
		textPart("前"),
		injectPayloadPart("mcp:x", conversation.TrustExternal, "EXT_INJ"),
		textPart("后"))

	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	ctx := context.Background()
	req, err := a.buildRequest(ctx, c, nil)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	host := findPromptMessage(req.Messages, "HOST_INJ")
	if host == nil || host.Role != port.PromptSystem {
		t.Fatalf("宿主注入投影 = %+v, want system", host)
	}
	ext := findPromptMessage(req.Messages, "EXT_INJ")
	if ext == nil || ext.Role != port.PromptUser {
		t.Fatalf("外部注入投影 = %+v, want user", ext)
	}
	if txt, _, _ := partsText(ext.Content); !strings.Contains(txt, modeltext.InjectFenceNote) {
		t.Fatalf("外部注入缺数据围栏说明: %q", txt)
	}
	pre := messageIndex(req.Messages, func(m port.PromptMessage) bool { return m.Role == port.PromptAssistant && messageHasText(m, "前") })
	mid := messageIndex(req.Messages, func(m port.PromptMessage) bool { return messageHasText(m, "EXT_INJ") })
	post := messageIndex(req.Messages, func(m port.PromptMessage) bool { return m.Role == port.PromptAssistant && messageHasText(m, "后") })
	if pre < 0 || mid < 0 || post < 0 || !(pre < mid && mid < post) {
		t.Fatalf("投影次序 = 前@%d 注入@%d 后@%d，want 前 < 注入 < 后", pre, mid, post)
	}

	rep, err := a.ContextReport(ctx, c)
	if err != nil {
		t.Fatalf("ContextReport: %v", err)
	}
	var hostSec, extSec *ContextSection
	for i := range rep.Sections {
		sec := &rep.Sections[i]
		if sec.Kind == labelInjectHost && strings.Contains(sec.Text, "HOST_INJ") {
			hostSec = sec
		}
		if sec.Kind == labelInjectExt && strings.Contains(sec.Text, "EXT_INJ") {
			extSec = sec
		}
	}
	if hostSec == nil || hostSec.Detail != "tool" || hostSec.MsgRole != port.PromptSystem || hostSec.Tokens <= 0 {
		t.Fatalf("宿主注入上下文段 = %+v", hostSec)
	}
	if extSec == nil || extSec.Detail != "mcp" || extSec.MsgRole != port.PromptUser || extSec.Tokens <= 0 {
		t.Fatalf("外部注入上下文段 = %+v", extSec)
	}
}

// TestInjectEditPreservesPartAndFreshForkDrops 编辑正文不改注入分片与相对位置；
// 从用户节点分叉重跑时旧 Turn 的注入不进入新路径。
func TestInjectEditPreservesPartAndFreshForkDrops(t *testing.T) {
	mkConv := func() (*conversation.Conversation, conversation.Message) {
		c := conversation.New(conversation.NewID(), "t")
		u := appendUserPart(t, c, "问")
		appendAssistantInject(t, c, u.ID,
			injectPayloadPart("job:j1", conversation.TrustHost, "OLD_INJ"),
			textPart("一"),
			injectPayloadPart("tool:think", conversation.TrustHost, "KEEP_INJ"),
			textPart("二"))
		return c, u
	}
	// 编辑分片：只换指定正文分片，两枚注入原样保留。
	store := newMemStore()
	s, _, _ := injectableSession(t, store)
	appendUserPart(t, s.cur, "u")
	asst := appendAssistantInject(t, s.cur, s.cur.Head,
		injectPayloadPart("job:j1", conversation.TrustHost, "A"),
		textPart("一"),
		injectPayloadPart("tool:think", conversation.TrustHost, "B"),
		textPart("二"))
	parts, err := s.editParts(asst.ID, "改一", 0)
	if err != nil {
		t.Fatalf("editParts: %v", err)
	}
	if len(parts) != 4 || parts[0].Kind != conversation.PartInject || parts[0].Inject.Source != "job:j1" ||
		parts[1].Text != "改一" || parts[2].Kind != conversation.PartInject || parts[2].Inject.Source != "tool:think" ||
		parts[3].Text != "二" {
		t.Fatalf("editParts 产物 = %+v", parts)
	}
	merged, err := s.editParts(asst.ID, "合并", -1)
	if err != nil {
		t.Fatalf("editParts merge: %v", err)
	}
	injects := 0
	texts := 0
	for _, p := range merged {
		switch p.Kind {
		case conversation.PartInject:
			injects++
		case conversation.PartText:
			texts++
			if p.Text != "合并" {
				t.Fatalf("合并正文 = %q", p.Text)
			}
		}
	}
	if injects != 2 || texts != 1 {
		t.Fatalf("合并后 inject=%d text=%d, want 2/1", injects, texts)
	}

	// Fresh 从用户节点重跑：新路径不再经过旧 assistant 节点，请求里没有旧注入。
	cFresh, uFresh := mkConv()
	if _, err := cFresh.Revise(uFresh.ID, []conversation.Part{textPart("改问")}, conversation.Fresh); err != nil {
		t.Fatalf("revise fresh: %v", err)
	}
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{})
	req, err := a.buildRequest(context.Background(), cFresh, nil)
	if err != nil {
		t.Fatalf("buildRequest fresh: %v", err)
	}
	if msgContains(req.Messages, "OLD_INJ") || msgContains(req.Messages, "KEEP_INJ") {
		t.Fatal("从父节点重跑不应带旧 Turn 注入")
	}

	// Carry 分叉带走旧 assistant 节点（连同其中的注入分片）。
	cCarry, uCarry := mkConv()
	rev, err := cCarry.Revise(uCarry.ID, []conversation.Part{textPart("改问2")}, conversation.Carry)
	if err != nil {
		t.Fatalf("revise carry: %v", err)
	}
	found := false
	for _, m := range cCarry.Path() {
		if m.ID == rev.ID {
			continue
		}
		for _, p := range m.Content {
			if p.Kind == conversation.PartInject && p.Inject != nil && p.Inject.Source == "job:j1" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("Carry 后路径应带走旧 assistant 的注入分片: %v", roles(cCarry.Path()))
	}
}

func messageHasText(m port.PromptMessage, want string) bool {
	txt, _, _ := partsText(m.Content)
	return strings.Contains(txt, want)
}

func messageIndex(msgs []port.PromptMessage, fn func(port.PromptMessage) bool) int {
	for i, m := range msgs {
		if fn(m) {
			return i
		}
	}
	return -1
}

func msgContains(msgs []port.PromptMessage, want string) bool {
	return messageIndex(msgs, func(m port.PromptMessage) bool { return messageHasText(m, want) }) >= 0
}

func findPromptMessage(msgs []port.PromptMessage, want string) *port.PromptMessage {
	for i := range msgs {
		if messageHasText(msgs[i], want) {
			return &msgs[i]
		}
	}
	return nil
}
