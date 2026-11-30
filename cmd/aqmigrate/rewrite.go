package main

// rewrite.go 落盘：把主包源码与并入的兄弟包摊到同一个目录，生成 Tier-3 入口骨架与
// plugin.json。改写一律按字节区间打补丁（先算好区间再倒序替换），保注释与空行原样。
//
// 合并兄弟包时只做三件机械事：改包名、删掉指向它的 import 行、去掉 `store.X` 这类
// 限定符。符号重名在检查阶段就拒掉，不在这里兜。

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// migrate 写目标目录，返回给作者看的后续步骤。
func migrate(o options, j *job) error {
	out, err := filepath.Abs(o.out)
	if err != nil {
		return err
	}
	if err := ensureEmptyDir(out); err != nil {
		return err
	}
	pkgName := j.main.name
	if o.pkg != "" {
		pkgName = o.pkg
	}
	written, err := j.writeSources(out, pkgName)
	if err != nil {
		return err
	}
	entryName := o.entry
	renamed := false
	if !j.main.hasEntry(o.entry) {
		entryName = j.freeEntryName(o.entry)
		renamed = entryName != o.entry
		path, err := writeEntry(out, j.main, pkgName, entryName)
		if err != nil {
			return err
		}
		written = append(written, path)
	}
	if err := writeManifest(out, o, j, pkgName, entryName); err != nil {
		return err
	}
	names := make([]string, 0, len(written))
	for _, p := range written {
		names = append(names, filepath.Base(p))
	}
	fmt.Fprintf(stdout, "已写入 %s（%d 个文件）：%s\n", out, len(names), strings.Join(names, "、"))
	fmt.Fprintln(stdout, "后续三步：")
	fmt.Fprintln(stdout, "  1. 改 zz_tier3_entry.go 里标了 TODO 的那行，指向你自己的构造函数；")
	fmt.Fprintln(stdout, "  2. 核对 plugin.json 的 provides / locales / capabilities（按代码里的声明猜的，未必等于实际挂载的面）；")
	fmt.Fprintf(stdout, "  3. 把整个目录拷到 <profile>/plugins/%s/，在 /plugin 里启用。\n", filepath.Base(out))
	if renamed {
		fmt.Fprintf(stdout, "注意：源包里已有 %s，生成的入口改叫 %s（同名会让 go build 报重复声明），plugin.json 已按它写。\n", o.entry, entryName)
	}
	return nil
}

func ensureEmptyDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return os.MkdirAll(dir, 0o755)
		}
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("目标目录 %s 非空：换一个目录，或先手工清空（本工具不覆盖已有文件）", dir)
	}
	return nil
}

func writeFile(path string, data []byte) (string, error) {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("写 %s：%w", path, err)
	}
	return path, nil
}

func writeMain(out string, p *pkg, pkgName string, merges []*pkg) ([]string, error) {
	var written []string
	for _, f := range p.files {
		var ops []patchOp
		if pkgName != p.name {
			ops = append(ops, patchOp{start: offsetOf(p.fset, f.ast.Name.Pos()), end: offsetOf(p.fset, f.ast.Name.End()), text: pkgName})
		}
		for _, m := range merges {
			ops = append(ops, stripRefs(f, p.fset, m, p.importPathOf(m.dir))...)
		}
		data := patch(f.src, ops)
		path, err := writeFile(filepath.Join(out, filepath.Base(f.path)), data)
		if err != nil {
			return nil, err
		}
		written = append(written, path)
	}
	return written, nil
}

// outFile 一个待写的源码文件，记住它原属哪个包（fset 与顶层声明表来自那里）。
type outFile struct {
	src   *srcFile
	owner *pkg
}

