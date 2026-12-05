package toolrun

// toolsearch_tool.go tool_search 工具本体（TSC-4）：折叠目录的检索与激活入口。
//
// 它是个普通 port.Tool（Risk=Allow：纯读本地目录，不碰外部资源），只在有折叠规则时
// 由装配根 Add 进来。激活是副作用——「搜到了就激活」比「搜到后再调一个 activate」
// 少一轮，而模型的典型用法正是「找到就用」。

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/domain/toolsearch"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// toolSearchTool tool_search 的实现：持有 Runner 的引用（要读折叠目录、要写激活集合）。
type toolSearchTool struct {
	r *Runner
}

var _ port.Tool = (*toolSearchTool)(nil)

// newToolSearch 创建 tool_search（Runner 建好后由装配根 Add）。
func newToolSearch(r *Runner) port.Tool { return &toolSearchTool{r: r} }

// Spec 工具声明。描述里写清「搜到就激活」与「激活后直接调」——这是模型唯一的用法线索。
func (t *toolSearchTool) Spec() tool.Spec {
	return tool.Spec{
		Name: ToolSearchTool,
		Description: `Find tools that are not currently declared, by keyword. Matching tools become callable immediately: after this call, call them by the exact name this returns, in the same turn.
The catalog below your tool list is not the whole story — tools that are hidden to save context are found here. Search before telling the user something is unavailable, and never guess a tool name.
Query matches tool names, namespaces and descriptions; an empty query lists the catalog. Results are paginated: use offset with the remaining count to see more.`,
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"query":{"type":"string","description":"Keywords, e.g. \"github issue\". Empty lists the catalog."},` +
			`"namespace":{"type":"string","description":"Restrict to one namespace, e.g. \"mcp:github\"."},` +
			`"limit":{"type":"integer","description":"Page size, default 10."},` +
			`"offset":{"type":"integer","description":"Skip this many results (from a previous remaining/next)."}` +
			`}}`),
		Risk: tool.Safe,
	}
}

// Execute 检索并把命中的名字记进当前会话的激活集合。
func (t *toolSearchTool) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	var args struct {
		Query     string `json:"query"`
		Namespace string `json:"namespace"`
		Limit     int    `json:"limit"`
		Offset    int    `json:"offset"`
	}
	if len(call.Args) > 0 {
		if err := json.Unmarshal(call.Args, &args); err != nil {
			return tool.Result{CallID: call.ID, OK: false,
				Err: "tool_search expects an object with query/namespace/limit/offset"}, nil
		}
	}
	index := t.r.deferredIndex(ctx)
	if index == nil {
		return tool.Result{CallID: call.ID, OK: true, Output: "No tools are hidden right now; every tool is declared."}, nil
	}
	res := index.Search(toolsearch.Query{
		Text:      args.Query,
		Namespace: args.Namespace,
		Limit:     args.Limit,
		Offset:    args.Offset,
	})
	// 命中即激活：模型的下一步几乎总是调用它，多一轮 activate 纯属浪费。
	names := make([]string, 0, len(res.Items))
	for _, h := range res.Items {
		names = append(names, h.Path)
	}
	t.r.Activate(ctx, names...)
	return tool.Result{CallID: call.ID, OK: true, Output: renderSearchResult(res)}, nil
}

// deferredIndex 折叠工具的检索索引（每次现建：目录随会话与插件刷新变化）。
func (r *Runner) deferredIndex(ctx context.Context) *toolsearch.Index {
	specs, err := r.mergedSpecs(ctx)
	if err != nil {
		return nil
	}
	hidden := r.hiddenSpecs(ctx, specs, nil)
	if len(hidden) == 0 {
		return nil
	}
	entries := make([]toolsearch.Entry, 0, len(hidden))
	for _, s := range hidden {
		entries = append(entries, toolsearch.Entry{
			Path:        s.Name,
			Description: s.Description,
			Signature:   "tools." + s.Name,
		})
	}
	return toolsearch.NewIndex(entries)
}

// renderSearchResult 结果渲染：模型读的文本，不是 JSON。
//
// 用文本而不是 JSON：这段只给模型看（不走协议结构），一行一个工具比嵌套 JSON 好读，
// 也省 tokens——JSON 的引号与括号在几十条上就是几百 tokens。
func renderSearchResult(res toolsearch.Result) string {
	if len(res.Items) == 0 {
		return "No tool matched. Try fewer or different keywords, or an empty query to list the catalog."
	}
	var b strings.Builder
	b.WriteString("Now callable (use these names exactly):\n")
	for _, h := range res.Items {
		b.WriteString("  ")
		b.WriteString(h.Path)
		if s := firstSentence(h.Description); s != "" {
			b.WriteString("  // ")
			b.WriteString(s)
		}
		b.WriteString("\n")
	}
	if res.Remaining > 0 && res.Next != nil {
		b.WriteString("More results: ")
		b.WriteString(strconv.Itoa(res.Remaining))
		b.WriteString(" left. Call again with offset=")
		b.WriteString(strconv.Itoa(*res.Next))
		b.WriteString(" to see them.")
	}
	return strings.TrimRight(b.String(), "\n")
}
