package app

// settings.go 会话级设置（CFGSC）：三层里的中间那层——部署 / **会话** / 客户端。
//
// 要解决的问题只有一个：改设置现在只对新会话生效（设置窗那句「Changes apply to new
// sessions only」），单会话时这只是迟钝，多会话下就变成「想改哪个会话就得新建一个」。
// 既然 agent = 会话，配置就得能跟着会话走。
//
// 三条规则（分层见 docs/configuration.md）：
//
//   - **物化**：建会话时把 profile 的这几项拷进会话，之后不随 profile 变动。稀疏覆盖
//     （只存改过的项、其余实时读 profile）看着省，代价恰好是用户要避免的那件事——改一次
//     全局默认就静默改了所有在跑的会话。
//   - **只在会话级**：改本会话的设置不写 config、不动别的会话，立即在下一轮生效。
//     这些字段一个字节都不进上下文，所以不掉前缀缓存、不换分支。
//   - **天花板是硬的**：部署级 `permissions.max` 压住所有会话的档位，上下文预算只能收紧
//     不能放宽。物化副本再旧也越不过它——那不是「缺同步」，是「缺上限」。
//
// 与 mode.go 同形（同样的 adopt 挂钩、同样的热路径 + 待写指针），理由也一样：`s.cur = c`
// 散在十几处，会话级旋钮统一在 adopt 里带过来，新增切换路径才不会漏。

