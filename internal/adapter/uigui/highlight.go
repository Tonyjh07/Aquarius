package uigui

// highlight.go 代码块的语法高亮（D366）：够看清结构，不追求完整词法。
//
// 只认四类记号——关键字、字符串、数字、注释——其余按正文色。判据是「扫一眼分不分得清」：
// 真高亮器要语法树或一大张正则表，代价远大于收益；而这四类靠逐行状态机（块注释与字符串
// 可以跨行）就能做到不串色，剩下的是配色问题。
//
// 语言按围栏标签取；不认识的标签退到通用一套（`//` 与 `#` 行注释、`/* */` 块注释、三种
// 引号），至少字符串与注释是对的。

import (
	"image/color"
	"strings"
	"unicode"
)

// codeTok 记号种类（颜色映射见 codeTokColor）。
type codeTok uint8

const (
	tokPlain codeTok = iota // 正文
	tokKw                   // 关键字 / 内建类型
	tokStr                  // 字符串字面量
	tokNum                  // 数字字面量
	tokCom                  // 注释
)

// codeSpan 一段同色记号（同一行内相邻同类的会被并成一段）。
type codeSpan struct {
	text string
	tok  codeTok
}

// codeLex 跨行的词法状态：块注释与字符串可能跨行，逐行扫的时候要带着走。
type codeLex struct {
	inBlock bool
	quote   rune
}

// codeLang 一门语言的记号表与词法特征。
type codeLang struct {
	kw     map[string]struct{}
	line   []string // 行注释前缀（长的放前面）
	block  [2]string
	quotes []rune
}

// codeLangOf 围栏标签 → 语言表（未知标签给通用一套）。
func codeLangOf(lang string) *codeLang {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "go", "golang":
		return &codeGo
	case "py", "python", "python3":
		return &codePy
	case "js", "javascript", "jsx", "ts", "typescript", "tsx", "node":
		return &codeJS
	case "rs", "rust":
		return &codeRust
	case "sh", "bash", "zsh", "shell", "console", "fish":
		return &codeSh
	case "sql", "mysql", "postgres", "postgresql", "sqlite":
		return &codeSQL
	case "json", "jsonc", "json5":
		return &codeJSON
	}
	return &codeGeneric
}

var (
	codeGo = codeLang{
		kw: kwSet(`break case chan const continue default defer else fallthrough for func go
			goto if import interface map package range return select struct switch type var
			bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune
			string uint uint8 uint16 uint32 uint64 uintptr any
			append cap close complex copy delete imag len make new panic print println real recover
			nil true false iota`),
		line:   []string{"//"},
		block:  [2]string{"/*", "*/"},
		quotes: []rune{'`', '"', '\''},
	}
	codePy = codeLang{
		kw: kwSet(`False None True and as assert async await break class continue def del elif else
			except finally for from global if import in is lambda nonlocal not or pass raise return
			try while with yield self cls
			print len range str int float list dict set tuple bool open super isinstance`),
		line:   []string{"#"},
		quotes: []rune{'"', '\''},
	}
	codeJS = codeLang{
		kw: kwSet(`var let const function return if else for while do break continue new class extends
			super this typeof instanceof in of try catch finally throw switch case default async await
			yield import export from as null undefined true false
			interface type enum implements private public protected readonly namespace declare
			string number boolean any unknown never void`),
		line:   []string{"//"},
		block:  [2]string{"/*", "*/"},
		quotes: []rune{'`', '"', '\''},
	}
	codeRust = codeLang{
		kw: kwSet(`fn let mut const static struct enum trait impl for while loop if else match return
			use pub mod crate self super where async await dyn ref move as in break continue unsafe
			i8 i16 i32 i64 i128 isize u8 u16 u32 u64 u128 usize f32 f64 bool char str String Vec
			Option Result Some None Ok Err true false`),
		line:   []string{"//"},
		block:  [2]string{"/*", "*/"},
		quotes: []rune{'"'},
	}
	codeSh = codeLang{
		kw: kwSet(`if then else elif fi for in do done while until case esac function echo cd export
			local return exit set unset source alias readonly shift test`),
		line:   []string{"#"},
		quotes: []rune{'"', '\''},
	}
	codeSQL = codeLang{
		kw: kwSet(`select from where insert into values update set delete create table drop alter
			join left right inner outer full on group by order having limit offset as and or not null
			is like distinct union all exists between case when then else end primary key index view
			int integer text varchar boolean timestamp`),
		line:   []string{"--"},
		block:  [2]string{"/*", "*/"},
		quotes: []rune{'"', '\''},
	}
	codeJSON = codeLang{
		quotes: []rune{'"'},
	}
	codeGeneric = codeLang{
		line:   []string{"//", "#"},
		block:  [2]string{"/*", "*/"},
		quotes: []rune{'"', '\''},
	}
)

