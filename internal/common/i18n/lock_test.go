package i18n

// 两把锁：字面量扫描与缺键扫描。
//
// 两把锁守的是同一件事的两面——「界面上说的每一句都来自文案表」，缺一面就会漏：
//   - 字面量扫描：`_test.go` 之外的源码里不许再出现中文（除母版表与白名单）。漏了这面，
//     新写的文案绕过表，切到 en 时那一句还是中文。
//   - 缺键扫描：代码里引用的 key 必须在表里。漏了这面，`T` 会把 key 原样印到界面上
//     （`ui.chat.foo`），而缺键不报错，只有打开那个窗口才看得见。
//
// 探的是**字符串字面量**（AST），不是正则扫行：注释里的中文是维护者索引，不算文案；
// 反引号里的长句要一起看，否则 raw string 会成为后门。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// i18nRepoRoot 仓库根（internal/common/i18n → ../../..）。
const i18nRepoRoot = "../../.."

// i18nScannedTops 参与扫描的顶层目录。新增顶层包时要加进来，否则锁管不到该包。
var i18nScannedTops = []string{"cmd", "internal", "pluginapi"}

// i18nSkippedDirs 不参与扫描的目录名。
//
//   - `testdata` / `spike` / `temp`：测试数据与本地脚手架，不是产品代码；
//   - `docsync` / `iconify` / `linuxgate` / `ci` / `aqbuild` / `aqmigrate`：仓库自用的开发者
//     工具（刷文档标记、生成图标、交叉编译门禁、本机门禁编排、插件注入构建、插件形态迁移），
//     读者是改代码的人，文案不跟界面语言走；
//   - `modelsurface`：生成中文模型面文案披露文档与校验旁表的开发者工具，输出固定中文参考
//     文档和开发者诊断，不进入用户界面或模型上下文。
var i18nSkippedDirs = map[string]bool{
	"testdata": true, "spike": true, "temp": true, ".git": true,
	"docsync": true, "iconify": true, "linuxgate": true, "ci": true, "aqbuild": true,
	"aqmigrate": true, "modelsurface": true,
}

// cjkAllowed 允许留在代码里的中文字面量，每条都要写理由。
//
// 键是仓库相对路径（斜杠分隔），值是**内容片段**而不是文件名：同一个文件里后加的文案
// 仍会被抓住。这是刻意选的粒度——整文件豁免等于给那份文件开后门。片段按「整串相等或以
// 该片段开头」匹配，所以 "行" 只放过正好是 "行" 的那一条，不会放过「行高」「一行」。
var cjkAllowed = map[string][]string{
	// 选语言 / 选日志级别之前就要报的错：这两个包不能依赖文案表（鸡生蛋），而且这两句
	// 只在配置写错时出现一次，读者是改配置的人。
	"internal/common/i18n/i18n.go":     {"ui.lang=%q 仅支持 auto | zh | en"},
	"internal/boot/logging/logging.go": {"日志级别 %q 仅支持", "日志形态 %q 仅支持"},

	// `/model probe` 的关键词表：匹配对象是**服务端报错原文与模型回复**，与界面语言无关。
	// 搬进表后，界面切 en 时这些词不再参与匹配，探测结论会变差——这些词是数据，不是文案。
	"internal/adapter/llm/probe.go": {
		"红", "红色", "棕", "橙", "灰", "白", "粉", "紫", "绿", "蓝", "青", "黄", "黑",
		"看不到", "看不见", "没有图", "未提供图片", "不是图片", "图片不支持", "无法看到", "图片",
	},
	"internal/adapter/llm/openai.go": {"不支持", "无法识别", "未支持"},

	// 诊断：读者是改代码的人，界面上看不到（ico 解析失败退回默认图标、位图解析细节）。
	// 位图那几条的外层调用方已经套了一句「读取剪贴板图片失败」，用户看到的是那句。
	// 托盘、快捷键、图标、首帧上屏这批过去也在里面，D288 收编进运行日志后不再需要开口子。
	"internal/adapter/uigui/icon.go": {"ico: "},
	"internal/adapter/uigui/platform/clipimg.go": {
		"位图掩码不全", "位图像素数据不完整", "位图头不足", "位图头长度异常", "位图尺寸非法", "位图过大",
		"不支持的位深", "不支持的位图压缩方式",
	},

	// 法务正文的解析规则：顿号是条款号的合法分隔符（数据，不是给人看的文案）。
	"internal/common/legal/parse.go": {"^[0-9]+(\\.[0-9]+)*\\.?[\\s、]"},

	// 表单清单解析用的中文逗号：该逗号是**输入数据的分隔符**，与界面语言无关（用户可能粘贴
	// 任何一种逗号），不是给人看的一句话。
	"internal/boot/providers.go": {"，"},

	// 行高量测用的假文本：只喂给 measure，用来算 baseline，不出现在任何界面上。
	"internal/adapter/uigui/input.go": {"行"},

	// 界面语言选项里的中文自名（D275）：语言名按惯例用自己的语言写，不翻译。进了表就有
	// 两份译文各写一遍的风险，而且 en 表里出现中文会被 TestEnHasNoCJK 拦下——所以「简体中文」留在
	// 代码里，由这条豁免放行。"English" 无中文，不需列。
	"internal/adapter/uigui/settings.go": {"简体中文"},
}

