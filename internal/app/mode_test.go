package app

// mode_test.go MODE-1 的结构验收：两形态各跑一遍、每轮恰一条档位行、切档不改前缀、
// 自定义人格没有判据时那行自带一句。行为不自动判分（plan 的验收写的是人工对照表），
// 这里只锁结构，免得假绿。

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestModeResidentPersona resident 形态：三档判据进人格，切档不重写这段。
func TestModeResidentPersona(t *testing.T) {
	got, missing := NewPersonaComposer(PromptSpec{}, RuntimeEnv{}, fixedNow).Compose()
	for _, want := range []string{modePreamble, modeTierText(modeStrict), modeTierText(modeStandard), modeTierText(modeProactive)} {
		if !strings.Contains(got, want) {
			t.Fatalf("resident persona 缺一段判据 %q:\n%s", want, got)
		}
	}
	if len(missing) != 0 {
		t.Fatalf("missing = %v", missing)
	}
}

// TestModeInlinePersona inline 形态：人格里只剩共同前言，分档正文不进 system 前缀。
func TestModeInlinePersona(t *testing.T) {
	got, _ := NewPersonaComposer(PromptSpec{ModeForm: modeFormInline}, RuntimeEnv{}, fixedNow).Compose()
	if !strings.Contains(got, modePreamble) {
		t.Fatalf("inline persona 缺共同前言:\n%s", got)
	}
	for _, tier := range []string{modeStrict, modeStandard, modeProactive} {
		if strings.Contains(got, modeTierText(tier)) {
			t.Fatalf("inline persona 不该带 %s 档正文:\n%s", tier, got)
		}
	}
}

// TestModeStampShapes 尾部三形：常驻指针 / 自带一句 / inline 整段，正文同源。
func TestModeStampShapes(t *testing.T) {
	if got, want := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{}).modeStamp(), "Work mode = B."; got != want {
		t.Fatalf("resident = %q, want %q", got, want)
	}
	// 自定义人格没引 @mode：判据不在人格里，这一行必须自带一句。
	custom := NewPersonaComposer(PromptSpec{Persona: []string{"@default"}}, RuntimeEnv{}, fixedNow)
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{Persona: custom})
	if !a.persona.ModeResident() {
		if got, want := a.modeStamp(), "Work mode = B: "+modeTierShort(modeStandard); got != want {
			t.Fatalf("custom = %q, want %q", got, want)
		}
	} else {
		t.Fatal("未引 @mode 的人格不该报判据常驻")
	}
	// inline：整段正文来自 modeTierText，不另写一份措辞。
	inline := NewPersonaComposer(PromptSpec{ModeForm: modeFormInline}, RuntimeEnv{}, fixedNow)
	b := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{Persona: inline, ModeForm: modeFormInline})
	if got := b.modeStamp(); !strings.HasPrefix(got, "Work mode = B.") || !strings.Contains(got, modeTierText(modeStandard)) {
		t.Fatalf("inline stamp = %q", got)
	}
}

// TestBuildRequestOneModeLine 每轮恰一条档位行，且在最末（缓存红线的位置）。
func TestBuildRequestOneModeLine(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	c := newConv(t)
	req, marks, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	n := 0
	for _, m := range req.Messages {
		if strings.HasPrefix(msgText(m), "Work mode = ") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("档位行 %d 条，want 1：%+v", n, req.Messages)
	}
	if msgText(req.Messages[len(req.Messages)-1]) != "Work mode = B." {
		t.Fatalf("末条不是档位行：%+v", req.Messages[len(req.Messages)-1])
	}
	seen := false
	for _, mk := range marks {
		if mk.Kind == labelMode && mk.Msg == len(req.Messages)-1 {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("marks 缺 mode 段：%+v", marks)
	}
}

// TestModeSwitchNextRequest 切档后下一次装配即变；system 前缀逐字节不变。
func TestModeSwitchNextRequest(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	c := newConv(t)
	before, _, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	a.setModeTier(modeProactive)
	after, _, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if msgText(after.Messages[len(after.Messages)-1]) != "Work mode = C." {
		t.Fatalf("切档后末条 = %q", msgText(after.Messages[len(after.Messages)-1]))
	}
	// 前缀（首条 system）必须一致——这是 resident 形态的全部理由。
	if msgText(before.Messages[0]) != msgText(after.Messages[0]) {
		t.Fatal("切档改动了 system 前缀")
	}
}

// TestExecMode 命令面：无参回显当前档与三档一句话，有参切换，非法值报用法。
func TestExecMode(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	ctx := context.Background()
	out, err := s.execMode(ctx, nil)
	if err != nil || !strings.Contains(out, modeStandard) {
		t.Fatalf("show = %q, %v", out, err)
	}
	out, err = s.execMode(ctx, []string{"c"})
	if err != nil || !strings.Contains(out, modeProactive) {
		t.Fatalf("switch = %q, %v", out, err)
	}
	if s.agent.modeState() != modeProactive {
		t.Fatalf("state = %q, want C", s.agent.modeState())
	}
	if _, err := s.execMode(ctx, []string{"z"}); err == nil {
		t.Fatal("词表外的档位必须报用法")
	}
}

// TestContextReportsMode /context 里有独立一段，标注为工作档位。
func TestContextReportsMode(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	req := port.GenerateRequest{Messages: []port.PromptMessage{
		{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "persona"}}},
		{Role: port.PromptUser, Content: []port.PromptPart{{Kind: port.PromptText, Text: "hi"}}},
		{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "Work mode = C."}}},
	}}
	rep := a.reportFrom(context.Background(), req, []sectionMark{
		{Msg: 0, Part: 0, Kind: labelPersona},
		{Msg: 1, Part: -1, Kind: labelUser},
		{Msg: 2, Part: 0, Kind: labelMode},
	}, true, testTime)
	found := false
	for _, sec := range rep.Sections {
		if sec.Kind == labelMode && sec.Text == "Work mode = C." {
			found = true
		}
	}
	if !found {
		t.Fatalf("sections = %+v", rep.Sections)
	}
}
