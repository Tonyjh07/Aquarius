package app

// mode_test.go MODE-1 的结构验收：两形态各跑一遍、每轮恰一条档位行、切档不改前缀、
// 人格没引 @mode 时整条不发。行为不自动判分（plan 的验收写的是人工对照表），
// 这里只锁结构，免得假绿。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/i18n"
	"github.com/Tonyjh07/Aquarius/internal/modeltext"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestModeResidentPersona resident 形态：三档判据进人格，切档不重写这段。
func TestModeResidentPersona(t *testing.T) {
	got, missing := NewPersonaComposer(PromptSpec{}, RuntimeEnv{}, fixedNow).Compose()
	for _, want := range []string{modeltext.ModePreamble, modeltext.ModeTierText(modeStrict), modeltext.ModeTierText(modeStandard), modeltext.ModeTierText(modeProactive)} {
		if !strings.Contains(got, want) {
			t.Fatalf("resident persona 缺一段判据 %q:\n%s", want, got)
		}
	}
	if len(missing) != 0 {
		t.Fatalf("missing = %v", missing)
	}
}

// TestModeInlinePersona inline 形态：人格里只剩共同前言，分档正文不进 system 前缀。
func TestModeInlinePersona(t *testing.T) {
	got, _ := NewPersonaComposer(PromptSpec{ModeForm: modeFormInline}, RuntimeEnv{}, fixedNow).Compose()
	if !strings.Contains(got, modeltext.ModePreamble) {
		t.Fatalf("inline persona 缺共同前言:\n%s", got)
	}
	for _, tier := range []string{modeStrict, modeStandard, modeProactive} {
		if strings.Contains(got, modeltext.ModeTierText(tier)) {
			t.Fatalf("inline persona 不该带 %s 档正文:\n%s", tier, got)
		}
	}
}

// TestModeTierContract 判据正文的六处措辞锁：这几句是写给模型的边界，删掉或改软都会让
// 相邻两档重新变得不可区分（背景见 decisions 的 D373「后来」注）。
func TestModeTierContract(t *testing.T) {
	// 共有不变量：验证与「做了什么、没做什么」的报告对所有档生效，只写一次。
	for _, want := range []string{"In every tier, check that the change works", "what you left undone"} {
		if !strings.Contains(modeltext.ModePreamble, want) {
			t.Fatalf("前言缺共有条款 %q", want)
		}
	}
	// 每档标题带英文名：尾部那行给「代号 + 名字」，模型不必回溯 @mode 才知道 A 是什么。
	for tier, name := range map[string]string{
		modeStrict: "literal", modeStandard: "intent", modeProactive: "extra",
	} {
		if got := modeltext.ModeTierText(tier); !strings.Contains(got, "("+name+")") {
			t.Fatalf("%s 档标题缺名字 %q:\n%s", tier, name, got)
		}
	}
	a := modeltext.ModeTierText(modeStrict)
	for _, want := range []string{
		"do exactly what the request says, and nothing it only implies", // 与 B 的差别是范围，不是语气
		"checking is part of doing it, not extra work",                  // 「不做额外的事」≠「不做检查」
		"ask one short question that names the readings you see",        // 字面有歧义时先问，不自选读法
		"change nothing until the user answers",                         // 问在先、动在后
	} {
		if !strings.Contains(a, want) {
			t.Fatalf("A 档缺 %q:\n%s", want, a)
		}
	}
	b := modeltext.ModeTierText(modeStandard)
	for _, want := range []string{
		"work out what the request is for",                                // B 与 A 的分界：先判意图，不是字面加一点
		"the parts that keep it true",                                     // 配套（测试/文档/调用点）属于「让结果成立」
		"Ask only when two readings would mean materially different work", // 模糊时不打断
	} {
		if !strings.Contains(b, want) {
			t.Fatalf("B 档缺 %q:\n%s", want, b)
		}
	}
	c := modeltext.ModeTierText(modeProactive)
	for _, want := range []string{
		"finish the whole request first",             // 要求在前，加分项在后
		"do what it is for, plus what keeps it true", // C 自带 B 的读法，不靠跨档引用
		"add the bonus work",                         // C 加的是要求之外的增量
		"two separate lists",                         // 两份清单：用户要的、额外加的
	} {
		if !strings.Contains(c, want) {
			t.Fatalf("C 档缺 %q:\n%s", want, c)
		}
	}
	// inline 形态每轮只注入当前档正文，别的档不在请求里：任何一档引用另一档都会悬空。
	// 三档都要能单独读懂。
	for tier, text := range map[string]string{
		modeStrict: a, modeStandard: b, modeProactive: c,
	} {
		for _, ref := range []string{"as in A", "as in B", "as in C"} {
			if strings.Contains(text, ref) {
				t.Fatalf("%s 档引用了别的档（%q），inline 形态下会悬空:\n%s", tier, ref, text)
			}
		}
	}
}

