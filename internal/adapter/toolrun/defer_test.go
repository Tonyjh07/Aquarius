package toolrun

// defer_test.go 工具折叠（TSC-4）：隐藏、激活追加末尾、按会话隔离、直调提示、目录文本。

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func deferTool(name, desc string) port.Tool {
	return &stubTool{spec: tool.Spec{Name: name, Description: desc}}
}

func deferRunner(t *testing.T, rules map[string]bool, opts []port.Tool) *Runner {
	t.Helper()
	return New(Options{Tools: opts, Defer: rules})
}

// TestDeferNoMatchChangesNothing 规则配了但没有任何工具匹配：工具面与不配规则逐项相同，
// tool_search 也不出现（TSC-4「无折叠时零变化」）。
func TestDeferNoMatchChangesNothing(t *testing.T) {
	tools := []port.Tool{
		deferTool("file_read", "Read a file."),
		deferTool("term_exec", "Run a command."),
	}
	plain := deferRunner(t, nil, tools)
	folded := deferRunner(t, map[string]bool{"mcp:*": true}, tools)
	before, err := plain.Specs(context.Background())
	if err != nil {
		t.Fatalf("plain Specs: %v", err)
	}
	after, err := folded.Specs(context.Background())
	if err != nil {
		t.Fatalf("defer Specs: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("没有匹配时工具面变了：\nbefore %v\nafter  %v", specNames(before), specNames(after))
	}
	cat, err := folded.Catalog(context.Background(), nil)
	if err != nil || cat != "" {
		t.Fatalf("没有隐藏工具时目录应为空，got %q err=%v", cat, err)
	}
}

// TestDeferHidesAndAddsSearch 命中的工具从声明里消失，tool_search 出现在末尾。
func TestDeferHidesAndAddsSearch(t *testing.T) {
	r := deferRunner(t, map[string]bool{"mcp:*": true}, []port.Tool{
		deferTool("file_read", "Read a file."),
		deferTool("mcp:github:list_issues", "List issues."),
		deferTool("mcp:github:create_issue", "Create an issue."),
	})
	specs, err := r.Specs(context.Background())
	if err != nil {
		t.Fatalf("Specs: %v", err)
	}
	names := specNames(specs)
	want := []string{"file_read", ToolSearchTool}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("工具面 = %v，want %v", names, want)
	}
}

// TestDeferExactNameBeatsWildcard 精确名优先于通配：通配折叠整个域，单独一条写 false 的留下。
func TestDeferExactNameBeatsWildcard(t *testing.T) {
	r := deferRunner(t, map[string]bool{
		"mcp:github:*":           true,
		"mcp:github:list_issues": false,
	}, []port.Tool{
		deferTool("mcp:github:list_issues", "List issues."),
		deferTool("mcp:github:create_issue", "Create an issue."),
	})
	specs, err := r.Specs(context.Background())
	if err != nil {
		t.Fatalf("Specs: %v", err)
	}
	names := specNames(specs)
	if names[0] != "list_issues" { // 唯一可见的末段分配短名
		t.Fatalf("精确名 false 的那条应留下并分到短名，names = %v", names)
	}
	for _, n := range names {
		if n == "create_issue" || n == "mcp:github:create_issue" {
			t.Fatalf("通配该折叠 create_issue，names = %v", names)
		}
	}
}

