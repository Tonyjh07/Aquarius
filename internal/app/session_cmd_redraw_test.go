package app

// session_cmd_redraw_test.go /redraw（MERMAID-2 手动入口）：注入什么、闸门怎么算、
// 参数不对时怎么报。

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

const goodDiagramReply = "看这张图：\n\n```mermaid\nflowchart TB\n  A --> B\n```\n"

// redrawSession 造一个带唤醒通道的会话（/redraw 走「注入 + 敲唤醒」，与自动回写同路）。
func redrawSession(t *testing.T, woken *int, streams ...*scriptStream) (*Session, *fakeLint) {
	t.Helper()
	rec := &recorder{}
	a, err := New(Deps{
		LLM: &scriptLLM{t: t, streams: streams}, UI: rec,
		IDs: &seqIDs{}, Clock: fixedClock{testTime},
	}, Config{Model: "test-model"})
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}
	lint := &fakeLint{}
	s, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(), Agent: a, IDs: &seqIDs{}, Clock: fixedClock{testTime}, UI: rec,
		DiagramLint: lint,
		Wake:        func() { *woken++ },
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, lint
}

// lastAssistant 路径上最后一条助手消息（重画的对象）。
func lastAssistant(t *testing.T, s *Session) conversation.Message {
	t.Helper()
	path := s.Current().Path()
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].Role == conversation.RoleAssistant {
			return path[i]
		}
	}
	t.Fatal("路径上没有助手消息")
	return conversation.Message{}
}

// TestRedrawInjectsManualRepair /redraw 写一条来源 diagram 的宿主注入并敲一次唤醒；
// 注入正文按「用户要求重画」措辞，不是「解析失败」。
func TestRedrawInjectsManualRepair(t *testing.T) {
	woken := 0
	s, _ := redrawSession(t, &woken, textStream(goodDiagramReply), textStream("重画好了。"))
	ctx := context.Background()
	if _, err := s.Handle(ctx, port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	// 语法合法的图不触发自动回写；手动入口才是这条路径。
	if n := len(diagramRepairs(s)); n != 0 {
		t.Fatalf("自动回写 %d 条，want 0", n)
	}
	target := lastAssistant(t, s)
	out, err := s.Handle(ctx, port.UserInput{Command: &port.Command{
		Name: "redraw", Args: []string{string(target.ID), "1"},
	}})
	if err != nil {
		t.Fatalf("redraw: %v", err)
	}
	if !strings.Contains(out, "1") {
		t.Fatalf("回执应报第几张图：%q", out)
	}
	if woken != 1 {
		t.Fatalf("唤醒 %d 次，want 1", woken)
	}
	// 注入还没落树（唤醒点才排空）——这正是「不清屏重放」的实现方式。
	if n := len(diagramRepairs(s)); n != 0 {
		t.Fatalf("命令点就落了 %d 条，want 0", n)
	}
	wakeTurn(t, s)
	reps := diagramRepairs(s)
	if len(reps) != 1 {
		t.Fatalf("唤醒后注入 %d 条，want 1", len(reps))
	}
	var text string
	for _, p := range reps[0].Content {
		if p.Kind == conversation.PartText {
			text += p.Text
		}
	}
	for _, want := range []string{"user asked to redraw", "block 1", "(flowchart)", "stateDiagram-v2"} {
		if !strings.Contains(text, want) {
			t.Fatalf("注入正文缺 %q：\n%s", want, text)
		}
	}
	if strings.Contains(text, "parse failure") {
		t.Fatalf("语法合法的图不该自称解析失败：\n%s", text)
	}
	if reps[0].Trust != conversation.TrustHost {
		t.Fatalf("Trust = %v，want 宿主事实", reps[0].Trust)
	}
	// 唤醒点驱动，Trigger 记的是实际发生 → true。
	if !reps[0].Trigger {
		t.Fatal("唤醒实现的注入 Trigger 应为 true")
	}
}

// TestRedrawResetsAutoGate 手动重画把自动回写的连续计数归零：用户点名之后，
// 模型仍有两轮自动纠错的机会。
func TestRedrawResetsAutoGate(t *testing.T) {
	woken := 0
	s, _ := redrawSession(t, &woken, textStream(goodDiagramReply), textStream("重画好了。"))
	ctx := context.Background()
	if _, err := s.Handle(ctx, port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	s.diagAttempts = diagramRepairLimit // 假装自动回写已经用满
	target := lastAssistant(t, s)
	if _, err := s.Handle(ctx, port.UserInput{Command: &port.Command{
		Name: "redraw", Args: []string{string(target.ID), "1"},
	}}); err != nil {
		t.Fatalf("redraw: %v", err)
	}
	if s.diagAttempts != 0 {
		t.Fatalf("diagAttempts = %d，want 0", s.diagAttempts)
	}
}

// TestRedrawArgErrors 参数与目标不对时报错，不写注入、不唤醒。
func TestRedrawArgErrors(t *testing.T) {
	woken := 0
	s, _ := redrawSession(t, &woken, textStream(goodDiagramReply), textStream("重画好了。"))
	ctx := context.Background()
	if _, err := s.Handle(ctx, port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	target := lastAssistant(t, s)
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"少参数", []string{string(target.ID)}, i18n.T("usage.redraw")},
		{"序号不是数", []string{string(target.ID), "x"}, i18n.T("usage.redraw")},
		{"序号为 0", []string{string(target.ID), "0"}, i18n.T("usage.redraw")},
		{"超出张数", []string{string(target.ID), "2"}, i18n.Tf("session.redraw.missing", "n", 2, "total", 1)},
		{"节点不存在", []string{"nope", "1"}, "nope"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := s.Handle(ctx, port.UserInput{Command: &port.Command{Name: "redraw", Args: c.args}})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v，want 含 %q", err, c.want)
			}
		})
	}
	if woken != 0 {
		t.Fatalf("出错时不应唤醒：%d 次", woken)
	}
	if n := len(diagramRepairs(s)); n != 0 {
		t.Fatalf("出错时不应写注入：%d 条", n)
	}
}
