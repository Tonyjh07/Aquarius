package boot

// sessionsettings.go 会话级设置（CFGSC）在装配根的这一半：给内核三件东西。
//
//   - 建会话时物化的那一份（`DefaultSettings`）：profile 解析后的值，从 config 与部署
//     默认档读——**不是从活状态读**，否则「上一个会话选的档」会被静默带进下一个会话。
//   - 部署上限（`PermCeiling`）：`permissions.max`，所有会话的档位都压在这条线以下。
//   - 留痕（`Audit`）：kind=session，一行一个字段。

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/app"
	"github.com/Tonyjh07/Aquarius/internal/boot/logging"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/conversation"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// permissionCeiling 解析部署级档位上限；空 = 不设上限，词表外报因退出。
//
// 上限比默认档还严不是错（「所有会话最多只能 read-only」是合法的部署决定），但它会让
// 新会话一出生就被压一档——所以启动期不报错，由 /settings 与设置页说清生效值。
func (w *wiring) permissionCeiling() (perm.Level, error) {
	raw := ""
	if w.cfg != nil {
		raw = w.cfg.Permissions.Max
	}
	if raw == "" {
		return "", nil
	}
	lv, err := perm.Parse(raw)
	if err != nil {
		return "", err
	}
	return lv, nil
}

// prepareSessionSettings 启动期把「物化的那一份」与部署上限算好（CFGSC）。
//
// 两处都在启动期定下来：前者是「新会话继承什么」（模型名取 config、档位取部署默认档），
// 后者是所有会话都越不过的那条硬线。抽成函数是为了让 run() 守住函数体上限。
func (w *wiring) prepareSessionSettings(manage app.ManageConfig) error {
	ceiling, err := w.permissionCeiling()
	if err != nil {
		return err
	}
	w.settingsDefault = conversation.Settings{
		Model:            port.ModelRef{Provider: w.cfg.Model.primaryName(), Model: w.cfg.Model.Name}.String(),
		Think:            w.cfg.Model.Think,
		Effort:           w.cfg.Model.ReasoningEffort,
		MaxContextTokens: w.maxContextBudget(),
		CompactThreshold: manage.Threshold,
	}
	w.permCeiling = newLevelHolder(ceiling)
	// PERM：上限非空时把磁盘上仍超过上限的会话存储钳到上限并留痕，避免以后放宽时
	// 未打开的会话自动变宽。失败只告警，不阻断启动。
	if ceiling != "" {
		if err := w.enforceStoredCeilings(context.Background(), "", ceiling, nil); err != nil {
			w.note(logging.LevelWarn, logging.Perm, "log.perm.ceiling_enforce_failed",
				"log.act.enforced", "id", "", "err", err)
		}
	}
	// 配置层面同时写死 always-ask 与无人值守（含被上限压到 always-ask）时没有交互面
	// 可弹确认卡：记一条告警，说明除 think/sleep/ask_user 外的调用都会被拒（D402）。
	def := perm.DefaultLevel
	if w.defLevel != nil {
		def = w.defLevel.Get()
	}
	if ceiling != "" {
		def = perm.Narrower(def, ceiling)
	}
	if def == perm.AlwaysAsk && w.cfg.Permissions.Unattended {
		w.note(logging.LevelWarn, logging.Perm, "log.perm.always_ask_unattended", "log.act.all_but_inert_refused")
	}
	return nil
}

// defaultSettings 建会话时物化进会话文件的那一份（CFGSC）。
//
// 取的都是「部署这一份」：模型名取 config（不是运行态位置），档位取部署默认档（不是活
// 等级），无人值守取 config。这样「新建会话继承什么」始终等于「配置里怎么写的」，
// 与上一个会话当时调到哪里无关。
func (w *wiring) defaultSettings() conversation.Settings {
	d := w.settingsDefault
	if w.defLevel != nil {
		lv := w.defLevel.Get()
		if c := w.permCeilingNow(); c != "" {
			lv = perm.Narrower(lv, c)
		}
		d.Permission = string(lv)
	}
	if w.cfg != nil {
		v := w.cfg.Permissions.Unattended
		d.Unattended = &v
	}
	return d
}

// sessionAudit 实现 app.SessionAudit（kind=session）：会话级设置改动的留痕。
type sessionAudit struct{ w *wiring }

var _ app.SessionAudit = sessionAudit{}

func (a sessionAudit) SessionSetting(id, field, oldValue, newValue, actor, client string) {
	if a.w.audit == nil {
		return
	}
	a.w.audit.SessionSetting(id, field, oldValue, newValue, actor, client)
}

// auditActor 留痕里的「谁改的」：本版只有本机用户一种。
const auditActor = "user"

