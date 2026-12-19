package uigui

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// newTestModel 无事件循环的模型 + 最小 UI（不经帧循环，直接驱动状态机）。
func newTestModel(t *testing.T) (*model, *UI) {
	t.Helper()
	u := &UI{plat: newFakePlat(),
		inCh:  make(chan port.UserInput, inputCap),
		eofCh: make(chan struct{}),
		// D332：headless 没有帧循环推动画，揭示直接落定——内容类用例按「动画已结束」
		// 断言；动画本身的用例自己清掉这个标记（见 motion_test.go）。
		motionInstant: true,
	}
	return newModel(u), u
}

// allText 拼接全部可见文本（定稿块 + 流式草稿 + 实时思考），供注入面断言。
// 命令折叠条（D265）的正文在条目里，一并纳入——命令折叠条虽然默认折着，文本仍是「可见文本」
// 的一部分（消毒与合并断言不该因为换了个容器就漏掉）。
func allText(m *model) string {
	var b strings.Builder
	for _, blk := range m.blocks {
		b.WriteString(blk.text)
		b.WriteByte('\n')
		for _, e := range blk.cmds {
			b.WriteString(e.cmd)
			b.WriteByte('\n')
			b.WriteString(e.out)
			b.WriteString(e.err)
			b.WriteByte('\n')
		}
		for _, e := range blk.confirms { // 权限确认折叠条：问句一行、作答接在同一行
			b.WriteString(e.q)
			if e.a != "" {
				b.WriteString(" → ")
				b.WriteString(e.a)
			}
			b.WriteByte('\n')
		}
		if c := blk.chip; c != nil { // D67：chip 的参数/问答/结果一并纳入消毒与合并断言
			b.WriteString(c.name)
			b.WriteByte('\n')
			b.WriteString(c.args)
			b.WriteByte('\n')
			b.WriteString(c.confirmQ)
			b.WriteByte('\n')
			b.WriteString(c.confirmA)
			b.WriteByte('\n')
			b.WriteString(c.result)
			b.WriteByte('\n')
		}
	}
	b.WriteString(m.Think.String())
	b.WriteByte('\n')
	b.WriteString(m.Draft.String())
	return b.String()
}

// TestSubmitInputAndParse 提交入转写 + 输入投递解析（文本/斜杠命令/空行忽略）。
// GUI MVP 无输入历史（§15.2 未列），上下键历史留后续。
func TestSubmitInputAndParse(t *testing.T) {
	t.Parallel()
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
}

// TestSubmitOverflowMarksNotExecuted 缓冲满时明确标注"未执行"（不制造"已执行"
// 错觉，uitui 审查修复同款）；缓冲吸收后恢复。
func TestSubmitOverflowMarksNotExecuted(t *testing.T) {
	t.Parallel()
	m, u := newTestModel(t)
	for i := 0; i < inputCap; i++ {
		m.submit("x")
	}
	m.submit("丢弃这行")
	got := allText(m)
	if !strings.Contains(got, "丢弃这行") {
		t.Fatalf("缺输入行: %q", got)
	}
	if !strings.Contains(got, i18n.T("ui.state.buf_full_line")) {
		t.Fatalf("缺未执行标注: %q", got)
	}
	<-u.inCh // 消费一行后恢复
	before := strings.Count(allText(m), i18n.T("ui.state.buf_full_line"))
	m.submit("恢复这行")
	if strings.Count(allText(m), i18n.T("ui.state.buf_full_line")) != before {
		t.Fatal("恢复后不应再标注未执行")
	}
}

// TestConfirmReasonEcho D86：拒绝原因回显进 chip confirmA 与 plain 行（消毒同问句）。
func TestConfirmReasonEcho(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{ID: "c1", Name: "term_exec"}})
	reply := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Tool: "term_exec", Prompt: "允许执行 term_exec？参数: {}"}, reply)
	if m.confirmChip < 0 {
		t.Fatal("工具确认应并入 chip")
	}
	m.replyConfirm(port.ConfirmAnswer{Reason: "路径越界[2J了"})
	if got := m.blocks[0].chip.confirmA; got != i18n.Tf("ui.confirm.deny_with_reason", "reason", "路径越界了") {
		t.Fatalf("confirmA = %q, want 拒绝：路径越界了（CSI 序列整段吞除）", got)
	}

	// 非 chip 确认（/rm 类）：plain 行回显带原因。
	reply2 := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Prompt: "确认删除 n4？"}, reply2)
	m.replyConfirm(port.ConfirmAnswer{Reason: "留错了"})
	if !strings.Contains(allText(m), "确认删除 n4？ → "+i18n.Tf("ui.confirm.deny_with_reason", "reason", "留错了")) {
		t.Fatalf("缺回显: %q", allText(m))
	}

	// 干拒与允许文案不变。
	reply3 := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Prompt: "再来？"}, reply3)
	m.replyConfirm(port.ConfirmAnswer{})
	if !strings.Contains(allText(m), "再来？ → "+i18n.T("ui.common.deny")) {
		t.Fatalf("干拒回显缺失: %q", allText(m))
	}
}

