package app

// mode.go 工作档位（MODE-1）：回答「这次要你做多深」，与 `@host` 的「这条构建能做什么」
// 正交互补。三档判据常驻人格（`@mode`），**当前档位不进树**——装配期在尾部追加一条
// `Work mode = X.`，每轮重算（同 D317 的 clockStamp）。档位是控制旋钮不是对话内容：
// 进树就会跟着压缩、回滚、分支、编辑一起变，回滚一次分支顺手改了工作档位不是用户要的。
//
// 缓存形状是硬约束：判据常驻在 system 前缀里、切档不重写；变化的只有末尾那行，追加在
// 所有缓存前缀之后，十几 token 不足一个缓存块，本来就不被缓存。反过来「把当前档写进
// 人格、切档时改它」会让整段前缀按未命中重算，二选一时已排除（见 plan MODE-1）。
//
// 启用判据是**生效人格里实际带着 `@mode` 展开的判据**：人格没引用 `@mode` 时，既不注入
// 末尾这行，也不在 `/context` 里留档位段；`prompts.mode_form=off` 在组合人格时把 `@mode`
// 整组按空处理，效果相同。

import (
	"context"
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/common/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// 三档的代号（`/mode a|b|c` 的取值词表）。
const (
	modeStrict    = "A"
	modeStandard  = "B"
	modeProactive = "C"
)

// 判据的三种落位（`prompts.mode_form`）：resident = 三份判据常驻人格、尾部只放一行指针；
// inline = 人格里只留共同前言、当前档的正文每轮注入；off = 不启用工作档位（`@mode` 按空组
// 处理，不注入判据与末尾档位行，界面也隐藏工作模式控件）。默认 resident：判据留在 persona
// 快照里，任何渲染 system 的路径自动带上，漏一处不会静默失效。
const (
	modeFormResident = "resident"
	modeFormInline   = "inline"
	modeFormOff      = "off"
)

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

// appendPersonaTail 在时间注记之后、档位之前追加人格尾注入段（PRESET）。
// 空尾段不追加——没有尾段时请求与以前逐字节相同。
func (a *Agent) appendPersonaTail(c *conversation.Conversation, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	if c == nil || strings.TrimSpace(c.PersonaTail) == "" {
		return msgs, marks
	}
	msgs = append(msgs, port.PromptMessage{
		Role:    port.PromptSystem,
		Content: []port.PromptPart{{Kind: port.PromptText, Text: c.PersonaTail}},
	})
	return msgs, append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelPersonaTail})
}

// appendModeTail 在请求最末追加档位那条 system 并记下标签（MODE-1）。单独成方法是为了
// 让 buildRequestTracked 的长度守住函数体上限，语义上没有别的入口。
//
// personaText 是本次实际生效的人格文本：里面没有 `@mode` 展开的判据（自定义人格没引）
// 就整条不发、也不记 mode 段——用户把 `@mode` 从人格里拿掉之后，程序不该还在偷偷追加
// 档位说明。
func (a *Agent) appendModeTail(personaText string, msgs []port.PromptMessage, marks []sectionMark) ([]port.PromptMessage, []sectionMark) {
	if !modeEnabledText(personaText) {
		return msgs, marks
	}
	msgs = append(msgs, port.PromptMessage{
		Role:    port.PromptSystem,
		Content: []port.PromptPart{{Kind: port.PromptText, Text: a.modeStamp()}},
	})
	return msgs, append(marks, sectionMark{Msg: len(msgs) - 1, Part: 0, Kind: labelMode})
}

// modeEnabledText 人格文本里是否带 `@mode` 的展开内容：共同前言或任一档判据。
// resident 带前言与三档、inline 只带前言、未引用 `@mode` 两者都没有。
func modeEnabledText(personaText string) bool {
	if strings.Contains(personaText, modeltext.ModePreamble) {
		return true
	}
	for _, tier := range []string{modeStrict, modeStandard, modeProactive} {
		if strings.Contains(personaText, modeltext.ModeTierText(tier)) {
			return true
		}
	}
	return false
}

