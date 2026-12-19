package boot

// settings_session_test.go 「对话」「角色」「工具与 MCP」「日志」「常规」五页新入口的
// 写读往返（2026-12-07 收口）：标题生成、时间感知、文档上传、投影开关、世界书、目录
// 预算与恒列名单、日志级别、输入栏三键。都不是运行态，测的是写进磁盘的形状与读回值。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
	"github.com/Tonyjh07/Aquarius/internal/port/uiapi"
)

func boolp(b bool) *bool { return &b }

func strp(s string) *string { return &s }

// TestSessionWriteBack 六组写回与读回的往返：形状对、值相等，且「0 / 空 = 缺省」的
// 语义由删键表达（对应的键不该留在文件里）。
func TestSessionWriteBack(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	// 压缩提示词按相对路径写：相对路径以 config.json 所在目录为基准（与启动期同规则）。
	if err := os.WriteFile(filepath.Join(filepath.Dir(cfgPath), "compact.md"), []byte("自定义提示词"), 0o644); err != nil {
		t.Fatalf("写提示词: %v", err)
	}
	hours, cat := 24, 500
	pinned := []string{"builtin:read_file"}
	p := uiapi.SettingsPatch{
		Theme:        "system",
		TitleEnabled: boolp(false), ClockMode: "tree",
		FilesSet: true, FilesPurpose: "rich_layout_recognition", FilesTTLHours: &hours,
		WarnAt: 0.9, TargetRatio: 0.5, CompactPromptFile: strp("compact.md"),
		CharacterSet: true, CharPreferSystemPrompt: true, CharApplyPostHistory: false,
		CharInjectConstantBook: false, CharInjectExamples: true,
		LoreEnabled: boolp(false), LoreScanDepth: 8, LoreBudgetRatio: 0.2,
		CatalogTokens: &cat, Pinned: &pinned,
		LogLevel: "debug",
		KeysSet:  true, KeySend: "Ctrl+Enter", KeySteer: "", KeyNewline: "Ctrl+J",
	}
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("写回: %v", err)
	}
	cfg := readRaw(t, cfgPath)
	if title, _ := cfg["title"].(map[string]any); title["enabled"] != false {
		t.Errorf("title.enabled = %v, want false", title["enabled"])
	}
	if clock, _ := cfg["clock"].(map[string]any); clock["mode"] != "tree" {
		t.Errorf("clock.mode = %v", clock["mode"])
	}
	files, _ := cfg["files"].(map[string]any)
	if files["purpose"] != "rich_layout_recognition" || files["ttl_seconds"] != float64(24*3600) {
		t.Errorf("files = %v", files)
	}
	ctxSec, _ := cfg["context"].(map[string]any)
	man, _ := ctxSec["manage"].(map[string]any)
	if man["warn_at"] != 0.9 {
		t.Errorf("warn_at = %v", man["warn_at"])
	}
	if tr, _ := man["truncate"].(map[string]any); tr["target_ratio"] != 0.5 {
		t.Errorf("target_ratio = %v", tr["target_ratio"])
	}
	if comp, _ := man["compact"].(map[string]any); comp["prompt_file"] != "compact.md" {
		t.Errorf("prompt_file = %v", comp["prompt_file"])
	}
	chars, _ := cfg["characters"].(map[string]any)
	if chars["prefer_system_prompt"] != true || chars["apply_post_history"] != false ||
		chars["inject_constant_book"] != false || chars["inject_examples"] != true {
		t.Errorf("characters = %v", chars)
	}
	lore, _ := chars["lore"].(map[string]any)
	if lore["enabled"] != false || lore["scan_depth"] != float64(8) || lore["budget_ratio"] != 0.2 {
		t.Errorf("characters.lore = %v", lore)
	}
	ptc, _ := cfg["tools"].(map[string]any)["ptc"].(map[string]any)
	if ptc["catalog_tokens"] != float64(500) {
		t.Errorf("catalog_tokens = %v", ptc["catalog_tokens"])
	}
	if list, _ := ptc["pinned"].([]any); len(list) != 1 || list[0] != "builtin:read_file" {
		t.Errorf("pinned = %v", ptc["pinned"])
	}
	uiSec, _ := cfg["ui"].(map[string]any)
	if uiSec["log_level"] != "debug" {
		t.Errorf("log_level = %v", uiSec["log_level"])
	}
	keys, _ := uiSec["keys"].(map[string]any)
	if keys["send"] != "Ctrl+Enter" || keys["newline"] != "Ctrl+J" {
		t.Errorf("keys = %v", keys)
	}
	if _, ok := keys["steer"]; ok {
		t.Errorf("空键不该落键: %v", keys)
	}

	snap := readTextSettings(cfgPath)
	if snap.TitleEnabled || snap.ClockMode != "tree" || snap.FilesPurpose != "rich_layout_recognition" ||
		snap.FilesTTLHours != 24 || snap.WarnAt != 0.9 || snap.TargetRatio != 0.5 ||
		snap.CompactPromptFile != "compact.md" || !snap.CharPreferSystemPrompt ||
		snap.CharApplyPostHistory || snap.CharInjectConstantBook || !snap.CharInjectExamples ||
		snap.LoreEnabled || snap.LoreScanDepth != 8 || snap.LoreBudgetRatio != 0.2 ||
		snap.CatalogTokens != 500 || len(snap.Pinned) != 1 || snap.LogLevel != "debug" ||
		snap.KeySend != "Ctrl+Enter" || snap.KeyNewline != "Ctrl+J" {
		t.Errorf("读回 = %+v", snap)
	}

	// 三键全空 = 删掉整段（「键缺失 = 用缺省」只能靠删键表达）。
	p.KeysSet, p.KeySend, p.KeyNewline = true, "", ""
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("清空三键: %v", err)
	}
	uiSec, _ = readRaw(t, cfgPath)["ui"].(map[string]any)
	if _, ok := uiSec["keys"]; ok {
		t.Error("三键全空时 ui.keys 应当删掉")
	}

	// 压缩提示词清空 = 删键（回到内置模板）。
	p.CompactPromptFile = strp("")
	if err := persistSettingsTextKeys(cfgPath, p); err != nil {
		t.Fatalf("清空提示词: %v", err)
	}
	ctxMap, _ := readRaw(t, cfgPath)["context"].(map[string]any)
	manMap, _ := ctxMap["manage"].(map[string]any)
	compMap, _ := manMap["compact"].(map[string]any)
	if _, ok := compMap["prompt_file"]; ok {
		t.Errorf("清空后 prompt_file 仍在: %v", compMap)
	}
}

