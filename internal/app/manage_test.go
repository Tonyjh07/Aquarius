package app

// manage_test.go 上下文管理三态的行为锁定：none 不碰请求也不碰树、truncate 只改本轮请求、
// compact 的自定义提示词整体生效。三态共用的原则是「开关只作用于之后加入的内容」。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// longConv 造一棵估算明显超上限的会话：4 条长 user + 1 条短 user。
func longConv(t *testing.T) *conversation.Conversation {
	t.Helper()
	c := newConv(t)
	for i := 0; i < 4; i++ {
		if _, err := c.Append(conversation.RoleUser,
			[]conversation.Part{{Kind: conversation.PartText, Text: strings.Repeat("问", 60)}}); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// TestManageNoneBlocks none 档到上限：不发请求、不产生空节点、用户这句话留在树里，
// 提示给出三条出口。Run 直接返哨兵；Session 层才把它吞成「正常结束」。
func TestManageNoneBlocks(t *testing.T) {
	llm := &scriptLLM{t: t} // 没有脚本：一旦 Generate 就会失败
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{
		MaxContextTokens: 100,
		Manage:           ManageConfig{Mode: ManageNone, Threshold: 0.7},
	})
	c := longConv(t)
	before := len(c.Path())

	err := a.Run(context.Background(), c)

	if !errors.Is(err, ErrContextBudgetBlocked) {
		t.Fatalf("err = %v, want ErrContextBudgetBlocked", err)
	}
	if len(llm.requests) != 0 {
		t.Fatalf("到上限还发了 %d 个请求", len(llm.requests))
	}
	if len(c.Path()) != before {
		t.Fatalf("树被改了: %d -> %d", before, len(c.Path()))
	}
	if !hasNotice(rec.events, "/context mode truncate") || !hasNotice(rec.events, "/compact") {
		t.Fatalf("阻断提示缺出口: %v", eventNames(rec.events))
	}
}

// TestManageNoneWarnOnce warn_at 先提示一次；同一档位周期里再撞也不重复。
func TestManageNoneWarnOnce(t *testing.T) {
	rec := &recorder{}
	a := newAgent(t, &scriptLLM{t: t, streams: []*scriptStream{textStream("回答")}}, rec,
		Deps{}, Config{MaxContextTokens: 10000, Manage: ManageConfig{Mode: ManageNone, WarnAt: 0.01}})
	c := newConv(t)
	if _, err := c.Append(conversation.RoleUser, []conversation.Part{
		{Kind: conversation.PartText, Text: strings.Repeat("问", 40)}}); err != nil {
		t.Fatal(err)
	}
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatalf("未到上限却中断: %v", err)
	}
	// 该档位这一轮只有 warn 会发通知；数量断言比「含某个词就算过」更严。
	count := 0
	for _, ev := range rec.events {
		if _, ok := ev.(port.NoticeEvent); ok {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("提前提示 %d 次，want 1（事件：%v）", count, eventNames(rec.events))
	}
}

// TestManageTruncateCuts truncate 档：达阈值就裁本轮请求，不生成摘要、不碰树，
// 且裁到 target_ratio 之下。
func TestManageTruncateCuts(t *testing.T) {
	llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("回答")}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{
		MaxContextTokens: 1000,
		// 小人格 + 低阈值/低目标：本用例测的是「达阈值就裁」，不是人格体积；默认人格
		// 带三档判据（MODE-1），在原来的 100 token 预算里连一条消息都放不下。
		Persona:    NewPersonaComposer(PromptSpec{Legacy: "p"}, RuntimeEnv{}, nil),
		ContextOff: ContextOff{Note: true}, // 常驻声明属前导 system，裁不掉；先关掉它
		Manage: ManageConfig{Mode: ManageTruncate, Strategy: TruncateOldest,
			Threshold: 0.1, TargetRatio: 0.1},
	})
	c := longConv(t)
	before := len(c.Path())
	systemBefore := 0
	for _, m := range c.Path() {
		if m.Role == conversation.RoleSystem {
			systemBefore++
		}
	}
	if err := a.Run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if len(llm.requests) != 1 || len(llm.requests[0].Messages) >= before {
		t.Fatalf("requests = %d, msgs = %d, path = %d", len(llm.requests), len(llm.requests[0].Messages), before)
	}
	// 正常回答会提交 assistant 节点；截断本身不该往树里塞摘要（那是 compact 轨的事）。
	systemAfter := 0
	for _, m := range c.Path() {
		if m.Role == conversation.RoleSystem {
			systemAfter++
		}
	}
	if systemAfter != systemBefore {
		t.Fatalf("truncate 入了摘要: %d -> %d", systemBefore, systemAfter)
	}
	if !hasNotice(rec.events, "已省略") {
		t.Fatalf("裁剪不可见: %v", eventNames(rec.events))
	}
	// 用户看到「已省略 N 条」还不够：模型那侧得知道历史不是从这开始，否则它会把
	// 「看不到」当成「没发生」。
	sys := llm.requests[0].Messages[0]
	last := sys.Content[len(sys.Content)-1].Text
	if !strings.Contains(last, "earlier messages are not shown") {
		t.Fatalf("模型没收到截断交代: %q", last)
	}
}

