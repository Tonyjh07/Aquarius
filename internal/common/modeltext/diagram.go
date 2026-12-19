package modeltext

import "fmt"

// 本文件集中 Mermaid 图修复与手动重画的指令文案。

// DiagramFailureHeading 自动修复消息的开头。
const DiagramFailureHeading = "Diagram parse failure in your last reply"

// DiagramMultiBlocksSuffix 多个坏图块时附的数量。
func DiagramMultiBlocksSuffix(blocks int) string {
	return fmt.Sprintf(" (%d blocks)", blocks)
}

// DiagramBadBlockLine 定位一个坏图块。
func DiagramBadBlockLine(index, line int) string {
	return fmt.Sprintf("- block %d, starts at line %d", index, line)
}

// DiagramBlockKind 图块类型后缀（空类型不输出）。
func DiagramBlockKind(kind string) string {
	if kind == "" {
		return ""
	}
	return fmt.Sprintf(" (%s)", kind)
}

// DiagramParseError 单个坏图块的错误行尾。
func DiagramParseError(err error) string {
	return fmt.Sprintf(": %v\n", err)
}

// DiagramRepairTail 自动修复的改写要求。
const DiagramRepairTail = "Rewrite only those fenced blocks so they parse: use flowchart, sequenceDiagram, " +
	"classDiagram, erDiagram or stateDiagram-v2; if the relationship is easier to describe " +
	"in words, drop the fence instead."

// ManualRedrawHeading 手动重画消息的开头。
const ManualRedrawHeading = "The user asked to redraw the diagram in your earlier reply:\n"

// ManualRedrawNoKind 无类型时的换行。
const ManualRedrawNoKind = "\n"

// ManualRedrawTail 手动重画的改写要求。
const ManualRedrawTail = "Rewrite only that fenced block and reply with the replacement block alone; " +
	"nothing else in the earlier reply changes. Use flowchart, sequenceDiagram, " +
	"classDiagram, erDiagram or stateDiagram-v2; if the relationship is easier to " +
	"describe in words, say so instead of drawing it."
