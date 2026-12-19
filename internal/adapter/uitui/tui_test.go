package uitui

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Tonyjh07/Aquarius/internal/adapter/inhistory"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// newTestModel 无事件循环的模型 + 最小 UI（不经 Program，直接驱动消息）。
func newTestModel(t *testing.T) (*model, *UI) {
	t.Helper()
	u := &UI{
		inCh:  make(chan port.UserInput, inputCap),
		eofCh: make(chan struct{}, 1),
		opts:  Options{History: 50},
	}
	return newModel(u), u
}

// TestSubmitInputAndParse 提交入转写 + 输入投递解析（文本/斜杠命令/空行忽略）+ 历史。
func TestSubmitInputAndParse(t *testing.T) {
	m, u := newTestModel(t)

	m.submit("你好")
	if len(m.blocks) != 1 || m.blocks[0].kind != blockUser {
		t.Fatalf("blocks = %+v, want 1 个 user 块", m.blocks)
	}
	select {
	case in := <-u.inCh:
		if in.Text != "你好" || in.Command != nil {
			t.Fatalf("in = %+v", in)
		}
	default:
		t.Fatal("输入未投递给 Next")
	}

	m.submit("/help extra")
	in := <-u.inCh
	if in.Command == nil || in.Command.Name != "help" || len(in.Command.Args) != 1 || in.Command.Args[0] != "extra" {
		t.Fatalf("command = %+v", in.Command)
	}

	before := len(m.blocks)
	m.submit("   ") // 空行：不入块不投递
	if len(m.blocks) != before {
		t.Fatalf("空行不应入块: %+v", m.blocks[before:])
	}
	select {
	case <-u.inCh:
		t.Fatal("空行不应投递")
	default:
	}
	if len(m.history) != 2 {
		t.Fatalf("history = %v, want 2 条", m.history)
	}
}

// TestHistoryKeys 上下键翻历史（首末边界与清空）。
func TestHistoryKeys(t *testing.T) {
	m, _ := newTestModel(t)
	m.submit("one")
	m.submit("two")

	m.key(tea.KeyMsg{Type: tea.KeyUp})
	if string(m.input) != "two" {
		t.Fatalf("input = %q, want two", m.input)
	}
	m.key(tea.KeyMsg{Type: tea.KeyUp})
	if string(m.input) != "one" {
		t.Fatalf("input = %q, want one", m.input)
	}
	m.key(tea.KeyMsg{Type: tea.KeyDown})
	if string(m.input) != "two" {
		t.Fatalf("input = %q, want two", m.input)
	}
	m.key(tea.KeyMsg{Type: tea.KeyDown})
	if len(m.input) != 0 {
		t.Fatalf("input = %q, want 清空", m.input)
	}
}

// TestConfirmFlow 确认对话：提示入转写、应答缓冲提交、y/yes 语义与拒答记录。
func TestConfirmFlow(t *testing.T) {
	m, _ := newTestModel(t)
	reply := make(chan port.ConfirmAnswer, 1)
	m.Update(confirmMsg{prompt: "确认删除？", reply: reply})
	if m.confirm == nil {
		t.Fatal("确认态未设置")
	}
	if got := m.View(); !strings.Contains(got, "确认删除？ [y/N]") {
		t.Fatalf("View 缺确认提示: %q", got)
	}

	// 输入应答进 answer 缓冲（不是输入框），回车提交。
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if len(m.input) != 0 || string(m.confirm.answer) != "y" {
		t.Fatalf("input=%q answer=%q", m.input, m.confirm.answer)
	}
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	select {
	case ans := <-reply:
		if !ans.Allow {
			t.Fatal("y 应为同意")
		}
	default:
		t.Fatal("应答应已投递")
	}
	if m.confirm != nil {
		t.Fatal("应答后确认态应清除")
	}
	if got := m.View(); !strings.Contains(got, "确认删除？ → true") {
		t.Fatalf("转写缺应答记录: %q", got)
	}

	// 拒答：非 y/yes 一律 false（与 repl 语义一致）。
	reply2 := make(chan port.ConfirmAnswer, 1)
	m.Update(confirmMsg{prompt: "再来？", reply: reply2})
	m.key(tea.KeyMsg{Type: tea.KeyEnter}) // 空应答
	select {
	case ans := <-reply2:
		if ans.Allow {
			t.Fatal("空应答应为拒绝")
		}
	default:
		t.Fatal("应答应已投递")
	}
}

