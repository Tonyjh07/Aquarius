package app

// settings_test.go 会话级设置（CFGSC）的内核规则：物化、来源解析、部署上限、预算只能收紧、
// 写盘失败回滚、热路径的落盘时机、审计按字段。命令面与界面的测试各在自己那层（
// session_misc_test.go / think_test.go / model_test.go 与 uigui 的「本会话」页）。

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

// fakeSettingsAudit 记下 kind=session 的每一行（字段名 + 新旧值 + 归属）。
type fakeSettingsAudit struct {
	lines   []string
	actors  []string
	clients []string
}

func (a *fakeSettingsAudit) SessionSetting(id, field, oldValue, newValue, actor, client string) {
	a.lines = append(a.lines, field+": "+oldValue+" -> "+newValue)
	a.actors = append(a.actors, actor)
	a.clients = append(a.clients, client)
}

// settingsDefaults 测试用的部署那一份（与 newAgent 的 Config 对齐：32000 / 0.7）。
func settingsDefaults() conversation.Settings {
	return conversation.Settings{
		Model: "a/m1", Effort: "low", Permission: "permissive",
		MaxContextTokens: 32000, CompactThreshold: 0.7,
	}
}

// settingsSession 造一个接线了会话级设置的会话（默认档 + 上限 + 审计三件都接）。
func settingsSession(t *testing.T, store *memStore, ceiling string) (*Session, *fakeSettingsAudit) {
	t.Helper()
	audit := &fakeSettingsAudit{}
	s, err := NewSession(context.Background(), SessionDeps{
		Store: store,
		Agent: newAgent(t, &scriptLLM{t: t}, &recorder{}, Deps{}, Config{
			Model: "a/m1", MaxContextTokens: 32000, CompactThreshold: 0.7,
		}),
		IDs:             &seqIDs{},
		Clock:           fixedClock{testTime},
		DefaultSettings: settingsDefaults,
		PermCeiling:     perm.Level(ceiling),
		Audit:           audit,
		Actor:           "user",
		Client:          "repl",
	})
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	return s, audit
}

// TestSessionMaterializesDefaults 建会话时把部署那一份整份拷进会话（CFGSC 的核心决定）：
// 之后改 profile 不影响它，来源因此是「会话」而不是「跟随默认」。
func TestSessionMaterializesDefaults(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	got := s.Current().Settings
	if got.Model != "a/m1" || got.Effort != "low" || got.Permission != "permissive" ||
		got.MaxContextTokens != 32000 || got.CompactThreshold != 0.7 {
		t.Fatalf("物化副本 = %+v", got)
	}
	eff := s.EffectiveSettings()
	if eff.ModelFrom != ScopeSession {
		t.Fatalf("模型来源 = %v, want 会话（物化之后就不是「跟随」了）", eff.ModelFrom)
	}
	// 预算的来源只在**真的收紧**时才算会话：物化值与默认值相等时，生效值确实等于默认，
	// 内核据实报「默认」——控制面的说明另按「值是否为空」判，见 boot 的 sessHint。
	if eff.MaxCtxFrom != ScopeDefault {
		t.Fatalf("预算来源 = %v, want 默认（没收紧）", eff.MaxCtxFrom)
	}
	if eff.Model != "a/m1" || eff.MaxCtxTokens != 32000 {
		t.Fatalf("生效值 = %+v", eff)
	}
}

// TestSessionSettingsPatchPerField 一次只改提交了的字段，其余原样；改完立即生效。
func TestSessionSettingsPatchPerField(t *testing.T) {
	t.Parallel()
	s, audit := settingsSession(t, newMemStore(), "")
	if err := s.SetSessionSettings(context.Background(), SessionSettingsPatch{
		Model: strp("b/m2"), Effort: strp("high"),
	}); err != nil {
		t.Fatalf("patch: %v", err)
	}
	got := s.Current().Settings
	if got.Model != "b/m2" || got.Effort != "high" {
		t.Fatalf("提交后 = %+v", got)
	}
	if got.Permission != "permissive" || got.MaxContextTokens != 32000 {
		t.Fatalf("未提交的字段被连带改了：%+v", got)
	}
	// 立即生效：Agent 的模型与档位都换了。
	if s.agent.CurrentModel() != "b/m2" || s.agent.CurrentEffort() != "high" {
		t.Fatalf("运行态模型 = %q 档位 = %q", s.agent.CurrentModel(), s.agent.CurrentEffort())
	}
	// 审计按字段：只记真变的那两条。
	if len(audit.lines) != 2 || !strings.Contains(audit.lines[0], "model") {
		t.Fatalf("审计 = %v", audit.lines)
	}
}

