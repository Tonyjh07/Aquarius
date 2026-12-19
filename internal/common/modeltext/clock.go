package modeltext

import "fmt"

// 时间感知的固定文案（D317/D394）：每轮末尾的时刻注记与历史用户消息的时间戳后缀。
const (
	clockCurrentFmt     = "Current time: %s (UTC%s, %s)."
	clockTurnElapsedFmt = " This turn has been running for %s."
	clockLastBatchFmt   = " Previous tool batch: %s."
	userClockSuffixFmt  = "\n[At: %s (UTC%s, %s)]"
)

// ClockCurrent 当前时刻行。
func ClockCurrent(timestamp, utcOffset, weekday string) string {
	return fmt.Sprintf(clockCurrentFmt, timestamp, utcOffset, weekday)
}

// ClockTurnElapsed 本轮已运行时长片段。
func ClockTurnElapsed(elapsed string) string {
	return fmt.Sprintf(clockTurnElapsedFmt, elapsed)
}

// ClockLastBatch 上一批工具耗时片段。
func ClockLastBatch(items string) string {
	return fmt.Sprintf(clockLastBatchFmt, items)
}

// UserClockSuffix 历史用户消息末尾的时间戳后缀。
func UserClockSuffix(timestamp, utcOffset, weekday string) string {
	return fmt.Sprintf(userClockSuffixFmt, timestamp, utcOffset, weekday)
}
