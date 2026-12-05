package toolsearch

import (
	"math"
	"strings"
	"testing"
)

// catalog 一组覆盖各类命中的测试条目（名字按本仓的三级命名空间写法）。
func catalog() []Entry {
	return []Entry{
		{Path: "term_exec", Description: "Run a shell command in the terminal and return its output."},
		{Path: "file_read", Description: "Read a file from disk."},
		{Path: "file_write", Description: "Write content to a file."},
		{Path: "file_search", Description: "Search file names by glob pattern."},
		{Path: "file_grep", Description: "Search file contents with a regular expression."},
		{Path: "job_start", Description: "Start a background job.", Params: "command timeout"},
		{Path: "job_wait", Description: "Wait for a background job to finish."},
		{Path: "mcp:github:list_issues", Description: "List issues in a repository."},
		{Path: "mcp:github:create_issue", Description: "Create an issue in a repository."},
		{Path: "mcp:slack:list_channels", Description: "List channels in the workspace."},
		{Path: "mcp:slack:send_message", Description: "Send a message to a channel."},
	}
}

func TestSplitPath(t *testing.T) {
	cases := []struct{ in, ns, name string }{
		{"term_exec", "", "term_exec"},
		{"mcp:github:list_issues", "mcp:github", "list_issues"},
		{"plugin:foo:bar", "plugin:foo", "bar"},
		{"", "", ""},
	}
	for _, c := range cases {
		ns, name := SplitPath(c.in)
		if ns != c.ns || name != c.name {
			t.Errorf("SplitPath(%q) = (%q, %q), want (%q, %q)", c.in, ns, name, c.ns, c.name)
		}
	}
}

// TestNameBeatsDescription 名字命中必须压过只在描述里出现一次的词。
func TestNameBeatsDescription(t *testing.T) {
	ix := NewIndex(catalog())
	res := ix.Search(Query{Text: "grep"})
	if len(res.Items) == 0 || res.Items[0].Path != "file_grep" {
		t.Fatalf("首条 = %v, want file_grep", paths(res.Items))
	}
}

// TestPluralStem 复数查询词能命中单数工具名，反过来也一样。
func TestPluralStem(t *testing.T) {
	ix := NewIndex([]Entry{
		{Path: "mcp:github:list_issue", Description: "List one issue."},
		{Path: "mcp:github:list_issues", Description: "List issues."},
	})
	for _, q := range []string{"issues", "issue"} {
		res := ix.Search(Query{Text: q})
		if len(res.Items) == 0 {
			t.Fatalf("query %q 无命中", q)
		}
	}
}

// TestPrefixExtension 4 字母以上的查询词也匹配更长词的前缀（term → terminal / term_exec）。
func TestPrefixExtension(t *testing.T) {
	ix := NewIndex(catalog())
	res := ix.Search(Query{Text: "term"})
	if len(res.Items) == 0 || res.Items[0].Path != "term_exec" {
		t.Fatalf("首条 = %v, want term_exec", paths(res.Items))
	}
	// 短于 4 字母不扩展：查 "ter" 不该命中 term_exec 的路径（但可能命中描述里的词，
	// 所以只断言不是靠前缀拿到的）。
	if got := ix.Search(Query{Text: "ter"}); len(got.Items) > 0 && got.Items[0].Path == "term_exec" {
		t.Fatalf("3 字母查询不该走前缀扩展，却命中了 %v", paths(got.Items))
	}
}

// TestCamelWholeWord 整个驼峰词也进索引：查 cronjob 能命中 CronJob。
func TestCamelWholeWord(t *testing.T) {
	ix := NewIndex([]Entry{
		{Path: "cron_add", Description: "Add a CronJob to the scheduler."},
		{Path: "cron_list", Description: "List all schedules."},
	})
	res := ix.Search(Query{Text: "cronjob"})
	if len(res.Items) == 0 || res.Items[0].Path != "cron_add" {
		t.Fatalf("首条 = %v, want cron_add", paths(res.Items))
	}
}

// TestExactPath 整串贴进来的调用地址精确返回单条，不被打分排序干扰。
func TestExactPath(t *testing.T) {
	ix := NewIndex(catalog())
	for _, q := range []string{"mcp:slack:list_channels", "tools.mcp:slack:list_channels"} {
		res := ix.Search(Query{Text: q})
		if len(res.Items) != 1 || res.Items[0].Path != "mcp:slack:list_channels" {
			t.Fatalf("query %q → %v, want 单条 mcp:slack:list_channels", q, paths(res.Items))
		}
		if res.Remaining != 0 || res.Next != nil {
			t.Fatalf("精确命中不该有分页游标：remaining=%d next=%v", res.Remaining, res.Next)
		}
	}
}

