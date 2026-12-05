package starlarkrun

// catalog.go 工具目录的预算化呈现（TSC-3）：三段式——命名空间行恒出、pinned 工具
// 恒出、其余工具行按命名空间轮流放，放不下就跳过换下一个。
//
// 三段式抄自 opencode（packages/core/src/codemode/catalog.ts:103 的循环）。理由不是
// 好看：全列会让 MCP 一多就吃掉几万 tokens，全不列则模型不知道有什么可用；轮流放
// 保证每个命名空间都露头，不会因为按字母序排前面的大域把后面的域挤没。

import (
	"sort"
	"strconv"
	"strings"
)

// catalogTokensPerChar token 换算口径：与 internal/app/est.go 的 ascii/4 同源，
// 预算换算不另立规则（否则两处对同一段文本给出不同估算）。
const catalogTokensPerChar = 4

// DefaultCatalogTokens 目录预算缺省值（tools.ptc.catalog_tokens）。
//
// opencode 的缺省是 0（只列命名空间行），本仓情况不同：内置工具 33 个全列约
// 3.7k 字节 ≈ 918 tokens（实测，含命名空间行与每个工具的首句描述）。给 800 会
// 在纯内置场景就截断到 28/33——那既省不下什么，又让模型每次都要先 search。
// 取 1000 是「内置全列、MCP 一多才开始折叠」的分界。
//
// 常挂一堆 MCP 的可以调小；写 0 是 opencode 那档激进配置（只列命名空间行 + pinned）。
const DefaultCatalogTokens = 1000

// DefaultPinned 每轮都可能用、必须恒在目录里的工具。
//
// 挑的是「模型几乎每个任务都要用一次」的那几个：读文件、写文件、改文件、跑命令、
// 等后台任务、搜文件内容。搜索类工具本身不折叠（让模型先搜「搜索工具」再搜东西
// 是两层浪费），所以 file_search / file_grep 也在名单里。
var DefaultPinned = []string{
	"file_read",
	"file_write",
	"file_edit",
	"term_exec",
	"job_wait",
	"file_grep",
}

// catalogEntry 目录里的一行工具。
type catalogEntry struct {
	// path 工具名（含命名空间，如 mcp:github:list_issues）。
	path string
	// signature 调用骨架（tools.<name>(a=..., b=...)）。
	signature string
	// summary 一句话描述（首个句子）。
	summary string
	// pinned 是否恒列。
	pinned bool
}

// catalog 一份生成的目录文本与它的完整度。
type catalog struct {
	// text 目录正文（多行，每行带缩进）。
	text string
	// total 目录里的工具总数。
	total int
	// shown 正文里列出的工具数（含 pinned）。
	shown int
}

// complete 目录是否列全。模型据此决定「直接按名字调」还是「先 search」。
func (c catalog) complete() bool { return c.shown == c.total }

// buildCatalog 生成预算化目录。budget 为 0 表示只列命名空间行与 pinned。
//
// entries 需已按 path 升序（调用方排好；这里再排会掩盖调用方的错序）。
func buildCatalog(entries []catalogEntry, budget int) catalog {
	out := catalog{total: len(entries)}
	if len(entries) == 0 {
		return out
	}
	// 按命名空间分组，组内保传入的 path 序；组的顺序按命名空间名升序。
	order := make([]string, 0, 8)
	groups := make(map[string][]int, 8)
	for i, e := range entries {
		ns, _ := splitCatalogPath(e.path)
		if _, ok := groups[ns]; !ok {
			order = append(order, ns)
		}
		groups[ns] = append(groups[ns], i)
	}
	sort.Strings(order)

	shown := make([]bool, len(entries))
	remaining := budget
	// 命名空间行与 pinned 行先扣预算：两者都恒出，扣完再谈「其余工具行」。
	// pinned 超预算也照列——它们是每轮都要用的，缺了会逼模型每次多一次 search，
	// 反而更贵。
	nsLines := make(map[string]string, len(order))
	for _, ns := range order {
		line := namespaceLine(ns, len(groups[ns]))
		nsLines[ns] = line
		remaining -= catalogCost(line)
	}
	for i, e := range entries {
		if !e.pinned {
			continue
		}
		shown[i] = true
		remaining -= catalogCost(toolLine(e))
	}

	// 其余按命名空间轮流放：每轮每个命名空间放一行，放不下就跳过、下一轮再看。
	// 各域露头的机会均等，不会被按字母序靠前的大域吃掉全部预算。
	cursors := make(map[string]int, len(order))
	for remaining > 0 {
		progressed := false
		for _, ns := range order {
			idx := groups[ns]
			for cursors[ns] < len(idx) {
				i := idx[cursors[ns]]
				cursors[ns]++
				if shown[i] {
					continue // pinned 已列
				}
				line := toolLine(entries[i])
				if catalogCost(line) > remaining {
					continue // 放不下：这一行永远放不下，跳过
				}
				remaining -= catalogCost(line)
				shown[i] = true
				progressed = true
				break // 本轮这个命名空间只放一行
			}
		}
		if !progressed {
			break
		}
	}

	var b strings.Builder
	for _, ns := range order {
		b.WriteString(nsLines[ns])
		b.WriteString("\n")
		for _, i := range groups[ns] {
			if shown[i] {
				b.WriteString(toolLine(entries[i]))
				b.WriteString("\n")
			}
		}
	}
	out.shown = 0
	for _, v := range shown {
		if v {
			out.shown++
		}
	}
	out.text = strings.TrimRight(b.String(), "\n")
	return out
}

// namespaceLine 命名空间行：`- mcp:github (2 tools)`。裸名（host 内置工具）标成
// `(built-in)`——不写的话模型看到一个没有名字的分组，不知道那是哪来的。
func namespaceLine(name string, total int) string {
	if name == "" {
		name = "(built-in)"
	}
	count := "1 tool"
	if total != 1 {
		count = strconv.Itoa(total) + " tools"
	}
	return "- " + name + " (" + count + ")"
}

// toolLine 工具行：签名 + 首句描述。
func toolLine(e catalogEntry) string {
	if e.summary == "" {
		return "  " + e.signature
	}
	return "  " + e.signature + "  // " + e.summary
}

// catalogCost 一段文本折成 tokens（向上取整：宁可早一点判定放不下）。
func catalogCost(text string) int {
	if text == "" {
		return 0
	}
	return (len(text) + catalogTokensPerChar - 1) / catalogTokensPerChar
}

// splitCatalogPath 拆命名空间与末段名（与 toolsearch.SplitPath 同一条规则，
// 但目录层不该为了拆一个名字 import 检索包）。
func splitCatalogPath(path string) (namespace, name string) {
	if i := strings.LastIndexByte(path, ':'); i >= 0 {
		return path[:i], path[i+1:]
	}
	return "", path
}