import (
	"context"
	"errors"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

// SettingsScope 一项设置的值从哪一层来。
type SettingsScope string

const (
	// ScopeSession 本会话自己的值（建会话时物化，或会话内改过）。
	ScopeSession SettingsScope = "session"
	// ScopeDefault 跟随 profile 的当前值（用户显式把这一项改回「跟随默认」）。
	ScopeDefault SettingsScope = "default"
)

// EffectiveSettings 当前会话的实际取值与来源（命令面与设置窗都读这一份）。
//
// 值都是**裁决之后**的：权限档已经过部署上限，上下文预算已经过模型窗口与全局上限。
// 只报请求值不报裁决值会让用户以为自己的设置没生效。
type EffectiveSettings struct {
	Model      string
	ModelFrom  SettingsScope
	Think      *bool
	ThinkFrom  SettingsScope
	Effort     string
	EffortFrom SettingsScope
	Permission perm.Level
	PermFrom   SettingsScope
	// PermCeiling 部署级上限；空 = 不设上限。会话请求的档位比它宽时，Permission 会
	// 被压到它，而 PermFrom 仍是 Session——「你选的是 full-access，但上限是 strict」
	// 这句话必须能说出来。
	PermCeiling   perm.Level
	Unattended    bool
	UnattFrom     SettingsScope
	MaxCtxTokens  int
	MaxCtxFrom    SettingsScope
	Threshold     float64
	ThresholdFrom SettingsScope
	// Preset 本会话绑定的提示词预设名；空 = 跟随全局（PRESET）。
	Preset     string
	PresetFrom SettingsScope
}

// SessionSettingsPatch 一次会话级改动：nil 字段 = 不动这一项。
//
// 指针是必需的：这些字段的零值本身就是合法语义（「跟随默认」与「改成 0」在预算上
// 不是一回事），用值类型就分不出「没提交」与「提交了零值」。
type SessionSettingsPatch struct {
	// Model 模型名（`provider/model` 或裸名）；"" = 跟随默认。
	Model *string
	// Think 三态："on" / "off" / ""（跟随默认）。
	Think *string
	// Effort minimal/low/medium/high；"" = 跟随默认。
	Effort *string
	// Permission 四档；"" = 跟随默认（仍受部署上限约束）。
	Permission *string
	// Unattended "on" / "off" / ""（跟随默认）。
	Unattended *string
	// MaxCtxTokens 上下文上限；0 = 跟随默认。只会被压到不高于默认值。
	MaxCtxTokens *int
	// Threshold 压缩阈值比例（0,1）；0 = 跟随默认。
	Threshold *float64
	// Preset 提示词预设名；"" = 跟随全局。
	Preset *string
}

// DefaultSettings 建会话时物化进 `settings` 的那一份（profile 侧解析后的值）。
//
// 由装配根给：这些值散在 config 与运行态（活权限档、模型窗口）里，app 不认识它们从哪来。
// 会在建会话与解析「跟随默认」时各调一次——后者必须现取，因为设置窗能在跑着的时候改
// profile，而「跟随默认」的语义就是「按现在那份」。
type DefaultSettings func() conversation.Settings

// settingsNow 解析「跟随默认」那一份。
//
// 未接线（测试与最小装配）时用 Agent 的启动值兜底——直接给零值会把模型清成空串，
// 「没接装配根」就变成「模型名没了」，那是测试里最先炸的地方。
func (s *Session) settingsNow() conversation.Settings {
	if s.defaultSettings == nil {
		return conversation.Settings{
			Model: s.agent.baseModel, Think: s.agent.cfg.Think, Effort: s.agent.cfg.ReasoningEffort,
			MaxContextTokens: s.agent.baseMaxCtx, CompactThreshold: s.agent.baseThreshold,
		}
	}
	return s.defaultSettings()
}

// EffectiveSettings 当前生效的会话级设置（命令面与界面读它；线程安全——值来自原子快照）。
func (s *Session) EffectiveSettings() EffectiveSettings {
	return s.resolve(s.liveSettings())
}

// SettingsNow 当前会话自己那份设置（不含「跟随默认」的解析）。
//
// 与 EffectiveSettings 的差别是「请求值 vs 裁决值」：控制面要显示会话存储里的值。
// 权限档在提交时已经按部署上限钳制，存的就是实际生效档；预算等其余字段仍以
// EffectiveSettings 的裁决值为准。
func (s *Session) SettingsNow() conversation.Settings { return s.liveSettings() }

// liveSettings 当前的会话级设置值。
//
// 为什么不在 `s.cur.Settings` 上读：界面 goroutine 与主循环同时存在，读会话对象上的普通
// 字段是数据竞争。这里走一份原子快照（每次改设置与 adopt 时整份换掉），落盘仍由会话
// goroutine 写 `s.cur.Settings`。
func (s *Session) liveSettings() conversation.Settings {
	if p := s.settingsLive.Load(); p != nil {
		return *p
	}
	return conversation.Settings{}
}

// resolve 会话值 ⊕ 默认值 → 生效值 + 来源（外加两处裁决：权限上限、预算只能收紧）。
func (s *Session) resolve(st conversation.Settings) EffectiveSettings {
	d := s.settingsNow()
	var r EffectiveSettings

	r.Model, r.ModelFrom = st.Model, ScopeSession
	if r.Model == "" {
		r.Model, r.ModelFrom = d.Model, ScopeDefault
	}
	r.Think, r.ThinkFrom = st.Think, ScopeSession
	if r.Think == nil {
		r.Think, r.ThinkFrom = d.Think, ScopeDefault
	}
	r.Effort, r.EffortFrom = st.Effort, ScopeSession
	if r.Effort == "" {
		r.Effort, r.EffortFrom = d.Effort, ScopeDefault
	}

	r.Permission, r.PermFrom = perm.Level(st.Permission), ScopeSession
	if st.Permission == "" {
		r.Permission, r.PermFrom = perm.Level(d.Permission), ScopeDefault
	}
	if r.Permission == "" {
		r.Permission = perm.DefaultLevel
	}
	r.PermCeiling = s.permCeilingNow()
	if r.PermCeiling != "" {
		r.Permission = perm.Narrower(r.Permission, r.PermCeiling)
	}

	r.Unattended, r.UnattFrom = false, ScopeSession
	switch {
	case st.Unattended != nil:
		r.Unattended = *st.Unattended
	case d.Unattended != nil:
		r.Unattended, r.UnattFrom = *d.Unattended, ScopeDefault
	default:
		r.UnattFrom = ScopeDefault
	}

	r.MaxCtxTokens, r.MaxCtxFrom = d.MaxContextTokens, ScopeDefault
	if st.MaxContextTokens > 0 && st.MaxContextTokens < r.MaxCtxTokens {
		r.MaxCtxTokens, r.MaxCtxFrom = st.MaxContextTokens, ScopeSession
	}
	r.Threshold, r.ThresholdFrom = d.CompactThreshold, ScopeDefault
	if st.CompactThreshold > 0 {
		r.Threshold, r.ThresholdFrom = st.CompactThreshold, ScopeSession
	}
	r.Preset, r.PresetFrom = st.Preset, ScopeSession
	if r.Preset == "" {
		r.PresetFrom = ScopeDefault
	}
	return r
}

// applyResolved 把生效值落到活的 Agent 与权限面上（不开销、不写盘）。
//
// 顺序按「谁会立刻被读到」排：先整份存进 s.eff（权限档与无人值守读它，工具判定下一次
// 调用就按新档），预算与阈值随后（下一次装配读），模型与推理参数最后（下一轮请求读）。
func (s *Session) applyResolved(r EffectiveSettings) {
	s.eff.Store(&r)
	s.agent.setBudget(r.MaxCtxTokens, r.Threshold)
	s.applyModel(r.Model)
	s.agent.setThink(r.Think)
	s.agent.setEffort(r.Effort)
	s.agent.setUnattended(r.Unattended)
}

// applyModel 决定请求发往哪一家（模型名只是名字，路由在装配根按链头选家）。
//
// 会话记的模型可能已经不可用：provider 从配置里删了、密钥被移走了、端点写错了。这时
// 退回默认模型——带着一个没人接的名字发请求，用户只会拿到一次 400 而看不出为什么。
// 退回只改**运行态与显示**，不改会话里记的那个值：配置修好之后切回该会话就自动恢复，
// 不需要用户再选一次。
func (s *Session) applyModel(name string) {
	if s.modelSwitch == nil {
		s.agent.setModel(name)
		return
	}
	if ref, err := s.modelSwitch.Resolve(name); err == nil {
		s.agent.setModel(ref.Model)
		s.modelSwitch.Apply(ref)
		return
	}
	d := s.settingsNow()
	ref, err := s.modelSwitch.Resolve(d.Model)
	if err != nil {
		s.agent.setModel(name) // 连默认都不可用：原样留着，让请求时的错误说明问题
		return
	}
	s.agent.setModel(ref.Model)
	s.modelSwitch.Apply(ref)
	st := s.liveSettings()
	st.Model = ""
	s.settingsLive.Store(&st)
}

// applySettings 切会话时把它的设置带过来（adopt 调用）。
func (s *Session) applySettings(st conversation.Settings) {
	st = st.Clone()
	s.settingsLive.Store(&st)
	s.applyResolved(s.resolve(st))
}

// paintSettings 记下新的会话级设置并立即生效；不落盘（落盘由调用方决定）。
func (s *Session) paintSettings(st conversation.Settings) EffectiveSettings {
	st = st.Clone()
	s.settingsLive.Store(&st)
	r := s.resolve(st)
	s.applyResolved(r)
	return r
}

// SetSessionSettings 会话内改设置：先落盘再生效，与 /mode 同规则（写不进去就不动运行态）。
//
// 落盘失败时把值改回去：当下看起来改成了、重启又回到旧值，用户会以为「保存被吞了」。
func (s *Session) SetSessionSettings(ctx context.Context, p SessionSettingsPatch) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev := s.cur.Settings.Clone()
	next, err := patchSettings(prev, p, s.permCeilingNow())
	if err != nil {
		return err
	}
	if next.Equal(prev) {
		return nil // 提交的就是现值：不写盘（避免每次确认都刷新 UpdatedAt）
	}
	s.cur.Settings = next
	if err := s.store.Save(ctx, s.cur); err != nil {
		s.cur.Settings = prev
		return wrapSession("err.save_settings", err)
	}
	s.pendingSettings.Store(nil) // 已按这条路径落盘，热路径攒下的待写值作废
	s.paintSettings(next)
	s.auditSettings(prev, next)
	return nil
}