// TestConfirmQueueKeepsBothAnswers 并行工具调用会同时举手要权限：后来的确认必须排队，
// 不能顶掉前一条——顶掉的后果是前一条的 Confirm 永远等不到应答，那一轮卡死，
// 界面上只剩「待确认」的 chip 而没有可点的钮。
func TestConfirmQueueKeepsBothAnswers(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	r1 := make(chan port.ConfirmAnswer, 1)
	r2 := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Tool: "term_exec", Prompt: "first?"}, r1)
	m.startConfirm(port.ConfirmRequest{Tool: "term_exec", Prompt: "second?"}, r2)

	if got := m.confirm.prompt; got != "first?" {
		t.Fatalf("前台确认 = %q, want 先来的先问", got)
	}
	if len(m.confirmQueue) != 1 {
		t.Fatalf("队列长度 = %d, want 1", len(m.confirmQueue))
	}

	m.replyConfirm(port.ConfirmAnswer{Allow: true})
	if ans := <-r1; !ans.Allow {
		t.Fatalf("第一条应答 = %+v", ans)
	}
	if m.confirm == nil || m.confirm.prompt != "second?" {
		t.Fatalf("第一条答完应接上第二条，实际 %+v", m.confirm)
	}
	if len(m.confirmQueue) != 0 {
		t.Fatalf("队列未清空: %d", len(m.confirmQueue))
	}

	m.replyConfirm(port.ConfirmAnswer{})
	if ans := <-r2; ans.Allow {
		t.Fatalf("第二条应答 = %+v", ans)
	}
	if m.confirm != nil {
		t.Fatal("两条都答完不该还挂着确认态")
	}
}

// fakeLevelSwitcher 权限档热路径替身（D331）：只记下被要求切到哪一档。
type fakeLevelSwitcher struct {
	levels []string
	err    error
}

func (f *fakeLevelSwitcher) SetLevel(level string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.levels = append(f.levels, level)
	return "switched to " + level, nil
}

// TestSubmitPermissionDuringTurnGoesHot 运行中的改档走热路径（D331）：投命令会排在通道里
// 等本轮结束，那时按旧档判定的调用早就答完或被拒了。确认态下同样走热路径，且不当应答。
func TestSubmitPermissionDuringTurnGoesHot(t *testing.T) {
	t.Parallel()
	m, u := newTestModel(t)
	sw := &fakeLevelSwitcher{}
	u.opts.Perms = sw
	u.generating.Store(true)

	m.submit("/permission full-access")
	if len(sw.levels) != 1 || sw.levels[0] != "full-access" {
		t.Fatalf("热路径调用 = %v, want [full-access]", sw.levels)
	}
	select {
	case in := <-u.inCh:
		t.Fatalf("热路径不该再投命令通道: %+v", in)
	default:
	}

	// 确认态：改档既不答掉确认，也不进命令通道。
	reply := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Tool: "term_exec", Prompt: "run?"}, reply)
	m.submit("/permission strict")
	if len(sw.levels) != 2 || sw.levels[1] != "strict" {
		t.Fatalf("确认态热路径调用 = %v", sw.levels)
	}
	if m.confirm == nil {
		t.Fatal("改档不是应答，确认态应留着")
	}
	select {
	case in := <-u.inCh:
		t.Fatalf("确认态热路径同样不该投命令通道: %+v", in)
	default:
	}
}

// TestSubmitCommandDuringConfirmIsNotAnswer 确认态下键入的斜杠命令不是应答（D330）：
// 原先把任何一行都按 y/N 判，`/permission full-access` 会变成「拒绝」送回 runner，
// 用户以为调了档，模型收到的是拒绝，命令也没投递出去。
func TestSubmitCommandDuringConfirmIsNotAnswer(t *testing.T) {
	t.Parallel()
	m, u := newTestModel(t)
	reply := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Tool: "term_exec", Prompt: "run?"}, reply)

	m.submit("/permission full-access")
	if m.confirm == nil {
		t.Fatal("命令不该关掉确认态")
	}
	select {
	case ans := <-reply:
		t.Fatalf("命令被当成应答: %+v", ans)
	default:
	}
	select {
	case in := <-u.inCh:
		if in.Command == nil || in.Command.Name != "permission" {
			t.Fatalf("投递的输入 = %+v, want /permission 命令", in)
		}
	default:
		t.Fatal("确认态下的命令应照常投递（等待期间由 Confirm 转存）")
	}

	// 纯文本仍按应答处理（y/N 语义不变）。
	m.submit("y")
	if m.confirm != nil {
		t.Fatal("y 应答后确认态应收尾")
	}
	if ans := <-reply; !ans.Allow {
		t.Fatalf("y 应答 = %+v, want 允许", ans)
	}
}

// TestConfirmQueueLineKeepsFullText 无 chip 承载的问句（脚本内并行调用 / 命令确认）在
// 转写里压平空白、保留全文：展开的确认条按宽度折行，截掉后半句等于没让人看完要批准什么。
func TestConfirmQueueLineKeepsFullText(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	long := "run term_exec? args:\n{\"command\":\"wmic cpu get Name\n" + strings.Repeat("x", 400) + "\"} tail-marker"
	m.startConfirm(port.ConfirmRequest{Tool: "term_exec", Prompt: long}, make(chan port.ConfirmAnswer, 1))

	if m.confirmChip != -1 {
		t.Fatalf("没有对应 chip 时应落确认折叠条，实际 chip = %d", m.confirmChip)
	}
	var line string
	for _, b := range m.blocks {
		if b.kind == blockConfirm && len(b.confirms) > 0 {
			line = b.confirms[0].q
		}
	}
	if strings.Contains(line, "\n") {
		t.Fatalf("转写行应压平换行: %q", line)
	}
	if !strings.Contains(line, "tail-marker") || len([]rune(line)) < 420 {
		t.Fatalf("转写行被截断：%d rune，tail=%v", len([]rune(line)), strings.Contains(line, "tail-marker"))
	}
	if want := strings.Join(strings.Fields(long), " "); line != want {
		t.Fatalf("转写行 = %q, want 全文压平 %q", line, want)
	}
	if m.confirm.prompt != long {
		t.Fatal("完整问句应原样留在确认态里（跨窗弹窗要用）")
	}
	// 应答写回同一项：问句一项 + 应答另起一行，等于同一次确认在转写里出现两遍。
	m.replyConfirm(port.ConfirmAnswer{Allow: true})
	blocks, entries := 0, 0
	for _, b := range m.blocks {
		if b.kind == blockConfirm {
			blocks++
			entries += len(b.confirms)
		}
	}
	if blocks != 1 || entries != 1 {
		t.Fatalf("一次确认应只占一条一项，实际 %d 条 %d 项", blocks, entries)
	}
}

