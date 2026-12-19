package modeltext

import "fmt"

// 本文件集中转交（delegate）失败报告的固定文案。

// DelegationFailedHeading 转交失败报告首行（不带换行）。
func DelegationFailed(id, agent, errText string) string {
	return fmt.Sprintf("Delegation %s to %s failed: %s", id, agent, errText)
}

// DelegationPartial 失败前已产出的部分报告标题。
func DelegationPartial(toolCalls int) string {
	return fmt.Sprintf("\n\nIt had produced this much before failing (partial, tool calls=%d):\n\n", toolCalls)
}

// DelegationNotesHeading 备注段标题。
const DelegationNotesHeading = "\n\nNotes:\n"

// DelegationNote 单条备注行。
func DelegationNote(note string) string {
	return "- " + note + "\n"
}
