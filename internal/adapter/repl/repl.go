// Package repl 实现最简 REPL 式 UI 端口：Presenter + Prompter（标准输入输出）。
// bubbletea TUI 见 uitui（里程碑 M4）。
//
// 呈现约定：文本增量直写（流式观感），任何非增量行前先补换行断行；
// 命令的文本输出经 Say 呈现（Session 返回值由装配根转交）。
package repl

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uicommon"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

var (
	_ port.Presenter = (*UI)(nil)
	_ port.Prompter  = (*UI)(nil)
	_ port.Confirmer = (*UI)(nil)
	_ port.Asker     = (*UI)(nil)
)

// inputLineLimit 单行输入上限（防超长粘贴撑爆 Scanner）。
const inputLineLimit = 1 << 20

// toolPreviewLen 工具事件的预览截断长度（rune）。
const toolPreviewLen = 120

// lineResult 输入泵读出的一行（或读取错误）。
type lineResult struct {
	text string
	err  error
}

// UI 基于 Reader/Writer 的会话界面。
// 输入由后台泵 goroutine 读成行，Next/Confirm 经 channel 取——这样唤醒通道
// （D167）才能和阻塞的 stdin 一起 select；Confirm 只读 lines，不读 wakeCh。
type UI struct {
	lines    chan lineResult
	wakeCh   chan struct{} // 空闲唤醒（D167）：容量 1，多次完成合并成一次
	out      io.Writer
	inDelta  bool // 上一事件是流式增量：写非增量行前先补换行
	thinking bool // 思维链行进行中（D34：[thinking] 前缀已打，等正文/事件收尾）
	prompted bool // 已打过输入提示符、尚未被任何输出消费（避免唤醒空转时多打一个 "> "）
	// mu 串行化「写 stdout + 上面几个输出状态」。多实例之后输出有两条来路：主循环打
	// 提示符、会话 goroutine 写增量与回执（Say/Emit）。不串行的话，提示符会和回答
	// 搅在同一行，状态位也会被两边各写一次（-race 会直接报出来）。
	mu sync.Mutex
}

// New 创建 REPL UI。
func New(in io.Reader, out io.Writer) *UI {
	u := &UI{
		lines:  make(chan lineResult, 1),
		wakeCh: make(chan struct{}, 1),
		out:    out,
	}
	go u.pump(in)
	return u
}

// pump 后台按行读取输入；EOF/扫描错误经 channel 上报后关闭（读者恒先取尽缓冲行）。
func (u *UI) pump(in io.Reader) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), inputLineLimit)
	for sc.Scan() {
		u.lines <- lineResult{text: sc.Text()}
	}
	if err := sc.Err(); err != nil {
		u.lines <- lineResult{err: err}
	}
	close(u.lines)
}

// Wake 空闲唤醒（D167）：后台任务完成等外部生产者敲醒 Next。非阻塞、容量 1；
// Confirm 不读这个通道，不会被误当成 y/N 回答。
func (u *UI) Wake() {
	select {
	case u.wakeCh <- struct{}{}:
	default:
	}
}

// Next 读取一行输入：斜杠开头解析为 Command，其余为文本；io.EOF = 输入流结束。
// 空行返回零值 UserInput（调用方视为无操作）；用户输入优先于唤醒。
func (u *UI) Next(ctx context.Context) (port.UserInput, error) {
	if err := ctx.Err(); err != nil {
		return port.UserInput{}, err
	}
	// 用户输入优先：先非阻塞取一行，取空才和唤醒/取消一起等。
	select {
	case r, ok := <-u.lines:
		return u.inputFromLine(r, ok)
	default:
	}
	for {
		select {
		case r, ok := <-u.lines:
			return u.inputFromLine(r, ok)
		case <-u.wakeCh:
			return port.UserInput{Wake: true}, nil
		case <-ctx.Done():
			return port.UserInput{}, ctx.Err()
		}
	}
}

// inputFromLine 把泵出的一行解析为 UserInput（空行/命令/文本；EOF 与读取错误原样上抛）。
func (u *UI) inputFromLine(r lineResult, ok bool) (port.UserInput, error) {
	if !ok {
		return port.UserInput{}, io.EOF
	}
	if r.err != nil {
		return port.UserInput{}, fmt.Errorf("repl: %s: %w", i18n.T("err.read_input"), r.err)
	}
	u.mu.Lock()
	u.prompted = false // 消费了一行真实输入，下一轮重新打提示符
	u.mu.Unlock()
	return uicommon.ParseInput(r.text), nil
}