// TestConfirmInterruptCtrlC Ctrl+C：调用中断回调 + 拒答 + 清输入（TUI 无 SIGINT，须桥接）。
func TestConfirmInterruptCtrlC(t *testing.T) {
	m, u := newTestModel(t)
	var interrupted bool
	u.SetInterrupt(func() { interrupted = true })

	reply := make(chan port.ConfirmAnswer, 1)
	m.Update(confirmMsg{prompt: "p", reply: reply})
	m.input = []rune("typed")
	m.key(tea.KeyMsg{Type: tea.KeyCtrlC})

	if !interrupted {
		t.Fatal("Ctrl+C 应触发中断回调")
	}
	select {
	case ans := <-reply:
		if ans.Allow {
			t.Fatal("中断应拒答")
		}
	default:
		t.Fatal("拒答应已投递")
	}
	if len(m.input) != 0 || m.confirm != nil {
		t.Fatalf("input=%q confirm=%v, want 清空", m.input, m.confirm)
	}
}

// TestCtrlDEof 空输入 Ctrl+D → Next 收到 io.EOF（等价输入流结束）。
func TestCtrlDEof(t *testing.T) {
	m, u := newTestModel(t)
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	m.key(tea.KeyMsg{Type: tea.KeyCtrlD})
	select {
	case <-u.eofCh:
		t.Fatal("非空输入的 Ctrl+D 不应触发 EOF")
	default:
	}
	m.input = nil
	m.key(tea.KeyMsg{Type: tea.KeyCtrlD})
	if _, err := u.Next(context.Background()); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v, want io.EOF", err)
	}
}

// TestNextDrainsQueuedInputBeforeEOF 审查修复：EOF 是 close 广播（粘滞+同时可见），
// 排队输入必须先于 EOF 交付——旧实现的一次性 channel 标记会被随机 select 吞掉，
// 此后 Next 永久阻塞。
func TestNextDrainsQueuedInputBeforeEOF(t *testing.T) {
	m, u := newTestModel(t)
	m.submit("第一行")
	m.submit("/quit")
	u.signalEOF(nil) // 事件循环已在处理完输入行后广播

	in, err := u.Next(context.Background())
	if err != nil || in.Text != "第一行" {
		t.Fatalf("first = %+v, %v, want 第一行", in, err)
	}
	in, err = u.Next(context.Background())
	if err != nil || in.Command == nil || in.Command.Name != "quit" {
		t.Fatalf("second = %+v, %v, want /quit", in, err)
	}
	// EOF 粘滞：之后每次 Next 都返回 EOF（不再阻塞）。
	for i := 0; i < 3; i++ {
		if _, err := u.Next(context.Background()); !errors.Is(err, io.EOF) {
			t.Fatalf("第 %d 次 Next = %v, want 持续 EOF", i+3, err)
		}
	}
}

// TestNextSurfacesScanError 审查修复：pump 扫描错误（超长行等）随 eofMsg 上抛，
// 不再静默当 EOF（否则 TUI 以退出码 0 掩盖输入故障）。
func TestNextSurfacesScanError(t *testing.T) {
	_, u := newTestModel(t)
	boom := errors.New("读取输入故障")
	u.signalEOF(boom)
	if _, err := u.Next(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want 扫描错误原样上抛", err)
	}
}

// TestConfirmRejectsOnEOF 审查修复：输入流结束时确认对话不得永久挂起——
// 对齐 repl"不替用户做破坏性决定"语义，返回拒绝。
func TestConfirmRejectsOnEOF(t *testing.T) {
	u := New(Options{In: strings.NewReader(""), Out: io.Discard})
	defer func() { _ = u.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "危险操作？"})
	if err != nil || ans.Allow {
		t.Fatalf("confirm = %v, %v, want (false, nil)", ans, err)
	}
	// EOF 标志保留：随后 Next 仍见 EOF。
	if _, err := u.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("Next = %v, want EOF", err)
	}
}

// TestConfirmDrainsQueuedAnswer 审查修复：管道输入在对话框打开前就已全部入队——
// Confirm 必须把排队行作为应答取走（否则与已关闭的 eofCh 同时就绪时 select 随机
// 选中 EOF、把 y 误拒），并保留后续行给 Next。
func TestConfirmDrainsQueuedAnswer(t *testing.T) {
	u := New(Options{In: strings.NewReader("y\n/quit\n"), Out: io.Discard})
	defer func() { _ = u.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "确认删除？"})
	if err != nil || !ans.Allow {
		t.Fatalf("confirm = %v, %v, want 排队输入 y 作答为真", ans, err)
	}
	// 后续行仍可被 Next 取到（未被确认吞掉）。
	in, err := u.Next(ctx)
	if err != nil || in.Command == nil || in.Command.Name != "quit" {
		t.Fatalf("next = %+v, %v, want /quit", in, err)
	}
}

