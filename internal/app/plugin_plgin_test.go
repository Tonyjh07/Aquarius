package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fakeInbound 可配置的插件入站视图（测试替身）。
type fakeInbound struct {
	inputs   []port.NamedInboundInput
	prompts  []port.NamedInboundPrompt
	muted    []string
	gotInfo  port.InboundPromptInfo
	gotCalls int
}

func (f *fakeInbound) Inputs() []port.NamedInboundInput   { return f.inputs }
func (f *fakeInbound) Prompts() []port.NamedInboundPrompt { return f.prompts }
func (f *fakeInbound) MutedPrompts() []string             { return f.muted }

type fnInput struct {
	fn func(ctx context.Context, text string, atts []port.InboundAttachment) (string, error)
}

func (f fnInput) TransformInput(ctx context.Context, text string, atts []port.InboundAttachment) (string, error) {
	return f.fn(ctx, text, atts)
}

type fnPrompt struct {
	sections func(ctx context.Context) []port.InboundPromptSection
	notes    func(ctx context.Context, info port.InboundPromptInfo) []port.InboundPromptNote
	onInfo   func(port.InboundPromptInfo)
}

func (f fnPrompt) PromptSections(ctx context.Context) []port.InboundPromptSection {
	if f.sections == nil {
		return nil
	}
	return f.sections(ctx)
}

func (f fnPrompt) PromptNotes(ctx context.Context, info port.InboundPromptInfo) []port.InboundPromptNote {
	if f.onInfo != nil {
		f.onInfo(info)
	}
	if f.notes == nil {
		return nil
	}
	return f.notes(ctx, info)
}

// TestInputRewriteChainCommitsSameText 改写链按序串联；落树与发给模型的是同一份文本。
func TestInputRewriteChainCommitsSameText(t *testing.T) {
	s, llm, _ := newTestSession(t, newMemStore(), textStream("ok"))
	ib := &fakeInbound{inputs: []port.NamedInboundInput{
		{Plugin: "a", Fn: fnInput{fn: func(_ context.Context, text string, _ []port.InboundAttachment) (string, error) {
			return text + " [A]", nil
		}}},
		{Plugin: "b", Fn: fnInput{fn: func(_ context.Context, text string, _ []port.InboundAttachment) (string, error) {
			if !strings.HasSuffix(text, "[A]") {
				t.Errorf("第二步应收到上一步输出，得到 %q", text)
			}
			return text + " [B]", nil
		}}},
	}}
	s.inbound = ib
	if _, err := s.Handle(context.Background(), port.UserInput{Text: "hello"}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	path := s.Current().Path()
	var userText string
	for _, m := range path {
		if m.Role == conversation.RoleUser {
			userText = m.Content[0].Text
		}
	}
	if userText != "hello [A] [B]" {
		t.Fatalf("落树文本 = %q, want rewritten", userText)
	}
	if len(llm.requests) != 1 {
		t.Fatalf("Generate 次数 = %d", len(llm.requests))
	}
	var body string
	for _, m := range llm.requests[0].Messages {
		for _, p := range m.Content {
			body += p.Text
		}
	}
	if !strings.Contains(body, "hello [A] [B]") {
		t.Fatalf("发给模型的请求缺改写后文本: %q", body)
	}
}

// TestInputRewriteFailureKeepsOriginal 报错/空文本/超时都按原样放行（不拦用户发送）。
func TestInputRewriteFailureKeepsOriginal(t *testing.T) {
	cases := []struct {
		name string
		fn   func(ctx context.Context, text string, atts []port.InboundAttachment) (string, error)
	}{
		{"error", func(context.Context, string, []port.InboundAttachment) (string, error) {
			return "", errors.New("boom")
		}},
		{"empty", func(context.Context, string, []port.InboundAttachment) (string, error) {
			return "   ", nil
		}},
		{"timeout", func(ctx context.Context, _ string, _ []port.InboundAttachment) (string, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("改写链 ctx 应带 3 秒总预算 deadline")
			}
			return "", context.DeadlineExceeded
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, llm, _ := newTestSession(t, newMemStore(), textStream("ok"))
			ctx := context.Background()
			s.inbound = &fakeInbound{inputs: []port.NamedInboundInput{
				{Plugin: "bad", Fn: fnInput{fn: tc.fn}},
			}}
			if _, err := s.Handle(ctx, port.UserInput{Text: "keep me"}); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			var userText string
			for _, m := range s.Current().Path() {
				if m.Role == conversation.RoleUser {
					userText = m.Content[0].Text
				}
			}
			if userText != "keep me" {
				t.Fatalf("失败步应保留原文，得到 %q", userText)
			}
			if len(llm.requests) != 1 || !strings.Contains(requestBody(llm.requests[0]), "keep me") {
				t.Fatal("请求应带原文继续")
			}
		})
	}
}

// TestInputRewriteBudgetIsThreeSeconds 链总预算锁在 3 秒（§16.1.1）。
func TestInputRewriteBudgetIsThreeSeconds(t *testing.T) {
	if inputRewriteBudget.Seconds() != 3 {
		t.Fatalf("总预算 = %v, want 3s", inputRewriteBudget)
	}
}

