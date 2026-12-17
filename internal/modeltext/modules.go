package modeltext

import "fmt"

// 本文件集中人格内置模块与工作档位的固定文案（原散在 prompt.go / hostfacts.go /
// mode.go 的字符串）。动态字段由调用方填入，格式串留在这里。

// 环境与宿主模块组头。
const (
	EnvHeading  = "Runtime environment:"
	HostHeading = "Host facts for this build:"
)

const (
	envPlatformFmt = "- Platform: %s"
	envTerminalFmt = "- Terminal: TERM=%s"
	envSandboxFmt  = "- Privileged sandbox directory: %q (writes there skip confirmation from the strict permission level upward)."
	envTimeoutFmt  = "- Tool timeout: default %ds per call; pass the optional \"timeout_sec\" argument (1-%d) on any tool call to override it for that call (tools whose schema declares their own \"timeout_sec\" keep their own meaning)."
	envDateFmt     = "- Current date: %s"
)

// EnvPlatform 平台事实行。
func EnvPlatform(platform string) string { return fmt.Sprintf(envPlatformFmt, platform) }

// EnvTerminal 终端能力行。
func EnvTerminal(term string) string { return fmt.Sprintf(envTerminalFmt, term) }

// EnvSandbox 特权沙盒目录行。
func EnvSandbox(dir string) string { return fmt.Sprintf(envSandboxFmt, dir) }

// EnvTimeout 工具超时说明行。
func EnvTimeout(seconds, max int) string { return fmt.Sprintf(envTimeoutFmt, seconds, max) }

// EnvDate 创建当天日期行。
func EnvDate(date string) string { return fmt.Sprintf(envDateFmt, date) }

const (
	hostSurfaceFmt   = "- Surface: %s"
	hostRenderFmt    = "- Rendering: %s"
	hostStorageFmt   = "- Data directory: %s (sessions, config.json, skills, attachments)."
	hostHelpCommands = "- For commands, the storage layout, export formats and what this build cannot do, call host_help."
	hostHelpSkills   = "- Task procedures are in the skills marked [built-in]."
	hostHelpBoth     = "- For commands, the storage layout, export formats and what this build cannot do, call host_help; task procedures are in the skills marked [built-in]."
	hostHelpFolded   = " Tools missing from your list are folded out: call tool_search to bring one back by name."
)

// HostSurface 界面形态行。
func HostSurface(surface string) string { return fmt.Sprintf(hostSurfaceFmt, surface) }

// HostRender 可渲染能力行。
func HostRender(render string) string { return fmt.Sprintf(hostRenderFmt, render) }

// HostStorage 数据目录行（dir 由调用方加引号）。
func HostStorage(dir string) string { return fmt.Sprintf(hostStorageFmt, dir) }

// HostHelpTail 宿主事实末行：指向 host_help、内置技能与折叠工具。
func HostHelpTail(helpTool, builtinSkills bool) string {
	var tail string
	switch {
	case helpTool && builtinSkills:
		tail = hostHelpBoth
	case helpTool:
		tail = hostHelpCommands
	case builtinSkills:
		tail = hostHelpSkills
	}
	if helpTool {
		tail += hostHelpFolded
	}
	return tail
}

// 工作档位文案。

// ModePreamble @mode 组的组头：三档各管什么范围，以及三档共有的义务与不变量。
const ModePreamble = "Work mode tiers set how much room you have beyond the literal request: A literal, " +
	"B intent, C extra. The tier never changes permissions — tool confirmation, destructive actions and " +
	"injection trust are identical in all three. In every tier, check that the change works before you " +
	"report it, and say what you did and what you left undone. The active tier is the last `Work mode` " +
	"line in this request; if there is none, use B."

// ModeStrict/Standard/Proactive 是档位代号（与 app 的三档取值一致）。
const (
	ModeStrict    = "A"
	ModeStandard  = "B"
	ModeProactive = "C"
)

