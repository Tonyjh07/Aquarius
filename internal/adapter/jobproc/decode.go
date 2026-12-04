package jobproc

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
)

// decodeOutput 把子进程输出字节解码为 UTF-8 文本（D41）：**按行探测**——
// UTF-8 合法则原样保留（ASCII 与显式 `chcp 65001` 的输出），否则按当前控制台代码页
// 解码（中文 Windows 默认 CP936/GBK）。
//
// 依据（spike 实测）：GBK 字节几乎不可能通过 UTF-8 校验（双字节尾字节不落在
// UTF-8 连续字节形），反过来 UTF-8 中文过 GBK 解码器必成乱码——所以顺序不可换；
// x/text 的 GBK 解码器宽松：结构非法的字节落 U+FFFD，天然覆盖"两者都不是"的
// 回退（与旧 string(bytes) 行为一致），无需第三分支。
//
// 行粒度的好处：单行乱码不拖累整段（`dir` 的表头是 GBK、文件名行可能是 ASCII
// 或 UTF-8，各按各的判）；日志窗口截断出的半行也只影响该行。
//
// 代码页由 consoleCodePage 取（Windows 上是 GetConsoleOutputCP，无控制台时退
// GetOEMCP；非 Windows 平台固定按 GBK，见 codepage_*.go）。取不到已知代码页时回落
// GBK——这是升级前的行为，不能让一次取不到就把既有中文输出变成乱码。
func decodeOutput(s string) string {
	return decodeWithCodePage(s, consoleCP())
}

// consoleCP 代码页取值的接缝：生产恒为平台实现，测试替换成固定值——单测不该因为
// 跑在一台英文 Windows 上就换一种期望。替换的测试不得 t.Parallel。
var consoleCP = consoleCodePage

// decodeWithCodePage 是解码本体（代码页由调用方给）：装配路径传 consoleCodePage()，
// 测试传固定值——单测不该因为跑在一台英文 Windows 上就换一种期望。
func decodeWithCodePage(s string, cp uint32) string {
	if utf8.ValidString(s) { // 快路径：整体合法（含纯 ASCII）不进逐行
		return s
	}
	enc, transcode := encodingForCodePage(cp)
	if !transcode { // 代码页本就是 UTF-8/ASCII：非法字节没有更好的解释，原样留着
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i, line := range strings.Split(s, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		if utf8.ValidString(line) {
			b.WriteString(line)
			continue
		}
		decoded, _, err := transform.Bytes(enc.NewDecoder(), []byte(line))
		if err != nil {
			// 防御：宽松解码器实测不报错；真出错退化为逐字节替换（旧行为）。
			b.WriteString(string([]byte(line)))
			continue
		}
		b.Write(decoded)
	}
	return b.String()
}

// encodingForCodePage 代码页 → 解码器。第二个返回值 false 表示「不转码」（UTF-8 /
// ASCII 这类输出本来就能直接读的代码页）。
//
// 只收「真的会遇到」的那几档：中文/日文/韩文三套，加上西欧与 OEM 的几张常见表。
// 表外的代码页（印度语系、越南语等）回落 GBK——与升级前一致；把不认识的一律当 UTF-8
// 会静默丢字节，当 GBK 至少不会比现在更差，而这类代码页在中文用户机器上极少出现。
func encodingForCodePage(cp uint32) (encoding.Encoding, bool) {
	switch cp {
	case 0, 936: // 0 = 取不到代码页：按中文 Windows 的默认口径
		return simplifiedchinese.GBK, true
	case 950:
		return traditionalchinese.Big5, true
	case 932:
		return japanese.ShiftJIS, true
	case 949:
		return korean.EUCKR, true
	case 437:
		return charmap.CodePage437, true
	case 850:
		return charmap.CodePage850, true
	case 852:
		return charmap.CodePage852, true
	case 866:
		return charmap.CodePage866, true
	case 874:
		return charmap.Windows874, true
	case 1250:
		return charmap.Windows1250, true
	case 1251:
		return charmap.Windows1251, true
	case 1252:
		return charmap.Windows1252, true
	case 1253:
		return charmap.Windows1253, true
	case 1254:
		return charmap.Windows1254, true
	case 1255:
		return charmap.Windows1255, true
	case 1256:
		return charmap.Windows1256, true
	case 1257:
		return charmap.Windows1257, true
	case 1258:
		return charmap.Windows1258, true
	case 65001, 20127: // UTF-8 / US-ASCII：输出按原样理解，非法字节不再猜
		return nil, false
	}
	return simplifiedchinese.GBK, true
}
