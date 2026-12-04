package app

// diagramfix_test.go 图错回写（MERMAID-2）：扫描、闸门、关掉开关三条线。
//
// 用假体检器而不是真 mermaid：app 这一层要验的是「什么时候写、写几次、写什么」，
// 「mermaid 认不认这段语法」是 adapter/diagram 自己的测试。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeLint 包含 BAD 的源码算解析失败，其余通过。
type fakeLint struct{ calls int }

func (f *fakeLint) Lint(src string) error {
	f.calls++
	if strings.Contains(src, "BAD") {
		return errors.New("flowchart: line 2: empty node declaration")
	}
	return nil
}

// newDiagramSession 造会话：llm 依次吐出给定回答，体检器可关。
func newDiagramSession(t *testing.T, off bool, streams ...*scriptStream) (*Session, *fakeLint) {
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
		DiagramLint: lint, DiagramRepairOff: off,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, lint
}

// diagramRepairs 当前路径上宿主写下的图回写节点。
func diagramRepairs(s *Session) []conversation.Message {
	var out []conversation.Message
	for _, m := range s.Current().Path() {
		if m.Role == conversation.RoleInject && m.Source == "diagram" {
			out = append(out, m)
		}
	}
	return out
}

// wakeTurn 模拟空闲唤醒：排空 + 若欠一轮就跑。
func wakeTurn(t *testing.T, s *Session) {
	t.Helper()
	if _, err := s.Handle(context.Background(), port.UserInput{Wake: true}); err != nil {
		t.Fatalf("wake: %v", err)
	}
}

const badDiagramReply = "看这张图：\n\n```mermaid\nflowchart TB\n  BAD node\n```\n"

// TestDiagramRepairStopsAfterTwo 连续写错时回写两次就停手，不再追加节点。
func TestDiagramRepairStopsAfterTwo(t *testing.T) {
	s, _ := newDiagramSession(t, false,
		textStream(badDiagramReply),
		textStream(badDiagramReply),
		textStream(badDiagramReply),
	)
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if n := len(diagramRepairs(s)); n != 1 {
		t.Fatalf("第一轮后回写 %d 条，want 1", n)
	}
	wakeTurn(t, s) // 第二轮（模型又写错）
	if n := len(diagramRepairs(s)); n != 2 {
		t.Fatalf("第二轮后回写 %d 条，want 2", n)
	}
	wakeTurn(t, s) // 第三轮：已达上限，不应再加
	if n := len(diagramRepairs(s)); n != 2 {
		t.Fatalf("第三轮后回写 %d 条，want 仍为 2（上限）", n)
	}
}

// TestDiagramRepairBodyCarriesLocation 回写正文要带块序号、行号与解析器给的原因。
func TestDiagramRepairBodyCarriesLocation(t *testing.T) {
	s, _ := newDiagramSession(t, false, textStream(badDiagramReply))
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	reps := diagramRepairs(s)
	if len(reps) != 1 {
		t.Fatalf("回写 %d 条，want 1", len(reps))
	}
	var text string
	for _, p := range reps[0].Content {
		if p.Kind == conversation.PartText {
			text += p.Text
		}
	}
	for _, want := range []string{"block 1", "line 3", "(flowchart)", "empty node declaration", "stateDiagram-v2"} {
		if !strings.Contains(text, want) {
			t.Fatalf("回写正文缺 %q：\n%s", want, text)
		}
	}
	if reps[0].Trust != conversation.TrustHost {
		t.Fatalf("Trust = %v，want 宿主事实", reps[0].Trust)
	}
	// Trigger 记的是**实际**起没起（D150）：轮末不驱动，所以这里为 false；
	// 真正起轮靠 runTurn 末尾那一次空闲唤醒。断言这一点，免得有人把语义改回「意图」。
	if reps[0].Trigger {
		t.Fatal("轮末回写的 Trigger 应为 false（记实际发生），起轮由唤醒负责")
	}
}

