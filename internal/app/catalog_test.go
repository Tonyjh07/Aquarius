package app

// catalog_test.go 隐藏工具目录的尾部注入（TSC-4）：注入位置、能力关闭时不注入、空目录
// 不追加、前缀稳定性口径排除它。

import (
	"context"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestDeferredCatalogAppendedLast 目录追加在请求最末，并记下 deferred 标签。
func TestDeferredCatalogAppendedLast(t *testing.T) {
	r := &fakeRunner{catalog: "Hidden tools: mcp:github (2 tools)"}
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{Tools: r}, Config{})
	req, marks, err := a.buildRequestTracked(context.Background(), newConv(t), nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	last := req.Messages[len(req.Messages)-1]
	if got := msgText(last); !strings.Contains(got, "mcp:github") {
		t.Fatalf("末条不是隐藏目录：%q", got)
	}
	seen := false
	for _, mk := range marks {
		if mk.Kind == labelDeferred && mk.Msg == len(req.Messages)-1 {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("marks 缺 deferred 段：%+v", marks)
	}
}

// TestDeferredCatalogSkipped 无隐藏工具（空串）或本轮不发工具清单时不追加。
func TestDeferredCatalogSkipped(t *testing.T) {
	cases := []struct {
		name string
		r    *fakeRunner
		caps port.ModelCaps
	}{
		{"empty catalog", &fakeRunner{}, port.ModelCaps{Tools: true, Reasoning: true, Vision: true}},
		{"tools capability off", &fakeRunner{catalog: "Hidden tools"}, port.ModelCaps{Reasoning: true, Vision: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{Tools: tc.r}, Config{Caps: tc.caps})
			req, marks, err := a.buildRequestTracked(context.Background(), newConv(t), nil)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			for _, mk := range marks {
				if mk.Kind == labelDeferred {
					t.Fatalf("不该出现 deferred 段：%+v", marks)
				}
			}
			for _, m := range req.Messages {
				if strings.Contains(msgText(m), "Hidden tools") {
					t.Fatalf("不该注入目录：%q", msgText(m))
				}
			}
		})
	}
}

// TestPrefixStabilityExcludesDeferred 目录随激活集合变化，但不进前缀稳定性口径。
func TestPrefixStabilityExcludesDeferred(t *testing.T) {
	req, marks := stabilityReq("你是助手", "第一句", "")
	req.Messages = append(req.Messages, port.PromptMessage{
		Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "catalog A"}},
	})
	marks = append(marks, sectionMark{Msg: len(req.Messages) - 1, Part: 0, Kind: labelDeferred})
	flat, ok := flattenSections(&contextSnapshot{req: req, marks: marks})
	if !ok || strings.Contains(flat, "catalog A") {
		t.Fatalf("前缀文本不该含目录（ok=%v）：%q", ok, flat)
	}
}
