package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/tool"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// RuntimeEnv 运行环境事实（D37）：随 config 快照进 persona 首节点的英文环境块，
// 让模型开局就知道平台语义、终端形态、特权沙盒位置，而不必踩坑后才学。
type RuntimeEnv struct {
	Platform   string // 如 "windows/amd64"
	TERM       string // 终端 TERM 环境变量（可空；界面形态不在这里，归 HostFacts.Surface）
	SandboxDir string // 特权沙盒目录（仅绝对路径才附提示，139d585 规则）
	// ToolTimeoutSec 缺省单次调用超时（D38）；0 = 不附超时说明行。
	ToolTimeoutSec int
}

// PromptModule 模块树节点（D144）：叶 = 仅 Text（命名片段）；组 = Children（子模块名有序
// 列表，可多级嵌套），亦可同时带 Text（组头）。真源在 config `prompts.modules`。
type PromptModule struct {
	Text     string
	Children []string
}

// PromptSpec 人格装配规格（D144）：模块树 + 有序顶层引用 + 兼容单串。
// 由装配根从 config `prompts` 段构造；app 侧只做纯组合、不读配置文件。
type PromptSpec struct {
	// Modules 模块树：name → 节点。用户模块名不得以 `@` 开头（保留给内置模块）。
	Modules map[string]PromptModule
	// Persona 人格 = 有序顶层引用列表；空 = 默认 DefaultPersonaRefs。
	Persona []string
	// Legacy 顶层 system_prompt（兼容）：作为内置 @default 的正文来源。
	Legacy string
	// Character 角色卡投影（§5.17/D247）：非 nil 时 @char.* 内置模块从该投影取值；
	// nil = 非角色会话，六个 @char.* 全为空（条件内置：不出、不计缺失）。
	Character *CharacterPrompt
	// UserName {{user}} 的取值（config `prompts.user_name`）；空则按 "User"。
	UserName string
	// Host 宿主自述（HOST-1）：界面形态、数据目录、本构建能渲染什么。装配根按当前构建与
	// profile 填。零值 = `@host` 整组不出（空组不出这条规则兜底），所以直接构造组合器的
	// 测试与嵌入方保持旧形状。
	Host HostFacts
	// ModeForm 工作档位判据的落位（MODE-1，config `prompts.mode_form`）：空 = resident
	// （三档判据常驻 `@mode`，尾部只放一行指针）；inline = 人格里只留共同前言、当前档
	// 的正文每轮注入；off = 不启用工作档位（`@mode` 整组按空处理，判据与末尾档位行都
	// 不出现）。这是**建会话时的快照项**，与 prompts.persona 其余改动同规则。
	ModeForm string
}

// CharacterPrompt 一张卡在装配时需要的取值（§5.17/D247）。
//
// 由装配根从 port.CharacterCard 归一后填进 PromptSpec；原文照抄，宏替换与拼装
// 都发生在组合时（写入会话树即终稿，与 persona 快照同规则）。
type CharacterPrompt struct {
	Display      string           // {{char}} 取值（nickname 优先，否则 name）
	Description  string           // 卡的角色描述（原文）
	Personality  string           // 卡的性格（原文）
	Scenario     string           // 卡的情境（原文）
	System       string           // 卡的 system_prompt（原文；{{original}} 组合时才展开）
	BookEntries  []port.BookEntry // 世界书全部条目；哪些算常驻由 InjectBook 过滤
	PreferSystem bool             // 替换模式：用户人格引用整体让位，@env 保留
	InjectBook   bool             // 是否把 constant 且 enabled 的条目拼进 @char.book
}

// DefaultPersonaRefs prompts.persona 为空时的默认顶层引用（D144）。
var DefaultPersonaRefs = []string{"@default", "@env", "@host", "@mode"}

// reservedModulePrefix 内置模块名保留前缀（用户模块不得占用，引擎侧一律以内置为准）。
const reservedModulePrefix = "@"

// ReservedModulePrefix 内置模块名保留前缀（导出供装配根/UI 校验用户模块名，D144）。
const ReservedModulePrefix = reservedModulePrefix

// builtinEnvRefs 内置 @env 组模块的子模块顺序（@env.date 恒出，其余按事实是否有值）。
var builtinEnvRefs = []string{"@env.platform", "@env.terminal", "@env.sandbox", "@env.timeout", "@env.date"}

// builtinHostRefs 内置 @host 组模块的子模块顺序（HOST-1）：没有值的子模块不出行，整组
// 全空即整组不出——与 @env 同一套规则。
//
// 拆成子模块而不是一条整块，是为了让 `prompts.persona` 能只引用其中一段：
// 用户自己写「输出形式」那段时，只丢 `@host.render` 即可，不必整块抄一遍。
var builtinHostRefs = []string{"@host.surface", "@host.render", "@host.storage", "@host.help"}

// builtinModeRefs 内置 @mode 组模块的子模块（MODE-1）：一档一条判据，顺序 A→C。
// resident 形态下三个子模块都有正文；inline 形态下子模块不挂（组里只有共同前言），
// 当前档的正文由尾部注入承担。
var builtinModeRefs = []string{"@mode.a", "@mode.b", "@mode.c"}

// builtinCharRefs 内置 @char 组模块的子模块（§4.1/D247）：卡的角色描述三件套 + 身份行；
// `@char.system` / `@char.book` 是平级叶子，不在组里（可以单独作顶层引用）。
var builtinCharRefs = []string{"@char.identity", "@char.description", "@char.personality", "@char.scenario", "@char.system", "@char.book"}

// BuiltinModuleNames 内置模块引用名（含 `@` 前缀，展示序：@default → @env → 各子模块 →
// @char → 各子模块）。设置窗用这份清单列出「可引用的内置模块」（D144）；返回副本，调用方可安全改写。
func BuiltinModuleNames() []string {
	out := make([]string, 0, 6+len(builtinEnvRefs)+len(builtinHostRefs)+len(builtinModeRefs)+len(builtinCharRefs))
	out = append(out, "@default", "@env")
	out = append(out, builtinEnvRefs...)
	out = append(out, "@host")
	out = append(out, builtinHostRefs...)
	out = append(out, "@mode")
	out = append(out, builtinModeRefs...)
	out = append(out, "@char")
	return append(out, builtinCharRefs...)
}

