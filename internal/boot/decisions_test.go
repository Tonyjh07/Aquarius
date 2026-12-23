package boot

// decisions.md 与 decisions-records.md 的内部一致性守卫：**展开记录里写了的决策，
// 索引表里必有一行；索引里指向记录的链接，锚点必须真的存在**。
//
// 索引表允许有正文没展开的条目（维护规则第 2 条：新增默认先写一行，够格才展开），
// 所以「索引 → 正文」只查链接锚点，不要求每行都有展开记录；但正文写了而索引漏了，
// 就是一个只能靠往下翻才发现的决策——索引是「编号范围的准绳」，漏一行等于让编号凭空消失。
//
// 这条测试是在 D277 / D279 两节真的漏了索引行之后补的：两节正文写得很完整，索引表却停在 D276。

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var (
	decisionsIndexPath   = filepath.Join("..", "..", "docs", "decisions.md")
	decisionsRecordsPath = filepath.Join("..", "..", "docs", "decisions-records.md")
)

// decisionHeadingRe 正文小节标题的编号部分：`### D265–D267 · …` 里取出 `D265–D267`。
// 只吃编号与分隔符，不碰标题正文——分隔符用哪个码位不归本测试管。
var decisionHeadingRe = regexp.MustCompile(`^###\s+(D[0-9]+(?:\s*[、–\-]\s*D?[0-9]+)*)`)

// decisionIDRe 从一段编号文本里取号：`D265`、`D265–D267`、`D269、D270`、`D272-D273`。
var decisionIDRe = regexp.MustCompile(`D(\d+)(?:\s*[–\-]\s*(?:D)?(\d+))?`)

// decisionIDs 一段文本里出现的全部决策号（区间展开；首尾倒置时取较小者为起点）。
func decisionIDs(s string) []int {
	var out []int
	for _, m := range decisionIDRe.FindAllStringSubmatch(s, -1) {
		lo := atoiOrPanic(m[1])
		if m[2] == "" {
			out = append(out, lo)
			continue
		}
		hi := atoiOrPanic(m[2])
		if hi < lo {
			lo, hi = hi, lo
		}
		for n := lo; n <= hi; n++ {
			out = append(out, n)
		}
	}
	return out
}

