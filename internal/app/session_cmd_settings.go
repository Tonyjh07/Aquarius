package app

// session_cmd_settings.go `/settings`：会话级设置的统一入口（CFGSC）。
//
// 为什么单开一条命令：模型、思考、档位各有各的命令（/model /think /effort /permission
// /unattended），但它们现在都是**同一个块的字段**。没有一张总表，用户看不出「这个会话
// 与默认差在哪」，也看不出某一项是谁定的。报告把七项连来源一起列出来，改设置仍然走各自
// 的命令——一条命令管全部写入只会让 `/model` 这类惯用手势失效。
//
// 两条命令面独有的入口：`budget` 与 `compact`（上下文上限与压缩阈值），它们没有自己的
// 命令，设置窗之外只有这里能改。

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/domain/perm"
)

// settingsFields `/settings reset` 认识的字段名（顺序即报告与报错的列举顺序）。
var settingsFields = []string{
	"model", "think", "effort", "permission", "unattended", "budget", "compact", "preset",
}

// execSettings 实现 /settings：无参列生效值与来源；reset 把某一项（或全部）恢复为跟随
// 默认；budget / compact 改那两项没有专属命令的数值。
func (s *Session) execSettings(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return s.settingsReport(), nil
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "reset":
		return s.resetSettings(ctx, args[1:])
	case "budget":
		return s.setSettingsBudget(ctx, args[1:])
	case "compact":
		return s.setSettingsCompact(ctx, args[1:])
	}
	return "", errors.New(i18n.T("usage.settings"))
}

// settingsReport 七项生效值 + 来源（对齐宽度与 /permission 的矩阵表同一条规则）。
func (s *Session) settingsReport() string {
	e := s.EffectiveSettings()
	var b strings.Builder
	b.WriteString(i18n.T("session.settings.head") + "\n")
	row := func(name, value string, from SettingsScope) {
		fmt.Fprintf(&b, "  %-12s %-22s %s\n", name, value, scopeText(from))
	}
	row(i18n.T("session.settings.name.model"), e.Model, e.ModelFrom)
	row(i18n.T("session.settings.name.think"), thinkText(e.Think), e.ThinkFrom)
	row(i18n.T("session.settings.name.effort"), effortText(e.Effort), e.EffortFrom)
	row(i18n.T("session.settings.name.permission"), e.Permission.String(), e.PermFrom)
	row(i18n.T("session.settings.name.unattended"), onOff(e.Unattended), e.UnattFrom)
	row(i18n.T("session.settings.name.budget"), tokenText(e.MaxCtxTokens), e.MaxCtxFrom)
	row(i18n.T("session.settings.name.compact"), pctText(e.Threshold), e.ThresholdFrom)
	row(i18n.T("session.settings.name.preset"), presetLabel(e.Preset), e.PresetFrom)
	if e.PermCeiling != "" {
		b.WriteString(i18n.Tf("session.settings.ceiling", "level", e.PermCeiling) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// resetSettings 把某一项（或全部）清回「跟随默认」。
func (s *Session) resetSettings(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New(i18n.T("usage.settings_reset"))
	}
	field := strings.ToLower(strings.TrimSpace(args[0]))
	if field == "all" {
		// 预设绑定不是只清标签：等同 /preset global，把人格节点与尾注入段一起换回全局。
		if s.EffectiveSettings().Preset != "" {
			if _, err := s.execPreset(ctx, []string{"global"}); err != nil {
				return "", err
			}
		}
		empty := ""
		var zero int
		var zeroF float64
		p := SessionSettingsPatch{
			Model: &empty, Think: &empty, Effort: &empty, Permission: &empty,
			Unattended: &empty, MaxCtxTokens: &zero, Threshold: &zeroF, Preset: &empty,
		}
		if ok, err := s.confirmComboPatch(ctx, p); err != nil {
			return "", err
		} else if !ok {
			return i18n.T("session.settings.reset_combo_canceled"), nil
		}
		if err := s.SetSessionSettings(ctx, p); err != nil {
			return "", err
		}
		return i18n.T("session.settings.reset_all"), nil
	}
	if field == "preset" {
		if _, err := s.execPreset(ctx, []string{"global"}); err != nil {
			return "", err
		}
		return i18n.Tf("session.settings.reset_done", "field", field), nil
	}
	p, ok := resetPatch(field)
	if !ok {
		return "", errors.New(i18n.Tf("session.settings.reset_unknown", "field", field,
			"fields", strings.Join(settingsFields, ", ")))
	}
	if ok, err := s.confirmComboPatch(ctx, p); err != nil {
		return "", err
	} else if !ok {
		return i18n.T("session.settings.reset_combo_canceled"), nil
	}
	if err := s.SetSessionSettings(ctx, p); err != nil {
		return "", err
	}
	return i18n.Tf("session.settings.reset_done", "field", field), nil
}

// confirmComboPatch 重置把生效态带进「always-ask 与无人值守同开」时先二次确认（D402）；
// 非法补丁交给 SetSessionSettings 自己报错，已经是同开状态也不重复问。
func (s *Session) confirmComboPatch(ctx context.Context, p SessionSettingsPatch) (bool, error) {
	prev := s.SettingsNow()
	next, err := patchSettings(prev, p, s.resolve(prev).PermCeiling)
	if err != nil {
		return true, nil
	}
	cur, n := s.resolve(prev), s.resolve(next)
	if n.Permission != perm.AlwaysAsk || !n.Unattended || (cur.Permission == perm.AlwaysAsk && cur.Unattended) {
		return true, nil
	}
	return s.confirm(ctx, i18n.T("session.combo.always_ask_unattended"))
}

// resetPatch 单字段的「恢复默认」提交；字段名不认识返回 false。
func resetPatch(field string) (SessionSettingsPatch, bool) {
	empty := ""
	zero := 0
	zeroF := 0.0
	switch field {
	case "model":
		return SessionSettingsPatch{Model: &empty}, true
	case "think":
		return SessionSettingsPatch{Think: &empty}, true
	case "effort":
		return SessionSettingsPatch{Effort: &empty}, true
	case "permission":
		return SessionSettingsPatch{Permission: &empty}, true
	case "unattended":
		return SessionSettingsPatch{Unattended: &empty}, true
	case "budget":
		return SessionSettingsPatch{MaxCtxTokens: &zero}, true
	case "compact":
		return SessionSettingsPatch{Threshold: &zeroF}, true
	case "preset":
		return SessionSettingsPatch{Preset: &empty}, true
	}
	return SessionSettingsPatch{}, false
}

// setSettingsBudget `/settings budget <tokens|default>`：本会话的上下文上限。
func (s *Session) setSettingsBudget(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New(i18n.T("usage.settings_budget"))
	}
	raw := strings.ToLower(strings.TrimSpace(args[0]))
	n := 0
	if raw != "default" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			return "", errors.New(i18n.Tf("session.settings.err.tokens", "value", args[0]))
		}
		n = v
	}
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{MaxCtxTokens: &n}); err != nil {
		return "", err
	}
	e := s.EffectiveSettings()
	// 只能收紧：请求比默认值大时会被压回去，这句话必须说，否则用户以为设成了。
	if raw != "default" && e.MaxCtxFrom != ScopeSession {
		return i18n.Tf("session.settings.budget_clamped", "value", tokenText(e.MaxCtxTokens)), nil
	}
	return i18n.Tf("session.settings.budget_set", "value", tokenText(e.MaxCtxTokens)), nil
}

