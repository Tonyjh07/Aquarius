package jobproc

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// TestDecodeOutput D41：按行探测——UTF-8 合法原样、否则 GBK 解码、
// 结构非法字节落 U+FFFD（宽松解码器天然兜底）。
func TestDecodeOutput(t *testing.T) {
	t.Parallel()
	enc := simplifiedchinese.GBK.NewEncoder()
	gbk := func(s string) string {
		t.Helper()
		b, err := enc.Bytes([]byte(s))
		if err != nil {
			t.Fatalf("gbk encode %q: %v", s, err)
		}
		return string(b)
	}
	for _, c := range []struct{ name, in, want string }{
		{"空串", "", ""},
		{"纯 ASCII 原样", "dir\r\nfile.txt\r\n", "dir\r\nfile.txt\r\n"},
		{"UTF-8 中文原样不误判", "中文输出 ok\n", "中文输出 ok\n"},
		{"手写 GBK 码点", "\xd6\xd0\xce\xc4", "中文"},
		{"编码器 GBK 往返", gbk("终端输出：目录"), "终端输出：目录"},
		{"混行各按各判", "ascii\n\xd6\xd0\xce\xc4\n中文\n", "ascii\n中文\n中文\n"},
		{"GBK 行尾 CRLF 保留", "\xd6\xd0\xce\xc4\r\n", "中文\r\n"},
		{"结构非法字节 U+FFFD", "\x9b2J", "�2J"},
		{"CP936 欧元字节", "\x80A", "€A"},
		{"孤立非法前导", "\xd6", "�"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !utf8.ValidString(c.want) {
				t.Fatalf("夹具 want 非法 UTF-8: %q", c.want)
			}
			got := decodeWithCodePage(c.in, 936)
			if got != c.want {
				t.Fatalf("decodeOutput(% x) = %q, want %q", c.in, got, c.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("输出非法 UTF-8: % x", got)
			}
		})
	}
}

// TestDecodeRespectsCodePage 代码页不是 936 时按各自那张表解（D41 的遗留代码页缺口）。
func TestDecodeRespectsCodePage(t *testing.T) {
	t.Parallel()
	enc := func(e interface{ Bytes([]byte) ([]byte, error) }, s string) string {
		t.Helper()
		b, err := e.Bytes([]byte(s))
		if err != nil {
			t.Fatalf("encode %q: %v", s, err)
		}
		return string(b)
	}
	for _, c := range []struct {
		name, in, want string
		cp             uint32
	}{
		{"CP950 繁体", enc(traditionalchinese.Big5.NewEncoder(), "繁體中文"), "繁體中文", 950},
		{"CP932 日文", enc(japanese.ShiftJIS.NewEncoder(), "日本語"), "日本語", 932},
		{"CP949 韩文", enc(korean.EUCKR.NewEncoder(), "한국어"), "한국어", 949},
		{"CP1252 西欧重音", "\xe9t\xe9", "été", 1252},
		{"CP437 制表符", "\xc9\xcd", "╔═", 437},
		{"表外代码页回落 GBK", "\xd6\xd0", "中", 4242},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !utf8.ValidString(c.want) {
				t.Fatalf("夹具 want 非法 UTF-8: %q", c.want)
			}
			if got := decodeWithCodePage(c.in, c.cp); got != c.want {
				t.Fatalf("decodeWithCodePage(% x, %d) = %q, want %q", c.in, c.cp, got, c.want)
			}
		})
	}
}

// TestDecodeUTF8CodePageLeavesBytes 代码页是 UTF-8 时不做猜测：非法字节原样留着，
// 由下游（剥控制序列 / 替换）自己处置——把 0xFF 猜成某个汉字只会把问题藏起来。
func TestDecodeUTF8CodePageLeavesBytes(t *testing.T) {
	t.Parallel()
	if got := decodeWithCodePage("a\xffb", 65001); got != "a\xffb" {
		t.Fatalf("got % x, want 原样", got)
	}
}

// TestCapBufferStringDecodes Run 的字节→文本出口按 D41 解码，截断标注附在解码之后。
func TestCapBufferStringDecodes(t *testing.T) {
	// 固定代码页：这个用例断的是「出口真的解码」，不是「本机是哪张表」。
	defer func(old func() uint32) { consoleCP = old }(consoleCP)
	consoleCP = func() uint32 { return 936 }
	b := &capBuffer{max: 8}
	b.Write([]byte("\xd6\xd0\xce\xc4")) // 4 字节 GBK 中文
	b.Write([]byte(strings.Repeat("x", 64)))
	got := b.String()
	if !strings.Contains(got, "中文") {
		t.Fatalf("未解码: %q", got)
	}
	if !strings.Contains(got, "output exceeded the capture cap") {
		t.Fatalf("缺截断标注: %q", got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("非法 UTF-8: % x", got)
	}
}
