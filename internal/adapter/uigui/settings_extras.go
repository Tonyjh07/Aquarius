package uigui

// settings_extras.go 补齐的部署级配置表单（budget / computer / update / context 两项注入 /
// delegate 限额）的填表、采集、快照回写与重启判断。它们与既有字段共用全局「保存并应用」
// 一次 patch 提交；渲染行在各自页面模块里。
//
// 数值规则：界面侧先把空串与范围拦下（贴同页 hint 的说法），写回侧（boot/settings.go）
// 再按启动期同一套词表权威校验——两层都不依赖对方。

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// fillExtras 快照 → 表单（在 newSettingsForm 的回填段里调用一次）。
func (f *settingsForm) fillExtras(s SettingsSnapshot) {
	cur := strings.ToUpper(strings.TrimSpace(s.BudgetCurrency))
	if cur == "" {
		cur = port.CurrencyUSD
	}
	f.budgetCurrency.SetText(cur)
	f.budgetDaily.SetText(floatOrEmpty(s.BudgetDaily))
	f.budgetSessionDaily.SetText(floatOrEmpty(s.BudgetSessionDaily))
	soft := s.BudgetSoftRatio
	if soft == 0 {
		soft = 0.8
	}
	f.budgetSoftRatio.SetText(fmt.Sprintf("%g", soft))
	f.compOn.Value = s.ComputerEnabled
	f.updEnabled.Value = s.UpdateEnabled
	f.updRepo.SetText(s.UpdateRepo)
	f.ctxSignalsOn.Value = !s.ContextOffSignals
	f.ctxPlugPromptOn.Value = !s.ContextOffPluginPrompt
	f.dlTimeout.SetText(strconv.Itoa(s.DelegateTimeoutSec))
	f.dlConc.SetText(strconv.Itoa(s.DelegateMaxConcurrent))
	f.dlTotal.SetText(strconv.Itoa(s.DelegateMaxTotal))
	f.dlOutside.SetText(strconv.Itoa(s.DelegateOutsideReadMax))
	f.dlTerminal.Value = s.DelegateTerminal
	f.dlAsk.SetText(strconv.Itoa(s.DelegateTerminalAskMax))
}

func floatOrEmpty(v float64) string {
	if v == 0 {
		return ""
	}
	return fmt.Sprintf("%g", v)
}

// extrasPatch 采集补缺口字段进 patch（所有 Set 位恒真：整表单保存一次提交）。
func (f *settingsForm) extrasPatch(p *SettingsPatch) error {
	p.BudgetSet = true
	cur := strings.ToUpper(strings.TrimSpace(f.budgetCurrency.Text()))
	if cur == "" {
		cur = port.CurrencyUSD
	}
	if !isCurrencyText(cur) {
		return errors.New(i18n.T("ui.settings.err.budget_currency"))
	}
	daily, err := parseBudgetAmount(f.budgetDaily.Text())
	if err != nil {
		return err
	}
	sess, err := parseBudgetAmount(f.budgetSessionDaily.Text())
	if err != nil {
		return err
	}
	soft := 0.8
	if v := strings.TrimSpace(f.budgetSoftRatio.Text()); v != "" {
		n, perr := strconv.ParseFloat(v, 64)
		if perr != nil || math.IsNaN(n) || n <= 0 || n > 1 {
			return errors.New(i18n.T("ui.settings.err.budget_soft"))
		}
		soft = n
	}
	p.BudgetCurrency, p.BudgetDaily, p.BudgetSessionDaily, p.BudgetSoftRatio = cur, daily, sess, soft

	p.ComputerSet = true
	p.ComputerEnabled = f.compOn.Value

	p.UpdateSet = true
	en := f.updEnabled.Value
	p.UpdateEnabled = &en
	p.UpdateRepo = strings.TrimSpace(f.updRepo.Text())

	timeout, err := parseIntExtra(f.dlTimeout.Text(), int(port.DefaultDelegateTimeout/time.Second), 0,
		int(port.MaxDelegateTimeout/time.Second), "ui.settings.err.delegate_timeout")
	if err != nil {
		return err
	}
	conc, err := parseIntExtra(f.dlConc.Text(), port.DefaultDelegateMaxConcurrent, 0, 0, "ui.settings.err.delegate_conc")
	if err != nil {
		return err
	}
	total, err := parseIntExtra(f.dlTotal.Text(), port.DefaultDelegateMaxTotal, 0, 0, "ui.settings.err.delegate_total")
	if err != nil {
		return err
	}
	outside, err := parseIntExtra(f.dlOutside.Text(), port.DefaultDelegateOutsideReadAsks,
		port.DelegateOutsideReadUnlimited, 0, "ui.settings.err.delegate_read")
	if err != nil {
		return err
	}
	ask, err := parseIntExtra(f.dlAsk.Text(), port.DefaultDelegateTerminalAsks,
		port.DelegateTerminalAskUnlimited, 0, "ui.settings.err.delegate_ask")
	if err != nil {
		return err
	}
	term := f.dlTerminal.Value
	p.DelegateLimits = &DelegateLimitsPatch{
		TimeoutSec: &timeout, MaxConcurrent: &conc, MaxTotal: &total,
		OutsideReadMax: &outside, Terminal: &term, TerminalAskMax: &ask,
	}
	return nil
}

