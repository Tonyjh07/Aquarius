package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// pluginapiSurface 是一张 pluginapi 导出契约面快照：
//   - items 是归一后的导出声明文本（函数签名、常量值、接口方法集、命名类型底层等）；
//   - structs 记导出结构体的字段顺序（只许在末尾追加）；
//   - impl 是函数体与未导出顶层声明的归一文本（导出面没变但实现改了 → 补丁号）。
type pluginapiSurface struct {
	items   map[string]string
	structs map[string][]string
	impl    map[string]string
}

// pluginapiDiff 两张契约面的差异分类，对应独立语义化版本的三种处置。
type pluginapiDiff struct {
	additions   []string
	breaking    []string
	implChanges []string
}

// pluginapiCheck 发版前对 pluginapi 契约的判定。
type pluginapiCheck struct {
	lastTag     string
	minor       int
	patch       int
	additions   []string
	breaking    []string
	implChanges []string
}

// nextTag 按改动类型决定下一枚契约 tag：只增 → minor、仅实现变更 → patch、无变化 → 空。
func (c pluginapiCheck) nextTag() string {
	if len(c.breaking) > 0 {
		return ""
	}
	if len(c.additions) > 0 {
		return fmt.Sprintf("pluginapi/v1.%d.0", c.minor+1)
	}
	if len(c.implChanges) > 0 {
		return fmt.Sprintf("pluginapi/v1.%d.%d", c.minor, c.patch+1)
	}
	return ""
}

// surfaceFmt 把 go/types 的值渲染成稳定文本：参数名不进签名（参数改名不是契约变更）、
// 本包类型不带前缀、导入类型用完整 import 路径。
type surfaceFmt struct {
	local *types.Package
}

func (f surfaceFmt) named(obj *types.TypeName) string {
	if obj.Pkg() == nil || (f.local != nil && obj.Pkg() == f.local) {
		return obj.Name()
	}
	return obj.Pkg().Path() + "." + obj.Name()
}

func (f surfaceFmt) typeArgs(args *types.TypeList) string {
	if args == nil || args.Len() == 0 {
		return ""
	}
	parts := make([]string, args.Len())
	for i := 0; i < args.Len(); i++ {
		parts[i] = f.typeStr(args.At(i))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (f surfaceFmt) typeStr(t types.Type) string {
	switch t := t.(type) {
	case *types.Basic:
		return t.Name()
	case *types.Pointer:
		return "*" + f.typeStr(t.Elem())
	case *types.Slice:
		return "[]" + f.typeStr(t.Elem())
	case *types.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), f.typeStr(t.Elem()))
	case *types.Map:
		return "map[" + f.typeStr(t.Key()) + "]" + f.typeStr(t.Elem())
	case *types.Chan:
		switch t.Dir() {
		case types.SendOnly:
			return "chan<- " + f.typeStr(t.Elem())
		case types.RecvOnly:
			return "<-chan " + f.typeStr(t.Elem())
		default:
			return "chan " + f.typeStr(t.Elem())
		}
	case *types.Signature:
		return f.sig(t)
	case *types.Struct:
		return "struct{ " + strings.Join(f.structFields(t), "; ") + " }"
	case *types.Interface:
		return "interface{ " + f.interfaceBody(t) + " }"
	case *types.Named:
		return f.named(t.Obj()) + f.typeArgs(t.TypeArgs())
	case *types.Alias:
		return f.named(t.Obj()) + f.typeArgs(t.TypeArgs())
	case *types.TypeParam:
		return t.Obj().Name()
	case *types.Tuple:
		return f.tuple(t, false)
	case *types.Union:
		var parts []string
		for term := range t.Terms() {
			parts = append(parts, f.typeStr(term.Type()))
		}
		return strings.Join(parts, " | ")
	default:
		return types.TypeString(t, func(p *types.Package) string {
			if f.local != nil && p == f.local {
				return ""
			}
			return p.Path()
		})
	}
}

func (f surfaceFmt) sig(sig *types.Signature) string {
	return "func" + f.tuple(sig.Params(), sig.Variadic()) + f.results(sig.Results())
}

func (f surfaceFmt) results(t *types.Tuple) string {
	if t == nil || t.Len() == 0 {
		return ""
	}
	if t.Len() == 1 {
		return " " + f.typeStr(t.At(0).Type())
	}
	return " " + f.tuple(t, false)
}