// setSettingsCompact `/settings compact <percent|default>`：本会话的压缩触发比例。
func (s *Session) setSettingsCompact(ctx context.Context, args []string) (string, error) {
	if len(args) != 1 {
		return "", errors.New(i18n.T("usage.settings_compact"))
	}
	raw := strings.ToLower(strings.TrimSpace(args[0]))
	v := 0.0
	if raw != "default" {
		pct, err := strconv.ParseFloat(strings.TrimSuffix(raw, "%"), 64)
		if err != nil || pct <= 0 || pct >= 100 {
			return "", errors.New(i18n.Tf("session.settings.err.pct", "value", args[0]))
		}
		v = pct / 100
	}
	if err := s.SetSessionSettings(ctx, SessionSettingsPatch{Threshold: &v}); err != nil {
		return "", err
	}
	return i18n.Tf("session.settings.compact_set", "value", pctText(s.EffectiveSettings().Threshold)), nil
}

// scopeText 来源的展示词（报告与设置页共用）。
func scopeText(from SettingsScope) string {
	if from == ScopeSession {
		return i18n.T("session.settings.source.session")
	}
	return i18n.T("session.settings.source.default")
}

// thinkText 三态思考 → 展示词；nil = 跟随（此时报告已经取到默认值，这一支只兜底）。
func thinkText(p *bool) string {
	if p == nil {
		return i18n.T("think.state_default")
	}
	return onOff(*p)
}

// effortText 推理档位 → 展示词；空 = 不发送（模型的默认行为）。
func effortText(v string) string {
	if v == "" {
		return i18n.T("think.effort_none")
	}
	return v
}

// tokenText token 数 → 「256000」这种原值（预算是个整数，缩写成 256k 反而不好核对）。
func tokenText(n int) string {
	if n <= 0 {
		return "-"
	}
	return strconv.Itoa(n)
}

// pctText 比例 → 百分比（阈值是给人看的一个小数，报告里写成 70% 才读得出来）。
func pctText(v float64) string {
	if v <= 0 {
		return "-"
	}
	return i18n.Tf("session.settings.pct", "n", v*100)
}
