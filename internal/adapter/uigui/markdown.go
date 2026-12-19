package uigui

// markdown.go 助手正文 markdown 渲染（D65/D66/§15.3）：goldmark（CommonMark，依赖树
// 既有）定稿解析为结构块，渲染期作为消息级复合行进单气泡（D66）——行选（D63）/滚动
// 手势/淡出合成（D62）等行机制零改动复用。行内剥标记保文本（material.Label 单一样式；
// 行内富样式留 richtext 后续增量）；live 草稿不解析（D33「流式原样、定稿渲染」）。

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	gmast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gmeast "github.com/yuin/goldmark/extension/ast"
	gmtext "github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/luo-studio/go-mermaid"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// mdParser CommonMark 解析器 + GFM Table 单项扩展（D325：表格网格渲染；D65 对 GFM
// 其余扩展的否决维持——strikethrough / tasklist 等仍按原文呈现）。
var mdParser = goldmark.New(goldmark.WithExtensions(extension.Table))

// mdKind markdown 结构块种类（解析层中间表示；渲染映射见 UI.mdViews）。
type mdKind int

const (
	mdPara     mdKind = iota // 段落（含 HTML 块的原文行）
	mdHeading                // 标题（level = 1–6）
	mdCode                   // 代码块（围栏/缩进；lang = 语言标签）
	mdListItem               // 列表项（前缀已在 text；level = 嵌套深度，order = 有序编号）
	mdQuote                  // 引用（前缀已在 text）
	mdRule                   // 分隔线
	mdTable                  // 表格（D325：grid 携内容，text 不参与渲染）
	mdMath                   // 块级公式（MATH-1a：text = $$ 之间的 LaTeX 源）
	mdDiagram                // mermaid 图（MERMAID-1：text = 围栏里的图源，lang = mermaid）
)

// mdBlock markdown 结构块。
type mdBlock struct {
	kind  mdKind
	text  string
	level int    // 标题级别 / 列表嵌套深度
	order int    // 有序列表编号（0 = 无序）
	lang  string // 代码块语言标签
	// runs 段内内容序列（MATH-1b）：文本 run 与行内公式 run 交替。nil = 整块一条文本
	// （无 `$`，或该种类不走行内排版）。text 始终是剥标记后的纯文本，复制与回落用。
	runs []mdRun
	// grid 仅表格块使用（D325）：表头 + 表体，单元格已行内剥标记。
	grid *mdGrid
	// note 块脚的一行说明（MERMAID-1：不支持的图类型）。空 = 不画。
	note string
}

// mdRun 段内一段同质内容：math = 行内公式（text 存 LaTeX 源），否则是普通文本。
type mdRun struct {
	text string
	math bool
}

// mdGrid 一张表格（D325）：head 一行、body 若干行，列数以 head 为准（缺列补空）。
type mdGrid struct {
	head []string
	rows [][]string
}

// cols 列数。
func (t *mdGrid) cols() int { return len(t.head) }

// parseMarkdown 源文本 → 结构块（只遍历顶层与列表/引用子树；解析无错误路径，
// 对抗性输入的兜底在 UI.mdViews 的 recover）。
func parseMarkdown(src string) []mdBlock {
	source := []byte(src)
	doc := mdParser.Parser().Parse(gmtext.NewReader(source))
	var blocks []mdBlock
	for c := doc.FirstChild(); c != nil; c = c.NextSibling() {
		blocks = appendBlock(blocks, c, source)
	}
	// 行内公式在此切开（MATH-1b）：放在最后，等引用/列表把前缀拼进 text 之后再切，
	// 免得前缀（`▏ `、`• `）和公式源混在一起判断。没 `$` 的块保持 runs=nil。
	for i := range blocks {
		switch blocks[i].kind {
		case mdPara, mdHeading, mdListItem, mdQuote:
			blocks[i].runs = mdInlineRuns(blocks[i].text)
		}
	}
	return blocks
}