// TestConfirmStripFoldsConsecutivePrompts 连续多次确认（并行调用逐个问）合成一条：
// 收起态一行报数与成败，展开态逐条铺「问句 → 应答」。
func TestConfirmStripFoldsConsecutivePrompts(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	for i, p := range []string{"a?", "b?", "c?"} {
		reply := make(chan port.ConfirmAnswer, 1)
		m.startConfirm(port.ConfirmRequest{Prompt: p}, reply)
		if i < 2 {
			m.replyConfirm(port.ConfirmAnswer{Allow: true})
		} else {
			m.replyConfirm(port.ConfirmAnswer{})
		}
	}
	var strip *block
	for i := range m.blocks {
		if m.blocks[i].kind == blockConfirm {
			if strip != nil {
				t.Fatal("连续确认应合成一条")
			}
			strip = &m.blocks[i]
		}
	}
	if strip == nil || len(strip.confirms) != 3 {
		t.Fatalf("确认条条目数 = %+v, want 3", strip)
	}
	head := confirmHeaderText(strip.confirms, false)
	want := i18n.Tf("ui.confirm.strip_total", "n", 3) + " · " +
		i18n.Tf("ui.confirm.strip_allowed", "n", 2) + " · " +
		i18n.Tf("ui.confirm.strip_denied", "n", 1) + " · " + i18n.T("ui.cmd.expand")
	if head != want {
		t.Fatalf("头行 = %q, want %q", head, want)
	}
	if head := confirmHeaderText(strip.confirms, true); !strings.HasSuffix(head, i18n.T("ui.cmd.collapse")) {
		t.Fatalf("展开态应提示收起: %q", head)
	}
}

// TestDropConfirmsOnCommit 轮次收尾（取消等）：界面不能把确认态留在那儿——
// 输入栏会一直停在「请回答」上，却没有按钮可点。
func TestDropConfirmsOnCommit(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.startConfirm(port.ConfirmRequest{Prompt: "确认？"}, make(chan port.ConfirmAnswer, 1))
	m.startConfirm(port.ConfirmRequest{Prompt: "还有一条？"}, make(chan port.ConfirmAnswer, 1))

	m.commit(conversation.Message{Role: conversation.RoleAssistant, Outcome: conversation.OutcomeCancelled})

	if m.confirm != nil || len(m.confirmQueue) != 0 {
		t.Fatalf("收尾后仍有确认态: %+v / %d", m.confirm, len(m.confirmQueue))
	}
}

// TestStartConfirmResetsReason D86：确认开启清空原因框并请求焦点让入。
func TestStartConfirmResetsReason(t *testing.T) {
	t.Parallel()
	m, u := newTestModel(t)
	u.reasonEd.SetText("上一次的原因")
	m.startConfirm(port.ConfirmRequest{Prompt: "确认删除？"}, make(chan port.ConfirmAnswer, 1))
	if got := u.reasonEd.Text(); got != "" {
		t.Fatalf("reasonEd = %q, want 清空", got)
	}
	if !u.reasonFocus {
		t.Fatal("reasonFocus 未武装（焦点不会让入原因框）")
	}
}

// TestConfirmLevelable D282：🔑 只给工具确认（来源 toolrun）——外部代理与命令行
// 确认不读权限档，给了也是点了没用的钮。
func TestConfirmLevelable(t *testing.T) {
	t.Parallel()
	u := newFrameUI() // 需要 u.m 双向就绪（confirmLevelable 读确认态）
	m := u.m

	// /rm 类确认（来源 command）：不可见。
	m.startConfirm(port.ConfirmRequest{Origin: port.OriginCommand, Prompt: "确认删除 n4？"},
		make(chan port.ConfirmAnswer, 1))
	if u.confirmLevelable() {
		t.Fatal("命令行确认不应显示档位钮")
	}
	m.replyConfirm(port.ConfirmAnswer{})

	// 外部代理（来源 acpgate）：不可见。
	m.startConfirm(port.ConfirmRequest{Origin: port.OriginAgent, Tool: "terminal", Prompt: "允许执行命令？"},
		make(chan port.ConfirmAnswer, 1))
	if u.confirmLevelable() {
		t.Fatal("外部代理的确认不应显示档位钮")
	}
	m.replyConfirm(port.ConfirmAnswer{})

	// 工具确认：可见（与当前档无关——列表里四档全给，升降同一处）。
	u.opts.Status = func() Status { return Status{Level: "full-access"} }
	m.startConfirm(port.ConfirmRequest{Origin: port.OriginTool, Tool: "term_exec", Prompt: "允许执行 term_exec？"},
		make(chan port.ConfirmAnswer, 1))
	if !u.confirmLevelable() {
		t.Fatal("工具确认应显示档位钮（满档也要能降）")
	}
}

