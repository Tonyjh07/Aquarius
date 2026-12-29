package boot

// settings_context_test.go 上下文管理、常驻注入、图错回写与工具折叠的写读往返
// （UIX 批 2）。这些项都是装配期读，设置页只负责把选择写到磁盘——所以测的是
// 「写进去的形状对不对、读回来是不是同一个值」，不是运行态。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

func writeTemplate(t *testing.T) string {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgPath, []byte(defaultConfig), 0o644); err != nil {
		t.Fatalf("写模板: %v", err)
	}
	return cfgPath
}

func readRaw(t *testing.T, cfgPath string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("读配置: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("解析配置: %v", err)
	}
	return cfg
}

// TestContextManageWriteBack 三档与截断参数写到 context.manage，读回同一组值；
// 常驻注入两项都关时写 context.disabled，两项都开时删键（回到缺省形状）。
func TestContextManageWriteBack(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	turns := 6
	p := uiapi.SettingsPatch{
		Theme:      "system", // 模板键照写，避免其它段被清空
		ContextSet: true, ContextMode: "truncate", ContextStrategy: "tool_first",
		ContextKeepTurns: &turns, ContextOffDate: true,
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("写回: %v", err)
	}
	cfg := readRaw(t, cfgPath)
	man, _ := cfg["context"].(map[string]any)["manage"].(map[string]any)
	if man["mode"] != "truncate" {
		t.Errorf("mode = %v, want truncate", man["mode"])
	}
	tr, _ := man["truncate"].(map[string]any)
	if tr["strategy"] != "tool_first" || tr["keep_recent_turns"] != float64(6) {
		t.Errorf("truncate = %v, want strategy tool_first / keep 6", tr)
	}
	disabled, _ := cfg["context"].(map[string]any)["disabled"].([]any)
	if len(disabled) != 1 || disabled[0] != "date_note" {
		t.Errorf("disabled = %v, want [date_note]", disabled)
	}
	snap := readTextSettings(cfgPath)
	if snap.ContextMode != "truncate" || snap.ContextStrategy != "tool_first" ||
		snap.ContextKeepTurns != 6 || !snap.ContextOffDate || snap.ContextOffNote {
		t.Errorf("读回 = %+v", snap)
	}

	// 两项都关 → 都写；都开 → 删键。
	p.ContextOffNote = true
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("两次写回: %v", err)
	}
	if d := readRaw(t, cfgPath)["context"].(map[string]any)["disabled"].([]any); len(d) != 2 {
		t.Errorf("disabled = %v, want 两项", d)
	}
	p.ContextOffNote, p.ContextOffDate, p.ContextKeepTurns = false, false, nil
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("三次写回: %v", err)
	}
	if _, ok := readRaw(t, cfgPath)["context"].(map[string]any)["disabled"]; ok {
		t.Error("两项都开时 context.disabled 应当删掉")
	}
}

// TestContextDisabledPreservesUnmanaged 保存设置不得抹掉未进设置页的关闭位（手写的其它名字原样保留）。
func TestContextDisabledPreservesUnmanaged(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	// 预置手写的 signals 位。
	cfg := readRaw(t, cfgPath)
	ctxSec, _ := cfg["context"].(map[string]any)
	if ctxSec == nil {
		ctxSec = map[string]any{}
		cfg["context"] = ctxSec
	}
	ctxSec["disabled"] = []any{"legacy_flag"}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(cfgPath, data, 0o644); err != nil {
		t.Fatalf("写预置配置: %v", err)
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", ContextSet: true, ContextMode: "truncate", ContextStrategy: "oldest",
		ContextOffNote: true,
	}); err != nil {
		t.Fatalf("写回: %v", err)
	}
	got, _ := readRaw(t, cfgPath)["context"].(map[string]any)["disabled"].([]any)
	if len(got) != 2 || got[0] != "legacy_flag" || got[1] != "note" {
		t.Fatalf("disabled = %v，want [legacy_flag note]", got)
	}
	// 四个开关全开：只留下手写位。
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", ContextSet: true, ContextMode: "truncate", ContextStrategy: "oldest",
	}); err != nil {
		t.Fatalf("二次写回: %v", err)
	}
	got, _ = readRaw(t, cfgPath)["context"].(map[string]any)["disabled"].([]any)
	if len(got) != 1 || got[0] != "legacy_flag" {
		t.Fatalf("全开时 disabled = %v，want [legacy_flag]", got)
	}
}

