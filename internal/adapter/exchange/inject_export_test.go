package exchange

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func injectConv(t *testing.T) *conversation.Conversation {
	t.Helper()
	c := conversation.New(conversation.NewID(), "t")
	c.Title = "inject export"
	if _, err := c.Append(conversation.RoleUser, []conversation.Part{{Kind: conversation.PartText, Text: "问"}}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	node := conversation.Message{
		ID: conversation.NewMessageID(), Parent: c.Head, Role: conversation.RoleAssistant,
		Outcome: conversation.OutcomeDone, CreatedAt: c.CreatedAt,
		Content: []conversation.Part{
			{Kind: conversation.PartInject, Inject: &conversation.InjectPart{
				Source: "job:j1", Trust: conversation.TrustHost,
				Parts: []conversation.Part{{Kind: conversation.PartText, Text: "SECRET_INJ"}},
			}},
			{Kind: conversation.PartText, Text: "答"},
		},
	}
	if err := c.AppendCommitted(node); err != nil {
		t.Fatalf("append assistant: %v", err)
	}
	return c
}

// TestInjectPartExport 线性格式带不走轮内注入分片：不伪装成正文，回执如实计丢弃；
// 原生 aqx 往返保留注入分片。
func TestInjectPartExport(t *testing.T) {
	src := injectConv(t)
	var buf bytes.Buffer
	rep, err := exportOne(context.Background(), New(Options{}), src, "openai", &buf)
	if err != nil {
		t.Fatalf("export openai: %v", err)
	}
	if strings.Contains(buf.String(), "SECRET_INJ") {
		t.Fatalf("线性导出不应把注入伪装成正文: %s", buf.String())
	}
	if !strings.Contains(strings.Join(rep.Dropped, " "),
		i18n.Tf("exchange.io.dropped.line", "kind", i18n.T("exchange.io.drop.inject"), "count", 1)) {
		t.Fatalf("回执应说明注入分片未带出: %v", rep.Dropped)
	}

	var native bytes.Buffer
	nrep, err := exportOne(context.Background(), New(Options{}), src, "aqx", &native)
	if err != nil {
		t.Fatalf("export aqx: %v", err)
	}
	if len(nrep.Dropped) != 0 {
		t.Fatalf("原生导出不应丢注入: %v", nrep.Dropped)
	}
	got, _, err := importOne(context.Background(), New(Options{}), bytes.NewReader(native.Bytes()),
		port.ExchangeFormat{Name: "aqx"})
	if err != nil {
		t.Fatalf("import aqx: %v", err)
	}
	found := false
	for _, m := range got.Path() {
		for _, p := range m.Content {
			if p.Kind == conversation.PartInject && p.Inject != nil &&
				p.Inject.Source == "job:j1" && p.Inject.Parts[0].Text == "SECRET_INJ" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("aqx 往返丢了轮内注入分片")
	}
}
