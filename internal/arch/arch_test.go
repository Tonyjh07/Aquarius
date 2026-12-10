package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// layer 分层标签（§2/§5 的依赖方向：adapter → port ← app → domain）。
//
// 只按目录前缀判定，不按包名——包名可能重名，目录路径唯一。
type layer string

const (
	layerDomain    layer = "domain"
	layerPort      layer = "port"
	layerApp       layer = "app"
	layerAdapter   layer = "adapter"
	layerPlugin    layer = "plugin"
	layerCmd       layer = "cmd"
	layerPluginAPI layer = "pluginapi"
	layerI18n      layer = "i18n"    // 界面文案表：叶子层，只进不出（D275）
	layerLogging   layer = "logging" // 运行日志：叶子层，只 import i18n（D276）
	layerLegal     layer = "legal"   // 法律正文：叶子层，只 import i18n（D278）
	// 输入历史共用件：GUI 与 TUI 共享的磁盘输入历史。只允许 adapter 与 cmd 引用——
	// app 若拿它当存储用，历史文件就从「前端自己的记事本」变成了内核事实，两条前端
	// 各自的退化行为（文件不可读写即退化为内存）会反过来影响领域状态。
	layerInHistory layer = "inhistory"
	layerOther     layer = "other" // assets 等非分层包
)

// allowedTargets 每一层允许 import 的**内部**层。
//
// 键缺失 = 不作约束（cmd 是装配根，可 import 全部）。
//
// adapter 之间允许互相引用：`atomicfile`、`llm/tokenizer`、`uigui/platform` 这类
// 下层件本来就是被同层复用的（抽共用件正是消除重复的手段）。真正要禁的是
// **反向依赖**（uigui 被别人依赖）与**跨层**（app 摸 adapter），见 TestNoReverseDependency。
//
// i18n 必须单独登记成一层，不能靠 layerOther 兜：other 是「源端 skip、目标端放行」，
// 那样新包就没有任何约束——今天新包只 import 标准库，是因为没人拦而不是因为规矩这么定。
var allowedTargets = map[layer][]layer{
	// domain 与 plugin 也取词：这两个包的不变量报错与状态文案会原样冒到界面（app 只加一层
	// 短语前缀），不取词就只能硬编码中文，英文界面里那半句永远是中文。
	layerDomain:    {layerDomain, layerI18n},
	layerPort:      {layerDomain, layerI18n},
	layerApp:       {layerDomain, layerPort, layerI18n},
	layerAdapter:   {layerDomain, layerPort, layerAdapter, layerPlugin, layerPluginAPI, layerI18n, layerLegal, layerInHistory},
	layerPlugin:    {layerDomain, layerPort, layerPluginAPI, layerI18n},
	layerPluginAPI: {layerPluginAPI},
	layerI18n:      {}, // 文案包谁都不 import：i18n 是叶子
	// 日志包只 import 文案包（日志正文在 log.* 段）；反过来谁都不许 import 日志包——
	// 适配器拿的是装配根注入的 Logf 回调，不是这个包（D276）。
	layerLogging: {layerI18n},
	// 法务正文包同理：四份 md 由 go:embed 打进二进制，读取方是界面适配器；
	// 法务正文包自己只认 i18n.Lang（D278 决策 5）。
	layerLegal: {layerI18n},
	// 输入历史共用件是叶子：只认标准库，连 i18n 都不取词（历史条目不进界面文案）。
	layerInHistory: {},
}

// skippedDirNames 不参与扫描的目录：本地脚手架（不入库）、工具目录、独立子模块。
var skippedDirNames = map[string]bool{
	".git":         true,
	".zcode":       true,
	".idea":        true,
	".vscode":      true,
	"temp":         true,
	"spike":        true,
	"vendor":       true,
	"node_modules": true,
	"testdata":     true,
}

// TestDependencyDirection 分层方向的守门人。
//
// 只约束**生产文件**：测试文件允许借用真实适配器做路径级验收（AGENTS.md「测试要求」），
// 那不是生产代码的跨层直连。
func TestDependencyDirection(t *testing.T) {
	root, modPath := moduleRoot(t)

	var bad []string
	scanned := 0
	walkProd(t, root, modPath, func(file, pkgPath string, imports []string) {
		src := classify(modPath, pkgPath)
		if src == layerOther {
			return
		}
		scanned++
		for _, imp := range imports {
			dst := classify(modPath, imp)
			if dst == layerOther || allows(src, dst) {
				continue
			}
			bad = append(bad, file+": "+string(src)+" 层不得 import "+string(dst)+" 层（"+imp+"）")
		}
	})

	if scanned == 0 {
		t.Fatal("没有扫到任何生产文件，守门测试等于没跑——检查扫描根与跳过规则")
	}
	sort.Strings(bad)
	for _, msg := range bad {
		t.Error(msg)
	}
}