// appendBlock 单个顶层块 → 结构块（列表/引用就地展开为平铺块）。
func appendBlock(blocks []mdBlock, n gmast.Node, src []byte) []mdBlock {
	switch n := n.(type) {
	case *gmast.Heading:
		return append(blocks, mdBlock{kind: mdHeading, level: n.Level,
			text: mdTrimNL(mdInlineText(n, src))})
	case *gmast.Paragraph, *gmast.TextBlock:
		// 独占一段的 $$…$$ 是块级公式（MATH-1a）：markdown 本身没有这条规则，goldmark
		// 把它当普通段落，这里按原文再认一次。
		if tex, ok := mdMathSource(mdCodeLines(n, src)); ok {
			return append(blocks, mdBlock{kind: mdMath, text: tex})
		}
		return append(blocks, mdBlock{kind: mdPara,
			text: mdTrimNL(mdInlineText(n, src))})
	case *gmast.FencedCodeBlock:
		lang := string(n.Language(src))
		text := mdTrimNL(mdCodeLines(n, src))
		// 围栏标 mermaid：认得出图类型就出图块，认不出（mindmap / pie 之类库不支持的）
		// 仍按源码卡显示，另加一行说明——别让用户以为是自己写错了语法（plan 的边界）。
		if mdMermaidLang(lang) && strings.TrimSpace(text) != "" {
			if mermaid.DetectDiagramType(text) != "" {
				return append(blocks, mdBlock{kind: mdDiagram, lang: "mermaid", text: text})
			}
			return append(blocks, mdBlock{kind: mdCode, lang: lang, text: text,
				note: i18n.T("ui.chat.diagram_unsupported")})
		}
		return append(blocks, mdBlock{kind: mdCode, lang: lang, text: text})
	case *gmast.CodeBlock:
		return append(blocks, mdBlock{kind: mdCode, text: mdTrimNL(mdCodeLines(n, src))})
	case *gmast.ThematicBreak:
		return append(blocks, mdBlock{kind: mdRule})
	case *gmast.Blockquote:
		start := len(blocks)
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			blocks = appendBlock(blocks, c, src)
		}
		for i := start; i < len(blocks); i++ {
			switch blocks[i].kind {
			case mdMath, mdDiagram:
				continue // 公式/图源的 text 是原文，加竖线前缀会把它写坏（MATH-1a、MERMAID-1）
			}
			blocks[i].kind = mdQuote
			blocks[i].text = "▏ " + strings.ReplaceAll(blocks[i].text, "\n", "\n▏ ")
		}
		return blocks
	case *gmast.List:
		return mdAppendList(blocks, n, src, 0)
	case *gmeast.Table: // D325：表格 → 网格块（单元格行内剥标记，与正文同一出口）
		return append(blocks, mdParseTable(n, src))
	case *gmast.HTMLBlock: // HTML 块按原文文本行呈现（§9 只渲染不执行）
		return append(blocks, mdBlock{kind: mdPara, text: mdTrimNL(mdCodeLines(n, src))})
	default:
		return blocks
	}
}

// mdParseTable 表格节点 → 网格块（D325）：第一个 TableHeader 是表头，其余 TableBody
// 行按 head 列数取齐（缺列补空串、多列截断）；列对齐声明吞掉不实现（D325 决策 4）。
func mdParseTable(n *gmeast.Table, src []byte) mdBlock {
	t := &mdGrid{}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *gmeast.TableHeader:
			for cc := c.FirstChild(); cc != nil; cc = cc.NextSibling() {
				if cell, ok := cc.(*gmeast.TableCell); ok {
					t.head = append(t.head, mdTrimNL(mdInlineText(cell, src)))
				}
			}
		case *gmeast.TableRow: // goldmark 表体行直接挂 Table 下（无 TableBody 层）
			cells := make([]string, 0, len(t.head))
			for cc := c.FirstChild(); cc != nil; cc = cc.NextSibling() {
				if cell, ok := cc.(*gmeast.TableCell); ok && len(cells) < len(t.head) {
					cells = append(cells, mdTrimNL(mdInlineText(cell, src)))
				}
			}
			for len(cells) < len(t.head) {
				cells = append(cells, "")
			}
			t.rows = append(t.rows, cells)
		}
	}
	return mdBlock{kind: mdTable, grid: t}
}

// mdKeys 该结构块占用的行选键数（D325：表格 = 行 × 列，单元格各自可选；其余恒 1）。
// mdKeys 该块占几枚行选键（表格按格拆，其余一块一枚）。
func mdKeys(b mdBlock) int {
	if b.kind == mdTable && b.grid != nil {
		return (len(b.grid.rows) + 1) * b.grid.cols()
	}
	return 1
}

// mdMermaidLang 围栏语言是不是 mermaid（大小写不敏感；`mmd` 是 mermaid 的老别名，
// 模型偶尔会写）。
func mdMermaidLang(lang string) bool {
	l := strings.ToLower(strings.TrimSpace(lang))
	return l == "mermaid" || l == "mmd"
}