// TestSessionPatchRejects 词表外与越界的值一律拒写——存得进去的必须过得了下次启动。
func TestSessionPatchRejects(t *testing.T) {
	t.Parallel()
	cfgPath := writeTemplate(t)
	badTTL, badCat := port.SettingsFilesTTLHoursMax+1, port.SettingsCatalogTokensMax+1
	cases := []struct {
		name string
		p    uiapi.SettingsPatch
		want string
	}{
		{"clock", uiapi.SettingsPatch{Theme: "system", ClockMode: "auto"},
			i18n.Tf("cmd.config.err.clock_mode", "value", `"auto"`)},
		{"files-purpose", uiapi.SettingsPatch{Theme: "system", FilesSet: true, FilesPurpose: "ocr"},
			i18n.Tf("cmd.config.files.bad_purpose", "value", "ocr")},
		{"files-ttl", uiapi.SettingsPatch{Theme: "system", FilesSet: true, FilesPurpose: "text_recognition",
			FilesTTLHours: &badTTL},
			i18n.Tf("cmd.config.files.bad_ttl", "value", badTTL*3600)},
		{"warn", uiapi.SettingsPatch{Theme: "system", WarnAt: 1.2},
			i18n.Tf("cmd.config.err.context_ratio", "key", "warn_at", "value", 1.2)},
		{"lore-scan", uiapi.SettingsPatch{Theme: "system", CharacterSet: true, LoreScanDepth: port.SettingsLoreScanMax + 1},
			i18n.T("cmd.config.err_lore_scan_depth")},
		{"catalog", uiapi.SettingsPatch{Theme: "system", CatalogTokens: &badCat},
			i18n.Tf("cmd.config.err.ptc_limits", "key", "catalog_tokens",
				"value", badCat, "lo", 0, "hi", port.SettingsCatalogTokensMax)},
		{"log-level", uiapi.SettingsPatch{Theme: "system", LogLevel: "trace"},
			i18n.Tf("cmd.settings.err.log_level", "value", `"trace"`)},
		{"prompt-file", uiapi.SettingsPatch{Theme: "system", CompactPromptFile: strp("missing.md")},
			""},
	}
	for _, c := range cases {
		err := persistSettingsTextKeys(cfgPath, c.p)
		if err == nil {
			t.Fatalf("%s: 应当拒写: %+v", c.name, c.p)
		}
		if c.want != "" && err.Error() != c.want {
			t.Errorf("%s: 错误 = %q, want %q", c.name, err, c.want)
		}
	}
}