// SetSessionSettingsHot 界面侧的热路径（与 SetModeHot 同一条理由）：立即生效，落盘交给
// 会话 goroutine。
//
// 不能在这里写盘：整树 Save 会遍历节点表，而会话 goroutine 同时可能在 Append 或压缩。
func (s *Session) SetSessionSettingsHot(p SessionSettingsPatch) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev := s.liveSettings()
	next, err := patchSettings(prev, p, s.permCeilingNow())
	if err != nil {
		return err
	}
	if next.Equal(prev) {
		return nil
	}
	s.paintSettings(next)
	s.pendingSettings.Store(&next)
	s.auditSettings(prev, next)
	return nil
}

// ForcePermCeilingHot 运行期换部署上限（PERM）：立即改本会话的生效档并落待写设置。
//
// 三条规则都压在这一处：
//   - 收紧：有效档位超过新上限时，把存储的 permission 直接写成新上限并留审计；原来
//     跟随默认（空串）的也写成显式上限，防止以后放宽自动变宽。
//   - 放宽：只换上限，不把任何会话调宽；旧请求值（或旧上限压住的存储值）会随放宽
//     自动生效的，钉回原来的生效档。
//   - 写盘走待写指针，由会话 goroutine 在下一次排空点落盘（与 SetSessionSettingsHot 同路）。
//
// 返回改动前后的生效档；调用方据生效档变严决定是否通知会话。
func (s *Session) ForcePermCeilingHot(level perm.Level) (oldEff, newEff perm.Level) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	prev := s.liveSettings()
	oldEff = s.resolve(prev).Permission
	s.setPermCeiling(level)
	eff := s.resolve(prev).Permission

	// 放宽导致生效档变宽：钉回旧生效档，绝不自动放宽。
	if perm.Rank(oldEff) >= 0 && perm.Rank(eff) > perm.Rank(oldEff) {
		if prev.Permission == string(oldEff) {
			return oldEff, oldEff
		}
		pin := prev.Clone()
		pin.Permission = string(oldEff)
		s.paintSettings(pin)
		s.pendingSettings.Store(&pin)
		s.auditSettingsAs(prev, pin, "system", "permissions.max")
		return oldEff, oldEff
	}
	// 收紧导致生效档变严：存储写成新上限（原来跟默认或存了更宽档都一样）。
	if eff != oldEff {
		pin := prev.Clone()
		pin.Permission = string(level)
		if pin.Permission == "" {
			pin.Permission = string(eff)
		}
		s.paintSettings(pin)
		s.pendingSettings.Store(&pin)
		s.auditSettingsAs(prev, pin, "system", "permissions.max")
		return oldEff, eff
	}
	return oldEff, eff
}

