package uigui

// settings_context_test.go 「对话」页上下文管理/常驻注入、「常规」页图错回写与
// 「工具与 MCP」页折叠名单的装载与采集（UIX 批 2）。写盘形状在 boot 侧测，
// 这里测的是表单两头。

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestChatPageContextForm(t *testing.T) {
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot {
		return SettingsSnapshot{
			Theme: "system", CompactThreshold: 0.7,
			ContextMode: "truncate", ContextStrategy: "tool_first", ContextKeepTurns: 4,
			ContextOffDate:   true,
			DiagramRepairOff: true,
			DeferUnfold:      []string{"mcp:github:list_issues"},
		}
	}})
	f := newSettingsForm(u)

	// 装载：档位、策略、轮数、两个注入开关与总开关都按快照落位。
	if f.ctxMode.value() != "truncate" || f.ctxStrategy.value() != "tool_first" {
		t.Fatalf("装载 = %s/%s", f.ctxMode.value(), f.ctxStrategy.value())
	}
	if f.ctxTurns.Text() != "4" {
		t.Fatalf("保留轮数装载 = %q", f.ctxTurns.Text())
	}
	if !f.ctxNoteOn.Value || f.ctxDateOn.Value || !f.ctxAllOn.Value {
		t.Fatalf("注入开关装载 = note %v date %v all %v", f.ctxNoteOn.Value, f.ctxDateOn.Value, f.ctxAllOn.Value)
	}
	if f.diagramRepair.Value {
		t.Fatal("图错回写已关，复选框应为未勾")
	}
	if got := f.deferUnfold.Text(); got != "mcp:github:list_issues" {
		t.Fatalf("折叠名单装载 = %q", got)
	}

	p, err := f.patch()
	if err != nil {
		t.Fatalf("采集 patch: %v", err)
	}
	if !p.ContextSet || p.ContextMode != "truncate" || p.ContextStrategy != "tool_first" {
		t.Errorf("上下文 patch = %+v", p)
	}
	if p.ContextKeepTurns == nil || *p.ContextKeepTurns != 4 {
		t.Errorf("保留轮数 patch = %v", p.ContextKeepTurns)
	}
	if !p.ContextOffDate || p.ContextOffNote {
		t.Errorf("注入开关 patch = note %v date %v", p.ContextOffNote, p.ContextOffDate)
	}
	if !p.DiagramSet || !p.DiagramRepairOff {
		t.Errorf("图错回写 patch = set %v off %v", p.DiagramSet, p.DiagramRepairOff)
	}
	if !p.DeferSet || len(p.DeferUnfold) != 1 || p.DeferUnfold[0] != "mcp:github:list_issues" {
		t.Errorf("折叠名单 patch = set %v %v", p.DeferSet, p.DeferUnfold)
	}
}

// TestCompactHintByMode 阈值那一行的说明跟着档位换：只有自动压缩档才承诺「超阈值
// 触发压缩」；其余档位如实说明不生效（这是批 2 要修的真实缺陷）。
func TestCompactHintByMode(t *testing.T) {
	wantOn := i18n.Tf("ui.page.chat.compact_hint",
		"min", port.SettingsCompactMin, "max", port.SettingsCompactMax)
	if got := compactHint("compact"); got != wantOn {
		t.Errorf("compact 档提示 = %q, want %q", got, wantOn)
	}
	wantOff := i18n.T("ui.page.chat.compact_hint_off")
	if wantOff == wantOn {
		t.Fatal("两条文案相同，「按档位换文案」没有意义")
	}
	for _, mode := range []string{"none", "truncate"} {
		if got := compactHint(mode); got != wantOff {
			t.Errorf("%s 档提示 = %q, want %q", mode, got, wantOff)
		}
	}
}

// TestSyncCtxToggles 总开关与两个子项的不变量。
func TestSyncCtxToggles(t *testing.T) {
	// 总开关刚打开 → 两个子项全开。
	f := newSettingsFormState()
	f.ctxAllOn.Value = true
	f.ctxAllPrev = false
	f.syncCtxToggles()
	if !f.ctxNoteOn.Value || !f.ctxDateOn.Value {
		t.Errorf("打开总开关后子项 = note %v date %v", f.ctxNoteOn.Value, f.ctxDateOn.Value)
	}

	// 两个子项被逐个关掉 → 总开关随之关。
	f.ctxNoteOn.Value, f.ctxDateOn.Value = false, false
	f.syncCtxToggles()
	if f.ctxAllOn.Value {
		t.Error("子项全关后总开关仍开着")
	}

	// 总开关关着时勾一个子项 → 总开关拨开（子项是更细的开关，不该被总开关压着）。
	f.ctxNoteOn.Value = true
	f.syncCtxToggles()
	if !f.ctxAllOn.Value {
		t.Error("勾了子项但总开关没跟着开")
	}
}