// actorAttribution 留痕的 Actor/Client 两个字段（`user` + 前端类型）。
func (w *wiring) actorAttribution() (string, string) {
	client := ""
	if w.cfg != nil {
		client = w.cfg.UI.Kind
	}
	return auditActor, client
}

// ── 设置窗「本会话」页（CFGSC 的界面那一半） ───────────────────────────────

// sessionSettingsAdmin 设置窗「本会话」页的读写面：读的是**活会话**的生效值，写走
// SetSessionSettingsHot（立即生效，落盘交给会话 goroutine，与输入栏 chip 同一条路径）。
//
// 不走命令通道：命令的反馈进转写区，而这一页改的是「下一轮怎么跑」，用户不该为此在对话
// 里多出一行 `/model xxx` 的回执；写失败也要当场红字说明，不能只在转写区闪一下。
type sessionSettingsAdmin struct{ w *wiring }

var _ uiapi.SessionSettingsAdmin = sessionSettingsAdmin{}

func (a sessionSettingsAdmin) View() uiapi.SessionSettingsView {
	sess := a.w.sessPtr.Load()
	if sess == nil {
		return uiapi.SessionSettingsView{} // 还没有会话（启动早期）：页面只画一行说明
	}
	own, eff, def := sess.SettingsNow(), sess.EffectiveSettings(), a.w.defaultSettings()
	v := uiapi.SessionSettingsView{
		Wired:               true,
		Model:               own.Model,
		ModelHint:           sessHint(own.Model, def.Model, eff.Model),
		Think:               sessTri(own.Think),
		ThinkHint:           sessHint(sessTri(own.Think), sessTri(def.Think), sessThinkText(eff.Think)),
		Effort:              own.Effort,
		EffortHint:          sessHint(own.Effort, def.Effort, eff.Effort),
		Permission:          own.Permission,
		PermHint:            sessPermHint(own, def, eff),
		Unattended:          sessTri(own.Unattended),
		UnattHint:           sessHint(sessTri(own.Unattended), sessTri(def.Unattended), sessOnOffText(eff.Unattended)),
		EffectivePermission: eff.Permission.String(),
		EffectiveUnattended: eff.Unattended,
		MaxCtx:              sessTokens(own.MaxContextTokens),
		MaxCtxHint:          sessBudgetHint(own, def, eff),
		Threshold:           sessRatio(own.CompactThreshold),
		ThreshHint:          sessHint(sessRatio(own.CompactThreshold), sessRatio(def.CompactThreshold), sessRatio(eff.Threshold)),
		Preset:              own.Preset,
		SessionID:           string(sess.LiveID()),
	}
	if eff.PermCeiling != "" {
		v.Ceiling = i18n.Tf("ui.page.session.ceiling", "level", eff.PermCeiling.String())
	}
	v.PresetHint = a.presetHint(own.Preset)
	return v
}

// presetHint 预设绑定状态与可用名（本会话页只读展示；切换走 /preset 命令通道）。
func (a sessionSettingsAdmin) presetHint(name string) string {
	names := []string{}
	if a.w.presetLive != nil {
		names = a.w.presetLive.Names()
	}
	list := strings.Join(names, ", ")
	if name == "" {
		return i18n.Tf("ui.page.session.preset_global", "names", list)
	}
	return i18n.Tf("ui.page.session.preset_bound", "name", name, "names", list)
}

// Patch 界面提交一次会话级改动（nil 字段 = 不动）。数值在界面侧是文本，这里解析。
func (a sessionSettingsAdmin) Patch(p uiapi.SessionSettingsPatch) error {
	sess := a.w.sessPtr.Load()
	if sess == nil {
		return errors.New(i18n.T("ui.page.session.unwired"))
	}
	ap, err := sessionPatchOf(p)
	if err != nil {
		return err
	}
	return sess.SetSessionSettingsHot(ap)
}

// sessionPatchOf 界面提交 → 内核提交（两层的形状各一份，见 uiapi.SessionSettingsPatch）。
func sessionPatchOf(p uiapi.SessionSettingsPatch) (app.SessionSettingsPatch, error) {
	ap := app.SessionSettingsPatch{
		Model: p.Model, Think: p.Think, Effort: p.Effort,
		Permission: p.Permission, Unattended: p.Unattended,
	}
	if p.MaxCtx != nil {
		n, err := parseTokenText(*p.MaxCtx)
		if err != nil {
			return ap, err
		}
		ap.MaxCtxTokens = n
	}
	if p.Threshold != nil {
		f, err := parseRatioText(*p.Threshold)
		if err != nil {
			return ap, err
		}
		ap.Threshold = f
	}
	return ap, nil
}