// Prompt 打印输入提示符（先断开未完的流式行）；已打过且未被输出消费时不再重复。
func (u *UI) Prompt() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.flushDeltaLocked()
	if u.prompted {
		return
	}
	_, _ = fmt.Fprint(u.out, "> ")
	u.prompted = true
}

// Say 输出一行会话文本（命令输出、启动提示等）。
func (u *UI) Say(text string) {
	if text == "" {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.flushDeltaLocked()
	u.prompted = false
	_, _ = fmt.Fprint(u.out, text+"\n")
}

// Confirm 逐次确认（/rm 二次确认、Risk=Confirm 工具等）：
// 打印提示并读取一行回答；y/yes（大小写不敏感）为同意，其余与输入流结束均为拒绝。
// 只读 lines，不理会 wakeCh——任务完成不能替用户回答确认。
func (u *UI) Confirm(ctx context.Context, req port.ConfirmRequest) (port.ConfirmAnswer, error) {
	if err := ctx.Err(); err != nil {
		return port.ConfirmAnswer{}, err
	}
	u.mu.Lock()
	u.flushDeltaLocked()
	u.prompted = false
	_, werr := fmt.Fprint(u.out, req.Prompt+" [y/N] ")
	u.mu.Unlock()
	if werr != nil {
		return port.ConfirmAnswer{}, fmt.Errorf("repl: %s: %w", i18n.T("err.repl_confirm_write"), werr)
	}
	// 等她回答这一段不持锁：会话 goroutine 可能同时往 stdout 写（后台会话的报错、
	// 别的会话的回执），持锁等输入会把那些输出一直堵着。
	for {
		select {
		case r, ok := <-u.lines:
			if !ok {
				return port.ConfirmAnswer{}, nil // 输入流结束：不替用户做破坏性决定
			}
			if r.err != nil {
				return port.ConfirmAnswer{}, fmt.Errorf("repl: %s: %w", i18n.T("err.repl_confirm_read"), r.err)
			}
			u.mu.Lock()
			u.prompted = false
			u.mu.Unlock()
			switch strings.ToLower(strings.TrimSpace(r.text)) {
			case "y", "yes":
				return port.ConfirmAnswer{Allow: true}, nil
			default:
				return port.ConfirmAnswer{}, nil
			}
		case <-ctx.Done():
			return port.ConfirmAnswer{}, ctx.Err()
		}
	}
}

// SetInterrupt Ctrl+C 行为注入（前端接口同形，D33）：REPL 模式下 Ctrl+C 走
// 进程 os.Interrupt → signal ctx 取消，无需桥接（no-op）。
func (u *UI) SetInterrupt(func()) {}

// Close 前端收尾（前端接口同形）：REPL 无终端态需要恢复（no-op）。
func (u *UI) Close() error { return nil }

// Emit 呈现 Turn 事件。整个方法持锁：事件来自会话 goroutine，与主循环打提示符并发，
// 而它既要写 stdout 也要改行状态（inDelta / thinking / prompted）。
func (u *UI) Emit(_ context.Context, ev port.Event) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.prompted = false // 有输出发生，下一轮 Prompt 重新打提示符
	switch e := ev.(type) {
	case port.DeltaEvent:
		if e.Delta.Text == "" {
			return nil // 工具调用分片、用量分片不直接渲染
		}
		if e.Delta.Reasoning {
			// 思维链（D34）：单独通道——先关上一行（正文或旧思维链），首片打
			// [thinking] 前缀，连续分片续写同一行。
			if u.inDelta {
				if _, err := io.WriteString(u.out, "\n"); err != nil {
					return err
				}
				u.inDelta = false
			}
			if !u.thinking {
				if _, err := io.WriteString(u.out, "[thinking] "); err != nil {
					return err
				}
				u.thinking = true
			}
			// 模型流是不可信数据，出口剥控制序列（§9，与 TUI/回放同规则）。
			_, err := io.WriteString(u.out, sanitizeControl(e.Delta.Text))
			return err
		}
		if u.thinking { // 正文首片：关思维链行
			if _, err := io.WriteString(u.out, "\n"); err != nil {
				return err
			}
			u.thinking = false
		}
		u.inDelta = true
		_, err := io.WriteString(u.out, sanitizeControl(e.Delta.Text))
		return err

	case port.ToolCallEvent:
		u.flushDeltaLocked()
		if p := preview(e.Call.Args); p != "" {
			_, err := fmt.Fprintf(u.out, "[tool] %s %s\n", e.Call.Name, p)
			return err
		}
		_, err := fmt.Fprintf(u.out, "[tool] %s\n", e.Call.Name)
		return err

	case port.ToolResultEvent:
		u.flushDeltaLocked()
		status, detail := "ok", e.Result.Output
		if !e.Result.OK {
			status, detail = "failed", e.Result.Err
		}
		_, err := fmt.Fprintf(u.out, "[tool %s] %s\n", status, preview([]byte(detail)))
		return err

	case port.CommittedEvent:
		u.flushDeltaLocked()
		var b strings.Builder
		if e.Message.Outcome != conversation.OutcomeDone {
			fmt.Fprintf(&b, "[%s]\n", e.Message.Outcome)
		}
		if u := e.Message.Usage; u.InputTokens > 0 || u.OutputTokens > 0 {
			fmt.Fprintf(&b, "[usage in=%d out=%d]\n", u.InputTokens, u.OutputTokens)
		}
		if b.Len() == 0 {
			return nil
		}
		_, err := io.WriteString(u.out, b.String())
		return err

	case port.HistoryEvent:
		// 启动历史回放（D40/§7.4）：与 TUI 同语义逐节点打印。
		u.flushDeltaLocked()
		return u.history(e.Message)

	case port.InjectPartEvent:
		// 轮内注入（INJECT）：不落节点前先铺只读行；提交后历史回放以节点分片为准。
		u.flushDeltaLocked()
		text := uicommon.PartsText(e.Part.Parts, uicommon.ImageAlways)
		_, err := fmt.Fprintf(u.out, "%s\n%s\n", injectPartHeader(e.Part.Source), text)
		return err

	case port.ErrorEvent:
		u.flushDeltaLocked()
		_, err := fmt.Fprintf(u.out, "error: %s\n", sanitizeControl(e.Err.Error()))
		return err

	case port.NoticeEvent:
		u.flushDeltaLocked()
		_, err := fmt.Fprintf(u.out, "[notice] %s\n", e.Text)
		return err

	case port.ClearEvent:
		// 转写重开（D75：/switch、/new）：行式输出无法真清屏，打标记行分隔。
		u.flushDeltaLocked()
		_, err := fmt.Fprint(u.out, "[clear]\n")
		return err

	case port.TextViewEvent:
		// 上下文全文只投给有次窗的前端（§7.1）；这一份已落进导出目录，读文件即可。
		return nil

	case port.CloseViewEvent:
		// 行式前端没有面板可关（面板只有 GUI 有）：事件吞掉，别把结构体 dump 到 stdout。
		return nil

	case port.RefreshViewEvent:
		// 行式前端没有插件面板可重绘：吞掉。
		return nil

	default:
		u.flushDeltaLocked()
		_, err := fmt.Fprintf(u.out, "%v\n", ev)
		return err
	}
}