// TestPumpMultiLineThenEOF 端到端：管道多行输入全部交付后稳定返回 EOF
// （B-M1 复现——旧实现第一或第二次 Next 就可能把 EOF 吞掉直接退出，跳过整轮对话）。
func TestPumpMultiLineThenEOF(t *testing.T) {
	u := New(Options{In: strings.NewReader("第一行\n/quit\n"), Out: io.Discard})
	defer func() { _ = u.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	in, err := u.Next(ctx)
	if err != nil || in.Text != "第一行" {
		t.Fatalf("first = %+v, %v", in, err)
	}
	in, err = u.Next(ctx)
	if err != nil || in.Command == nil || in.Command.Name != "quit" {
		t.Fatalf("second = %+v, %v", in, err)
	}
	if _, err := u.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("third = %v, want EOF", err)
	}
	if _, err := u.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("fourth = %v, want EOF（粘滞）", err)
	}
}

// TestPumpScanErrorPropagates 扫描错误端到端：首行正常交付，随后错误上抛。
func TestPumpScanErrorPropagates(t *testing.T) {
	boom := errors.New("scanner 故障")
	in := io.MultiReader(strings.NewReader("line\n"), iotest.ErrReader(boom))
	u := New(Options{In: in, Out: io.Discard})
	defer func() { _ = u.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	got, err := u.Next(ctx)
	if err != nil || got.Text != "line" {
		t.Fatalf("first = %+v, %v", got, err)
	}
	if _, err := u.Next(ctx); err == nil || !strings.Contains(err.Error(), "scanner 故障") {
		t.Fatalf("second = %v, want 扫描错误上抛", err)
	}
}

// TestEventsAndCommit 事件流：流式草稿 → committed 定稿（glamour/原文）、
// 工具/通知/错误行、用量在节点累计（Delta 用量不重复计）。
func TestEventsAndCommit(t *testing.T) {
	m, _ := newTestModel(t)

	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "流式中"}})
	if !strings.Contains(m.View(), "流式中") {
		t.Fatal("View 缺流式草稿")
	}
	m.commit(conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "## 标题\n\n正文 **加粗**"}},
		Usage:   conversation.Usage{InputTokens: 10, OutputTokens: 5},
	})
	got := m.View()
	for _, want := range []string{"标题", "正文"} {
		if !strings.Contains(got, want) {
			t.Fatalf("committed 块缺 %q: %q", want, got)
		}
	}
	if m.Usage.InputTokens != 10 || m.Usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", m.Usage)
	}
	// Delta 里的用量分片不再重复累计（节点是权威）。
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Usage: &conversation.Usage{InputTokens: 99}}})
	if m.Usage.InputTokens != 10 {
		t.Fatalf("usage 双重累计: %+v", m.Usage)
	}
	// 草稿已定稿清空。
	if m.Draft.Len() != 0 {
		t.Fatalf("草稿未清: %q", m.Draft.String())
	}

	m.handleEvent(port.ToolCallEvent{Call: tool.Call{Name: "file_read", Args: []byte(`{"path":"a.txt"}`)}})
	m.handleEvent(port.ToolResultEvent{Result: tool.Result{OK: true, Output: "内容"}})
	m.handleEvent(port.NoticeEvent{Text: "提示行", Attention: true})
	m.handleEvent(port.ErrorEvent{Err: errors.New("boom")})
	m.commit(conversation.Message{
		Role:    conversation.RoleSystem,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "压缩摘要"}},
	})
	got = m.View()
	for _, want := range []string{"[tool] file_read", "[tool ok]", "[notice] 提示行", "error: boom", "压缩摘要"} {
		if !strings.Contains(got, want) {
			t.Fatalf("View 缺 %q: %q", want, got)
		}
	}
}

// TestClearEvent D75：/switch、/new 的清屏——blocks/草稿/思维链/用量归零、滚回跟随，
// View 不再含旧内容；之后的 HistoryEvent 从空白重新铺开。
func TestClearEvent(t *testing.T) {
	m, _ := newTestModel(t)
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleUser,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "旧会话的内容"}},
	}})
	m.handleEvent(port.NoticeEvent{Text: "旧提示"})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "未完成草稿"}})
	m.Usage = conversation.Usage{InputTokens: 7, OutputTokens: 3}
	m.scroll = 5
	if len(m.blocks) == 0 {
		t.Fatal("前置：应已有转写块")
	}

	m.handleEvent(port.ClearEvent{})
	if len(m.blocks) != 0 {
		t.Fatalf("清屏后 blocks = %d, want 0", len(m.blocks))
	}
	if m.Draft.Len() != 0 || m.Drafting || m.Think.Len() != 0 {
		t.Fatalf("草稿/思维链未清: draft=%q think=%q", m.Draft.String(), m.Think.String())
	}
	if m.Usage.InputTokens != 0 || m.Usage.OutputTokens != 0 {
		t.Fatalf("用量未清: %+v", m.Usage)
	}
	if m.scroll != 0 {
		t.Fatalf("scroll = %d, want 0（回到跟随）", m.scroll)
	}
	if got := m.View(); strings.Contains(got, "旧会话的内容") || strings.Contains(got, "旧提示") {
		t.Fatalf("View 仍含旧内容: %q", got)
	}
}