// TestConfirmPersistable D282：「以后都允许」只看判定侧那句话（CanPersist）——目标
// 命中硬名单时判定侧置 false，界面不能自作主张给钮；tooltip 要说清放宽到哪。
func TestConfirmPersistable(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	m := u.m

	// 判定侧没说可以写：不给钮。
	m.startConfirm(port.ConfirmRequest{Origin: port.OriginTool, Tool: "file_write", Prompt: "允许写 a.txt？"},
		make(chan port.ConfirmAnswer, 1))
	if u.confirmPersistable() {
		t.Fatal("CanPersist=false 时不该出现放宽钮")
	}
	m.replyConfirm(port.ConfirmAnswer{})

	// 文件类：范围收窄到目录，tooltip 把目录写出来。
	target := filepath.Join(string(filepath.Separator), "proj", "sub", "a.txt")
	m.startConfirm(port.ConfirmRequest{
		Origin: port.OriginTool, Tool: "file_write", Target: target, HasOp: true,
		Op: perm.OpWrite, CanPersist: true, Prompt: "允许写 a.txt？",
	}, make(chan port.ConfirmAnswer, 1))
	if !u.confirmPersistable() {
		t.Fatal("CanPersist=true 时应出现放宽钮")
	}
	want := i18n.Tf("ui.confirm.always_dir", "name", "file_write", "dir", filepath.Dir(target))
	if got := u.confirmPersistTip(); got != want {
		t.Fatalf("tip = %q, want %q", got, want)
	}
	m.replyConfirm(port.ConfirmAnswer{})

	// 执行类：没有路径可收窄，tooltip 只提工具名。
	m.startConfirm(port.ConfirmRequest{
		Origin: port.OriginTool, Tool: "term_exec", CanPersist: true, Prompt: "允许执行？",
	}, make(chan port.ConfirmAnswer, 1))
	if got, want := u.confirmPersistTip(), i18n.Tf("ui.confirm.always", "name", "term_exec"); got != want {
		t.Fatalf("tip = %q, want %q", got, want)
	}
}

// TestConfirmPersistEcho 点「以后都允许」的回显要与普通「允许」区分开：否则下次
// 不再弹框时，用户会以为是哪里坏了（D282）。
func TestConfirmPersistEcho(t *testing.T) {
	t.Parallel()
	plain := confirmEcho(port.ConfirmAnswer{Allow: true})
	keep := confirmEcho(port.ConfirmAnswer{Allow: true, Persist: true})
	if keep == plain {
		t.Fatalf("回显相同：%q", keep)
	}
	if want := i18n.T("ui.confirm.always_echo"); keep != want {
		t.Fatalf("回显 = %q, want %q", keep, want)
	}
}

// TestPickLevel D282：选一档 = 投 /permission（永久改档）+ 把选中的档交给 runner 重判；
// 列表随即收起，UI 自己不判允许。
func TestPickLevel(t *testing.T) {
	t.Parallel()
	u := newFrameUI()
	u.inCh = make(chan port.UserInput, 1) // 投递 /permission 要有去处（缓冲满 = 丢弃）
	m := u.m
	reply := make(chan port.ConfirmAnswer, 1)
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{ID: "c1", Name: "file_write"}})
	m.startConfirm(port.ConfirmRequest{Origin: port.OriginTool, Tool: "file_write", Prompt: "允许写 a.txt？"}, reply)
	u.levelPickOpen = true

	u.pickLevel("permissive")

	if u.levelPickOpen {
		t.Fatal("选完应收起列表")
	}
	select {
	case ans := <-reply:
		if ans.Level != "permissive" || ans.Allow {
			t.Fatalf("应答 = %+v, want Level=permissive 且 Allow=false（放不放行由 runner 算）", ans)
		}
	default:
		t.Fatal("未把应答送回 runner")
	}
	if m.confirm != nil {
		t.Fatal("应答后确认态应结束")
	}
	// /permission 那条命令进了输入通道（与托盘/设置同一条路径），且标为待回显。
	if want := commandLine(uiCmdPermission, "permissive"); m.pendingCmd != want {
		t.Fatalf("pendingCmd = %q, want %q", m.pendingCmd, want)
	}
}

// TestConfirmRelayReusesChip D282：选档位后判 Ask → 同一件请求再问一次，问句贴回原来
// 那块 chip（不另起一行纯文本，也不新开 chip），上一版的「改档位：…」留痕被清掉。
func TestConfirmRelayReusesChip(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{ID: "c1", Name: "file_write"}})
	first := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Origin: port.OriginTool, Tool: "file_write", Prompt: "允许写 a.txt？"}, first)
	chip := m.blocks[m.confirmChip].chip
	origPrompt := m.confirm.prompt
	m.replyConfirm(port.ConfirmAnswer{Level: "read-only"})
	if chip.confirmA == "" {
		t.Fatal("应答未留痕")
	}
	blocks := len(m.blocks)

	m.startConfirm(port.ConfirmRequest{Origin: port.OriginTool, Tool: "file_write",
		Prompt: i18n.Tf("tool.confirm.level_still_asks", "level", "read-only") + "\n" + origPrompt},
		make(chan port.ConfirmAnswer, 1))
	if len(m.blocks) != blocks {
		t.Fatalf("重判回来多开了块：%d → %d", blocks, len(m.blocks))
	}
	if m.confirmChip < 0 || m.blocks[m.confirmChip].chip != chip {
		t.Fatal("重判回来应沿用原来那块 chip")
	}
	if chip.confirmA != "" {
		t.Fatalf("上一版留痕未清：%q", chip.confirmA)
	}
	if want := i18n.Tf("tool.confirm.level_still_asks", "level", "read-only") + "\n" + origPrompt; chip.confirmQ != want {
		t.Fatalf("chip 问句 = %q, want %q", chip.confirmQ, want)
	}
}