// FlushSettings 退出收尾：把热路径攒下的设置写进会话（装配根在进程退出前调用）。
func (s *Session) FlushSettings(ctx context.Context) error { return s.flushPendingSettings(ctx) }

// flushPendingSettings 把待写设置落进当前会话；只在会话 goroutine 与退出收尾调用。
// 失败时把值放回待写指针：下一次排空点或退出收尾还有机会再写一次。
func (s *Session) flushPendingSettings(ctx context.Context) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	p := s.pendingSettings.Swap(nil)
	if p == nil {
		return nil
	}
	if p.Equal(s.cur.Settings) {
		return nil
	}
	prev := s.cur.Settings
	s.cur.Settings = p.Clone()
	if ctx == nil || ctx.Err() != nil {
		// 本轮被停止时 ctx 已取消：落盘不随轮次取消，否则「改完设置、按了停止」就丢。
		ctx = context.Background()
	}
	if err := s.store.Save(ctx, s.cur); err != nil {
		s.cur.Settings = prev
		s.pendingSettings.Store(p)
		return wrapSession("err.save_settings", err)
	}
	return nil
}

// patchSettings 把一次提交合进现值（值校验也在这里：词表外一律报用法，不静默落零值）。
//
// ceiling 是部署上限：提交一个比它宽的档位不算错——用户是在请求，写进会话的却是压过
// 之后的档位。不保留越档请求值：上限以后放开时旧请求值会静默自动生效，正撞上「放宽
// 不自动放宽」那条规则。命令面另据请求值与生效值说出「已按上限收紧」。
func patchSettings(cur conversation.Settings, p SessionSettingsPatch, ceiling perm.Level) (conversation.Settings, error) {
	out := cur.Clone()
	if p.Model != nil {
		out.Model = strings.TrimSpace(*p.Model)
	}
	if p.Think != nil {
		switch strings.ToLower(strings.TrimSpace(*p.Think)) {
		case "":
			out.Think = nil
		case "on", "true":
			v := true
			out.Think = &v
		case "off", "false":
			v := false
			out.Think = &v
		default:
			return cur, errors.New(i18n.Tf("think.usage_state", "value", *p.Think))
		}
	}
	if p.Effort != nil {
		v, err := ParseEffort(strings.TrimSpace(*p.Effort))
		if err != nil {
			return cur, err
		}
		out.Effort = v
	}
	if p.Permission != nil {
		raw := strings.TrimSpace(*p.Permission)
		if raw == "" {
			out.Permission = ""
		} else {
			lv, err := perm.Parse(raw)
			if err != nil {
				return cur, err
			}
			if ceiling != "" {
				lv = perm.Narrower(lv, ceiling)
			}
			out.Permission = string(lv)
		}
	}
	if p.Unattended != nil {
		switch strings.ToLower(strings.TrimSpace(*p.Unattended)) {
		case "":
			out.Unattended = nil
		case "on", "true":
			v := true
			out.Unattended = &v
		case "off", "false":
			v := false
			out.Unattended = &v
		default:
			return cur, errors.New(i18n.Tf("session.unattended.usage_state", "value", *p.Unattended))
		}
	}
	if p.MaxCtxTokens != nil {
		v := *p.MaxCtxTokens
		if v < 0 {
			return cur, errors.New(i18n.T("session.settings.err.negative"))
		}
		out.MaxContextTokens = v
	}
	if p.Threshold != nil {
		v := *p.Threshold
		if v != 0 && (v <= 0.1 || v >= 1) {
			return cur, errors.New(i18n.Tf("session.settings.err.threshold", "value", v))
		}
		out.CompactThreshold = v
	}
	if p.Preset != nil {
		out.Preset = strings.TrimSpace(*p.Preset)
	}
	return out, nil
}

