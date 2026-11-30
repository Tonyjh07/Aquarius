package main

// faces.go 静态推断包内的类型实现了哪些供给面。判据是方法名集合——与宿主装载后用
// type-assert 看到的接口一致（接口的方法名来自 pluginapi，这里用反射读，不另抄一份
// 方法表）。推断结果只用于两处：提示作者「你实现了几面」，以及生成 FaceSet 的赋值行。

import (
	"go/ast"
	"go/token"
	"reflect"
	"sort"
	"strconv"

	v1 "github.com/Tonyjh07/Aquarius/pluginapi"
)

// face 一个供给面：清单词、FaceSet 字段名、对应接口。
type face struct {
	port  string
	field string
	iface reflect.Type
}

// allFaces 顺序与 pluginapi.FaceSet 的字段声明一致（生成骨架时按这个序写赋值行）。
var allFaces = []face{
	{"tool", "Tool", ifaceOf((*v1.ToolProvider)(nil))},
	{"llm", "LLM", ifaceOf((*v1.LanguageModel)(nil))},
	{"memory", "Memory", ifaceOf((*v1.Memory)(nil))},
	{"ingest", "Ingest", ifaceOf((*v1.Ingestor)(nil))},
	{"output", "Output", ifaceOf((*v1.OutputAdapter)(nil))},
	{"transcribe", "Transcribe", ifaceOf((*v1.Transcriber)(nil))},
	{"synthesize", "Synthesize", ifaceOf((*v1.Synthesizer)(nil))},
	{"secrets", "Secrets", ifaceOf((*v1.SecretProvider)(nil))},
	{"command", "Command", ifaceOf((*v1.CommandProvider)(nil))},
	{"view", "View", ifaceOf((*v1.ViewProvider)(nil))},
	{"settings", "Settings", ifaceOf((*v1.SettingsSectionProvider)(nil))},
}

func ifaceOf(v any) reflect.Type { return reflect.TypeOf(v).Elem() }

var instanceIface = ifaceOf((*v1.Instance)(nil))

// typeInfo 包内一个具名类型的方法名集合。值方法与指针方法合并：这里只做提示与骨架
// 生成，不追求方法集精确（`*T` 的方法集本来就包含 `T` 的值方法）。
type typeInfo struct {
	name    string
	where   string
	methods map[string]bool
}

func (t *typeInfo) implements(iface reflect.Type) bool {
	for i := 0; i < iface.NumMethod(); i++ {
		if !t.methods[iface.Method(i).Name] {
			return false
		}
	}
	return true
}

// faces 这个类型实现了哪些面。
func (t *typeInfo) faces() []face {
	var out []face
	for _, f := range allFaces {
		if t.implements(f.iface) {
			out = append(out, f)
		}
	}
	return out
}

func (t *typeInfo) isInstance() bool { return t.implements(instanceIface) }

// typeIndex 收集包内全部具名非接口类型及其方法。
func (p *pkg) typeIndex() map[string]*typeInfo {
	idx := map[string]*typeInfo{}
	for _, f := range p.files {
		for _, d := range f.ast.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, s := range gd.Specs {
				ts, ok := s.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if _, isIface := ts.Type.(*ast.InterfaceType); isIface {
					continue
				}
				idx[ts.Name.Name] = &typeInfo{
					name:    ts.Name.Name,
					where:   p.fset.Position(ts.Pos()).String(),
					methods: map[string]bool{},
				}
			}
		}
	}
	for _, f := range p.files {
		for _, d := range f.ast.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
				continue
			}
			if t := idx[recvTypeName(fn.Recv.List[0].Type)]; t != nil {
				t.methods[fn.Name.Name] = true
			}
		}
	}
	return idx
}

func recvTypeName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.StarExpr:
		return recvTypeName(e.X)
	case *ast.IndexExpr: // 泛型接收者 T[P]
		return recvTypeName(e.X)
	case *ast.Ident:
		return e.Name
	}
	return ""
}

// bestEntryType 挑一个类型当生成骨架的实例：优先「实现了 Instance 且面最多」——
// Instance 是硬要求（FaceSet.Instance 为空即拒载），面数决定实际能挂几个面。
func (p *pkg) bestEntryType() (*typeInfo, []face, bool) {
	idx := p.typeIndex()
	names := make([]string, 0, len(idx))
	for n := range idx {
		names = append(names, n)
	}
	sort.Strings(names) // 同等条件下按名定序，生成结果可复现
	var best *typeInfo
	var bestFaces []face
	bestScore := 0
	for _, n := range names {
		t := idx[n]
		fs := t.faces()
		score := len(fs) * 10
		if t.isInstance() {
			score += 1000
		}
		if score > bestScore {
			best, bestFaces, bestScore = t, fs, score
		}
	}
	return best, bestFaces, best != nil && (best.isInstance() || len(bestFaces) > 0)
}

// declaredProvides 读代码里 Manifest 的 `Provides: []string{...}` 字面量。它比方法集
// 推断更接近作者的意图（作者可能实现了某个面但选择性声明），所以优先用它。
func (p *pkg) declaredProvides() []string { return p.declaredStrings("Provides") }

// declaredStrings 读 Manifest 字面量里某个 `[]string{...}` 字段。provides / locales /
// capabilities 三处同一种写法，用同一把铲子，免得每加一个字段就抄一遍遍历。
func (p *pkg) declaredStrings(field string) []string {
	for _, f := range p.files {
		var got []string
		ast.Inspect(f.ast, func(n ast.Node) bool {
			kv, ok := n.(*ast.KeyValueExpr)
			if !ok || !isIdent(kv.Key, field) {
				return true
			}
			lit, ok := kv.Value.(*ast.CompositeLit)
			if !ok {
				return true
			}
			for _, e := range lit.Elts {
				if bl, ok := e.(*ast.BasicLit); ok && bl.Kind == token.STRING {
					if s, err := strconv.Unquote(bl.Value); err == nil {
						got = append(got, s)
					}
				}
			}
			return false
		})
		if len(got) > 0 {
			return got
		}
	}
	return nil
}