// TestNoReverseDependency 两条现状约束：
//
//   - `cmd` 只进不出：入口包不能被别的包当库引用（装配根本体已抽到 internal/boot）；
//   - `uigui` 不被其他包依赖：界面适配器一旦成为公共依赖，拆包就再也拆不动了。
//     允许的引用方 = 装配根（internal/boot 与 cmd 入口）和 uigui 自身。
func TestNoReverseDependency(t *testing.T) {
	root, modPath := moduleRoot(t)

	const (
		cmdPrefix   = "cmd/"
		bootPrefix  = "internal/boot" // 装配根包：唯一 import uigui 的 internal 包
		uiguiPrefix = "internal/adapter/uigui"
	)
	isAssemblyRoot := func(rel string) bool {
		return strings.HasPrefix(rel, cmdPrefix) || strings.HasPrefix(rel, bootPrefix)
	}

	walkProd(t, root, modPath, func(file, pkgPath string, imports []string) {
		for _, imp := range imports {
			// 只关心本模块内部目标。
			if !strings.HasPrefix(imp, modPath+"/") {
				continue
			}
			relTarget := strings.TrimPrefix(imp, modPath+"/")
			relSource := strings.TrimPrefix(pkgPath, modPath+"/")

			if strings.HasPrefix(relTarget, cmdPrefix) && !strings.HasPrefix(relSource, cmdPrefix) {
				t.Errorf("%s: %s 引用了入口包 %s（cmd 只进不出）", file, relSource, relTarget)
			}
			// uigui 只允许装配根与自身内部使用；internal/* 引用 uigui 就是反向依赖。
			if strings.HasPrefix(relTarget, uiguiPrefix) &&
				!strings.HasPrefix(relSource, uiguiPrefix) &&
				!isAssemblyRoot(relSource) {
				t.Errorf("%s: %s 引用了 %s（界面适配器不能成为公共依赖）", file, relSource, relTarget)
			}
		}
	})
}

// TestGuardCatchesViolation 自检：故意造违规边，判定必须为假。
//
// 守门测试最大的失败模式是「永远绿」——规则写错、扫描根找错、跳过规则吃掉整棵树，
// 都会让守门测试安静地什么都不做。这里直接对判定函数喂正反例。
func TestGuardCatchesViolation(t *testing.T) {
	cases := []struct {
		src, dst layer
		want     bool // true = 允许
	}{
		{layerApp, layerAdapter, false},
		{layerApp, layerPort, true},
		{layerApp, layerDomain, true},
		{layerPort, layerApp, false},
		{layerPort, layerAdapter, false},
		{layerDomain, layerPort, false},
		{layerDomain, layerAdapter, false},
		{layerDomain, layerDomain, true},
		{layerAdapter, layerAdapter, true},
		{layerAdapter, layerPort, true},
		{layerAdapter, layerApp, false},
		{layerPlugin, layerAdapter, false},
		{layerPlugin, layerDomain, true},
		{layerCmd, layerAdapter, true},
		{layerCmd, layerApp, true},
		{layerApp, layerI18n, true},
		{layerAdapter, layerI18n, true},
		{layerI18n, layerApp, false},
		{layerI18n, layerDomain, false},
		{layerCmd, layerLogging, true},
		{layerAdapter, layerLogging, false},
		{layerApp, layerLogging, false},
		{layerLogging, layerI18n, true},
		{layerLogging, layerApp, false},
		{layerLegal, layerI18n, true},
		{layerLegal, layerAdapter, false},
		{layerAdapter, layerLegal, true},
		{layerAdapter, layerInHistory, true},
		{layerApp, layerInHistory, false},
		{layerInHistory, layerAdapter, false},
		{layerInHistory, layerI18n, false},
	}
	for _, c := range cases {
		if got := allows(c.src, c.dst); got != c.want {
			t.Errorf("allows(%s, %s) = %v, want %v", c.src, c.dst, got, c.want)
		}
	}
}