// isCurrencyText 三字母 ISO-4217 形态（大小写不敏感，已归一为大写）。
func isCurrencyText(v string) bool {
	if len(v) != 3 {
		return false
	}
	for _, r := range v {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// parseBudgetAmount 预算金额：空 = 0（不设）；否则须为不小于 0 的有限数。
func parseBudgetAmount(raw string) (float64, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0, errors.New(i18n.T("ui.settings.err.budget_amount"))
	}
	return n, nil
}

// parseIntExtra 可留空的整数字段：空 = def；否则须落在 [min, max]（max=0 表示只有下限）。
func parseIntExtra(raw string, def, min, max int, errKey string) (int, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || (max > 0 && n > max) {
		return 0, errors.New(i18n.T(errKey))
	}
	return n, nil
}

// extrasRestartNeeded 这些字段都是装配期读的配置：任一项变了都提示重启生效。
func extrasRestartNeeded(p SettingsPatch, snap SettingsSnapshot) bool {
	if p.BudgetSet && (strings.ToUpper(strings.TrimSpace(p.BudgetCurrency)) != normCurrencyText(snap.BudgetCurrency) ||
		p.BudgetDaily != snap.BudgetDaily || p.BudgetSessionDaily != snap.BudgetSessionDaily ||
		p.BudgetSoftRatio != normSoftRatio(snap.BudgetSoftRatio)) {
		return true
	}
	if p.ComputerSet && p.ComputerEnabled != snap.ComputerEnabled {
		return true
	}
	if p.UpdateSet && ((p.UpdateEnabled != nil && *p.UpdateEnabled != snap.UpdateEnabled) ||
		strings.TrimSpace(p.UpdateRepo) != strings.TrimSpace(snap.UpdateRepo)) {
		return true
	}
	if d := p.DelegateLimits; d != nil {
		if (d.TimeoutSec != nil && *d.TimeoutSec != snap.DelegateTimeoutSec) ||
			(d.MaxConcurrent != nil && *d.MaxConcurrent != snap.DelegateMaxConcurrent) ||
			(d.MaxTotal != nil && *d.MaxTotal != snap.DelegateMaxTotal) ||
			(d.OutsideReadMax != nil && *d.OutsideReadMax != snap.DelegateOutsideReadMax) ||
			(d.Terminal != nil && *d.Terminal != snap.DelegateTerminal) ||
			(d.TerminalAskMax != nil && *d.TerminalAskMax != snap.DelegateTerminalAskMax) {
			return true
		}
	}
	return false
}

// normCurrencyText / normSoftRatio 读侧缺省归一（与 boot/settings.go 同规则：空 = USD，
// 0 = 0.8），用于重启判断与回显基线，避免「快照零值」被当成用户改了值。
func normCurrencyText(v string) string {
	if s := strings.ToUpper(strings.TrimSpace(v)); s != "" {
		return s
	}
	return port.CurrencyUSD
}

func normSoftRatio(v float64) float64 {
	if v == 0 {
		return 0.8
	}
	return v
}

// extrasAfterSave 保存成功后把补缺口字段同步进快照基准（供下次 diff 与回显）。
func extrasAfterSave(out *SettingsSnapshot, p SettingsPatch, snap SettingsSnapshot) {
	out.BudgetCurrency, out.BudgetDaily = normCurrencyText(snap.BudgetCurrency), snap.BudgetDaily
	out.BudgetSessionDaily, out.BudgetSoftRatio = snap.BudgetSessionDaily, normSoftRatio(snap.BudgetSoftRatio)
	out.ComputerEnabled = snap.ComputerEnabled
	out.UpdateEnabled, out.UpdateRepo = snap.UpdateEnabled, snap.UpdateRepo
	out.DelegateTimeoutSec, out.DelegateMaxConcurrent = snap.DelegateTimeoutSec, snap.DelegateMaxConcurrent
	out.DelegateMaxTotal, out.DelegateOutsideReadMax = snap.DelegateMaxTotal, snap.DelegateOutsideReadMax
	out.DelegateTerminal, out.DelegateTerminalAskMax = snap.DelegateTerminal, snap.DelegateTerminalAskMax
	if p.BudgetSet {
		out.BudgetCurrency = p.BudgetCurrency
		out.BudgetDaily, out.BudgetSessionDaily = p.BudgetDaily, p.BudgetSessionDaily
		out.BudgetSoftRatio = p.BudgetSoftRatio
	}
	if p.ComputerSet {
		out.ComputerEnabled = p.ComputerEnabled
	}
	if p.UpdateSet {
		if p.UpdateEnabled != nil {
			out.UpdateEnabled = *p.UpdateEnabled
		}
		out.UpdateRepo = strings.TrimSpace(p.UpdateRepo)
	}
	if d := p.DelegateLimits; d != nil {
		if d.TimeoutSec != nil {
			out.DelegateTimeoutSec = *d.TimeoutSec
		}
		if d.MaxConcurrent != nil {
			out.DelegateMaxConcurrent = *d.MaxConcurrent
		}
		if d.MaxTotal != nil {
			out.DelegateMaxTotal = *d.MaxTotal
		}
		if d.OutsideReadMax != nil {
			out.DelegateOutsideReadMax = *d.OutsideReadMax
		}
		if d.Terminal != nil {
			out.DelegateTerminal = *d.Terminal
		}
		if d.TerminalAskMax != nil {
			out.DelegateTerminalAskMax = *d.TerminalAskMax
		}
	}
}

// computerRow 「工具与 MCP」页的桌面操作开关：关闭时经两次点击确认才打开，打开后显示
// 可直接取消的勾选框；跨页不丢（arm 只在本次确认流程里有效，取消或确认后清掉）。
func (f *settingsForm) computerRow(gtx layout.Context, th *material.Theme) layout.Dimensions {
	if f.compOn.Value || f.snap.ComputerEnabled {
		return f.fieldRow(gtx, th, i18n.T("ui.page.tools.computer_label"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(capCheck(th, &f.compOn, i18n.T("ui.page.tools.computer_check"))),
				layout.Flexed(1, hintBeside(th, i18n.T("ui.page.tools.computer_hint"))),
			)
		})
	}
	return f.fieldRow(gtx, th, i18n.T("ui.page.tools.computer_label"), func(gtx layout.Context) layout.Dimensions {
		if f.compArm {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(paperButton(th, &f.compArmBtn, i18n.T("ui.page.tools.computer_confirm"), paperBtnDanger, true)),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: unit.Dp(8)}.Layout(gtx,
						func(gtx layout.Context) layout.Dimensions {
							return paperButton(th, &f.compCancelBt, i18n.T("ui.page.tools.computer_cancel"), paperBtnSecondary, true)(gtx)
						})
				}),
			)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(paperButton(th, &f.compArmBtn, i18n.T("ui.page.tools.computer_start"), paperBtnSecondary, true)),
			layout.Flexed(1, hintBeside(th, i18n.T("ui.page.tools.computer_hint"))),
		)
	})
}

// handleComputerArm 消费桌面操作开关的确认按钮（toolsPage.Events 调用）。
func (f *settingsForm) handleComputerArm(gtx layout.Context) {
	for f.compArmBtn.Clicked(gtx) {
		if f.compOn.Value {
			continue
		}
		if !f.compArm {
			f.compArm = true
			continue
		}
		f.compArm = false
		f.compOn.Value = true
	}
	for f.compCancelBt.Clicked(gtx) {
		f.compArm = false
	}
}
