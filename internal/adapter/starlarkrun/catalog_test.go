package starlarkrun

// catalog_test.go TSC-3 的形状锁定：三段式目录——命名空间行恒出、pinned 恒出、
// 其余按命名空间轮流放；预算 0 只剩命名空间行与 pinned；目录文本里不出现超预算的
// 未 pin 工具；complete() 决定描述写「目录完整」还是「先 search」。

import (
	"strings"
	"testing"
)

// entries 一组目录条目：两个裸名（一个 pinned）+ 一个 MCP 域三条。
func catalogEntriesFixture() []catalogEntry {
	return []catalogEntry{
		{path: "file_read", signature: "tools.file_read(path=...)", summary: "Read a file.", pinned: true},
		{path: "job_start", signature: "tools.job_start(command=...)", summary: "Start a background job."},
		{path: "mcp:github:create_issue", signature: "tools.mcp:github:create_issue()", summary: "Create an issue."},
		{path: "mcp:github:list_issues", signature: "tools.mcp:github:list_issues()", summary: "List issues."},
		{path: "mcp:slack:list_channels", signature: "tools.mcp:slack:list_channels()", summary: "List channels."},
	}
}

// TestCatalogCompleteWhenBudgetFits 预算足够时目录列全，complete() 为真。
func TestCatalogCompleteWhenBudgetFits(t *testing.T) {
	cat := buildCatalog(catalogEntriesFixture(), 10_000)
	if !cat.complete() {
		t.Fatalf("shown = %d total = %d，预算足够应列全", cat.shown, cat.total)
	}
	if cat.total != 5 {
		t.Fatalf("total = %d, want 5", cat.total)
	}
	for _, want := range []string{"- (built-in)", "- mcp:github", "- mcp:slack",
		"tools.file_read(path=...)", "tools.mcp:github:list_issues()"} {
		if !strings.Contains(cat.text, want) {
			t.Fatalf("目录缺 %q：\n%s", want, cat.text)
		}
	}
}

// TestCatalogBudgetZeroKeepsNamespaceLinesOnly 预算 0：只剩命名空间行与 pinned。
func TestCatalogBudgetZeroKeepsNamespaceLinesOnly(t *testing.T) {
	cat := buildCatalog(catalogEntriesFixture(), 0)
	if cat.complete() {
		t.Fatal("预算 0 不该列全")
	}
	// 命名空间行恒出（三个域：裸名、github、slack）。
	for _, want := range []string{"- (built-in) (2 tools)", "- mcp:github (2 tools)", "- mcp:slack (1 tool)"} {
		if !strings.Contains(cat.text, want) {
			t.Fatalf("命名空间行缺 %q：\n%s", want, cat.text)
		}
	}
	// pinned 恒出，未 pin 的一条都不出。
	if !strings.Contains(cat.text, "tools.file_read(path=...)") {
		t.Fatalf("pinned 没列出来：\n%s", cat.text)
	}
	for _, absent := range []string{"job_start", "create_issue", "list_issues", "list_channels"} {
		if strings.Contains(cat.text, absent) {
			t.Fatalf("未 pin 且超预算的 %q 出现在目录里：\n%s", absent, cat.text)
		}
	}
	if cat.shown != 1 {
		t.Fatalf("shown = %d, want 1（只有 pinned）", cat.shown)
	}
}

// TestCatalogRoundRobin 预算只够再放一条时，按命名空间轮流放——不会让按字母序
// 靠前的域吃掉全部预算。
func TestCatalogRoundRobin(t *testing.T) {
	entries := []catalogEntry{
		{path: "aaa:one", signature: "tools.aaa:one()", summary: "One."},
		{path: "aaa:two", signature: "tools.aaa:two()", summary: "Two."},
		{path: "aaa:three", signature: "tools.aaa:three()", summary: "Three."},
		{path: "bbb:one", signature: "tools.bbb:one()", summary: "One."},
	}
	// 预算刚好够放命名空间行 + 一行工具（约 20 tokens），第一个非 pin 行来自 aaa，
	// 第二轮该轮到 bbb 而不是 aaa:two。
	cat := buildCatalog(entries, 22)
	if cat.complete() {
		t.Fatalf("预算该不够列全：\n%s", cat.text)
	}
	if !strings.Contains(cat.text, "tools.bbb:one()") {
		t.Fatalf("轮转没轮到 bbb：\n%s", cat.text)
	}
	if strings.Contains(cat.text, "tools.aaa:two()") {
		t.Fatalf("aaa 吃了第二轮预算（应该轮转）：\n%s", cat.text)
	}
}

