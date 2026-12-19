package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ctxProbeRunner 记录工具执行上下文里能否拿到会话 ID（port）与会话对象（app 内部）。
type ctxProbeRunner struct {
	sid    conversation.ID
	sidOK  bool
	convOK bool
	specs  []tool.Spec
}

func (r *ctxProbeRunner) Specs(context.Context) ([]tool.Spec, error) { return r.specs, nil }

func (r *ctxProbeRunner) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	r.sid, r.sidOK = port.SessionIDFrom(ctx)
	_, r.convOK = conversationFrom(ctx)
	return tool.Result{CallID: call.ID, OK: true, Output: "ok"}, nil
}

// TestRunInjectsSessionContext 工具执行上下文带会话 ID（port）与会话对象（app 内部）。
func TestRunInjectsSessionContext(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		{steps: []scriptStep{{delta: port.Delta{ToolCalls: []port.ToolCallDelta{
			{Index: 0, ID: "c1", Name: "probe"},
		}}}}},
		textStream("done"),
	}}
	rec := &recorder{}
	probe := &ctxProbeRunner{}
	a := newAgent(t, llm, rec, Deps{Tools: probe}, Config{})
	c := newConv(t) // id = "conv"

	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !probe.sidOK || probe.sid != conversation.ID("conv") {
		t.Fatalf("SessionID = %q/%v, want conv", probe.sid, probe.sidOK)
	}
	if !probe.convOK {
		t.Fatal("会话对象未注入（context_compact 依赖）")
	}
}

// TestRunMemoryInjection 记忆挂载点返回的块原样注入首条 system：宿主只加段标题，
// 块内排版不动（D337）。白名单那类排版规则属于内置实现，测在 memoryfs。
func TestRunMemoryInjection(t *testing.T) {
	src := &fakeSource{text: "- memories.md: 用户偏好\n本会话要点：先给结论", detail: "index+session"}

	llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("ok")}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{Memory: src}, Config{})
	c := newConv(t)

	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	sys := llm.requests[0].Messages[0]
	if sys.Role != port.PromptSystem {
		t.Fatalf("首条 = %+v", sys)
	}
	var text strings.Builder
	for _, p := range sys.Content {
		text.WriteString(p.Text)
	}
	got := text.String()
	for _, want := range []string{"# Memory", "用户偏好", "本会话要点"} {
		if !strings.Contains(got, want) {
			t.Fatalf("system 缺 %q:\n%s", want, got)
		}
	}
	if src.gotID != c.ID {
		t.Fatalf("挂载点收到的会话 = %q, want %q", src.gotID, c.ID)
	}
	// 预算按窗口的四分之一封顶（默认窗口 256k → 64000），插件据此自己裁剪。
	if want := DefaultMaxContextTokens / 4; src.gotQuery.BudgetTokens != want {
		t.Fatalf("预算 = %d, want %d", src.gotQuery.BudgetTokens, want)
	}
	// 树内 persona/节点未被改写（注入只发生在装配副本）。
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// TestRunMemoryBudgetTruncates 软预算按窗口算出并硬截断：超预算时只留前缀，
// 段细目标出 truncated（D337 决策 6）。
func TestRunMemoryBudgetTruncates(t *testing.T) {
	src := &fakeSource{text: strings.Repeat("x", 40000), detail: "plugin:memplug"} // ≈10000 tokens

	llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("ok")}}
	rec := &recorder{}
	// 默认人格与尾部注入已占去约千 token，预算留出余量，避免测试撞到自动压缩阈值。
	a := newAgent(t, llm, rec, Deps{Memory: src}, Config{MaxContextTokens: 2400})
	c := newConv(t)

	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	if src.gotQuery.BudgetTokens <= 0 || src.gotQuery.BudgetTokens > 2400/4 {
		t.Fatalf("预算 = %d，应在 (0, 600]", src.gotQuery.BudgetTokens)
	}
	rep, ok := a.LastContextReport(context.Background())
	if !ok {
		t.Fatal("没有实发快照")
	}
	var memSec *ContextSection
	for i := range rep.Sections {
		if rep.Sections[i].Kind == labelMemory {
			memSec = &rep.Sections[i]
		}
	}
	if memSec == nil {
		t.Fatal("快照里没有记忆段")
	}
	if !strings.Contains(memSec.Detail, "truncated") {
		t.Fatalf("截断没记在段细目上：%q", memSec.Detail)
	}
	if n := estimateTokens(strings.TrimPrefix(memSec.Text, modeltext.MemoryHeading)); n > src.gotQuery.BudgetTokens {
		t.Fatalf("截断后仍 %d tokens > 预算 %d", n, src.gotQuery.BudgetTokens)
	}
}