// parseTokenText 上下文上限的输入文本 → 数值：空 = 跟随默认（0）；词法错就报因，
// 不静默当 0——用户敲错一个数，最坏的结果是他以为上限收紧了。
func parseTokenText(s string) (*int, error) {
	v := strings.TrimSpace(s)
	n := 0
	if v != "" {
		got, err := strconv.Atoi(v)
		if err != nil || got < 0 {
			return nil, errors.New(i18n.Tf("ui.page.session.err.budget", "value", v))
		}
		n = got
	}
	return &n, nil
}

// parseRatioText 压缩阈值的输入文本 → 比例（空 = 跟随默认）。取值范围由内核校验
// （与 `/settings compact` 同一套规则，两处不许各判一套）。
func parseRatioText(s string) (*float64, error) {
	v := strings.TrimSpace(s)
	f := 0.0
	if v != "" {
		got, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, errors.New(i18n.Tf("ui.page.session.err.compact", "value", v))
		}
		f = got
	}
	return &f, nil
}

// sessHint 一项值的身世，三种说法（都对得上用户能验证的事实）：
//
//   - **跟随默认**：会话里这一项是空的，值实时取 profile，连同当前值一起说出来——只写
//     「跟随默认」等于让用户自己去别的页找那个数到底是多少。
//   - **建会话时抄来的**：物化那一份与默认值恰好相等。这时**不能**说「跟随默认」——
//     物化之后它并不会跟着 profile 变，说成跟随就是在承诺一件不会发生的事。
//   - **本会话**：与默认值不同，用户自己改过（或别处改过）。
//
// own / def / effective 都是**控制值**（"" 表示跟随、三态用 "on"/"off"），与控件里显示的
// 那一份同源，比较才不会出现「控件说 A、说明说 B」。
//
// 判据是 own 是否为空，**不是**内核报的来源：预算与阈值「只能收紧」，没收紧时内核把来源报成
// 默认（生效值确实等于默认），但那与「这一项没设」不是一回事——控件里明明白白填着一个数。
func sessHint(own, def, effective string) string {
	switch {
	case own == "":
		if effective == "" {
			effective = i18n.T("ui.common.unset")
		}
		return i18n.Tf("ui.page.session.from_default", "value", effective)
	case own == def:
		return i18n.T("ui.page.session.from_materialized")
	}
	return i18n.T("ui.page.session.from_session")
}

// sessPermHint 权限档那一行的来源：被部署上限压下来时说的是「你要的是这档、实际这档」，
// 而不是含糊的「已生效」——这是本页唯一一处「设了却不完全照办」的地方。
func sessPermHint(own, def conversation.Settings, eff app.EffectiveSettings) string {
	if own.Permission != "" && own.Permission != eff.Permission.String() {
		return i18n.Tf("ui.page.session.perm_clamped",
			"want", own.Permission, "got", eff.Permission.String())
	}
	return sessHint(own.Permission, def.Permission, eff.Permission.String())
}

// sessBudgetHint 预算那一行的来源：预算只能收紧不能放宽，所以「设了一个更大的数」不会
// 生效——这种情况要明说，否则用户会以为上限没记住。
func sessBudgetHint(own, def conversation.Settings, eff app.EffectiveSettings) string {
	if own.MaxContextTokens > 0 && eff.MaxCtxFrom != app.ScopeSession {
		return i18n.Tf("ui.page.session.budget_tight", "value", sessTokens(eff.MaxCtxTokens))
	}
	return sessHint(sessTokens(own.MaxContextTokens), sessTokens(def.MaxContextTokens),
		sessTokens(eff.MaxCtxTokens))
}

// sessTri 三态布尔 → 控制值（"" = 跟随默认 / "on" / "off"）。
func sessTri(p *bool) string {
	if p == nil {
		return ""
	}
	return sessOnOff(*p)
}

// sessThinkText 生效的思考开关 → 说明里那句话（nil = 未设）。
func sessThinkText(p *bool) string {
	if p == nil {
		return ""
	}
	return sessOnOffText(*p)
}

// sessOnOffText 布尔 → 人话（说明里用；控制值用 sessOnOff，两者不能混）。
func sessOnOffText(v bool) string {
	if v {
		return i18n.T("ui.page.session.on")
	}
	return i18n.T("ui.page.session.off")
}

// sessOnOff 布尔 → 控制值（与 app 侧 patch 词表同一套词）。
func sessOnOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

// sessTokens 数值 → 控制值文本（0 = 跟随默认 → 空串，界面留空即此值）。
func sessTokens(v int) string {
	if v <= 0 {
		return ""
	}
	return strconv.Itoa(v)
}

// sessRatio 比例 → 控制值文本（0 = 跟随默认 → 空串）；%g 往返一致。
func sessRatio(v float64) string {
	if v <= 0 {
		return ""
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