// i18nDynamicKeyPrefixes 拼接取词的已知前缀。
//
// 静态解析看不进 `"ui.settings.page." + Key()` 这种拼法，所以前缀在这里登记，另一侧由
// 使用方的测试逐项断言（uigui 的 TestPageKeysResolve）——两边合起来才算完整：这里保证
// 前缀下的 key 都是英文标识，那边保证每个页面标识都取得到词。
var i18nDynamicKeyPrefixes = []string{
	"ui.settings.page.",
	"session.preset.builtin.", // PRESET：内置预设的本地化展示名按名字拼（`"session.preset.builtin." + name`）
	"mode.tier.",              // MODE-1：三档名按档位代号拼（`"mode.tier." + strings.ToLower(tier)`）
	// D376：权限四档的刻度短名按档名拼（`"ui.perm.short." + lv`）。
	"ui.perm.short.",
	// D378：分片页签的附件种类名按分片 kind 拼（`"ui.overlay.parts.kind." + kind`）。
	"ui.overlay.parts.kind.",
	// JOBUI：任务面板里的状态词按 port.JobStatus / 转交状态拼（`"ui.jobs.state." + state`）。
	"ui.jobs.state.",
	// BACKUP：备份项目勾选文案按选择器名拼（`"ui.page.backup.item." + 归一化选择器`）。
	"ui.page.backup.item.",
	// BACKUP：恢复进度阶段名按引擎阶段码拼（`"ui.page.backup.restore_stage." + 阶段码`）。
	"ui.page.backup.restore_stage.",
}

// TestNoCJKLiterals 守住「界面文案只来自文案表」：非测试源码里出现中文字面量即失败。
func TestNoCJKLiterals(t *testing.T) {
	root := i18nRepoRoot
	var bad []string
	for _, top := range i18nScannedTops {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			continue // 该目录尚未建立
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if i18nSkippedDirs[d.Name()] {
					return fs.SkipDir
				}
				return nil
			}
			rel := relPath(t, root, path)
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			if isMasterTable(rel) {
				return nil // zh_*.go 就是中文的落点；en_*.go 由同构测试管
			}
			bad = append(bad, cjkLiteralsIn(t, rel, path)...)
			return nil
		})
		if err != nil {
			t.Fatalf("遍历 %s: %v", base, err)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		t.Fatalf("非测试源码里仍有中文 %d 处（D275/contracts §7.8：文案只许在 internal/common/i18n/zh*.go）：\n"+
			"  %s\n\n"+
			"改法：把这句话搬进对应的区域表，代码里留 i18n.T/Tf 取词。\n"+
			"确实不该进表的（诊断、内部断言、选语言之前就要报的错）才进 lock_test.go 的 cjkAllowed，并写理由。",
			len(bad), strings.Join(bad, "\n  "))
	}
}