// TestRunMemoryFailureSilent 记忆读取失败静默跳过，不阻断对话。
func TestRunMemoryFailureSilent(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("ok")}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{Memory: &brokenSource{}}, Config{})
	c := newConv(t)
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("记忆失败不应阻断: %v", err)
	}
	if len(llm.requests) != 1 {
		t.Fatalf("requests = %d", len(llm.requests))
	}
}

type brokenSource struct{}

func (brokenSource) Recall(context.Context, conversation.ID, port.MemoryQuery) (port.MemoryBlock, error) {
	return port.MemoryBlock{}, errors.New("disk broken")
}

// TestRunAutoCompact 触发阈值 → 先压缩（轨2）再生成：摘要入树、NoticeEvent、水位裁掉长文。
func TestRunAutoCompact(t *testing.T) {
	const autoSummary = "## Objective\n- 这是自动摘要"
	longText := strings.Repeat("长", 300) // CJK ≈200 tokens ≫ 阈值
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		textStream(autoSummary),
		textStream("最终回答"),
	}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{MaxContextTokens: 100, CompactThreshold: 0.7})
	c := conversation.New(conversation.ID("ac"), "ac")
	if _, err := c.Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: longText}}); err != nil {
		t.Fatal(err)
	}

	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(llm.requests) != 2 {
		t.Fatalf("requests = %d, want 2（压缩 + 生成）", len(llm.requests))
	}
	// 请求0 = 压缩指令。
	if txt := reqText(llm.requests[0]); !strings.Contains(txt, "## Objective") {
		t.Fatalf("req0 非压缩请求: %.100s", txt)
	}
	// 请求1 = 水位生效：含摘要、不含被压长文。
	txt1 := reqText(llm.requests[1])
	if !strings.Contains(txt1, "这是自动摘要") {
		t.Fatalf("req1 缺摘要: %.200s", txt1)
	}
	if strings.Contains(txt1, longText) {
		t.Fatal("req1 仍带被压缩长文（水位未生效）")
	}
	// 树：root,user,summary,assistant；摘要为 system 水位节点。
	path := c.Path()
	if len(path) != 4 || path[2].Role != conversation.RoleSystem || path[2].Content[0].Text != autoSummary {
		t.Fatalf("path roles = %+v", roles(path))
	}
	if path[3].Content[0].Text != "最终回答" {
		t.Fatalf("final = %+v", path[3])
	}
	if !hasNotice(rec.events, "自动压缩") {
		t.Fatalf("缺 NoticeEvent: %v", eventNames(rec.events))
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// TestRunAutoCompactFailureTrims 压缩失败 → 回退最旧裁剪 + 提示省略条数，Turn 照常。
func TestRunAutoCompactFailureTrims(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		{steps: []scriptStep{{err: errors.New("摘要服务挂了")}}}, // 压缩请求失败
		textStream("仍然回答"),
	}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{MaxContextTokens: 100, CompactThreshold: 0.7})
	c := conversation.New(conversation.ID("af"), "af")
	// 4 条中等消息 → 估算超阈值，裁剪有操作空间。
	for i := 0; i < 4; i++ {
		if _, err := c.Append(conversation.RoleUser,
			[]conversation.Part{{Kind: conversation.PartText, Text: strings.Repeat("问", 60)}}); err != nil {
			t.Fatal(err)
		}
	}

	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("压缩失败不应中断 Turn: %v", err)
	}
	if len(llm.requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(llm.requests))
	}
	// 树无摘要节点（压缩失败树无损）。
	for _, m := range c.Path() {
		if m.Role == conversation.RoleSystem && m.ID != conversation.MessageID(c.ID) {
			// 本树无 persona，出现 system 即摘要
			t.Fatalf("失败不应入摘要: %+v", m)
		}
	}
	// 请求1 被裁剪：消息数少于原树路径数。
	if len(llm.requests[1].Messages) >= len(c.Path()) {
		t.Fatalf("req1 未裁剪: %d msgs vs path %d", len(llm.requests[1].Messages), len(c.Path()))
	}
	if !hasNotice(rec.events, "自动压缩失败") {
		t.Fatalf("缺失败 NoticeEvent: %v", eventNames(rec.events))
	}
	if !hasNotice(rec.events, "已省略") {
		t.Fatalf("缺省略条数提示: %v", eventNames(rec.events))
	}
	if path := c.Path(); path[len(path)-1].Content[0].Text != "仍然回答" {
		t.Fatalf("final = %+v", path[len(path)-1])
	}
}

