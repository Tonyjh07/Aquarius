package app

// mode.go 工作档位（MODE-1）：回答「这次要你做多深」，与 `@host` 的「这条构建能做什么」
// 正交互补。三档判据常驻人格（`@mode`），**当前档位不进树**——装配期在尾部追加一条
// `Work mode = X.`，每轮重算（同 D317 的 clockStamp）。档位是控制旋钮不是对话内容：
// 进树就会跟着压缩、回滚、分支、编辑一起变，回滚一次分支顺手改了工作档位不是用户要的。
//
// 缓存形状是硬约束：判据常驻在 system 前缀里、切档不重写；变化的只有末尾那行，追加在
// 所有缓存前缀之后，十几 token 不足一个缓存块，本来就不被缓存。反过来「把当前档写进
// 人格、切档时改它」会让整段前缀按未命中重算，二选一时已排除（见 plan MODE-1）。

import (
	"context"
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 三档的代号（`/mode a|b|c` 的取值词表）。
const (
	modeStrict    = "A"
	modeStandard  = "B"
	modeProactive = "C"
)

// 判据的两种落位（`prompts.mode_form`）：resident = 三份判据常驻人格、尾部只放一行指针；
// inline = 人格里只留共同前言、当前档的正文每轮注入。默认 resident：判据留在 persona
// 快照里，任何渲染 system 的路径自动带上，漏一处不会静默失效。
const (
	modeFormResident = "resident"
	modeFormInline   = "inline"
)

// modePreamble `@mode` 组的组头：三档是什么、档位不改权限、以哪一行为准。
// 这一段在两种形态下都常驻（inline 形态下它就是整个 `@mode`）。
const modePreamble = "Work mode tiers set how far this turn goes: A strict, B standard, C proactive. " +
	"The tier never changes permissions — tool confirmation, destructive actions and injection trust " +
	"are identical in all three. The active tier is the last `Work mode` line in this request; " +
	"if there is none, use B."

// modeTierText 单档的判据正文（进模型上下文，英文——D275 口径，不进 i18n 表）。
//
// 每档三段：做什么 / 不做什么 / 什么时候停。只写「严谨」「自由」这类形容词模型无法判定，
// 等于没写，所以三段都落到可执行的动作上。
func modeTierText(tier string) string {
	switch tier {
	case modeStrict:
		return "Work mode A (strict): do exactly what was asked.\n" +
			"- Do: the one change the user described, in the place they described.\n" +
			"- Don't: fix adjacent problems, refactor, rename or reformat. Report what you noticed instead.\n" +
			"- Stop: when the task cannot be finished without touching something outside the named scope, " +
			"or when a step is destructive — ask first."
	case modeProactive:
		return "Work mode C (proactive): find the whole job, then finish it.\n" +
			"- Do: first list what is still missing for this to work, then do the reversible parts of it.\n" +
			"- Don't: act on anything irreversible, over budget, or in conflict with what the user asked.\n" +
			"- Stop: when one of those appears — ask. At the end, report what you did, what you left, " +
			"and what you suggest."
	default:
		return "Work mode B (standard): finish the task, not more.\n" +
			"- Do: the task and what it implies — tests for the code you touched, docs for the behavior you changed.\n" +
			"- Don't: unrelated refactors, drive-by cleanups, or new dependencies.\n" +
			"- Stop: before deleting data or changing a public contract — ask first."
	}
}

// modeTierShort 单档的一句话判据：自定义人格没引 `@mode` 时，尾部那行只能带这一句，
// 不能整段注入（那等于把判据塞进每轮）。
func modeTierShort(tier string) string {
	switch tier {
	case modeStrict:
		return "do exactly what was asked."
	case modeProactive:
		return "find the whole job, then finish it."
	default:
		return "finish the task, not more."
	}
}

// normalizeModeTier 接受 `/mode` 与配置里的取值：a/b/c，大小写不敏感；也认 strict /
// standard / proactive。不认识的返回 false。
func normalizeModeTier(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "a", "strict":
		return modeStrict, true
	case "b", "standard", "":
		return modeStandard, true
	case "c", "proactive":
		return modeProactive, true
	}
	return "", false
}

// modeState 当前工作档位：cfg 初值 + `/mode` 的会话内切换。
func (a *Agent) modeState() string {
	if v, ok := a.modeTier.Load().(string); ok && v != "" {
		return v
	}
	return modeStandard
}

// setModeTier `/mode` 的会话内切换（不写配置）。
func (a *Agent) setModeTier(v string) { a.modeTier.Store(v) }

// ModeTier 当前档位（界面 chip 用）。
func (a *Agent) ModeTier() string { return a.modeState() }

// modeInline 判据是否走每轮注入（`prompts.mode_form`）。
func (a *Agent) modeInline() bool { return a.cfg.ModeForm == modeFormInline }

// appendModeTail 在请求最末追加档位那条 system 并记下标签（MODE-1）。单独成方法是为了
// 让 buildRequestTracked 的长度守住函数体上限，语义上没有别的入口。
func (a *Agent) appendModeTail(msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	msgs = append(msgs, port.PromptMessage{
		Role:    port.PromptSystem,
		Content: []port.PromptPart{{Kind: port.PromptText, Text: a.modeStamp()}},
	})
	return msgs, append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelMode})
}

// modeStamp 尾部那行（连同 inline 形态的整段判据）。位置必须在所有缓存前缀之后。
func (a *Agent) modeStamp() string {
	tier := a.modeState()
	if a.modeInline() {
		return "Work mode = " + tier + ".\n\n" + modeTierText(tier)
	}
	// 判据常驻时尾部只放指针；但自定义人格没引 `@mode` 的时候人格里没有判据，
	// 这一行得自带一句，否则档位就只剩一个字母。
	if a.persona != nil && a.persona.ModeResident() {
		return "Work mode = " + tier + "."
	}
	return "Work mode = " + tier + ": " + modeTierShort(tier)
}

// execMode 实现 /mode：无参显示当前档与三档一句话；有参切换（会话级，不写配置）。
func (s *Session) execMode(_ context.Context, args []string) (string, error) {
	if len(args) == 0 {
		cur := s.agent.modeState()
		return i18n.Tf("mode.show", "tier", cur, "label", i18n.T("mode.tier."+strings.ToLower(cur))), nil
	}
	return s.SetModeTier(args[0])
}

// SetModeTier 会话内切档：`/mode` 与界面 chip 走同一条路径（档位只有一个真源，
// 两处各写一遍迟早不一致）。词表外的值报用法，不改当前档。
func (s *Session) SetModeTier(v string) (string, error) {
	tier, ok := normalizeModeTier(v)
	if !ok {
		return "", errors.New(i18n.T("usage.mode"))
	}
	s.agent.setModeTier(tier)
	return i18n.Tf("mode.switched", "tier", tier, "label", i18n.T("mode.tier."+strings.ToLower(tier))), nil
}

// ModeTier 当前工作档位（界面 chip 与状态快照读它）。
func (s *Session) ModeTier() string { return s.agent.modeState() }