// TestSessionSettingsResetFollowsDefault 把一项改回「跟随默认」：会话里存空、值取 profile。
func TestSessionSettingsResetFollowsDefault(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	ctx := context.Background()
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Model: strp("b/m2")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Model: strp("")}); err != nil {
		t.Fatal(err)
	}
	if got := s.Current().Settings.Model; got != "" {
		t.Fatalf("重置后会话里 = %q, want 空（跟随默认）", got)
	}
	eff := s.EffectiveSettings()
	if eff.Model != "a/m1" || eff.ModelFrom != ScopeDefault {
		t.Fatalf("重置后生效值 = %q (%v), want a/m1（默认）", eff.Model, eff.ModelFrom)
	}
}

// TestSessionSettingsCeilingClamps 部署上限是硬的：提交更宽的档位不算错，存储直接钳成
// 上限；不保留越档请求值，之后放宽上限也不会让这一档静默变宽（PERM）。
func TestSessionSettingsCeilingClamps(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "strict")
	if err := s.SetSessionSettings(context.Background(), SessionSettingsPatch{
		Permission: strp("full-access"),
	}); err != nil {
		t.Fatalf("请求比上限宽不是错：%v", err)
	}
	eff := s.EffectiveSettings()
	if eff.Permission != "strict" {
		t.Fatalf("生效档 = %q, want strict（被上限压住）", eff.Permission)
	}
	if eff.PermFrom != ScopeSession {
		t.Fatalf("来源 = %v, want 会话（用户确实设过）", eff.PermFrom)
	}
	if got := s.SettingsNow().Permission; got != "strict" {
		t.Fatalf("会话里记的 = %q, want strict（存储钳到上限）", got)
	}
	if eff.PermCeiling != "strict" {
		t.Fatalf("上限 = %q", eff.PermCeiling)
	}
}

// TestForcePermCeilingHotDowngradesAndPins 运行期收紧上限：越档会话立即降档并把存储写成
// 新上限、留审计；放宽只换上限，被压过的会话不会自动变宽。
func TestForcePermCeilingHotDowngradesAndPins(t *testing.T) {
	t.Parallel()
	s, audit := settingsSession(t, newMemStore(), "")
	ctx := context.Background()
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Permission: strp("full-access")}); err != nil {
		t.Fatal(err)
	}
	audit.lines, audit.actors, audit.clients = nil, nil, nil

	oldEff, newEff := s.ForcePermCeilingHot(perm.Strict)
	if oldEff != perm.FullAccess || newEff != perm.Strict {
		t.Fatalf("收紧结果 = %q → %q", oldEff, newEff)
	}
	if got := s.SettingsNow().Permission; got != "strict" {
		t.Fatalf("存储 = %q, want strict", got)
	}
	if got := s.EffectiveSettings().Permission; got != "strict" {
		t.Fatalf("生效 = %q, want strict", got)
	}
	if len(audit.lines) != 1 || audit.lines[0] != "permission: full-access -> strict" {
		t.Fatalf("审计 = %v", audit.lines)
	}
	if audit.actors[0] != "system" || audit.clients[0] != "permissions.max" {
		t.Fatalf("审计归属 = %s / %s", audit.actors[0], audit.clients[0])
	}

	// 放宽：上限变空，但存储已被钉在 strict，生效档保持 strict，不自动回到 full-access。
	oldEff, newEff = s.ForcePermCeilingHot("")
	if oldEff != perm.Strict || newEff != perm.Strict {
		t.Fatalf("放宽结果 = %q → %q", oldEff, newEff)
	}
	if got := s.SettingsNow().Permission; got != "strict" {
		t.Fatalf("放宽后存储 = %q, want strict", got)
	}
	if got := s.EffectiveSettings().Permission; got != "strict" {
		t.Fatalf("放宽后生效 = %q, want strict", got)
	}
}

// TestForcePermCeilingHotPinsFollowDefault 跟随默认（空串）且默认档越限时，收紧写成显式
// 上限；之后放宽不自动变宽。
func TestForcePermCeilingHotPinsFollowDefault(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	ctx := context.Background()
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Permission: strp("")}); err != nil {
		t.Fatal(err)
	}
	// 默认档是 permissive；收紧到 strict。
	if _, newEff := s.ForcePermCeilingHot(perm.Strict); newEff != perm.Strict {
		t.Fatalf("收紧 = %q", newEff)
	}
	if got := s.SettingsNow().Permission; got != "strict" {
		t.Fatalf("存储 = %q, want strict（不再跟随默认）", got)
	}
	if _, newEff := s.ForcePermCeilingHot(""); newEff != perm.Strict {
		t.Fatalf("放宽后生效 = %q, want strict", newEff)
	}
}

