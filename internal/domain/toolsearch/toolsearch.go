// Package toolsearch 实现工具目录的关键词检索（TSC-1）：分词、词干、字段加权 BM25、
// 前缀扩展与分页。纯函数、零 IO，不依赖任何端口或适配器。
//
// 打分常数与 opencode 的 Code Mode 检索同源（packages/codemode/src/codemode/tool-runtime.ts）：
// 标准 BM25（k1 1.2、b 0.75）配字段权重，加短名偏好与「4 字母以上查询词也匹配更长词的前缀」。
// 抄那套参数是因为它按小模型与真实查询调过；本仓另立一套权重只会多一个待校准的东西。
//
// 与 opencode 的差异只有一处：它的字段里有 namespaceDescription（命名空间说明），本仓的
// 命名空间只有名字、没有说明，所以那一档不设——留一个恒为空的字段只会让平均长度失真。
package toolsearch

import (
	"math"
	"sort"
	"strings"
)

// DefaultLimit 单次检索的缺省条数（opencode 同值）。
const DefaultLimit = 10

// BM25 参数（标准取值，不随目录规模调）。
const (
	k1 = 1.2
	b  = 0.75
)

// 加分项：短名偏好与前缀扩展。
const (
	// brevityBoost 名字越短越优先：score × (1 + 0.5 / 名字词数)。查 "users" 时
	// list_users 应排在 list_user_groups 之前。
	brevityBoost = 0.5
	// prefixWeight 4 字母以上的查询词也匹配更长词的前缀，按这个系数折算：
	// 查 "term" 能命中 terminal / term_exec。
	prefixWeight = 0.3
	// prefixMinLen 前缀扩展的最短查询词长度。
	prefixMinLen = 4
)

// Entry 一个可检索的工具条目。由调用方从工具声明构造（本包不认识 tool.Spec，
// 领域层的检索规则不该被声明的具体形状绑住）。
type Entry struct {
	// Path 唯一标识，也是回给模型的调用地址（如 mcp:github:list_issues）。
	Path string
	// Description 工具描述（进检索，也随命中结果回填）。
	Description string
	// Signature 可选：命中的回填里带上调用签名，模型可直接照抄。
	Signature string
	// Params 参数名的空格分隔串（进检索，权重最低）。
	Params string
}

// Query 一次检索请求。Text 为空 = 列出全部（按 Path 排序）。
type Query struct {
	Text string
	// Namespace 收窄到某个命名空间（Path 等于它，或以它为前缀加分隔符）。
	Namespace string
	// Limit 返回条数上限；<= 0 用 DefaultLimit。
	Limit int
	// Offset 跳过的条数（分页游标，来自上一次的 Next）。
	Offset int
}

// Hit 一条命中。Score 只在排序与诊断时有用，不发给模型。
type Hit struct {
	Entry
	Score float64
}

// scored 打分阶段的位置与分数（位置是 entries 下标）。
type scored struct {
	pos   int
	score float64
}

// Result 检索结果。Remaining 与 Next 让模型知道还有多少、下一步怎么要——
// 只回「截断到 N 条」会让它以为目录就这么大。
type Result struct {
	Items     []Hit
	Remaining int
	Next      *int
}

// SplitPath 把工具名拆成命名空间与末段名。
//
// 分隔符取冒号：本仓的工具名是三级命名空间（host 裸名 / plugin:<插件>:<名> /
// mcp:<server>:<名>，D358），裸名没有命名空间。返回的命名空间为空表示 host。
func SplitPath(path string) (namespace, name string) {
	if i := strings.LastIndexByte(path, ':'); i >= 0 {
		return path[:i], path[i+1:]
	}
	return "", path
}

// Index 一次构建、多次检索。目录在一轮装配内不变，重复建索引纯属浪费；
// 调用方按「声明快照」的生存期持有它。
type Index struct {
	entries []Entry
	docs    []doc
	// postings 词 → 命中的文档位置与该词在各文档里的字段加权词频。
	postings map[string]*posting
	// words 索引里的全部词，升序（前缀扩展靠二分定位）。
	words []string
	// avgLen 各字段的平均词数（BM25 的长度归一化基准）。
	avgLen [fieldCount]float64
	// exact Path 与调用表达式 → 文档位置，精确命中用。
	exact map[string]int
}

