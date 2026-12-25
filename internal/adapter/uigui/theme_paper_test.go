package uigui

// 次窗 Paper 令牌的对比度守卫（D148/D149）。
//
// 为什么要有这组测试：颜色是"看起来"调的，但可读性是**算出来的**。次窗从深色窗灰底
// 换到白面之后，原本在深底上"够灰"的说明文字直接掉到 3.1:1——渲染出来挺干净，低视力
// 用户与高亮屏下却读不动。这类退化不会让任何功能测试变红，只能靠数值钉住。

import (
	"image/color"
	"math"
	"testing"
)

// wcagLum 相对亮度（WCAG 2.x 定义）。
func wcagLum(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// wcagRatio 两色对比度（1..21）。
func wcagRatio(a, b color.NRGBA) float64 {
	la, lb := wcagLum(a), wcagLum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// allPaperVariants 全部配色预设的浅/深两版 Paper（8 套变体）。
func allPaperVariants() []struct {
	name string
	p    paperPalette
} {
	var out []struct {
		name string
		p    paperPalette
	}
	for _, pr := range themePresetTable {
		out = append(out, struct {
			name string
			p    paperPalette
		}{pr.key + "/light", pr.paperLight})
		out = append(out, struct {
			name string
			p    paperPalette
		}{pr.key + "/dark", pr.paperDark})
	}
	return out
}

// TestPaperTextContrast 文字各档在可能落在的每个面上都过 AA（4.5:1）。
//
// **面要逐个列**：同一档文字会同时出现在窗体面、卡面与下沉面（输入框/状态栏）；
// 只按白面算会漏掉最暗的那个组合（下沉面比白面低 0.4 左右）。覆盖全部配色预设的
// 浅深两版：新增预设的色值表也走同一道数值门禁。
func TestPaperTextContrast(t *testing.T) {
	t.Parallel()
	for _, tc := range allPaperVariants() {
		surfaces := []struct {
			name string
			c    color.NRGBA
		}{
			{"win", tc.p.win},
			{"card", tc.p.card},
			{"sunken", tc.p.sunken},
		}
		for _, fg := range []struct {
			name string
			c    color.NRGBA
		}{
			{"text", tc.p.text},
			{"text2", tc.p.text2},
			{"text3", tc.p.text3},
		} {
			for _, bg := range surfaces {
				if r := wcagRatio(fg.c, bg.c); r < 4.5 {
					t.Errorf("%s: %s on %s = %.2f:1，低于 AA 4.5:1",
						tc.name, fg.name, bg.name, r)
				}
			}
		}
	}
}

// TestPaperAccentContrast 强调色两档分工必须成立：
//   - accent 承载 accentFg（按钮上的字）→ 4.5:1；
//   - brand 是与 accent 同色相的标识色，**不得**被当成按钮底（brand 的白字达不到 AA，
//     这正是当初拆成两个令牌的原因——把这条性质写成断言，防止以后又被合并回去）。
func TestPaperAccentContrast(t *testing.T) {
	t.Parallel()
	for _, tc := range allPaperVariants() {
		if r := wcagRatio(tc.p.accentFg, tc.p.accent); r < 4.5 {
			t.Errorf("%s: accentFg on accent = %.2f:1，低于 AA 4.5:1", tc.name, r)
		}
		if r := wcagRatio(color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}, tc.p.brand); r >= 4.5 {
			t.Errorf("%s: brand 上白字 = %.2f:1，本就不该达标——两条令牌疑似被合并", tc.name, r)
		}
	}
}

// TestPaperSemanticContrast 语义色（错误/成功/警告）落在卡面上也要能读。
func TestPaperSemanticContrast(t *testing.T) {
	t.Parallel()
	for _, tc := range allPaperVariants() {
		for _, fg := range []struct {
			name string
			c    color.NRGBA
		}{
			{"danger", tc.p.danger},
			{"ok", tc.p.ok},
			{"warn", tc.p.warn},
		} {
			if r := wcagRatio(fg.c, tc.p.card); r < 4.5 {
				t.Errorf("%s: %s on card = %.2f:1，低于 AA 4.5:1", tc.name, fg.name, r)
			}
		}
	}
}

// TestPaperResolveForPreset 预设与深浅档正交选择：浅/深直取对应版本，system 与未知
// 预设回落默认 aqua，并带正确的 dark 标注。
func TestPaperResolveForPreset(t *testing.T) {
	t.Parallel()
	for _, pr := range themePresetTable {
		if got := resolvePaperFor(pr.key, "light", true); got != pr.paperLight || got.dark {
			t.Errorf("%s/light 应直取浅色 Paper", pr.key)
		}
		if got := resolvePaperFor(pr.key, "dark", false); got != pr.paperDark || !got.dark {
			t.Errorf("%s/dark 应直取深色 Paper", pr.key)
		}
		if got := resolvePaperFor("bogus", "dark", false); got != paperDark() {
			t.Error("未知预设应回落 aqua")
		}
		if got := resolvePaperFor(pr.key, "system", true); got != pr.paperDark {
			t.Errorf("%s/system 深色应取深色 Paper", pr.key)
		}
	}
}

// TestPaperGeometryLadder 圆角阶梯四档必须严格递减（窗体 > 卡 > 控件 > chip）。
// 相等或倒挂会让"大容器更圆、小控件更方"的直觉失效——观感上像随手给的数字。
func TestPaperGeometryLadder(t *testing.T) {
	t.Parallel()
	for _, tc := range allPaperVariants() {
		p := tc.p
		if !(p.rWin > p.rCard && p.rCard > p.rCtl && p.rCtl > p.rChip && p.rChip > 0) {
			t.Errorf("%s: 圆角阶梯不成立：win=%d card=%d ctl=%d chip=%d",
				tc.name, p.rWin, p.rCard, p.rCtl, p.rChip)
		}
	}
}