// TestDiagramRepairWriteBack 关掉写显式 off，打开删键（auto 是缺省）。
func TestDiagramRepairWriteBack(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", DiagramSet: true, DiagramRepairOff: true,
	}); err != nil {
		t.Fatalf("写回: %v", err)
	}
	if got := readTextSettings(cfgPath).DiagramRepairOff; !got {
		t.Error("关掉后读回应为 off")
	}
	if err := persistSettingsTextKeys(cfgPath, uiapi.SettingsPatch{
		Theme: "system", DiagramSet: true, DiagramRepairOff: false,
	}); err != nil {
		t.Fatalf("再写回: %v", err)
	}
	if _, ok := readRaw(t, cfgPath)["ui"].(map[string]any)["diagram"]; ok {
		t.Error("打开后 ui.diagram 应当删掉（回到缺省 auto）")
	}
	if readTextSettings(cfgPath).DiagramRepairOff {
		t.Error("打开后读回应为 auto")
	}
}

// TestDeferRulesWriteBack 界面写的是「MCP 默认折叠 + 例外」：表里恒有 mcp:*，
// 用户手写的其它折叠项原样保留，例外项写 false。
func TestDeferRulesWriteBack(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	p := uiapi.SettingsPatch{
		Theme: "system", DeferSet: true,
		DeferFold:   []string{"builtin:web_fetch"},
		DeferUnfold: []string{"mcp:github:list_issues"},
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("写回: %v", err)
	}
	rules, _ := readRaw(t, cfgPath)["tools"].(map[string]any)["defer"].(map[string]any)
	if rules["mcp:*"] != true {
		t.Errorf("mcp:* = %v, want true", rules["mcp:*"])
	}
	if rules["mcp:github:list_issues"] != false {
		t.Errorf("例外项 = %v, want false", rules["mcp:github:list_issues"])
	}
	if rules["builtin:web_fetch"] != true {
		t.Errorf("自定义折叠项 = %v, want true", rules["builtin:web_fetch"])
	}
	snap := readTextSettings(cfgPath)
	if len(snap.DeferUnfold) != 1 || snap.DeferUnfold[0] != "mcp:github:list_issues" {
		t.Errorf("DeferUnfold = %v", snap.DeferUnfold)
	}
	if len(snap.DeferFold) != 1 || snap.DeferFold[0] != "builtin:web_fetch" {
		t.Errorf("DeferFold = %v", snap.DeferFold)
	}
}

// TestContextPatchRejects 拼错的档位/策略与越界轮数一律拒写——写进去的值必须过得了
// 下次启动的同一条校验。
func TestContextPatchRejects(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	cases := []struct {
		p    uiapi.SettingsPatch
		want string
	}{
		{uiapi.SettingsPatch{Theme: "system", ContextSet: true, ContextMode: "auto", ContextStrategy: "oldest"},
			i18n.Tf("cmd.settings.err.context_mode", "value", "auto")},
		{uiapi.SettingsPatch{Theme: "system", ContextSet: true, ContextMode: "compact", ContextStrategy: "newest"},
			i18n.Tf("cmd.settings.err.context_strategy", "value", "newest")},
		{uiapi.SettingsPatch{Theme: "system", ContextSet: true, ContextMode: "compact", ContextStrategy: "oldest",
			ContextKeepTurns: intp(-1)},
			i18n.Tf("cmd.settings.err.keep_turns", "max", port.SettingsKeepTurnsMax)},
	}
	for _, c := range cases {
		err := persistSettingsTextKeys(cfgPath, c.p)
		if err == nil {
			t.Fatalf("应当拒写: %+v", c.p)
		}
		if err.Error() != c.want {
			t.Errorf("错误 = %q, want %q", err, c.want)
		}
	}
}

func intp(n int) *int { return &n }