// TestHistoryReplay D40/§7.4：历史节点按角色定稿渲染——user 行、assistant 工具调用行
// 与正文、tool 结果行、system 摘要块；空文本的取消给 [cancelled] 标记（与 commit 同规则）；
// 回放只展示不累计用量。
func TestHistoryReplay(t *testing.T) {
	m, _ := newTestModel(t)

	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleUser,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "你好"}},
	}})
	// D95：工具分片随 assistant 节点回放——正文先行，调用/结果行随后（与实时一致）。
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "## 结论\n最终答案"},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
				CallID: "c", Name: "echo", Args: []byte(`{"m":"x"}`),
				Result: &tool.Result{CallID: "c", OK: true, Output: "pong"},
			}},
		},
	}})
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleSystem,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "压缩摘要"}},
	}})
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeCancelled,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "半截话"}},
	}})
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeCancelled,
	}})

	wantKinds := []blockKind{blockUser, blockAssistant, blockTool, blockTool,
		blockSystem, blockAssistant, blockAssistant}
	if len(m.blocks) != len(wantKinds) {
		t.Fatalf("blocks = %d, want %d", len(m.blocks), len(wantKinds))
	}
	for i, want := range wantKinds {
		if m.blocks[i].kind != want {
			t.Fatalf("blocks[%d].kind = %d, want %d", i, m.blocks[i].kind, want)
		}
	}
	for i, want := range []string{
		"你好",
		"最终答案",
		"[tool] echo",
		"[tool ok] pong",
		"压缩摘要",
		"[cancelled]",
		"[cancelled]",
	} {
		if !strings.Contains(m.blocks[i].text, want) {
			t.Fatalf("blocks[%d].text = %q, 缺 %q", i, m.blocks[i].text, want)
		}
	}
	if m.Usage.InputTokens != 0 || m.Usage.OutputTokens != 0 {
		t.Fatalf("回放不应累计用量: %+v", m.Usage)
	}
	if got := m.View(); !strings.Contains(got, "压缩摘要") {
		t.Fatalf("View 缺回放内容: %q", got)
	}
}

// TestHistoryReplayInject 注入节点回放（D166）：独立块种，头部来源经友好化表、
// 末尾记实际触发状态；不落 user 提示符。
func TestHistoryReplayInject(t *testing.T) {
	m, _ := newTestModel(t)
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleInject,
		Source:  "job:j1",
		Trigger: true,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "任务完成"}},
	}})
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleInject,
		Source:  "tool:think",
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "工具上下文"}},
	}})
	if len(m.blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(m.blocks))
	}
	for i, want := range []string{
		i18n.Tf("tui.status.inject", "source", port.InjectSourceLabel("job:j1"), "state", i18n.T("tui.state.fired")),
		i18n.Tf("tui.status.inject", "source", port.InjectSourceLabel("tool:think"), "state", i18n.T("tui.state.idle")),
	} {
		if m.blocks[i].kind != blockInject || !strings.Contains(m.blocks[i].text, want) {
			t.Fatalf("blocks[%d] = %+v, 缺 %q", i, m.blocks[i], want)
		}
		if strings.Contains(m.blocks[i].text, "> ") {
			t.Fatalf("注入块不应带用户提示符: %q", m.blocks[i].text)
		}
	}
}

// TestHistoryReplayInjectPart 轮内注入分片（INJECT）按节点 Part 序回放为只读注入块：
// 头部只写来源、不带触发状态；实时注入事件同渲染。
func TestHistoryReplayInjectPart(t *testing.T) {
	m, _ := newTestModel(t)
	part := conversation.InjectPart{
		Source: "tool:think", Trust: conversation.TrustHost,
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "轮内上下文"}},
	}
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role: conversation.RoleAssistant, Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "前"},
			{Kind: conversation.PartInject, Inject: &part},
			{Kind: conversation.PartText, Text: "后"},
		},
	}})
	if len(m.blocks) != 3 || m.blocks[0].kind != blockAssistant ||
		m.blocks[1].kind != blockInject || m.blocks[2].kind != blockAssistant {
		t.Fatalf("blocks = %+v，want 正文/注入/正文三段", m.blocks)
	}
	header := i18n.Tf("tui.status.inject_part", "source", port.InjectSourceLabel("tool:think"))
	if !strings.Contains(m.blocks[1].text, header) || !strings.Contains(m.blocks[1].text, "轮内上下文") {
		t.Fatalf("注入块 = %q，缺头部或正文", m.blocks[1].text)
	}
	if strings.Contains(m.blocks[1].text, i18n.T("tui.state.fired")) ||
		strings.Contains(m.blocks[1].text, i18n.T("tui.state.idle")) {
		t.Fatalf("轮内注入块不应写触发状态: %q", m.blocks[1].text)
	}
	m.handleEvent(port.InjectPartEvent{Part: part})
	if len(m.blocks) != 4 || m.blocks[3].kind != blockInject || !strings.Contains(m.blocks[3].text, "轮内上下文") {
		t.Fatalf("实时注入事件未落块: %+v", m.blocks)
	}
}