// PersonaComposer 人格组合器（D144）：绑定模块规格 + 内置模块动态取值（环境事实 + 时钟）。
// Compose 每次重新展开——@env.date 取 now()，故 persona 快照（会话创建时调用）得到「创建当天」。
type PersonaComposer struct {
	spec PromptSpec
	env  RuntimeEnv
	now  func() time.Time
}

// NewPersonaComposer 组装人格组合器；now 为 nil 时用 time.Now（@env.date 取值）。
func NewPersonaComposer(spec PromptSpec, env RuntimeEnv, now func() time.Time) *PersonaComposer {
	if now == nil {
		now = time.Now
	}
	return &PersonaComposer{spec: spec, env: env, now: now}
}

// Compose 展开人格为最终 system 文本，并返回缺失的模块名（供装配根记 warning、不静默）。
// 展开 = 深度优先：组自身 Text 在前、子模块换行接续（子模块间以换行连接）；顶层引用间以空行
// 连接；**空组不出**（有 children 但子模块全部无文本 ⇒ 整组含组文本一并不输出）；整段全空 ⇒
// 回落内置默认人格。环引用按递归栈截断。
//
// 带卡时按「先算 U → 展开卡文本 → 按完整引用组装」的顺序（§5.17/§7.7/D247）。
// 不带卡时走原来那条路，输出与引入角色卡之前逐字节相同。
func (c *PersonaComposer) Compose() (string, []string) {
	text, _, missing := c.composeParts()
	return text, missing
}

// ComposeTail 展开人格里的尾注入段（PRESET 人格尾注入）：人格文本里单独一行
// `[[tail]]` 之后的内容不进 persona 首节点，而是每轮装配时作为尾部 system 注入。
// 没有任何尾段时返回空串（装配层据此不追加，请求与以前逐字节相同）。
func (c *PersonaComposer) ComposeTail() string {
	_, tail, _ := c.composeParts()
	return tail
}

// composeParts 一次展开同时产出人格首段与尾注入段（共用同一份模块树与顶层引用）。
func (c *PersonaComposer) composeParts() (text, tail string, missing []string) {
	base, tails := c.buildBaseModules()
	userRefs := c.spec.Persona
	if len(userRefs) == 0 {
		userRefs = DefaultPersonaRefs
	}
	u := ""
	if c.spec.Character != nil {
		u = c.userPersona(base)
	}
	mods := mergeModules(base, c.charModules(c.spec.Character, u))
	refs := c.effectiveRefs(userRefs)
	text, missing = composeRefs(mods, refs)
	tail = strings.TrimSpace(composeText(tails, refs))
	// [[none]]：显式空人格标记（单独一行写）。剔除标记行；有它且剔除后首段为空就不回落
	// 内置默认人格——用户借此把人格首段整个关掉（纯尾段人格也走这条）。
	explicitNone := stripNoneLines(&text)
	if strings.TrimSpace(text) == "" && tail == "" && !explicitNone {
		text = modeltext.DefaultSystem
	}
	return text, tail, missing
}

// tailMarker 人格尾注入标记：人格文本里单独一行 [[tail]]，此后到该段文本结束是尾注入段。
// 标记本身不发送给模型；不是单独一行的同名字样当普通文本。
const tailMarker = "[[tail]]"

// noneMarker 显式空人格标记（[[none]]，单独一行）：写它的人意思就是「人格首段为空」，
// 装配不回落内置默认人格。标记本身不进模型上下文。
const noneMarker = "[[none]]"

// stripNoneLines 剔除 text 里的 [[none]] 标记行，返回是否出现过标记。
func stripNoneLines(text *string) bool {
	if !strings.Contains(*text, noneMarker) {
		return false
	}
	lines := strings.Split(*text, "\n")
	kept := make([]string, 0, len(lines))
	found := false
	for _, ln := range lines {
		if strings.TrimSpace(ln) == noneMarker {
			found = true
			continue
		}
		kept = append(kept, ln)
	}
	if !found {
		return false
	}
	*text = strings.TrimSpace(strings.Join(kept, "\n"))
	return true
}

// splitTail 把一段人格文本拆成（首段, 尾段）：第一个单独成行的 [[tail]] 之后归尾段。
// 没有标记返回 (text, "")；多处标记只认第一处。
func splitTail(text string) (head, tail string) {
	if !strings.Contains(text, tailMarker) {
		return text, ""
	}
	lines := strings.Split(text, "\n")
	for i, ln := range lines {
		if strings.TrimSpace(ln) == tailMarker {
			head = strings.TrimRight(strings.Join(lines[:i], "\n"), " \t\r\n")
			tail = strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
			return head, tail
		}
	}
	return text, ""
}

// WithCharacter 复制一个绑定了角色卡投影的组合器（§5.17：人格是快照，卡只影响这一份）。
// 副本共享模块规格、环境与时钟，不改变原组合器——同一份用户配置可以开多个角色的会话。
func (c *PersonaComposer) WithCharacter(cp *CharacterPrompt) *PersonaComposer {
	clone := *c
	clone.spec.Character = cp
	return &clone
}

// userPersona 卡以外的用户人格正文 U（§5.17/D247）：按人格模块树组合、去掉 `@env` 与
// `@char.*`——U 只是用户写下的规则，运行环境与卡提示都不算在内（替换模式下 U 给
// `{{original}}` 填值）。非角色会话返回空串。
func (c *PersonaComposer) userPersona(base map[string]PromptModule) string {
	if c.spec.Character == nil {
		return ""
	}
	refs := c.spec.Persona
	if len(refs) == 0 {
		refs = DefaultPersonaRefs
	}
	return composeText(base, userOnlyRefs(refs))
}

// userOnlyRefs 算 U 用的顶层引用：去掉 @env、@host 与 @char.*（§5.17/D247）——U 只是用户写下的
// 人格正文，运行环境、宿主事实与会话提示都不算在内（替换模式下 U 要给 `{{original}}` 填值）。
func userOnlyRefs(refs []string) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		if isEnvRef(r) || isHostRef(r) || isModeRef(r) || isCharRef(r) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// isEnvRef / isHostRef / isModeRef / isCharRef 判定一个引用是否落在内置 @env / @host /
// @mode / @char 名下（含子模块）。
func isEnvRef(r string) bool  { return r == "@env" || strings.HasPrefix(r, "@env.") }
func isHostRef(r string) bool { return r == "@host" || strings.HasPrefix(r, "@host.") }
func isModeRef(r string) bool { return r == "@mode" || strings.HasPrefix(r, "@mode.") }
func isCharRef(r string) bool { return r == "@char" || strings.HasPrefix(r, "@char.") }

