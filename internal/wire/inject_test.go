package wire

import (
	"encoding/json"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestInjectPartWireProjection 轮内注入分片投影进节点与实时事件线格式。
func TestInjectPartWireProjection(t *testing.T) {
	part := conversation.Part{
		Kind: conversation.PartInject,
		Inject: &conversation.InjectPart{
			Source: "job:j1", Trust: conversation.TrustHost,
			Parts: []conversation.Part{{Kind: conversation.PartText, Text: "报告"}},
		},
	}
	msg := ProjectMessage(conversation.Message{
		ID: "a1", Role: conversation.RoleAssistant,
		Content: []conversation.Part{{Kind: conversation.PartText, Text: "答"}, part},
	})
	if len(msg.Parts) != 2 || msg.Parts[1].Inject == nil ||
		msg.Parts[1].Inject.Source != "job:j1" || msg.Parts[1].Inject.Trust != string(conversation.TrustHost) ||
		len(msg.Parts[1].Inject.Parts) != 1 || msg.Parts[1].Inject.Parts[0].Text != "报告" {
		t.Fatalf("ProjectMessage = %+v", msg.Parts)
	}
	env, ok, err := FromEvent(7, port.InjectPartEvent{MessageID: "a1", Part: conversation.InjectPart{
		Source: "tool:think", Trust: conversation.TrustExternal,
		Parts: []conversation.Part{{Kind: conversation.PartText, Text: "上下文"}},
	}})
	if err != nil || !ok || env.Type != TypeInjectPart {
		t.Fatalf("FromEvent env=%+v ok=%v err=%v", env, ok, err)
	}
	if env.Seq != 7 {
		t.Fatalf("seq = %d, want 7", env.Seq)
	}
	var p Inject
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if p.MessageID != "a1" || p.Source != "tool:think" || len(p.Parts) != 1 || p.Parts[0].Text != "上下文" {
		t.Fatalf("payload = %+v", p)
	}
}