// TestModeStampShapes 尾部两形：常驻指针 / inline 整段，正文同源。只在人格带
// `@mode` 判据时调用（不带时整条不发，见 TestModeNotReferencedSkipsLine）。
func TestModeStampShapes(t *testing.T) {
	if got, want := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{}).modeStamp(), "Work mode = B (intent)."; got != want {
		t.Fatalf("resident = %q, want %q", got, want)
	}
	// inline：整段正文来自 modeltext.ModeTierText，不另写一份措辞。
	inline := NewPersonaComposer(PromptSpec{ModeForm: modeFormInline}, RuntimeEnv{}, fixedNow)
	b := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{Persona: inline, ModeForm: modeFormInline})
	if got := b.modeStamp(); !strings.HasPrefix(got, "Work mode = B (intent).") || !strings.Contains(got, modeltext.ModeTierText(modeStandard)) {
		t.Fatalf("inline stamp = %q", got)
	}
	// inline 的判据在尾部：这句是唯一的「档位不改权限」。
	if got := b.modeStamp(); !strings.Contains(got, "never changes permissions") {
		t.Fatalf("inline stamp 缺权限澄清 = %q", got)
	}
}

// TestModeNotReferencedSkipsLine 人格不引 @mode：不发档位行、不记 mode 段；两种形态一致。
func TestModeNotReferencedSkipsLine(t *testing.T) {
	for _, form := range []string{"", modeFormInline} {
		custom := NewPersonaComposer(PromptSpec{Persona: []string{"@default"}, ModeForm: form}, RuntimeEnv{}, fixedNow)
		a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{Persona: custom, ModeForm: form})
		c := newConv(t) // 无树内 persona → 装配走兜底组合器
		req, marks, err := a.buildRequestTracked(context.Background(), c, nil)
		if err != nil {
			t.Fatalf("form %q build: %v", form, err)
		}
		for _, m := range req.Messages {
			if strings.HasPrefix(msgText(m), "Work mode = ") {
				t.Fatalf("form %q 未引 @mode 仍发出档位行: %q", form, msgText(m))
			}
		}
		for _, mk := range marks {
			if mk.Kind == labelMode {
				t.Fatalf("form %q 未引 @mode 仍记了 mode 段: %+v", form, marks)
			}
		}
	}
}

// TestModeTreePersonaDecides 启用看树内 persona 快照（实际生效的那一份），不看兜底
// 组合器：快照被换成不带 @mode 就关，反之亦然。
func TestModeTreePersonaDecides(t *testing.T) {
	// 兜底人格带 @mode（默认），但会话快照不带 → 不注入。
	custom := NewPersonaComposer(PromptSpec{Persona: []string{"@default"}}, RuntimeEnv{}, fixedNow)
	c, err := NewConversation(NewConversationDeps{IDs: &seqIDs{}, Clock: fixedClock{testTime}, Persona: custom})
	if err != nil {
		t.Fatalf("new conversation: %v", err)
	}
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	req, marks, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, m := range req.Messages {
		if strings.HasPrefix(msgText(m), "Work mode = ") {
			t.Fatalf("树内快照不含 @mode 仍发出档位行: %q", msgText(m))
		}
	}
	for _, mk := range marks {
		if mk.Kind == labelMode {
			t.Fatalf("树内快照不含 @mode 仍记 mode 段: %+v", marks)
		}
	}
	if a.modeEnabledFor(c) {
		t.Fatal("树内快照不含 @mode 时 modeEnabledFor 应为 false")
	}

	// 反过来：兜底人格不带 @mode，但会话快照带 → 仍注入。
	def, err := NewConversation(NewConversationDeps{IDs: &seqIDs{}, Clock: fixedClock{testTime},
		Persona: NewPersonaComposer(PromptSpec{}, RuntimeEnv{}, fixedNow)})
	if err != nil {
		t.Fatalf("new conversation: %v", err)
	}
	b := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{Persona: custom})
	req, _, err = b.buildRequestTracked(context.Background(), def, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if got := msgText(req.Messages[len(req.Messages)-1]); got != "Work mode = B (intent)." {
		t.Fatalf("树内快照带 @mode 时末条 = %q", got)
	}
}