// TestHistoryReplayThinking D42：回放规则恒含思考——思考分片渲染为独立暗块、不并入正文；
// 实时流场景下"思考分片 → 节点提交（Content 带思考）"恰好落一个暗块，不重复渲染。
func TestHistoryReplayThinking(t *testing.T) {
	parts := []conversation.Part{
		{Kind: conversation.PartThinking, Text: "先想一想"},
		{Kind: conversation.PartText, Text: "答案"},
	}

	m, _ := newTestModel(t)
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone, Content: parts,
	}})
	if len(m.blocks) != 2 {
		t.Fatalf("blocks = %d, want 2（思考块 + 正文块）", len(m.blocks))
	}
	if m.blocks[0].kind != blockThinking || !strings.Contains(m.blocks[0].text, "[thinking] 先想一想") {
		t.Fatalf("blocks[0] = %d %q, want 思考暗块", m.blocks[0].kind, m.blocks[0].text)
	}
	if m.blocks[1].kind != blockAssistant || !strings.Contains(m.blocks[1].text, "答案") {
		t.Fatalf("blocks[1] = %d %q, want 正文块", m.blocks[1].kind, m.blocks[1].text)
	}
	if strings.Contains(m.blocks[1].text, "先想一想") {
		t.Fatalf("思考并入正文: %q", m.blocks[1].text)
	}

	// 实时流：思考 delta 已由 flushThink 落块，提交节点的思考分片不重复渲染。
	live, _ := newTestModel(t)
	live.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "先想一想", Reasoning: true}})
	live.handleEvent(port.CommittedEvent{Message: conversation.Message{
		Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone, Content: parts,
	}})
	thinking := 0
	for _, b := range live.blocks {
		if b.kind == blockThinking {
			thinking++
		}
	}
	if thinking != 1 {
		t.Fatalf("实时流思考块 = %d, want 恰好 1（提交不重复渲染）", thinking)
	}
	if len(live.blocks) != 2 || !strings.Contains(live.blocks[1].text, "答案") {
		t.Fatalf("live blocks = %d, want 思考块 + 正文块: %+v", len(live.blocks), live.blocks)
	}
}

// TestScrollWindow PgUp/PgDn 滚动转写窗口（尾随跟随与上限收敛）。
func TestScrollWindow(t *testing.T) {
	m, _ := newTestModel(t)
	m.height = 6 // avail = 6-2-1 = 3… blocks 5 行时可滚
	for _, s := range []string{"L1", "L2", "L3", "L4", "L5"} {
		m.add(blockPlain, s)
	}
	m.key(tea.KeyMsg{Type: tea.KeyPgUp})
	m.key(tea.KeyMsg{Type: tea.KeyPgUp})
	if m.scroll == 0 {
		t.Fatal("PgUp 应产生滚动")
	}
	view := m.View()
	if strings.Contains(view, "L5") {
		t.Fatalf("滚回后窗口不应含尾行: %q", view)
	}
	for i := 0; i < 10; i++ {
		m.key(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	if m.scroll != 0 {
		t.Fatalf("PgDn 应回到尾随: %d", m.scroll)
	}
	if !strings.Contains(m.View(), "L5") {
		t.Fatalf("尾随窗口应含尾行: %q", m.View())
	}
}

// TestStatusLine 状态行：模型/权限（回调现取）+ 用量累计 + 提示。
func TestStatusLine(t *testing.T) {
	m, u := newTestModel(t)
	u.opts.Status = func() Status { return Status{Model: "gpt-x", Level: "strict"} }
	m.Usage = conversation.Usage{InputTokens: 7, OutputTokens: 3}
	line := m.statusLine()
	for _, want := range []string{
		i18n.Tf("tui.status.model", "model", "gpt-x"),
		i18n.Tf("tui.status.permission", "level", "strict"),
		"↑7 ↓3", "Ctrl+C",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("status 缺 %q: %q", want, line)
		}
	}
}

// TestSubmitOverflowMarksNotExecuted 审查修复：缓冲满时明确标注"未执行"
// （旧行为先入转写再静默丢弃，制造"已执行"错觉）；缓冲吸收后恢复。
func TestSubmitOverflowMarksNotExecuted(t *testing.T) {
	m, u := newTestModel(t)
	for i := 0; i < inputCap; i++ {
		m.submit("x")
	}
	m.submit("丢弃这行")
	got := m.View()
	if !strings.Contains(got, "丢弃这行") {
		t.Fatalf("View 缺输入行: %q", got)
	}
	if !strings.Contains(got, i18n.T("tui.notice.buffer_full")) {
		t.Fatalf("View 缺未执行标注: %q", got)
	}
	// 消费一行后恢复。
	<-u.inCh
	before := strings.Count(m.View(), i18n.T("tui.notice.buffer_full"))
	m.submit("恢复这行")
	if strings.Count(m.View(), i18n.T("tui.notice.buffer_full")) != before {
		t.Fatal("恢复后不应再标注未执行")
	}
}

// TestConfirmAnswerEditing 审查修复：确认态的退格/Ctrl+U 编辑应答缓冲
// （旧实现误改输入框），应答缓冲同受上限约束。
func TestConfirmAnswerEditing(t *testing.T) {
	m, _ := newTestModel(t)
	m.Update(confirmMsg{prompt: "p", reply: make(chan port.ConfirmAnswer, 1)})
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("yes")})
	m.key(tea.KeyMsg{Type: tea.KeyBackspace})
	if string(m.confirm.answer) != "ye" {
		t.Fatalf("answer = %q, want ye（退格作用于应答缓冲）", m.confirm.answer)
	}
	if len(m.input) != 0 {
		t.Fatalf("input = %q, want 不受影响", m.input)
	}
	m.key(tea.KeyMsg{Type: tea.KeyCtrlU})
	if len(m.confirm.answer) != 0 {
		t.Fatalf("answer = %q, want Ctrl+U 清空应答", m.confirm.answer)
	}
	// 超长粘贴截断在上限内。
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(strings.Repeat("z", inputRuneCap+100))})
	if len(m.confirm.answer) > inputRuneCap {
		t.Fatalf("answer len = %d, want <= %d", len(m.confirm.answer), inputRuneCap)
	}
}

