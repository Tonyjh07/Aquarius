package app

// session_cmd_preset_test.go /preset（PRESET）的命令面：切换预设 = 修订人格节点
// （Carry，历史保留）+ 写入人格尾注入段、绑定记进会话级设置、回到全局、未知预设报错。

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
)

// presetEntry 测试用预设：人格首段与尾注入段。
type presetEntry struct{ head, tail string }

// fakePresets 测试用预设目录："" = 全局，其余按名字查。
type fakePresets map[string]presetEntry

func (f fakePresets) Names() []string {
	out := make([]string, 0, len(f))
	for n := range f {
		if n != "" {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func (f fakePresets) Compose(name string) (string, string, bool) {
	e, ok := f[name]
	return e.head, e.tail, ok
}

func (f fakePresets) Builtin(string) bool { return false }

// presetSession 造一个接了预设目录与人格组合器的会话：初始人格文本 = GLOBAL。
func presetSession(t *testing.T) (*Session, *fakeSettingsAudit) {
	t.Helper()
	audit := &fakeSettingsAudit{}
	s, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(),
		Agent: newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{
			Model: "a/m1", MaxContextTokens: 32000, CompactThreshold: 0.7,
		}),
		IDs:     &seqIDs{},
		Clock:   fixedClock{testTime},
		Persona: NewPersonaComposer(PromptSpec{Legacy: "GLOBAL", Persona: []string{"@default"}}, RuntimeEnv{}, nil),
		Presets: fakePresets{
			"":     {head: "GLOBAL"},
			"work": {head: "WORK SYSTEM", tail: "WORK TAIL"},
		},
		DefaultSettings: settingsDefaults,
		Audit:           audit,
		Actor:           "user",
		Client:          "repl",
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, audit
}

// TestPresetSwitchRevisesPersona 切换预设：人格节点换成本文、尾注入段写入元数据、
// 绑定写进会话级设置并留审计；再回到 global 文本、尾段与绑定都还原。
func TestPresetSwitchRevisesPersona(t *testing.T) {
	s, audit := presetSession(t)
	first := s.Current().Path()[1]
	if got := personaText(first); got != "GLOBAL" {
		t.Fatalf("初始人格 = %q", got)
	}
	if got := s.Current().PersonaTail; got != "" {
		t.Fatalf("初始尾注入段 = %q, want 空", got)
	}

	if _, err := handleCmd(s, "preset", "work"); err != nil {
		t.Fatalf("/preset work: %v", err)
	}
	path := s.Current().Path()
	if len(path) != 2 || personaText(path[1]) != "WORK SYSTEM" {
		t.Fatalf("切换后人格节点 = %+v", path)
	}
	if path[1].ID == first.ID {
		t.Fatal("切换预设应修订出新的 persona 节点")
	}
	if path[1].Parent != conversation.MessageID(s.Current().ID) {
		t.Fatalf("新 persona 的父节点 = %q, want 会话根", path[1].Parent)
	}
	if got := s.Current().PersonaTail; got != "WORK TAIL" {
		t.Fatalf("尾注入段 = %q, want WORK TAIL", got)
	}
	if got := s.Current().Settings.Preset; got != "work" {
		t.Fatalf("绑定 = %q, want work", got)
	}
	if got := s.EffectiveSettings().Preset; got != "work" {
		t.Fatalf("生效绑定 = %q, want work", got)
	}
	if !hasAudit(audit, "preset:  -> work") {
		t.Fatalf("审计没记 preset: %v", audit.lines)
	}

	if _, err := handleCmd(s, "preset", "global"); err != nil {
		t.Fatalf("/preset global: %v", err)
	}
	if got := personaText(s.Current().Path()[1]); got != "GLOBAL" {
		t.Fatalf("回到全局后人格 = %q", got)
	}
	if got := s.Current().PersonaTail; got != "" {
		t.Fatalf("回到全局后尾段 = %q, want 空", got)
	}
	if got := s.Current().Settings.Preset; got != "" {
		t.Fatalf("全局后绑定 = %q, want 空", got)
	}
}

// TestPresetUnknownAndSame 未知预设报错并列出可用名；切到同一个预设不重复修订。
func TestPresetUnknownAndSame(t *testing.T) {
	s, _ := presetSession(t)
	if _, err := handleCmd(s, "preset", "nope"); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("未知预设错误 = %v", err)
	}
	// 绑定还在全局时切 global：文本没变、绑定没变 → 不修订。
	before := s.Current().Path()[1].ID
	if _, err := handleCmd(s, "preset", "global"); err != nil {
		t.Fatalf("/preset global: %v", err)
	}
	if s.Current().Path()[1].ID != before {
		t.Fatal("内容未变时不应修订 persona 节点")
	}
	// 无参报告：列出预设名与当前绑定。
	out, err := handleCmd(s, "preset")
	if err != nil {
		t.Fatalf("/preset: %v", err)
	}
	if !strings.Contains(out, "work") {
		t.Fatalf("报告 = %q", out)
	}
}

// savingPresets 带写侧的假目录：记录 /preset save 写入的文本与基准绑定。
type savingPresets struct {
	fakePresets
	savedName, savedText, savedBase string
	calls                           int
}

func (s *savingPresets) SaveSessionPreset(name, text, base string) error {
	s.calls++
	s.savedName, s.savedText, s.savedBase = name, text, base
	return nil
}

// savingPresetSession 造一个带写侧的会话（全局 + work 两个预设）。
func savingPresetSession(t *testing.T) (*Session, *savingPresets) {
	t.Helper()
	presets := &savingPresets{fakePresets: fakePresets{
		"":     {head: "GLOBAL"},
		"work": {head: "WORK SYSTEM", tail: "WORK TAIL"},
	}}
	s, err := NewSession(context.Background(), SessionDeps{
		Store: newMemStore(),
		Agent: newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{
			Model: "a/m1", MaxContextTokens: 32000, CompactThreshold: 0.7,
		}),
		IDs:     &seqIDs{},
		Clock:   fixedClock{testTime},
		Persona: NewPersonaComposer(PromptSpec{Legacy: "GLOBAL", Persona: []string{"@default"}}, RuntimeEnv{}, nil),
		Presets: presets,
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, presets
}

// TestPresetSaveCommand `/preset save <名字>`：当前人格首段 + [[tail]] + 尾段写回，
// 基准绑定 = 当前绑定；空名、@ 开头、缺名字都拒绝且不调用写侧。
func TestPresetSaveCommand(t *testing.T) {
	s, presets := savingPresetSession(t)
	if _, err := handleCmd(s, "preset", "work"); err != nil {
		t.Fatalf("/preset work: %v", err)
	}
	if _, err := handleCmd(s, "preset", "save", "mine"); err != nil {
		t.Fatalf("/preset save mine: %v", err)
	}
	if presets.calls != 1 || presets.savedName != "mine" || presets.savedBase != "work" {
		t.Fatalf("写侧调用 = calls:%d name:%q base:%q", presets.calls, presets.savedName, presets.savedBase)
	}
	if want := "WORK SYSTEM\n[[tail]]\nWORK TAIL"; presets.savedText != want {
		t.Fatalf("保存文本 = %q, want %q", presets.savedText, want)
	}
	if got := s.Current().Settings.Preset; got != "work" {
		t.Fatalf("存为预设不该改当前绑定，got %q", got)
	}
	for _, args := range [][]string{{"save"}, {"save", ""}, {"save", "@bad"}, {"a", "b"}} {
		if _, err := s.execPreset(context.Background(), args); err == nil {
			t.Errorf("args %v 应报错", args)
		}
	}
	if presets.calls != 1 {
		t.Fatalf("非法参数不应调用写侧，calls=%d", presets.calls)
	}
	if err := ValidatePresetName("ok"); err != nil {
		t.Fatalf("合法名被拒: %v", err)
	}
	if PresetModuleName(" mine ") != "preset.mine" {
		t.Fatalf("模块名 = %q", PresetModuleName(" mine "))
	}
}

// TestFallbackDeletedPreset 删除预设后的回落：绑定匹配才改，人格回到全局、尾段清空、
// 绑定清空；未绑定返回 false 且不动树。
func TestFallbackDeletedPreset(t *testing.T) {
	s, _ := presetSession(t)
	ctx := context.Background()
	if changed, err := s.FallbackDeletedPreset(ctx, "work"); err != nil || changed {
		t.Fatalf("未绑定应原样返回: changed=%v err=%v", changed, err)
	}
	if _, err := handleCmd(s, "preset", "work"); err != nil {
		t.Fatalf("/preset work: %v", err)
	}
	changed, err := s.FallbackDeletedPreset(ctx, "work")
	if err != nil || !changed {
		t.Fatalf("回落 = changed:%v err:%v", changed, err)
	}
	if got := personaText(s.Current().Path()[1]); got != "GLOBAL" {
		t.Fatalf("回落人格 = %q, want GLOBAL", got)
	}
	if got := s.Current().PersonaTail; got != "" {
		t.Fatalf("回落尾段 = %q, want 空", got)
	}
	if got := s.Current().Settings.Preset; got != "" {
		t.Fatalf("回落绑定 = %q, want 空", got)
	}
	before := s.Current().Path()[1].ID
	if changed, err := s.FallbackDeletedPreset(ctx, "work"); err != nil || changed {
		t.Fatalf("再次回落应无动作: changed=%v err=%v", changed, err)
	}
	if s.Current().Path()[1].ID != before {
		t.Fatal("未绑定回落不该修订人格节点")
	}
}

// hasAudit 审计行里有没有这一条。
func hasAudit(a *fakeSettingsAudit, want string) bool {
	for _, l := range a.lines {
		if l == want {
			return true
		}
	}
	return false
}