// TestRunAutoCompactOncePerRun 每次 Run 至多自动压缩一次（多轮工具循环不反复尝试）。
func TestRunAutoCompactOncePerRun(t *testing.T) {
	toolStep := func(id string) *scriptStream {
		return &scriptStream{steps: []scriptStep{{delta: port.Delta{ToolCalls: []port.ToolCallDelta{
			{Index: 0, ID: id, Name: "n"},
		}}}}}
	}
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		{steps: []scriptStep{{err: errors.New("压缩失败")}}}, // 第一次尝试失败
		toolStep("c1"),
		textStream("答案"),
	}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{Tools: &fakeRunner{}},
		Config{MaxContextTokens: 100, CompactThreshold: 0.7})
	c := conversation.New(conversation.ID("ao"), "ao")
	// 单条巨大消息：裁剪保底（至少留 1 条非 system）压不下估算 → 每轮都"够阈值"。
	if _, err := c.Append(conversation.RoleUser,
		[]conversation.Part{{Kind: conversation.PartText, Text: strings.Repeat("文", 2000)}}); err != nil {
		t.Fatal(err)
	}

	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	compactReqs := 0
	for _, req := range llm.requests {
		if strings.Contains(reqText(req), "summarize the conversation above") {
			compactReqs++
		}
	}
	if compactReqs != 1 {
		t.Fatalf("压缩请求 = %d, want 1（每次 Run 至多一次）", compactReqs)
	}
	if len(llm.requests) != 3 {
		t.Fatalf("requests = %d, want 3", len(llm.requests))
	}
}