// TestKeysResolve 守住「代码引用的 key 都在表里」。
func TestKeysResolve(t *testing.T) {
	keys, err := referencedKeys(t)
	if err != nil {
		t.Fatalf("%v", err)
	}
	var missing []string
	for key, where := range keys {
		if _, ok := zhTexts[key]; !ok {
			missing = append(missing, fmt.Sprintf("%s  (引用处 %s)", key, where))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("代码引用了表里没有的 key（界面会直接显示 key 本身）：\n  %s\n\n"+
			"补进对应区域表的 zh 与 en 两侧；拼错的 key 改引用。", strings.Join(missing, "\n  "))
	}
}

// TestDynamicKeyPrefixesResolve 守住拼接取词的前缀：登记的前缀下，key 必须是英文标识，
// 且确实有 key 用着该前缀（否则前缀已废弃，该从白名单里删掉）。
func TestDynamicKeyPrefixesResolve(t *testing.T) {
	for _, prefix := range i18nDynamicKeyPrefixes {
		n := 0
		for key := range zhTexts {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			n++
			suffix := strings.TrimPrefix(key, prefix)
			if suffix == "" || strings.ContainsFunc(suffix, func(r rune) bool {
				return r == '.' || unicode.Is(unicode.Han, r) || unicode.IsUpper(r)
			}) {
				t.Errorf("前缀 %q 下的 key %q：后缀应是单个小写英文标识（与 Key() 的返回值逐字相等）", prefix, key)
			}
		}
		if n == 0 {
			t.Errorf("前缀 %q 下没有任何 key：要么前缀写错，要么这条白名单该删了", prefix)
		}
	}
}

// TestNoOrphanKeys 守住「表里没有没人用的 key」：母版里有、源码里从未出现即失败。
//
// 判据是**字符串字面量等于 key**，不是「有 i18n.T 调用」：日志（`log.boot.*`）、命令目录
// 的元数据都经变量传给调用方，只认调用点会误杀一大片。拼接取词（`"ui.settings.page." + Key()`）
// 由 i18nDynamicKeyPrefixes 放行。
//
// 孤儿 key 的成本不是运行时的几个字节，是下一个人读表时要判断「这条还在用吗」。
func TestNoOrphanKeys(t *testing.T) {
	used, err := allStringLiterals(t)
	if err != nil {
		t.Fatalf("%v", err)
	}
	var orphan []string
	for key := range zhTexts {
		if used[key] {
			continue
		}
		dynamic := false
		for _, prefix := range i18nDynamicKeyPrefixes {
			if strings.HasPrefix(key, prefix) {
				dynamic = true
				break
			}
		}
		if !dynamic {
			orphan = append(orphan, key)
		}
	}
	if len(orphan) > 0 {
		sort.Strings(orphan)
		t.Fatalf("表里有 %d 条没人用的 key：\n  %s\n\n"+
			"删掉它（连同 en 侧的同一 key）；如果它其实经拼接取词，把前缀登记进 i18nDynamicKeyPrefixes。",
			len(orphan), strings.Join(orphan, "\n  "))
	}
}

// TestEnExpansionReport 不是断言，是给「en 下的布局走查」的一份清单：
// 英文比中文长的行最容易在手绘布局里溢出，先按倍数列出来，人再看。
func TestEnExpansionReport(t *testing.T) {
	type row struct {
		key       string
		zh, en    string
		expansion float64
	}
	var rows []row
	for key, zh := range zhTexts {
		en := enTexts[key]
		rz, re := displayWidth(zh), displayWidth(en)
		if re < 60 {
			continue // 短句再膨胀也放得下；真正会溢出的是一行装不下的那些
		}
		if exp := float64(re) / float64(rz); exp >= 1.2 {
			rows = append(rows, row{key, zh, en, exp})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].expansion > rows[j].expansion })
	t.Logf("英文宽度 ≥60 格且比中文宽 1.2 倍以上的文案 %d 条（走查时优先看这些所在的行）：", len(rows))
	for i, r := range rows {
		if i >= 40 {
			t.Logf("  ……其余 %d 条略", len(rows)-40)
			break
		}
		t.Logf("  %.2fx  %-40s %q → %q", r.expansion, r.key, r.zh, r.en)
	}
}

