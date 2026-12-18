package modeltext

import "fmt"

// 无人值守与自动拒绝的模型面文案：只说「没人能批准 / 本机策略不许」这一事实，
// 不提权限档位名——档位只决定要不要弹确认，不是能力边界。

// UnattendedSessionNote 无人值守会话的尾部说明（会话态事实，不是权限档）：
// 这一轮没人能批准、需要批准的调用会被立即拒绝，以及收尾时怎么交代。
const UnattendedSessionNote = "Unattended session: nobody is available to approve tool calls this turn. Calls that need approval are refused immediately instead of waiting, and ask_user returns that the user is away. Do not retry a refused call; stay within calls that do not need approval, and list anything that still needs the user's approval when you finish."

// 自动拒绝原因（toolrun 拼成 `refused <tool>: <reason>`，与人工拒绝的 `user denied`
// 分开，不冒充用户的意思）。
const (
	// UnattendedRefusalReason 无人值守下的拒绝原因。
	UnattendedRefusalReason = "unattended session: nobody is available to approve this call. Do not retry it; continue with calls that do not need approval and list anything that still needs approval when you finish."
	// RiskCheckRefusalReason 本机风险检查的拒绝原因。
	RiskCheckRefusalReason = "a local risk check rejected this call. Do not retry it; continue with what is allowed and list anything that still needs approval."
)

// 工具拒绝前缀：人工拒绝与自动拒绝各一条。
const (
	userDeniedFmt = "user denied %s"
	refusedFmt    = "refused %s"
)

// UserDenied 人工拒绝前缀（用户在确认框里点了拒绝）。
func UserDenied(tool string) string { return fmt.Sprintf(userDeniedFmt, tool) }

// Refused 自动拒绝前缀（无人值守或本机风险检查，不是用户点的拒绝）。
func Refused(tool string) string { return fmt.Sprintf(refusedFmt, tool) }