// TestReasoningFlow D34：思维链实时可见 → 正文/提交到达落暗块 → 不进正文草稿；
// 状态行在 effort 非空时标注（think off 由装配根回空）。
func TestReasoningFlow(t *testing.T) {
	m, _ := newTestModel(t)

	// 流中：实时可见。
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "先想一想", Reasoning: true}})
	got := m.View()
	if !strings.Contains(got, "[thinking]") || !strings.Contains(got, "先想一想") {
		t.Fatalf("思维链流中不可见: %q", got)
	}
	if m.Draft.Len() != 0 {
		t.Fatalf("思维链不应进正文草稿: %q", m.Draft.String())
	}

	// 正文到达：落暗块 + 草稿继续。
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "答案"}})
	if m.Think.Len() != 0 {
		t.Fatal("正文到达应把思维链落块")
	}
	got = m.View()
	for _, want := range []string{"[thinking] 先想一想", "答案"} {
		if !strings.Contains(got, want) {
			t.Fatalf("View 缺 %q: %q", want, got)
		}
	}

	// 提交后暗块仍在且不重复（D42：节点 Content 已带思考，实时落块渲染过一次，
	// commit 的正文渲染不再重复输出思考）。
	m.commit(conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{
			{Kind: conversation.PartThinking, Text: "先想一想"},
			{Kind: conversation.PartText, Text: "答案"},
		},
	})
	got = m.View()
	for _, want := range []string{"[thinking] 先想一想", "答案"} {
		if !strings.Contains(got, want) {
			t.Fatalf("提交后 View 缺 %q: %q", want, got)
		}
	}
	thinkingBlocks := 0
	for _, b := range m.blocks {
		if b.kind == blockThinking {
			thinkingBlocks++
		}
	}
	if thinkingBlocks != 1 {
		t.Fatalf("思考块 = %d, want 恰好 1（提交不重复渲染）", thinkingBlocks)
	}

	// 状态行 effort 标注。
	m.u.opts.Status = func() Status { return Status{Model: "m", Level: "strict", Effort: "high"} }
	if line := m.statusLine(); !strings.Contains(line, i18n.Tf("tui.status.effort", "effort", "high")) {
		t.Fatalf("status = %q, want effort high", line)
	}
	m.u.opts.Status = func() Status { return Status{Model: "m", Level: "strict"} }
	if line := m.statusLine(); strings.Contains(line, "high") {
		t.Fatalf("effort 为空不应标注: %q", line)
	}
	// D185：无人值守标记常驻（与权限档并列）。
	m.u.opts.Status = func() Status { return Status{Model: "m", Level: "strict", Unattended: true} }
	if line := m.statusLine(); !strings.Contains(line, i18n.T("tui.status.unattended")) {
		t.Fatalf("status = %q, want 无人值守", line)
	}
	m.u.opts.Status = func() Status { return Status{Model: "m", Level: "strict"} }
	if line := m.statusLine(); strings.Contains(line, i18n.T("tui.status.unattended")) {
		t.Fatalf("关闭后不应标注: %q", line)
	}
}