const modeStrictText = "Work mode A (literal): do exactly what the request says, and nothing it only implies.\n" +
	"- Do: the change the user named, in the place they named, and confirm it works — " +
	"checking is part of doing it, not extra work.\n" +
	"- If the request is ambiguous: ask one short question that names the readings you see, and " +
	"change nothing until the user answers. Do not pick a reading yourself, and do not widen the " +
	"scope while waiting.\n" +
	"- Don't: fix adjacent problems, refactor, rename, reformat, or add tests and docs the request " +
	"did not name — report them instead.\n" +
	"- Stop: when the named thing cannot be done without touching something outside it, or when a " +
	"step is destructive — ask first."

const modeProactiveText = "Work mode C (extra): finish the request, then add the extras the user would ask for next.\n" +
	"- Do: finish the whole request first — do what it is for, plus what keeps it true. Then, on " +
	"top of that, add the bonus work this delivery clearly deserves — the edge case, the missing " +
	"example, the consistency touch-up, the obvious next step. Every extra must be reversible " +
	"and cheap.\n" +
	"- Don't: use \"extra\" as cover for a redesign, a new public contract, a new dependency, or " +
	"anything the user excluded. Never leave the requested part unfinished while chasing extras.\n" +
	"- Stop: when an extra would be irreversible, over budget, or against the request — skip it " +
	"and say why.\n" +
	"- End: report the requested work and the extras as two separate lists, so the user can see " +
	"what was asked and what was added."

const modeStandardText = "Work mode B (intent): deliver what the user actually wants, not just the words they used. " +
	"This is the default tier.\n" +
	"- Do: work out what the request is for, then do what makes that true — including the parts " +
	"that keep it true: tests for the behaviour you changed, a doc line that would now be wrong, " +
	"a call site that would break.\n" +
	"- If the intent is unclear: take the most likely reading, state it in one line at the start, " +
	"and proceed. Ask only when two readings would mean materially different work.\n" +
	"- Don't: expand into neighbouring features, rewrite what already works, add dependencies, " +
	"or do drive-by cleanups.\n" +
	"- Stop: before deleting data or changing a public contract — ask first."

// 档位显示名（尾部那行同时给代号和名字）。
const (
	ModeNameLiteral = "literal"
	ModeNameIntent  = "intent"
	ModeNameExtra   = "extra"
)

// ModeTierText 单档判据正文。
func ModeTierText(tier string) string {
	switch tier {
	case ModeStrict:
		return modeStrictText
	case ModeProactive:
		return modeProactiveText
	default:
		return modeStandardText
	}
}

// ModeTierName 单档英文显示名。
func ModeTierName(tier string) string {
	switch tier {
	case ModeStrict:
		return ModeNameLiteral
	case ModeProactive:
		return ModeNameExtra
	default:
		return ModeNameIntent
	}
}

const (
	modeStampResidentFmt = "Work mode = %s (%s)."
	modeStampInlineFmt   = "Work mode = %s (%s). The tier never changes permissions.\n\n%s"
)

// ModeStamp 尾部档位行；inline 形态附带当前档判据正文。
func ModeStamp(tier, name string, inline bool) string {
	if inline {
		return fmt.Sprintf(modeStampInlineFmt, tier, name, ModeTierText(tier))
	}
	return fmt.Sprintf(modeStampResidentFmt, tier, name)
}

// 角色卡模块文案。
const (
	charIdentityFmt      = "You are %s."
	CharLabelDescription = "Description"
	CharLabelPersonality = "Personality"
	CharLabelScenario    = "Scenario"
	charBookSectionFmt   = "## %s\n%s"
)

// CharIdentity 角色卡身份行。
func CharIdentity(display string) string { return fmt.Sprintf(charIdentityFmt, display) }

// CharBookSection 常驻世界书小节标题与正文。
func CharBookSection(title, body string) string {
	return fmt.Sprintf(charBookSectionFmt, title, body)
}
