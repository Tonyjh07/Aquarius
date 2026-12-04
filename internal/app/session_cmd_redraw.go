package app

// session_cmd_redraw.go 手动重画一张图（MERMAID-2 的入口，D368）。
//
// 自动回写只在「这一轮新写的图解析不了」时发生，且连续两次不成即停手；用户看见
// 一张画错却语法合法的图、或者自动回写停手之后想再要一次，就没有入口了。这条命令
// 补的就是这个入口：同一条注入、同一个来源，但由用户点名，不受那两次的闸门约束。

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// execRedraw 重画某条消息里的第 n 个 mermaid 块：`/redraw <id> <n>`。
//
// 只写一条注入、不自己跑轮——注入经空闲唤醒实现，随后由唤醒点起一轮（与自动回写
// 同一机制）。这样点击按钮不会让转写区清屏重放，用户视线停在原处。
func (s *Session) execRedraw(ctx context.Context, cmd port.Command) (string, error) {
	if len(cmd.Args) != 2 {
		return "", errors.New(i18n.T("usage.redraw"))
	}
	idx, err := strconv.Atoi(strings.TrimSpace(cmd.Args[1]))
	if err != nil || idx < 1 {
		return "", errors.New(i18n.T("usage.redraw"))
	}
	id, err := s.resolveNode(cmd.Args[0])
	if err != nil {
		return "", err
	}
	m, ok := s.cur.Find(id)
	if !ok {
		return "", errors.New(i18n.Tf("edit.node_not_in_tree", "id", id))
	}
	var text strings.Builder
	for _, p := range m.Content {
		if p.Kind == conversation.PartText {
			text.WriteString(p.Text)
		}
	}
	fences := mermaidFences(text.String())
	if idx > len(fences) {
		return "", errors.New(i18n.Tf("session.redraw.missing", "n", idx, "total", len(fences)))
	}
	f := fences[idx-1]
	var lintErr error
	if s.diagLint != nil { // 没接体检器也能重画：只是注入里不带解析原因
		lintErr = s.diagLint.Lint(f.src)
	}
	// 用户点名要重画：自动回写的连续计数归零，重画之后仍有两轮自动纠错的机会。
	s.diagAttempts = 0
	trigger := true
	if err := s.Inject(ctx, port.Injection{
		Source:  "diagram",
		Trust:   port.TrustHost, // 用户点按钮是宿主动作，不是外部内容
		Trigger: &trigger,
		Parts:   []conversation.Part{{Kind: conversation.PartText, Text: manualRedrawText(f, lintErr)}},
	}); err != nil {
		return "", err
	}
	if s.wake != nil {
		s.wake()
		return i18n.Tf("session.redraw.queued", "n", idx), nil
	}
	// 没有唤醒通道（无界面的装配）：注入先落树，下一次输入自然带上它。
	if _, _, err := s.drainInjections(ctx, drainBeforeInput); err != nil {
		return "", err
	}
	return i18n.Tf("session.redraw.queued", "n", idx), nil
}

// manualRedrawText 手动重画的注入正文。与自动回写同一份指令，开头换成「用户要求」——
// 模型对「解析失败」和「用户不满意」两种输入的应对不同，措辞不能混。
func manualRedrawText(f diagramFence, lintErr error) string {
	var b strings.Builder
	b.WriteString("The user asked to redraw the diagram in your earlier reply:\n")
	fmt.Fprintf(&b, "- block %d, starts at line %d", f.index, f.open)
	if f.kind != "" {
		fmt.Fprintf(&b, " (%s)", f.kind)
	}
	if lintErr != nil {
		fmt.Fprintf(&b, ": %v\n", lintErr)
	} else {
		b.WriteString("\n")
	}
	b.WriteString("Rewrite only that fenced block and reply with the replacement block alone; " +
		"nothing else in the earlier reply changes. Use flowchart, sequenceDiagram, " +
		"classDiagram, erDiagram or stateDiagram-v2; if the relationship is easier to " +
		"describe in words, say so instead of drawing it.")
	return b.String()
}