func (f surfaceFmt) tuple(t *types.Tuple, variadic bool) string {
	parts := make([]string, t.Len())
	for i := 0; i < t.Len(); i++ {
		typ := t.At(i).Type()
		if variadic && i == t.Len()-1 {
			if sl, ok := typ.(*types.Slice); ok {
				parts[i] = "..." + f.typeStr(sl.Elem())
				continue
			}
		}
		parts[i] = f.typeStr(typ)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func (f surfaceFmt) structFields(t *types.Struct) []string {
	fields := make([]string, 0, t.NumFields())
	for i := 0; i < t.NumFields(); i++ {
		field := t.Field(i)
		desc := field.Name() + " " + f.typeStr(field.Type())
		if field.Anonymous() {
			desc += " (embedded)"
		}
		if !field.Exported() {
			desc += " (unexported)"
		}
		if tag := t.Tag(i); tag != "" {
			desc += " " + strconv.Quote(tag)
		}
		fields = append(fields, desc)
	}
	return fields
}

func (f surfaceFmt) interfaceBody(t *types.Interface) string {
	t.Complete()
	ms := make([]string, 0, t.NumMethods())
	for i := 0; i < t.NumMethods(); i++ {
		m := t.Method(i)
		name := m.Name()
		if !m.Exported() && m.Pkg() != nil && m.Pkg() != f.local {
			name = m.Pkg().Path() + "." + name
		}
		ms = append(ms, name+f.sig(m.Type().(*types.Signature)))
	}
	sort.Strings(ms)
	return strings.Join(ms, "; ")
}

func methodLine(f surfaceFmt, m *types.Func) string {
	sig := m.Type().(*types.Signature)
	recv := "value"
	if sig.Recv() != nil {
		if _, ok := sig.Recv().Type().(*types.Pointer); ok {
			recv = "pointer"
		}
	}
	return recv + " " + f.sig(sig)
}

func collectExportedSurface(s *pluginapiSurface, pkg *types.Package) {
	f := surfaceFmt{local: pkg}
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		switch o := obj.(type) {
		case *types.Const:
			s.items["const:"+name] = f.typeStr(o.Type()) + " = " + o.Val().ExactString()
		case *types.Var:
			s.items["var:"+name] = f.typeStr(o.Type())
		case *types.Func:
			s.items["func:"+name] = f.sig(o.Type().(*types.Signature))
		case *types.TypeName:
			collectTypeSurface(s, f, o)
		}
	}
}

func collectTypeSurface(s *pluginapiSurface, f surfaceFmt, o *types.TypeName) {
	name := o.Name()
	if o.IsAlias() {
		s.items["type:"+name] = "alias " + f.typeStr(o.Type())
		return
	}
	named, ok := o.Type().(*types.Named)
	if !ok {
		s.items["type:"+name] = f.typeStr(o.Type())
		return
	}
	switch u := named.Underlying().(type) {
	case *types.Struct:
		s.items["type:"+name] = "struct"
		s.structs[name] = f.structFields(u)
	case *types.Interface:
		s.items["type:"+name] = "interface{ " + f.interfaceBody(u) + " }"
	default:
		s.items["type:"+name] = "underlying " + f.typeStr(u)
	}
	for i := 0; i < named.NumMethods(); i++ {
		m := named.Method(i)
		if !m.Exported() {
			continue
		}
		s.items["method:"+name+"."+m.Name()] = methodLine(f, m)
	}
}

// parsePluginAPISurface 解析并类型检查一组 pluginapi 源文件（只需标准库导入器：
// 契约模块零三方依赖）。注释不进 AST（parser 不带 comments），所以注释改动不影响结果。
func parsePluginAPISurface(files map[string]string) (pluginapiSurface, error) {
	fset := token.NewFileSet()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	asts := make([]*ast.File, 0, len(names))
	for _, name := range names {
		file, err := parser.ParseFile(fset, name, files[name], 0)
		if err != nil {
			return pluginapiSurface{}, err
		}
		asts = append(asts, file)
	}
	conf := types.Config{Importer: importer.Default(), IgnoreFuncBodies: true}
	pkg, err := conf.Check("pluginapi", fset, asts, nil)
	if err != nil {
		return pluginapiSurface{}, fmt.Errorf("type-check pluginapi: %w", err)
	}
	surface := pluginapiSurface{
		items:   map[string]string{},
		structs: map[string][]string{},
		impl:    map[string]string{},
	}
	collectExportedSurface(&surface, pkg)
	collectImplSurface(&surface, fset, asts)
	return surface, nil
}

func collectImplSurface(s *pluginapiSurface, fset *token.FileSet, files []*ast.File) {
	for _, file := range files {
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Body == nil {
					continue
				}
				key := "func:" + d.Name.Name
				if d.Recv != nil && len(d.Recv.List) > 0 {
					key = "method:" + recvTypeName(d.Recv.List[0].Type) + "." + d.Name.Name
				}
				s.impl[key] = nodeText(fset, d.Body)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if specExportedName(spec) != "" {
						continue
					}
					s.impl["decl:"+specKey(spec)] = nodeText(fset, spec)
				}
			}
		}
	}
}

func recvTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	case *ast.IndexListExpr:
		return recvTypeName(t.X)
	default:
		return "?"
	}
}

func specExportedName(spec ast.Spec) string {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		if s.Name.IsExported() {
			return s.Name.Name
		}
	case *ast.ValueSpec:
		for _, n := range s.Names {
			if n.IsExported() {
				return n.Name
			}
		}
	}
	return ""
}

func specKey(spec ast.Spec) string {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		return s.Name.Name
	case *ast.ValueSpec:
		if len(s.Names) > 0 {
			return s.Names[0].Name
		}
	}
	return "?"
}

func nodeText(fset *token.FileSet, node ast.Node) string {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, node); err != nil {
		return ""
	}
	return buf.String()
}

// diffPluginAPISurface 把契约面差异分成只增（minor）、破坏（必须开 v2）与实现变更（patch）。
func diffPluginAPISurface(old, cur pluginapiSurface) pluginapiDiff {
	var d pluginapiDiff
	for key, oldVal := range old.items {
		newVal, ok := cur.items[key]
		if !ok {
			d.breaking = append(d.breaking, "removed "+key+" (was "+oldVal+")")
			continue
		}
		if oldVal != newVal {
			d.breaking = append(d.breaking, "changed "+key+": "+oldVal+" -> "+newVal)
		}
	}
	for key := range cur.items {
		if _, ok := old.items[key]; !ok {
			d.additions = append(d.additions, "added "+key)
		}
	}
	for name, oldFields := range old.structs {
		newFields, ok := cur.structs[name]
		if !ok {
			continue // 类型删改或换了形态：items 里已记
		}
		if !structFieldsPrefix(oldFields, newFields) {
			d.breaking = append(d.breaking, "changed struct "+name+" fields (existing fields must stay unchanged and ordered; only append at the end)")
			continue
		}
		for _, field := range newFields[len(oldFields):] {
			d.additions = append(d.additions, "added field "+name+"."+strings.Fields(field)[0])
		}
	}
	for key, oldVal := range old.impl {
		newVal, ok := cur.impl[key]
		if !ok {
			d.implChanges = append(d.implChanges, "removed "+key)
			continue
		}
		if oldVal != newVal {
			d.implChanges = append(d.implChanges, "changed "+key)
		}
	}
	for key := range cur.impl {
		if _, ok := old.impl[key]; !ok {
			d.implChanges = append(d.implChanges, "added "+key)
		}
	}
	sort.Strings(d.additions)
	sort.Strings(d.breaking)
	sort.Strings(d.implChanges)
	return d
}

func structFieldsPrefix(old, cur []string) bool {
	if len(cur) < len(old) {
		return false
	}
	for i := range old {
		if cur[i] != old[i] {
			return false
		}
	}
	return true
}

var pluginapiTagPattern = regexp.MustCompile(`^pluginapi/v1\.(\d+)\.(\d+)$`)

// latestPluginAPITag 从 v1 契约 tag 里挑最高版本。将来 v2 是独立目录模块
// （`pluginapi/v2/`，tag 形如 `pluginapi/v2/v2.x.y`），不参与 v1 的这条版本线。
func latestPluginAPITag(tags []string) (tag string, minor, patch int, err error) {
	minor, patch = -1, -1
	for _, raw := range tags {
		raw = strings.TrimSpace(raw)
		m := pluginapiTagPattern.FindStringSubmatch(raw)
		if m == nil {
			continue
		}
		mi, _ := strconv.Atoi(m[1])
		pa, _ := strconv.Atoi(m[2])
		if mi > minor || (mi == minor && pa > patch) {
			minor, patch = mi, pa
			tag = raw
		}
	}
	if tag == "" {
		return "", 0, 0, fmt.Errorf("no pluginapi/v1.x.y tag found (fetch tags first)")
	}
	return tag, minor, patch, nil
}