// kwSet 空白分隔的词表 → 集合（常量的声明期一次性建好）。
func kwSet(words string) map[string]struct{} {
	m := map[string]struct{}{}
	for _, w := range strings.Fields(words) {
		m[w] = struct{}{}
	}
	return m
}

// codeTokenize 整块源码 → 逐行的记号序列（行数与原行一一对应，连起来仍是原文）。
func codeTokenize(lang string, lines []string) [][]codeSpan {
	c := codeLangOf(lang)
	var st codeLex
	out := make([][]codeSpan, len(lines))
	for i, ln := range lines {
		out[i] = c.spans(ln, &st)
	}
	return out
}

// spans 扫一行。状态的进位（未闭合的块注释/字符串）留给下一行。
func (c *codeLang) spans(line string, st *codeLex) []codeSpan {
	rs := []rune(line)
	var out []codeSpan
	add := func(s string, k codeTok) {
		if s == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].tok == k {
			out[n-1].text += s
			return
		}
		out = append(out, codeSpan{text: s, tok: k})
	}
	for i := 0; i < len(rs); {
		if st.inBlock {
			if j, ok := findRunes(rs, i, c.block[1]); ok {
				add(string(rs[i:j+len([]rune(c.block[1]))]), tokCom)
				i = j + len([]rune(c.block[1]))
				st.inBlock = false
				continue
			}
			add(string(rs[i:]), tokCom)
			break
		}
		if st.quote != 0 {
			j, closed := scanString(rs, i, st.quote)
			add(string(rs[i:j]), tokStr)
			i = j
			if closed {
				st.quote = 0
			}
			continue
		}
		if hitPrefix(rs, i, c.line) {
			add(string(rs[i:]), tokCom)
			break
		}
		if c.block[0] != "" && hitPrefixStr(rs, i, c.block[0]) {
			st.inBlock = true
			continue // 下一轮按块注释扫这一段
		}
		r := rs[i]
		if isQuote(r, c.quotes) {
			st.quote = r
			continue // 下一轮按字符串扫（含这个开引号）
		}
		switch {
		case unicode.IsDigit(r):
			j := i + 1
			for j < len(rs) && (unicode.IsDigit(rs[j]) || unicode.IsLetter(rs[j]) ||
				rs[j] == '.' || rs[j] == '_') {
				j++
			}
			add(string(rs[i:j]), tokNum)
			i = j
		case unicode.IsLetter(r) || r == '_':
			j := i + 1
			for j < len(rs) && (unicode.IsLetter(rs[j]) || unicode.IsDigit(rs[j]) || rs[j] == '_') {
				j++
			}
			w := string(rs[i:j])
			if _, ok := c.kw[w]; ok {
				add(w, tokKw)
			} else {
				add(w, tokPlain)
			}
			i = j
		default:
			add(string(r), tokPlain)
			i++
		}
	}
	return out
}

// hitPrefix 当前位置是不是某个行注释前缀。
func hitPrefix(rs []rune, i int, prefixes []string) bool {
	for _, p := range prefixes {
		if hitPrefixStr(rs, i, p) {
			return true
		}
	}
	return false
}

// hitPrefixStr 当前位置是不是给定前缀。
func hitPrefixStr(rs []rune, i int, p string) bool {
	if p == "" {
		return false
	}
	pr := []rune(p)
	if i+len(pr) > len(rs) {
		return false
	}
	return string(rs[i:i+len(pr)]) == p
}

// findRunes 从 i 起找一段字面量，返回起点（找不到 ok=false）。
func findRunes(rs []rune, i int, s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for j := i; j < len(rs); j++ {
		if hitPrefixStr(rs, j, s) {
			return j, true
		}
	}
	return 0, false
}

// scanString 从 i 起扫一段字符串（i 处是开引号），返回扫到的终点与是否闭合。
// 反斜杠转义一律跳过下一个字符；Go 的原始字符串（反引号）没有转义——多扫一个反斜杠
// 不会出错，只是那一格颜色仍算在串里。
func scanString(rs []rune, i int, q rune) (int, bool) {
	j := i + 1
	for j < len(rs) {
		if rs[j] == '\\' && q != '`' {
			j += 2
			continue
		}
		if rs[j] == q {
			return j + 1, true
		}
		j++
	}
	return len(rs), false
}

// isQuote 该字符是不是本语言认的字符串定界符。
func isQuote(r rune, quotes []rune) bool {
	for _, q := range quotes {
		if r == q {
			return true
		}
	}
	return false
}

// codeTokColor 记号 → 主题色（正文色由调用方给，这里只管高亮的三类 + 数字）。
func codeTokColor(t codeTok, plain color.NRGBA) color.NRGBA {
	p := tok()
	switch t {
	case tokKw:
		return p.codeKw
	case tokStr:
		return p.codeStr
	case tokNum:
		return p.codeNum
	case tokCom:
		return p.codeCom
	}
	return plain
}