// TestDeferActivateAppendsToEnd 激活后追加到末尾；两次激活幂等；别会话不受影响。
func TestDeferActivateAppendsToEnd(t *testing.T) {
	r := deferRunner(t, map[string]bool{"mcp:*": true}, []port.Tool{
		deferTool("file_read", "Read a file."),
		deferTool("mcp:github:list_issues", "List issues."),
		deferTool("mcp:github:create_issue", "Create an issue."),
	})
	c1, c2 := sessCtx("c1"), sessCtx("c2")
	r.Activate(c1, "mcp:github:list_issues")
	r.Activate(c1, "mcp:github:list_issues") // 幂等

	specs, err := r.Specs(c1)
	if err != nil {
		t.Fatalf("Specs c1: %v", err)
	}
	names := specNames(specs)
	if len(names) != 3 || names[0] != "file_read" || names[2] != ToolSearchTool {
		t.Fatalf("激活后 c1 工具面 = %v，want file_read + 一条激活工具 + tool_search", names)
	}
	if names[1] != "list_issues" && names[1] != "mcp:github:list_issues" {
		t.Fatalf("激活的工具没出现在中间：%v", names)
	}
	// 激活的工具按全名仍然可调：tool_search 给出的是全名。
	if _, err := r.Execute(c1, tool.Call{ID: "x", Name: "mcp:github:list_issues"}); err != nil {
		t.Fatalf("全名调用失败：%v", err)
	}

	other, err := r.Specs(c2)
	if err != nil {
		t.Fatalf("Specs c2: %v", err)
	}
	if got := specNames(other); len(got) != 2 || got[1] != ToolSearchTool {
		t.Fatalf("c2 不该看到 c1 的激活：%v", got)
	}
}