// atoiOrPanic 只解析正则已保证的十进制串；失败说明正则与解析脱节，属于测试自身的 bug。
func atoiOrPanic(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			panic("decision id 非数字: " + s)
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// TestDecisionsBodyInIndex 展开记录的每个 `### D…` 小节，其编号都必须出现在索引表里；
// 索引里指向记录的 `[Dn](decisions-records.md#dn)` 锚点也必须在记录里存在。
//
// 索引表 = decisions.md 的 `## 索引` 之后；正文 = decisions-records.md。两段任一缺失直接失败——
// 章节改名时这条测试要跟着失，而不是静默扫 0 行通过。
func TestDecisionsBodyInIndex(t *testing.T) {
	t.Parallel()
	idxRaw, err := os.ReadFile(decisionsIndexPath)
	if err != nil {
		t.Fatalf("读取 docs/decisions.md: %v", err)
	}
	lines := strings.Split(string(idxRaw), "\n")

	indexAt := -1
	for i, line := range lines {
		switch strings.TrimSpace(line) {
		case "## 索引":
			indexAt = i
		case "## 记录":
			t.Fatalf("docs/decisions.md 不该再含 `## 记录` 节（记录已搬到 docs/decisions-records.md）")
		}
	}
	if indexAt < 0 {
		t.Fatal("找不到 `## 索引` 节——章节改名请同步本测试")
	}
	indexSec := strings.Join(lines[indexAt:], "\n")

	// 索引侧：整段取号即可，不按行解析表格（区间、顿号并列都只是写法差异）。
	inIndex := map[int]bool{}
	for _, n := range decisionIDs(indexSec) {
		inIndex[n] = true
	}
	// 索引表本该有几百行；个位数说明取号规则坏了（比如表格被挪进别的章节），
	// 让测试失败，而不是让正文漏行在空集合上「恰好通过」。
	if len(inIndex) < 100 {
		t.Fatalf("索引表只取到 %d 个决策号，明显不对——检查 `## 索引` 是否还在原位", len(inIndex))
	}

	recRaw, err := os.ReadFile(decisionsRecordsPath)
	if err != nil {
		t.Fatalf("读取 docs/decisions-records.md: %v", err)
	}
	body := string(recRaw)

	type miss struct {
		line  int
		id    int
		title string
	}
	var missing []miss
	sections := 0
	for i, line := range strings.Split(body, "\n") {
		m := decisionHeadingRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		sections++
		for _, id := range decisionIDs(m[1]) {
			if !inIndex[id] {
				missing = append(missing, miss{line: i + 1, id: id, title: strings.TrimSpace(line)})
			}
		}
	}
	if sections == 0 {
		t.Fatal("正文里一个小节都没扫到——标题形态改了吗？")
	}

	if len(missing) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "正文有 %d 处决策没进索引表（索引是编号范围的准绳）：\n", len(missing))
		for _, m := range missing {
			fmt.Fprintf(&b, "  D%d  docs/decisions-records.md:%d  %s\n", m.id, m.line, m.title)
		}
		b.WriteString("在 `## 索引` 的表格里补一行结论；正文可以没有，索引不能缺。")
		t.Fatal(b.String())
	}

	// 索引里带链接的条目指向展开正文的锚，锚必须真的存在——合并或删改记录小节时掉锚
	// （连带整段记录）只能从这里发现。
	linkRe := regexp.MustCompile(`\[D(\d+)\]\(decisions-records\.md#d(\d+)\)`)
	var dangling []string
	for _, m := range linkRe.FindAllStringSubmatch(indexSec, -1) {
		if m[1] != m[2] {
			dangling = append(dangling, fmt.Sprintf("D%s→#d%s（编号与锚不一致）", m[1], m[2]))
			continue
		}
		if !strings.Contains(body, `<a id="d`+m[1]+`"></a>`) {
			dangling = append(dangling, "D"+m[1])
		}
	}
	if len(dangling) > 0 {
		t.Fatalf("索引链接指向不存在的记录锚（记录被删了？）: %v", dangling)
	}
}

// TestDecisionIDsParsing 守住取号规则本身：区间展开、顿号并列、区间不带第二个 D 都要认，
// 且不能把「D 盘」「Base64」这类文本当编号。
func TestDecisionIDsParsing(t *testing.T) {
	t.Parallel()
	cases := map[string][]int{
		"D277":        {277},
		"D265–D267":   {265, 266, 267},
		"D272-D273":   {272, 273},
		"D269、D270":   {269, 270},
		"D1、D2–D4":    {1, 2, 3, 4},
		"D 盘根目录":      nil,
		"Base64 编码":   nil,
		"见 D59 与 D61": {59, 61},
	}
	for in, want := range cases {
		got := decisionIDs(in)
		if len(got) != len(want) {
			t.Fatalf("decisionIDs(%q) = %v, want %v", in, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("decisionIDs(%q) = %v, want %v", in, got, want)
			}
		}
	}
}

// TestDecisionsBodyHasNoStatusLine 状态只有一个真源：索引表的「状态」列。展开记录再写一遍，
// 必然有一处忘记更新——2026-12-03 清理时就抓到 D345 索引停在「缺口登记」、正文早已写完。
func TestDecisionsBodyHasNoStatusLine(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(decisionsRecordsPath)
	if err != nil {
		t.Fatalf("读取 docs/decisions-records.md: %v", err)
	}
	forbidden := []string{"- **状态**：", "- **落点**", "- **验证**", "- **备选**：", "- **否决**："}
	for i, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		for _, field := range forbidden {
			if strings.HasPrefix(trimmed, field) {
				t.Errorf("记录第 %d 行仍带禁止字段 %q；状态只在索引表，落点与验证归权威文档，AI 备选与否决不进记录：%s", i+1, field, line)
			}
		}
	}
}