// mdAppendList 列表 → 平铺列表项块（嵌套列表紧随父项、深度缩进；软换行的续行对齐前缀）。
func mdAppendList(blocks []mdBlock, n *gmast.List, src []byte, depth int) []mdBlock {
	num := n.Start
	indent := strings.Repeat("  ", depth)
	for li := n.FirstChild(); li != nil; li = li.NextSibling() {
		var parts []string
		var nested []*gmast.List
		for c := li.FirstChild(); c != nil; c = c.NextSibling() {
			if sub, ok := c.(*gmast.List); ok {
				nested = append(nested, sub)
				continue
			}
			if s := mdTrimNL(mdInlineText(c, src)); s != "" {
				parts = append(parts, s)
			}
		}
		text := strings.Join(parts, "\n")
		if n.IsOrdered() {
			cont := indent + "   "
			blocks = append(blocks, mdBlock{kind: mdListItem, level: depth, order: num,
				text: fmt.Sprintf("%s%d. %s", indent, num, strings.ReplaceAll(text, "\n", "\n"+cont))})
			num++
		} else {
			blocks = append(blocks, mdBlock{kind: mdListItem, level: depth,
				text: indent + "• " + strings.ReplaceAll(text, "\n", "\n"+indent+"  ")})
		}
		for _, sub := range nested {
			blocks = mdAppendList(blocks, sub, src, depth+1)
		}
	}
	return blocks
}

// mdInlineText 行内子树 → 纯文本（行内剥标记，D65）：Text 段原文（Raw 段逐字，如
// code span/行内标签，§9 只渲染不执行）、软/硬换行保 \n、autolink 取可读文本；
// 转义与实体在 mdUnescape 解出。
func mdInlineText(n gmast.Node, src []byte) string {
	var b strings.Builder
	gmast.Walk(n, func(c gmast.Node, entering bool) (gmast.WalkStatus, error) {
		if !entering {
			return gmast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *gmast.Text:
			if t.IsRaw() {
				b.Write(t.Segment.Value(src))
				return gmast.WalkContinue, nil
			}
			b.WriteString(mdUnescape(t.Segment.Value(src)))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte('\n')
			}
		case *gmast.RawHTML: // 行内原始 HTML：逐字呈现为文本（§9 只渲染不执行）
			for i := 0; i < t.Segments.Len(); i++ {
				seg := t.Segments.At(i)
				b.Write(seg.Value(src))
			}
			return gmast.WalkSkipChildren, nil
		case *gmast.String:
			if t.IsRaw() {
				return gmast.WalkSkipChildren, nil // 原始行内 HTML 不渲染
			}
			b.Write(t.Value)
			return gmast.WalkSkipChildren, nil
		case *gmast.AutoLink:
			if l := t.Label(src); len(l) > 0 {
				b.WriteString(mdUnescape(l))
			} else {
				b.Write(t.URL(src))
			}
			return gmast.WalkSkipChildren, nil
		}
		return gmast.WalkContinue, nil
	})
	return b.String()
}