// TestDeferDirectCallHintsSearch 未激活直调：回「先 search」，不是 unknown。
func TestDeferDirectCallHintsSearch(t *testing.T) {
	r := deferRunner(t, map[string]bool{"mcp:*": true}, []port.Tool{
		deferTool("mcp:github:list_issues", "List issues."),
	})
	res, err := r.Execute(sessCtx("c1"), tool.Call{ID: "x", Name: "mcp:github:list_issues"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, ToolSearchTool) || strings.Contains(res.Err, "unknown tool") {
		t.Fatalf("未激活直调回填 = %+v，want 先 search 的提示", res)
	}
	// 激活后同一个调用真的执行。
	r.Activate(sessCtx("c1"), "mcp:github:list_issues")
	res, err = r.Execute(sessCtx("c1"), tool.Call{ID: "y", Name: "mcp:github:list_issues"})
	if err != nil || !res.OK {
		t.Fatalf("激活后应执行，res=%+v err=%v", res, err)
	}
}

// TestDeferDisabledBeatsDefer 禁用优先于折叠：禁用工具既不在目录里，直调也回 unknown。
func TestDeferDisabledBeatsDefer(t *testing.T) {
	r := New(Options{
		Tools:    []port.Tool{deferTool("mcp:github:list_issues", "List issues.")},
		Defer:    map[string]bool{"mcp:*": true},
		Disabled: map[string]bool{"mcp:github:list_issues": true},
	})
	cat, err := r.Catalog(sessCtx("c1"), nil)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if strings.Contains(cat, "list_issues") {
		t.Fatalf("禁用工具不该进目录：%q", cat)
	}
	res, err := r.Execute(sessCtx("c1"), tool.Call{ID: "x", Name: "mcp:github:list_issues"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.OK || !strings.Contains(res.Err, "unknown tool") {
		t.Fatalf("禁用工具应回 unknown，got %+v", res)
	}
}

// TestCatalogOnlyHidden 目录只列隐藏且未激活的工具；全激活后为空。
func TestCatalogOnlyHidden(t *testing.T) {
	r := deferRunner(t, map[string]bool{"mcp:*": true}, []port.Tool{
		deferTool("file_read", "Read a file."),
		deferTool("mcp:github:list_issues", "List issues."),
		deferTool("mcp:slack:list_channels", "List channels."),
	})
	c1 := sessCtx("c1")
	cat, err := r.Catalog(c1, nil)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	for _, want := range []string{"mcp:github", "mcp:slack", "list_issues", "list_channels"} {
		if !strings.Contains(cat, want) {
			t.Fatalf("目录缺 %q：\n%s", want, cat)
		}
	}
	if strings.Contains(cat, "file_read") {
		t.Fatalf("可见工具不该进目录：\n%s", cat)
	}
	r.Activate(c1, "mcp:github:list_issues", "mcp:slack:list_channels")
	cat, err = r.Catalog(c1, nil)
	if err != nil || cat != "" {
		t.Fatalf("全部激活后目录应为空，got %q err=%v", cat, err)
	}
	// 另一个会话仍然看得到（激活集合按会话存）。
	other, err := r.Catalog(sessCtx("c2"), nil)
	if err != nil || other == "" {
		t.Fatalf("c2 应仍有隐藏工具，got %q err=%v", other, err)
	}
}

// TestCatalogBudgetAndPinned 预算 0 只留命名空间行；pinned 不受预算约束。
func TestCatalogBudgetAndPinned(t *testing.T) {
	budget := 0
	r := New(Options{
		Tools: []port.Tool{
			deferTool("mcp:github:list_issues", "List issues."),
			deferTool("mcp:github:create_issue", "Create an issue."),
		},
		Defer:         map[string]bool{"mcp:*": true},
		CatalogTokens: &budget,
		Pinned:        []string{"mcp:github:create_issue"},
	})
	cat, err := r.Catalog(sessCtx("c1"), nil)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if !strings.Contains(cat, "- mcp:github (2 tools)") {
		t.Fatalf("预算 0 仍应有命名空间行：\n%s", cat)
	}
	if !strings.Contains(cat, "create_issue") {
		t.Fatalf("pinned 应恒列：\n%s", cat)
	}
	if strings.Contains(cat, "list_issues") {
		t.Fatalf("预算 0 且未 pin 的工具不该列出：\n%s", cat)
	}
	if !strings.Contains(cat, "Showing 1 of 2") {
		t.Fatalf("目录没列全时应报差集：\n%s", cat)
	}
}

// TestCatalogSkipsExcluded 装配层另行摘掉的工具（manage none 的 context_compact）不进
// 目录：折叠不是它没声明的理由，列出来也搜不到、加载不了。
func TestCatalogSkipsExcluded(t *testing.T) {
	r := New(Options{
		Tools: []port.Tool{
			deferTool("context_compact", "Compact history."),
			deferTool("mcp:github:list_issues", "List issues."),
		},
		Defer: map[string]bool{"*": true},
	})
	cat, err := r.Catalog(sessCtx("c1"), []string{"context_compact"})
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if strings.Contains(cat, "context_compact") {
		t.Fatalf("被另行摘掉的工具不该进目录：\n%s", cat)
	}
	if !strings.Contains(cat, "list_issues") {
		t.Fatalf("其余折叠工具仍应列出：\n%s", cat)
	}
}

// TestCatalogStats 目录规模报告（TSC-5）：tokens 与 pinned/列出行数；全部激活后不适用。
func TestCatalogStats(t *testing.T) {
	budget := 0
	r := New(Options{
		Tools: []port.Tool{
			deferTool("mcp:github:list_issues", "List issues."),
			deferTool("mcp:github:create_issue", "Create an issue."),
		},
		Defer:         map[string]bool{"mcp:*": true},
		CatalogTokens: &budget,
		Pinned:        []string{"mcp:github:create_issue"},
	})
	stats, ok := r.CatalogStats(sessCtx("c1"))
	if !ok || stats.Total != 2 || stats.Shown != 1 || stats.Pinned != 1 || stats.Tokens <= 0 {
		t.Fatalf("stats = %+v ok=%v, want total=2 shown=1 pinned=1 tokens>0", stats, ok)
	}
	r.Activate(sessCtx("c1"), "mcp:github:list_issues", "mcp:github:create_issue")
	if _, ok := r.CatalogStats(sessCtx("c1")); ok {
		t.Fatal("全部激活后目录规模不适用")
	}
}

// TestDeferPTCModeDoesNotFold ptc 档不注册 tool_search、不折叠、不注入目录。
func TestDeferPTCModeDoesNotFold(t *testing.T) {
	rc := &stubTool{spec: tool.Spec{Name: port.RunCodeTool}}
	r := New(Options{Tools: []port.Tool{rc, deferTool("mcp:github:list_issues", "List issues.")},
		Defer: map[string]bool{"mcp:*": true}, PTC: true})
	specs, err := r.Specs(context.Background())
	if err != nil || len(specs) != 1 || specs[0].Name != port.RunCodeTool {
		t.Fatalf("ptc 档工具面 = %v err=%v，只应有 run_code", specNames(specs), err)
	}
	cat, _ := r.Catalog(context.Background(), nil)
	if cat != "" {
		t.Fatalf("ptc 档不该有折叠目录：%q", cat)
	}
}
