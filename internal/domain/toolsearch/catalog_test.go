package toolsearch

// catalog_test.go 三段式目录的算法锁定：命名空间行恒出、pinned 恒出、其余按命名空间
// 轮流放；预算 0 只剩命名空间行与 pinned；complete() 判定完整度。

import (
	"strings"
	"testing"
)

// entries 一组目录条目：两个裸名（一个 pinned）+ 一个 MCP 域三条。
func catalogEntriesFixture() []CatalogEntry {
	return []CatalogEntry{
		{Path: "file_read", Signature: "tools.file_read(path=...)", Summary: "Read a file.", Pinned: true},
		{Path: "job_start", Signature: "tools.job_start(command=...)", Summary: "Start a background job."},
		{Path: "mcp:github:create_issue", Signature: "tools.mcp:github:create_issue()", Summary: "Create an issue."},
		{Path: "mcp:github:list_issues", Signature: "tools.mcp:github:list_issues()", Summary: "List issues."},
		{Path: "mcp:slack:list_channels", Signature: "tools.mcp:slack:list_channels()", Summary: "List channels."},
	}
}

// TestCatalogCompleteWhenBudgetFits 预算足够时目录列全，complete() 为真。
func TestCatalogCompleteWhenBudgetFits(t *testing.T) {
	cat := BuildCatalog(catalogEntriesFixture(), 10_000)
	if !cat.Complete() {
		t.Fatalf("shown = %d total = %d，预算足够应列全", cat.Shown, cat.Total)
	}
	if cat.Total != 5 {
		t.Fatalf("total = %d, want 5", cat.Total)
	}
	for _, want := range []string{"- (built-in)", "- mcp:github", "- mcp:slack",
		"tools.file_read(path=...)", "tools.mcp:github:list_issues()"} {
		if !strings.Contains(cat.Text, want) {
			t.Fatalf("目录缺 %q：\n%s", want, cat.Text)
		}
	}
}

// TestCatalogBudgetZeroKeepsNamespaceLinesOnly 预算 0：只剩命名空间行与 pinned。
func TestCatalogBudgetZeroKeepsNamespaceLinesOnly(t *testing.T) {
	cat := BuildCatalog(catalogEntriesFixture(), 0)
	if cat.Complete() {
		t.Fatal("预算 0 不该列全")
	}
	// 命名空间行恒出（三个域：裸名、github、slack）。
	for _, want := range []string{"- (built-in) (2 tools)", "- mcp:github (2 tools)", "- mcp:slack (1 tool)"} {
		if !strings.Contains(cat.Text, want) {
			t.Fatalf("命名空间行缺 %q：\n%s", want, cat.Text)
		}
	}
	// pinned 恒出，未 pin 的一条都不出。
	if !strings.Contains(cat.Text, "tools.file_read(path=...)") {
		t.Fatalf("pinned 没列出来：\n%s", cat.Text)
	}
	for _, absent := range []string{"job_start", "create_issue", "list_issues", "list_channels"} {
		if strings.Contains(cat.Text, absent) {
			t.Fatalf("未 pin 且超预算的 %q 出现在目录里：\n%s", absent, cat.Text)
		}
	}
	if cat.Shown != 1 {
		t.Fatalf("shown = %d, want 1（只有 pinned）", cat.Shown)
	}
}

// TestCatalogRoundRobin 预算只够再放一条时，按命名空间轮流放——不会让按字母序
// 靠前的域吃掉全部预算。
func TestCatalogRoundRobin(t *testing.T) {
	entries := []CatalogEntry{
		{Path: "aaa:one", Signature: "tools.aaa:one()", Summary: "One."},
		{Path: "aaa:two", Signature: "tools.aaa:two()", Summary: "Two."},
		{Path: "aaa:three", Signature: "tools.aaa:three()", Summary: "Three."},
		{Path: "bbb:one", Signature: "tools.bbb:one()", Summary: "One."},
	}
	// 预算刚好够放命名空间行 + 一行工具（约 20 tokens），第一个非 pin 行来自 aaa，
	// 第二轮该轮到 bbb 而不是 aaa:two。
	cat := BuildCatalog(entries, 22)
	if cat.Complete() {
		t.Fatalf("预算该不够列全：\n%s", cat.Text)
	}
	if !strings.Contains(cat.Text, "tools.bbb:one()") {
		t.Fatalf("轮转没轮到 bbb：\n%s", cat.Text)
	}
	if strings.Contains(cat.Text, "tools.aaa:two()") {
		t.Fatalf("aaa 吃了第二轮预算（应该轮转）：\n%s", cat.Text)
	}
}

// TestCatalogPinnedNotCountedAgainstBudget pinned 超预算也照列。
func TestCatalogPinnedNotCountedAgainstBudget(t *testing.T) {
	entries := []CatalogEntry{
		{Path: "file_read", Signature: "tools.file_read(path=...)", Summary: "Read a file.", Pinned: true},
		{Path: "file_write", Signature: "tools.file_write(path=...)", Summary: "Write a file.", Pinned: true},
		{Path: "job_start", Signature: "tools.job_start(command=...)", Summary: "Start a job."},
	}
	cat := BuildCatalog(entries, 0)
	for _, want := range []string{"tools.file_read", "tools.file_write"} {
		if !strings.Contains(cat.Text, want) {
			t.Fatalf("pinned %q 该恒列：\n%s", want, cat.Text)
		}
	}
	if strings.Contains(cat.Text, "job_start") {
		t.Fatalf("未 pin 的不该出现：\n%s", cat.Text)
	}
}

// TestCatalogEmpty 空目录：文本为空、complete() 为真（0 == 0，没有「还有没列出的」）。
func TestCatalogEmpty(t *testing.T) {
	cat := BuildCatalog(nil, 800)
	if cat.Text != "" || cat.Total != 0 || cat.Shown != 0 {
		t.Fatalf("空目录 = %+v", cat)
	}
	if !cat.Complete() {
		t.Fatal("空目录该算完整（没有未列出的工具）")
	}
}

// TestCatalogCostRoundsUp 预算换算向上取整：宁可早判定放不下。
func TestCatalogCostRoundsUp(t *testing.T) {
	if got := Cost(""); got != 0 {
		t.Fatalf("空串 = %d, want 0", got)
	}
	if got := Cost("abc"); got != 1 {
		t.Fatalf("3 字节 = %d, want 1（向上取整）", got)
	}
	if got := Cost(strings.Repeat("x", 8)); got != 2 {
		t.Fatalf("8 字节 = %d, want 2", got)
	}
}

// TestCatalogNamespaceLineSingular 单个工具写 "1 tool" 而不是 "1 tools"。
func TestCatalogNamespaceLineSingular(t *testing.T) {
	if got := NamespaceLine("mcp:slack", 1); got != "- mcp:slack (1 tool)" {
		t.Fatalf("got = %q", got)
	}
	if got := NamespaceLine("mcp:slack", 3); got != "- mcp:slack (3 tools)" {
		t.Fatalf("got = %q", got)
	}
	if got := NamespaceLine("", 2); got != "- (built-in) (2 tools)" {
		t.Fatalf("裸名 = %q", got)
	}
}
