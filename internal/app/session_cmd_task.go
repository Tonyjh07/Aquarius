package app

import (
	"context"
	"errors"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
)

// TaskAdmin 主动任务管理面（AUTO）：装配根实现，/task 命令与 ctl task 动词组
// 共用同一套解析与执行路径（任务服务在会话外壳之后启动，经代理现取）。
type TaskAdmin interface {
	Exec(ctx context.Context, args []string) (string, error)
}

// session_cmd_task.go /task 命令的会话面入口：解析与输出都在任务服务里。
func (s *Session) execTask(ctx context.Context, args []string) (string, error) {
	if s.tasks == nil {
		return "", errors.New(i18n.T("task.err.not_started"))
	}
	return s.tasks.Exec(ctx, args)
}