// TestConfirmFlow 确认态：提示入转写、submit 路由应答（y/yes 语义）、拒答记录、
// 提示出口消毒（§9）。
func TestConfirmFlow(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	reply := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Prompt: "确认删除？"}, reply)
	if m.confirm == nil {
		t.Fatal("确认态未设置")
	}
	if !strings.Contains(allText(m), "确认删除？") {
		t.Fatalf("缺确认提示: %q", allText(m))
	}

	m.submit("y") // 确认态：submit 路由为应答（不进 inCh）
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
	if !strings.Contains(allText(m), "确认删除？ → "+i18n.T("ui.common.allow")) {
		t.Fatalf("缺应答记录: %q", allText(m))
	}
	select {
	case <-m.u.inCh:
		t.Fatal("确认应答不应进输入队列")
	default:
	}

	// 拒答：非 y/yes 一律 false（与 repl 语义一致）。
	reply2 := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Prompt: "再来？"}, reply2)
	m.submit("") // 空应答
	select {
	case ans := <-reply2:
		if ans.Allow {
			t.Fatal("空应答应为拒绝")
		}
	default:
		t.Fatal("应答应已投递")
	}
	if m.confirm != nil {
		t.Fatal("空应答后确认态应清除")
	}

	// 提示出口消毒：确认提示可携带注入序列（§9）。
	reply3 := make(chan port.ConfirmAnswer, 1)
	m.startConfirm(port.ConfirmRequest{Prompt: "危险\x1b[2J清屏？"}, reply3)
	if strings.Contains(allText(m), "\x1b") {
		t.Fatalf("确认提示泄漏控制序列: %q", allText(m))
	}
}

// TestEventsAndCommit 事件流：流式草稿 → committed 定稿（替换草稿）、工具/通知/
// 错误行、用量在节点累计（Delta 用量分片不重复计）。
// TestLiveMultiSegmentTurn D95 Turn 粒度实时路径：工具边界把草稿落为正文气泡
// （重构前观感：正文先于 chip），第 2 轮文本重新流式；提交调和回填权威文本、
// 末段盖节点 ID（分叉条每 Turn 一个挂点），chip 保留实时结果。
func TestLiveMultiSegmentTurn(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)

	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "我先看看"}})
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{ID: "c1", Name: "echo"}})
	// 工具边界：草稿已落为正文气泡（无 ID，待提交盖章），chip 随后入块。
	if len(m.blocks) != 2 || m.blocks[0].kind != blockAssistant ||
		m.blocks[0].text != "我先看看" || m.blocks[0].id != "" {
		t.Fatalf("工具边界 blocks = %+v", m.blocks)
	}
	if m.Draft.Len() != 0 {
		t.Fatalf("草稿未清空: %q", m.Draft.String())
	}
	m.handleEvent(port.ToolResultEvent{Result: tool.Result{CallID: "c1", OK: true, Output: "pong"}})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "答案"}}) // 第 2 轮重新流式
	m.commit(conversation.Message{
		ID:      "a1",
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "我先看看"},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
				CallID: "c1", Name: "echo",
				Result: &tool.Result{CallID: "c1", OK: true, Output: "pong"},
			}},
			{Kind: conversation.PartText, Text: "答案"},
		},
	})

	// 调和后：[正文段1（无 ID）] [chip] [正文段2（盖 ID）]——工具块分割助手气泡。
	wantKinds := []blockKind{blockAssistant, blockTool, blockAssistant}
	if len(m.blocks) != len(wantKinds) {
		t.Fatalf("blocks = %d, want %d: %+v", len(m.blocks), len(wantKinds), m.blocks)
	}
	for i, want := range wantKinds {
		if m.blocks[i].kind != want {
			t.Fatalf("blocks[%d].kind = %d, want %d", i, m.blocks[i].kind, want)
		}
	}
	if m.blocks[0].text != "我先看看" || m.blocks[0].id != "" {
		t.Fatalf("段1 = %+v, want 权威文本回填、无 ID", m.blocks[0])
	}
	c := m.blocks[1].chip
	if c == nil || !c.done || !c.ok || c.result != "pong" {
		t.Fatalf("chip = %+v", c)
	}
	if m.blocks[2].text != "答案" || m.blocks[2].id != "a1" {
		t.Fatalf("段2 = %+v, want 末段盖节点 ID", m.blocks[2])
	}
}

// TestToolEndingTurnStampsBranchAnchor D136：Turn 以工具收场（助手正文整段经工具边界
// 落块、commit 时**无追加余段**）时，末条落必须盖 msg.ID——分叉条（D81）每 Turn 一个
// 挂点，丢了这一 Turn 无法分叉。原实现在 [:0] 清空后判 flushedDrafts 长度（恒假），
// 此类 Turn 的挂点全丢（外部审查 2026-10-13 指出的死分支）。
func TestToolEndingTurnStampsBranchAnchor(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)

	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "我先看看"}})
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{ID: "c1", Name: "echo"}})
	m.handleEvent(port.ToolResultEvent{Result: tool.Result{
		CallID: "c1", OK: false, Output: "denied",
	}})
	m.commit(conversation.Message{
		ID:      "a1",
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "我先看看"},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{
				CallID: "c1", Name: "echo",
				Result: &tool.Result{CallID: "c1", OK: false, Output: "denied"},
			}},
		},
	})

	// 调和后：[正文段（盖 ID，无可追加余段）][chip]——末块是 chip，挂点落在正文段上。
	wantKinds := []blockKind{blockAssistant, blockTool}
	if len(m.blocks) != len(wantKinds) {
		t.Fatalf("blocks = %d, want %d: %+v", len(m.blocks), len(wantKinds), m.blocks)
	}
	for i, want := range wantKinds {
		if m.blocks[i].kind != want {
			t.Fatalf("blocks[%d].kind = %d, want %d", i, m.blocks[i].kind, want)
		}
	}
	if m.blocks[0].text != "我先看看" {
		t.Fatalf("正文段文本 = %q, want 权威文本回填", m.blocks[0].text)
	}
	if m.blocks[0].id != "a1" {
		t.Fatalf("工具收场轮的正文段 ID = %q, want a1（D136 挂点回填丢失 ⇒ 该 Turn 无分叉条）",
			m.blocks[0].id)
	}
}

