package uigui

// highlight_test.go 高亮的词法口径：跨行状态（块注释、跨行字符串）要接得住，注释结束
// 之后必须回到正文色，代码里的 Markdown 标记不该被当成别的记号。

import (
	"strings"
	"testing"
)

// spansOf 把一行拍平成 "记号:文本" 便于断言（相邻同类已由 spans 合并）。
func spansOf(sp []codeSpan) string {
	var b strings.Builder
	for i, s := range sp {
		if i > 0 {
			b.WriteByte('|')
		}
		switch s.tok {
		case tokKw:
			b.WriteString("kw")
		case tokStr:
			b.WriteString("str")
		case tokNum:
			b.WriteString("num")
		case tokCom:
			b.WriteString("com")
		default:
			b.WriteString("plain")
		}
		b.WriteByte(':')
		b.WriteString(s.text)
	}
	return b.String()
}

func TestCodeTokenizeBlockComment(t *testing.T) {
	t.Parallel()
	lines := []string{
		"/* 这段注释跨了三行，",
		"   前两行没有结束标记，",
		"   高亮状态要一直带到 */ 这里。",
		"fn main() {}",
	}
	// 逐行扫、带状态——与 codeTokenize 同一路径。
	// 用整块喂，断言第 3 行 `*/` 只包住注释本身，其后的中文回到正文色。
	got := codeTokenize("rust", lines)
	last := got[2]
	if len(last) != 2 {
		t.Fatalf("第 3 行应切成「注释 + 正文」两段, got %q", spansOf(last))
	}
	if last[0].tok != tokCom || !strings.HasSuffix(last[0].text, "*/") {
		t.Fatalf("前半段应是到 */ 为止的注释, got %q", spansOf(last))
	}
	if last[1].tok != tokPlain || last[1].text == "" {
		t.Fatalf("*/ 之后应回到正文色, got %q", spansOf(last))
	}
	if kw := got[3]; len(kw) == 0 || kw[0].tok != tokKw || kw[0].text != "fn" {
		t.Fatalf("注释结束后 fn 应是关键字, got %q", spansOf(kw))
	}
}

func TestCodeTokenizeMultilineString(t *testing.T) {
	t.Parallel()
	got := codeTokenize("rust", []string{
		"    let s = \"第一行",
		"第二行\";",
		"    println!(\"{}\", s.len());",
	})
	if s2 := got[1]; len(s2) == 0 || s2[0].tok != tokStr {
		t.Fatalf("跨行字符串的第二行应从串内接住, got %q", spansOf(got[1]))
	}
	// 串结束之后，同一行剩下的内容回到正常记号（这里的行尾没有别的内容）。
	if s := spansOf(got[2]); !strings.Contains(s, "plain:") {
		t.Fatalf("字符串之后应回到正文色, got %q", s)
	}
}

func TestCodeTokenizeLiterals(t *testing.T) {
	t.Parallel()
	// Python：# 注释、f-string 里的中文、数字。
	pyLines := []string{"# 中文注释", "print(f\"第 {i} 批，共 3 条\")", "x = 42"}
	py := spansOf(codeTokenize("python", pyLines)[1])
	if !strings.Contains(py, "str:") {
		t.Fatalf("Python 行应含字符串, got %q", py)
	}
	if num := spansOf(codeTokenize("python", pyLines)[2]); !strings.Contains(num, "num:42") {
		t.Fatalf("数字字面量应单独成段, got %q", num)
	}
	// Markdown 块里的 ** 与 | 都该是正文色（不是粗体、不是表格）。
	md := spansOf(codeTokenize("markdown", []string{"**不是粗体** | a | <div>"})[0])
	if strings.Contains(md, "kw:") || strings.Contains(md, "str:") {
		t.Fatalf("通用回落里这些符号都该是正文色, got %q", md)
	}
	// Shell：单引号里的 $1 是字符串，双引号里的 $VAR 也是；裸 $ 是正文。
	sh := spansOf(codeTokenize("bash", []string{"echo '$1' \"$SECONDS\" $"})[0])
	if !strings.Contains(sh, "str:'$1'") || !strings.Contains(sh, "str:\"$SECONDS\"") {
		t.Fatalf("Shell 引号内应整体是字符串, got %q", sh)
	}
}
