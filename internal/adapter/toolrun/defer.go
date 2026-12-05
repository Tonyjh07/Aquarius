package toolrun

// defer.go 工具折叠（TSC-4，native 模式）：把不常用的工具从声明里摘掉，模型用
// tool_search 按关键词找到再激活，激活后追加到列表末尾。
//
// 为什么折叠：Anthropic 的口径是 5 个 MCP server、58 个工具约 55k tokens；本仓内置
// 工具 33 个约 918 tokens，真正会爆的是 MCP。所以缺省折叠 `mcp:*`。
//
// 三条硬约束（照抄会出错的地方）：
//   - 激活集合按会话存：Runner 是装配期单例、多会话共用 byName，挂实例上会串会话；
//   - 激活后追加到**末尾**：插回注册序会让后面所有工具的索引位移，缓存前缀全废；
//   - 无折叠时零变化：不注册 tool_search、不注入尾部段，请求体与不开这个功能逐字节相同。

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/domain/toolsearch"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// ToolSearchTool 折叠目录的检索工具名（TSC-4）。与 PTC 的 tools.search 不同：这是
// 模型可直接调的顶层工具，只在有折叠规则时注册。
const ToolSearchTool = "tool_search"

// deferring 是否真的在折叠（有规则且至少匹配一条）。全 false 的规则等于没配。
func (r *Runner) deferring() bool {
	for _, on := range r.deferRules {
		if on {
			return true
		}
	}
	return false
}

// deferred 这个名字是否该折叠：精确名优先，其次是最长匹配的 `前缀*` 规则。
//
// 精确名优先于通配是有意的：配了 `mcp:*: true` 又想留一个 `mcp:github:*` 不折叠时，
// 写 `"mcp:github:list_issues": false` 就该生效，而不是被通配吞掉。
func (r *Runner) deferred(name string) bool {
	if on, ok := r.deferRules[name]; ok {
		return on
	}
	best, bestLen := false, -1
	for pattern, on := range r.deferRules {
		prefix, ok := strings.CutSuffix(pattern, "*")
		if !ok {
			continue
		}
		if strings.HasPrefix(name, prefix) && len(prefix) > bestLen {
			best, bestLen = on, len(prefix)
		}
	}
	return best
}

// sessionActivated 该会话已激活的折叠工具名（只读快照，调用方持锁）。
func (r *Runner) sessionActivated(id conversation.ID) map[string]bool {
	got := r.activated[id]
	if got == nil {
		return nil
	}
	out := make(map[string]bool, len(got))
	for k, v := range got {
		out[k] = v
	}
	return out
}