// doc 一篇文档的可检索文本，按字段拆好。
type doc struct {
	fields [fieldCount][]string
	// nameWords 末段名的词数（短名偏好用）。
	nameWords int
}

// posting 一个词的全部出现位置与权重（与 words 的排序解耦，位置即 entries 下标）。
type posting struct {
	positions []int32
	weights   []float32
}

// field 检索字段。顺序即权重表的顺序，别随手重排。
type field int

const (
	fieldName field = iota
	fieldNamespace
	fieldDescription
	fieldParams
	fieldCount
)

// fieldWeights 字段权重：名字最重，命名空间次之，描述再次，参数几乎不参与
// （参数名多是 value / path 这类通用词，权重高了会污染排序）。
var fieldWeights = [fieldCount]float64{
	fieldName:        3,
	fieldNamespace:   2,
	fieldDescription: 1,
	fieldParams:      0.3,
}

// NewIndex 建索引。空目录是合法输入（检索恒空）。
func NewIndex(entries []Entry) *Index {
	ix := &Index{
		entries:  append([]Entry(nil), entries...),
		docs:     make([]doc, len(entries)),
		postings: make(map[string]*posting, len(entries)*8),
		exact:    make(map[string]int, len(entries)*2),
	}
	cache := make(map[string][]string)
	totals := [fieldCount]int{}
	for i, e := range entries {
		namespace, name := SplitPath(e.Path)
		parts := [fieldCount]string{
			fieldName:        name,
			fieldNamespace:   namespace,
			fieldDescription: e.Description,
			fieldParams:      e.Params,
		}
		for f := field(0); f < fieldCount; f++ {
			ix.docs[i].fields[f] = fieldWords(parts[f], cache)
			totals[f] += len(ix.docs[i].fields[f])
		}
		ix.docs[i].nameWords = len(ix.docs[i].fields[fieldName])
		ix.exact[e.Path] = i
		// 模型可能把调用表达式整串贴进来（tools.<name>），两种写法都算精确命中。
		ix.exact["tools."+e.Path] = i
	}
	if n := len(entries); n > 0 {
		for f := field(0); f < fieldCount; f++ {
			ix.avgLen[f] = float64(totals[f]) / float64(n)
			if ix.avgLen[f] <= 0 {
				ix.avgLen[f] = 1 // 该字段全空时别让长度归一化除零
			}
		}
	}
	ix.buildPostings()
	return ix
}

// buildPostings 一次遍历算出每篇文档的词权重，再倒排。
func (ix *Index) buildPostings() {
	weights := make(map[string]float64, 32)
	for i := range ix.docs {
		d := &ix.docs[i]
		for word := range weights {
			delete(weights, word)
		}
		for f := field(0); f < fieldCount; f++ {
			length := float64(len(d.fields[f]))
			// 长度归一化：同权重下长描述不该比短描述更占优。
			norm := fieldWeights[f] / (1 - b + b*length/ix.avgLen[f])
			for _, word := range d.fields[f] {
				weights[word] += norm
			}
		}
		for word, w := range weights {
			p := ix.postings[word]
			if p == nil {
				p = &posting{}
				ix.postings[word] = p
			}
			p.positions = append(p.positions, int32(i))
			p.weights = append(p.weights, float32(w))
		}
	}
	ix.words = make([]string, 0, len(ix.postings))
	for word := range ix.postings {
		ix.words = append(ix.words, word)
	}
	sort.Strings(ix.words)
}

// Lookup 按 Path（或 tools.<Path>）精确取条目。
func (ix *Index) Lookup(path string) (Entry, bool) {
	if i, ok := ix.exact[path]; ok {
		return ix.entries[i], true
	}
	return Entry{}, false
}

// Len 目录里的条目数。
func (ix *Index) Len() int { return len(ix.entries) }

// Search 执行一次检索。
func (ix *Index) Search(q Query) Result {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	scoped := ix.scope(q.Namespace)
	var ranked []scored
	if text := strings.TrimSpace(q.Text); text != "" {
		// 精确命中优先于打分：模型写全名时不该被别的工具挤到后面。
		if i, ok := ix.exact[text]; ok && (q.Namespace == "" || inScope(ix.entries[i].Path, q.Namespace)) {
			return Result{Items: []Hit{{Entry: ix.entries[i], Score: 0}}, Remaining: 0}
		}
		ranked = ix.rank(scoped, text)
	} else {
		// 空查询 = 列目录。按 Path 排序，让同一命名空间的工具挨在一起，
		// 也让「翻页看到的顺序」在两次调用之间稳定。
		ranked = byPath(ix, scoped)
	}
	return ix.paginate(ranked, limit, q.Offset)
}

