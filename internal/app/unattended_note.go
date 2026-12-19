package app

import (
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// unattended_note.go 无人值守会话的尾部说明：一条会话态事实，不是权限档。
// 位置与工作档位行相同——在所有缓存前缀之后，只在本会话无人值守且配置未关掉它时注入。

// setUnattended 记录当前会话是否无人值守（Session.applyResolved 调用）。
func (a *Agent) setUnattended(on bool) { a.unattended.Store(on) }

// unattendedNow 当前是否无人值守（只读原子位，下一轮装配现取）。
func (a *Agent) unattendedNow() bool { return a.unattended.Load() }

// appendUnattendedTail 在请求最末追加无人值守说明并记下标签。关闭开关
// （`context.disabled` 含 `unattended`）或会话不在无人值守时不追加、也不记段。
func (a *Agent) appendUnattendedTail(msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	if !a.unattendedNow() || a.cfg.ContextOff.Unattended {
		return msgs, marks
	}
	msgs = append(msgs, port.PromptMessage{
		Role:    port.PromptSystem,
		Content: []port.PromptPart{{Kind: port.PromptText, Text: modeltext.UnattendedSessionNote}},
	})
	return msgs, append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelUnattended})
}