// isMasterTable 界面语言表本身：中文的落点。
func isMasterTable(rel string) bool {
	if !strings.HasPrefix(rel, "internal/common/i18n/") {
		return false
	}
	base := filepath.Base(rel)
	return strings.HasPrefix(base, "zh") || strings.HasPrefix(base, "en")
}

// cjkLiteralsIn 解析单个文件，列出含中文的字符串字面量。
func cjkLiteralsIn(t *testing.T, rel, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil // 语法错误交给 go build
	}
	skip := exemptLits(f)
	var bad []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || skip[lit.Pos()] {
			return true
		}
		s, uerr := strconv.Unquote(lit.Value)
		if uerr != nil || !hasCJK(s) || allowedLiteral(rel, s) {
			return true
		}
		pos := fset.Position(lit.Pos())
		bad = append(bad, fmt.Sprintf("%s:%d  %q", rel, pos.Line, truncate(s, 60)))
		return true
	})
	return bad
}

// exemptLits 不进表的实参：`panic(...)`——内部一致性断言，读者是改代码的人（规则），
// 不上界面。
//
// 日志回调在日志收进一处写出点之后不再吃文案：`port.Log` 的实参是级别、上下文与两个 key（D276），
// 没有中文可漏，所以这里也不再给日志回调开口子——口子留着，下次有人往里塞一句话就没人拦了。
func exemptLits(f *ast.File) map[token.Pos]bool {
	out := make(map[token.Pos]bool)
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			if fn.Name != "panic" {
				return true
			}
		default:
			return true
		}
		for _, arg := range call.Args {
			ast.Inspect(arg, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok {
					out[lit.Pos()] = true
				}
				return true
			})
		}
		return true
	})
	return out
}

// referencedKeys 收集源码里的 i18n.T / i18n.Tf 字面量 key。
func referencedKeys(t *testing.T) (map[string]string, error) {
	t.Helper()
	out := make(map[string]string)
	for _, top := range i18nScannedTops {
		base := filepath.Join(i18nRepoRoot, top)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if i18nSkippedDirs[d.Name()] {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return nil
			}
			rel := relPath(t, i18nRepoRoot, path)
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "i18n" {
					return true
				}
				if sel.Sel.Name != "T" && sel.Sel.Name != "Tf" {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true // 拼接取词：由 i18nDynamicKeyPrefixes 那一侧管
				}
				key, uerr := strconv.Unquote(lit.Value)
				if uerr != nil {
					return true
				}
				if _, seen := out[key]; !seen {
					out[key] = fmt.Sprintf("%s:%d", rel, fset.Position(lit.Pos()).Line)
				}
				return true
			})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("遍历 %s: %w", base, err)
		}
	}
	return out, nil
}

// isTableFile 该文件是不是文案表的定义（internal/common/i18n 下的 zh_*.go / en_*.go）。
func isTableFile(rel string) bool {
	if !strings.HasPrefix(rel, "internal/common/i18n/") {
		return false
	}
	name := path.Base(rel)
	return strings.HasPrefix(name, "zh_") || strings.HasPrefix(name, "en_")
}

// TestCJKAllowListStillHits 白名单不能只增不减：每条豁免都必须仍在该文件里命中至少一处，
// 否则说明文案已经搬走、口子却留着，下一个往这份文件写中文的人白捡一个豁免。
//
// 判定与 allowedLiteral 同源：短片段只认整串，长片段才算前缀。
func TestCJKAllowListStillHits(t *testing.T) {
	t.Parallel()
	for rel, frags := range cjkAllowed {
		path := filepath.Join(i18nRepoRoot, rel)
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Errorf("%s: 白名单指向的文件读不到: %v", rel, err)
			continue
		}
		var lits []string
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, uerr := strconv.Unquote(lit.Value); uerr == nil {
					lits = append(lits, v)
				}
			}
			return true
		})
		for _, frag := range frags {
			hit := false
			for _, s := range lits {
				if s == frag || (len([]rune(frag)) > 2 && strings.HasPrefix(s, frag)) {
					hit = true
					break
				}
			}
			if !hit {
				t.Errorf("%s 的豁免 %q 已不再命中任何字面量：文案搬走后请一并删掉这条", rel, frag)
			}
		}
	}
}

