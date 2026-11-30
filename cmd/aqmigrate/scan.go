package main

// scan.go 读源码、做静态检查。检查项只覆盖「不改写就没法装载」这一类事实：包形状、
// import 能否解释、入口函数在不在、包内类型实现了哪些面。语义层的判断（构造要传什么、
// 初始化顺序）留给作者，工具不猜。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/adapter/yaeplug"
)

// pluginapiPath 契约模块的导入路径（符号表里唯一允许的外部模块）。
const pluginapiPath = "github.com/Tonyjh07/Aquarius/pluginapi"

// finding 一条检查结果。
type finding struct {
	Level string `json:"level"` // error | warn | info
	Code  string `json:"code"`
	Where string `json:"where,omitempty"` // 文件:行
	Msg   string `json:"msg"`
}

// srcFile 一个已解析的源码文件（原文留着，改写时按字节区间打补丁而不是重新打印 AST，
// 避免 go/printer 重排把注释与空行挤乱）。
type srcFile struct {
	path string
	src  []byte
	ast  *ast.File
}

// pkg 一个目录里的一个包。
type pkg struct {
	dir    string
	name   string
	module string // 所在 module 路径，无 go.mod 时为空
	root   string // go.mod 所在目录
	files  []*srcFile
	tests  []string
	dirs   []string
	scope  map[string]bool // 顶层声明名
	fset   *token.FileSet
}

// job 一次迁移的输入：主包 + 要并进来的兄弟包。
type job struct {
	opt    options
	main   *pkg
	merges []*pkg
	merged map[string]bool // 已被 -merge 覆盖的 import 路径
}

// entryTaken 这个名字在合并后的包里已被占用（主包或任一 -merge 包）。
func (j *job) entryTaken(name string) bool {
	if j.main.scope[name] {
		return true
	}
	for _, m := range j.merges {
		if m.scope[name] {
			return true
		}
	}
	return false
}

// freeEntryName 给生成的入口取一个不撞名的名字。Tier-1 插件普遍有
// `func New() pluginapi.Factory` 这个惯例，直接生成 New 会让 go build 报重复声明，
// 解释装载则按文件序悄悄覆盖——两种结果都不该出现。
func (j *job) freeEntryName(want string) string {
	if !j.entryTaken(want) {
		return want
	}
	for _, alt := range []string{want + "FaceSet", "NewPlugin", "Tier3Entry"} {
		if !j.entryTaken(alt) {
			return alt
		}
	}
	for n := 2; ; n++ {
		alt := fmt.Sprintf("%s%d", want, n)
		if !j.entryTaken(alt) {
			return alt
		}
	}
}

func scan(opt options) (*job, error) {
	main, err := readPkg(opt.src)
	if err != nil {
		return nil, err
	}
	j := &job{opt: opt, main: main, merged: map[string]bool{}}
	for _, dir := range opt.merges {
		p, err := readPkg(dir)
		if err != nil {
			return nil, err
		}
		if p.module != main.module {
			return nil, fmt.Errorf("-merge 的 %s 不在同一个 module（%q ≠ %q）", dir, p.module, main.module)
		}
		j.merges = append(j.merges, p)
		j.merged[main.importPathOf(p.dir)] = true
	}
	return j, nil
}

func readPkg(dir string) (*pkg, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, fmt.Errorf("读目录 %s：%w", dir, err)
	}
	p := &pkg{dir: abs, fset: token.NewFileSet(), scope: map[string]bool{}}
	p.root, p.module = findModule(abs)
	for _, en := range entries {
		if en.IsDir() {
			p.dirs = append(p.dirs, en.Name())
			continue
		}
		name := en.Name()
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		full := filepath.Join(abs, name)
		if strings.HasSuffix(name, "_test.go") {
			p.tests = append(p.tests, full)
			continue
		}
		src, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(p.fset, full, src, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("%s 解析失败：%w", name, err)
		}
		if p.name == "" {
			p.name = f.Name.Name
		}
		p.files = append(p.files, &srcFile{path: full, src: src, ast: f})
		p.collect(f)
	}
	sort.Strings(p.tests)
	sort.Strings(p.dirs)
	return p, nil
}

