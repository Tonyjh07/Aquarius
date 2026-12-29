package boot

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

// TestSettingsExtrasRead 读侧：预算 / 桌面操作 / 更新源 / 两个注入开关 / 外部代理限额。
func TestSettingsExtrasRead(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	raw := `{
		"budget": {"currency":"cny","daily":12.5,"session_daily":2,"soft_ratio":0.7},
		"computer": {"enabled":true},
		"update": {"enabled":false,"repo":"https://github.com/acme/aquarius"},
		"context": {"disabled":["signals","plugin_prompt"]},
		"delegate": {"timeout_sec":0,"max_concurrent":5,"max_total":9,"outside_read_max":-1,"terminal":false,"terminal_ask_max":0}
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	s := readTextSettings(cfgPath)
	if s.BudgetCurrency != "CNY" || s.BudgetDaily != 12.5 || s.BudgetSessionDaily != 2 || s.BudgetSoftRatio != 0.7 {
		t.Errorf("budget = %q/%v/%v/%v", s.BudgetCurrency, s.BudgetDaily, s.BudgetSessionDaily, s.BudgetSoftRatio)
	}
	if !s.ComputerEnabled {
		t.Error("computer.enabled 应读为 true")
	}
	if s.UpdateEnabled || s.UpdateRepo != "https://github.com/acme/aquarius" {
		t.Errorf("update = %v/%q", s.UpdateEnabled, s.UpdateRepo)
	}
	if !s.ContextOffSignals || !s.ContextOffPluginPrompt {
		t.Errorf("注入开关 = %v/%v", s.ContextOffSignals, s.ContextOffPluginPrompt)
	}
	if s.DelegateTimeoutSec != 0 || s.DelegateMaxConcurrent != 5 || s.DelegateMaxTotal != 9 ||
		s.DelegateOutsideReadMax != -1 || s.DelegateTerminal || s.DelegateTerminalAskMax != 0 {
		t.Errorf("delegate = %d/%d/%d/%d/%v/%d", s.DelegateTimeoutSec, s.DelegateMaxConcurrent,
			s.DelegateMaxTotal, s.DelegateOutsideReadMax, s.DelegateTerminal, s.DelegateTerminalAskMax)
	}
	// 缺省：预算币种 USD、桌面操作关、更新开、注入开、限额默认。
	empty := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(empty, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	d := readTextSettings(empty)
	if d.BudgetCurrency != "USD" || d.BudgetSoftRatio != 0.8 || d.ComputerEnabled || !d.UpdateEnabled ||
		d.ContextOffSignals || d.ContextOffPluginPrompt ||
		d.DelegateTimeoutSec != 1800 || d.DelegateMaxConcurrent != 2 || d.DelegateMaxTotal != 4 ||
		d.DelegateOutsideReadMax != 8 || !d.DelegateTerminal || d.DelegateTerminalAskMax != 8 {
		t.Errorf("缺省值不对: %+v", d)
	}
}

// TestSettingsExtrasWrite 写侧：一次 patch 写回四段（含两个注入开关），非法值拒写。
func TestSettingsExtrasWrite(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	en := false
	timeout, conc, total, outside, termAsk := 0, 5, 9, -1, 0
	terminal := false
	p := uiapi.SettingsPatch{
		BudgetSet: true, BudgetCurrency: "cny", BudgetDaily: 12.5, BudgetSessionDaily: 2, BudgetSoftRatio: 0.7,
		ComputerSet: true, ComputerEnabled: true,
		UpdateSet: true, UpdateEnabled: &en, UpdateRepo: "https://github.com/acme/aquarius",
		ContextSet: true, ContextMode: "compact", ContextStrategy: "oldest",
		ContextOffSignals: true, ContextOffPluginPrompt: true,
		DelegateLimits: &uiapi.DelegateLimitsPatch{TimeoutSec: &timeout, MaxConcurrent: &conc,
			MaxTotal: &total, OutsideReadMax: &outside, Terminal: &terminal, TerminalAskMax: &termAsk},
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("persist: %v", err)
	}
	data, _ := os.ReadFile(cfgPath)
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	s := readTextSettings(cfgPath)
	if s.BudgetCurrency != "CNY" || s.BudgetDaily != 12.5 || s.BudgetSoftRatio != 0.7 ||
		!s.ComputerEnabled || s.UpdateEnabled || s.UpdateRepo != "https://github.com/acme/aquarius" ||
		!s.ContextOffSignals || !s.ContextOffPluginPrompt ||
		s.DelegateTimeoutSec != 0 || s.DelegateMaxConcurrent != 5 || s.DelegateMaxTotal != 9 ||
		s.DelegateOutsideReadMax != -1 || s.DelegateTerminal || s.DelegateTerminalAskMax != 0 {
		t.Errorf("写后读回不一致: %+v", s)
	}
	// 恢复默认的更新开关时删键；预算瞬时清空（currency 空、soft 0）归一成 USD/0.8。
	on := true
	p2 := uiapi.SettingsPatch{BudgetSet: true, BudgetCurrency: "", BudgetSoftRatio: 0,
		UpdateSet: true, UpdateEnabled: &on, UpdateRepo: ""}
	if err := persistSettingsTextKeys(cfgPath, p2); err != nil {
		t.Fatalf("persist2: %v", err)
	}
	s2 := readTextSettings(cfgPath)
	if s2.BudgetCurrency != "USD" || s2.BudgetSoftRatio != 0.8 || !s2.UpdateEnabled || s2.UpdateRepo != "" {
		t.Errorf("归一/删键不对: %+v", s2)
	}
	// 非法值必须拒写。
	badCases := []uiapi.SettingsPatch{
		{BudgetSet: true, BudgetCurrency: "CNYX", BudgetSoftRatio: 0.8},
		{BudgetSet: true, BudgetCurrency: "USD", BudgetDaily: -1, BudgetSoftRatio: 0.8},
		{BudgetSet: true, BudgetCurrency: "USD", BudgetSoftRatio: 1.5},
		{UpdateSet: true, UpdateRepo: "https://example.com/a/b"},
		{DelegateLimits: &uiapi.DelegateLimitsPatch{TimeoutSec: intPtr(-1)}},
		{DelegateLimits: &uiapi.DelegateLimitsPatch{TimeoutSec: intPtr(90000)}},
		{DelegateLimits: &uiapi.DelegateLimitsPatch{OutsideReadMax: intPtr(-2)}},
	}
	for i, bad := range badCases {
		if err := persistSettingsTextKeys(cfgPath, bad); err == nil {
			t.Errorf("case %d: 非法值应拒写", i)
		}
	}
}

func intPtr(n int) *int { return &n }
