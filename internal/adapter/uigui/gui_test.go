package uigui

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// newHeadless 无窗口前端（§15.5：桥接层 headless 逻辑测试，无帧循环/无窗口）。
// 装假平台：测试不触真 Win32/真外壳，平台调用可经 fakeOf 记账断言。
func newHeadless(t *testing.T, opts Options) *UI {
	t.Helper()
	u := newUI(opts, false)
	u.plat = newFakePlat()
	t.Cleanup(func() { _ = u.Close() })
	return u
}

// testTheme 测试用主题实例（字体候选取自平台实现——与生产同源，保证 CJK 字面在
// 离屏渲染/几何测试里可用，不因平台层迁入而退回无 CJK 的 gofont）。
func testTheme() *material.Theme {
	plat := newPlatform(Options{}, true)
	return newTheme(plat.SystemFontCandidates(), plat.SymbolFontCandidates())
}

// drainSync 等待此前所有 post 应用进状态机（drain → close 提供 happens-before，
// 之后读 u.m 与帧循环无竞争）。
func drainSync(t *testing.T, u *UI) {
	t.Helper()
	done := make(chan struct{})
	if !u.post(drainMsg{done: done}) {
		t.Fatal("事件循环已退出")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("drain 超时：事件循环未推进")
	}
}

// ctx5 带超时的上下文（防桥接 bug 把测试挂死）。
func ctx5(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// TestEmitAndSayApplied Emit/Say 从外部 goroutine 投递 → 状态机可见
// （流式草稿、committed 定稿替换、纯文本行）。
func TestEmitAndSayApplied(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	ctx := context.Background()

	if err := u.Emit(ctx, port.DeltaEvent{Delta: port.Delta{Text: "流式中"}}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if err := u.Emit(ctx, port.CommittedEvent{Message: conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "最终答案"}},
	}}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	u.Say("启动提示")
	drainSync(t, u)

	if u.m.Draft.Len() != 0 || u.m.Drafting {
		t.Fatalf("committed 后草稿应清: %q", u.m.Draft.String())
	}
	if len(u.m.blocks) != 2 {
		t.Fatalf("blocks = %+v, want 定稿 + plain", u.m.blocks)
	}
	if u.m.blocks[0].kind != blockAssistant || !strings.Contains(u.m.blocks[0].text, "最终答案") {
		t.Fatalf("blocks[0] = %+v", u.m.blocks[0])
	}
	if u.m.blocks[1].kind != blockPlain || !strings.Contains(u.m.blocks[1].text, "启动提示") {
		t.Fatalf("blocks[1] = %+v", u.m.blocks[1])
	}
}

// TestSayEmptyIgnored 空文本不入转写（与 uitui 同规则）。
func TestSayEmptyIgnored(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	u.Say("")
	drainSync(t, u)
	if len(u.m.blocks) != 0 {
		t.Fatalf("blocks = %+v, want 空", u.m.blocks)
	}
}

// TestNextDrainsQueuedInputBeforeEOF 排队输入必须先于 EOF 交付——EOF 是 close
// 广播（粘滞+同时可见），旧一次性标记会被随机 select 吞掉（uitui 审查修复同款）；
// 此后 Next 持续返回 EOF。
func TestNextDrainsQueuedInputBeforeEOF(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	u.post(inputMsg{text: "第一行"})
	u.post(inputMsg{text: "/quit"})
	u.post(eofMsg{})
	drainSync(t, u)

	ctx, cancel := ctx5(t)
	defer cancel()
	in, err := u.Next(ctx)
	if err != nil || in.Text != "第一行" {
		t.Fatalf("first = %+v, %v, want 第一行", in, err)
	}
	in, err = u.Next(ctx)
	if err != nil || in.Command == nil || in.Command.Name != "quit" {
		t.Fatalf("second = %+v, %v, want /quit", in, err)
	}
	for i := 0; i < 3; i++ {
		if _, err := u.Next(ctx); !errors.Is(err, io.EOF) {
			t.Fatalf("第 %d 次 Next = %v, want 持续 EOF", i+3, err)
		}
	}
}

// TestNextSurfacesError eofMsg 携带的底层错误原样上抛（不静默当 EOF 掩盖故障）。
func TestNextSurfacesError(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	boom := errors.New("读取输入故障")
	u.post(eofMsg{err: boom})
	drainSync(t, u)

	ctx, cancel := ctx5(t)
	defer cancel()
	if _, err := u.Next(ctx); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want 扫描错误原样上抛", err)
	}
}

// TestConfirmRejectsOnEOF 输入流结束时确认不得永久挂起——返回拒绝（对齐 repl
// "不替用户做破坏性决定"），并同步收尾确认态；随后 Next 仍见 EOF。
func TestConfirmRejectsOnEOF(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	u.post(eofMsg{})
	drainSync(t, u)

	ctx, cancel := ctx5(t)
	defer cancel()
	ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "危险操作？"})
	if err != nil || ans.Allow {
		t.Fatalf("confirm = %v, %v, want (false, nil)", ans, err)
	}
	drainSync(t, u) // confirmResultMsg 收尾已应用
	if u.m.confirm != nil {
		t.Fatal("EOF 应答后确认态应收尾")
	}
	if _, err := u.Next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("Next = %v, want EOF", err)
	}
}