// decisionIndexRow 索引表里的一行数据；line 是 decisions.md 中的 1 起行号。
type decisionIndexRow struct {
	line       int
	first      string
	conclusion string
	status     string
}

var (
	decisionRowLinkRe   = regexp.MustCompile(`^\[D(\d+)\]\(decisions-records\.md#d(\d+)\)$`)
	decisionRowBareRe   = regexp.MustCompile(`^D(\d+)$`)
	decisionStatusRe    = regexp.MustCompile(`^(生效|待实现|已撤销|被 D\d+ 取代|部分被 D\d+ 改判)$`)
	decisionAnchorRe    = regexp.MustCompile(`<a id="d(\d+)"></a>`)
	decisionRefRe       = regexp.MustCompile(`\bD(\d{1,4})\b`)
	recordFieldRe       = regexp.MustCompile(`^- \*\*([^*]+)\*\*：`)
	allowedRecordFields = map[string]bool{
		"决策": true, "为什么": true, "背景": true,
		"用户拍板": true, "用户拍掉": true, "见": true, "后来": true,
	}
)

// loadDecisionIndexRows 读取 `## 索引` 下的数据行；表头与分隔行跳过。
// 章节缺失或表格列数不对直接落到测试失败，避免空集合假通过。
func loadDecisionIndexRows(t *testing.T) []decisionIndexRow {
	t.Helper()
	raw, err := os.ReadFile(decisionsIndexPath)
	if err != nil {
		t.Fatalf("读取 docs/decisions.md: %v", err)
	}
	lines := strings.Split(string(raw), "\n")
	start := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == "## 索引" {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatal("找不到 `## 索引` 节——章节改名请同步本测试")
	}
	var rows []decisionIndexRow
	for i := start + 1; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") {
			t.Errorf("索引节第 %d 行不是表格行：%s", i+1, lines[i])
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) != 5 {
			t.Errorf("索引第 %d 行应为三列（按 `|` 拆出 %d 段）：%s", i+1, len(cells), lines[i])
			continue
		}
		first := strings.TrimSpace(cells[1])
		if first == "#" || strings.Trim(first, "-: ") == "" {
			continue
		}
		rows = append(rows, decisionIndexRow{
			line:       i + 1,
			first:      first,
			conclusion: strings.TrimSpace(cells[2]),
			status:     strings.TrimSpace(cells[3]),
		})
	}
	if len(rows) == 0 {
		t.Fatal("`## 索引` 里没有解析出数据行")
	}
	return rows
}

// decisionIndexRowID 取索引首列的编号；首列只认 `Dn` 与带记录锚的链接。
func decisionIndexRowID(first string) (int, bool) {
	if m := decisionRowLinkRe.FindStringSubmatch(first); m != nil {
		return atoiOrPanic(m[1]), true
	}
	if m := decisionRowBareRe.FindStringSubmatch(first); m != nil {
		return atoiOrPanic(m[1]), true
	}
	return 0, false
}

