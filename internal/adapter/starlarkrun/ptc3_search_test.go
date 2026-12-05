package starlarkrun

// ptc3_search_test.go TSC-2 的形状锁定：脚本内 tools.search 与 Go 侧同源——分页
// 游标自洽、精确命中回单条、namespace 过滤、空结果是 ok=true 而非报错、不占调用
// 配额；describe 认带 tools. 前缀的写法，且与 search 共用同一份目录索引。

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// searchFixture 一份带三级命名空间的目录：内置裸名 + mcp:<server>:<name>。
func searchFixture() *fakeRunner {
	return &fakeRunner{
		specs: []tool.Spec{
			{Name: "term_exec", Description: "Run a shell command in the terminal.", Schema: json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"}}}`)},
			{Name: "file_read", Description: "Read a file from disk.", Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`)},
			{Name: "mcp:github:list_issues", Description: "List issues in a repository.", Schema: tool.NoArgsSchema},
			{Name: "mcp:github:create_issue", Description: "Create an issue in a repository.", Schema: tool.NoArgsSchema},
			{Name: "mcp:slack:list_channels", Description: "List channels in the workspace.", Schema: tool.NoArgsSchema},
			{Name: port.RunCodeTool, Description: "run_code"},
		},
	}
}

// runSearch 跑一段脚本并返回其 JSON 化的返回值。
func runSearch(t *testing.T, code string) string {
	t.Helper()
	f := searchFixture()
	res := runCode(t, f, specsFn(f), code)
	if !res.OK {
		t.Fatalf("脚本失败：%s", res.Err)
	}
	return res.Output
}

// TestSearchNameBeatsDescription 「github issue」命中两条，名字里带 issue 的排前面。
func TestSearchNameBeatsDescription(t *testing.T) {
	out := runSearch(t, `r = tools.search(query="github issue")`+"\n"+
		`return [x["path"] for x in r["items"]]`)
	want := `["mcp:github:list_issues","mcp:github:create_issue"]`
	if out != want {
		t.Fatalf("命中序 = %s, want %s", out, want)
	}
}

// TestSearchPrefixExtension 4 字母以上查询词命中更长词的前缀：term → term_exec。
func TestSearchPrefixExtension(t *testing.T) {
	out := runSearch(t, `r = tools.search(query="term")`+"\n"+
		`return r["items"][0]["path"]`)
	if out != `"term_exec"` {
		t.Fatalf("首条 = %s, want term_exec", out)
	}
}

// TestSearchExactExpression 冒号写法整串精确命中单条；点号写法不是精确命中。
//
// 本仓路径分隔符是冒号（D358 的三级命名空间），点号只当普通分隔符进分词——
// 于是「tools.mcp.slack.list_channels」退化成关键词检索，回多条。这不是缺陷，
// 但必须锁住：哪天有人顺手兼容点号写法，会与「tools.」前缀的精确表冲突。
func TestSearchExactExpression(t *testing.T) {
	out := runSearch(t, `r = tools.search(query="mcp:slack:list_channels")`+"\n"+
		`return [len(r["items"]), r["items"][0]["path"]]`)
	if out != `[1,"mcp:slack:list_channels"]` {
		t.Fatalf("冒号写法 = %s", out)
	}
	out = runSearch(t, `r = tools.search(query="tools.mcp.slack.list_channels")`+"\n"+
		`return len(r["items"]) > 1`)
	if out != `true` {
		t.Fatalf("点号写法 = %s, want 退化成关键词检索（多条）", out)
	}
}

// TestSearchNamespaceFilter namespace 把检索收窄到一个命名空间。
func TestSearchNamespaceFilter(t *testing.T) {
	out := runSearch(t, `r = tools.search(query="issue", namespace="mcp:github")`+"\n"+
		`return [x["path"] for x in r["items"]]`)
	if out != `["mcp:github:list_issues","mcp:github:create_issue"]` {
		t.Fatalf("github 内 = %s", out)
	}
	out = runSearch(t, `r = tools.search(query="issue", namespace="mcp:slack")`+"\n"+
		`return [len(r["items"]), r["remaining"]]`)
	if out != `[0,0]` {
		t.Fatalf("slack 内查 issue = %s, want [0,0]", out)
	}
}

// TestSearchPagination limit/offset 与 remaining/next 自洽。
func TestSearchPagination(t *testing.T) {
	out := runSearch(t, `a = tools.search(query="list", limit=1)`+"\n"+
		`b = tools.search(query="list", limit=1, offset=1)`+"\n"+
		`return [len(a["items"]), a["remaining"], a["next"]["offset"], b["items"][0]["path"]]`)
	// list 命中两条（github list_issues、slack list_channels）。
	if out != `[1,1,1,"mcp:slack:list_channels"]` {
		t.Fatalf("分页 = %s", out)
	}
	// 取完最后一页：remaining 归 0，next 是 None。
	out = runSearch(t, `r = tools.search(query="list", offset=1)`+"\n"+
		`return [r["remaining"], r["next"]]`)
	if out != `[0,null]` {
		t.Fatalf("末页 = %s, want [0,null]", out)
	}
}

// TestSearchEmptyResultIsOK 查不到东西是正常结果：ok=true + 空 items，不是报错。
func TestSearchEmptyResultIsOK(t *testing.T) {
	out := runSearch(t, `r = tools.search(query="zzzznonexistent")`+"\n"+
		`return [r["ok"], len(r["items"]), r["remaining"]]`)
	if out != `[true,0,0]` {
		t.Fatalf("空结果 = %s, want [true,0,0]", out)
	}
}

// TestSearchListsCatalogOnEmptyQuery 空查询列目录（模型想「有什么工具」）。
func TestSearchListsCatalogOnEmptyQuery(t *testing.T) {
	out := runSearch(t, `r = tools.search(limit=100)`+"\n"+
		`return [len(r["items"]), r["items"][0]["path"]]`)
	// 五个可调用工具（run_code 被排除），按 Path 升序首条是 file_read。
	if out != `[5,"file_read"]` {
		t.Fatalf("空查询 = %s", out)
	}
}

// TestSearchItemShape 命中项带 signature，模型可照抄调用形状。
func TestSearchItemShape(t *testing.T) {
	out := runSearch(t, `r = tools.search(query="mcp:slack:list_channels")`+"\n"+
		`return r["items"][0]["signature"]`)
	if out != `"tools.mcp:slack:list_channels()"` {
		t.Fatalf("signature = %s", out)
	}
	out = runSearch(t, `r = tools.search(query="term_exec")`+"\n"+
		`return r["items"][0]["signature"]`)
	if out != `"tools.term_exec(command=...)"` {
		t.Fatalf("带参 signature = %s", out)
	}
}

// TestDescribeAcceptsToolsPrefix describe 认整串调用表达式（与 search 共用索引）。
func TestDescribeAcceptsToolsPrefix(t *testing.T) {
	out := runSearch(t, `d = tools.describe("tools.term_exec")`+"\n"+
		`return [d["ok"], d["name"], d["params"]["command"]["type"]]`)
	if out != `[true,"term_exec","string"]` {
		t.Fatalf("describe 带前缀 = %s", out)
	}
	out = runSearch(t, `d = tools.describe("mcp:github:list_issues")`+"\n"+
		`return [d["ok"], d["name"]]`)
	if out != `[true,"mcp:github:list_issues"]` {
		t.Fatalf("describe 命名空间工具 = %s", out)
	}
}

// TestDescribeUnknownStillFails 未知名字仍回 ok=false（不因共用索引变成空成功）。
func TestDescribeUnknownStillFails(t *testing.T) {
	out := runSearch(t, `d = tools.describe("nope")`+"\n"+
		`return [d["ok"], len(d["error"]) > 0]`)
	if out != `[false,true]` {
		t.Fatalf("未知 describe = %s", out)
	}
}

// TestSearchDoesNotSpendBudget search / describe 都是纯读，不占调用配额。
func TestSearchDoesNotSpendBudget(t *testing.T) {
	f := searchFixture()
	res := runCode(t, f, specsFn(f),
		`tools.search(query="list")`+"\n"+
			`tools.search(query="issue")`+"\n"+
			`tools.describe("term_exec")`+"\n"+
			`return tools.file_read(path="x")["ok"]`)
	if !res.OK {
		t.Fatalf("脚本失败：%s", res.Err)
	}
	// 只有 file_read 那一次真调用进了 Inner。
	if len(f.seen) != 1 || f.seen[0].Name != "file_read" {
		t.Fatalf("Inner 收到 %d 次调用：%+v", len(f.seen), f.seen)
	}
}

// TestSearchExcludesRunCode run_code 不进目录：脚本内不能再跑脚本，检索里也不该出现。
//
// 不能断言「查 run_code 回 0 条」——分词会把它拆成 run / code，命中别的工具描述
// 里的 "Run"，那是正常的关键词命中。要断言的是结果里没有 run_code 这条路径。
func TestSearchExcludesRunCode(t *testing.T) {
	out := runSearch(t, `a = tools.search(query="run_code", limit=100)`+"\n"+
		`b = tools.search(query="tools.run_code", limit=100)`+"\n"+
		`return [any([x["path"] == "run_code" for x in a["items"]]),`+
		` any([x["path"] == "run_code" for x in b["items"]])]`)
	if out != `[false,false]` {
		t.Fatalf("run_code 泄漏进目录：%s", out)
	}
}

var _ = context.Background // 保持导入形状稳定（fixture 可能不用 ctx）