// TestNamespaceScope 命名空间过滤同时接受带冒号与不带冒号的写法。
func TestNamespaceScope(t *testing.T) {
	ix := NewIndex(catalog())
	for _, ns := range []string{"mcp:github", "mcp:github:list_issues"} {
		res := ix.Search(Query{Text: "list", Namespace: ns})
		for _, h := range res.Items {
			if !inScope(h.Path, ns) {
				t.Fatalf("命名空间 %q 的结果里混进了 %q", ns, h.Path)
			}
		}
	}
	if res := ix.Search(Query{Text: "list", Namespace: "mcp:github"}); len(res.Items) == 0 {
		t.Fatal("mcp:github 下应有 list_issues")
	}
}

// TestPagination 分页游标自洽：remaining 与 next 对得上，末页 next 为空。
func TestPagination(t *testing.T) {
	ix := NewIndex(catalog())
	first := ix.Search(Query{Text: "file", Limit: 2})
	if len(first.Items) != 2 || first.Remaining == 0 || first.Next == nil {
		t.Fatalf("首页 = %d 条 remaining=%d next=%v", len(first.Items), first.Remaining, first.Next)
	}
	if *first.Next != 2 {
		t.Fatalf("next = %d, want 2", *first.Next)
	}
	second := ix.Search(Query{Text: "file", Limit: 2, Offset: *first.Next})
	if second.Remaining != first.Remaining-2 {
		t.Fatalf("remaining 递减不符：%d → %d", first.Remaining, second.Remaining)
	}
	// 游标走到头：不重复、不丢。
	seen := map[string]bool{}
	for off := 0; ; {
		res := ix.Search(Query{Text: "file", Limit: 1, Offset: off})
		for _, h := range res.Items {
			if seen[h.Path] {
				t.Fatalf("%q 在分页里重复出现", h.Path)
			}
			seen[h.Path] = true
		}
		if res.Next == nil {
			break
		}
		off = *res.Next
	}
	if len(seen) != 4 {
		t.Fatalf("分页共取到 %d 条，want 4（file_* 四个）", len(seen))
	}
}

// TestOffsetPastEnd 越界 offset 回空集而不是 panic。
func TestOffsetPastEnd(t *testing.T) {
	ix := NewIndex(catalog())
	res := ix.Search(Query{Text: "file", Offset: 999})
	if len(res.Items) != 0 || res.Remaining != 0 || res.Next != nil {
		t.Fatalf("越界 offset → items=%d remaining=%d next=%v", len(res.Items), res.Remaining, res.Next)
	}
}

// TestEmptyQueryListsAll 空查询按 Path 排序列出全部（模型想「看看有什么」）。
func TestEmptyQueryListsAll(t *testing.T) {
	ix := NewIndex(catalog())
	res := ix.Search(Query{Limit: 100})
	if len(res.Items) != len(catalog()) {
		t.Fatalf("空查询返回 %d 条，want %d", len(res.Items), len(catalog()))
	}
	for i := 1; i < len(res.Items); i++ {
		if res.Items[i-1].Path > res.Items[i].Path {
			t.Fatalf("空查询未按 Path 排序：%q 在 %q 之前", res.Items[i-1].Path, res.Items[i].Path)
		}
	}
}

// TestSeparatorOnlyQuery 全是分隔符的查询退回 Path 序，不回空。
func TestSeparatorOnlyQuery(t *testing.T) {
	ix := NewIndex(catalog())
	res := ix.Search(Query{Text: ":::", Limit: 100})
	if len(res.Items) != len(catalog()) {
		t.Fatalf("分隔符查询返回 %d 条，want 全部 %d 条", len(res.Items), len(catalog()))
	}
}

// TestNoMatch 查不到东西时回空集（不报错），remaining 为 0。
func TestNoMatch(t *testing.T) {
	ix := NewIndex(catalog())
	res := ix.Search(Query{Text: "zzzznonexistent"})
	if len(res.Items) != 0 || res.Remaining != 0 || res.Next != nil {
		t.Fatalf("无命中 → items=%d remaining=%d next=%v", len(res.Items), res.Remaining, res.Next)
	}
}

// TestPrefixNotDoubleCounted 前缀扩展只按 prefixWeight 折算一次，不与精确词命中叠加。
//
// 同一个工具、同一个索引词：查 terminal 是精确词命中（系数 1），查 term 是前缀命中
// （系数 0.3）。两次的 idf、词权重、名字词数完全相同，所以分数比值应当正好是
// prefixWeight——比值偏大就说明前缀项被算了两遍。
func TestPrefixNotDoubleCounted(t *testing.T) {
	ix := NewIndex([]Entry{
		{Path: "terminal_open", Description: "Open a terminal."},
	})
	exactWord := ix.Search(Query{Text: "terminal"})
	prefixWord := ix.Search(Query{Text: "term"})
	if len(exactWord.Items) != 1 || len(prefixWord.Items) != 1 {
		t.Fatalf("精确 %v / 前缀 %v", paths(exactWord.Items), paths(prefixWord.Items))
	}
	ratio := prefixWord.Items[0].Score / exactWord.Items[0].Score
	if math.Abs(ratio-prefixWeight) > 1e-9 {
		t.Fatalf("前缀/精确 = %.6f，want %.1f", ratio, prefixWeight)
	}
}