// scope 命名空间过滤后的位置列表；空命名空间 = 全部。
func (ix *Index) scope(namespace string) []int {
	if namespace == "" {
		out := make([]int, len(ix.entries))
		for i := range out {
			out[i] = i
		}
		return out
	}
	out := make([]int, 0, len(ix.entries))
	for i, e := range ix.entries {
		if inScope(e.Path, namespace) {
			out = append(out, i)
		}
	}
	return out
}

// inScope Path 属于命名空间：等于它本身，或以「命名空间 + 冒号」开头。
func inScope(path, namespace string) bool {
	return path == namespace || strings.HasPrefix(path, namespace+":")
}

// rank 按 BM25 打分排序。positions 是已过滤的文档位置。
func (ix *Index) rank(positions []int, text string) []scored {
	terms := searchWords(text)
	if len(terms) == 0 {
		// 查询词全是分隔符：退回 Path 序，别回空（模型多半是想列目录）。
		return byPath(ix, positions)
	}
	allowed := make(map[int32]struct{}, len(positions))
	for _, p := range positions {
		allowed[int32(p)] = struct{}{}
	}
	documents := len(ix.entries)
	scores := make(map[int32]float64, len(positions))
	for _, term := range terms {
		// 同一个查询词在每个工具上只按最高分计一次——这里说的是「精确命中」与
		// 「前缀命中」之间取最高，不是把词频压成 1：描述里写七遍 cache 本来就该
		// 比写一遍更相关，压掉它反而会打乱 BM25 的词频项。
		best := make(map[int32]float64, 8)
		for _, cand := range ix.candidates(term) {
			p := ix.postings[cand.word]
			if p == nil {
				continue
			}
			df := float64(len(p.positions))
			idf := math.Log(1 + (float64(documents)-df+0.5)/(df+0.5))
			for i, pos := range p.positions {
				if _, ok := allowed[pos]; !ok {
					continue
				}
				w := float64(p.weights[i])
				score := cand.factor * idf * w * (k1 + 1) / (w + k1)
				if score > best[pos] {
					best[pos] = score
				}
			}
		}
		for pos, score := range best {
			scores[pos] += score
		}
	}
	out := make([]scored, 0, len(scores))
	for pos, score := range scores {
		// 短名偏好：同分下名字词少的更可能是模型要找的那个。
		nameWords := ix.docs[pos].nameWords
		if nameWords < 1 {
			nameWords = 1
		}
		out = append(out, scored{pos: int(pos), score: score * (1 + brevityBoost/float64(nameWords))})
	}
	sort.Slice(out, func(a, c int) bool {
		if out[a].score != out[c].score {
			return out[a].score > out[c].score
		}
		return ix.entries[out[a].pos].Path < ix.entries[out[c].pos].Path
	})
	return out
}

// byPath 按 Path 升序排（分数恒 0：没参与打分）。
func byPath(ix *Index, positions []int) []scored {
	out := make([]scored, len(positions))
	for i, pos := range positions {
		out[i] = scored{pos: pos}
	}
	sort.SliceStable(out, func(a, c int) bool {
		return ix.entries[out[a].pos].Path < ix.entries[out[c].pos].Path
	})
	return out
}

// candidate 一个参与打分的词与它的系数（精确命中 1，前缀命中 prefixWeight）。
type candidate struct {
	word   string
	factor float64
}

// candidates 查询词本身 + 以它为前缀的更长索引词。
func (ix *Index) candidates(term string) []candidate {
	out := make([]candidate, 0, 4)
	out = append(out, candidate{word: term, factor: 1})
	if len(term) < prefixMinLen {
		return out
	}
	// 二分找到第一个 >= term 的词，向后扫到不再以 term 开头为止。
	start := sort.SearchStrings(ix.words, term)
	for i := start; i < len(ix.words); i++ {
		word := ix.words[i]
		if !strings.HasPrefix(word, term) {
			break
		}
		if word == term {
			continue
		}
		out = append(out, candidate{word: word, factor: prefixWeight})
	}
	return out
}

