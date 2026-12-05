// Package toolsearch 的工具目录呈现部分：把条目排成模型可读的三段式目录。
//
// 三段式抄自 opencode（packages/core/src/codemode/catalog.ts:103 的循环）：命名空间行
// 恒出、pinned 工具恒出、其余工具行按命名空间轮流放。理由不是好看——全列会让 MCP 一多
// 就吃掉几万 tokens，全不列则模型不知道有什么可用；轮流放保证每个命名空间都露头，不会
// 因为按字母序排前面的大域把后面的域挤没。
package toolsearch

import (
	"sort"
	"strconv"
	"strings"
)

// TokensPerChar token 换算口径：与 internal/app/est.go 的 ascii/4 同源，预算换算不
// 另立规则（否则两处对同一段文本给出不同估算）。
const TokensPerChar = 4

// DefaultCatalogTokens 目录预算缺省值（tools.ptc.catalog_tokens）。
//
// opencode 的缺省是 0（只列命名空间行），本仓情况不同：内置工具 33 个全列约
// 3.7k 字节 ≈ 918 tokens（实测，含命名空间行与每个工具的首句描述）。给 800 会在
// 纯内置场景就截断到 28/33——那既省不下什么，又让模型每次都要先 search。取 1000
// 是「内置全列、MCP 一多才开始折叠」的分界。
//
// 常挂一堆 MCP 的可以调小；写 0 是 opencode 那档激进配置（只列命名空间行 + pinned）。
const DefaultCatalogTokens = 1000

// DefaultPinned 每轮都可能用、必须恒在目录里的工具。
//
// 挑的是「模型几乎每个任务都要用一次」的那几个：读文件、写文件、改文件、跑命令、等
// 后台任务、搜文件内容。搜索类工具本身不折叠（让模型先搜「搜索工具」再搜东西是两层
// 浪费），所以 file_search / file_grep 也在名单里。
var DefaultPinned = []string{
	"file_read",
	"file_write",
	"file_edit",
	"term_exec",
	"job_wait",
	"file_grep",
}

// CatalogEntry 目录里的一行工具。
type CatalogEntry struct {
	// Path 工具名（含命名空间，如 mcp:github:list_issues）。
	Path string
	// Signature 调用骨架（tools.<name>(a=..., b=...)）。
	Signature string
	// Summary 一句话描述（首个句子）。
	Summary string
	// Pinned 是否恒列。
	Pinned bool
}

// Catalog 一份生成的目录文本与它的完整度。
type Catalog struct {
	// Text 目录正文（多行，每行带缩进）。
	Text string
	// Total 目录里的工具总数。
	Total int
	// Shown 正文里列出的工具数（含 pinned）。
	Shown int
}

// Complete 目录是否列全。模型据此决定「直接按名字调」还是「先 search」。
func (c Catalog) Complete() bool { return c.Shown == c.Total }

// BuildCatalog 生成预算化目录。budget 为 0 表示只列命名空间行与 pinned。
//
// entries 需已按 Path 升序（调用方排好；这里再排会掩盖调用方的错序）。
func BuildCatalog(entries []CatalogEntry, budget int) Catalog {
	out := Catalog{Total: len(entries)}
	if len(entries) == 0 {
		return out
	}
	// 按命名空间分组，组内保传入的 Path 序；组的顺序按命名空间名升序。
	order := make([]string, 0, 8)
	groups := make(map[string][]int, 8)
	for i, e := range entries {
		ns, _ := SplitPath(e.Path)
		if _, ok := groups[ns]; !ok {
			order = append(order, ns)
		}
		groups[ns] = append(groups[ns], i)
	}
	sort.Strings(order)

	shown := make([]bool, len(entries))
	remaining := budget
	// 命名空间行与 pinned 行先扣预算：两者都恒出，扣完再谈「其余工具行」。pinned 超
	// 预算也照列——它们是每轮都要用的，缺了会逼模型每次多一次 search，反而更贵。
	nsLines := make(map[string]string, len(order))
	for _, ns := range order {
		line := NamespaceLine(ns, len(groups[ns]))
		nsLines[ns] = line
		remaining -= Cost(line)
	}
	for i, e := range entries {
		if !e.Pinned {
			continue
		}
		shown[i] = true
		remaining -= Cost(ToolLine(e))
	}

	// 其余按命名空间轮流放：每轮每个命名空间放一行，放不下就跳过、下一轮再看。各域
	// 露头的机会均等，不会被按字母序靠前的大域吃掉全部预算。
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
				line := ToolLine(entries[i])
				if Cost(line) > remaining {
					continue // 放不下：这一行永远放不下，跳过
				}
				remaining -= Cost(line)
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
				b.WriteString(ToolLine(entries[i]))
				b.WriteString("\n")
			}
		}
	}
	out.Shown = 0
	for _, v := range shown {
		if v {
			out.Shown++
		}
	}
	out.Text = strings.TrimRight(b.String(), "\n")
	return out
}

// NamespaceLine 命名空间行：`- mcp:github (2 tools)`。裸名（host 内置工具）标成
// `(built-in)`——不写的话模型看到一个没有名字的分组，不知道那是哪来的。
func NamespaceLine(name string, total int) string {
	if name == "" {
		name = "(built-in)"
	}
	count := "1 tool"
	if total != 1 {
		count = strconv.Itoa(total) + " tools"
	}
	return "- " + name + " (" + count + ")"
}

// ToolLine 工具行：签名 + 首句描述。
func ToolLine(e CatalogEntry) string {
	if e.Summary == "" {
		return "  " + e.Signature
	}
	return "  " + e.Signature + "  // " + e.Summary
}

// Cost 一段文本折成 tokens（向上取整：宁可早一点判定放不下）。
func Cost(text string) int {
	if text == "" {
		return 0
	}
	return (len(text) + TokensPerChar - 1) / TokensPerChar
}