// TestDecisionsIndexShape 卡住索引表的外形：三列、首列单号、结论不超预算、状态五值。
// 首列多号并列或状态带括号说明会让按号检索失效。
func TestDecisionsIndexShape(t *testing.T) {
	t.Parallel()
	rows := loadDecisionIndexRows(t)
	recRaw, err := os.ReadFile(decisionsRecordsPath)
	if err != nil {
		t.Fatalf("读取 docs/decisions-records.md: %v", err)
	}
	recordsBody := string(recRaw)
	seen := map[int]int{}
	for _, row := range rows {
		var id int
		if m := decisionRowLinkRe.FindStringSubmatch(row.first); m != nil {
			if m[1] != m[2] {
				t.Errorf("索引第 %d 行首列链接编号与锚不一致：%s", row.line, row.first)
				continue
			}
			id = atoiOrPanic(m[1])
			if !strings.Contains(recordsBody, `<a id="d`+m[1]+`"></a>`) {
				t.Errorf("索引第 %d 行指向不存在的记录锚：%s", row.line, row.first)
			}
		} else if m := decisionRowBareRe.FindStringSubmatch(row.first); m != nil {
			id = atoiOrPanic(m[1])
		} else {
			t.Errorf("索引第 %d 行首列只允许 Dn 或 [Dn](decisions-records.md#dn)：%q", row.line, row.first)
			continue
		}
		if prev, ok := seen[id]; ok {
			t.Errorf("D%d 在索引里出现了两次（第 %d 行与第 %d 行）", id, prev, row.line)
		}
		seen[id] = row.line

		if row.conclusion == "" {
			t.Errorf("D%d 的结论为空（第 %d 行）", id, row.line)
		}
		if n := utf8.RuneCountInString(row.conclusion); n > 120 {
			t.Errorf("D%d 的结论有 %d 个字符，超过 120（第 %d 行）", id, n, row.line)
		}
		if strings.Contains(row.conclusion, "](") {
			t.Errorf("D%d 的结论不应带 Markdown 链接（第 %d 行）：%s", id, row.line, row.conclusion)
		}

		if strings.ContainsAny(row.status, "()（）") || strings.Contains(row.status, "](") ||
			strings.Contains(row.status, "已完成") || strings.Contains(row.status, "已排期") ||
			strings.Contains(row.status, "开发中") {
			t.Errorf("D%d 的状态 %q 不得带括号、行内链接、已完成、已排期或开发中（第 %d 行）", id, row.status, row.line)
		}
		if !decisionStatusRe.MatchString(row.status) {
			t.Errorf("D%d 的状态 %q 不属于五值枚举（第 %d 行）", id, row.status, row.line)
		}
	}
	if len(seen) == 0 {
		t.Fatal("索引表里一条数据行都没解析到")
	}
}

// decisionAnchorOnly 判断一行是否只由记录锚点组成（多号记录可共用一行锚点）。
func decisionAnchorOnly(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.Contains(trimmed, "<a id=") {
		return false
	}
	return strings.TrimSpace(decisionAnchorRe.ReplaceAllString(trimmed, "")) == ""
}

// TestDecisionsRecordBudget 卡住展开记录的预算与模板：每条不超 30 行 / 2048 字节，
// 不含围栏与表格，必带 `**决策**`，标题覆盖的每个编号都要有锚点。
func TestDecisionsRecordBudget(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(decisionsRecordsPath)
	if err != nil {
		t.Fatalf("读取 docs/decisions-records.md: %v", err)
	}
	lines := strings.Split(string(raw), "\n")
	type recordHeading struct {
		lineIdx int
		line    string
		ids     []int
		anchors []int
	}
	var headings []recordHeading
	var pendingAnchors []int
	for i, line := range lines {
		for _, m := range decisionAnchorRe.FindAllStringSubmatch(line, -1) {
			pendingAnchors = append(pendingAnchors, atoiOrPanic(m[1]))
		}
		if !strings.HasPrefix(strings.TrimSpace(line), "###") {
			continue
		}
		h := recordHeading{lineIdx: i, line: line, anchors: pendingAnchors}
		pendingAnchors = nil
		if m := decisionHeadingRe.FindStringSubmatch(line); m != nil {
			h.ids = decisionIDs(m[1])
		} else {
			t.Errorf("记录第 %d 行标题格式应为 `### D…`：%s", i+1, line)
		}
		headings = append(headings, h)
	}
	if len(pendingAnchors) > 0 {
		t.Errorf("文件尾部有 %d 个锚点没有对应记录标题：%v", len(pendingAnchors), pendingAnchors)
	}
	if len(headings) == 0 {
		t.Fatal("展开记录里没有扫到 `### D…` 标题")
	}

	seenAnchor := map[int]bool{}
	for k, h := range headings {
		end := len(lines)
		if k+1 < len(headings) {
			end = headings[k+1].lineIdx
		}
		block := lines[h.lineIdx:end]
		for len(block) > 0 {
			last := block[len(block)-1]
			if strings.TrimSpace(last) == "" || decisionAnchorOnly(last) {
				block = block[:len(block)-1]
				continue
			}
			break
		}
		title := strings.TrimSpace(h.line)
		if len(block) > 30 {
			t.Errorf("记录 %s（第 %d 行）有 %d 行，超过 30 行上限", title, h.lineIdx+1, len(block))
		}
		if n := len(strings.Join(block, "\n")); n > 2048 {
			t.Errorf("记录 %s（第 %d 行）有 %d 字节，超过 2048 字节上限", title, h.lineIdx+1, n)
		}
		hasDecision := false
		for j, line := range block {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "```") {
				t.Errorf("记录 %s 第 %d 行含围栏代码块：%s", title, h.lineIdx+j+1, line)
			}
			if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
				t.Errorf("记录 %s 第 %d 行含表格行：%s", title, h.lineIdx+j+1, line)
			}
			if strings.Contains(line, "**决策**") {
				hasDecision = true
			}
			if m := recordFieldRe.FindStringSubmatch(trimmed); m != nil && !allowedRecordFields[m[1]] {
				t.Errorf("记录 %s 第 %d 行用了模板外的字段 %q：只许决策、为什么、背景、用户拍板、用户拍掉、见、后来", title, h.lineIdx+j+1, m[1])
			}
		}
		if !hasDecision {
			t.Errorf("记录 %s（第 %d 行）缺少 `**决策**` 字段", title, h.lineIdx+1)
		}

		anchored := map[int]bool{}
		for _, id := range h.anchors {
			if seenAnchor[id] {
				t.Errorf("锚点 d%d 重复出现（第 %d 行附近）", id, h.lineIdx+1)
			}
			seenAnchor[id] = true
			anchored[id] = true
		}
		for _, id := range h.ids {
			if !anchored[id] {
				t.Errorf("记录 %s 缺少锚点 <a id=\"d%d\"></a>（第 %d 行）", title, id, h.lineIdx+1)
			}
		}
		for _, id := range h.anchors {
			found := false
			for _, want := range h.ids {
				if want == id {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("锚点 d%d 不在标题 %s 的编号里（第 %d 行）", id, title, h.lineIdx+1)
			}
		}
	}
}