// modeEnabledFor 某个会话是否启用工作档位：按该会话实际生效的人格文本判（树内 persona
// 首节点优先，没有才回落兜底组合器），不看全局配置——预设、角色卡、`/edit` 都可能让
// 树内人格与 `a.persona` 不同。
func (a *Agent) modeEnabledFor(c *conversation.Conversation) bool {
	return modeEnabledText(a.effectivePersonaText(c))
}

// effectivePersonaText 本次装配实际使用的人格文本：树内首 system 节点优先，没有则用
// agent 的兜底组合器现展开一份（与 buildRequestTracked 同一条判据）。
func (a *Agent) effectivePersonaText(c *conversation.Conversation) string {
	if c != nil {
		path := c.Path()
		if len(path) > 1 && path[1].Role == conversation.RoleSystem {
			return messageContentText(path[1])
		}
	}
	text, _ := a.persona.Compose()
	return text
}

// messageContentText 领域消息的纯文本分片拼接（人格快照只有文本分片，其它分片跳过）。
func messageContentText(m conversation.Message) string {
	var b strings.Builder
	for _, p := range m.Content {
		if p.Kind == conversation.PartText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// modeStamp 尾部那行（连同 inline 形态的整段判据）。位置必须在所有缓存前缀之后。
// 只在已启用工作档位时调用：resident 的判据在人格里，尾部只放指针；inline 的判据每轮
// 从 modeltext.ModeTierText 取，不另写一份措辞。
func (a *Agent) modeStamp() string {
	tier := a.modeState()
	return modeltext.ModeStamp(tier, modeltext.ModeTierName(tier), a.modeInline())
}

// execMode 实现 /mode：无参显示当前档与三档一句话；有参切换（档位随会话落盘，MODE-4）。
// 未启用工作档位的会话（人格不含 `@mode` 或建会话时 `mode_form=off`）只回一句未启用，
// 不改档、不写盘。
func (s *Session) execMode(ctx context.Context, args []string) (string, error) {
	if !s.ModeEnabled() {
		return i18n.T("mode.disabled"), nil
	}
	if len(args) == 0 {
		cur := s.agent.modeState()
		return i18n.Tf("mode.show", "tier", cur, "label", i18n.T("mode.tier."+strings.ToLower(cur))), nil
	}
	return s.SetModeTier(ctx, args[0])
}

// SetModeTier 切档并写进本会话（MODE-4）：`/mode` 走这条同步路径，UI 的 chip 走 SetModeHot
// 热路径；两者最终写同一个会话字段（档位只有一个真源）。词表外的值报用法，不改当前档。
//
// 先写盘再热切，与 /model /permission 同规则：写不进去就不动运行态。反过来的话，当下
// 看起来切成功了、重启又回到旧档，用户会以为「保存被吞了」。落盘之后 UpdatedAt 跟着
// 变、会话在列表里前移——与 /tag /pin 同一个代价，切档本来就是用户在动这个会话。
func (s *Session) SetModeTier(ctx context.Context, v string) (string, error) {
	if !s.ModeEnabled() {
		return "", errors.New(i18n.T("mode.disabled"))
	}
	tier, ok := normalizeModeTier(v)
	if !ok {
		return "", errors.New(i18n.T("usage.mode"))
	}
	prev := s.cur.Mode
	s.cur.Mode = strings.ToLower(tier)
	if err := s.store.Save(ctx, s.cur); err != nil {
		s.cur.Mode = prev
		return "", wrapSession("err.save_mode", err)
	}
	s.pendingMode.Store(nil) // 已按这条路径落盘，热路径攒下的待写值作废
	s.agent.setModeTier(tier)
	return i18n.Tf("mode.switched", "tier", tier, "label", i18n.T("mode.tier."+strings.ToLower(tier))), nil
}

// SetModeHot 界面 chip 的热路径（MODE-4）：立即生效，落盘交给会话 goroutine。
//
// 为什么不能在这里直接写盘：整树 Save 会遍历节点表，而会话 goroutine 同时可能在 Append
// 或压缩——跨 goroutine 写同一棵树是数据竞争。UI 线程只碰 agent 的档位（atomic）与这个
// 待写指针，真正的 `s.cur.Mode = ...` 与 Save 由 flushPendingMode 在主循环里做。
func (s *Session) SetModeHot(v string) (string, error) {
	if !s.ModeEnabled() {
		return "", errors.New(i18n.T("mode.disabled"))
	}
	tier, ok := normalizeModeTier(v)
	if !ok {
		return "", errors.New(i18n.T("usage.mode"))
	}
	s.agent.setModeTier(tier)
	s.pendingMode.Store(&tier)
	return i18n.Tf("mode.switched", "tier", tier, "label", i18n.T("mode.tier."+strings.ToLower(tier))), nil
}

// FlushMode 退出收尾：把热路径攒下的档位写进会话（装配根在进程退出前调用）。
func (s *Session) FlushMode(ctx context.Context) error { return s.flushPendingMode(ctx) }

// flushPendingMode 把待写档位落进当前会话；只在会话 goroutine 与退出收尾调用。
//
// 失败时把值放回待写指针并返回错误：下一次排空点或退出收尾还有机会再写一次。
func (s *Session) flushPendingMode(ctx context.Context) error {
	p := s.pendingMode.Swap(nil)
	if p == nil {
		return nil
	}
	tier := strings.ToLower(*p)
	if tier == s.cur.Mode {
		return nil
	}
	prev := s.cur.Mode
	s.cur.Mode = tier
	if ctx == nil || ctx.Err() != nil {
		// 本轮被停止时 ctx 已取消：落盘不随轮次取消，否则「切了档、按了停止」就丢。
		ctx = context.Background()
	}
	if err := s.store.Save(ctx, s.cur); err != nil {
		s.cur.Mode = prev
		s.pendingMode.Store(p)
		return wrapSession("err.save_mode", err)
	}
	return nil
}

// adopt 把 c 设为当前会话，并把会话级旋钮一起带过来（MODE-4）。
//
// 为什么放在这里：`s.cur = c` 散在十二处（恢复、新建、角色卡、分叉、导入、树切换…），
// 每处各写一遍「顺手设档位」迟早漏一处，漏掉的表现就是「切回某个会话，档位还是上一个
// 会话的」。统一走 adopt 之后，新增切换路径只要用这个函数就自动正确。
func (s *Session) adopt(c *conversation.Conversation) {
	s.cur = c
	id := c.ID
	s.liveID.Store(&id) // 寻址镜像：adopt 是唯一的换树入口，镜像跟着一起换
	s.applyMode(c.Mode)
	// CFGSC：会话级设置同理——漏一处就是「切回某个会话，模型还是上一个会话的」。
	s.applySettings(c.Settings)
	// SRV4b：环境绑定镜像同理（只发布元数据；首次自动解析在 syncEnvBinding 里做）。
	s.refreshEnvLive()
	// 待落的回退提示说的是上一个会话的树（REWIND）：换了会话就作废，'/fork' 例外——
	// 它在 adopt 之后自己记一条新的。
	s.clearRewind()
}

// applyMode 用会话里记下的档位覆盖当前档；空 = 该会话从未切过，回到启动配置的默认档
// （s.defaultMode 在构造时取自 Agent 初值，之后不随 /mode 变）。
func (s *Session) applyMode(m string) {
	if strings.TrimSpace(m) == "" {
		s.agent.setModeTier(s.defaultMode)
		return
	}
	tier, ok := normalizeModeTier(m)
	if !ok {
		s.agent.setModeTier(s.defaultMode)
		return
	}
	s.agent.setModeTier(tier)
}

// ModeTier 当前工作档位（界面 chip 与状态快照读它）。
func (s *Session) ModeTier() string { return s.agent.modeState() }

// ModeEnabled 本会话是否启用了工作档位（MODE-1）：人格式（快照）里带 `@mode` 判据才启用。
// 读的是会话 goroutine 在发布树快照时同步写下的原子位，可从界面线程无锁调用。
func (s *Session) ModeEnabled() bool { return s.modeLive.Load() }