// paginate 切片并算出剩余量与下一页游标。
func (ix *Index) paginate(ranked []scored, limit, offset int) Result {
	if offset < 0 {
		offset = 0
	}
	if offset > len(ranked) {
		offset = len(ranked)
	}
	end := offset + limit
	if end > len(ranked) {
		end = len(ranked)
	}
	items := make([]Hit, 0, end-offset)
	for _, s := range ranked[offset:end] {
		items = append(items, Hit{Entry: ix.entries[s.pos], Score: s.score})
	}
	remaining := len(ranked) - end
	var next *int
	if remaining > 0 {
		v := end
		next = &v
	}
	return Result{Items: items, Remaining: remaining, Next: next}
}

// splitWords 按驼峰与非字母数字切词并小写：listUserGroups → list, user, groups。
//
// 只在「小写或数字 → 大写」处切（与 opencode 的 `([a-z0-9])([A-Z])` 同一条规则）：
// 见到大写就切会把 HTTPRequest 切成 h t t p request，而那一串单字母没有任何检索价值。
func splitWords(text string) []string {
	var b strings.Builder
	b.Grow(len(text) + 8)
	for i := 0; i < len(text); i++ {
		c := text[i]
		if i > 0 && c >= 'A' && c <= 'Z' {
			prev := text[i-1]
			if prev >= 'a' && prev <= 'z' || prev >= '0' && prev <= '9' {
				b.WriteByte(' ')
			}
		}
		b.WriteByte(c)
	}
	lower := strings.ToLower(b.String())
	return strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

// stem 只处理复数词尾，全仓统一：settings → setting，statuses → status，vms → vm。
//
// 不做完整词干化（Porter 之类）：工具名多是「动词 + 名词」的短词，复数已经覆盖绝大多数
// 变体，而过度词干化会把 issues 与 issue 之外的东西也并到一起，反而降低区分度。
func stem(word string) string {
	switch {
	case len(word) > 4 && strings.HasSuffix(word, "ies"):
		return word[:len(word)-3] + "y"
	case len(word) > 4 && hasAnySuffix(word, "sses", "shes", "ches", "xes", "zes", "uses"):
		return word[:len(word)-2]
	case len(word) > 2 && strings.HasSuffix(word, "s") && !hasAnySuffix(word, "ss", "us", "is"):
		return word[:len(word)-1]
	}
	return word
}

// hasAnySuffix word 是否以任一后缀结尾。
func hasAnySuffix(word string, suffixes ...string) bool {
	for _, s := range suffixes {
		if strings.HasSuffix(word, s) {
			return true
		}
	}
	return false
}

// searchWords 可检索的词：切开的词 + 整个驼峰词（CronJob → cron, job, cronjob），再去词干。
//
// 加整个驼峰词是为了让「查 cronjob 能命中 CronJob」——模型看名字时是整体记的，
// 未必知道我们按驼峰切。
func searchWords(text string) []string {
	words := splitWords(text)
	for _, m := range camelWholeWords(text) {
		words = append(words, strings.ToLower(m))
	}
	for i := range words {
		words[i] = stem(words[i])
	}
	return words
}

// camelWholeWords 抽出含「小写→大写」转折的整词（CronJob、listUsers）。
func camelWholeWords(text string) []string {
	var out []string
	start := -1
	flush := func(end int) {
		if start >= 0 && end > start {
			out = append(out, text[start:end])
		}
		start = -1
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum {
			flush(i)
			continue
		}
		if start < 0 {
			start = i
		}
	}
	flush(len(text))
	kept := out[:0]
	for _, word := range out {
		if hasCamelBoundary(word) {
			kept = append(kept, word)
		}
	}
	return kept
}

// hasCamelBoundary 词里是否含「小写或数字 → 大写」的转折。
func hasCamelBoundary(word string) bool {
	for i := 1; i < len(word); i++ {
		prev, cur := word[i-1], word[i]
		if (prev >= 'a' && prev <= 'z' || prev >= '0' && prev <= '9') && cur >= 'A' && cur <= 'Z' {
			return true
		}
	}
	return false
}

// fieldWords 带缓存的 searchWords：描述在不同工具间重复，切一次就够。
func fieldWords(text string, cache map[string][]string) []string {
	if text == "" {
		return nil
	}
	if got, ok := cache[text]; ok {
		return got
	}
	words := searchWords(text)
	cache[text] = words
	return words
}
