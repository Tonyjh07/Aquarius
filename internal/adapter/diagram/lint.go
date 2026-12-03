// Package diagram 把 mermaid 的解析能力投影成 port.DiagramLint（MERMAID-2）。
//
// 单独一个包只有一个理由：让 app 不 import 渲染库。判断「这段图能不能画」与
// 「把它画出来」用的是同一份解析器（`luo-studio/go-mermaid`），但调用点在两个
// 完全不同的阶段——一个在轮末决定要不要回写，一个在绘制时出像素。
package diagram

import (
	"github.com/luo-studio/go-mermaid"
	"github.com/luo-studio/go-mermaid/displaylist"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// Linter port.DiagramLint 的实现。
type Linter struct{}

var _ port.DiagramLint = Linter{}

// NewLinter 构造体检器。
func NewLinter() Linter { return Linter{} }

// Lint 解析并布局一段围栏源码，不出像素。
//
// 排版尺度取与绘制时相同的 4 单位（见 uigui/diagram.go 的 diagUnitFont）：库内部的
// 间距常量都按这个尺度调过，换成别的值可能让某些图在布局阶段就跑到奇怪的分支上。
// 这里的度量只求「别 panic、别算成负数」，宽度用字数粗估即可——错的图在测量之前
// 就已经报错了，对的那张我们也不需要它的坐标。
func (Linter) Lint(src string) error {
	// 只认渲染层认的那五类。别的类型（mindmap、gantt、pie…）本身是合法的，
	// 只是宿主不画——渲染层会回落成代码卡并说明「暂不支持」。把它们当「解析失败」
	// 回写，等于让模型去改一张没错的图，改成什么样都不会被画出来。
	if mermaid.DetectDiagramType(src) == "" {
		return nil
	}
	_, err := mermaid.ParseAndLayout(src, mermaid.LayoutOptions{
		Measurer:     lintMeasurer{},
		FontSize:     lintFontSize,
		Padding:      lintPadding,
		NodeSpacing:  lintNodeSpacing,
		LayerSpacing: lintLayerSpacing,
	})
	return err
}

const (
	lintFontSize     = 4.0
	lintPadding      = 2.0
	lintNodeSpacing  = 14.0
	lintLayerSpacing = 22.0
)

// lintMeasurer 与绘制时的宿主字体度量无关的粗估：中文与拉丁都按半个字宽加一点余量算。
// 它只服务「布局别崩」，不服务好看。
type lintMeasurer struct{}

func (lintMeasurer) Measure(text string, _ displaylist.Role) (w, h float64) {
	n := 0
	for range text {
		n++
	}
	return float64(n)*lintFontSize*0.62 + lintFontSize, lintFontSize * 1.25
}