// checkPluginAPI 对比最新契约 tag 与当前工作区的 pluginapi 导出契约面。
func checkPluginAPI() (pluginapiCheck, error) {
	list, err := exec.Command("git", "tag", "--list", "pluginapi/v*").Output()
	if err != nil {
		return pluginapiCheck{}, fmt.Errorf("git tag --list pluginapi/v*: %w", err)
	}
	tag, minor, patch, err := latestPluginAPITag(strings.Fields(string(list)))
	if err != nil {
		return pluginapiCheck{}, err
	}
	oldFiles, err := pluginAPIFilesAtTag(tag)
	if err != nil {
		return pluginapiCheck{}, err
	}
	newFiles, err := pluginAPIFilesWorktree()
	if err != nil {
		return pluginapiCheck{}, err
	}
	oldSurface, err := parsePluginAPISurface(oldFiles)
	if err != nil {
		return pluginapiCheck{}, fmt.Errorf("%s: %w", tag, err)
	}
	newSurface, err := parsePluginAPISurface(newFiles)
	if err != nil {
		return pluginapiCheck{}, err
	}
	diff := diffPluginAPISurface(oldSurface, newSurface)
	return pluginapiCheck{
		lastTag:     tag,
		minor:       minor,
		patch:       patch,
		additions:   diff.additions,
		breaking:    diff.breaking,
		implChanges: diff.implChanges,
	}, nil
}

func pluginAPIFilesAtTag(tag string) (map[string]string, error) {
	list, err := exec.Command("git", "ls-tree", "-r", "--name-only", tag, "--", "pluginapi").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", tag, err)
	}
	files := map[string]string{}
	for _, path := range strings.Fields(string(list)) {
		if !isPluginAPIContractFile(path) {
			continue
		}
		body, err := exec.Command("git", "show", tag+":"+path).Output()
		if err != nil {
			return nil, fmt.Errorf("git show %s:%s: %w", tag, path, err)
		}
		files[path] = string(body)
	}
	return files, nil
}

func pluginAPIFilesWorktree() (map[string]string, error) {
	entries, err := os.ReadDir("pluginapi")
	if err != nil {
		return nil, fmt.Errorf("read pluginapi/: %w", err)
	}
	files := map[string]string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.ToSlash(filepath.Join("pluginapi", entry.Name()))
		if !isPluginAPIContractFile(path) {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		files[path] = string(body)
	}
	return files, nil
}

// isPluginAPIContractFile 只收 module 根目录下的非测试 Go 文件：_test.go 不是契约，
// go.mod 的 Go 版本下限不是契约面，将来的 pluginapi/v2 是子目录里的另一个 module。
func isPluginAPIContractFile(path string) bool {
	if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
		return false
	}
	rest, ok := strings.CutPrefix(path, "pluginapi/")
	return ok && rest != "" && !strings.Contains(rest, "/")
}

func pluginAPIBreakingError(c pluginapiCheck) error {
	return fmt.Errorf("pluginapi v1 only allows additions; breaking changes since %s require a new pluginapi/v2 module:\n  - %s", c.lastTag, strings.Join(c.breaking, "\n  - "))
}

func printPluginAPICheck(c pluginapiCheck) {
	fmt.Printf("pluginapi: latest tag %s\n", c.lastTag)
	for _, item := range c.breaking {
		fmt.Println("  breaking:", item)
	}
	for _, item := range c.additions {
		fmt.Println("  added:", item)
	}
	for _, item := range c.implChanges {
		fmt.Println("  impl:", item)
	}
	switch {
	case len(c.breaking) > 0:
		fmt.Println("verdict: breaking change; open pluginapi/v2 (do not tag v1)")
	case len(c.additions) > 0:
		fmt.Printf("verdict: additive change; tag %s\n", c.nextTag())
	case len(c.implChanges) > 0:
		fmt.Printf("verdict: implementation-only change; tag %s\n", c.nextTag())
	default:
		fmt.Println("verdict: no contract change; do not tag pluginapi")
	}
}

func runPluginAPICheck() error {
	c, err := checkPluginAPI()
	if err != nil {
		return err
	}
	printPluginAPICheck(c)
	if len(c.breaking) > 0 {
		return pluginAPIBreakingError(c)
	}
	return nil
}

func printPluginAPINextSteps(c pluginapiCheck) {
	fmt.Println()
	next := c.nextTag()
	if next == "" {
		fmt.Printf("pluginapi contract unchanged since %s: do not tag pluginapi\n", c.lastTag)
		return
	}
	if len(c.additions) > 0 {
		fmt.Println("pluginapi contract additions since", c.lastTag+":")
		for _, item := range c.additions {
			fmt.Println("  +", item)
		}
	} else {
		fmt.Println("pluginapi implementation changed since", c.lastTag+":")
		for _, item := range c.implChanges {
			fmt.Println("  ~", item)
		}
	}
	fmt.Printf("  git tag -a %s -m \"Aquarius %s\"\n", next, next)
	fmt.Printf("  git push origin %s\n", next)
}
