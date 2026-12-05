package starlarkrun

// catalog.go 目录生成的适配层：把工具声明折成 toolsearch.CatalogEntry，渲染交给
// domain 层（TSC-3）。三段式算法与预算口径在 toolsearch/catalog.go，PTC 与 native
// 两条呈现路径共用同一份，免得两处各写一遍、改一处忘另一处。

import (
	"sort"

	"github.com/Tonyjh07/Aquarius/internal/domain/toolsearch"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// catalogEntries 全量声明 → 目录条目（按 Path 升序，BuildCatalog 要求）。
func (t *ptcTool) catalogEntries() []toolsearch.CatalogEntry {
	specs := t.d.AllSpecs()
	pinned := make(map[string]bool, len(t.lim.Pinned))
	for _, name := range t.lim.Pinned {
		pinned[name] = true
	}
	out := make([]toolsearch.CatalogEntry, 0, len(specs))
	for _, s := range specs {
		if s.Name == port.RunCodeTool {
			continue // 脚本内不能再跑脚本（递归既绕权限又无意义）
		}
		out = append(out, toolsearch.CatalogEntry{
			Path:      s.Name,
			Signature: "tools." + s.Name + specSignature(s),
			Summary:   firstSentence(s.Description),
			Pinned:    pinned[s.Name],
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// catalog 当前目录（预算化）。
func (t *ptcTool) catalog() toolsearch.Catalog {
	return toolsearch.BuildCatalog(t.catalogEntries(), t.lim.catalogBudget())
}