// TestForcePermCeilingHotRelaxPinsWiderStored 上限压住的旧存储值在放宽时会自动生效：
// 必须钉回原来的生效档。
func TestForcePermCeilingHotRelaxPinsWiderStored(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	// 模拟历史数据：存储是 full-access，当前上限是 strict。
	s.setPermCeiling(perm.Strict)
	s.cur.Settings.Permission = "full-access"
	if got := s.EffectiveSettings().Permission; got != "strict" {
		t.Fatalf("前提：生效 = %q, want strict", got)
	}
	oldEff, newEff := s.ForcePermCeilingHot("permissive")
	if oldEff != perm.Strict || newEff != perm.Strict {
		t.Fatalf("放宽结果 = %q → %q", oldEff, newEff)
	}
	if got := s.SettingsNow().Permission; got != "strict" {
		t.Fatalf("存储 = %q, want strict", got)
	}
}

// TestSettingsHotWritesSerialized 并发热写（设置窗改模型/权限与上限热更同时发生）
// 不丢更新：串行化后两类字段都保留，最终权限档也受上限约束。
func TestSettingsHotWritesSerialized(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	ctx := context.Background()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			m := "m" + strconv.Itoa(i)
			if err := s.SetSessionSettingsHot(SessionSettingsPatch{Model: &m}); err != nil {
				t.Errorf("hot model: %v", err)
				return
			}
			eff := "strict"
			if i%2 == 1 {
				eff = "permissive"
			}
			s.ForcePermCeilingHot(perm.Level(eff))
		}
	}()
	for i := 0; i < 50; i++ {
		raw := "strict"
		if i%2 == 0 {
			raw = "full-access"
		}
		if err := s.SetSessionSettingsHot(SessionSettingsPatch{Permission: &raw}); err != nil {
			t.Fatalf("hot permission: %v", err)
		}
	}
	<-done
	if err := s.FlushSettings(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	st := s.SettingsNow()
	if !strings.HasPrefix(st.Model, "m") {
		t.Fatalf("模型更新丢失：%q", st.Model)
	}
	if s.EffectiveSettings().PermCeiling == "" {
		t.Fatal("上限变更丢失：活值不应为空")
	}
	eff := s.EffectiveSettings().Permission
	if ceil := s.EffectiveSettings().PermCeiling; ceil != "" && perm.Rank(eff) > perm.Rank(ceil) {
		t.Fatalf("生效档 %q 越过上限 %q", eff, ceil)
	}
}

// TestSessionSettingsBudgetOnlyTightens 预算与阈值只能收紧：给一个更大的数不生效。
func TestSessionSettingsBudgetOnlyTightens(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	ctx := context.Background()

	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{MaxCtxTokens: ip(40000)}); err != nil {
		t.Fatal(err)
	}
	eff := s.EffectiveSettings()
	if eff.MaxCtxTokens != 32000 || eff.MaxCtxFrom != ScopeDefault {
		t.Fatalf("放宽请求被采纳了：%d (%v)", eff.MaxCtxTokens, eff.MaxCtxFrom)
	}

	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{MaxCtxTokens: ip(8000)}); err != nil {
		t.Fatal(err)
	}
	eff = s.EffectiveSettings()
	if eff.MaxCtxTokens != 8000 || eff.MaxCtxFrom != ScopeSession {
		t.Fatalf("收紧没生效：%d (%v)", eff.MaxCtxTokens, eff.MaxCtxFrom)
	}
	if got := s.agent.maxCtxNow(); got != 8000 {
		t.Fatalf("Agent 预算 = %d, want 8000", got)
	}
	// 阈值不受「只能收紧」限制（它是个比例，不是预算）。
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Threshold: fp(0.9)}); err != nil {
		t.Fatal(err)
	}
	if got := s.EffectiveSettings().Threshold; got != 0.9 {
		t.Fatalf("阈值 = %v, want 0.9", got)
	}
}

