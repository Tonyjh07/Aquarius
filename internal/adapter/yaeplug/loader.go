package yaeplug

// loader.go 解释装载：每插件一个 yaegi 解释器实例，顺序 Eval 目录里的 .go 文件，
// 再按清单 entry 取出工厂函数。eval 的失败就地记因拒载（软启动：一个插件的语法错、
// 引用了不存在的符号，都不影响其他插件）。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
	"github.com/traefik/yaegi/interp"
)

// entryFunc 动态插件入口的固定签名（dynamic-plugin-design.md §5）：返回 FaceSet
// 而不是裸 Instance——供给面包装只能在作者代码的静态赋值点生成。
type entryFunc = func(*v1.Host) (v1.FaceSet, error)

// buildFactory 解释装载一个插件目录，产出交给 tierone 的 Factory。
func buildFactory(d decl, dir string) (v1.Factory, error) {
	i := interp.New(interp.Options{})
	if err := i.Use(symbols()); err != nil {
		return nil, errf(fmt.Errorf("interpreter symbols: %w", err))
	}
	files, err := goFiles(dir)
	if err != nil {
		return nil, errf(err)
	}
	if len(files) == 0 {
		return nil, refusal("plugin.t3.no_source", "name", d.Name)
	}
	// 逐文件顺序 Eval：同一包的顶层符号在解释器里累积，跨文件引用按文件序可见。
	for _, f := range files {
		if _, err := i.EvalPath(f); err != nil {
			return nil, errf(fmt.Errorf("%s: %w", filepath.Base(f), err))
		}
	}
	sym, err := i.Eval(d.Entry.Pkg + "." + d.Entry.Func)
	if err != nil {
		return nil, refusal("plugin.t3.entry_not_found", "name", d.Name, "entry", d.Entry.Pkg+"."+d.Entry.Func, "err", err)
	}
	entry, ok := sym.Interface().(entryFunc)
	if !ok {
		return nil, refusal("plugin.t3.entry_bad_signature", "name", d.Name,
			"want", "func(*pluginapi.Host) (pluginapi.FaceSet, error)")
	}
	return &dynamicFactory{manifest: d.manifest(), entry: entry}, nil
}

// goFiles 目录下的 .go 文件，按名排序（同一批文件里先声明的符号供后面引用；排序让
// 装载顺序确定，测试与线上行为一致）。子目录不进（一个插件一个包，平铺）。
func goFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, en := range entries {
		// 测试文件不装载：作者把开发目录原样拷进 plugins 是常见做法，而 _test.go 依赖
		// testing 与编译期才有的断言，Eval 到它必然报因，把整个插件拖成拒载。
		if en.IsDir() || !strings.HasSuffix(en.Name(), ".go") || strings.HasSuffix(en.Name(), "_test.go") {
			continue
		}
		out = append(out, filepath.Join(dir, en.Name()))
	}
	sort.Strings(out)
	return out, nil
}