// writeSources 把主包与并入的兄弟包合成**一个**源码文件。
//
// 为什么不用多文件：装载器逐文件 Eval，同一包里后定义的符号对前面的文件不可见，而
// Tier-1 项目本来没有这个约束——它既可以有跨文件前向引用，也可以有互相引用。排序能治
// 前者、治不了后者，合成一个文件两种都没有。代价是丢掉文件边界，作者改完 Tier-1 源码
// 要重跑工具。
func (j *job) writeSources(out, pkgName string) ([]string, error) {
	var parts []namedSrc
	fset := token.NewFileSet()
	for _, of := range j.outFiles() {
		data := patch(of.src.src, j.fileOps(of.src, of.owner, pkgName))
		name := filepath.Base(of.src.path)
		f, err := parser.ParseFile(fset, name, data, parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("%s 改写后无法解析（工具 bug，请报告）：%w", name, err)
		}
		parts = append(parts, namedSrc{name: name, src: data, ast: f, fset: fset})
	}
	merged, err := combine(pkgName, parts)
	if err != nil {
		return nil, err
	}
	path, err := writeFile(filepath.Join(out, "plugin.go"), merged)
	if err != nil {
		return nil, err
	}
	return []string{path}, nil
}

// outFiles 主包与被合并包的全部源码文件。
func (j *job) outFiles() []*outFile {
	var out []*outFile
	for _, f := range j.main.files {
		out = append(out, &outFile{src: f, owner: j.main})
	}
	for _, m := range j.merges {
		for _, f := range m.files {
			out = append(out, &outFile{src: f, owner: m})
		}
	}
	return out
}

// fileOps 一个文件要做的改写：改包名、去掉对被合并兄弟包的引用。
func (j *job) fileOps(f *srcFile, owner *pkg, pkgName string) []patchOp {
	var ops []patchOp
	if pkgName != owner.name {
		ops = append(ops, patchOp{start: offsetOf(owner.fset, f.ast.Name.Pos()), end: offsetOf(owner.fset, f.ast.Name.End()), text: pkgName})
	}
	for _, m := range j.merges {
		ops = append(ops, stripRefs(f, owner.fset, m, j.main.importPathOf(m.dir))...)
	}
	return ops
}

// stripRefs 一个文件对某个被合并包的引用：删掉指向它的 import 行，把 `store.X` 改成
// `X`。目标包里没有的符号（比如它自己新建的同名局部变量）不动——判据是 target 的
// 顶层声明表。
func stripRefs(f *srcFile, fset *token.FileSet, target *pkg, importPath string) []patchOp {
	var ops []patchOp
	found := false
	for _, spec := range f.ast.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != importPath {
			continue
		}
		found = true
		s, e := lineSpan(f.src, offsetOf(fset, spec.Pos()), offsetOf(fset, spec.End()))
		start, end := widenImportSpan(f.src, s, e)
		ops = append(ops, patchOp{start: start, end: end})
	}
	if !found || importPath == "" {
		return ops
	}
	alias := importAlias(f, importPath)
	if alias == "_" || alias == "." {
		return ops // 匿名/点导入没有限定符可去
	}
	ast.Inspect(f.ast, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if !ok || !isLocalRef(x.Name, alias, target.name) {
			return true
		}
		if !target.scope[sel.Sel.Name] || !ast.IsExported(sel.Sel.Name) {
			return true
		}
		ops = append(ops, patchOp{start: offsetOf(fset, sel.Pos()), end: offsetOf(fset, sel.End()), text: sel.Sel.Name})
		return true
	})
	return ops
}

// isLocalRef 这个标识符是不是指向被合并的包：有别名就用别名，没别名用包名。
func isLocalRef(name, alias, pkgName string) bool {
	if alias != "" {
		return name == alias
	}
	return name == pkgName
}

func importAlias(f *srcFile, importPath string) string {
	for _, spec := range f.ast.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != importPath {
			continue
		}
		if spec.Name != nil {
			return spec.Name.Name
		}
		return ""
	}
	return ""
}

// patchOp 一处文本替换。
type patchOp struct {
	start, end int
	text       string
}

// patch 倒序应用区间替换：区间互不重叠（selector 与它所在的行不交叉），倒序保证靠前的
// 位置不受已替换文本的长度变化影响。每次拼一份新缓冲，不在原切片上原地搬——内层
// append 复用底层数组时，前后两段会互相覆盖。
func patch(src []byte, ops []patchOp) []byte {
	sort.Slice(ops, func(i, j int) bool { return ops[i].start > ops[j].start })
	out := src
	for _, op := range ops {
		next := make([]byte, 0, len(out)-(op.end-op.start)+len(op.text))
		next = append(next, out[:op.start]...)
		next = append(next, op.text...)
		next = append(next, out[op.end:]...)
		out = next
	}
	return out
}