// TestSanitizeControlStripsSequences 终端注入面：CSI、OSC（BEL 与 ST 收尾）、
// 两字符转义、截断序列、裸尾 ESC、C0/C1/DEL 全部剥除；\n\t 保留。
func TestSanitizeControlStripsSequences(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"a\x1b[31mb", "ab"},
		{"a\x1b]0;title\x07b", "ab"},
		{"a\x1b]0;title\x1b\\b", "ab"},
		{"a\x1bMb", "ab"},
		{"a\x07b\x7fb\x85c", "abbc"}, // 夹缝字符剥除；0x85 非法 UTF-8 → RuneError 同样剔除
		{"ab", "ab"},                // 合法 UTF-8 编码的 C1（U+0085）同样剔除
		{"行1\n行2\t制表", "行1\n行2\t制表"},
		{"截断\x1b[3", "截断"},
		{"尾部\x1b", "尾部"},
	}
	for _, tc := range cases {
		if got := sanitizeControl(tc.in); got != tc.want {
			t.Errorf("sanitizeControl(% x) = % x, want % x（%q → %q）", []byte(tc.in), []byte(got), []byte(tc.want), tc.in, got)
		}
	}
}

// TestTranscriptStripsControlSequences 转写各入口统一消毒（§9）：
// notice/错误行、流式草稿、工具预览、committed 内容都不得把注入序列带进终端。
func TestTranscriptStripsControlSequences(t *testing.T) {
	m, _ := newTestModel(t)
	m.handleEvent(port.NoticeEvent{Text: "注意\x1b[2J清屏"})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "流式\x07"}})
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{Name: "t", Args: []byte(`{"a":"b\x1b]52;c;?\x07"}`)}})
	got := m.View() // 流式草稿仍在（未提交）
	for _, bad := range []string{"\x1b", "\x07"} {
		if strings.Contains(got, bad) {
			t.Fatalf("View 泄漏控制序列 %q: %q", bad, got)
		}
	}
	for _, want := range []string{"注意", "清屏", "流式"} {
		if !strings.Contains(got, want) {
			t.Fatalf("View 缺 %q: %q", want, got)
		}
	}

	// committed 内容（glamour 未装配时回退原文，仍须已消毒）。
	m.commit(conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "正文\x1b[1m加粗"}},
	})
	got = m.View()
	if strings.Contains(got, "\x1b[1m") || !strings.Contains(got, "正文加粗") {
		t.Fatalf("committed 内容消毒异常: %q", got)
	}
}

// TestCommitEmptyCancelledShowsMarker 审查修复：首个 token 前取消的空内容节点
// 显示 [cancelled]（旧实现什么都不显示）；done 的空节点不入块。
func TestCommitEmptyCancelledShowsMarker(t *testing.T) {
	m, _ := newTestModel(t)
	m.commit(conversation.Message{Role: conversation.RoleAssistant, Outcome: conversation.OutcomeCancelled})
	if !strings.Contains(m.View(), "[cancelled]") {
		t.Fatalf("View 缺 [cancelled]: %q", m.View())
	}
	before := len(m.blocks)
	m.commit(conversation.Message{Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone})
	if len(m.blocks) != before {
		t.Fatalf("done 空节点不应入块: %d → %d", before, len(m.blocks))
	}
}

// TestCommitSystemUsageAccumulated 审查修复：system 节点（/compact 摘要）的用量
// 计入状态行——旧实现只累计 assistant，压缩开销从状态行消失。
func TestCommitSystemUsageAccumulated(t *testing.T) {
	m, _ := newTestModel(t)
	m.commit(conversation.Message{
		Role:  conversation.RoleSystem,
		Usage: conversation.Usage{InputTokens: 100, OutputTokens: 50},
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "压缩摘要"},
		},
	})
	if m.Usage.InputTokens != 100 || m.Usage.OutputTokens != 50 {
		t.Fatalf("usage = %+v, want {100 50}", m.Usage)
	}
	if !strings.Contains(m.statusLine(), "↑100 ↓50") {
		t.Fatalf("status = %q", m.statusLine())
	}
}

// TestRenderMDFallback 无渲染器时原文回退。
func TestRenderMDFallback(t *testing.T) {
	m, _ := newTestModel(t)
	if got := m.renderMD("**x**"); got != "**x**" {
		t.Fatalf("renderMD = %q", got)
	}
}

// TestHistoryLoadedFromStore TUI 与 GUI 看同一份写入磁盘历史（inhistory）：启动时载入，
// 提交时追加——两份前端不各记各的。
func TestHistoryLoadedFromStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input_history.jsonl")
	store := inhistory.Open(path)
	store.Push("typed in the other front end")

	u := &UI{opts: Options{History: 50, HistoryStore: store}}
	m := newModel(u)
	if len(m.history) != 1 || m.history[0] != "typed in the other front end" {
		t.Fatalf("history = %v, want the persisted entry", m.history)
	}

	m.pushHistory("typed here")
	if got := inhistory.Open(path).Lines(); len(got) != 2 || got[1] != "typed here" {
		t.Fatalf("persisted history = %v", got)
	}
}