func TestEventsAndCommit(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)

	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "流式中"}})
	if !strings.Contains(m.Draft.String(), "流式中") || !m.Drafting {
		t.Fatalf("draft = %q drafting=%v, want 流式草稿", m.Draft.String(), m.Drafting)
	}
	m.commit(conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "## 标题\n\n正文 **加粗**"}},
		Usage:   conversation.Usage{InputTokens: 10, OutputTokens: 5},
	})
	if m.Draft.Len() != 0 || m.Drafting {
		t.Fatalf("草稿未清: %q", m.Draft.String())
	}
	last := m.blocks[len(m.blocks)-1]
	if last.kind != blockAssistant || !strings.Contains(last.text, "标题") || !strings.Contains(last.text, "正文") {
		t.Fatalf("committed 块 = %+v", last)
	}
	if m.Usage.InputTokens != 10 || m.Usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", m.Usage)
	}
	// Delta 里的用量分片不重复累计（节点是权威）。
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Usage: &conversation.Usage{InputTokens: 99}}})
	if m.Usage.InputTokens != 10 {
		t.Fatalf("usage 双重累计: %+v", m.Usage)
	}

	m.handleEvent(port.ToolCallEvent{Call: tool.Call{ID: "c1", Name: "file_read", Args: []byte(`{"path":"a.txt"}`)}})
	m.handleEvent(port.ToolResultEvent{Result: tool.Result{CallID: "c1", OK: true, Output: "内容"}})
	m.handleEvent(port.NoticeEvent{Text: "提示行", Attention: true}) // D267：留在转写里的那种提示
	m.handleEvent(port.ErrorEvent{Err: errors.New("boom")})
	m.commit(conversation.Message{
		Role:    conversation.RoleSystem,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "压缩摘要"}},
	})
	// D67：调用+结果合并为单个 chip 块（文本行只剩 notice/error/system；前面已有
	// committed 助手块）。
	if len(m.blocks) != 5 {
		t.Fatalf("blocks = %d, want 5: %+v", len(m.blocks), m.blocks)
	}
	c := m.blocks[1].chip
	if c == nil || c.name != "file_read" || !c.done || !c.ok || c.result != "内容" || c.args != `{"path":"a.txt"}` {
		t.Fatalf("chip = %+v", c)
	}
	got := allText(m)
	for _, want := range []string{"file_read", "内容", "提示行", "boom", "压缩摘要"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺 %q: %q", want, got)
		}
	}
}

// TestClearEvent D75：/switch、/new 的清屏——blocks/草稿/思维链/用量归零，
// 并重置转写滚动与行选态（contentH 归零、跟随贴底）。
func TestClearEvent(t *testing.T) {
	t.Parallel()
	m, u := newTestModel(t)
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleUser,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "旧会话的内容"}},
	}})
	m.handleEvent(port.NoticeEvent{Text: "旧提示"})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "未完成草稿"}})
	m.Usage = conversation.Usage{InputTokens: 7, OutputTokens: 3}
	u.scrollPx, u.contentH, u.followTail = 120, 800, false
	u.selRows = append(u.selRows, nil)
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
	if u.scrollPx != 0 || u.contentH != 0 {
		t.Fatalf("滚动状态未清: scrollPx=%d contentH=%d", u.scrollPx, u.contentH)
	}
	if !u.followTail {
		t.Fatal("清屏后应恢复跟随贴底")
	}
	if len(u.selRows) != 0 {
		t.Fatalf("行选态未清: %d", len(u.selRows))
	}
	if got := allText(m); strings.Contains(got, "旧会话的内容") || strings.Contains(got, "旧提示") {
		t.Fatalf("转写仍含旧内容: %q", got)
	}
}

// TestHistoryReplay D40/§7.4：历史节点按角色定稿渲染；空文本的取消给 [cancelled]
// 标记；回放不累计用量。
func TestHistoryReplay(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)

	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		Role:    conversation.RoleUser,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "你好"}},
	}})
	// D95：工具分片随 assistant 节点回放——正文块先行，chip 随后（与实时一致）。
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

	// D67：调用与结果按 CallID 合并为单个 chip 块；D95：正文块在 chip 之前。
	wantKinds := []blockKind{blockUser, blockAssistant, blockTool,
		blockSystem, blockAssistant, blockAssistant}
	if len(m.blocks) != len(wantKinds) {
		t.Fatalf("blocks = %d, want %d: %+v", len(m.blocks), len(wantKinds), m.blocks)
	}
	for i, want := range wantKinds {
		if m.blocks[i].kind != want {
			t.Fatalf("blocks[%d].kind = %d, want %d", i, m.blocks[i].kind, want)
		}
	}
	c := m.blocks[2].chip
	if c == nil || c.name != "echo" || !c.done || !c.ok || c.result != "pong" {
		t.Fatalf("回放 chip = %+v", c)
	}
	for i, want := range []string{
		"你好", "最终答案", "", "压缩摘要", "[cancelled]", "[cancelled]",
	} {
		if !strings.Contains(m.blocks[i].text, want) {
			t.Fatalf("blocks[%d].text = %q, 缺 %q", i, m.blocks[i].text, want)
		}
	}
	if m.Usage.InputTokens != 0 || m.Usage.OutputTokens != 0 {
		t.Fatalf("回放不应累计用量: %+v", m.Usage)
	}
}

