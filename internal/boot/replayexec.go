package boot

// replayexec.go 真执行面：把内置工具包装成 replay.Executor，供 --live 与 --repro 共用。
//
// 两条路共用同一份工具实例，但语义不同：
//   - --live 是"安全复现"：写类映射进 --into、只放行文件工具，原路径一个字节不动；
//   - --repro 是"照原样再跑一遍"：原参数、原路径、全部工具，会碰原路径（见 replay.Options）。
//
// 刻意不经 toolrun 的权限层：重放的参数来自一份用户自己跑过的历史，"再问一遍权限"
// 不会让结果更安全——确认框里没有当时的上下文，用户只能凭记忆按允许；真正的安全
// 边界在 --repro 的显式开关与前置提示上。
//
// 这里比只有 --live 时多接了一个 JobManager：job_run / job_* 没有它就会报
// "本构建未提供"，那样 --repro 就复现不了"写脚本再执行"这条最关键的链。

import (
	"context"
	"errors"
	"os"

	"github.com/Tonyjh07/Aquarius/internal/adapter/jobproc"
	"github.com/Tonyjh07/Aquarius/internal/adapter/toolbuiltin"
	"github.com/Tonyjh07/Aquarius/internal/app/replay"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// replayExec 按名查内置工具。
type replayExec struct{ tools map[string]port.Tool }

var _ replay.Executor = (*replayExec)(nil)

// newReplayExec 造一个真执行面，同时返回它的清理函数。
//
// Deps 只需 Jobs（让 job_run / job_* 可用）与 Sandbox（相对路径报错提示）。任务日志
// 落在临时目录：job_run 与 job_* 走同一条 Start 路径写日志，退出前由 cleanup 收走。
// 密钥面刻意留 nil——重放不建密钥库，也不该把密钥从历史命令里还原进内存。
func newReplayExec() (replay.Executor, func(), error) {
	logDir, err := os.MkdirTemp("", "aquarius-replay-jobs-")
	if err != nil {
		return nil, nil, err
	}
	jobs, err := jobproc.New(logDir, jobproc.Options{})
	if err != nil {
		_ = os.RemoveAll(logDir)
		return nil, nil, err
	}
	cleanup := func() {
		jobs.Close()
		_ = os.RemoveAll(logDir)
	}
	tools := toolbuiltin.New(toolbuiltin.Deps{Jobs: jobs})
	byName := make(map[string]port.Tool, len(tools))
	for _, t := range tools {
		byName[t.Spec().Name] = t
	}
	if len(byName) == 0 {
		cleanup()
		return nil, nil, errors.New(i18n.T("cmd.replay.err.no_tools"))
	}
	return &replayExec{tools: byName}, cleanup, nil
}

// Execute 按名执行一次调用。
func (e *replayExec) Execute(ctx context.Context, call tool.Call) (tool.Result, error) {
	t, ok := e.tools[call.Name]
	if !ok {
		return tool.Result{}, errors.New(i18n.Tf("cmd.replay.err.tool_missing", "name", call.Name))
	}
	return t.Execute(ctx, call)
}