// TestConfirmDrainsQueuedAnswer 排队输入在确认打开前已入队——Confirm 必须把排队输入
// 当应答取走（否则与已关闭的 eofCh 同时就绪时随机选中会把 y 误拒），后续行保留给 Next。
func TestConfirmDrainsQueuedAnswer(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	u.post(inputMsg{text: "y"})
	u.post(inputMsg{text: "/quit"})
	drainSync(t, u)

	ctx, cancel := ctx5(t)
	defer cancel()
	ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "确认删除？"})
	if err != nil || !ans.Allow {
		t.Fatalf("confirm = %v, %v, want 排队输入 y 作答为真", ans, err)
	}
	drainSync(t, u)
	if u.m.confirm != nil {
		t.Fatal("确认态应收尾")
	}
	in, err := u.Next(ctx)
	if err != nil || in.Command == nil || in.Command.Name != "quit" {
		t.Fatalf("next = %+v, %v, want /quit", in, err)
	}
}

// TestConfirmDoesNotEatCommands 确认等待期间从输入通道取到的命令不是应答（D330）：
// 既不能当成「拒绝」送回 runner，也不能丢——转存后由 Next 交回主循环，顺序不乱。
func TestConfirmDoesNotEatCommands(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	ctx, cancel := ctx5(t)
	defer cancel()

	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "允许执行？"})
		resCh <- result{ans, err}
	}()
	time.Sleep(100 * time.Millisecond) // 等 Confirm 进入等待（与 TestConfirmFromModelReply 同法）
	drainSync(t, u)

	u.inCh <- port.UserInput{Command: &port.Command{Name: "permission", Args: []string{"full-access"}}}
	time.Sleep(50 * time.Millisecond) // 给 Confirm 取走这一行的机会
	select {
	case r := <-resCh:
		t.Fatalf("命令被当成应答: %+v, %v", r.ans, r.err)
	default:
	}

	u.post(confirmResultMsg{ans: port.ConfirmAnswer{Allow: true}})
	drainSync(t, u)
	r := <-resCh
	if r.err != nil || !r.ans.Allow {
		t.Fatalf("confirm = %v, %v, want (true, nil)", r.ans, r.err)
	}

	in, err := u.Next(ctx)
	if err != nil || in.Command == nil || in.Command.Name != "permission" {
		t.Fatalf("next = %+v, %v, want 被挡下的 /permission", in, err)
	}
}

// TestConfirmFromModelReply 模型侧应答（输入栏允许/拒绝按钮 → replyConfirm 经
// 事件循环应用）是 Confirm 的主路径。
func TestConfirmFromModelReply(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	ctx, cancel := ctx5(t)
	defer cancel()

	type result struct {
		ans port.ConfirmAnswer
		err error
	}
	resCh := make(chan result, 1)
	go func() {
		ans, err := u.Confirm(ctx, port.ConfirmRequest{Prompt: "允许执行？"})
		resCh <- result{ans, err}
	}()
	// Confirm 构造后立即投递 confirmMsg：墙钟余量 + 屏障（FIFO——屏障处理到即代表
	// 此前投递全部应用），保证应答不越过确认请求。
	time.Sleep(100 * time.Millisecond)
	drainSync(t, u)
	u.post(confirmResultMsg{ans: port.ConfirmAnswer{Allow: true}}) // 按钮同路：事件循环上应用 replyConfirm
	drainSync(t, u)

	r := <-resCh
	if r.err != nil || !r.ans.Allow {
		t.Fatalf("confirm = %v, %v, want (true, nil)", r.ans, r.err)
	}
	if u.m.confirm != nil {
		t.Fatal("应答后确认态应清除")
	}
	if !strings.Contains(allText(u.m), "允许执行？ → "+i18n.T("ui.common.allow")) {
		t.Fatalf("缺应答记录: %q", allText(u.m))
	}
}

// TestInterruptGenerating 生成中标志驱动停止键（§15.2）：SetInterrupt 非空 = 一轮
// Turn 进行中；nil 收轮；interruptNow 触发取消。
func TestInterruptGenerating(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	if u.generating.Load() {
		t.Fatal("初始不应为生成中")
	}
	var n int
	u.SetInterrupt(func() { n++ })
	if !u.generating.Load() {
		t.Fatal("SetInterrupt 后应为生成中")
	}
	u.interruptNow()
	if n != 1 {
		t.Fatalf("interruptNow 次数 = %d, want 1", n)
	}
	u.SetInterrupt(nil)
	if u.generating.Load() {
		t.Fatal("SetInterrupt(nil) 后应停止生成中")
	}
	u.interruptNow()
	if n != 1 {
		t.Fatalf("无轮进行时 interruptNow 应 no-op, n = %d", n)
	}
}

