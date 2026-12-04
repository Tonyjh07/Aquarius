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

// modePreamble `@mode` 组的组头：三档是什么、档位不改权限、三档共有的验收与交代、
// 以哪一行为准。这一段在两种形态下都常驻（inline 形态下它就是整个 `@mode`）。
//
// 三条共有的不变量写在这里而不是每档各抄一遍：验证与「做了什么、没做什么」的报告是三档
// 共有的义务，只有范围不同——写一次才不会某一档漏掉（B 档原先就完全没要求报告）。
const modePreamble = "Work mode tiers set how far this turn goes: A only asked, B the task, C the whole job. " +
	"The tier never changes permissions — tool confirmation, destructive actions and injection trust " +
	"are identical in all three. In every tier, check that the change works before you report it, " +
	"and say what you did and what you left undone. The active tier is the last `Work mode` line " +
	"in this request; if there is none, use B."

// modeTierText 单档的判据正文（进模型上下文，英文——D275 口径，不进 i18n 表）。
//
// 每档三段：做什么 / 不做什么 / 什么时候停。只写「严谨」「自由」这类形容词模型无法判定，
// 等于没写，所以三段都落到可执行的动作上。
func modeTierText(tier string) string {
	switch tier {
	case modeStrict:
		// 「字面优先」要写死：只写「做点明的事」，模型会把它读成「认真做这件事」，
		// 与 B 的差别就变成语气而不是范围。验证也得点名，否则「不做额外的事」会被
		// 连读成「不做检查」。
		return "Work mode A (only asked): do the literal request, not what it implies.\n" +
			"- Do: the one change the user described, in the place they described. " +
			"Checking that it works is part of that change, not extra work.\n" +
			"- Don't: fix adjacent problems, refactor, rename or reformat. If the task itself cannot " +
			"be done without a refactor, stop and say so. Report anything else you noticed instead.\n" +
			"- Stop: when the task cannot be finished without touching something outside the named scope, " +
			"or when a step is destructive — ask first."
	case modeProactive:
		// 清单要落到回复里：内部列完清单就扩范围，用户看不到依据。上限也要给——
		// 没有天花板时「加个导出」会被读成重写导出框架，而这里没有独立分类器兜底。
		return "Work mode C (the whole job): find the whole job, then finish it.\n" +
			"- Do: first state in your reply what is still missing for this to work, then do the " +
			"reversible parts of it. The whole job means what this request needs to work, " +
			"not a redesign of it.\n" +
			"- Don't: act on anything irreversible, over budget, or in conflict with what the user asked.\n" +
			"- Stop: when one of those appears — ask. At the end, report what you did, what you left, " +
			"and what you suggest."
	default:
		return "Work mode B (the task): finish the task, not more.\n" +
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
		return "do the literal request, not what it implies."
	case modeProactive:
		return "find the whole job, then finish it."
	default:
		return "finish the task, not more."
	}
}

// modeTierName 单档的英文显示名（与 i18n 的 `mode.tier.*` 同名同义）：尾部那行要同时给
// 代号和名字——只给一个字母，模型得跨几万 token 回溯 `@mode` 才知道 A 是什么。
func modeTierName(tier string) string {
	switch tier {
	case modeStrict:
		return "only asked"
	case modeProactive:
		return "the whole job"
	default:
		return "the task"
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
	head := "Work mode = " + tier + " (" + modeTierName(tier) + ")"
	if a.modeInline() {
		// inline 形态下判据在尾部、不在人格里：一句「不改权限」得跟着走，否则人格里没有
		// `@mode` 的那些只能看到当前档正文，读不出档位与权限无关。
		return head + ". The tier never changes permissions.\n\n" + modeTierText(tier)
	}
	// 判据常驻时尾部只放指针；但自定义人格没引 `@mode` 的时候人格里没有判据，
	// 这一行得自带一句，否则档位就只剩一个字母。
	if a.persona != nil && a.persona.ModeResident() {
		return head + "."
	}
	return head + ": " + modeTierShort(tier)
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
