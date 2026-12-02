package uigui

// showcase_test.go 离屏出图（人眼验收用）：把一段内容丰富的对话排成 PNG，确认行内公式、
// 块级公式、标题/列表/引用/表格/代码块在同一气泡里互不挤、基线对齐、深浅主题都对。
//
// 默认跳过，只在设了 AQ_SHOT=<输出目录> 时跑：
//
//	AQ_SHOT=/c/Users/me/AppData/Local/Temp/shots go test ./internal/adapter/uigui -run TestShowcase
//
// 走 gpu/headless：与真机同一套 op 录制 + 光栅，只是没有窗口。字体、主题、DPI 全用
// 主窗那一套，所以图上看到的就是用户看到的。

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
)

// showcaseAsk 用户侧：一句话引出带公式的回答。
const showcaseAsk = "帮我讲讲注意力机制里那个缩放因子为什么是 √d_k，顺便给个对比表。"

// showcaseReply 助手侧：标题 + 行内公式 + 块级公式 + 列表 + 引用 + 表格 + 代码。
const showcaseReply = `## 为什么要除以 $\sqrt{d_k}$

点积注意力里，$QK^\top$ 的每个分量是 $d_k$ 个独立同分布项的乘积和：若 $q_i, k_i$ 均值 0、
方差 1，则点积的方差随 $d_k$ 线性增长。除以 $\sqrt{d_k}$ 把方差拉回 1，softmax 才不会
被大数值推进饱和区。

$$
\mathrm{Attention}(Q,K,V)=\mathrm{softmax}\left(\frac{QK^\top}{\sqrt{d_k}}\right)V
$$

**三个要点：**

1. 不缩放时梯度会集中在少数位置上，$d_k$ 越大越明显；
2. 缩放后温度不变，$\mathrm{softmax}$ 的输出熵与 $d_k$ 基本无关；
3. 这里的 $\sqrt{d_k}$ 与位置编码里的那个是两件事，别混。

> 注意：$d_k$ 是每个头的维度，不是模型维度 $d_{model}$；多头时 $d_k = d_{model}/h$。

| 方案 | 缩放因子 | 备注 |
| --- | --- | --- |
| 原始点积 | $1$ | $d_k$ 大时饱和 |
| 缩放点积 | $\sqrt{d_k}$ | 论文默认 |
| 加性注意力 | — | 复杂度更高 |

` + "```go\n// scaledDot 缩放点积：除以 sqrt(d_k)，把方差拉回 1。\nfunc scaledDot(q, k []float64) (score float64) {\n\tif len(q) != len(k) {\n\t\tpanic(\"dimension mismatch\")\n\t}\n\treturn dot(q, k) / math.Sqrt(float64(len(q))) // 这一行故意写得非常长：超出卡片宽度就横向滚动，折行会把缩进结构拆散，所以宁可不折\n}\n```" + `

价格 $5 与 $ 空白都不该被当成公式；$x^2+y^2=z^2$ 这种才是行内公式。
`

func TestShowcase(t *testing.T) {
	dir := os.Getenv("AQ_SHOT")
	if dir == "" {
		t.Skip("设 AQ_SHOT=<目录> 才出图")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name         string
		w, h         int
		dark, narrow bool
	}{
		{"wide", 900, 1180, false, false},
		{"narrow", 460, 1180, false, true},
		{"dark", 900, 1180, true, false},
	}
	for _, c := range cases {
		shotShowcase(t, filepath.Join(dir, c.name+".png"), c.w, c.h, c.dark)
	}
}

func shotShowcase(t *testing.T, path string, w, h int, dark bool) {
	t.Helper()
	shotChat(t, path, w, h, dark, showcaseAsk, showcaseReply)
}

// shotChat 一段问答离屏出图：窗口高度按实际内容裁，不贴底。
func shotChat(t *testing.T, path string, w, h int, dark bool, ask, reply string) {
	t.Helper()
	u := newFrameUI()
	// 主题是进程级状态（activeTokens 是包级 atomic）：上一条用例切过深色，这里不显式
	// 复位就会带着它出图。先装个空宿主，applyTheme 会广播给它。
	u.wins = newWinHost(nil)
	if dark {
		u.applyTheme("dark")
	} else {
		u.applyTheme("light")
	}
	u.followTail = false // 从顶部开始看，不贴底
	u.m.add(blockUser, ask)
	u.m.add(blockAssistant, reply)
	q := new(input.Router)
	// 两帧：首帧落几何（行高、内容总高），次帧按最终布局重排，避免截到半成品。
	for i := 0; i < 2; i++ {
		gtx, ops := frameGtxSize(q.Source(), w, h)
		u.layout(gtx)
		q.Frame(ops)
	}
	// 转写区是贴底排的（聊天观感）：窗口按实际内容高度裁一次，别留一大片空白。
	if ch := int(u.contentH) + 260; ch < h {
		h = max(ch, 320)
	}
	gtx, ops := frameGtxSize(q.Source(), w, h)
	u.layout(gtx)
	q.Frame(ops)

	win, err := headless.NewWindow(w, h)
	if err != nil {
		t.Fatalf("headless window: %v", err)
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		t.Fatalf("frame: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if err := win.Screenshot(img); err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	fmt.Println("wrote", path)
}