// TestCloseIdempotentAndPostSafe Close 幂等；循环退出后的 post 静默丢弃不阻塞。
func TestCloseIdempotentAndPostSafe(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})
	u.Say("在循环退出前")
	if err := u.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := u.Close(); err != nil {
		t.Fatalf("二次 Close: %v", err)
	}
	// 循环已退出：post 走 done 分支返回 false，不阻塞。
	done := make(chan struct{})
	go func() {
		u.Say("循环退出后")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("循环退出后 post 阻塞")
	}
}

// TestStatusTextPhase 状态行（§15.1）：仅生成时显示，思考阶段显示"思考中"。
// 本测试不向 inbox 投递消息，u.m 无并发写者（t.Cleanup 的 drain 不触碰状态机字段）。
func TestStatusTextPhase(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{
		Status: func() Status { return Status{Model: "m", Level: "strict"} },
	})
	if got := u.statusText(); got != "" {
		t.Fatalf("非生成态 statusText = %q, want 空", got)
	}
	u.SetInterrupt(func() {})
	u.m.Think.WriteString("想")
	if got := u.statusText(); got != i18n.T("ui.state.thinking")+" · m · strict" {
		t.Fatalf("思考阶段 statusText = %q", got)
	}
	u.m.Think.Reset()
	if got := u.statusText(); got != i18n.T("ui.state.generating")+" · m · strict" {
		t.Fatalf("生成阶段 statusText = %q", got)
	}
}

// TestStatusTextUnattended D185 规则五：无人值守开启时状态行常驻标记（空闲也显示），
// 生成态并列在最后；关闭后回到原状。理由：用户回来只看到一串「已拒绝」会当成 bug。
func TestStatusTextUnattended(t *testing.T) {
	t.Parallel()
	on := true
	u := newHeadless(t, Options{
		Status: func() Status { return Status{Model: "m", Level: "strict", Unattended: on} },
	})
	if got := u.statusText(); got != i18n.T("ui.state.unattended_deny") {
		t.Fatalf("空闲态应常驻无人值守标记: %q", got)
	}
	// 生成态：模型/权限之后追加标记（不顶掉阶段词）。
	u.generating.Store(true)
	if got := u.statusText(); got != i18n.T("ui.state.generating")+" · m · strict · "+i18n.T("ui.state.unattended") {
		t.Fatalf("生成态 statusText = %q", got)
	}
	u.generating.Store(false)
	// 编辑态：标记在前，编辑提示仍在（否则提交前看不到修订方式）。
	u.m.editTarget = "m1"
	if got := u.statusText(); got != i18n.Tf("ui.state.unattended_hint", "hint", i18n.T("ui.state.edit_hint")) {
		t.Fatalf("编辑态 statusText = %q", got)
	}
	u.m.editTarget = ""
	on = false
	if got := u.statusText(); got != "" {
		t.Fatalf("关闭后 statusText = %q, want 空", got)
	}
}

// TestExpandMsgs 呼出/互切消息（§15.1）：showExpand 展开并置焦点入栏；
// toggleExpand 互切、展开时置焦点。drainSync 提供 happens-before 后读取无竞争。
func TestExpandMsgs(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{})

	u.collapsed = true
	u.post(showExpandMsg{})
	drainSync(t, u)
	if u.collapsed || !u.focusPending {
		t.Fatalf("showExpand 后 collapsed=%v focusPending=%v, want false/true",
			u.collapsed, u.focusPending)
	}

	u.focusPending = false
	u.post(toggleExpandMsg{})
	drainSync(t, u)
	if !u.collapsed || u.focusPending {
		t.Fatalf("展开态 toggle 后 collapsed=%v focusPending=%v, want true/false",
			u.collapsed, u.focusPending)
	}

	u.post(toggleExpandMsg{})
	drainSync(t, u)
	if u.collapsed || !u.focusPending {
		t.Fatalf("收起态 toggle 后 collapsed=%v focusPending=%v, want false/true",
			u.collapsed, u.focusPending)
	}
}

// skipNoGL 离屏渲染失败时区分「这台机器拿不到 GL 上下文」与「渲染真出错」：
// 前者跳过。headless 服务器、WSL、远程桌面都常有这种情况——EGL 初始化看起来成功，
// 第一次 MakeCurrent 才报错，所以不能只检查 NewWindow 的返回值。
func skipNoGL(t *testing.T, err error) {
	t.Helper()
	if isNoGLError(err) {
		t.Skipf("离屏渲染不可用（无 GPU/软件后端）: %v", err)
	}
}

// isNoGLError GL 上下文类错误（eglMakeCurrent error 0x3008 是 WSL 上最常见的一种）。
func isNoGLError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, key := range []string{"egl", "glx", "wgl", "dri3", "no available context", "not initialized"} {
		if strings.Contains(s, key) {
			return true
		}
	}
	return false
}
