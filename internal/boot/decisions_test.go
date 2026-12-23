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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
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
	for i, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "- **状态**：") {
			t.Errorf("记录第 %d 行又写了一遍状态；状态只写索引表（维护规则 7）：%s", i+1, line)
		}
	}
}