// TestRecentTurnFloor keep_recent_turns 保护最近 N 轮：floor 是第 N 条 user 的下标，
// trimWithFloor 只从它之前删，最近 N 轮整段保留。
func TestRecentTurnFloor(t *testing.T) {
	msg := func(role port.PromptRole, text string) port.PromptMessage {
		return port.PromptMessage{Role: role, Content: []port.PromptPart{{Kind: port.PromptText, Text: text}}}
	}
	msgs := []port.PromptMessage{
		msg(port.PromptSystem, "sys"), msg(port.PromptUser, "u1"), msg(port.PromptAssistant, "a1"),
		msg(port.PromptUser, "u2"), msg(port.PromptAssistant, "a2"),
		msg(port.PromptUser, "u3"), msg(port.PromptAssistant, "a3"),
	}
	if floor := recentTurnFloor(msgs, 2); floor != 3 {
		t.Fatalf("floor = %d, want 3", floor)
	}
	if floor := recentTurnFloor(msgs, 9); floor != len(msgs) {
		t.Fatalf("不足 N 轮时 floor = %d, want %d（全保护）", floor, len(msgs))
	}
	kept, omitted := newEstimator(nil).trimWithFloor(context.Background(), msgs, 1, 3)
	if omitted != 2 || len(kept) != 5 {
		t.Fatalf("kept = %d, omitted = %d, want 5 / 2", len(kept), omitted)
	}
	if kept[1].Content[0].Text != "u2" || kept[len(kept)-1].Content[0].Text != "a3" {
		t.Fatalf("最近两轮没保住: %+v", kept)
	}
}

// TestCompressToolOutputs tool_first 把超长结果再压一档，且不改调用方的原件。
func TestCompressToolOutputs(t *testing.T) {
	long := strings.Repeat("x", 100)
	msgs := []port.PromptMessage{
		{Role: port.PromptTool, Content: []port.PromptPart{{Kind: port.PromptText, Text: long}}},
		{Role: port.PromptUser, Content: []port.PromptPart{{Kind: port.PromptText, Text: "keep"}}},
	}
	got := compressToolOutputs(msgs, 10)
	text := got[0].Content[0].Text
	if !strings.Contains(text, modeltext.ToolClippedNote) || len([]rune(text)) > 10+len([]rune(modeltext.ToolClippedNote)) {
		t.Fatalf("压缩结果 = %q", text)
	}
	if msgs[0].Content[0].Text != long || got[1].Content[0].Text != "keep" {
		t.Fatal("改到了原件或非工具消息")
	}
}

// TestDropCompactTool none 档从工具面摘掉自助压缩，但不动别的工具；其他档照旧。
func TestDropCompactTool(t *testing.T) {
	specs := []tool.Spec{{Name: "read"}, {Name: "context_compact"}, {Name: "write"}}
	got := dropCompactTool(specs, ManageNone)
	if len(got) != 2 || got[0].Name != "read" || got[1].Name != "write" {
		t.Fatalf("none 工具面 = %+v", got)
	}
	if len(specs) != 3 {
		t.Fatal("改到了 runner 给的原件")
	}
	if got := dropCompactTool(specs, ManageCompact); len(got) != 3 {
		t.Fatalf("compact 工具面 = %+v", got)
	}
}