// TestAggregateRootHidesItsMaps 聚合根不得导出 map 字段。
//
// 为什么单立一条：`Conversation.Nodes` 曾经是导出的 map，于是 app、适配器、测试都能
// 绕过方法直接读写整棵树——不变量只在「各方都守规矩」时成立，而这一点没有编译器或
// 运行时兜底。私有化之后，这条规则必须有人盯着，否则下一次「就先导出一下方便」又会
// 把门打开。
//
// 只查 Conversation 一个类型：领域里其它结构（View/Snapshot）是**只读值**，导出是
// 有意的；聚合根自己持有可变结构，才必须封装。
func TestAggregateRootHidesItsMaps(t *testing.T) {
	root, _ := moduleRoot(t)
	file := filepath.Join(root, "internal", "domain", "conversation", "conversation.go")
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", file, err)
	}

	found := false
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "Conversation" {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				t.Fatalf("Conversation 不是结构体")
			}
			found = true
			for _, field := range st.Fields.List {
				if len(field.Names) == 0 {
					continue // 嵌入字段
				}
				for _, name := range field.Names {
					if !name.IsExported() {
						continue
					}
					if _, isMap := field.Type.(*ast.MapType); isMap {
						t.Errorf("Conversation.%s 是导出 map：外部可绕过方法改树，聚合根封装失效", name.Name)
					}
				}
			}
		}
	}
	if !found {
		t.Fatal("没找到 Conversation 定义——守门测试扫错了文件，等于没跑")
	}
}

// allows 判定一条内部依赖边是否合法。
func allows(src, dst layer) bool {
	if src == layerCmd {
		return true // 装配根可以 import 全部
	}
	for _, ok := range allowedTargets[src] {
		if ok == dst {
			return true
		}
	}
	return false
}

// classify 把 import 路径映射到分层标签；非本模块内部包 = layerOther。
func classify(modPath, importPath string) layer {
	prefixes := []struct {
		prefix string
		l      layer
	}{
		{modPath + "/internal/domain", layerDomain},
		{modPath + "/internal/port", layerPort},
		{modPath + "/internal/app", layerApp},
		// replay 是应用层的独立模块（会话重放），与 app 同一套依赖方向：
		// 只碰 domain / port / i18n，工具实例由装配根注入（不 import adapter）。
		{modPath + "/internal/replay", layerApp},
		{modPath + "/internal/adapter", layerAdapter},
		{modPath + "/internal/plugin", layerPlugin},
		{modPath + "/internal/i18n", layerI18n},
		{modPath + "/internal/logging", layerLogging},
		{modPath + "/internal/legal", layerLegal},
		{modPath + "/internal/inhistory", layerInHistory},
		{modPath + "/cmd", layerCmd},
		{modPath + "/pluginapi", layerPluginAPI},
	}
	for _, p := range prefixes {
		if importPath == p.prefix || strings.HasPrefix(importPath, p.prefix+"/") {
			return p.l
		}
	}
	return layerOther
}

// walkProd 遍历全仓生产文件（跳过测试文件、脚手架与独立子模块）。
//
// file 是相对仓库根的斜杠路径；pkgPath 是该文件所属包的 import 路径。
func walkProd(t *testing.T, root, modPath string, fn func(file, pkgPath string, imports []string)) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skippedDirNames[d.Name()] {
				return filepath.SkipDir
			}
			// 自带 go.mod 的目录属于另一套依赖图（如 spike 下的试验模块）。
			if path != root {
				if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		relDir, relErr := filepath.Rel(root, filepath.Dir(path))
		if relErr != nil {
			return relErr
		}
		pkgPath := modPath
		if relDir != "." {
			pkgPath = modPath + "/" + filepath.ToSlash(relDir)
		}
		relFile, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		fn(filepath.ToSlash(relFile), pkgPath, importsOf(t, path))
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 %s 失败: %v", root, err)
	}
}

// importsOf 解析单个文件的 import 列表（只用 ImportsOnly，不建完整 AST）。
func importsOf(t *testing.T, path string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", path, err)
	}
	out := make([]string, 0, len(f.Imports))
	for _, spec := range f.Imports {
		p, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			t.Fatalf("%s: 无法解析 import 字面量 %s: %v", path, spec.Path.Value, unquoteErr)
		}
		out = append(out, p)
	}
	return out
}

// moduleRoot 从当前目录向上找 go.mod，返回仓库根与模块路径。
func moduleRoot(t *testing.T) (root, modPath string) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("取工作目录失败: %v", err)
	}
	for {
		candidate := filepath.Join(dir, "go.mod")
		if data, readErr := os.ReadFile(candidate); readErr == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "module ") {
					return dir, strings.TrimSpace(strings.TrimPrefix(line, "module "))
				}
			}
			t.Fatalf("%s 缺 module 行", candidate)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 向上没找到 go.mod", dir)
		}
		dir = parent
	}
}