// TestModeOffPersona off 形态：@mode 整组按空处理，前言、三档正文都不进人格；
// 引用 @mode 与子模块不至于报「缺失」。
func TestModeOffPersona(t *testing.T) {
	got, missing := NewPersonaComposer(PromptSpec{ModeForm: modeFormOff}, RuntimeEnv{}, fixedNow).Compose()
	if strings.Contains(got, modeltext.ModePreamble) {
		t.Fatalf("off 形态不该带共同前言:\n%s", got)
	}
	for _, tier := range []string{modeStrict, modeStandard, modeProactive} {
		if strings.Contains(got, modeltext.ModeTierText(tier)) {
			t.Fatalf("off 形态不该带 %s 档正文:\n%s", tier, got)
		}
	}
	if len(missing) != 0 {
		t.Fatalf("off 形态引用 @mode 不应报缺失: %v", missing)
	}
	// 单独引用子模块也不应报缺失、不出现正文。
	sub, missing := NewPersonaComposer(PromptSpec{ModeForm: modeFormOff, Persona: []string{"@default", "@mode.a", "@mode.b", "@mode.c"}}, RuntimeEnv{}, fixedNow).Compose()
	if len(missing) != 0 {
		t.Fatalf("off 形态引用 @mode.* 不应报缺失: %v", missing)
	}
	for _, tier := range []string{modeStrict, modeStandard, modeProactive} {
		if strings.Contains(sub, modeltext.ModeTierText(tier)) {
			t.Fatalf("off 形态不该带 %s 档正文:\n%s", tier, sub)
		}
	}
}

