package task

import "github.com/Tonyjh07/Aquarius/internal/common/i18n"

// format.go 状态码 → 用户面文案（命令输出与通知共用；不出现内部编号）。

// ReasonText 跳过/失败原因码的展示文案。
func ReasonText(code string) string {
	switch code {
	case ReasonOutOfWindow:
		return i18n.T("task.reason.out_of_window")
	case ReasonDisabled:
		return i18n.T("task.reason.disabled")
	case ReasonPaused:
		return i18n.T("task.reason.paused")
	case ReasonExpired:
		return i18n.T("task.reason.expired")
	case ReasonQuotaHour:
		return i18n.T("task.reason.quota_hour")
	case ReasonQuotaDay:
		return i18n.T("task.reason.quota_day")
	case ReasonBudgetTask:
		return i18n.T("task.reason.budget_task")
	case ReasonBudgetGlobal:
		return i18n.T("task.reason.budget_global")
	case ReasonBusy:
		return i18n.T("task.reason.busy")
	case ReasonGated:
		return i18n.T("task.reason.gated")
	case ReasonDepth:
		return i18n.T("task.reason.depth")
	case ReasonCancelled:
		return i18n.T("task.reason.cancelled")
	case ReasonBudgetRun:
		return i18n.T("task.reason.budget_run")
	case ReasonTimeout:
		return i18n.T("task.reason.timeout")
	default:
		if code == "" {
			return "-"
		}
		return code
	}
}

// StatusText 运行状态（ok/failed/cancelled/skipped）的展示文案。
func StatusText(status string) string {
	switch status {
	case StatusOK:
		return i18n.T("task.status.ok")
	case StatusFailed:
		return i18n.T("task.status.failed")
	case StatusCancelled:
		return i18n.T("task.status.cancelled")
	case StatusSkipped:
		return i18n.T("task.status.skipped")
	default:
		return i18n.T("task.status.none")
	}
}

// TriggerKindText 触发器种类的展示文案。
func TriggerKindText(kind string) string {
	switch kind {
	case TriggerSchedule:
		return i18n.T("task.kind.schedule")
	case TriggerCron:
		return i18n.T("task.kind.cron")
	case TriggerOnce:
		return i18n.T("task.kind.once")
	case TriggerSignal:
		return i18n.T("task.kind.signal")
	case TriggerManual:
		return i18n.T("task.kind.manual")
	default:
		return kind
	}
}