// TestCatalogPinnedNotCountedAgainstBudget pinned 超预算也照列。
func TestCatalogPinnedNotCountedAgainstBudget(t *testing.T) {
	entries := []catalogEntry{
		{path: "file_read", signature: "tools.file_read(path=...)", summary: "Read a file.", pinned: true},
		{path: "file_write", signature: "tools.file_write(path=...)", summary: "Write a file.", pinned: true},
		{path: "job_start", signature: "tools.job_start(command=...)", summary: "Start a job."},
	}
	cat := buildCatalog(entries, 0)
	for _, want := range []string{"tools.file_read", "tools.file_write"} {
		if !strings.Contains(cat.text, want) {
			t.Fatalf("pinned %q 该恒列：\n%s", want, cat.text)
		}
	}
	if strings.Contains(cat.text, "job_start") {
		t.Fatalf("未 pin 的不该出现：\n%s", cat.text)
	}
}

// TestCatalogEmpty 空目录：文本为空、complete() 为真（0 == 0，没有「还有没列出的」）。
func TestCatalogEmpty(t *testing.T) {
	cat := buildCatalog(nil, 800)
	if cat.text != "" || cat.total != 0 || cat.shown != 0 {
		t.Fatalf("空目录 = %+v", cat)
	}
	if !cat.complete() {
		t.Fatal("空目录该算完整（没有未列出的工具）")
	}
}

// TestCatalogCostRoundsUp 预算换算向上取整：宁可早判定放不下。
func TestCatalogCostRoundsUp(t *testing.T) {
	if got := catalogCost(""); got != 0 {
		t.Fatalf("空串 = %d, want 0", got)
	}
	if got := catalogCost("abc"); got != 1 {
		t.Fatalf("3 字节 = %d, want 1（向上取整）", got)
	}
	if got := catalogCost(strings.Repeat("x", 8)); got != 2 {
		t.Fatalf("8 字节 = %d, want 2", got)
	}
}

// TestCatalogNamespaceLineSingular 单个工具写 "1 tool" 而不是 "1 tools"。
func TestCatalogNamespaceLineSingular(t *testing.T) {
	if got := namespaceLine("mcp:slack", 1); got != "- mcp:slack (1 tool)" {
		t.Fatalf("got = %q", got)
	}
	if got := namespaceLine("mcp:slack", 3); got != "- mcp:slack (3 tools)" {
		t.Fatalf("got = %q", got)
	}
	if got := namespaceLine("", 2); got != "- (built-in) (2 tools)" {
		t.Fatalf("裸名 = %q", got)
	}
}

// TestDescriptionSaysCompleteOrNot 描述按 complete() 选文案：列全时说「别猜名字」，
// 没列全时说「先 search，别猜名字」。
func TestDescriptionSaysCompleteOrNot(t *testing.T) {
	// 预算大：列全。
	f := runnerFixture()
	big := 10_000
	desc := New(Deps{Inner: f, AllSpecs: specsFn(f), Limits: Limits{CatalogTokens: &big}}).Spec().Description
	if !strings.Contains(desc, "catalog below is complete") {
		t.Fatalf("列全时该说 complete：\n%s", desc)
	}
	if strings.Contains(desc, "is not complete") {
		t.Fatal("列全时不该说 not complete")
	}
	// 预算 0 且不 pin：只剩命名空间行。
	zero := 0
	desc = New(Deps{Inner: f, AllSpecs: specsFn(f), Limits: Limits{CatalogTokens: &zero, Pinned: []string{}}}).Spec().Description
	if !strings.Contains(desc, "is not complete") {
		t.Fatalf("没列全时该说 not complete：\n%s", desc)
	}
	if !strings.Contains(desc, "never guess a name") {
		t.Fatal("没列全时该提示别猜名字")
	}
	// 数字要具体（几个里列了几个），不能只说「没列全」。
	if !strings.Contains(desc, "shows 0 of 2 tools") {
		t.Fatalf("没写具体数量：\n%s", desc)
	}
}

// TestDescriptionPinnedDefaultInEffect 不配 pinned 时 DefaultPinned 生效：
// 夹具里的工具不在缺省名单里，预算 0 时一条工具行都不出。
func TestDescriptionPinnedDefaultInEffect(t *testing.T) {
	f := runnerFixture()
	zero := 0
	desc := New(Deps{Inner: f, AllSpecs: specsFn(f), Limits: Limits{CatalogTokens: &zero}}).Spec().Description
	if strings.Contains(desc, "tools.echo(") || strings.Contains(desc, "tools.probe(") {
		t.Fatalf("夹具工具不在缺省 pinned 名单里，预算 0 时不该列出：\n%s", desc)
	}
	// 但命名空间行仍在，模型知道有这个域。
	if !strings.Contains(desc, "- (built-in)") {
		t.Fatalf("命名空间行该恒出：\n%s", desc)
	}
}
