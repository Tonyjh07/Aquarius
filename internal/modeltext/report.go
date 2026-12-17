package modeltext

import "fmt"

// 本文件集中启动对账（未收尾任务/转交）报告与 context_compact 工具回执的固定文案。

// 任务对账报告。
const (
	JobReconcileHeading  = "A task had not finished when Aquarius last exited.\n"
	JobReconcileLogEmpty = "The log is empty."
	JobReconcileLastLog  = "Last log lines:\n"
)

// JobReconcileTask 任务标识行。
func JobReconcileTask(id string) string { return fmt.Sprintf("Task: %s\n", id) }

// JobReconcileCommand 任务命令行。
func JobReconcileCommand(cmd string) string { return fmt.Sprintf("Command: %s\n", cmd) }

// JobReconcileStarted 启动时刻前缀。
func JobReconcileStarted(started string) string { return fmt.Sprintf("Started: %s", started) }

// JobReconcileRanAgo 距本次启动已过秒数。
func JobReconcileRanAgo(seconds float64) string {
	return fmt.Sprintf(" (%.0fs before this startup)", seconds)
}

// JobReconcileStateAlive 进程可能仍在运行的状态行。
func JobReconcileStateAlive(pid int) string {
	return fmt.Sprintf("State: it may still be running as PID %d — nothing supervises it any more.\n", pid)
}

// JobReconcileStateFinished 已结束但报告没送达的状态行。
func JobReconcileStateFinished(status string, exit int) string {
	return fmt.Sprintf("State: it finished (%s, exit code %d) but the completion report never reached this session.\n",
		status, exit)
}

// JobReconcileStateExited 已退出但退出码未记录的状态行。
const JobReconcileStateExited = "State: it has already exited; the exit code was never recorded.\n"

// JobReconcileLogPath 日志路径行。
func JobReconcileLogPath(path string) string { return fmt.Sprintf("Log: %s\n", path) }

// JobReconcileDeadline 截止时刻行。
func JobReconcileDeadline(deadline string) string {
	return fmt.Sprintf("Deadline: it was due to stop by %s.\n", deadline)
}

// 转交对账报告。
const (
	DelegateReconcileHeading    = "A delegation had not finished when Aquarius last exited.\n"
	DelegateReconcileStateAlive = "State: it was still running when the app exited; the agent process was terminated, " +
		"so its report never arrived and no work after that point can be trusted as finished.\n"
	DelegateReconcileStateStopped = "State: it was stopped on request, but that happened while the app was closing " +
		"and the report never reached this session.\n"
	DelegateReconcileTaskHeading = "The task it was given:\n"
	DelegateReconcileFooter      = "\nNothing supervises it any more: if this work still matters, hand it over again."
)

// DelegateReconcileDelegation 转交标识行。
func DelegateReconcileDelegation(id, agent string) string {
	return fmt.Sprintf("Delegation: %s (agent %s)\n", id, agent)
}

// DelegateReconcileWorkDir 工作目录行。
func DelegateReconcileWorkDir(dir string) string { return fmt.Sprintf("Work dir: %s\n", dir) }

// DelegateReconcileStarted 启动时刻前缀。
func DelegateReconcileStarted(started string) string { return fmt.Sprintf("Started: %s", started) }

// DelegateReconcileRanAgo 距本次启动已过秒数。
func DelegateReconcileRanAgo(seconds float64) string {
	return fmt.Sprintf(" (%.0fs before this startup)", seconds)
}

// DelegateReconcileStateFinished 已结束但报告没送达的状态行。
func DelegateReconcileStateFinished(stop string) string {
	return fmt.Sprintf("State: it finished (stop=%s) but the report never reached this session.\n", stop)
}

// DelegateReconcileReported 它自报的错误行。
func DelegateReconcileReported(text string) string { return fmt.Sprintf("It reported: %s\n", text) }

// context_compact 工具声明与回执。
const (
	ContextCompactDescription = "Compact this conversation's history into a single summary node; turns above that point are no longer sent back. " +
		"Call it when the context grows too long or you want to deliberately drop mid-conversation details."
	ContextCompactNoRuntime = "context_compact: no live runtime for this conversation"
	ContextCompactNoContext = "no current conversation context (context_compact only runs inside a conversation turn)"
	ContextCompactNothing   = "nothing to compact (no new content above the summary)"
)

// ContextCompactDone 压缩完成回执。
func ContextCompactDone(absorbed, in, out int) string {
	return fmt.Sprintf("compacted %d history messages into 1 summary (in=%d out=%d tokens)", absorbed, in, out)
}
