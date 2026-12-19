package uigui

// settings_patch_pages_test.go 「对话」「角色」「工具与 MCP」「日志」「常规」五页新入口的
// 装载与采集（2026-12-07 收口）。写盘形状在 boot 侧测，这里测表单两头：快照怎么填、
// 提交出来的 patch 是什么。

import (
	"testing"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

func TestSessionPagesForm(t *testing.T) {
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot {
		return SettingsSnapshot{
			Theme: "system",
			// 对话页：标题关、时间感知 tree、文档富版式 + 24 小时、两个比例与提示词。
			TitleEnabled: false, ClockMode: "tree",
			FilesPurpose: "rich_layout_recognition", FilesTTLHours: 24,
			WarnAt: 0.9, TargetRatio: 0.5, CompactPromptFile: "compact.md",
			// 角色页：投影四开关与世界书。
			CharPreferSystemPrompt: true, CharApplyPostHistory: false,
			CharInjectConstantBook: false, CharInjectExamples: true,
			LoreEnabled: false, LoreScanDepth: 8, LoreBudgetRatio: 0.2,
			// 工具页：目录预算与恒列名单。
			CatalogTokens: 500, Pinned: []string{"builtin:read_file"},
			// 日志页与常规页。
			LogLevel: "debug", KeySend: "Ctrl+Enter", KeyNewline: "Ctrl+J",
		}
	}})
	f := newSettingsForm(u)

	if f.titleOn.Value || f.clock.value() != "tree" || f.filesPurpose.value() != "rich_layout_recognition" {
		t.Fatalf("会话装载 = title %v clock %s purpose %s", f.titleOn.Value, f.clock.value(), f.filesPurpose.value())
	}
	if f.filesTTL.Text() != "24" || f.ctxWarn.Text() != "0.9" || f.ctxTarget.Text() != "0.5" ||
		f.compactPrompt.Text() != "compact.md" {
		t.Fatalf("比例与提示词装载 = %q/%q/%q/%q", f.filesTTL.Text(), f.ctxWarn.Text(),
			f.ctxTarget.Text(), f.compactPrompt.Text())
	}
	if !f.charPrefer.Value || f.charPost.Value || f.charConst.Value || !f.charExample.Value {
		t.Fatalf("投影开关装载 = %v/%v/%v/%v", f.charPrefer.Value, f.charPost.Value, f.charConst.Value, f.charExample.Value)
	}
	if f.loreOn.Value || f.loreScan.Text() != "8" || f.loreBudget.Text() != "0.2" {
		t.Fatalf("世界书装载 = on %v scan %q budget %q", f.loreOn.Value, f.loreScan.Text(), f.loreBudget.Text())
	}
	if f.catalogTokens.Text() != "500" || f.pinnedTools.Text() != "builtin:read_file" {
		t.Fatalf("目录装载 = %q / %q", f.catalogTokens.Text(), f.pinnedTools.Text())
	}
	if f.logLevel.value() != "debug" || f.keySend.Text() != "Ctrl+Enter" || f.keyNewline.Text() != "Ctrl+J" {
		t.Fatalf("日志与三键装载 = %s / %q / %q", f.logLevel.value(), f.keySend.Text(), f.keyNewline.Text())
	}

	// 改动后才落 patch：TTL 24 → 48 小时、目录预算 500 → 800、恒列名单加一项、
	// 级别 debug → warn。值没变的项不写键（别把「键缺失 = 缺省」固化成显式值）。
	f.filesTTL.SetText("48")
	f.catalogTokens.SetText("800")
	f.pinnedTools.SetText("builtin:read_file\nbuiltin:web_fetch")
	f.logLevel.setValue("warn")

	p, err := f.patch()
	if err != nil {
		t.Fatalf("采集 patch: %v", err)
	}
	if p.TitleEnabled == nil || *p.TitleEnabled || p.ClockMode != "tree" {
		t.Errorf("会话 patch = %+v", p)
	}
	if !p.FilesSet || p.FilesPurpose != "rich_layout_recognition" ||
		p.FilesTTLHours == nil || *p.FilesTTLHours != 48 {
		t.Errorf("文档 patch = %+v", p)
	}
	if p.WarnAt != 0.9 || p.TargetRatio != 0.5 ||
		p.CompactPromptFile == nil || *p.CompactPromptFile != "compact.md" {
		t.Errorf("比例 patch = %v/%v/%v", p.WarnAt, p.TargetRatio, p.CompactPromptFile)
	}
	if !p.CharacterSet || !p.CharPreferSystemPrompt || p.CharApplyPostHistory ||
		p.CharInjectConstantBook || !p.CharInjectExamples {
		t.Errorf("投影 patch = %+v", p)
	}
	if p.LoreEnabled == nil || *p.LoreEnabled || p.LoreScanDepth != 8 || p.LoreBudgetRatio != 0.2 {
		t.Errorf("世界书 patch = %v/%d/%v", p.LoreEnabled, p.LoreScanDepth, p.LoreBudgetRatio)
	}
	if p.CatalogTokens == nil || *p.CatalogTokens != 800 ||
		p.Pinned == nil || len(*p.Pinned) != 2 {
		t.Errorf("目录 patch = %v/%v", p.CatalogTokens, p.Pinned)
	}
	if p.LogLevel != "warn" || !p.KeysSet || p.KeySend != "Ctrl+Enter" || p.KeyNewline != "Ctrl+J" {
		t.Errorf("日志与三键 patch = %s/%v/%q/%q", p.LogLevel, p.KeysSet, p.KeySend, p.KeyNewline)
	}
}

