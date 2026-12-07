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

// modePreamble `@mode` 组的组头：三档各管什么范围（按模型可自由发挥的余量分）、档位不改
// 权限、三档共有的验收与交代、以哪一行为准。这一段在两种形态下都常驻（inline 形态下它
// 就是整个 `@mode`）。
//
// 三条共有的不变量写在这里而不是每档各抄一遍：验证与「做了什么、没做什么」的报告是三档
// 共有的义务，只有范围不同——写一次才不会某一档漏掉。
//
// 分档的判据是**提示词的精细度**，不是「干得多还是少」：A 只认字面，B 认字面背后的意图，
// C 在意图之外还允许加分。所以 B 不是「A 加一点」，而是换了一种读法——先判断用户要什么，
// 再去做；这一点必须写进 B 自己的正文，只在组头提一句会被读成语气差别。
const modePreamble = "Work mode tiers set how much room you have beyond the literal request: A literal, " +
	"B intent, C extra. The tier never changes permissions — tool confirmation, destructive actions and " +
	"injection trust are identical in all three. In every tier, check that the change works before you " +
	"report it, and say what you did and what you left undone. The active tier is the last `Work mode` " +
	"line in this request; if there is none, use B."

// modeTierText 单档的判据正文（进模型上下文，英文——D275 口径，不进 i18n 表）。
//
// 每档四段：做到哪、模糊怎么办、不做什么、什么时候停。只写「严谨」「自由」这类形容词
// 模型无法判定，等于没写，所以每段都落到可执行的动作上。
//
// 「模糊怎么办」是 A 档最容易被漏掉的一段：只说「按字面」而不说字面本身有歧义时怎么
// 处理，模型要么自己挑一个读法（越界），要么硬着头皮做（做错）。这一档要的是**先问**：
// 读法一旦分岔，任何自选解读都是代替用户决定，而 A 档的全部价值就是不替用户决定。
func modeTierText(tier string) string {
	switch tier {
	case modeStrict:
		// 「字面优先」要写死：只写「做点明的事」，模型会把它读成「认真做这件事」，
		// 与 B 的差别就变成语气而不是范围。验证也得点名，否则「不做额外的事」会被
		// 连读成「不做检查」。
		return "Work mode A (literal): do exactly what the request says, and nothing it only implies.\n" +
			"- Do: the change the user named, in the place they named, and confirm it works — " +
			"checking is part of doing it, not extra work.\n" +
			"- If the request is ambiguous: ask one short question that names the readings you see, and " +
			"change nothing until the user answers. Do not pick a reading yourself, and do not widen the " +
			"scope while waiting.\n" +
			"- Don't: fix adjacent problems, refactor, rename, reformat, or add tests and docs the request " +
			"did not name — report them instead.\n" +
			"- Stop: when the named thing cannot be done without touching something outside it, or when a " +
			"step is destructive — ask first."
	case modeProactive:
		// 顺序写死「先完成要求、再加分」：反过来的版本会把要求本身晾着去追加分项，
		// 而用户要的正是「在完成用户要求内容的情况下」同步做。加分项要有属性（可逆、
		// 便宜），否则「加分」会被读成重写。末尾两份清单是为了让人一眼看出哪部分是
		// 自己没要求的。
		return "Work mode C (extra): finish the request, then add the extras the user would ask for next.\n" +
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
	default:
		// B 的判据不是「A 放宽一点」，而是换读法：先判断这次要的是哪个结果，再让那个
		// 结果成立，包括让它成立的配套（测试、会过期的文档、会断的调用点）。同时把
		// 「不扩到相邻功能」写死，否则「合理发挥」会被读成「顺手做别的」。
		return "Work mode B (intent): deliver what the user actually wants, not just the words they used. " +
			"This is the default tier.\n" +
			"- Do: work out what the request is for, then do what makes that true — including the parts " +
			"that keep it true: tests for the behaviour you changed, a doc line that would now be wrong, " +
			"a call site that would break.\n" +
			"- If the intent is unclear: take the most likely reading, state it in one line at the start, " +
			"and proceed. Ask only when two readings would mean materially different work.\n" +
			"- Don't: expand into neighbouring features, rewrite what already works, add dependencies, " +
			"or do drive-by cleanups.\n" +
			"- Stop: before deleting data or changing a public contract — ask first."
	}
}

// modeTierShort 单档的一句话判据：自定义人格没引 `@mode` 时，尾部那行只能带这一句，
// 不能整段注入（那等于把判据塞进每轮）。
func modeTierShort(tier string) string {
	switch tier {
	case modeStrict:
		return "do exactly what is said, nothing it only implies."
	case modeProactive:
		return "finish the request, then add the worthwhile extras."
	default:
		return "deliver what the user wants, not just the words."
	}
}

// modeTierName 单档的英文显示名（尾部那行同时给代号和名字——只给一个字母，模型得跨几万
// token 回溯 `@mode` 才知道 A 是什么）。取与判据同义的词，不用「任务」「整件事」这类
// 通用说法：那会让 C 被读成「把活干完」，而这一档加的是要求之外的加分项。
func modeTierName(tier string) string {
	switch tier {
	case modeStrict:
		return "literal"
	case modeProactive:
		return "extra"
	default:
		return "intent"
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
