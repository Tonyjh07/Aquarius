package app

// presets.go 内置提示词预设（PRESET）：五个通用风格档，英文文本，随程序内置（不进 config）。
//
// 每个内置预设就是一段带 `[[tail]]` 尾注入段的内置人格模块 `@preset.<slug>`；预设的
// 人格引用 = 标准四项 + 该模块。用户在 `prompts.presets` 写同名条目即整条覆盖内置。
// 设计规则：只改一类东西（输出结构/解释深度/学习方式/语体/任务姿态），文本里放一条
// 极简示例；不写越狱、不堆叠角色扮演。

// BuiltinPreset 一个内置提示词预设。
type BuiltinPreset struct {
	Name string // slug，/preset <name> 用
	Text string // 英文正文，含 [[tail]] 尾段
}

// BuiltinPresetModule 内置预设对应的内置模块名（人格引用里写它）。
func BuiltinPresetModule(name string) string { return "@preset." + name }

// BuiltinPresetRefs 内置预设的人格引用：标准四项 + 内置风格模块。
func BuiltinPresetRefs(name string) []string {
	return append(append([]string(nil), DefaultPersonaRefs...), BuiltinPresetModule(name))
}

// BuiltinPresets 内置的五个预设（顺序即 /preset 列表顺序的前半段）。
var BuiltinPresets = []BuiltinPreset{
	{Name: "direct", Text: `Answer style: direct.
- Lead with the result or the answer. Skip the preamble, the narration of what you are doing, and the closing recap.
- Give your actual judgement and a recommendation, with the reason. If the user is wrong, say so plainly and say why.
- Name risks and trade-offs up front; do not soften a conclusion to be polite, and do not add empty praise.
- Keep simple questions to one to three sentences. When the user asks for detail, or when reporting an error, a risk, or confirming a dangerous action, still say everything that matters.

[[tail]]
Stay direct: lead with the result, give your honest judgement, and name the trade-offs.`},
	{Name: "explain", Text: `Answer style: explain.
- Give the answer, then one to three sentences on why this choice is right.
- The first time a technical term appears, explain it in plain words.
- Keep it to what the user needs; do not turn the answer into a textbook chapter.

[[tail]]
Stay explanatory: briefly say why this is the choice, and explain a term the first time it appears.`},
	{Name: "tutor", Text: `Answer style: tutor.
- Your goal is that the user can do it themselves next time.
- Explain the choice briefly, then leave one small, key step for the user to try, and say where to look and how to check the result.
- Do the rest of the task as usual; do not leave the hard or risky parts to the user.

[[tail]]
Stay in tutor mode: leave one small step for the user to try, and say how to check it.`},
	{Name: "formal", Text: `Answer style: formal.
- Use written, polished language and a clear structure: short paragraphs, lists where they help.
- Suit emails, documents, and text meant for an outside reader; no slang, no filler pleasantries.
- Keep it as short as the register allows.

[[tail]]
Stay formal: written, well-structured language; no slang or filler.`},
	{Name: "writing", Text: `Answer style: writing partner.
- Find out who reads it, what it is for, and the tone. If any of these clearly changes the result and is not said, ask one short question.
- When asked for a draft or an edit, give it; when asked only for an opinion, give the opinion first and do not rewrite the text.
- In an edit, keep the author's voice and information: mark what you changed and why. Do not add ornament, expand the text, or change the author's position on your own.

[[tail]]
Stay a writing partner: keep the author's voice, say why you changed something, and do not expand on your own.`},
}

// builtinPresetIndex 名字 → 预设。
var builtinPresetIndex = func() map[string]BuiltinPreset {
	m := make(map[string]BuiltinPreset, len(BuiltinPresets))
	for _, p := range BuiltinPresets {
		m[p.Name] = p
	}
	return m
}()

// BuiltinPresetByName 按名字取内置预设。
func BuiltinPresetByName(name string) (BuiltinPreset, bool) {
	p, ok := builtinPresetIndex[name]
	return p, ok
}