// collect 记顶层声明名：合并时要靠它判断两份源码有没有重名、以及哪些 selector 指向
// 被合并的包。
func (p *pkg) collect(f *ast.File) {
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				p.scope[d.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					p.scope[s.Name.Name] = true
				case *ast.ValueSpec:
					for _, n := range s.Names {
						p.scope[n.Name] = true
					}
				}
			}
		}
	}
}

// findModule 向上找 go.mod，返回所在目录与 module 路径。
func findModule(dir string) (root, path string) {
	d := dir
	for {
		b, err := os.ReadFile(filepath.Join(d, "go.mod"))
		if err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if rest, ok := strings.CutPrefix(line, "module "); ok {
					return d, strings.TrimSpace(rest)
				}
			}
			return d, ""
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", ""
		}
		d = parent
	}
}

// importPathOf 一个目录在 module 里的 import 路径。
func (p *pkg) importPathOf(dir string) string {
	if p.module == "" {
		return ""
	}
	rel, err := filepath.Rel(p.root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	return p.module + "/" + filepath.ToSlash(rel)
}

func (j *job) inspect() []finding {
	out := j.main.checkShape()
	out = append(out, j.main.checkImports(j.merged)...)
	out = append(out, j.checkEntry()...)
	for _, m := range j.merges {
		out = append(out, m.checkShape()...)
		out = append(out, m.checkMergeable(j.main)...)
	}
	sortFindings(out)
	return out
}

// checkShape 包形状：有没有源码、包名能不能当 Tier-3 包、目录是不是平铺。
func (p *pkg) checkShape() []finding {
	if len(p.files) == 0 {
		return []finding{{"error", "no_source", p.dir, "目录里没有可装载的 .go 源码"}}
	}
	var out []finding
	if p.name == "main" {
		out = append(out, finding{"error", "package_main", p.files[0].path,
			"包名是 main：Tier-3 按清单里的包名取入口，改用普通包名（main 包只能在编译期当程序入口）"})
	}
	for _, f := range p.files {
		if f.ast.Name.Name != p.name {
			out = append(out, finding{"error", "multi_package", f.path,
				fmt.Sprintf("同一个目录里有两个包（%s 与 %s）：Tier-3 一个目录一个包", p.name, f.ast.Name.Name)})
		}
	}
	if len(p.tests) > 0 {
		out = append(out, finding{"warn", "test_files", p.tests[0],
			fmt.Sprintf("有 %d 个 _test.go：装载器与迁移都会跳过，但它们在 Tier-3 里不会被执行，别把它们当验收", len(p.tests))})
	}
	if len(p.dirs) > 0 {
		out = append(out, finding{"info", "sub_dirs", p.dir,
			fmt.Sprintf("子目录 %v 不进装载；被主包 import 的那个用 -merge 并进来", p.dirs)})
	}
	return out
}

// checkImports 逐条 import 判可用性：这条决定「放进目录后会不会一装载就拒载」。
func (p *pkg) checkImports(merged map[string]bool) []finding {
	var out []finding
	for _, f := range p.files {
		for _, spec := range f.ast.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			where := p.fset.Position(spec.Pos()).String()
			switch {
			case path == pluginapiPath || yaeplug.SupportedImport(path):
			case path == "unsafe" || path == "syscall":
				out = append(out, finding{"error", "banned_import", where,
					fmt.Sprintf("%q 被解释器黑名单挡掉（能借它逃出 recover 边界或破坏内存安全）", path)})
			case p.isSibling(path):
				if merged[path] {
					continue
				}
				out = append(out, finding{"error", "sibling_pkg", where,
					fmt.Sprintf("import 了同一 module 的兄弟包 %s：Tier-3 一个目录一个包，加 -merge <该包目录> 并进来", path)})
			default:
				out = append(out, finding{"error", "unsupported_import", where,
					fmt.Sprintf("%q 不在解释器符号表里（stdlib 受限集 + pluginapi + 预注册第三方），装载时 import 即拒载", path)})
			}
		}
	}
	return out
}

func (p *pkg) isSibling(path string) bool {
	return p.module != "" && strings.HasPrefix(path, p.module+"/")
}