// TestContextCompactToolRound 模型经 context_compact 触发压缩（轨3）：
// 摘要 mid-turn 入树（D95 先执行后提交：摘要挂在其父节点之下，声明调用的节点随后
// 以工具分片提交）、下一次装配水位生效（调用与结果同片成对回传，无失联形态）。
func TestContextCompactToolRound(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		{steps: []scriptStep{{delta: port.Delta{ToolCalls: []port.ToolCallDelta{
			{Index: 0, ID: "cc1", Name: "context_compact"},
		}}}}},
		textStream("## Objective\n- 自答摘要"),
		textStream("压缩后的回答"),
	}}
	rec := &recorder{}
	runner := &fakeRunner{specs: []tool.Spec{{Name: "context_compact"}}}
	a := newAgent(t, llm, rec, Deps{Tools: runner}, Config{})
	runner2 := &ctxlessRunner{inner: runner, a: a}
	// context_compact 工具要真正接到 agent：经 runner 注册表没有该工具——直接包一层。
	a.tools = &delegatingRunner{inner: runner2, extra: a.ContextCompactTool()}
	_ = runner2

	c := conversation.New(conversation.ID("ct"), "ct")
	if _, err := c.Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "长历史"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	path := c.Path()
	// root,user,summary,turn-node——一 Turn 一节点（D95）：摘要 mid-turn 入树，
	// Turn 节点挂摘要之下、工具分片与收场正文按到达序交错。
	if len(path) != 4 {
		t.Fatalf("path len = %d, want 4: %v", len(path), roles(path))
	}
	if path[2].Role != conversation.RoleSystem || path[2].Content[0].Text != "## Objective\n- 自答摘要" {
		t.Fatalf("summary = %+v", path[2])
	}
	turn := path[3]
	if turn.Role != conversation.RoleAssistant || turn.Parent != path[2].ID {
		t.Fatalf("turn node = %+v", turn)
	}
	res := toolPartOf(t, turn, 0)
	if res.Result == nil || !res.Result.OK || !strings.Contains(res.Result.Output, "compacted") {
		t.Fatalf("tool result = %+v", res.Result)
	}
	if len(turn.Content) != 2 || turn.Content[1].Text != "压缩后的回答" {
		t.Fatalf("turn content = %+v, want [tool, text 压缩后的回答]", turn.Content)
	}
	// 第三次请求：水位生效 + 调用/应答成对回传（D95，无失联内联形态）。
	last := llm.requests[2]
	txt := reqText(last)
	if !strings.Contains(txt, "自答摘要") {
		t.Fatalf("req2 缺摘要: %.200s", txt)
	}
	sawTool := false
	for _, m := range last.Messages {
		if m.Role == port.PromptTool && m.CallID == "cc1" {
			sawTool = true
		}
	}
	if !sawTool {
		t.Fatalf("req2 缺 tool 应答消息: %.300s", txt)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// delegatingRunner 把额外工具（context_compact）并进现有 runner 的注册表。
type delegatingRunner struct {
	inner port.ToolRunner
	extra port.Tool
}

func (r *delegatingRunner) Specs(ctx context.Context) ([]tool.Spec, error) {
	specs, err := r.inner.Specs(ctx)
	if err != nil {
		return nil, err
	}
	return append(specs, r.extra.Spec()), nil
}

func (r *delegatingRunner) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	if call.Name == r.extra.Spec().Name {
		return r.extra.Execute(ctx, call)
	}
	return r.inner.Execute(ctx, call)
}

// ctxlessRunner 占位（保留给未来注入场景）。
type ctxlessRunner struct {
	inner port.ToolRunner
	a     *Agent
}

func (r *ctxlessRunner) Specs(ctx context.Context) ([]tool.Spec, error) { return r.inner.Specs(ctx) }
func (r *ctxlessRunner) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	return r.inner.Execute(ctx, call)
}

// TestContextCompactToolDirect 直接调用：无会话上下文报 OK=false；无可压缩历史短路。
func TestContextCompactToolDirect(t *testing.T) {
	llm := &scriptLLM{t: t}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{})
	ct := a.ContextCompactTool()

	// 无上下文。
	res, err := ct.Execute(context.Background(), mustCall("cc"))
	if err != nil || res.OK || !strings.Contains(res.Err, "conversation context") {
		t.Fatalf("res=%+v err=%v", res, err)
	}

	// 无可压缩（仅 persona）。
	c := conversation.New(conversation.ID("p"), "p")
	commitNode(t, c, conversation.MessageID(c.ID), conversation.RoleSystem, "人格")
	res, err = ct.Execute(withConversation(context.Background(), c), mustCall("cc"))
	if err != nil || !res.OK || !strings.Contains(res.Output, "nothing to compact") {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(llm.requests) != 0 {
		t.Fatalf("短路不应花生成: %d", len(llm.requests))
	}
	if ct.Spec().Risk != tool.Safe {
		t.Fatalf("risk = %v", ct.Spec().Risk)
	}
}