func offsetOf(fset *token.FileSet, pos token.Pos) int {
	return fset.Position(pos).Offset
}

// lineSpan 从 pos 所在行的行首到 end 所在行的行尾（含换行）——删 import 行时整行拿走，
// 不留下空行。
func lineSpan(src []byte, start, end int) (int, int) {
	for start > 0 && src[start-1] != '\n' {
		start--
	}
	for end < len(src) && src[end] != '\n' {
		end++
	}
	if end < len(src) {
		end++
	}
	return start, end
}

// widenImportSpan 删 import 行时连旁边的分组空行一起带走：import 块里唯一一条第三方
// 依赖被删走后，会剩「空行 + )」或「空行 + 下一条」，看着像漏删。只吞一侧，且吞之前
// 确认另一侧是非空行——连续两行都空说明那是两个分组之间的间隔，动了会把分组连起来。
func widenImportSpan(src []byte, start, end int) (int, int) {
	if s, ok := prevBlankLine(src, start); ok {
		return s, end
	}
	return start, nextBlankLine(src, end)
}

// prevBlankLine start 的前一行是否空行（且再前一行非空），返回该空行行首。
func prevBlankLine(src []byte, start int) (int, bool) {
	if start < 2 || src[start-1] != '\n' {
		return 0, false
	}
	prevEnd := start - 1
	prevStart := lineStartOf(src, prevEnd)
	if strings.TrimSpace(string(src[prevStart:prevEnd])) != "" {
		return 0, false
	}
	if prevStart < 2 {
		return 0, false
	}
	beforeEnd := prevStart - 1
	beforeStart := lineStartOf(src, beforeEnd)
	if strings.TrimSpace(string(src[beforeStart:beforeEnd])) == "" {
		return 0, false
	}
	return prevStart, true
}

// nextBlankLine end 所在行是空行时，返回它下一行的行首。
func nextBlankLine(src []byte, end int) int {
	lineEnd := end
	for lineEnd < len(src) && src[lineEnd] != '\n' {
		lineEnd++
	}
	if strings.TrimSpace(string(src[end:lineEnd])) != "" || lineEnd >= len(src) {
		return end
	}
	return lineEnd + 1
}

// lineStartOf pos 所在行的行首偏移。
func lineStartOf(src []byte, pos int) int {
	for pos > 0 && src[pos-1] != '\n' {
		pos--
	}
	return pos
}

// writeManifest 写 plugin.json。provides 优先取代码里 Manifest 的声明，退而用方法集
// 推断——两者都可能与运行时的实际挂载不同，所以输出里提示作者核对。locales 与
// capabilities 只能从 Manifest 字面量里搬：它们是给管理面看的声明，推不出来，缺了
// 设置页与面板就说不出自己带哪些语种（或声明了未实现的能力）。
func writeManifest(out string, o options, j *job, pkgName, entryName string) error {
	name := o.name
	if name == "" {
		name = filepath.Base(out)
	}
	provides := j.main.declaredProvides()
	if len(provides) == 0 {
		if _, fs, ok := j.main.bestEntryType(); ok {
			for _, f := range fs {
				provides = append(provides, f.port)
			}
		}
	}
	m := manifestFile{
		Name:         name,
		Entry:        entryJSON{Pkg: pkgName, Func: entryName},
		Provides:     provides,
		Capabilities: j.main.declaredStrings("Capabilities"),
		Locales:      j.main.declaredStrings("Locales"),
		Risk:         "confirm",
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	_, err = writeFile(filepath.Join(out, "plugin.json"), append(data, '\n'))
	return err
}

type manifestFile struct {
	Name         string    `json:"name"`
	Entry        entryJSON `json:"entry"`
	Provides     []string  `json:"provides"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Locales      []string  `json:"locales,omitempty"`
	Risk         string    `json:"risk,omitempty"`
}

type entryJSON struct {
	Pkg  string `json:"pkg"`
	Func string `json:"func"`
}