// TestModeOffSession off 建出来的会话：不发档位行、不记 mode 段、ModeEnabled=false，
// /mode 回未启用且不写盘。
func TestModeOffSession(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	rec := &recorder{}
	persona := NewPersonaComposer(PromptSpec{ModeForm: modeFormOff}, RuntimeEnv{}, fixedNow)
	agent := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{Persona: persona, ModeForm: modeFormOff})
	s, err := NewSession(ctx, SessionDeps{
		Store: store, Agent: agent, IDs: &seqIDs{}, Clock: fixedClock{testTime},
		UI: rec, Persona: persona,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if s.ModeEnabled() {
		t.Fatal("off 形态新建的会话不该启用工作档位")
	}
	if out, err := s.execMode(ctx, nil); err != nil || out != i18n.T("mode.disabled") {
		t.Fatalf("/mode = %q, %v", out, err)
	}
	if out, err := s.execMode(ctx, []string{"c"}); err != nil || out != i18n.T("mode.disabled") {
		t.Fatalf("/mode c = %q, %v", out, err)
	}
	if _, err := s.SetModeTier(ctx, "c"); err == nil {
		t.Fatal("未启用工作档位时切档应报错")
	}
	if _, err := s.SetModeHot("c"); err == nil {
		t.Fatal("未启用工作档位时热切档应报错")
	}
	if s.Current().Mode != "" {
		t.Fatalf("未启用工作档位不该写会话档位: %q", s.Current().Mode)
	}
	req, marks, err := agent.buildRequestTracked(ctx, s.Current(), nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	for _, m := range req.Messages {
		if strings.HasPrefix(msgText(m), "Work mode = ") {
			t.Fatalf("off 会话仍发出档位行: %q", msgText(m))
		}
	}
	for _, mk := range marks {
		if mk.Kind == labelMode {
			t.Fatalf("off 会话仍记 mode 段: %+v", marks)
		}
	}
}

// TestModeOffNewSessionsOnly off 是建会话时的快照项：配置改成 off 后，早已建好的、
// 人格快照里带 @mode 的会话仍启用工作档位。
func TestModeOffNewSessionsOnly(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	rec := &recorder{}
	live := NewPersonaComposer(PromptSpec{}, RuntimeEnv{}, fixedNow)
	agent := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{Persona: live})
	s, err := NewSession(ctx, SessionDeps{
		Store: store, Agent: agent, IDs: &seqIDs{}, Clock: fixedClock{testTime},
		UI: rec, Persona: live,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if !s.ModeEnabled() {
		t.Fatal("带 @mode 的快照应启用工作档位")
	}
	off := NewPersonaComposer(PromptSpec{ModeForm: modeFormOff}, RuntimeEnv{}, fixedNow)
	agentOff := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{Persona: off, ModeForm: modeFormOff})
	s2, err := NewSession(ctx, SessionDeps{
		Store: newMemStore(), Agent: agentOff, IDs: &seqIDs{}, Clock: fixedClock{testTime},
		UI: rec, Persona: off,
	})
	if err != nil {
		t.Fatalf("new off session: %v", err)
	}
	if s2.ModeEnabled() {
		t.Fatal("off 建出的会话不该启用工作档位")
	}
	// 旧会话用 off 配置的 agent 继续跑，快照仍带 @mode → 仍启用。
	req, _, err := agentOff.buildRequestTracked(ctx, s.Current(), nil)
	if err != nil {
		t.Fatalf("build old: %v", err)
	}
	if got := msgText(req.Messages[len(req.Messages)-1]); got != "Work mode = B (intent)." {
		t.Fatalf("旧会话最后一条 = %q, want 档位行", got)
	}
}

// TestBuildRequestOneModeLine 每轮恰一条档位行，且在最末（缓存红线的位置）。
func TestBuildRequestOneModeLine(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	c := newConv(t)
	req, marks, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	n := 0
	for _, m := range req.Messages {
		if strings.HasPrefix(msgText(m), "Work mode = ") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("档位行 %d 条，want 1：%+v", n, req.Messages)
	}
	if msgText(req.Messages[len(req.Messages)-1]) != "Work mode = B (intent)." {
		t.Fatalf("末条不是档位行：%+v", req.Messages[len(req.Messages)-1])
	}
	seen := false
	for _, mk := range marks {
		if mk.Kind == labelMode && mk.Msg == len(req.Messages)-1 {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("marks 缺 mode 段：%+v", marks)
	}
}

// TestModeSwitchNextRequest 切档后下一次装配即变；system 前缀逐字节不变。
func TestModeSwitchNextRequest(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	c := newConv(t)
	before, _, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	a.setModeTier(modeProactive)
	after, _, err := a.buildRequestTracked(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if msgText(after.Messages[len(after.Messages)-1]) != "Work mode = C (extra)." {
		t.Fatalf("切档后末条 = %q", msgText(after.Messages[len(after.Messages)-1]))
	}
	// 前缀（首条 system）必须一致——这是 resident 形态的全部理由。
	if msgText(before.Messages[0]) != msgText(after.Messages[0]) {
		t.Fatal("切档改动了 system 前缀")
	}
}

// TestExecMode 命令面：无参回显当前档与三档一句话，有参切换，非法值报用法。
func TestExecMode(t *testing.T) {
	s, _, _ := newTestSession(t, newMemStore())
	ctx := context.Background()
	out, err := s.execMode(ctx, nil)
	if err != nil || !strings.Contains(out, modeStandard) {
		t.Fatalf("show = %q, %v", out, err)
	}
	out, err = s.execMode(ctx, []string{"c"})
	if err != nil || !strings.Contains(out, modeProactive) {
		t.Fatalf("switch = %q, %v", out, err)
	}
	if s.agent.modeState() != modeProactive {
		t.Fatalf("state = %q, want C", s.agent.modeState())
	}
	if _, err := s.execMode(ctx, []string{"z"}); err == nil {
		t.Fatal("词表外的档位必须报用法")
	}
}

// TestContextReportsMode /context 里有独立一段，标注为工作档位。
func TestContextReportsMode(t *testing.T) {
	a := newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{})
	req := port.GenerateRequest{Messages: []port.PromptMessage{
		{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "persona"}}},
		{Role: port.PromptUser, Content: []port.PromptPart{{Kind: port.PromptText, Text: "hi"}}},
		{Role: port.PromptSystem, Content: []port.PromptPart{{Kind: port.PromptText, Text: "Work mode = C."}}},
	}}
	rep := a.reportFrom(context.Background(), req, []sectionMark{
		{Msg: 0, Part: 0, Kind: labelPersona},
		{Msg: 1, Part: -1, Kind: labelUser},
		{Msg: 2, Part: 0, Kind: labelMode},
	}, true, testTime)
	found := false
	for _, sec := range rep.Sections {
		if sec.Kind == labelMode && sec.Text == "Work mode = C." {
			found = true
		}
	}
	if !found {
		t.Fatalf("sections = %+v", rep.Sections)
	}
}

// TestModePersistsWithSession 切档写进会话文件（MODE-3）：不是只改内存。
// 为什么必须落盘：用户把「工作模式」当成会话的一部分——重启或切回这个会话，
// 它该还是那一档；只改内存的话表现就是「设置了没保存」。
func TestModePersistsWithSession(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()
	if _, err := s.execMode(ctx, []string{"c"}); err != nil {
		t.Fatalf("switch: %v", err)
	}
	saved, err := store.Load(ctx, s.cur.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if saved.Mode != "c" {
		t.Fatalf("落盘档位 = %q, want c（切档没有写进会话文件）", saved.Mode)
	}
	// 模拟重启：从磁盘拿回会话再 adopt，档位必须跟着回来。
	s.adopt(saved)
	if s.ModeTier() != modeProactive {
		t.Fatalf("恢复后状态 = %q, want C", s.ModeTier())
	}
}

// TestModePerSession 两个会话各记各的档：切走再切回，不会被上一个会话带跑。
func TestModePerSession(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	ctx := context.Background()
	first := s.cur
	second, err := s.newConversation("second")
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if err := store.Save(ctx, second); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := s.SetModeTier(ctx, "a"); err != nil { // 会话一：A
		t.Fatalf("switch: %v", err)
	}
	s.adopt(second) // 会话二没记过档 → 回启动默认 B
	if s.ModeTier() != modeStandard {
		t.Fatalf("切到未设档的会话 = %q, want B", s.ModeTier())
	}
	if _, err := s.SetModeTier(ctx, "c"); err != nil { // 会话二：C
		t.Fatalf("switch: %v", err)
	}
	back, err := store.Load(ctx, first.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	s.adopt(back)
	if s.ModeTier() != modeStrict {
		t.Fatalf("切回会话一 = %q, want A（档位跟着会话走）", s.ModeTier())
	}
}

// TestModeSaveFailureKeepsTier 写盘失败不动运行态：报错、档位和 Mode 都回滚。
// 与 /model /permission 同规则——先持久化再热切，否则「当下生效、重启失效」最难查。
func TestModeSaveFailureKeepsTier(t *testing.T) {
	store := newMemStore()
	s, _, _ := newTestSession(t, store)
	store.err = errors.New("disk full")
	before := s.ModeTier()
	if _, err := s.SetModeTier(context.Background(), "c"); err == nil {
		t.Fatal("写盘失败必须报错")
	}
	if s.ModeTier() != before {
		t.Fatalf("档位 = %q, want 保持 %q", s.ModeTier(), before)
	}
	if s.cur.Mode != "" {
		t.Fatalf("内存里的 Mode = %q, want 回滚为空", s.cur.Mode)
	}
}

// TestModeEmptyFallsBackToConfiguredDefault 空档位回到配置默认（prompts.mode），
// 不能回到「这个进程里上一次切到的档」——那是两个会话串味的来源。
func TestModeEmptyFallsBackToConfiguredDefault(t *testing.T) {
	rec := &recorder{}
	agent := newAgent(t, &scriptLLM{t: t}, rec, Deps{}, Config{ModeTier: "a"})
	s, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(),
		Agent: agent,
		IDs:   &seqIDs{},
		Clock: fixedClock{testTime},
		UI:    rec,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if _, err := s.SetModeTier(context.Background(), "c"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	s.applyMode("") // 模拟切到一个从未记过档的会话
	if s.ModeTier() != modeStrict {
		t.Fatalf("空档位 = %q, want 配置默认 A", s.ModeTier())
	}
}