// TestHistoryReplayThinking D42：回放规则恒含思考——思考分片渲染为独立思考块、
// 不并入正文；实时流场景提交不重复渲染（恰好 1 个思考块）。
func TestHistoryReplayThinking(t *testing.T) {
	t.Parallel()
	parts := []conversation.Part{
		{Kind: conversation.PartThinking, Text: "先想一想"},
		{Kind: conversation.PartText, Text: "答案"},
	}

	m, _ := newTestModel(t)
	m.handleEvent(port.HistoryEvent{Message: conversation.Message{
		ID: "a1", Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone, Content: parts,
	}})
	if len(m.blocks) != 2 {
		t.Fatalf("blocks = %d, want 2（思考块 + 正文块）", len(m.blocks))
	}
	if m.blocks[0].kind != blockThinking || !strings.Contains(m.blocks[0].text, "先想一想") {
		t.Fatalf("blocks[0] = %+v, want 思考块", m.blocks[0])
	}
	if m.blocks[0].ms != -1 {
		t.Fatalf("回放思考块 ms = %d, want -1（无耗时）", m.blocks[0].ms)
	}
	if m.blocks[0].id != "a1" || m.blocks[1].id != "a1" {
		t.Fatalf("块 ID = %q/%q, want 均盖 a1（D100② 回放直盖）", m.blocks[0].id, m.blocks[1].id)
	}
	if m.blocks[1].kind != blockAssistant || !strings.Contains(m.blocks[1].text, "答案") {
		t.Fatalf("blocks[1] = %+v, want 正文块", m.blocks[1])
	}
	if strings.Contains(m.blocks[1].text, "先想一想") {
		t.Fatalf("思考并入正文: %q", m.blocks[1].text)
	}

	// 实时流：思考 delta 已由 flushThink 落块，提交节点的思考分片不重复渲染。
	live, _ := newTestModel(t)
	live.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "先想一想", Reasoning: true}})
	live.handleEvent(port.CommittedEvent{Message: conversation.Message{
		ID: "a2", Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone, Content: parts,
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
	if live.blocks[0].id != "a2" {
		t.Fatalf("实时思考块 ID = %q, want commit 补盖 a2（D100②）", live.blocks[0].id)
	}
	if len(live.blocks) != 2 || !strings.Contains(live.blocks[1].text, "答案") {
		t.Fatalf("live blocks = %+v, want 思考块 + 正文块", live.blocks)
	}
}

// TestReasoningFlow D34/§15.3：思维链流式实时可见（think 草稿）→ 正文到达落
// 定稿块（带耗时秒数）→ 不进正文草稿。
func TestReasoningFlow(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)

	// 流中：实时可见于 think 草稿。
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "先想一想", Reasoning: true}})
	if !strings.Contains(m.Think.String(), "先想一想") {
		t.Fatalf("think 草稿 = %q", m.Think.String())
	}
	if m.Draft.Len() != 0 {
		t.Fatalf("思维链不应进正文草稿: %q", m.Draft.String())
	}
	if m.thinkAt.IsZero() {
		t.Fatal("首个思考增量应记录时刻（定稿耗时来源）")
	}

	// 回拨起点 2s：正文到达落块带耗时。
	m.thinkAt = time.Now().Add(-2 * time.Second)
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "答案"}})
	if m.Think.Len() != 0 {
		t.Fatal("正文到达应把思维链落块")
	}
	if len(m.blocks) != 1 || m.blocks[0].kind != blockThinking {
		t.Fatalf("blocks = %+v, want 思考块先行", m.blocks)
	}
	if got := m.blocks[0].ms; got < 1 || got > 3000 {
		t.Fatalf("思考耗时 ms = %d, want ≈2000", got)
	}
	if !strings.Contains(m.Draft.String(), "答案") {
		t.Fatalf("draft = %q", m.Draft.String())
	}
}

// TestSanitizeControlStripsSequences 出口面：CSI、OSC（BEL 与 ST 收尾）、两字符
// 转义、截断序列、裸尾 ESC、C0/C1/DEL 全部剥除；\n\t 保留（§9 三处同算法）。
func TestSanitizeControlStripsSequences(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"a\x1b[31mb", "ab"},
		{"a\x1b]0;title\x07b", "ab"},
		{"a\x1b]0;title\x1b\\b", "ab"},
		{"a\x1bMb", "ab"},
		{"a\x07b\x7fb\x85c", "abbc"},
		{"行1\n行2\t制表", "行1\n行2\t制表"},
		{"截断\x1b[3", "截断"},
		{"尾部\x1b", "尾部"},
	}
	for _, tc := range cases {
		if got := sanitizeControl(tc.in); got != tc.want {
			t.Errorf("sanitizeControl(% x) = % x, want % x", []byte(tc.in), []byte(got), []byte(tc.want))
		}
	}
}

// TestTranscriptStripsControlSequences GUI 出口面统一消毒（§15.3）：
// notice/错误行、流式草稿、工具预览、committed 内容都不得带注入序列进渲染。
func TestTranscriptStripsControlSequences(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.handleEvent(port.NoticeEvent{Text: "注意\x1b[2J清屏", Attention: true})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "流式\x07"}})
	m.handleEvent(port.ToolCallEvent{Call: tool.Call{Name: "t", Args: []byte(`{"a":"b\x1b]52;c;?\x07"}`)}})
	got := allText(m)
	for _, bad := range []string{"\x1b", "\x07"} {
		if strings.Contains(got, bad) {
			t.Fatalf("泄漏控制序列 %q: %q", bad, got)
		}
	}
	for _, want := range []string{"注意", "清屏", "流式"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺 %q: %q", want, got)
		}
	}

	m.commit(conversation.Message{
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "正文\x1b[1m加粗"}},
	})
	got = allText(m)
	if strings.Contains(got, "\x1b[1m") || !strings.Contains(got, "正文加粗") {
		t.Fatalf("committed 内容消毒异常: %q", got)
	}
}