// auditSettings 把这一次改动的每个字段各记一条审计（kind=session）。
//
// 为什么按字段拆：权限下放之后，唯一能回答「这个会话为什么放行得比别人宽」的就是这份
// 记录；整份快照一次写进去，读的人还得自己 diff 两份。也不记凭证类东西——这里只有
// 档位、模型名、阈值，没有密钥。
func (s *Session) auditSettings(prev, next conversation.Settings) {
	s.auditSettingsAs(prev, next, s.actor, s.client)
}

// auditSettingsAs 与 auditSettings 同口径，限定归属（上限强制降档记 system / permissions.max）。
func (s *Session) auditSettingsAs(prev, next conversation.Settings, actor, client string) {
	if s.audit == nil {
		return
	}
	id := string(s.LiveID())
	emit := func(field, old, nw string) {
		if old == nw {
			return
		}
		s.audit.SessionSetting(id, field, old, nw, actor, client)
	}
	emit("model", prev.Model, next.Model)
	emit("think", boolText(prev.Think), boolText(next.Think))
	emit("effort", prev.Effort, next.Effort)
	emit("permission", prev.Permission, next.Permission)
	emit("unattended", boolText(prev.Unattended), boolText(next.Unattended))
	emit("max_context_tokens", tokenText(prev.MaxContextTokens), tokenText(next.MaxContextTokens))
	emit("compact_threshold", pctText(prev.CompactThreshold), pctText(next.CompactThreshold))
	emit("preset", prev.Preset, next.Preset)
}

// boolText 三态布尔 → 审计里的字符串（nil 记 "-"，与「显式 false」区分得开）。
func boolText(p *bool) string {
	if p == nil {
		return "-"
	}
	if *p {
		return "on"
	}
	return "off"
}
