package modeltext

import "fmt"

// 本文件集中上下文管理的省略与截断说明。
const (
	// ToolClippedNote 工具输出被长度上限裁剪时追加的省略标注。
	ToolClippedNote = "\n[tool output clipped]"

	truncateNoteFmt = "\n\n[Host note: %d earlier messages are not shown because they did " +
		"not fit the context window. This conversation does not start at the first message you " +
		"see; if something from before that point matters, ask the user.]"
)

// TruncateNote 截断后给模型的交代：历史不是从第一条开始。
func TruncateNote(omitted int) string {
	return fmt.Sprintf(truncateNoteFmt, omitted)
}
