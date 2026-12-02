package uigui

// codeshapes_test.go 代码卡的压力出图：把各种「形状怪异」的代码块排在一起（Tab 缩进、
// 超长行、无围栏语言、空行、深缩进、CJK、跨行块注释、含 Markdown 标记的字面量……），
// 用人眼确认没有裁切、错位、串色或高度算错。
//
// 默认跳过，用法同 showcase：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestCodeShapes

import (
	"os"
	"path/filepath"
	"testing"
)

const codeShapesAsk = "来几段形状不一样的代码，看看渲染有没有毛病。"

// codeShapesA 前六块：Tab 缩进、超长行、中文注释、无围栏语言、$ 与 #、长 SQL。
const codeShapesA = "**1. Go：Tab 缩进 + 超长行（应横向滚动，不折行）**\n\n" +
	"```go\n" +
	"func scaledDot(q, k []float64) (float64, error) {\n" +
	"\tif len(q) != len(k) {\n" +
	"\t\treturn 0, fmt.Errorf(\"dimension mismatch: %d vs %d\", len(q), len(k)) // 这一行故意写得非常长，长到一定超出卡片宽度，用来验证横向滚动而不是折行\n" +
	"\t}\n" +
	"\treturn dot(q, k) / math.Sqrt(float64(len(q))), nil\n" +
	"}\n" +
	"```\n\n" +
	"**2. Python：中文注释与中文串**\n\n" +
	"```python\n" +
	"# 把每一批样本按长度排序，短句在前（中文注释不该影响等宽对齐）\n" +
	"for i, batch in enumerate(load_batches(path)):\n" +
	"    if not batch:\n" +
	"        print(f\"第 {i} 批为空，跳过\")\n" +
	"        continue\n" +
	"    batch.sort(key=len)\n" +
	"```\n\n" +
	"**3. 没写围栏语言（顶栏左边应留空，右边仍有复制钮）**\n\n" +
	"```\n" +
	"{\"model\": \"aquarius\", \"stream\": true, \"max_tokens\": 4096}\n" +
	"```\n\n" +
	"**4. Shell：`#` 注释、`$VAR`、管道**\n\n" +
	"```bash\n" +
	"# 统计今天新增的行数（$ 后面不是变量名时按字面画）\n" +
	"git diff --numstat | awk '$1 > 0 { add += $1 } END { print add }'\n" +
	"echo \"done: $SECONDS s\"\n" +
	"```\n\n" +
	"**5. SQL：大写关键字 + 长 SELECT**\n\n" +
	"```sql\n" +
	"SELECT m.id, m.role, COUNT(*) AS n\n" +
	"FROM messages AS m JOIN sessions AS s ON s.id = m.session_id\n" +
	"WHERE s.created_at >= '2026-01-01' AND m.role IN ('user', 'assistant')\n" +
	"GROUP BY m.id, m.role ORDER BY n DESC LIMIT 20;\n" +
	"```\n\n" +
	"**6. 单行压缩 JSON：整行没有空格，只能横向滚到底**\n\n" +
	"```json\n" +
	"{\"tools\":[{\"type\":\"function\",\"function\":{\"name\":\"read_file\",\"description\":\"Read a file from disk and return its contents as UTF-8 text\",\"parameters\":{\"type\":\"object\",\"properties\":{\"path\":{\"type\":\"string\"}},\"required\":[\"path\"]}}}]}\n" +
	"```\n"

// codeShapesB 后七块：首行空行、全空块、深缩进、Markdown 标记字面量、纯符号行、跨行块注释、
// 单行短代码。
const codeShapesB = "**7. 首行就是空行（上下留白应与普通行一致）**\n\n" +
	"```go\n" +
	"\n" +
	"var ready = true\n" +
	"```\n\n" +
	"**8. 整块全是空行（高度按行数算，不该塌成零）**\n\n" +
	"```\n" +
	"\n" +
	"\n" +
	"```\n\n" +
	"**9. 六层缩进（横向位置靠 Tab 展开，应与上一行对齐）**\n\n" +
	"```go\n" +
	"if a {\n" +
	"\tif b {\n" +
	"\t\tif c {\n" +
	"\t\t\tif d {\n" +
	"\t\t\t\tif e {\n" +
	"\t\t\t\t\tif f {\n" +
	"\t\t\t\t\t\treturn deep\n" +
	"\t\t\t\t\t}\n" +
	"\t\t\t\t}\n" +
	"\t\t\t}\n" +
	"\t\t}\n" +
	"\t}\n" +
	"}\n" +
	"```\n\n" +
	"**10. 代码里写着 Markdown 标记：应原样显示，不该被当粗体/表格/HTML**\n\n" +
	"```markdown\n" +
	"**不是粗体**，_也不是斜体_，`不是行内代码`\n" +
	"| a | b | 这一行不是表格 |\n" +
	"<div class=\"not-a-tag\">文字</div>\n" +
	"```\n\n" +
	"**11. 纯符号行（框线字符与箭头，考验等宽面回落）**\n\n" +
	"```text\n" +
	"┌────────┬──────┐\n" +
	"│ 输入     │ 输出   │\n" +
	"├────────┼──────┤\n" +
	"│ x → y  │ ✓    │\n" +
	"└────────┴──────┘\n" +
	"```\n\n" +
	"**12. Rust：跨行块注释 + 跨行字符串**\n\n" +
	"```rust\n" +
	"/* 这段注释跨了三行，\n" +
	"   前两行没有结束标记，\n" +
	"   高亮状态要一直带到 */ 这里。\n" +
	"fn main() {\n" +
	"    let s = \"第一行\n" +
	"第二行\";\n" +
	"    println!(\"{}\", s.len());\n" +
	"}\n" +
	"```\n\n" +
	"**13. 一行就结束的最小块**\n\n" +
	"```js\n" +
	"export default 1\n" +
	"```\n"

func TestCodeShapes(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		w, h  int
		dark  bool
		reply string
	}{
		{"shapes-a", 900, 2400, false, codeShapesA},
		{"shapes-b", 900, 2400, false, codeShapesB},
		{"shapes-dark", 900, 2400, true, codeShapesA},
		{"shapes-narrow", 460, 2400, false, codeShapesA},
	}
	for _, c := range cases {
		shotChat(t, filepath.Join(dir, c.name+".png"), c.w, c.h, c.dark, codeShapesAsk, c.reply)
	}
}
