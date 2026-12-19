package uigui

// settings_segments_test.go 行内分段控件（D280/D282）的换行布局回归：
// 标签放不下一行时按整枚换行，不把单个标签挤成竖排。

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// TestSegmentedWrapsInsteadOfSqueezing 六档权限标签（含 always-ask）在窄列里整枚换行：
// 行高变大 = 分了多行，而不是把 full-access 压成 `full/acc/ess` 三行字。钉死宽窗为
// 一行的前提，窄窗行高翻倍即换行生效。
func TestSegmentedWrapsInsteadOfSqueezing(t *testing.T) {
	t.Parallel()
	th := testTheme()
	labels := []string{"follow default", "always-ask", "read-only", "strict", "permissive", "full-access"}
	var s segmented
	draw := func(w int) image.Point {
		gtx := layout.Context{
			Ops:         new(op.Ops),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Constraints{Max: image.Pt(w, 400)},
		}
		return s.layout(gtx, th, labels, 1).Size
	}
	wide := draw(800)
	narrow := draw(320)
	if wide.Y <= 0 {
		t.Fatalf("宽窗分段高度 = %d，应大于 0", wide.Y)
	}
	if narrow.Y <= wide.Y {
		t.Fatalf("窄窗应换行：宽窗高 %d，窄窗高 %d（同一行硬压会把 full-access 拆成竖排）", wide.Y, narrow.Y)
	}
	if narrow.Y > 4*wide.Y {
		t.Fatalf("窄窗行数异常：宽窗高 %d，窄窗高 %d", wide.Y, narrow.Y)
	}
}
