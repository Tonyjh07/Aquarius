package uigui

// transcript_perf_bench_test.go 转写区帧成本基线（PERF：长上下文主窗掉帧）。
//
// 量的是「稳态帧」——内容不再增长时，每帧仍要把整段历史走一遍量高与绘制。这正是
// 用户反馈的掉帧场景：上下文变长后，滚动与输入都卡，而这两件事都不改变内容。
//
// 夹具：N 个助手块，每块一段贴近真实回答的 markdown（标题 + 两段正文 + 列表 + Go
// 代码块，约 800 字）。窗口 900×700，与用户实际用法同量级。数字直接与 16.67ms
// （60fps 预算）比。
//
// **实测（Ryzen 7 8700F，900×700，benchtime ≥1s）**：
//
//	帧（内容不动）   50 块 3.77ms → 0.29ms；200 块 15.3ms → 0.54ms；600 块 52.7ms → 1.33ms
//	滚动帧（逐帧上移 40px）同上，600 块 51.9ms → 1.36ms
//
// 左列是排版记忆与视口裁剪落地前的同一份夹具。修复后每帧成本与视口同阶，不与会话
// 长度同阶——改热路径后先看 600 块这一档是否又回到与 N 同阶。
//
// 运行：go test ./internal/adapter/uigui/ -run '^$' -bench 'Transcript' -benchtime 1s

import (
	"fmt"
	"strings"
	"testing"

	"gioui.org/io/input"
)

// perfAssistText 一段贴近真实回答的助手文本：四种最常见的块型都占一点，免得基准
// 只压到单一排版路径。
func perfAssistText(i int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "### 第 %d 步\n\n", i+1)
	b.WriteString("先把要改的地方读一遍，确认这一段在做什么，再决定动哪一行。" +
		"顺手把读到的边界条件记下来，后面写测试时直接对着用，不必回头再翻一遍代码。\n\n")
	b.WriteString("- 先看调用方\n- 再看被调方\n- 最后核对失败路径\n\n")
	b.WriteString("```go\nfunc step() error {\n\tif err := run(); err != nil {\n\t\treturn fmt.Errorf(\"step: %w\", err)\n\t}\n\treturn nil\n}\n```\n\n")
	b.WriteString("收尾时把改动一起说清楚：改了什么、为什么这么改、哪一处还可以再收。\n")
	return b.String()
}

// benchTranscriptUI 夹具：N 个助手块，先跑一帧让布局与缓存上手。
func benchTranscriptUI(b *testing.B, n int) *UI {
	b.Helper()
	u := newFrameUI()
	for i := 0; i < n; i++ {
		u.m.add(blockAssistant, perfAssistText(i))
	}
	gtx, _ := frameGtxSize(input.Source{}, 900, 700)
	u.layout(gtx) // 首帧：建解析缓存、定滚动位
	return u
}

// benchTranscriptFrame 稳态帧：每帧新 ops，内容不动，模拟滚动到某处后停住的一帧。
func benchTranscriptFrame(b *testing.B, n int) {
	u := benchTranscriptUI(b, n)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		gtx, _ := frameGtxSize(input.Source{}, 900, 700)
		u.layout(gtx)
	}
}

// benchTranscriptScroll 滚动帧：脱离尾随并逐帧上移，模拟用户往上翻历史。
func benchTranscriptScroll(b *testing.B, n int) {
	u := benchTranscriptUI(b, n)
	u.followTail = false
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		u.scrollPx -= 40
		if u.scrollPx < 0 {
			u.scrollPx = 0
		}
		gtx, _ := frameGtxSize(input.Source{}, 900, 700)
		u.layout(gtx)
	}
}

func BenchmarkTranscriptFrame50(b *testing.B)  { benchTranscriptFrame(b, 50) }
func BenchmarkTranscriptFrame200(b *testing.B) { benchTranscriptFrame(b, 200) }
func BenchmarkTranscriptFrame600(b *testing.B) { benchTranscriptFrame(b, 600) }

func BenchmarkTranscriptScroll50(b *testing.B)  { benchTranscriptScroll(b, 50) }
func BenchmarkTranscriptScroll200(b *testing.B) { benchTranscriptScroll(b, 200) }
func BenchmarkTranscriptScroll600(b *testing.B) { benchTranscriptScroll(b, 600) }
