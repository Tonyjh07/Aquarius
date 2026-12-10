package boot

// replayexec.go 真执行面：把内置工具包装成 replay.Executor。
//
// 只在 --live 时装配。刻意不经 toolrun 的权限层：
//
//   - 重放的参数来自一份用户自己跑过的历史，"再问一遍权限"不会让结果更安全——它只会把
//     "复现当时的行为"变成"复现不了"（确认框里没有当时的上下文，用户只能凭记忆按允许）；
//   - 真正的安全边界不在问不问，而在**写哪里**：写类调用一律要求 --into，路径全部映射到
//     那个目录下，原始路径一个字节都不会动（见 replay.Options）；
//   - 删除缺省不执行，要开得单独 --delete。
//
// 这个执行面只剩"找工具 + 调 Execute"两件事，所以它很小——小到可以一眼看完，这是故意的。

import (
	"context"
	"errors"

	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/replay"
)

// replayExec 按名查内置工具。
type replayExec struct{ tools map[string]port.Tool }

var _ replay.Executor = (*replayExec)(nil)

// newReplayExec 造一个真执行面。
//
// Deps 全零：这里的工具只需要 Sandbox（仅出现在相对路径的报错提示里）与文件系统本身。
// 附件库、屏幕捕获、联网这些依赖为 nil 时对应工具会明确报"本构建未提供"——重放里本来
// 也不该出现它们（不在缺省白名单内）。
func newReplayExec() (replay.Executor, error) {
	tools := toolbuiltin.New(toolbuiltin.Deps{})
	byName := make(map[string]port.Tool, len(tools))
	for _, t := range tools {
		byName[t.Spec().Name] = t
	}
	if len(byName) == 0 {
		return nil, errors.New(i18n.T("cmd.replay.err.no_tools"))
	}
	return &replayExec{tools: byName}, nil
}

// Execute 按名执行一次调用。
func (e *replayExec) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	t, ok := e.tools[call.Name]
	if !ok {
		return tool.Result{}, errors.New(i18n.Tf("cmd.replay.err.tool_missing", "name", call.Name))
	}
	return t.Execute(ctx, call)
}