// checkMergeable 一个兄弟包能不能并进主包：顶层声明重名、文件名撞车、反向依赖，三者
// 任一命中就没法机械合并——让作者先改代码，而不是让工具静默去重或改名。
func (p *pkg) checkMergeable(dst *pkg) []finding {
	var out []finding
	var dup []string
	for name := range p.scope {
		if dst.scope[name] {
			dup = append(dup, name)
		}
	}
	sort.Strings(dup)
	if len(dup) > 0 {
		out = append(out, finding{"error", "merge_name_clash", p.files[0].path,
			fmt.Sprintf("与主包有同名顶层声明 %v：并进一个包后必须唯一，先改名再迁移", dup)})
	}
	for _, f := range p.files {
		base := filepath.Base(f.path)
		for _, d := range dst.files {
			if filepath.Base(d.path) == base {
				out = append(out, finding{"error", "merge_file_clash", f.path,
					fmt.Sprintf("主包已有同名文件 %s：合并后会互相覆盖，先改名", base)})
			}
		}
	}
	if own := dst.importPathOf(dst.dir); own != "" && p.module == dst.module {
		for _, f := range p.files {
			for _, spec := range f.ast.Imports {
				if path, err := strconv.Unquote(spec.Path.Value); err == nil && path == own {
					out = append(out, finding{"error", "merge_cycle", p.fset.Position(spec.Pos()).String(),
						"兄弟包反过来 import 主包：并进一个目录后就是循环依赖，先拆开"})
				}
			}
		}
	}
	return out
}

// checkEntry 入口：Tier-3 要 func(*Host) (FaceSet, error)；只有编译期 Factory 时是
// warn——迁移会生成骨架。
func (j *job) checkEntry() []finding {
	if j.main.hasEntry(j.opt.entry) {
		return nil
	}
	if t, ok := j.main.factoryType(); ok {
		return []finding{{"warn", "factory_only", t.where,
			fmt.Sprintf("只找到编译期入口 %s（Manifest + Create）：迁移会生成 %s 的 Tier-3 骨架，里面有一行 TODO 要你填构造", t.name, j.opt.entry)}}
	}
	return []finding{{"warn", "entry_missing", j.main.dir,
		fmt.Sprintf("没有 %s(*pluginapi.Host) (pluginapi.FaceSet, error)：迁移会生成骨架", j.opt.entry)}}
}

// entrySig 入口函数的形状判定：一个参数（*pluginapi.Host）、两个结果（FaceSet, error）。
func entrySig(fn *ast.FuncDecl) bool {
	if fn.Type.Params == nil || len(fn.Type.Params.List) != 1 || fn.Type.Results == nil {
		return false
	}
	if len(fn.Type.Results.List) != 2 {
		return false
	}
	if !isPtrSel(fn.Type.Params.List[0].Type, "Host") {
		return false
	}
	return isSel(fn.Type.Results.List[0].Type, "FaceSet") && isIdent(fn.Type.Results.List[1].Type, "error")
}

func (p *pkg) hasEntry(name string) bool {
	for _, f := range p.files {
		for _, d := range f.ast.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == name && entrySig(fn) {
				return true
			}
		}
	}
	return false
}

func isPtrSel(e ast.Expr, sel string) bool {
	star, ok := e.(*ast.StarExpr)
	return ok && isSel(star.X, sel)
}

func isSel(e ast.Expr, sel string) bool {
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == sel
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// factoryType 找实现了 pluginapi.Factory 的类型（Manifest + Create），用于提示
// 「这是编译期入口」。
func (p *pkg) factoryType() (entryPoint, bool) {
	for _, t := range p.typeIndex() {
		if t.methods["Manifest"] && t.methods["Create"] {
			return entryPoint{name: t.name, where: t.where}, true
		}
	}
	return entryPoint{}, false
}

// entryPoint 一个候选类型的位置信息（报错与生成骨架都要用）。
type entryPoint struct {
	name  string
	where string
}

func sortFindings(fs []finding) {
	rank := map[string]int{"error": 0, "warn": 1, "info": 2}
	sort.SliceStable(fs, func(i, j int) bool {
		if rank[fs[i].Level] != rank[fs[j].Level] {
			return rank[fs[i].Level] < rank[fs[j].Level]
		}
		return fs[i].Where < fs[j].Where
	})
}

func countLevel(fs []finding, level string) int {
	n := 0
	for _, f := range fs {
		if f.Level == level {
			n++
		}
	}
	return n
}
