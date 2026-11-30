package main

// combine.go 把多份源码合成一个文件。Tier-1 项目按包拆文件，动态插件逐文件解释时
// 「后面文件定义的符号前面的文件看不见」，还可能两个文件互相引用——排序只能治前者。
// 合成一份源码后两种问题都不存在，代价是丢掉文件边界。

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// namedSrc 一份改写后的源码，带原文件名（合并时用来分隔与报错）。
type namedSrc struct {
	name string
	src  []byte
	ast  *ast.File
	fset *token.FileSet
}

// combine 合成一个文件：统一 package 子句、合并去重 import、按文件名序拼各文件的声明。
func combine(pkgName string, parts []namedSrc) ([]byte, error) {
	imports, err := mergeImports(parts)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].name < parts[j].name })

	var b bytes.Buffer
	fmt.Fprintf(&b, "package %s\n\n", pkgName)
	if len(imports) > 0 {
		b.WriteString("import (\n")
		for i, im := range imports {
			if i > 0 && isStdImport(imports[i-1].path) && !isStdImport(im.path) {
				b.WriteString("\n") // 标准库与第三方分组，gofmt 的常见样子
			}
			b.WriteString("\t" + im.line() + "\n")
		}
		b.WriteString(")\n\n")
	}
	for _, p := range parts {
		fmt.Fprintf(&b, "// ---- 原 %s ----\n\n", p.name)
		b.Write(dropBuildConstraints(stripHeader(p)))
		b.WriteString("\n")
	}
	out, err := format.Source(b.Bytes())
	if err != nil {
		return nil, fmt.Errorf("合并后的源码语法不合法：%w（多半是两处声明重名，先改名再迁）", err)
	}
	return out, nil
}

// stripHeader 去掉一个文件的 package 子句与 import 声明，只留声明体。
func stripHeader(p namedSrc) []byte {
	var ops []patchOp
	if p.ast.Name != nil {
		s, e := lineSpan(p.src, offsetOf(p.fset, p.ast.Package), offsetOf(p.fset, p.ast.Name.End()))
		ops = append(ops, patchOp{start: s, end: e})
	}
	for _, d := range p.ast.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.IMPORT {
			continue
		}
		s, e := lineSpan(p.src, offsetOf(p.fset, gd.Pos()), offsetOf(p.fset, gd.End()))
		ops = append(ops, patchOp{start: s, end: e})
	}
	return patch(p.src, ops)
}

// importSpec 一条 import：别名（可空）与路径。
type importSpec struct {
	alias string
	path  string
}

func (s importSpec) line() string {
	if s.alias == "" {
		return strconv.Quote(s.path)
	}
	return s.alias + " " + strconv.Quote(s.path)
}

// mergeImports 汇总各文件的 import 并去重。同一个包在两处用了不同别名时直接报错：
// 合并后一个文件里只能有一个名字，工具不替作者挑。
func mergeImports(parts []namedSrc) ([]importSpec, error) {
	seen := make(map[string]string, 8)
	for _, p := range parts {
		for _, spec := range p.ast.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			alias := ""
			if spec.Name != nil {
				alias = spec.Name.Name
			}
			if prev, dup := seen[path]; dup {
				if prev != alias {
					return nil, fmt.Errorf("同一个包 %q 在两处用了不同名字（%q 与 %q）：合并后只能留一个，先统一别名", path, prev, alias)
				}
				continue
			}
			seen[path] = alias
		}
	}
	out := make([]importSpec, 0, len(seen))
	for path, alias := range seen {
		out = append(out, importSpec{alias: alias, path: path})
	}
	// 标准库在前、组内按路径：与 gofmt 的常见分组一致，读起来不用先扫一遍。
	sort.Slice(out, func(i, j int) bool {
		si, sj := isStdImport(out[i].path), isStdImport(out[j].path)
		if si != sj {
			return si
		}
		return out[i].path < out[j].path
	})
	return out, nil
}

func isStdImport(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// dropBuildConstraints 去掉 build 约束行：它们只在文件头部有意义，拼到中段会让整个
// 合并源码按某个标签失效。顺带把包注释改成「原包」——合到一处后它不再描述一个独立包。
func dropBuildConstraints(src []byte) []byte {
	var out bytes.Buffer
	for _, line := range bytes.Split(src, []byte("\n")) {
		t := strings.TrimSpace(string(line))
		if strings.HasPrefix(t, "//go:build") || strings.HasPrefix(t, "// +build") {
			continue
		}
		if strings.HasPrefix(t, "// Package ") {
			line = bytes.Replace(line, []byte("// Package "), []byte("// 原包 "), 1)
		}
		out.Write(line)
		out.WriteByte('\n')
	}
	return out.Bytes()
}
