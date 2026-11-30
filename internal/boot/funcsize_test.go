package boot

// 超长函数闸门：不手抄函数清单（那会把错误固化成断言），只卡两个数字。超过 100 行的
// 非测试函数总数不得增长，单个函数不得越过上限。拆分现有函数是净收益，所以总数只允许
// 减少；确实要新增长函数，先拆，再在提交说明里写明理由。

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	longFuncThreshold = 100
	// 2026-11-05 收口后的实测值：31 个；2026-11-29 加到 32——多出的是
	// pluginapi/yaegi.go 的 Exports()（146 行，动态插件解释器的符号表）。那是一行一个符号
	// 的清单，拆成几段只会让「导出符号有没有全进表」更难核对，所以按原样留着。
	// 基线只允许减少——拆掉一个就把这个数改小，
	// 否则下一次新增超长函数会正好落在余量里，闸门等于没设。
	longFuncBaseline = 32
	// 最长的是 internal/boot 的 run()（223 行）。留 2 行余量，随手加几行就会顶到闸门，
	// 那时要么拆函数，要么把这里连同理由一起改——两种都得是一次有意识的动作。
	longFuncMaxLines = 225
)

func TestLongFunctionsDoNotGrow(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	type entry struct {
		where string
		lines int
	}
	var long []entry
	maxLines := 0
	for _, top := range []string{"cmd", "internal", "pluginapi"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		werr := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "testdata", "spike", "temp":
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			// 生成文件不设闸门：yaegi extract 产出的符号表是「一行一个符号」的清单
			// （stdlibsub 的 init 最长 298 行），拆开只会让「符号有没有全进表」更难核对。
			if isGenerated(path) {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return perr
			}
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				n := fset.Position(fd.End()).Line - fset.Position(fd.Pos()).Line + 1
				if n > maxLines {
					maxLines = n
				}
				if n > longFuncThreshold {
					rel, _ := filepath.Rel(root, path)
					where := fmt.Sprintf("%s:%d %s", filepath.ToSlash(rel),
						fset.Position(fd.Pos()).Line, fd.Name.Name)
					long = append(long, entry{where, n})
				}
			}
			return nil
		})
		if werr != nil {
			t.Fatalf("walk %s: %v", base, werr)
		}
	}
	if len(long) == 0 {
		t.Fatal("没有扫到任何函数，闸门会形同虚设")
	}
	if len(long) > longFuncBaseline {
		t.Errorf("超 %d 行的非测试函数有 %d 个，基线是 %d；新增的请先拆开",
			longFuncThreshold, len(long), longFuncBaseline)
		for _, e := range long {
			t.Logf("  %s: %d 行", e.where, e.lines)
		}
	}
	// 基线收紧时要看得到当前实测值：只在失败时报数，改基线就只能靠猜。
	t.Logf("超 %d 行的非测试函数 %d 个（基线 %d），最长 %d 行（上限 %d）",
		longFuncThreshold, len(long), longFuncBaseline, maxLines, longFuncMaxLines)
	if maxLines > longFuncMaxLines {
		t.Errorf("最长函数 %d 行，超过上限 %d", maxLines, longFuncMaxLines)
	}
}

// isGenerated 认 Go 惯例的生成标记（`// Code generated ... DO NOT EDIT.`，须在 package
// 声明之前）。stdlib 子集的 go1_22_*.go 都是这样开头的，改它们等于下次同步时白改。
func isGenerated(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 2048)
	n, _ := f.Read(buf)
	return bytes.Contains(buf[:n], []byte("// Code generated"))
}
