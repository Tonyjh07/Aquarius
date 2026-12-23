package boot

// 文档角色守卫：读文档的人不同，能出现的东西也不同。
//
//   - 用户面与插件作者面（readerDocs）不出现内部编号与形态叫法；
//   - 当前为真的文档（truthDocs）写现在时，不写批次、版本沿革、未来计划，也不指向 plan；
//   - 流程说明与未来稿允许谈计划，但谁都不许引用不入库的临时材料。
//
// 规则来源与角色清单见 docs/README.md「文档角色与现时态」。

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	// readerDocs：用户面 + 插件作者面，禁内部编号与术语。
	readerDocs = []string{
		"README.md", "docs/guide.md", "docs/usage.md", "docs/configuration.md",
		"docs/storage.md", "docs/stability.md", "docs/plugin-guide.md",
	}
	// truthDocs：当前为真（用户面 + 作者面 + 规格/参考 + design/*），禁版本/批次/未来词与 plan 指针。
	truthDocs = []string{
		"docs/guide.md", "docs/usage.md", "docs/configuration.md",
		"docs/storage.md", "docs/stability.md", "docs/plugin-guide.md",
		"docs/contracts.md", "docs/overview.md", "docs/model-surface.md",
		"docs/design/gui-design.md", "docs/design/relation-map-design.md",
		"docs/design/workbench-design.md", "docs/design/dynamic-plugin-design.md",
		"docs/design/plugin-design.md",
	}
	// processDocs：流程说明，可提 plan.md，但仍禁临时材料引用。
	processDocs = []string{"AGENTS.md", "docs/README.md", "docs/development.md"}
	// futureDocs：未来稿，可提 plan.md/版本号，但禁临时材料引用。
	futureDocs = []string{"docs/plan.md", "docs/aquarius-next-stage.md"}
	// pastDocs：过去档案与记录，同样禁临时材料引用（status 与理由也须可解析）。
	pastDocs = []string{
		"docs/decisions.md", "docs/decisions-records.md", "docs/roadmap.md",
		"docs/model-surface/texts.md",
	}

	readerInternalTerms = regexp.MustCompile(`\bD\d{2,}\b|§\d|Tier-\d|里程碑`)
	truthTensePattern   = regexp.MustCompile(`本批|本版|本批次|本次版本|这一版|后续版本|后续批次|下一批|下一版|暂未|暂未消费|后续启用|将来|后补|留给后续|未实现|尚未实现|待实现|未消费|暂不`)
	truthPlanPointer    = regexp.MustCompile(`plan\.md|§14`)
	tempReference       = regexp.MustCompile(`temp/`)
	markdownLink        = regexp.MustCompile(`\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)

	// truthTenseExceptions 按「文件:行」豁免确有必要的命中；少于 3 条，否则说明正则有误。
	truthTenseExceptions = map[string]string{}
)

// readDocFile 读仓库相对路径的一篇文档；清单里的每篇都必须存在。
func readDocFile(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("读取 %s: %v", rel, err)
	}
	return string(raw)
}

// docPatternHits 对一组文档逐行扫正则，返回「文件:行 → 命中词 in 整行」列表。
func docPatternHits(t *testing.T, docs []string, pattern *regexp.Regexp, skip map[string]string) []string {
	t.Helper()
	var hits []string
	for _, rel := range docs {
		raw := readDocFile(t, rel)
		for i, line := range strings.Split(raw, "\n") {
			if skip != nil {
				if _, ok := skip[fmt.Sprintf("%s:%d", rel, i+1)]; ok {
					continue
				}
			}
			if m := pattern.FindString(line); m != "" {
				hits = append(hits, fmt.Sprintf("%s:%d → %s in %s", rel, i+1, m, strings.TrimSpace(line)))
			}
		}
	}
	return hits
}

// unionDocs 合并几组文档并去重，保持首次出现的顺序。
func unionDocs(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, rel := range group {
			if seen[rel] {
				continue
			}
			seen[rel] = true
			out = append(out, rel)
		}
	}
	return out
}

// TestDocsReaderNoInternalTerms 守住用户面与插件作者面文档：不出现开发决策编号、节号、Tier 叫法与里程碑。
func TestDocsReaderNoInternalTerms(t *testing.T) {
	hits := docPatternHits(t, readerDocs, readerInternalTerms, nil)
	if len(hits) > 0 {
		t.Fatalf("用户面或插件作者面文档里仍有内部编号或术语：\n  %s\n"+
			"改成读者能读懂的行为与理由；内部编号只留在决策记录与代码注释里。", strings.Join(hits, "\n  "))
	}
}

// TestDocsTruthCurrentTense 守住当前为真的文档：只写现在时，不写批次、版本沿革与未来计划。
func TestDocsTruthCurrentTense(t *testing.T) {
	if len(truthTenseExceptions) >= 3 {
		t.Fatalf("当前为真文档的时态豁免已有 %d 条（必须少于 3 条）；先修正则或改正文。", len(truthTenseExceptions))
	}
	hits := docPatternHits(t, truthDocs, truthTensePattern, truthTenseExceptions)
	if len(hits) > 0 {
		t.Fatalf("当前为真的文档里出现批次/版本/未来措辞：\n  %s\n"+
			"改成现在时；过去的事进 roadmap 或 releases，将来的事进 plan。", strings.Join(hits, "\n  "))
	}
}

// TestDocsNoPlanPointersInTruth 守住当前为真的文档：不把读者指向会频繁重排的 plan 或失效节号。
func TestDocsNoPlanPointersInTruth(t *testing.T) {
	hits := docPatternHits(t, truthDocs, truthPlanPointer, nil)
	if len(hits) > 0 {
		t.Fatalf("当前为真的文档指向了 plan 或旧节号：\n  %s\n"+
			"把要说的规格写在这里，把计划留给规划文档。", strings.Join(hits, "\n  "))
	}
}

// TestDocsNoTempReferences 守住全仓文档：不引用不入库的临时材料路径。
func TestDocsNoTempReferences(t *testing.T) {
	all := unionDocs(readerDocs, truthDocs, processDocs, futureDocs, pastDocs)
	hits := docPatternHits(t, all, tempReference, nil)
	if len(hits) > 0 {
		t.Fatalf("文档引用了不入库的临时材料路径：\n  %s\n"+
			"临时材料不进库；把要引用的事实写成稳定文档，或删掉引用。", strings.Join(hits, "\n  "))
	}
}

// TestDocsLinksResolve 检查文档里的 Markdown 相对链接能找到目标文件（忽略页内锚点与外部链接）。
func TestDocsLinksResolve(t *testing.T) {
	var docs []string
	for _, pattern := range []string{"docs/*.md", "docs/design/*.md"} {
		matches, err := filepath.Glob(filepath.Join("..", "..", pattern))
		if err != nil {
			t.Fatalf("列文档 %s: %v", pattern, err)
		}
		for _, p := range matches {
			rel, rerr := filepath.Rel(filepath.Join("..", ".."), p)
			if rerr != nil {
				t.Fatalf("求相对路径 %s: %v", p, rerr)
			}
			docs = append(docs, filepath.ToSlash(rel))
		}
	}
	docs = append(docs, "README.md", "AGENTS.md")

	var bad []string
	for _, rel := range docs {
		raw := readDocFile(t, rel)
		for i, line := range strings.Split(raw, "\n") {
			for _, m := range markdownLink.FindAllStringSubmatch(line, -1) {
				target := strings.TrimSpace(m[1])
				if strings.HasPrefix(target, "#") || strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
					continue
				}
				pathPart := target
				if idx := strings.IndexByte(pathPart, '#'); idx >= 0 {
					pathPart = pathPart[:idx]
				}
				if pathPart == "" {
					continue
				}
				if decoded, err := url.PathUnescape(pathPart); err == nil {
					pathPart = decoded
				}
				dest := filepath.Join("..", "..", filepath.Dir(filepath.FromSlash(rel)), filepath.FromSlash(pathPart))
				if _, err := os.Stat(dest); err != nil {
					bad = append(bad, fmt.Sprintf("%s:%d → %s", rel, i+1, target))
				}
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("文档里的相对链接找不到目标：\n  %s\n改成实际存在的路径，或删掉死链。", strings.Join(bad, "\n  "))
	}
}