// TestCommitEmptyCancelledShowsMarker 首个 token 前取消的空内容节点显示
// [cancelled]；done 的空节点不入块。
func TestCommitEmptyCancelledShowsMarker(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.commit(conversation.Message{Role: conversation.RoleAssistant, Outcome: conversation.OutcomeCancelled})
	if !strings.Contains(allText(m), "[cancelled]") {
		t.Fatalf("缺 [cancelled]: %q", allText(m))
	}
	before := len(m.blocks)
	m.commit(conversation.Message{Role: conversation.RoleAssistant, Outcome: conversation.OutcomeDone})
	if len(m.blocks) != before {
		t.Fatalf("done 空节点不应入块: %d → %d", before, len(m.blocks))
	}
}

// TestCommitSystemUsageAccumulated system 节点（/compact 摘要）的用量计入累计。
func TestCommitSystemUsageAccumulated(t *testing.T) {
	t.Parallel()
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
}

// TestSayFlushesThink 时序：外部输出先落进行中的思维链（与 uitui 规则一致）。
func TestSayFlushesThink(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "推理中", Reasoning: true}})
	m.say("命令输出")
	if m.Think.Len() != 0 {
		t.Fatal("say 应先落思维链")
	}
	if len(m.blocks) != 2 || m.blocks[0].kind != blockThinking || m.blocks[1].kind != blockPlain {
		t.Fatalf("blocks = %+v, want 思考块 + plain", m.blocks)
	}
}

// TestReplayStampsPartOrdinals D107④：回放正文块盖段序（段内首个 PartText 序号），
// 思考/工具块不参与（part -1）。
func TestReplayStampsPartOrdinals(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.replay(conversation.Message{
		ID:      "a1",
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{
			{Kind: conversation.PartThinking, Text: "思考"},
			{Kind: conversation.PartText, Text: "前半段"},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{CallID: "t1", Name: "think", Args: json.RawMessage(`{}`)}},
			{Kind: conversation.PartText, Text: "后半段"},
		},
	})
	var parts []int
	texts := []string{}
	for _, b := range m.blocks {
		if b.kind == blockAssistant {
			parts = append(parts, b.part)
			texts = append(texts, b.text)
		}
	}
	if len(parts) != 2 || parts[0] != 0 || parts[1] != 1 || texts[0] != "前半段" || texts[1] != "后半段" {
		t.Fatalf("正文块段序 = %v texts = %v, want [0 1] [前半段 后半段]", parts, texts)
	}
}

// TestCommitStampsPartOrdinals D107④：提交调和盖段序——flushed 草稿回填取段 0、
// 余段追加取段 1（末段盖节点 ID 的 D81 规则不变）。
func TestCommitStampsPartOrdinals(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.Drafting = true
	m.Draft.WriteString("前半段")
	m.flushDraftSegment()
	m.addToolCall(tool.Call{ID: "t1", Name: "think", Args: json.RawMessage(`{}`)})
	m.commit(conversation.Message{
		ID:      "a1",
		Role:    conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone,
		Content: []conversation.Part{
			{Kind: conversation.PartText, Text: "前半段"},
			{Kind: conversation.PartTool, Tool: &conversation.ToolPart{CallID: "t1", Name: "think", Args: json.RawMessage(`{}`)}},
			{Kind: conversation.PartText, Text: "后半段"},
		},
	})
	if len(m.blocks) != 3 || m.blocks[0].text != "前半段" || m.blocks[0].part != 0 {
		t.Fatalf("块 0 = %+v", m.blocks[0])
	}
	if m.blocks[2].part != 1 || m.blocks[2].id != "a1" || m.blocks[2].text != "后半段" {
		t.Fatalf("块 2 = %+v", m.blocks[2])
	}
}

// TestReplayEmptyOutcomeNoMarker D107 补：空 Outcome 不打终态标记（旧版 Revise 产的
// 修订节点零值——标记会渲染成 `[]`）。
func TestReplayEmptyOutcomeNoMarker(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.replay(conversation.Message{
		ID:      "a1",
		Role:    conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "修订过的回答"}},
		// Outcome 零值（旧版 Revise 未随原节点）
	})
	if len(m.blocks) != 1 || m.blocks[0].text != "修订过的回答" {
		t.Fatalf("blocks = %+v, want 单块且无 [] 标记", m.blocks)
	}
}

// D310：服务端读链接的增量经共用状态机转成提示行——GUI 此前没有对应分流，
// 事件被静默丢弃；现在留在转写里当一行提示（正文不进客户端）。
func TestServerReadNotice(t *testing.T) {
	t.Parallel()
	m, _ := newTestModel(t)
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Text: "head"}})
	m.handleEvent(port.DeltaEvent{Delta: port.Delta{Server: &port.ServerBlock{URL: "https://x/a"}}})
	if m.Draft.Len() != 0 {
		t.Fatalf("服务端增量不应进正文草稿: %q", m.Draft.String())
	}
	// 读链接前的正文草稿按工具边界落段（D95），提示随后。
	if len(m.blocks) != 2 || m.blocks[0].kind != blockAssistant || m.blocks[0].text != "head" ||
		m.blocks[1].kind != blockNotice ||
		m.blocks[1].text != i18n.Tf("ui.notice.server_read", "url", "https://x/a") {
		t.Fatalf("blocks = %+v, want 正文段 + 读链接提示", m.blocks)
	}
}