// TestDiagramRepairOffWritesNothing 关掉开关时一次都不触发，体检器也不该被调用。
func TestDiagramRepairOffWritesNothing(t *testing.T) {
	s, lint := newDiagramSession(t, true, textStream(badDiagramReply))
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if n := len(diagramRepairs(s)); n != 0 {
		t.Fatalf("关掉后仍有 %d 条回写", n)
	}
	if lint.calls != 0 {
		t.Fatalf("关掉后体检器被调用 %d 次，want 0", lint.calls)
	}
}

// TestDiagramRepairResetsOnGoodDiagram 图恢复正常后计数归零，下一张错图重新有两次机会。
func TestDiagramRepairResetsOnGoodDiagram(t *testing.T) {
	s, _ := newDiagramSession(t, false,
		textStream(badDiagramReply),
		textStream("这次没画图。"),
		textStream(badDiagramReply),
	)
	ctx := context.Background()
	if _, err := s.Handle(ctx, port.UserInput{Text: "画个流程图"}); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if s.diagAttempts != 1 {
		t.Fatalf("diagAttempts = %d，want 1", s.diagAttempts)
	}
	wakeTurn(t, s) // 模型没再画图
	if s.diagAttempts != 0 {
		t.Fatalf("恢复正常后 diagAttempts = %d，want 0", s.diagAttempts)
	}
	if _, err := s.Handle(ctx, port.UserInput{Text: "再画一个"}); err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	if s.diagAttempts != 1 {
		t.Fatalf("新错图后 diagAttempts = %d，want 1", s.diagAttempts)
	}
}

// TestMermaidFences 围栏识别：认 mermaid、跳过别的语言、跳过未闭合、认 ~~~ 与信息串多余词。
func TestMermaidFences(t *testing.T) {
	text := strings.Join([]string{
		"先看这段：",               // 1
		"```go",               // 2 非 mermaid
		"fmt.Println(1)",      // 3
		"```",                 // 4
		"  ~~~ mermaid extra", // 5 允许 ≤3 空格缩进与多余信息串
		"flowchart LR",        // 6
		"  A --> B",           // 7
		"  ~~~",               // 8
		"```mermaid",          // 9
		"sequenceDiagram",     // 10
		"  A->>B: hi",         // 11
		"```",                 // 12
		"```mermaid",          // 13 未闭合，后面不再算围栏
		"flowchart TB",        // 14
	}, "\n")
	got := mermaidFences(text)
	if len(got) != 2 {
		t.Fatalf("识别到 %d 段，want 2：%+v", len(got), got)
	}
	if got[0].index != 1 || got[0].open != 5 || got[0].kind != "flowchart" {
		t.Fatalf("第一段 = %+v", got[0])
	}
	if !strings.Contains(got[0].src, "A --> B") {
		t.Fatalf("第一段源码 = %q", got[0].src)
	}
	if got[1].index != 2 || got[1].kind != "sequenceDiagram" {
		t.Fatalf("第二段 = %+v", got[1])
	}
}

// TestMermaidFencesIgnoresInlineAndIndented 行内反引号与四空格缩进都不算围栏。
func TestMermaidFencesIgnoresInlineAndIndented(t *testing.T) {
	text := "行内 ```mermaid 不算\n    ```mermaid\n    A-->B\n    ```\n"
	if got := mermaidFences(text); len(got) != 0 {
		t.Fatalf("识别到 %+v，want 空", got)
	}
}

// TestMermaidFencesAliases 与界面侧 mdMermaidLang 同口径：`mmd` 简写与大小写不同的
// Mermaid 都算一张图。两侧判定分裂时，图块按钮的序号会与 /redraw 错开。
func TestMermaidFencesAliases(t *testing.T) {
	text := strings.Join([]string{
		"```mmd",
		"flowchart TB",
		"  A --> B",
		"```",
		"```Mermaid",
		"sequenceDiagram",
		"  A->>B: hi",
		"```",
	}, "\n")
	got := mermaidFences(text)
	if len(got) != 2 {
		t.Fatalf("识别到 %d 段，want 2：%+v", len(got), got)
	}
	if got[0].index != 1 || got[1].index != 2 {
		t.Fatalf("序号 = %d/%d，want 1/2", got[0].index, got[1].index)
	}
}