// effectiveRefs 组装时真正展开的顶层引用（§5.17/D247）：
//   - 不带卡：用户引用原样（空则 DefaultPersonaRefs），不追加 —— 输出与改动前逐字节相同；
//   - 默认模式：用户引用原样保留，再追加 `["@char.book","@char","@char.system"]`（去重）；
//   - 替换模式（prefer_system_prompt 且 S 非空）：用户人格引用整体让位，`@env`、`@host`
//     与 `@mode` 保留——运行环境、宿主事实与工作档位判据都不是人格，卡的提示词顶不掉它们。
func (c *PersonaComposer) effectiveRefs(userRefs []string) []string {
	cp := c.spec.Character
	if cp == nil {
		return userRefs
	}
	if replacementMode(cp) {
		return []string{"@char.system", "@char.book", "@char", "@env", "@host", "@mode"}
	}
	out := append([]string(nil), userRefs...)
	for _, r := range []string{"@char.book", "@char", "@char.system"} {
		if !containsString(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// replacementMode 是否走替换态：开关打开且卡里确有 system_prompt（S 为空则等同默认）。
func replacementMode(cp *CharacterPrompt) bool {
	return cp.PreferSystem && strings.TrimSpace(cp.System) != ""
}

// charModules 六个 `@char.*` 条件内置模块（§5.17/D247）。
//
// 每个字段是**独立叶子**而不是组头文本：`@char` 组只做容器，「空组不出」会连带吞掉组头，
// 三件全空的卡连 `You are <display>.` 都出不来（语料里确有两张）。字段为空即空模块、
// 不计缺失——与 `@env.*` 同一做法，于是 `@char.*` 可以永久留在 prompts.persona 里而不改变
// 普通会话的输出。卡文本在此做宏替换（写入会话树即终稿，与 persona 快照同规则）。
func (c *PersonaComposer) charModules(cp *CharacterPrompt, u string) map[string]PromptModule {
	mods := map[string]PromptModule{
		"@char":             {Children: []string{"@char.identity", "@char.description", "@char.personality", "@char.scenario"}},
		"@char.identity":    {},
		"@char.description": {},
		"@char.personality": {},
		"@char.scenario":    {},
		"@char.system":      {},
		"@char.book":        {},
	}
	if cp == nil {
		return mods // 非角色会话：六个模块全空、不计缺失
	}
	char := cp.Display
	user := c.spec.UserName
	date := c.now().Format("2006-01-02")
	orig := ""
	if replacementMode(cp) {
		orig = u
	}
	mods["@char.identity"] = leafModule(expandMacros(modeltext.CharIdentity(char), char, user, date, ""))
	mods["@char.description"] = leafModule(labelled(modeltext.CharLabelDescription, expandMacros(cp.Description, char, user, date, "")))
	mods["@char.personality"] = leafModule(labelled(modeltext.CharLabelPersonality, expandMacros(cp.Personality, char, user, date, "")))
	mods["@char.scenario"] = leafModule(labelled(modeltext.CharLabelScenario, expandMacros(cp.Scenario, char, user, date, "")))
	mods["@char.system"] = leafModule(expandMacros(cp.System, char, user, date, orig))
	mods["@char.book"] = leafModule(constantBookText(cp, char, user, date))
	return mods
}

// constantBookText 常驻世界书正文（§5.17/D247）：只取 constant 且 enabled 的条目，按卡内
// 顺序拼成 `## <标题>` 小节。开关关掉即返回空——那时条目仍保留在目录里，只是不进上下文。
func constantBookText(cp *CharacterPrompt, char, user, date string) string {
	if !cp.InjectBook {
		return ""
	}
	var sections []string
	for _, e := range cp.BookEntries {
		if !e.Constant || !e.Enabled {
			continue
		}
		body := strings.TrimSpace(expandMacros(e.Content, char, user, date, ""))
		if body == "" {
			continue
		}
		if title := strings.TrimSpace(expandMacros(e.Comment, char, user, date, "")); title != "" {
			sections = append(sections, modeltext.CharBookSection(title, body))
		} else {
			sections = append(sections, body)
		}
	}
	return strings.Join(sections, "\n\n")
}

// labelled 给卡的一个字段加一行标签（`Description:` 这类），空正文返回空串（模块不出）。
func labelled(label, body string) string {
	b := strings.TrimSpace(body)
	if b == "" {
		return ""
	}
	return label + ":\n" + b
}

// leafModule 叶子模块（仅文本）。
func leafModule(text string) PromptModule { return PromptModule{Text: text} }

// mergeModules 合并两份模块表（后者覆盖前者同名——内置由调用处先放，卡模块在其后）。
func mergeModules(a, b map[string]PromptModule) map[string]PromptModule {
	out := make(map[string]PromptModule, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// containsString 引用去重（追加卡模块时用）。
func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// composeRefs 按顶层引用展开并连接（空引用跳过、缺失名登记）；调用方负责整段为空时的回落。
func composeRefs(mods map[string]PromptModule, refs []string) (string, []string) {
	var missing []string
	parts := make([]string, 0, len(refs))
	for _, ref := range refs {
		if t := expandModule(ref, mods, &missing, map[string]bool{}); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n"), missing
}

// composeText 展开并连接，丢弃缺失名单（算 U 用：缺失已由完整组装那次登记，不重复报）。
func composeText(mods map[string]PromptModule, refs []string) string {
	text, _ := composeRefs(mods, refs)
	return text
}

// baseModules 合并内置模块与用户模块（用户模块名以 `@` 开头的被忽略——保留给内置）。
// 卡模块不在这里（要等 U 算完），由 charModules 另行合并。
func (c *PersonaComposer) baseModules() map[string]PromptModule {
	mods, _ := c.buildBaseModules()
	return mods
}

// buildBaseModules 合并内置模块与用户模块（用户模块名以 `@` 开头的被忽略——保留给内置），
// 同时产出尾注入段模块表（结构同构，只留 `[[tail]]` 之后的部分）。
func (c *PersonaComposer) buildBaseModules() (mods, tails map[string]PromptModule) {
	tails = map[string]PromptModule{}
	defHead, defTail := splitTail(c.expandPromptText(defaultPersonaText(c.spec.Legacy)))
	mods = map[string]PromptModule{
		"@default": {Text: defHead},
		"@env":     {Text: modeltext.EnvHeading, Children: builtinEnvRefs},
		"@host":    {Text: modeltext.HostHeading, Children: builtinHostRefs},
		"@mode":    {Text: modeltext.ModePreamble, Children: builtinModeRefs},
	}
	if defTail != "" {
		tails["@default"] = PromptModule{Text: defTail}
	}
	// 内置预设模块（PRESET）：@preset.<slug>，正文自带 [[tail]] 尾段。
	for _, bp := range BuiltinPresets {
		h, t := splitTail(bp.Text)
		name := BuiltinPresetModule(bp.Name)
		mods[name] = PromptModule{Text: h}
		if t != "" {
			tails[name] = PromptModule{Text: t}
		}
	}
	// inline 形态：子模块不挂，组里只剩共同前言（当前档的正文由尾部注入承担）；
	// off 形态：整组按空处理（前言、子模块正文都不出），引用 @mode 也不算「缺失」。
	// 子模块本身照样登记为空模块，引用了也不算「缺失」。
	switch c.spec.ModeForm {
	case modeFormInline:
		mods["@mode"] = PromptModule{Text: modeltext.ModePreamble}
	case modeFormOff:
		mods["@mode"] = PromptModule{}
	}
	for _, name := range builtinModeRefs {
		mods[name] = PromptModule{}
	}
	if c.spec.ModeForm != modeFormInline && c.spec.ModeForm != modeFormOff {
		mods["@mode.a"] = PromptModule{Text: modeltext.ModeTierText(modeStrict)}
		mods["@mode.b"] = PromptModule{Text: modeltext.ModeTierText(modeStandard)}
		mods["@mode.c"] = PromptModule{Text: modeltext.ModeTierText(modeProactive)}
	}
	for name, text := range envLines(c.env) {
		mods[name] = PromptModule{Text: text}
	}
	// 缺席的 @env.* 显式置空（空字段不出行，但不是"缺失引用"——不算 missing）。
	for _, name := range builtinEnvRefs {
		if _, ok := mods[name]; !ok {
			mods[name] = PromptModule{}
		}
	}
	mods["@env.date"] = PromptModule{Text: modeltext.EnvDate(c.now().Format("2006-01-02"))}
	// @host 同规则：没有值的子模块置空，整组没有一行时整组不出。
	for name, text := range hostLines(c.spec.Host) {
		mods[name] = PromptModule{Text: text}
	}
	for _, name := range builtinHostRefs {
		if _, ok := mods[name]; !ok {
			mods[name] = PromptModule{}
		}
	}
	for name, m := range c.spec.Modules {
		if strings.HasPrefix(name, reservedModulePrefix) {
			continue
		}
		h, t := splitTail(c.expandPromptText(m.Text))
		mods[name] = PromptModule{Text: h, Children: m.Children}
		tails[name] = PromptModule{Text: t, Children: m.Children}
	}
	return mods, tails
}

// expandPromptText 对用户写下的提示词模块正文做宏替换（§7.7/D252）：`@default`（system_prompt）
// 与自定义模块都过一遍，使 `{{user}}` / `{{date}}` 在**非角色会话**里也生效
// （角色卡文本由 charModules 另行展开，共用同一个替换器）。`{{char}}` 只在会话
// 绑定了角色时才有值，否则原样保留；`{{original}}` 不属于这里（只在卡的 system 与尾部展开）。
func (c *PersonaComposer) expandPromptText(text string) string {
	if text == "" {
		return text
	}
	char := ""
	if c.spec.Character != nil {
		char = c.spec.Character.Display
	}
	return expandMacros(text, char, c.spec.UserName, c.now().Format("2006-01-02"), "")
}

// defaultPersonaText @default 正文 = system_prompt 或内置默认（D20/D37 兼容）。
func defaultPersonaText(legacy string) string {
	if s := strings.TrimSpace(legacy); s != "" {
		return s
	}
	return modeltext.DefaultSystem
}

// envLines 环境信息内置模块取值（D37 规则）：字段为空不出行（空值不回传）。
func envLines(env RuntimeEnv) map[string]string {
	lines := map[string]string{}
	if env.Platform != "" {
		lines["@env.platform"] = modeltext.EnvPlatform(env.Platform)
	}
	// 界面形态由 `@host.surface` 报（那是「这条构建怎么显示」），这里只剩终端能力：同一份
	// ui.kind 写两处必然漂移，而 gui 下也没有终端可报。TERM 为空即不出行。
	if env.TERM != "" {
		lines["@env.terminal"] = modeltext.EnvTerminal(env.TERM)
	}
	// 沙盒提示必须是绝对路径——不能建议一个会被同一规则再拒的相对路径（139d585）。
	if filepath.IsAbs(env.SandboxDir) {
		lines["@env.sandbox"] = modeltext.EnvSandbox(env.SandboxDir)
	}
	// @env.timeout 保留参数的规则（D38/D171）：`job_run` 的 `timeout_sec` 是任务时限、
	// 自有语义，不参与保留参数（runner 按 schema 判定），所以这里不能写成"任何工具"。
	if env.ToolTimeoutSec > 0 {
		lines["@env.timeout"] = modeltext.EnvTimeout(env.ToolTimeoutSec, port.MaxCallTimeoutSec)
	}
	return lines
}

// expandModule 递归展开一个模块引用：组自身文本 + 子模块文本（换行接续）。
// 缺失名记入 missing 并返回空串；seen 为递归栈（截断环引用）。
func expandModule(name string, mods map[string]PromptModule, missing *[]string, seen map[string]bool) string {
	node, ok := mods[name]
	if !ok {
		*missing = append(*missing, name)
		return ""
	}
	if seen[name] {
		return "" // 环引用：截断
	}
	seen[name] = true
	defer delete(seen, name)

	var parts []string
	if s := strings.TrimSpace(node.Text); s != "" {
		parts = append(parts, s)
	}
	if len(node.Children) > 0 {
		childTexts := make([]string, 0, len(node.Children))
		for _, child := range node.Children {
			if t := expandModule(child, mods, missing, seen); t != "" {
				childTexts = append(childTexts, t)
			}
		}
		if len(childTexts) == 0 {
			return "" // 空组：整组（含组文本）不出
		}
		parts = append(parts, strings.Join(childTexts, "\n"))
	}
	return strings.Join(parts, "\n")
}

// waterline 计算装配水位（D21/D20）：persona = path[1] 的 system 节点；
// 摘要 = 其后最后一个 system 节点。返回 (personaIdx, watermarkIdx)，-1 表示无。
func waterline(path []conversation.Message) (personaIdx, watermarkIdx int) {
	personaIdx = -1
	if len(path) > 1 && path[1].Role == conversation.RoleSystem {
		personaIdx = 1
	}
	for i := len(path) - 1; i > personaIdx; i-- {
		if path[i].Role == conversation.RoleSystem {
			return personaIdx, i
		}
	}
	return personaIdx, -1
}

// assembleOpts 装配规则（§7.1）：附件库、思考回传（D42）、视觉能力（D169）。
//
// 三件事都只影响「怎么投影」，不影响树本身，收进一个结构体是为了让调用方
// 显式回答这三件事——散成多个布尔参数时，新加一个能力位很容易在某个调用点漏掉。
type assembleOpts struct {
	blobs        port.AttachmentStore
	echoThinking bool
	// vision = 当前模型接受图片输入。false 时图片一律降级为文字占位并写明原因，
	// 而不是把图片块发给一个不收图片的端点（那是一次没有出路的 400）。
	vision bool
	// files = 整条降级链都认 `files` 服务端能力（D315）。false 时 doc 分片一律照旧拍平
	// 提取文本——引用块发给不认的端点同样是白白一次 400。
	files bool
	// clockTree = 时间感知 tree 档（D317）：历史 user 消息末尾拼各自 CreatedAt
	// （装配期投影，不落节点——修订换新、克隆留旧）。
	clockTree bool
}

// assembledMessage 装配产物里的一条消息，外加这条消息来自哪一类内容（/context 用，§7.1）。
//
// 标签与消息在生产处一一对应地记下来，而不是事后按角色反推：一条 system 在这条路上
// 可能是人格、压缩摘要或宿主注入，角色本身分不出这三种，反推只能靠位置猜。
type assembledMessage struct {
	Msg    port.PromptMessage
	Label  string // 类别 token（contextLabel*），由展示层翻译
	Detail string // 类别的补充信息（注入来源、调用 ID 等；空 = 无）
}

// 装配标签（/context 的类别）：只在这一层产出，展示层只管翻译。
const (
	labelPersona    = "persona"
	labelSummary    = "summary"
	labelUser       = "user"
	labelAssistant  = "assistant"
	labelTool       = "tool"
	labelToolImage  = "tool_image"
	labelInjectHost = "inject_host"
	labelInjectExt  = "inject_external"
	// 首条 system 里由装配期追加的几段（不在树里、每轮重算）。
	labelLore   = "lore"
	labelMemory = "memory"
	labelNote   = "note"
	labelTail   = "tail"
	labelClock  = "clock" // D317：时间感知戳（尾部 system）
	labelMode   = "mode"  // MODE-1：工作档位行（尾部 system）
	// labelUnattended 无人值守说明（尾部 system）：会话态事实，不是权限档；同 mode
	// 一样只追加在所有缓存前缀之后，不进前缀稳定性口径。
	labelUnattended = "unattended"
	// labelPersonaTail 人格尾注入段（PRESET）：[[tail]] 展开稿（尾部 system）。
	labelPersonaTail = "persona_tail"
	// labelDeferred 折叠工具的隐藏目录（TSC-4，尾部 system）：它随激活集合变化，与
	// clock / mode 一样不进前缀稳定性口径。
	labelDeferred = "deferred"
	// labelTruncated 截断交代（`context.manage` 截断档）：附在首条 system 末尾，说明
	// 前面有消息被宿主丢掉。与 note 同位置，但只在真裁过时出现。
	labelTruncated = "truncated"
)

// partsTextEmpty 分片里没有任何非空白文本。
func partsTextEmpty(parts []port.PromptPart) bool {
	for _, p := range parts {
		if p.Kind == port.PromptText && strings.TrimSpace(p.Text) != "" {
			return false
		}
		if p.Kind != port.PromptText {
			return false
		}
	}
	return true
}

// assemblePath 把 Path() 装配为模型消息序列（§7.1，含 D21 水位裁剪）：
// persona（path[1] 的 system 节点）恒回传；最新压缩摘要之上的历史（persona 之外）一律不回传；
// Root 空节点不进上下文。
func assemblePath(ctx context.Context, path []conversation.Message, opt assembleOpts) ([]port.PromptMessage, error) {
	labeled, err := assemblePathLabeled(ctx, path, opt)
	if err != nil {
		return nil, err
	}
	out := make([]port.PromptMessage, len(labeled))
	for i, m := range labeled {
		out[i] = m.Msg
	}
	return out, nil
}

// assemblePathLabeled 与 assemblePath 同一套序列，多带每条的类别标签。
func assemblePathLabeled(ctx context.Context, path []conversation.Message, opt assembleOpts) ([]assembledMessage, error) {
	personaIdx, watermarkIdx := waterline(path)
	start := 1 // 起点恒 ≥ 1：Root 不进上下文
	if watermarkIdx >= 0 {
		start = watermarkIdx
	}

	// 进入上下文的节点序列（水位之上）。工具分片的调用与结果同片（D95），
	// 不存在"结果在位/失联"之分，无需跨节点配对集合。

	// 遍历序列：有水位时先单独补发 persona（persona 不在 [start:] 内，恒回传，D20/D21）。
	seq := make([]int, 0, len(path))
	if watermarkIdx >= 0 && personaIdx == 1 {
		seq = append(seq, personaIdx)
	}
	for i := start; i < len(path); i++ {
		seq = append(seq, i)
	}

	var out []assembledMessage
	for _, i := range seq {
		m := path[i]
		switch m.Role {
		case conversation.RoleRoot:
			continue // Root 空节点不进上下文（D19）
		case conversation.RoleSystem:
			// 系统节点（persona / 压缩摘要）映射为 system 角色（D20/D21）。
			parts, err := assembleParts(ctx, m.Content, opt)
			if err != nil {
				return nil, err
			}
			// 纯尾段人格：前半为空（用户把人格首段关掉了）连一条空 system 都不发。
			if i == personaIdx && watermarkIdx != 1 && partsTextEmpty(parts) {
				continue
			}
			label := labelPersona
			// 摘要是模型写的、且吸收了其上的不可信内容，进去时标成"上下文"（D170）：
			// 否则等于把命令输出/文件内容经摘要洗成系统设定。persona 不套这句。
			if i == watermarkIdx {
				parts = append([]port.PromptPart{{Kind: port.PromptText, Text: modeltext.SummaryPrefix}}, parts...)
				label = labelSummary
			}
			out = append(out, assembledMessage{
				Msg:   port.PromptMessage{Role: port.PromptSystem, Content: parts},
				Label: label,
			})
		case conversation.RoleInject:
			// 注入节点按**显式信任位**投影（D170）：宿主事实 → system（用户动作仍取 user）；
			// 其余（工具/插件/未知/未声明）→ user + 数据围栏（§9 规则，防伪装成用户指令）。
			pm, err := projectInjection(ctx, m, opt)
			if err != nil {
				return nil, err
			}
			if pm == nil {
				continue
			}
			label := labelInjectExt
			if m.Trust == conversation.TrustHost {
				label = labelInjectHost
			}
			out = append(out, assembledMessage{Msg: *pm, Label: label, Detail: injectDetail(m.Source)})
		case conversation.RoleAssistant:
			// D95 Turn 粒度：一个节点可含多段"思考/正文 + 工具分片"交错——按 tool 边界
			// 切段投影（调用与结果同片恒成对；Result=nil 的分片不声明也不应答）。
			// INJECT：PartInject 先 flush 当前段，再作为独立注入消息紧跟其后投影。
			msgs, err := assembleAssistantNode(ctx, m, opt)
			if err != nil {
				return nil, err
			}
			out = append(out, msgs...)
		case conversation.RoleUser:
			if len(m.Content) == 0 {
				continue
			}
			parts, err := assembleParts(ctx, m.Content, opt)
			if err != nil {
				return nil, err
			}
			// 时间感知 tree 档（D317）：user 消息末尾拼该节点的时刻（装配期投影，不落
			// 节点）。零值时间（未提交的合成消息）不拼。
			if opt.clockTree && !m.CreatedAt.IsZero() && len(parts) > 0 {
				if lp := parts[len(parts)-1]; lp.Kind == port.PromptText {
					parts[len(parts)-1].Text += userClockSuffix(m.CreatedAt)
				}
			}
			out = append(out, assembledMessage{
				Msg:   port.PromptMessage{Role: port.PromptUser, Content: parts},
				Label: labelUser,
			})
		default:
			// 未知角色：不入上下文（前向兼容；非法角色本就进不了树）。
			continue
		}
	}
	return out, nil
}

// assistantLabel 给一个 assistant 节点投影出的消息定标签：同一节点按工具分片切段后，
// 正文分段仍是 assistant，工具应答是 tool，工具产图那条 user 是 tool_image。
func assistantLabel(pm port.PromptMessage) string {
	switch pm.Role {
	case port.PromptTool:
		return labelTool
	case port.PromptUser:
		return labelToolImage
	default:
		return labelAssistant
	}
}

// injectDetail 注入来源的展示补充：只带前缀（`job:` / `tool:` 之后的 id 属于实现细节，
// 在这张表里没有增量信息）。
func injectDetail(source string) string {
	if i := strings.IndexByte(source, ':'); i > 0 {
		return source[:i]
	}
	return source
}

// 注入内容的数据围栏（D150/§9）：不可信上下文一律被这对标签包住，并前置一句英文
// 说明，防止工具/MCP 注入的内容伪装成用户指令。常量在 model_text.go（D36 集中处）。

// projectInjection 把一条 inject 节点投影为模型消息（D150/D170，投影表只在本处）：
//   - 可信（`conversation.TrustHost`）= 宿主事实 → system；来源是用户自己的动作时仍取
//     user 角色（换成 system 会让模型把用户原话当成系统设定）。两种情况都不套围栏；
//   - 外部（`conversation.TrustExternal`，零值）→ user + 数据围栏 + 前置说明句。
//
// **判定只看 `m.Trust`，不看 `Source` 前缀**：前缀是生产者自报的字符串（MCP 工具名、
// 插件名都进这条路径），拿前缀当信任依据等于把"谁能造前缀"变成"谁能写宿主指令"。
// 前缀仍用于展示与审计。
//
// 空内容返回 nil（不占一条消息，与 user/system 空节点同规则）。
func projectInjection(ctx context.Context, m conversation.Message, opt assembleOpts) (*port.PromptMessage, error) {
	return projectInjectContent(ctx, m.Source, m.Trust, m.Content, opt)
}

// projectInjectContent 是轮外注入节点与轮内 PartInject 共用的投影函数（INJECT）：
// 信任/围栏规则只有这一份，二者不会各写一套。
func projectInjectContent(ctx context.Context, source string, trust conversation.InjectTrust, content []conversation.Part, opt assembleOpts) (*port.PromptMessage, error) {
	if len(content) == 0 {
		return nil, nil
	}
	parts, err := assembleParts(ctx, content, opt)
	if err != nil {
		return nil, err
	}
	if trust == conversation.TrustHost {
		// 用户自己的动作仍是 user 角色：换成 system 会让模型把用户的原话当成
		// 系统设定，回答语气与优先级都会跑偏。
		role := port.PromptSystem
		if source == "user" || strings.HasPrefix(source, "user:") {
			role = port.PromptUser
		}
		return &port.PromptMessage{Role: role, Content: parts}, nil
	}
	// 围栏正文同样中和闭合标签（D170 规则二）：否则外部内容可以提前收尾，
	// 把后文伪装成围栏之外的用户/宿主说明。
	fenced := make([]port.PromptPart, 0, len(parts)+2)
	fenced = append(fenced, port.PromptPart{Kind: port.PromptText, Text: modeltext.InjectFenceNote})
	fenced = append(fenced, port.PromptPart{
		Kind: port.PromptText,
		Text: modeltext.InjectFenceOpen(modeltext.EscapeFenceAttr(source)),
	})
	for _, p := range parts {
		if p.Kind == port.PromptText {
			p.Text = modeltext.NeutralizeFence(p.Text)
		}
		fenced = append(fenced, p)
	}
	fenced = append(fenced, port.PromptPart{Kind: port.PromptText, Text: modeltext.InjectFenceClose})
	return &port.PromptMessage{Role: port.PromptUser, Content: fenced}, nil
}

// assembleAssistantNode 把一个 assistant 节点按工具分片边界切段投影（D95 Turn 粒度）：
// 段 = 连续的思考/正文分片 + 其后的工具分片；「tool 之后再来的 thinking/text」开启新段。
// 每段产出 1 条 assistant 消息（Reasoning=段内思考拼接、Content=段内正文、
// ToolCalls=段内 Result≠nil 的调用）+ N 条 tool 应答消息——与 OpenAI 协议的
// assistant(tool_calls)→tool 应答交错要求一致。全空段不发（如仅 nil 结果分片的轮）。
//
// 工具产图（D169）投影的 user 消息必须排在**全部** tool 应答之后：协议要求
// assistant(tool_calls) 后面紧跟每一条调用对应的 tool 应答，中间夹一条 user 会让
// 「两图两调用」的轮次被判成 insufficient tool messages（各自紧随其后只在前一调用
// 带图、后一调用不带图时碰巧成立）。
//
// INJECT：遇 PartInject 先 flush 已积攒的正文/工具段，再把注入作为独立消息紧跟其后
// 投影（与 RoleInject 共用 projectInjectContent）；注入之后的内容开启新 assistant 段。
func assembleAssistantNode(ctx context.Context, m conversation.Message, opt assembleOpts) ([]assembledMessage, error) {
	var out []assembledMessage
	var d assistantDraft
	flush := func() { d.flush(&out) }
	for _, p := range m.Content {
		switch p.Kind {
		case conversation.PartThinking:
			if opt.echoThinking { // 关（显式 false）= 丢弃，不回传（D42）
				if len(d.calls) > 0 || len(d.replies) > 0 || len(d.images) > 0 {
					flush() // tool 之后再来的思考：开启新段
				}
				d.reasoning = append(d.reasoning, p.Text)
				if p.Signature != "" {
					d.thinkSig = p.Signature // D175：段内后到的签名覆盖先到的（一轮一签）
				}
			}
		case conversation.PartText, conversation.PartImage, conversation.PartAudio, conversation.PartDoc:
			if len(d.calls) > 0 || len(d.replies) > 0 || len(d.images) > 0 {
				flush() // tool 之后再来的正文：开启新段
			}
			pp, err := assembleParts(ctx, []conversation.Part{p}, opt)
			if err != nil {
				return nil, err
			}
			d.content = append(d.content, pp...)
		case conversation.PartServer:
			// 服务端工具块（D310）：不是正文，不进 Content；只把整块原文交给适配器。
			if p.Server != nil && len(p.Server.Raw) > 0 {
				d.servers = append(d.servers, p.Server.Raw)
			}
		case conversation.PartInject:
			flush() // 注入独占独立消息：先落已积攒的 assistant/tool 段
			am, err := projectInjectPart(ctx, p, opt)
			if err != nil {
				return nil, err
			}
			if am != nil {
				out = append(out, *am)
			}
		case conversation.PartTool:
			if p.Tool == nil || p.Tool.Result == nil {
				continue // 未执行/被取消：不声明也不应答（API 不接受无应答的 tool_calls）
			}
			d.calls = append(d.calls, tool.Call{
				ID:   tool.CallID(p.Tool.CallID),
				Name: p.Tool.Name,
				Args: p.Tool.Args,
			})
			d.replies = append(d.replies, port.PromptMessage{
				Role:    port.PromptTool,
				CallID:  p.Tool.CallID,
				Content: []port.PromptPart{{Kind: port.PromptText, Text: toolResultText(p.Tool.Result)}},
			})
			// 工具产出的图片（D169）：tool 应答之后另起一条 user 消息承载图片块，
			// 因为 OpenAI 兼容端点不接受 tool 角色带图片。先攒着，段末排在全部
			// tool 应答之后发（见函数头注释）。
			img, err := toolImageMessage(ctx, p.Tool.Name, p.Tool.Result.Images, opt)
			if err != nil {
				return nil, err
			}
			if img != nil {
				d.images = append(d.images, *img)
			}
		}
	}
	flush()
	return out, nil
}

// assistantDraft 是 assembleAssistantNode 正在拼装的一段 assistant 内容；
// flush 把已积攒的段与 tool 应答、工具产图按协议顺序落进 out，并清空草稿。
type assistantDraft struct {
	reasoning []string
	thinkSig  string
	content   []port.PromptPart
	calls     []tool.Call
	replies   []port.PromptMessage // tool 应答（紧跟 assistant 的全部调用）
	images    []port.PromptMessage // 工具产图（全部应答之后）
	servers   []json.RawMessage    // 服务端工具块（D310）：整块原样回传
}

func (d *assistantDraft) flush(out *[]assembledMessage) {
	if len(d.content) == 0 && len(d.reasoning) == 0 && len(d.calls) == 0 && d.thinkSig == "" && len(d.servers) == 0 {
		*d = assistantDraft{}
		return
	}
	pm := port.PromptMessage{
		Role:               port.PromptAssistant,
		Content:            d.content,
		Reasoning:          strings.Join(d.reasoning, "\n\n"),
		ReasoningSignature: d.thinkSig,
		ToolCalls:          d.calls,
		ServerBlocks:       d.servers,
	}
	*out = append(*out, assembledMessage{Msg: pm, Label: assistantLabel(pm)})
	for _, r := range d.replies {
		*out = append(*out, assembledMessage{Msg: r, Label: assistantLabel(r)})
	}
	if len(d.images) > 0 {
		// 多张工具图合成一条 user 消息：连续 user 消息虽然多数端点接受，但
		// 一条消息里「说明句 + 图片」成组更不容易被端点的多模态校验挑刺。
		var parts []port.PromptPart
		for _, im := range d.images {
			parts = append(parts, im.Content...)
		}
		im := port.PromptMessage{Role: port.PromptUser, Content: parts}
		*out = append(*out, assembledMessage{Msg: im, Label: assistantLabel(im)})
	}
	*d = assistantDraft{}
}

// projectInjectPart 把 assistant 节点里的单个 PartInject 投影为一条独立消息
// （与 RoleInject 共用 projectInjectContent）；空载荷或空投影返回 nil。
func projectInjectPart(ctx context.Context, p conversation.Part, opt assembleOpts) (*assembledMessage, error) {
	if p.Inject == nil {
		return nil, nil
	}
	pm, err := projectInjectContent(ctx, p.Inject.Source, p.Inject.Trust, p.Inject.Parts, opt)
	if err != nil || pm == nil {
		return nil, err
	}
	label := labelInjectExt
	if p.Inject.Trust == conversation.TrustHost {
		label = labelInjectHost
	}
	return &assembledMessage{Msg: *pm, Label: label, Detail: injectDetail(p.Inject.Source)}, nil
}

// toolImageMessage 把工具结果里的图片引用投影为一条 user 消息（D169）。
//
// 为什么是 user 而不是 tool：OpenAI 兼容端点的 tool 角色只收文本，图片块挂在
// tool 应答上会被拒。位置在**这一段全部 tool 应答之后**（D169 修订）：协议要求
// assistant(tool_calls) 后紧跟每条调用的 tool 应答，图片只能排在应答之后——放在
// 每条应答的紧后方时，一轮里两个带图调用会让第二条应答落在 user 之后而被拒。
// 同段多图时靠首行「Image returned by the X call:」把图片与调用对上。
// 视觉得不到时同样投影为文字占位并写明原因：静默丢掉图片，模型会以为工具没产出。
func toolImageMessage(ctx context.Context, toolName string, refs []tool.ImageRef, opt assembleOpts) (*port.PromptMessage, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	parts := make([]port.PromptPart, 0, len(refs)+1)
	parts = append(parts, port.PromptPart{Kind: port.PromptText, Text: modeltext.ToolImageNote(toolName)})
	for _, ref := range refs {
		if !opt.vision {
			parts = append(parts, port.PromptPart{Kind: port.PromptText, Text: modeltext.ImageUnsupported(ref.Name)})
			continue
		}
		if opt.blobs == nil {
			parts = append(parts, port.PromptPart{Kind: port.PromptText, Text: modeltext.ImageOmitted(ref.Name)})
			continue
		}
		rc, err := opt.blobs.Get(ctx, conversation.BlobRef{Hash: ref.Hash, MIME: ref.MIME, Name: ref.Name, Size: ref.Size})
		if err != nil {
			return nil, fmt.Errorf("read image %s: %w", ref.Name, err)
		}
		data, rerr := io.ReadAll(rc)
		_ = rc.Close()
		if rerr != nil {
			return nil, fmt.Errorf("read image %s: %w", ref.Name, rerr)
		}
		parts = append(parts, port.PromptPart{Kind: port.PromptImage, MIME: ref.MIME, Data: data})
	}
	return &port.PromptMessage{Role: port.PromptUser, Content: parts}, nil
}

// assembleParts 把领域分片装配为提示词分片：
// audio 取转写文本、doc 取提取文本（D10）、image 经 AttachmentStore 内联字节（§4.2）；
// thinking 不进 Content——由 assemblePath 经 PromptMessage.Reasoning 独立回传（D42）。
func assembleParts(ctx context.Context, parts []conversation.Part, opt assembleOpts) ([]port.PromptPart, error) {
	out := make([]port.PromptPart, 0, len(parts))
	for _, p := range parts {
		switch p.Kind {
		case conversation.PartText:
			out = append(out, port.PromptPart{Kind: port.PromptText, Text: p.Text})
		case conversation.PartAudio:
			// 模型只见文本，音频留附件库回放（§4.2）。
			if p.Transcript != "" {
				out = append(out, port.PromptPart{Kind: port.PromptText, Text: p.Transcript})
			}
		case conversation.PartDoc:
			// 文档正文在入库时已提取并截断存进节点，装配时直接取这段文本（D10）。
			// 分片带了 file_id 且能力位生效 → 发引用块（D315）；不生效照旧拍平——
			// 「能力关 = 请求体与从前逐字节相同」是验收线，Text 永远是回落的事实来源。
			if p.FileID != "" && opt.files {
				// Text 照带：openai-chat 只发引用块，其余协议（不认 file 分片）回落发文本——
				// 两边各取所需，装配层不按协议分支。
				out = append(out, port.PromptPart{Kind: port.PromptFile, FileID: p.FileID, Text: p.Text})
				continue
			}
			if p.Text != "" {
				out = append(out, port.PromptPart{Kind: port.PromptText, Text: p.Text})
			}
		case conversation.PartImage:
			if p.Ref == nil {
				continue
			}
			if !opt.vision {
				out = append(out, port.PromptPart{Kind: port.PromptText, Text: modeltext.ImageUnsupported(p.Ref.Name)})
				continue
			}
			if opt.blobs == nil {
				out = append(out, port.PromptPart{Kind: port.PromptText, Text: modeltext.ImageOmitted(p.Ref.Name)})
				continue
			}
			rc, err := opt.blobs.Get(ctx, *p.Ref)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", i18n.Tf("prompt.err_read_attachment", "name", p.Ref.Name), err)
			}
			data, rerr := io.ReadAll(rc)
			_ = rc.Close()
			if rerr != nil {
				return nil, fmt.Errorf("read attachment %s: %w", p.Ref.Name, rerr)
			}
			out = append(out, port.PromptPart{Kind: port.PromptImage, MIME: p.Ref.MIME, Data: data})
		case conversation.PartThinking:
			// 思考走 PromptMessage.Reasoning（D42），不与正文混装。
			continue
		case conversation.PartTool:
			// 工具分片不进正文（D95）：调用经 PromptMessage.ToolCalls、结果经 tool 应答消息。
			continue
		default:
			// 未知分片种类：忽略（前向兼容）。
		}
	}
	return out, nil
}

// thinkingText 提取思考分片文本（D42）：流内分片已合并为至多一段，取首个非空；
// 无思考返回空串（展示侧的同名助手在 uitui/repl 各自实现，出口剥控制序列）。
func thinkingText(parts []conversation.Part) string {
	for _, p := range parts {
		if p.Kind == conversation.PartThinking && strings.TrimSpace(p.Text) != "" {
			return p.Text
		}
	}
	return ""
}

// toolResultText 工具结果的提示词文本。
// Output/Err 均为不可信数据，只作文本回填给模型、不执行（§9）。
// 正文进模型上下文，按硬规则用英文（D36）；模型是唯一读者。
func toolResultText(res *tool.Result) string {
	if res == nil {
		return modeltext.ToolNoOutput
	}
	text := strings.TrimSpace(res.Output)
	if res.OK {
		if text == "" {
			return modeltext.ToolNoOutput
		}
		return text
	}
	e := res.Err
	if e == "" {
		e = modeltext.ToolFailedNoReason
	}
	out := modeltext.ToolFailedPrefix + e
	if text != "" {
		out += "\n" + text
	}
	return out
}