// TestCustomCompactPrompt 自定义提示词整体替换模板，并跳过小节校验：一次非空输出即成，
// 不重试；内置模板下同样的输出会重试，这条对照证明跳过真的发生了。
func TestCustomCompactPrompt(t *testing.T) {
	const custom = "CUSTOM: summarize briefly"
	llm := &scriptLLM{t: t, streams: []*scriptStream{textStream("no section headings here")}}
	rec := &recorder{}
	a := newAgent(t, llm, rec, Deps{}, Config{Manage: ManageConfig{Mode: ManageCompact, Prompt: custom}})
	if _, _, err := a.Compact(context.Background(), newConv(t)); err != nil {
		t.Fatal(err)
	}
	if len(llm.requests) != 1 {
		t.Fatalf("自定义模板重试了 %d 次，want 1", len(llm.requests))
	}
	if got := llm.requests[0].Messages[0].Content[0].Text; got != custom {
		t.Fatalf("提示词 = %q, want %q", got, custom)
	}
}

// TestContextModeSwitch /context mode 会话内切换档位：不写 config、词表外报错、切完立即生效。
func TestContextModeSwitch(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	s := &Session{agent: a}
	out, err := s.execContext(context.Background(), port.Command{Args: []string{"mode"}})
	if err != nil || !strings.Contains(out, ManageCompact) {
		t.Fatalf("当前档位 = %q, err = %v", out, err)
	}
	if _, err := s.execContext(context.Background(), port.Command{Args: []string{"mode", "none"}}); err != nil {
		t.Fatal(err)
	}
	if a.manageMode() != ManageNone {
		t.Fatalf("切换后 = %q", a.manageMode())
	}
	if _, err := s.execContext(context.Background(), port.Command{Args: []string{"mode", "bogus"}}); err == nil {
		t.Fatal("词外档位没报错")
	}
}

// TestContextManageLine /context 头部报出当前档位；none 档额外给预算行。
func TestContextManageLine(t *testing.T) {
	type rendered struct {
		text string
		rep  ContextReport
		at   int
	}
	render := func(mode string) rendered {
		a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{
			MaxContextTokens: 1000, Manage: ManageConfig{Mode: mode},
		})
		rep, err := a.ContextReport(context.Background(), newConv(t))
		if err != nil {
			t.Fatal(err)
		}
		return rendered{a.renderContextSummary(rep), rep, a.compactAtNow()}
	}
	none := render(ManageNone)
	for _, want := range []string{
		i18n.T("session.ctx.manage_none"),
		i18n.Tf("session.ctx.manage_budget", "est", none.rep.Total, "max", 1000, "warn", 850),
	} {
		if !strings.Contains(none.text, want) {
			t.Fatalf("none 档缺 %q:\n%s", want, none.text)
		}
	}
	compact := render(ManageCompact)
	if want := i18n.Tf("session.ctx.manage_compact", "at", compact.at); !strings.Contains(compact.text, want) {
		t.Fatalf("compact 档缺 %q:\n%s", want, compact.text)
	}
}

// TestAppendTruncateNote 截断交代的落点与边界：只附在首条 system 末尾、记一段标签，
// 没裁过或首条不是 system 时一个字都不动（请求体的「无变化」口径不能被它破坏）。
func TestAppendTruncateNote(t *testing.T) {
	req := func(role port.PromptRole) port.GenerateRequest {
		return port.GenerateRequest{Messages: []port.PromptMessage{
			{Role: role, Content: []port.PromptPart{{Kind: port.PromptText, Text: "persona"}}},
		}}
	}
	r := req(port.PromptSystem)
	marks := appendTruncateNote(&r, nil, 3)
	if len(r.Messages[0].Content) != 2 {
		t.Fatalf("交代没附上: %d 段", len(r.Messages[0].Content))
	}
	if got := r.Messages[0].Content[1].Text; !strings.Contains(got, "3 earlier messages") {
		t.Errorf("条数没写进去: %q", got)
	}
	if len(marks) != 1 || marks[0].Kind != labelTruncated || marks[0].Msg != 0 || marks[0].Part != 1 {
		t.Errorf("标签 = %+v", marks)
	}

	// 没裁过：不加段、不留标签。
	r = req(port.PromptSystem)
	if marks := appendTruncateNote(&r, nil, 0); len(marks) != 0 || len(r.Messages[0].Content) != 1 {
		t.Errorf("omitted=0 动了请求: marks=%d parts=%d", len(marks), len(r.Messages[0].Content))
	}
	// 首条不是 system：没有可附的位置，也不该新插一条消息（部分端点会拒）。
	r = req(port.PromptUser)
	if marks := appendTruncateNote(&r, nil, 5); len(marks) != 0 || len(r.Messages) != 1 {
		t.Errorf("下了非 system 首条: marks=%d msgs=%d", len(marks), len(r.Messages))
	}
}