// TestSessionPagesPatchRejects 表单侧先把越界值拦下（写回侧还有同一套权威校验）。
func TestSessionPagesPatchRejects(t *testing.T) {
	u := newHeadless(t, Options{Settings: func() SettingsSnapshot { return fillSnapshot() }})
	f := newSettingsForm(u)
	f.ctxWarn.SetText("1.2")
	if _, err := f.patch(); err == nil {
		t.Fatal("比例 1.2 应当被拦下")
	}

	f.ctxWarn.SetText("")
	f.loreScan.SetText("101")
	if _, err := f.patch(); err == nil {
		t.Fatal("扫描深度 101 应当被拦下")
	}

	f.loreScan.SetText("")
	f.catalogTokens.SetText("9000")
	if _, err := f.patch(); err == nil {
		t.Fatal("目录预算 9000 应当被拦下")
	}

	f.catalogTokens.SetText("")
	f.filesTTL.SetText("721")
	if _, err := f.patch(); err == nil {
		t.Fatal("保留 721 小时应当被拦下")
	}
}

// TestModeHintsFollowTier 新增的三行说明都按档位换词：只在某一档说得通的那两行，
// 其余档位如实说「不生效」，不许承诺不会发生的事。
func TestModeHintsFollowTier(t *testing.T) {
	if warnHint("none") == warnHint("compact") {
		t.Error("预警比例在「不处理」档与其余档位应为不同文案")
	}
	if targetHint("truncate") == targetHint("none") {
		t.Error("截断目标在「截断」档与其余档位应为不同文案")
	}
	if warnHint("compact") != i18n.T("ui.page.chat.warn_hint_off") {
		t.Error("非「不处理」档应说明只在哪一档生效")
	}
	if targetHint("compact") != i18n.T("ui.page.chat.target_hint_off") {
		t.Error("非「截断」档应说明只在哪一档生效")
	}
	if filesPurposeHint("") == filesPurposeHint("text_recognition") {
		t.Error("「不上传」与「文本识别」的后果不同，说明不能共用一句")
	}
	if clockHint("off") == clockHint("tree") {
		t.Error("不注入与补历史时刻的后果不同")
	}
	// 上限与写回侧的权威校验同源（port 常量），界面提示不能自己另写一个数。
	if got := i18n.Tf("ui.page.chat.files_ttl_hint", "max", port.SettingsFilesTTLHoursMax); got == "" {
		t.Error("保留时长提示应带上上限")
	}
}
