package diagram

// lint_test.go 体检器的三条口径：认得的图能过、语法错要报、不认的类型不报。
//
// 第三条最容易写反：mindmap 是合法的 mermaid，只是宿主不画它。报成「解析失败」
// 会让回写去改一张没错的图。

import (
	"strings"
	"testing"
)

// TestLintAcceptsValidDiagrams 五类图各来一张，合法的都得过。
func TestLintAcceptsValidDiagrams(t *testing.T) {
	cases := map[string]string{
		"flowchart": "flowchart TB\n  A[开始] --> B{判断}\n  B -->|是| C[结束]\n  B -->|否| A",
		"sequence":  "sequenceDiagram\n  participant A as 甲\n  participant B as 乙\n  A->>B: 你好\n  B-->>A: 你也好",
		"class":     "classDiagram\n  class Animal {\n    +String name\n    +eat()\n  }\n  Animal <|-- Dog",
		"er":        "erDiagram\n  USER ||--o{ ORDER : places\n  USER {\n    string id\n  }",
		"state":     "stateDiagram-v2\n  [*] --> Idle\n  Idle --> Run: start\n  Run --> [*]: stop",
	}
	for name, src := range cases {
		if err := NewLinter().Lint(src); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestLintReportsSyntaxError 语法错必须报出来，且原因里带位置——回写正文靠它。
func TestLintReportsSyntaxError(t *testing.T) {
	err := NewLinter().Lint("flowchart TB\n  -->\n")
	if err == nil {
		t.Fatal("孤立的 --> 没报错")
	}
	if !strings.Contains(err.Error(), "line") {
		t.Fatalf("错误 = %q，want 带行号", err)
	}
}

// TestLintIgnoresUnsupportedTypes 不支持的图类型不报错：渲染层会回落代码卡并说明，
// 那不是「语法错」，不该触发重写。
func TestLintIgnoresUnsupportedTypes(t *testing.T) {
	cases := []string{
		"mindmap\n  root((中心))\n    A\n    B",
		"gantt\n  title 计划\n  section 一\n  任务 :a1, 2026-01-01, 3d",
		"pie title 占比\n  \"甲\" : 60\n  \"乙\" : 40",
		"",
	}
	for _, src := range cases {
		if err := NewLinter().Lint(src); err != nil {
			t.Errorf("%q 报了 %v", src, err)
		}
	}
}
