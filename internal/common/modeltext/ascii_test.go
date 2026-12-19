package modeltext

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestModelTextIsASCII modeltext 集中了「进模型上下文的内置文案」，按硬规则
// 一律英文（D36）。这里用 go/parser 逐字面量断言 ASCII，而不是逐个引用常量：
// 新增一条文案不用改测试，且注释/标识符不受影响（只查 StringLit）。
//
// 中文一旦漏进上下文不会有行为差异，只有门禁能拦住这种漏入。
func TestModelTextIsASCII(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	fset := token.NewFileSet()
	n := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(f, func(node ast.Node) bool {
			lit, ok := node.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, uerr := strconv.Unquote(lit.Value)
			if uerr != nil {
				t.Fatalf("%s: unquote %s: %v", fset.Position(lit.Pos()), lit.Value, uerr)
			}
			n++
			for _, r := range s {
				if r < 0x20 || r > 0x7e {
					if r == '\n' || r == '\t' || r == '—' {
						continue
					}
					t.Fatalf("%s 含非 ASCII 字符 %q（U+%04X）：模型面文案一律英文",
						fset.Position(lit.Pos()), r, r)
				}
			}
			return true
		})
	}
	if n == 0 {
		t.Fatal("modeltext 未解析到任何字符串字面量：文件名/结构变了？")
	}
}