// allStringLiterals 收集仓库里所有字符串字面量（含测试：测试引用的 key 也是活的）。
func allStringLiterals(t *testing.T) (map[string]bool, error) {
	t.Helper()
	out := make(map[string]bool)
	for _, top := range i18nScannedTops {
		base := filepath.Join(i18nRepoRoot, top)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if i18nSkippedDirs[d.Name()] {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			// 文案表的定义文件本身不算「用」：连同这些定义文件一起扫的话，表里每一条 key 都被自己
			// 的定义命中一次，孤儿检查永远是绿的（实测：塞一条假 key 进去也不报）。
			if rel, rerr := filepath.Rel(i18nRepoRoot, path); rerr == nil && isTableFile(filepath.ToSlash(rel)) {
				return nil
			}
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, 0)
			if perr != nil {
				return nil
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					if v, uerr := strconv.Unquote(lit.Value); uerr == nil {
						out[v] = true
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("遍历 %s: %w", base, err)
		}
	}
	return out, nil
}

// allowedLiteral 该文件是否为这条字面量开了口子。
//
// 长片段（3 个字符以上）按「整串相等或作为前缀」匹配，用来放过 API 串或带参数的长句；
// **短片段（1–2 个字符）只认整串相等**：像 "行" 这样的单字一旦按前缀匹配，同一文件里
// 以后写的「行高」「一行」都会被静默放行，等于给那份文件开后门。白名单条目还必须
// 至少命中一处（见 TestCJKAllowListStillHits），防止只增不减。
func allowedLiteral(rel, s string) bool {
	for _, frag := range cjkAllowed[rel] {
		if s == frag {
			return true
		}
		if len([]rune(frag)) > 2 && strings.HasPrefix(s, frag) {
			return true
		}
	}
	return false
}

// hasCJK 是否含中文或中文标点。只判 Han 会漏掉全角标点：英文界面里靠代码拼出来的
// 「（」「，」「；」同样是把中文习惯带上了屏，而这正是出口扫描声称覆盖的场景。
func hasCJK(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		switch {
		case unicode.Is(unicode.Han, r):
			return true
		// CJK 符号与标点（U+3000–303F，含「」『』）、全角 ASCII 变体（U+FF00–FFEF，
		// 含（） ，：；）。省略号（…）与破折号（—）不算：英文排版同样用这两个符号，
		// 纳入判定只会把纯 ASCII 界面误判成中文。
		case r >= 0x3000 && r <= 0x303F:
			return true
		case r >= 0xFF00 && r <= 0xFFEF:
			return true
		}
		return false
	})
}

func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// relPath 仓库相对路径（斜杠分隔）。
//
// 不用 TrimPrefix(root + separator)：root 写成 "../../.."，拼接后前缀里正反斜杠混着，
// 在 Windows 上匹配不上，rel 就会带着 "../../" 一路传下去——母版表因此被当成普通文件扫，
// 白白报出上千条。
func relPath(t *testing.T, root, path string) string {
	t.Helper()
	rel, err := filepath.Rel(root, path)
	if err != nil {
		t.Fatalf("相对路径 %s: %v", path, err)
	}
	return filepath.ToSlash(rel)
}

// displayWidth 按**显示宽度**估算：CJK 与全角标点占两格，其余占一格。
//
// 按 rune 个数算倍率没有意义——「会话」是两个字、｢session｣ 是七个字符，可比的是屏幕宽度，
// 不是字符数。这个估算只用来排序走查清单，不参与断言。
func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		switch {
		case r >= 0x1100 && r <= 0x115F, // 谚文字母
			r >= 0x2E80 && r <= 0xA4CF, // CJK 部首、假名、汉字
			r >= 0xAC00 && r <= 0xD7A3, // 谚文音节
			r >= 0xF900 && r <= 0xFAFF, // CJK 兼容
			r >= 0xFE30 && r <= 0xFE4F, // CJK 兼容形式
			r >= 0xFF00 && r <= 0xFF60, // 全角 ASCII
			r >= 0xFFE0 && r <= 0xFFE6:
			w += 2
		default:
			w++
		}
	}
	return w
}