// Activate 把名字记进该会话的激活集合。返回是否真的新增（重复激活是幂等的）。
func (r *Runner) Activate(ctx context.Context, names ...string) {
	id, ok := port.SessionIDFrom(ctx)
	if !ok {
		return // 没有会话上下文（设置窗、测试直调）：无处记录，不折叠也就无需激活
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	set := r.activated[id]
	if set == nil {
		set = map[string]bool{}
		r.activated[id] = set
	}
	for _, n := range names {
		set[n] = true
	}
}

// activatedFor 该会话是否已激活这个名字（TSC-4）。ctx 不带会话 ID 时按未激活处理：
// Specs 那边同样看不到激活集合，两边口径必须一致。
func (r *Runner) activatedFor(ctx context.Context, name string) bool {
	id, ok := port.SessionIDFrom(ctx)
	if !ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.activated[id][name]
}

// hiddenSpecs 当前会话下折叠且未激活、也没被装配层另行摘掉的声明（按名升序）：tool_search
// 的索引与尾部目录的共同来源。specs 用全名（短名不参与折叠判定）；excluded 是本轮被别处
// 摘掉的工具名，nil = 不做这层剔除（tool_search 索引与 unit 调用）。
func (r *Runner) hiddenSpecs(ctx context.Context, specs []tool.Spec, excluded map[string]bool) []tool.Spec {
	if !r.deferring() {
		return nil
	}
	id, _ := port.SessionIDFrom(ctx)
	r.mu.Lock()
	active := r.sessionActivated(id)
	r.mu.Unlock()
	out := make([]tool.Spec, 0, 8)
	for _, s := range specs {
		if s.Name == ToolSearchTool || !r.deferred(s.Name) {
			continue
		}
		if active[s.Name] || excluded[s.Name] {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Catalog 实现 port.ToolCatalog（TSC-4）：请求末尾那条「还有什么工具、怎么调出来」。
//
// 只列**折叠且未激活**的工具：可见工具的声明本来就在请求里，重复一遍纯属浪费；激活过的
// 也已经在声明里，不必再提醒。excluded 里的名字不列——那是装配层按别的规则摘掉的工具
// （如 manage none 的 context_compact），列出来模型去 search 也加载不到，是空头承诺。
// 全部激活或没有折叠时返回空串。
func (r *Runner) Catalog(ctx context.Context, excluded []string) (string, error) {
	if r.ptc || !r.deferring() {
		return "", nil
	}
	specs, err := r.mergedSpecs(ctx)
	if err != nil {
		return "", err
	}
	excludedSet := make(map[string]bool, len(excluded))
	for _, n := range excluded {
		excludedSet[n] = true
	}
	hidden := r.hiddenSpecs(ctx, specs, excludedSet)
	if len(hidden) == 0 {
		return "", nil
	}
	cat := r.buildCatalog(hidden)
	var b strings.Builder
	b.WriteString("Some tools are withheld from this request's tool list to save context. ")
	b.WriteString("Call ")
	b.WriteString(ToolSearchTool)
	b.WriteString(" with a query or the exact tool name to load one; once loaded it stays callable for this conversation.\n\n")
	b.WriteString(cat.Text)
	if cat.Complete() {
		b.WriteString("\n\nEvery withheld tool is shown above.")
	} else {
		fmt.Fprintf(&b, "\n\nShowing %d of %d withheld tools; more exist. Search with %s before concluding a tool is missing.",
			cat.Shown, cat.Total, ToolSearchTool)
	}
	return b.String(), nil
}

// CatalogStats 实现 port.ToolCatalogReporter（TSC-5）：/context 那一行的数字。ptc 档与
// 没有折叠时返回 false——那份目录在 run_code 描述里，不归这里报。
func (r *Runner) CatalogStats(ctx context.Context) (port.ToolCatalogStats, bool) {
	if r.ptc || !r.deferring() {
		return port.ToolCatalogStats{}, false
	}
	specs, err := r.mergedSpecs(ctx)
	if err != nil {
		return port.ToolCatalogStats{}, false
	}
	// 视图不掌握本轮「另行摘掉」的名单（那是请求装配期的信息），所以这里按未剔除算；
	// 与真实尾部目录最多差几行，数值仍是同一量级。
	hidden := r.hiddenSpecs(ctx, specs, nil)
	if len(hidden) == 0 {
		return port.ToolCatalogStats{}, false
	}
	cat := r.buildCatalog(hidden)
	pinned := 0
	for _, s := range hidden {
		if r.isPinned(s.Name) {
			pinned++
		}
	}
	return port.ToolCatalogStats{
		Tokens: toolsearch.Cost(cat.Text),
		Pinned: pinned,
		Shown:  cat.Shown,
		Total:  cat.Total,
	}, true
}

// isPinned 目录恒列名单判定（与 buildCatalog 用同一份 r.pinned）。
func (r *Runner) isPinned(name string) bool {
	for _, n := range r.pinned {
		if n == name {
			return true
		}
	}
	return false
}

// buildCatalog 把隐藏声明折成三段式目录（TSC-4）。pinned 名单只影响目录里的恒列与
// 预算分配，不改变折叠本身。
func (r *Runner) buildCatalog(specs []tool.Spec) toolsearch.Catalog {
	pinned := make(map[string]bool, len(r.pinned))
	for _, n := range r.pinned {
		pinned[n] = true
	}
	entries := make([]toolsearch.CatalogEntry, 0, len(specs))
	for _, s := range specs {
		entries = append(entries, toolsearch.CatalogEntry{
			Path:      s.Name,
			Signature: "tools." + s.Name,
			Summary:   firstSentence(s.Description),
			Pinned:    pinned[s.Name],
		})
	}
	budget := r.catalogTokens
	if budget < 0 {
		budget = toolsearch.DefaultCatalogTokens
	}
	return toolsearch.BuildCatalog(entries, budget)
}

// activateHint 未激活直调折叠工具时的回填：名字在目录里、不在当前声明里，先 search
// 再调（TSC-4）。不用「unknown tool」——那会让模型以为工具不存在，然后放弃或编名字。
func activateHint(name string) string {
	return fmt.Sprintf("%s is in the hidden catalog, not in your current tool list. Call %s with query %q to load it, then call it in the same turn.",
		name, ToolSearchTool, name)
}

// firstSentence 描述压成一行（目录每工具只给一句）。
func firstSentence(desc string) string {
	if i := strings.IndexByte(desc, '\n'); i >= 0 {
		desc = desc[:i]
	}
	if i := strings.Index(desc, ". "); i >= 0 {
		desc = desc[:i+1]
	}
	return strings.TrimSpace(desc)
}