// fakeViews 行式界面的面板来源：一棵固定的小树。
type fakeViews struct{ err error }

func (f fakeViews) Views() []port.UIViewInfo {
	return []port.UIViewInfo{{Plugin: "memory", ID: "tree", Title: "记忆树"}}
}

func (f fakeViews) Render(_ context.Context, plugin, viewID string) (port.UINode, error) {
	if f.err != nil {
		return port.UINode{}, f.err
	}
	return port.UINode{Children: []port.UINode{
		{Kind: port.UIKV, Items: []string{"活动记忆", "2"}},
		{Kind: port.UITable, Columns: []string{"层", "标题"}, Rows: [][]string{{"1", "部署脚本"}}},
		{Kind: port.UIButtons, Actions: []port.UIAction{{ID: "scan", Label: "立即扫描"}}},
	}}, nil
}

func (f fakeViews) Act(context.Context, port.UIViewAction) (port.UINode, error) {
	return port.UINode{Kind: port.UIText, Text: "acted"}, nil
}

// 行式界面没有次窗：面板就地渲染成文本，并明说只读（面板里的按钮在 TUI 按不了）。
func TestOpenViewEventRendersPlain(t *testing.T) {
	m, u := newTestModel(t)
	u.opts.Views = fakeViews{}
	m.width = 80

	m.handleEvent(port.OpenViewEvent{Plugin: "memory", ViewID: "tree"})

	var body string
	for _, b := range m.blocks {
		if b.kind == blockPlain {
			body += b.text
		}
	}
	for _, want := range []string{"活动记忆", "部署脚本", "[1] 立即扫描"} {
		if !strings.Contains(body, want) {
			t.Errorf("面板文本缺 %q：%s", want, body)
		}
	}
	last := m.blocks[len(m.blocks)-1]
	if last.kind != blockNotice || last.text != i18n.T("tui.view.readonly") {
		t.Errorf("应有一条只读提示：%+v", last)
	}
}

// 取帧失败要当成错误行显示，不能静默空白。
func TestOpenViewEventError(t *testing.T) {
	m, u := newTestModel(t)
	u.opts.Views = fakeViews{err: errors.New("plugin is gone")}

	m.handleEvent(port.OpenViewEvent{Plugin: "memory", ViewID: "tree"})
	if len(m.blocks) != 1 || m.blocks[0].kind != blockError || !strings.Contains(m.blocks[0].text, "plugin is gone") {
		t.Fatalf("应落一条错误行：%+v", m.blocks)
	}
}

// 没有面板面（repl / 未注入）时静默忽略，不能让一条事件把界面搞崩。
func TestOpenViewEventNoSource(t *testing.T) {
	m, _ := newTestModel(t)
	m.handleEvent(port.OpenViewEvent{Plugin: "memory", ViewID: "tree"})
	if len(m.blocks) != 0 {
		t.Fatalf("没有面板面时应忽略：%+v", m.blocks)
	}
}

// D267：提示按 Attention 分流——改变本轮上下文预期的占警示位（[notice] 前缀），
// 操作回执按普通行呈现（信息不丢，不冒充警示）。
func TestNoticeAttentionRouting(t *testing.T) {
	m, _ := newTestModel(t)
	m.handleEvent(port.NoticeEvent{Text: "attention line", Attention: true})
	m.handleEvent(port.NoticeEvent{Text: "receipt line"})
	notices, plains := 0, 0
	for _, b := range m.blocks {
		switch b.kind {
		case blockNotice:
			notices++
			if !strings.Contains(b.text, "attention line") {
				t.Fatalf("notice 块 = %q", b.text)
			}
		case blockPlain:
			plains++
			if !strings.Contains(b.text, "receipt line") || strings.Contains(b.text, "[notice]") {
				t.Fatalf("回执块 = %q", b.text)
			}
		}
	}
	if notices != 1 || plains != 1 {
		t.Fatalf("notices=%d plains=%d, want 各 1", notices, plains)
	}
}

// D310：服务端读链接的增量经共用状态机转成提示行（正文不进客户端）。
func TestServerReadNotice(t *testing.T) {
	m, _ := newTestModel(t)
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "开头"}})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Server: &port.ServerBlock{URL: "https://x/a"}}})
	got := m.View()
	if !strings.Contains(got, i18n.Tf("ui.notice.server_read", "url", "https://x/a")) {
		t.Fatalf("View 缺服务端读提示: %q", got)
	}
	if strings.Contains(m.Draft.String(), "https") {
		t.Fatalf("服务端增量不应进正文草稿: %q", m.Draft.String())
	}
}
