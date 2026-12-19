package app

import (
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
)

// HostFacts 宿主自述的取值（HOST-1）：装配根填，app 只负责拆成 `@host.*` 内置模块。
//
// 与 `@env` 的分界是**作用对象**，不是「值来自配置还是探测」——`@env.timeout` 与
// `@env.sandbox` 同样来自配置文件。`@env.*` 约束**工具执行**（平台、终端能力、超时、写权限、
// 日期）；`@host.*` 约束**回复的呈现**（在哪显示、能渲染什么、数据在哪、还能问谁）。判据：
// 同一份二进制明天换个终端再跑，`@env` 会变、`@host` 不变；重新构建或换数据目录，`@host` 才变。
// 所以 `ui.kind` 只在 Surface 里出现一次，不再由 `@env.terminal` 复述。
//
// 为什么做成内置人格模块而不是每轮追加的一段：它是「这条构建是什么」，与 `@env` 同类。
// 走人格模块树有三个直接好处——用户写自己的 persona 时可以引用 `@host`（或只引用其中
// 一段），也可以完全不引用；`/context` 里能按段看清；空值不出行的规则现成。
//
// 代价是随 persona 快照进树：会话期间改渲染能力不会改已开会话的自述。可接受——渲染能力
// 随构建走，同一进程内不变。
type HostFacts struct {
	// Surface 界面形态的**一句话**（装配根按 cfg.UI.Kind 写，如 "gui (Gio); replies render as
	// Markdown in a chat bubble"）。为什么由装配根给整句：tui / repl 与 gui 对「输出长什么样」
	// 的答案不同，这个判断只有装配根做得了。
	Surface string
	// Render 本构建实际能渲染什么（MATH-1 / MERMAID-1 落地后由渲染表填；空 = 不出这一行）。
	// 每条是一句独立事实，按装配顺序输出。
	Render []string
	// DataDir 会话、配置与附件所在目录（绝对路径）。空 = 不出这一行。
	DataDir string
	// HelpTool 本构建是否注册了 host_help（末行指向它）。
	HelpTool bool
	// BuiltinSkills 是否带内置技能（末行提不提 `[built-in]` 标记）。
	BuiltinSkills bool
}

// hostLines `@host.*` 内置模块的取值（HOST-1）：字段为空不出行，全空即整组不出
// （与 envLines 同一套规则，展开时由「空组不出」兜底）。
//
// 三条硬约束：排序固定、无时间戳、无随机量。这段话落在缓存前缀里，任何会变的东西都会让
// 前缀每轮失效；行数也要克制，常驻成本每轮都付，细节交给 host_help。
func hostLines(h HostFacts) map[string]string {
	lines := map[string]string{}
	if s := strings.TrimSpace(h.Surface); s != "" {
		lines["@host.surface"] = modeltext.HostSurface(s)
	}
	if len(h.Render) > 0 {
		lines["@host.render"] = modeltext.HostRender(strings.Join(h.Render, " "))
	}
	if d := strings.TrimSpace(h.DataDir); d != "" {
		lines["@host.storage"] = modeltext.HostStorage(strconv.Quote(d))
	}
	if tail := modeltext.HostHelpTail(h.HelpTool, h.BuiltinSkills); tail != "" {
		lines["@host.help"] = tail
	}
	return lines
}