// mustCall 构造一次无参工具调用。
func mustCall(name string) tool.Call {
	return tool.Call{ID: tool.CallID("t1"), Name: name, Args: json.RawMessage(`{}`)}
}

// TestUsageReport 用量汇总：估算（三级链）+ 树上实测累计。
func TestUsageReport(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{
		withUsage(textStream("答"), conversation.Usage{InputTokens: 100, OutputTokens: 20}),
	}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{})
	c := newConv(t)
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}

	rep, err := a.UsageReport(context.Background(), c)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if rep.SumIn != 100 || rep.SumOut != 20 || rep.Gen != 1 {
		t.Fatalf("sum = %+v", rep)
	}
	if rep.LastIn != 100 || rep.LastOut != 20 {
		t.Fatalf("last = %+v", rep)
	}
	if rep.Exact {
		t.Fatal("scriptLLM 无 TokenCounter 不应精确")
	}
	if rep.Estimate <= 0 || rep.Estimate > rep.MaxCtx {
		t.Fatalf("estimate = %d（max %d）", rep.Estimate, rep.MaxCtx)
	}
	thr := DefaultCompactThreshold // 经变量打破常量折叠（int(常量小数) 非法）
	wantCompactAt := int(thr*float64(DefaultMaxContextTokens) + 0.5)
	if rep.CompactAt != wantCompactAt {
		t.Fatalf("compactAt = %d, want %d（默认阈值×DefaultMaxContextTokens）", rep.CompactAt, wantCompactAt)
	}
	if rep.Ratio < calMin || rep.Ratio > calMax {
		t.Fatalf("ratio = %v, want clamp 内", rep.Ratio)
	}
}

// countingLLM 带 TokenCounter 的脚本 LLM（②覆盖③的接线验证）。
type countingLLM struct {
	*scriptLLM
	n int
}

func (l *countingLLM) CountTokens(context.Context, string) (int, error) { return l.n, nil }

// TestUsageReportExactCounter 适配器实现 TokenCounter → /usage 走精确计数②（D26 覆盖语义）。
func TestUsageReportExactCounter(t *testing.T) {
	script := &scriptLLM{t: t, streams: []*scriptStream{
		withUsage(textStream("答"), conversation.Usage{InputTokens: 50, OutputTokens: 5}),
	}}
	rec := &recorder{}
	llm := &countingLLM{scriptLLM: script, n: 777}
	a, err := New(Deps{LLM: llm, UI: rec, IDs: &seqIDs{}, Clock: fixedClock{testTime}}, Config{Model: "m"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	c := newConv(t) // root + user → 2 条消息
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("run: %v", err)
	}
	rep, err := a.UsageReport(context.Background(), c)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if !rep.Exact {
		t.Fatal("实现 TokenCounter 应走精确计数②")
	}
	// Run 后 path = root,user,assistant → 装配 4 条（system 兜底 + user + assistant + 档位行）。
	if want := 777 + 4*perMessageOverhead; rep.Estimate != want {
		t.Fatalf("estimate = %d, want %d（777 + 3×结构开销）", rep.Estimate, want)
	}
	if rep.SumIn != 50 || rep.SumOut != 5 {
		t.Fatalf("sum = %+v", rep)
	}
}

// reqText 拼接请求全部文本（断言用）。
func reqText(req port.GenerateRequest) string {
	var b strings.Builder
	for _, m := range req.Messages {
		for _, p := range m.Content {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
		for _, c := range m.ToolCalls {
			b.Write(c.Args)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// roles 提取角色序列（断言用）。
func roles(path []conversation.Message) []string {
	out := make([]string, len(path))
	for i, m := range path {
		out[i] = string(m.Role)
	}
	return out
}

// hasNotice 事件中是否含指定文本的通知。
func hasNotice(events []port.Event, sub string) bool {
	for _, ev := range events {
		if n, ok := ev.(port.NoticeEvent); ok && strings.Contains(n.Text, sub) {
			return true
		}
	}
	return false
}
