package conversation

import (
	"errors"
	"testing"
)

func injectParts(source string, trust InjectTrust, text string) *InjectPart {
	return &InjectPart{Source: source, Trust: trust, Parts: textParts(text)}
}

func partInject(p *InjectPart) Part { return Part{Kind: PartInject, Inject: p} }

// TestAssistantInjectPartValid 轮内注入分片可出现在开头、多枚与穿插位置；
// 节点只要还有非注入产出就合法。
func TestAssistantInjectPartValid(t *testing.T) {
	useFixedClock(t)
	c := New(NewID(), "t")
	u := mustAppend(t, c, RoleUser, "u")
	before := len(c.nodes)
	msg := mustCommit(t, c, Message{
		ID: NewMessageID(), Parent: u.ID, Role: RoleAssistant, Outcome: OutcomeDone,
		Content: []Part{
			partInject(injectParts("job:j1", TrustHost, "完成报告")),
			{Kind: PartText, Text: "开始处理"},
			partInject(injectParts("tool:think", TrustExternal, "补充上下文")),
			{Kind: PartText, Text: "收尾"},
		},
		CreatedAt: nowFunc(),
	})
	if len(msg.Content) != 4 || c.Head != msg.ID || len(c.nodes) != before+1 {
		t.Fatalf("node = %+v，提交后状态不对", msg)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// TestAssistantOnlyInjectRejected 只有注入分片、没有任何模型产出的节点非法。
func TestAssistantOnlyInjectRejected(t *testing.T) {
	useFixedClock(t)
	c := New(NewID(), "t")
	u := mustAppend(t, c, RoleUser, "u")
	before := len(c.nodes)
	err := c.AppendCommitted(Message{
		ID: NewMessageID(), Parent: u.ID, Role: RoleAssistant, Outcome: OutcomeDone,
		Content:   []Part{partInject(injectParts("job:j1", TrustHost, "只有注入"))},
		CreatedAt: nowFunc(),
	})
	if !errors.Is(err, ErrInvalidNode) {
		t.Fatalf("err = %v，want ErrInvalidNode", err)
	}
	if len(c.nodes) != before {
		t.Fatal("失败不得入树")
	}
}

// TestInjectPartRoleRestriction 轮内注入分片只允许出现在 assistant 节点。
func TestInjectPartRoleRestriction(t *testing.T) {
	useFixedClock(t)
	c := New(NewID(), "t")
	u := mustAppend(t, c, RoleUser, "u")
	before := len(c.nodes)
	bad := []Message{
		{ID: NewMessageID(), Parent: u.ID, Role: RoleUser, Content: []Part{partInject(injectParts("job:j1", TrustHost, "x"))}, CreatedAt: nowFunc()},
		{ID: NewMessageID(), Parent: u.ID, Role: RoleSystem, Content: []Part{partInject(injectParts("job:j1", TrustHost, "x"))}, CreatedAt: nowFunc()},
		{ID: NewMessageID(), Parent: u.ID, Role: RoleInject, Content: []Part{partInject(injectParts("job:j1", TrustHost, "x"))}, Source: "job:j1", CreatedAt: nowFunc()},
	}
	for _, m := range bad {
		if err := c.AppendCommitted(m); !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("role %s: err = %v，want ErrInvalidNode", m.Role, err)
		}
		if len(c.nodes) != before {
			t.Fatalf("role %s: 失败不得入树", m.Role)
		}
	}
}

// TestInjectPartPayloadValidation 注入分片载荷形态：缺载荷、空包、内层禁带类型、
// 内层签名与嵌套注入分片一律拒绝。
func TestInjectPartPayloadValidation(t *testing.T) {
	useFixedClock(t)
	c := New(NewID(), "t")
	u := mustAppend(t, c, RoleUser, "u")
	before := len(c.nodes)
	bad := []struct {
		name string
		part Part
	}{
		{"missing payload", Part{Kind: PartInject}},
		{"empty parts", Part{Kind: PartInject, Inject: &InjectPart{Source: "job:j1"}}},
		{"nested thinking", partInject(&InjectPart{Source: "job:j1", Parts: []Part{{Kind: PartThinking, Text: "t"}}})},
		{"nested tool", partInject(&InjectPart{Source: "job:j1", Parts: []Part{{Kind: PartTool, Tool: &ToolPart{CallID: "c", Name: "n"}}}})},
		{"nested server", partInject(&InjectPart{Source: "job:j1", Parts: []Part{{Kind: PartServer, Server: &ServerPart{Raw: []byte(`{}`)}}}})},
		{"nested inject", partInject(&InjectPart{Source: "job:j1", Parts: []Part{partInject(injectParts("x", TrustHost, "y"))}})},
		{"nested signature", partInject(&InjectPart{Source: "job:j1", Parts: []Part{{Kind: PartText, Text: "x", Signature: "sig"}}})},
		{"inject payload on text part", Part{Kind: PartText, Text: "x", Inject: injectParts("job:j1", TrustHost, "y")}},
	}
	for _, tc := range bad {
		err := c.AppendCommitted(Message{
			ID: NewMessageID(), Parent: u.ID, Role: RoleAssistant, Outcome: OutcomeDone,
			Content:   []Part{tc.part, {Kind: PartText, Text: "产出"}},
			CreatedAt: nowFunc(),
		})
		if !errors.Is(err, ErrInvalidNode) {
			t.Fatalf("%s: err = %v，want ErrInvalidNode", tc.name, err)
		}
		if len(c.nodes) != before {
			t.Fatalf("%s: 失败不得入树", tc.name)
		}
	}
	if err := ValidateInjectParts([]Part{
		{Kind: PartText, Text: "a"},
		{Kind: PartImage, Ref: &BlobRef{Hash: "h", MIME: "image/png"}},
		{Kind: PartAudio, Transcript: "t"},
		{Kind: PartDoc, Text: "d"},
	}); err != nil {
		t.Fatalf("合法内层分片被拒: %v", err)
	}
}

// TestInjectPartDeepCopy 分片拷贝必须深拷 InjectPart 及其内层分片：改原对象不污染树内副本。
func TestInjectPartDeepCopy(t *testing.T) {
	orig := []Part{partInject(injectParts("job:j1", TrustHost, "原文"))}
	cp := cloneParts(orig)
	if len(cp) != 1 || cp[0].Inject == nil || cp[0].Inject == orig[0].Inject {
		t.Fatalf("InjectPart 未深拷贝: %+v", cp)
	}
	if len(cp[0].Inject.Parts) != 1 || cp[0].Inject.Parts[0].Text != "原文" {
		t.Fatalf("内层分片不正确: %+v", cp[0].Inject.Parts)
	}
	orig[0].Inject.Parts[0].Text = "被改"
	orig[0].Inject.Source = "tool:x"
	orig[0].Inject.Parts = append(orig[0].Inject.Parts, Part{Kind: PartText, Text: "追加"})
	if cp[0].Inject.Source != "job:j1" || len(cp[0].Inject.Parts) != 1 || cp[0].Inject.Parts[0].Text != "原文" {
		t.Fatalf("改原对象污染了副本: %+v", cp[0].Inject)
	}
}