// flushDeltaLocked 若刚写过流式增量或思维链行则补换行断行。调用方持 u.mu。
func (u *UI) flushDeltaLocked() {
	if u.inDelta || u.thinking {
		_, _ = io.WriteString(u.out, "\n")
		u.inDelta = false
		u.thinking = false
	}
}

// history 历史节点回放（D40/§7.4）：按角色逐行打印，语义与 TUI 呈现对齐——
// user 输入行带 "> " 提示符、assistant 正文原样、tool 调用/结果与实时同形、
// system 摘要原文。不可信内容一律经 preview/剥控制序列（§9）。
func (u *UI) history(msg conversation.Message) error {
	text := partsText(msg.Content)
	switch msg.Role {
	case conversation.RoleUser:
		_, err := fmt.Fprintf(u.out, "> %s\n", text)
		return err
	case conversation.RoleAssistant:
		var b strings.Builder
		// D95 Turn 粒度：逐分片序回放——思考分片各自成行、正文按 tool 边界分段、
		// 调用/结果行夹段间，与实时呈现一致。
		var seg strings.Builder
		flushSeg := func() {
			if s := strings.TrimSpace(seg.String()); s != "" {
				b.WriteString(sanitizeControl(s))
				b.WriteString("\n")
			}
			seg.Reset()
		}
		for _, p := range msg.Content {
			switch p.Kind {
			case conversation.PartThinking:
				flushSeg()
				if strings.TrimSpace(p.Text) != "" {
					fmt.Fprintf(&b, "[thinking] %s\n", sanitizeControl(p.Text))
				}
			case conversation.PartInject:
				flushSeg()
				if ip := p.Inject; ip != nil {
					fmt.Fprintf(&b, "%s\n%s\n", injectPartHeader(ip.Source),
						uicommon.PartsText(ip.Parts, uicommon.ImageAlways))
				}
			case conversation.PartTool:
				flushSeg()
				tp := p.Tool
				if tp == nil {
					continue
				}
				if pr := preview(tp.Args); pr != "" {
					fmt.Fprintf(&b, "[tool] %s %s\n", tp.Name, pr)
				} else {
					fmt.Fprintf(&b, "[tool] %s\n", tp.Name)
				}
				if res := tp.Result; res != nil {
					status, detail := "ok", res.Output
					if !res.OK {
						status, detail = "failed", res.Err
					}
					fmt.Fprintf(&b, "[tool %s] %s\n", status, preview([]byte(detail)))
				}
			default:
				appendPartText(&seg, p)
			}
		}
		flushSeg()
		// 空内容的取消/错误也要有反馈（与实时 CommittedEvent 同规则）。
		if msg.Outcome != conversation.OutcomeDone {
			fmt.Fprintf(&b, "[%s]\n", msg.Outcome)
		}
		if b.Len() == 0 {
			return nil
		}
		_, err := io.WriteString(u.out, b.String())
		return err
	case conversation.RoleSystem:
		if strings.TrimSpace(text) == "" {
			return nil
		}
		_, err := fmt.Fprintf(u.out, "%s\n", text)
		return err
	case conversation.RoleInject:
		// 注入节点（D166）：头部来源/触发状态 + 正文；行式输出不画卡片，靠缩进分档。
		if strings.TrimSpace(text) == "" {
			return nil
		}
		state := i18n.T("tui.state.idle")
		if msg.Trigger {
			state = i18n.T("tui.state.fired")
		}
		_, err := fmt.Fprintf(u.out, "%s\n%s\n",
			i18n.Tf("tui.status.inject", "source", port.InjectSourceLabel(msg.Source), "state", state), text)
		return err
	default:
		return nil
	}
}