// mdUnescape 复刻 goldmark html defaultWriter.Write 的转义/实体出口语义（不做 HTML
// 转义——GUI 直接吃文本）：反斜杠转义优先于实体（`\&amp;` → 字面 `&amp;`）、命名与
// 十/十六进制数字实体解出。Raw 段（code span/行内标签）不走此处，内容逐字保真。
func mdUnescape(src []byte) string {
	var b strings.Builder
	b.Grow(len(src))
	n := 0 // 输出水位：src[:n] 已拷出，遇转义/实体先 flush 再写替身
	limit := len(src)
	flush := func(end int) { b.Write(src[n:end]) }
	escaped := false
	for i := 0; i < limit; i++ {
		c := src[i]
		if escaped && util.IsPunct(c) {
			flush(i - 1)
			b.WriteByte(c)
			n = i + 1
			escaped = false
			continue
		}
		if c == '&' {
			next := i + 1
			if next < limit && src[next] == '#' {
				if nnext := next + 1; nnext < limit {
					nc := src[nnext]
					if nc == 'x' || nc == 'X' { // &#x22;
						start := nnext + 1
						j, ok := util.ReadWhile(src, [2]int{start, limit}, util.IsHexDecimal)
						if ok && j < limit && src[j] == ';' && j-start < 7 {
							v, _ := strconv.ParseUint(string(src[start:j]), 16, 32)
							flush(i)
							b.WriteRune(rune(v))
							i, n = j, j+1
							continue
						}
					} else if nc >= '0' && nc <= '9' { // &#1234;
						start := nnext
						j, ok := util.ReadWhile(src, [2]int{start, limit}, util.IsNumeric)
						if ok && j < limit && j-start < 8 && src[j] == ';' {
							v, _ := strconv.ParseUint(string(src[start:j]), 10, 32)
							flush(i)
							b.WriteRune(rune(v))
							i, n = j, j+1
							continue
						}
					}
				}
			} else { // &name;
				start := next
				j, ok := util.ReadWhile(src, [2]int{start, limit}, util.IsAlphaNumeric)
				if ok && j < limit && src[j] == ';' {
					if entity, ok := util.LookUpHTML5EntityByName(string(src[start:j])); ok {
						flush(i)
						b.Write(entity.Characters)
						i, n = j, j+1
						continue
					}
				}
			}
			i = next - 1 // '&' 字面：越过实体名扫描，对齐 Writer.Write
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		escaped = false
	}
	flush(limit)
	return b.String()
}

// mdInlineRuns 段内文本 → 文本 run 与行内公式 run 的序列（MATH-1b）。没有 `$` 返回 nil
// （调用方按整块一条文本处理，与本功能落地前逐字节相同）。
//
// 识别规则沿用 pandoc / markdown-it-texmath：开头 `$` 后紧跟空白不算（`$ 5`）、前一个
// 字符是数字不算（`价格 $5`）；结尾 `$` 前紧贴空白不算、后一个字符是数字不算（`$5` 不是
// 公式开头）；`$$` 归块级（解析层已拿走），这里不认。找不到配对就按字面 `$` 输出。
func mdInlineRuns(s string) []mdRun {
	rs := []rune(s)
	if len(rs) < 3 || !strings.ContainsRune(s, '$') {
		return nil
	}
	var out []mdRun
	var txt strings.Builder
	flush := func() {
		if txt.Len() > 0 {
			out = append(out, mdRun{text: txt.String()})
			txt.Reset()
		}
	}
	for i := 0; i < len(rs); i++ {
		if rs[i] != '$' {
			txt.WriteRune(rs[i])
			continue
		}
		j, ok := mdInlineClose(rs, i)
		if !ok {
			txt.WriteRune('$')
			continue
		}
		flush()
		out = append(out, mdRun{text: string(rs[i+1 : j]), math: true})
		i = j
	}
	flush()
	if len(out) == 1 && !out[0].math {
		return nil // 切完还是纯文本：交回单段路径
	}
	return out
}

// mdInlineClose 从 i 处的 `$` 找配对的结尾 `$`（返回下标，找不到 ok=false）。
func mdInlineClose(rs []rune, i int) (int, bool) {
	if i+1 >= len(rs) || rs[i+1] == '$' || unicode.IsSpace(rs[i+1]) {
		return 0, false
	}
	if i > 0 && unicode.IsDigit(rs[i-1]) {
		return 0, false
	}
	for j := i + 1; j < len(rs); j++ {
		if rs[j] != '$' {
			continue
		}
		if j+1 < len(rs) && rs[j+1] == '$' {
			return 0, false // `$$` 归块级，行内不跨过它配对
		}
		// 公式内容里不能出现 `$`：不成立的候选直接判失败，别一路扫到下一个能配上的 `$`
		// 去——那会把「价格 $5 与 $ 空白」整段吞成一条公式。
		if unicode.IsSpace(rs[j-1]) || (j+1 < len(rs) && unicode.IsDigit(rs[j+1])) {
			return 0, false
		}
		return j, true
	}
	return 0, false
}

// mdMathSource 段落原文是否是「整段一个 $$…$$」（MATH-1a）：是则返回里面的 LaTeX 源。
// 只认独占一段的两端定界符——夹在句子里的 $…$（价格、变量名）不动，那是行内公式的另一
// 笔活（MATH-1b）；一段里出现两组 $$ 的（`$$a$$ 和 $$b$$`）也不按块级处理，否则会把中间
// 那句话吞进公式里。
func mdMathSource(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if len(t) < 5 || !strings.HasPrefix(t, "$$") || !strings.HasSuffix(t, "$$") {
		return "", false
	}
	inner := strings.TrimSpace(t[2 : len(t)-2])
	if inner == "" || strings.Contains(inner, "$$") {
		return "", false
	}
	return inner, true
}

// mdTabbed 制表符展开成空格（按 4 列对齐）：等宽卡里 Tab 没有字形，原样画出来是一个
// 方框。只用于显示——缩进语义不会被改掉，展开后列位也与编辑器里一致。
func mdTabbed(s string) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	col := 0
	for _, r := range s {
		switch r {
		case '\t':
			n := 4 - col%4
			for i := 0; i < n; i++ {
				b.WriteByte(' ')
			}
			col += n
		case '\n':
			b.WriteRune(r)
			col = 0
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

// mdCodeLines 代码/HTML 块行原值拼接（逐字保真，不解转义）。
func mdCodeLines(n gmast.Node, src []byte) string {
	var b strings.Builder
	for i := 0; i < n.Lines().Len(); i++ {
		l := n.Lines().At(i)
		b.Write(l.Value(src))
	}
	return b.String()
}

// mdTrimNL 去尾部换行（行尾硬换行/围栏收尾）。
func mdTrimNL(s string) string { return strings.TrimRight(s, "\n") }

// mdCacheLimit 展开缓存上限（条）：超出按最久未用淘汰一条。上限要盖过一屏会话的
// 块数——小上限会让长会话每帧把所有块重新解析一遍（600 块会话每帧多花十毫秒）。
// 一条缓存是几百字节的解析结果，几千条也就几百 KB。
const mdCacheLimit = 2048

// mdParseCache 展开解析缓存（原文 → 结构块），每个窗口/goroutine 一份。
// at = 最近一次访问序号，淘汰取最小者；上限只有几百条，扫一遍比维护双向链表便宜。
type mdParseCache struct {
	m    map[string][]mdBlock
	at   map[string]uint64
	tick uint64
}

// get 取缓存并刷新访问序。
func (c *mdParseCache) get(src string) ([]mdBlock, bool) {
	if c.m == nil {
		return nil, false
	}
	b, ok := c.m[src]
	if !ok {
		return nil, false
	}
	c.tick++
	if c.at == nil {
		c.at = map[string]uint64{}
	}
	c.at[src] = c.tick
	return b, true
}

// put 写入一条，超上限时淘汰最久未用的那条。
func (c *mdParseCache) put(src string, blocks []mdBlock) {
	if c.m == nil {
		c.m = map[string][]mdBlock{}
		c.at = map[string]uint64{}
	}
	c.tick++
	c.m[src] = blocks
	c.at[src] = c.tick
	for len(c.m) > mdCacheLimit {
		c.evictOldest()
	}
}

// evictOldest 删掉访问序最小的一条。
func (c *mdParseCache) evictOldest() {
	oldest, oldestAt := "", ^uint64(0)
	for k, at := range c.at {
		if at < oldestAt {
			oldest, oldestAt = k, at
		}
	}
	if oldest == "" {
		return
	}
	delete(c.m, oldest)
	delete(c.at, oldest)
}

// mdBlocks 助手定稿文本 → markdown 结构块（D65/D66）：主窗事件循环专用，走 UI 上的
// 解析缓存。**次窗不得调用本方法**——该缓存是主窗 goroutine 独占的（遮罩层走
// mdBlocksCached + 自己的缓存，见 overlay.go）。
func (u *UI) mdBlocks(src string) []mdBlock {
	return mdBlocksCached(src, &u.mdCache)
}

// mdBlocksCached 按原文缓存的解析（缓存由调用方持有 ⇒ 每个窗口/goroutine 一份）。
// 空文本块剔除，但空代码块留下——围栏是模型显式写出来的结构，整块消失会让「呈现」比
// 「原文」少一块；画一张只有顶栏的卡，至少语言标签还在。解析 panic 或空结果回退单段落
// 原文（帧循环不可挂，goldmark 虽经模糊测试仍兜底）。
func mdBlocksCached(src string, cache *mdParseCache) (blocks []mdBlock) {
	if v, ok := cache.get(src); ok {
		return v
	}
	defer func() {
		if recover() != nil || len(blocks) == 0 {
			blocks = []mdBlock{{kind: mdPara, text: src}}
		}
		cache.put(src, blocks)
	}()
	parsed := parseMarkdown(src)
	blocks = parsed[:0]
	for _, b := range parsed {
		if b.kind == mdRule || b.kind == mdTable || b.kind == mdCode || strings.TrimSpace(b.text) != "" {
			blocks = append(blocks, b)
		}
	}
	return blocks
}