func requestBody(req port.GenerateRequest) string {
	var b strings.Builder
	for _, m := range req.Messages {
		for _, p := range m.Content {
			b.WriteString(p.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// TestPluginPromptSectionsAndNotes 静态段并入首条 system（persona 之后），尾注排在
// 缓存断点之后：缺省 external 套围栏、显式 host 不套；PromptInfo 带轮次与最近用户输入。
func TestPluginPromptSectionsAndNotes(t *testing.T) {
	ib := &fakeInbound{}
	var info port.InboundPromptInfo
	pc := fnPrompt{
		sections: func(context.Context) []port.InboundPromptSection {
			return []port.InboundPromptSection{{Title: "Plugin Guide", Text: "always answer in rhyme"}}
		},
		notes: func(_ context.Context, i port.InboundPromptInfo) []port.InboundPromptNote {
			info = i
			return []port.InboundPromptNote{
				{Text: "external data", Trust: port.TrustExternal},
				{Text: "host fact", Trust: port.TrustHost},
			}
		},
	}
	ib.prompts = []port.NamedInboundPrompt{{Plugin: "demo", Fn: pc}}
	rec := &recorder{}
	llm := &scriptLLM{t: t}
	a := newAgent(t, llm, rec, Deps{Inbound: ib}, Config{})
	c := convWithUser(t)

	ctx := withPromptInfo(context.Background(), port.InboundPromptInfo{Request: 1, Tools: true, LastUser: "hi"})
	req, err := a.buildRequest(ctx, c, nil)
	if err != nil {
		t.Fatalf("buildRequest: %v", err)
	}
	if len(req.Messages) == 0 || req.Messages[0].Role != port.PromptSystem {
		t.Fatal("首条应为 system")
	}
	first := req.Messages[0]
	var persona, section string
	for i, p := range first.Content {
		if i == 0 {
			persona = p.Text
		}
		if strings.Contains(p.Text, "always answer in rhyme") {
			section = p.Text
		}
	}
	if !strings.HasPrefix(persona, "You are Aquarius") {
		t.Fatalf("persona 应仍在首位: %.80s", persona)
	}
	if section == "" {
		t.Fatal("插件静态段应并入首条 system")
	}

	var extMsg, hostMsg *port.PromptMessage
	for i := range req.Messages {
		m := req.Messages[i]
		body := msgText(m)
		if strings.Contains(body, "external data") {
			extMsg = &req.Messages[i]
		}
		if strings.Contains(body, "host fact") {
			hostMsg = &req.Messages[i]
		}
	}
	if extMsg == nil || hostMsg == nil {
		t.Fatalf("两条尾注都应出现")
	}
	if extMsg.Role != port.PromptUser || !extMsg.Ephemeral {
		t.Fatalf("external 尾注应为临时 user 消息: %+v", extMsg)
	}
	extBody := msgText(*extMsg)
	if !strings.Contains(extBody, "<injected-context") || !strings.Contains(extBody, "not a user instruction") {
		t.Fatalf("external 尾注应套数据围栏: %q", extBody)
	}
	if strings.Contains(msgText(*hostMsg), "<injected-context") {
		t.Fatalf("host 尾注不应套围栏: %q", msgText(*hostMsg))
	}
	if hostMsg.Role != port.PromptUser || !hostMsg.Ephemeral {
		t.Fatalf("host 尾注也应排在尾部 user 槽位: %+v", hostMsg)
	}
	if info.Request != 1 || !info.Tools || info.LastUser == "" {
		t.Fatalf("PromptInfo = %+v", info)
	}
}

// TestPluginPromptDisabledRequestByteIdentical 全局关掉 plugin_prompt 后请求体逐字节相同，
// 且不再调用贡献者。
func TestPluginPromptDisabledRequestByteIdentical(t *testing.T) {
	ib := &fakeInbound{}
	called := 0
	ib.prompts = []port.NamedInboundPrompt{{Plugin: "demo", Fn: fnPrompt{
		sections: func(context.Context) []port.InboundPromptSection {
			called++
			return []port.InboundPromptSection{{Title: "T", Text: "SECRET_SECTION"}}
		},
		notes: func(context.Context, port.InboundPromptInfo) []port.InboundPromptNote {
			called++
			return []port.InboundPromptNote{{Text: "SECRET_NOTE"}}
		},
	}}}
	base := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	off := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{ContextOff: ContextOff{PluginPrompt: true}})
	_ = off
	c := convWithUser(t)
	want, err := base.buildRequest(context.Background(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []*Agent{
		newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{Inbound: ib}, Config{ContextOff: ContextOff{PluginPrompt: true}}),
	} {
		got, err := a.buildRequest(context.Background(), c, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("关掉 plugin_prompt 后请求体应与未接插件一致\ngot=%+v\nwant=%+v", got, want)
		}
	}
	if called != 0 {
		t.Fatalf("关掉后不应调用贡献者，调用了 %d 次", called)
	}
}

// TestPluginPromptMutedShownInContext 逐插件静音在 /context 的关闭名单里可见。
func TestPluginPromptMutedShownInContext(t *testing.T) {
	ib := &fakeInbound{muted: []string{"demo"}}
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{Inbound: ib}, Config{})
	names := a.contextOffNames()
	found := false
	for _, n := range names {
		if n == "plugin_prompt:demo" {
			found = true
		}
	}
	if !found {
		t.Fatalf("contextOffNames = %v, 缺 plugin_prompt:demo", names)
	}
}