// injectPartHeader 轮内注入行头部：只写来源（随本轮请求送出，无独立触发状态）。
func injectPartHeader(source string) string {
	return i18n.Tf("tui.status.inject_part", "source", port.InjectSourceLabel(source))
}

// partsText 节点文本拼接：文本/文档分片直连，图片/音频留占位；思考分片不并入正文
// （回放单独打 [thinking] 行，D42）；工具分片不并入正文（回放单独打 [tool] 行，D95）；
// 出口剥控制序列（历史内容同样是不可信数据，§9）。实现与 TUI/GUI 共用（uicommon）。
func partsText(parts []conversation.Part) string {
	return uicommon.PartsText(parts, uicommon.ImageAlways)
}

// appendPartText 把一个分片的呈现文本写入 b（partsText/回放分段共用规则）。
func appendPartText(b *strings.Builder, p conversation.Part) {
	uicommon.AppendPartText(b, p, uicommon.ImageAlways)
}

// preview 截断工具参数/结果为单行预览（不可信数据只渲染，§9）。
// 先剥控制序列与非法 UTF-8（审查修复：Windows cmd 输出常为 GBK——其中 0x9B 是
// 8 位 C1 CSI 引导符，直通终端会被解析成 ANSI 擦除序列，把转写区前几行清掉；
// 与 uitui.preview 同算法，两前端出口一致）。
func preview(b []byte) string {
	s := strings.TrimSpace(sanitizeControl(string(b)))
	r := []rune(s)
	if len(r) > toolPreviewLen {
		return string(r[:toolPreviewLen]) + "…"
	}
	return s
}

// sanitizeControl 剥除转义序列与控制字符（保留 \n\t；§9 不可信数据只渲染）。
// 实现在 internal/adapter/uicommon，四个消费方共用。
func sanitizeControl(s string) string {
	return uicommon.SanitizeControl(s, uicommon.KeepLayout)
}