// TestDescriptionRepetitionRanksHigher 词频项是真的在起作用（反过来锁一遍）。
//
// 与上一条互为对照：如果哪天为了「每词只计一次」把词频压平，这条会红。
func TestDescriptionRepetitionRanksHigher(t *testing.T) {
	ix := NewIndex([]Entry{
		{Path: "alpha", Description: "cache cache cache cache cache cache cache"},
		{Path: "beta", Description: "cache"},
	})
	res := ix.Search(Query{Text: "cache"})
	if len(res.Items) < 2 {
		t.Fatalf("两条都该命中：%v", paths(res.Items))
	}
	if res.Items[0].Path != "alpha" {
		t.Fatalf("首条 = %q, want alpha（描述里出现更多次应更相关）", res.Items[0].Path)
	}
}

// TestBrevityBoost 名字短的在同分下排前面。
func TestBrevityBoost(t *testing.T) {
	ix := NewIndex([]Entry{
		{Path: "list_user_groups", Description: "List users."},
		{Path: "list_users", Description: "List users."},
	})
	res := ix.Search(Query{Text: "users"})
	if len(res.Items) < 2 || res.Items[0].Path != "list_users" {
		t.Fatalf("首条 = %v, want list_users（短名优先）", paths(res.Items))
	}
}

// TestIDFNoDivideByZero 某词命中全部文档时 idf 趋 0，不该出现 NaN 或除零。
func TestIDFNoDivideByZero(t *testing.T) {
	entries := []Entry{
		{Path: "a", Description: "common"},
		{Path: "b", Description: "common"},
	}
	ix := NewIndex(entries)
	res := ix.Search(Query{Text: "common", Limit: 10})
	if len(res.Items) != 2 {
		t.Fatalf("两条都该命中：%v", paths(res.Items))
	}
	for _, h := range res.Items {
		if h.Score != h.Score { // NaN 自比恒 false
			t.Fatalf("%q 的分数是 NaN", h.Path)
		}
	}
}

// TestEmptyCatalog 空目录不 panic，检索恒空。
func TestEmptyCatalog(t *testing.T) {
	ix := NewIndex(nil)
	if ix.Len() != 0 {
		t.Fatalf("Len = %d, want 0", ix.Len())
	}
	if res := ix.Search(Query{Text: "anything"}); len(res.Items) != 0 {
		t.Fatalf("空目录检索返回 %d 条", len(res.Items))
	}
	if res := ix.Search(Query{}); len(res.Items) != 0 {
		t.Fatalf("空目录空查询返回 %d 条", len(res.Items))
	}
}

// TestLookup Lookup 认带 tools. 前缀的写法，未知名回 false。
func TestLookup(t *testing.T) {
	ix := NewIndex(catalog())
	for _, p := range []string{"term_exec", "tools.term_exec"} {
		if e, ok := ix.Lookup(p); !ok || e.Path != "term_exec" {
			t.Fatalf("Lookup(%q) = (%v, %v)", p, e.Path, ok)
		}
	}
	if _, ok := ix.Lookup("nope"); ok {
		t.Fatal("未知名不该命中")
	}
}

// TestStem 复数规则逐条锁住（改动会静默影响召回）。
//
// 规则抄自 opencode 的 `/(?:ss|sh|ch|x|z|us)es$/`，所以 news → new 是预期行为：
// 单看词尾没法区分「复数」与「本身就以 s 结尾的词」，为一个 news 加特例不值当，
// 而 news 也不在工具名里出现。锁住它是因为「改规则会让召回静默变化」。
func TestStem(t *testing.T) {
	cases := map[string]string{
		"settings": "setting",
		"statuses": "status",
		"vms":      "vm",
		"issues":   "issue",
		"classes":  "class",
		"status":   "status",
		"bus":      "bus",
		"is":       "is",
		"news":     "new",
	}
	for in, want := range cases {
		if got := stem(in); got != want {
			t.Errorf("stem(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSplitWords 驼峰只在小写/数字转大写处切（HTTPRequest 不该碎成单字母）。
func TestSplitWords(t *testing.T) {
	cases := map[string]string{
		"listUserGroups": "list user groups",
		"term_exec":      "term exec",
		"HTTPRequest":    "httprequest",
		"CronJob":        "cron job",
		"mcp:github:x":   "mcp github x",
	}
	for in, want := range cases {
		if got := strings.Join(splitWords(in), " "); got != want {
			t.Errorf("splitWords(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSignaturePassthrough 命中结果原样带回 Signature（模型要照抄调用形状）。
func TestSignaturePassthrough(t *testing.T) {
	ix := NewIndex([]Entry{{Path: "x", Description: "thing", Signature: "tools.x(a: string)"}})
	res := ix.Search(Query{Text: "x"})
	if len(res.Items) != 1 || res.Items[0].Signature != "tools.x(a: string)" {
		t.Fatalf("Signature 未透传：%+v", res.Items)
	}
}

// paths 测试断言用的可读输出。
func paths(hits []Hit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Path
	}
	return out
}
