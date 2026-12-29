package uigui

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port"
)

// TestExtrasPatch 补齐字段的采集与校验：预算 / 桌面操作 / 更新源 / 外部代理限额。
func TestExtrasPatch(t *testing.T) {
	t.Parallel()
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return fillSnapshot() },
		ApplySettings: func(SettingsPatch) ([]port.Command, error) { return nil, nil }})
	f := newSettingsForm(u)
	f.budgetCurrency.SetText("cny")
	f.budgetDaily.SetText("12.5")
	f.budgetSessionDaily.SetText("2")
	f.budgetSoftRatio.SetText("0.7")
	f.compOn.Value = true
	f.updEnabled.Value = false
	f.updRepo.SetText("https://github.com/acme/aquarius")
	f.dlTimeout.SetText("0")
	f.dlConc.SetText("5")
	f.dlTotal.SetText("9")
	f.dlOutside.SetText("-1")
	f.dlTerminal.Value = false
	f.dlAsk.SetText("0")

	p, err := f.patch()
	if err != nil {
		t.Fatalf("patch: %v", err)
	}
	if !p.BudgetSet || p.BudgetCurrency != "CNY" || p.BudgetDaily != 12.5 || p.BudgetSessionDaily != 2 || p.BudgetSoftRatio != 0.7 {
		t.Errorf("budget = %+v", p)
	}
	if !p.ComputerSet || !p.ComputerEnabled {
		t.Error("computer 未采集")
	}
	if !p.UpdateSet || p.UpdateEnabled == nil || *p.UpdateEnabled || p.UpdateRepo != "https://github.com/acme/aquarius" {
		t.Errorf("update = %+v", p)
	}
	d := p.DelegateLimits
	if d == nil || *d.TimeoutSec != 0 || *d.MaxConcurrent != 5 || *d.MaxTotal != 9 ||
		*d.OutsideReadMax != -1 || *d.Terminal != false || *d.TerminalAskMax != 0 {
		t.Errorf("delegate = %+v", d)
	}
	if !extrasRestartNeeded(p, f.snap) {
		t.Error("改动后应触发重启提示")
	}
	// 非法输入：币种、软线、外部代理负值都在界面侧拦下。
	bad := []struct {
		name string
		set  func(*settingsForm)
	}{
		{"currency", func(x *settingsForm) { x.budgetCurrency.SetText("CN") }},
		{"soft", func(x *settingsForm) { x.budgetSoftRatio.SetText("1.5") }},
		{"timeout", func(x *settingsForm) { x.dlTimeout.SetText("-1") }},
		{"outside", func(x *settingsForm) { x.dlOutside.SetText("-2") }},
	}
	for _, tc := range bad {
		f2 := newSettingsForm(u)
		tc.set(f2)
		if _, err := f2.patch(); err == nil {
			t.Errorf("%s: 非法输入应被拦截", tc.name)
		}
	}
}
