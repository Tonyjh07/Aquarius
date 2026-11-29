package pluginapi

// yaegi_test.go 符号表的对账守卫：Exports() 与包的真实导出面必须逐符号一致。
// 漏一个，动态插件就「明明实现了接口、解释器却认不出」；多一个（符号已删、表没删），
// 插件源码会引用到解释器造不出的名字。判据 = go/parser 扫生产文件的顶层导出声明，
// 与表键双向对账；yaegi.go 自身与测试文件排除在外。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestExportsCoverAllExportedSymbols(t *testing.T) {
	fs2 := token.NewFileSet()
	pkgs, err := parser.ParseDir(fs2, ".", func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go") && fi.Name() != "yaegi.go"
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, ok := pkgs["pluginapi"]
	if !ok {
		t.Fatal("没扫到 pluginapi 包：目录结构变了就核对这条测试")
	}
	want := map[string]bool{}
	for _, f := range pkg.Files {
		for _, d := range f.Decls {
			switch dd := d.(type) {
			case *ast.FuncDecl:
				if dd.Recv == nil && dd.Name.IsExported() {
					want[dd.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, sp := range dd.Specs {
					switch ss := sp.(type) {
					case *ast.TypeSpec:
						if ss.Name.IsExported() {
							want[ss.Name.Name] = true
						}
					case *ast.ValueSpec:
						for _, n := range ss.Names {
							if n.IsExported() {
								want[n.Name] = true
							}
						}
					}
				}
			}
		}
	}
	table := Exports()
	if len(table) != 1 {
		t.Fatalf("符号表应有且只有一个包键，实际 %d 个", len(table))
	}
	// 键必须是 yaegi Use 约定的两段形状（import 路径/包名），少一段 Use 会拆错。
	if _, ok := table[pkgPath]; !ok {
		t.Fatalf("符号表缺包键 %q", pkgPath)
	}
	got := map[string]bool{}
	for name := range table[pkgPath] {
		got[name] = true
	}
	var missing, extra []string
	for name := range want {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	for name := range got {
		if !want[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Fatalf("导出符号没进 Exports()（插件将认不出这些名字）: %v", missing)
	}
	if len(extra) > 0 {
		t.Fatalf("Exports() 里有已不存在的符号: %v", extra)
	}
}

// TestExportsShapes 表值按 yaegi 的约定给：类型/接口 = nil 指针元数据，函数与常量 =
// 可直接取用的有效值；nil 指针的元素类型用 v.Type().Elem() 看（Value.Elem 对 nil 指针
// 是 invalid）。
func TestExportsShapes(t *testing.T) {
	tab := Exports()[pkgPath]
	if len(tab) == 0 {
		t.Fatal("符号表为空")
	}
	for name, v := range tab {
		if !v.IsValid() {
			t.Errorf("%s: 表值 invalid", name)
			continue
		}
		switch v.Kind() {
		case reflect.Ptr:
			if k := v.Type().Elem().Kind(); k == reflect.Invalid {
				t.Errorf("%s: 指针元数据指向无效类型", name)
			}
		case reflect.Func:
			// 函数按值给出即可。
		}
	}
}