// TestSessionSettingsValidation 词表外 / 越界一律报因且不改会话（不静默落零值）。
func TestSessionSettingsValidation(t *testing.T) {
	t.Parallel()
	s, _ := settingsSession(t, newMemStore(), "")
	ctx := context.Background()
	before := s.Current().Settings.Clone()
	for _, p := range []SessionSettingsPatch{
		{Effort: strp("turbo")},
		{Think: strp("maybe")},
		{Unattended: strp("maybe")},
		{Permission: strp("god")},
		{MaxCtxTokens: ip(-1)},
		{Threshold: fp(1.5)},
	} {
		if err := s.SetSessionSettings(ctx, p); err == nil {
			t.Fatalf("非法提交没报错：%+v", p)
		}
	}
	if !s.Current().Settings.Equal(before) {
		t.Fatalf("被拒的提交改了会话：%+v", s.Current().Settings)
	}
}

// TestSessionSettingsSaveFailureRollsBack 写不进盘就不动：当下改成功、重启回到旧值，用户
// 会以为「保存被吞了」。
func TestSessionSettingsSaveFailureRollsBack(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	s, _ := settingsSession(t, store, "")
	before := s.Current().Settings.Clone()
	store.err = errors.New("disk full")
	if err := s.SetSessionSettings(context.Background(), SessionSettingsPatch{Model: strp("b/m2")}); err == nil {
		t.Fatal("写盘失败没有报错")
	}
	if !s.Current().Settings.Equal(before) {
		t.Fatalf("失败后会话值 = %+v, want 回滚", s.Current().Settings)
	}
	if s.EffectiveSettings().Model != "a/m1" {
		t.Fatal("失败后运行态也改了（应保持不变）")
	}
}

// TestSessionSettingsHotDefersSave 热路径：立即生效、当场不写盘，排空一次写好，重复排空
// 不再写第二次（否则每帧一次 Save）。
func TestSessionSettingsHotDefersSave(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	s, _ := settingsSession(t, store, "")
	ctx := context.Background()
	saves := store.saves

	if err := s.SetSessionSettingsHot(SessionSettingsPatch{Effort: strp("high")}); err != nil {
		t.Fatalf("hot: %v", err)
	}
	if s.agent.CurrentEffort() != "high" {
		t.Fatalf("热路径没立即生效：%q", s.agent.CurrentEffort())
	}
	if store.saves != saves {
		t.Fatalf("热路径当场写了盘（saves %d -> %d）", saves, store.saves)
	}
	if got := s.Current().Settings.Effort; got != "low" {
		t.Fatalf("会话文件里的值被当场改了：%q", got)
	}

	if err := s.FlushSettings(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	loaded, err := store.Load(ctx, s.Current().ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Settings.Effort != "high" {
		t.Fatalf("落盘档位 = %q, want high", loaded.Settings.Effort)
	}
	if s.pendingSettings.Load() != nil {
		t.Fatal("落盘后待写值应清空")
	}
	saves = store.saves
	if err := s.FlushSettings(ctx); err != nil || store.saves != saves {
		t.Fatalf("重复排空：err=%v saves=%d，want 只写一次", err, store.saves)
	}
}

// TestSessionSettingsHotFlushSurvivesCancelledContext 按了停止再退出，刚点的设置照样要落盘。
func TestSessionSettingsHotFlushSurvivesCancelledContext(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	s, _ := settingsSession(t, store, "")
	if err := s.SetSessionSettingsHot(SessionSettingsPatch{Permission: strp("read-only")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.FlushSettings(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	loaded, err := store.Load(context.Background(), s.Current().ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Settings.Permission != "read-only" {
		t.Fatalf("落盘档位 = %q", loaded.Settings.Permission)
	}
}

// TestSessionSettingsSameValueIsNoop 提交现值不写盘（避免每次确认都刷新 UpdatedAt）。
func TestSessionSettingsSameValueIsNoop(t *testing.T) {
	t.Parallel()
	store := newMemStore()
	s, audit := settingsSession(t, store, "")
	saves := store.saves
	if err := s.SetSessionSettings(context.Background(), SessionSettingsPatch{Model: strp("a/m1")}); err != nil {
		t.Fatal(err)
	}
	if store.saves != saves {
		t.Fatalf("同值提交写了盘（saves %d -> %d）", saves, store.saves)
	}
	if len(audit.lines) != 0 {
		t.Fatalf("同值提交留了痕：%v", audit.lines)
	}
}

// strp / ip / fp 提交构造的小工具。
func strp(v string) *string { return &v }
func ip(v int) *int         { return &v }
func fp(v float64) *float64 { return &v }