// TestDecisionRefsResolve 要求代码与文档里引用的每个决策编号都能在索引里查到。
// 扫 internal、cmd、pluginapi 的 Go 文件与 docs 顶层 Markdown；归档目录不参与。
func TestDecisionRefsResolve(t *testing.T) {
	t.Parallel()
	rows := loadDecisionIndexRows(t)
	inIndex := map[int]bool{}
	for _, row := range rows {
		if id, ok := decisionIndexRowID(row.first); ok {
			inIndex[id] = true
		}
	}
	root := filepath.Join("..", "..")
	type badRef struct {
		file string
		line int
		id   int
	}
	var missing []badRef
	scanned, refs := 0, 0
	scanFile := func(path string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("读取 %s: %v", path, err)
			return
		}
		scanned++
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		for i, line := range strings.Split(string(raw), "\n") {
			for _, m := range decisionRefRe.FindAllStringSubmatch(line, -1) {
				refs++
				id := atoiOrPanic(m[1])
				if !inIndex[id] {
					missing = append(missing, badRef{file: filepath.ToSlash(rel), line: i + 1, id: id})
				}
			}
		}
	}
	for _, dir := range []string{"internal", "cmd", "pluginapi"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.HasSuffix(d.Name(), ".go") {
				scanFile(path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("遍历 %s: %v", dir, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err != nil {
		t.Fatalf("读取 docs 目录: %v", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		scanFile(filepath.Join(root, "docs", e.Name()))
	}
	if scanned == 0 {
		t.Fatal("没有扫描到任何源文件，检查扫描路径")
	}
	if refs == 0 {
		t.Fatal("没有扫描到任何决策引用，检查取号正则")
	}
	if len(missing) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "有 %d 处决策编号在索引里找不到：\n", len(missing))
		for _, m := range missing {
			fmt.Fprintf(&b, "  %s:%d  D%d\n", m.file, m.line, m.id)
		}
		b.WriteString("改回正确编号，或先在 `## 索引` 补一行；不要留下不存在的号。")
		t.Fatal(b.String())
	}
}
