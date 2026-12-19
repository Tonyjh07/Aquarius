package uigui

// settings_patch_pages.go 设置窗后半批页面的 patch 采集（会话与文档 / 角色 / 工具目录 /
// 日志级别 / 输入栏三键）。拆出 patch() 是为了让它别再长胖，语义与主体一致：
// 空 = 保持快照原值、非法就地拦下、带 Set 位的组只在设置窗保存时才写。

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// pagesPatch 采集「对话」页的会话与文档段、「角色」页的投影开关与世界书、「工具与 MCP」
// 页的工具目录、「日志」页的级别、「常规」页的三键。每组只在设置窗保存时整组写回，
// 窄写回（只改 provider / 人格模板的路径）拿到的是零值 patch，不会碰这些项。
func (f *settingsForm) pagesPatch(p *SettingsPatch) error {
	if err := f.sessionPatch(p); err != nil {
		return err
	}
	if err := f.charactersPatch(p); err != nil {
		return err
	}
	if err := f.catalogPatch(p); err != nil {
		return err
	}
	f.inputPatch(p)
	return nil
}

// sessionPatch 标题生成、时间感知、文档上传与服务端保留时长，以及上下文管理的两个比例
// 与自定义压缩提示词。
func (f *settingsForm) sessionPatch(p *SettingsPatch) error {
	title := f.titleOn.Value
	p.TitleEnabled = &title
	p.ClockMode = f.clock.value()

	p.FilesSet = true
	p.FilesPurpose = f.filesPurpose.value()
	// 保留时长按小时收；留空 = 保持，0 = 不过期。值没变就不写键——配置文件里可能是
	// 秒级手改值（如 5400），界面按整小时显示，不该因为一次无关的保存被悄悄改掉。
	if v := strings.TrimSpace(f.filesTTL.Text()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > port.SettingsFilesTTLHoursMax {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.err.files_ttl",
				"max", port.SettingsFilesTTLHoursMax))
		}
		if n != f.snap.FilesTTLHours {
			p.FilesTTLHours = &n
		}
	}

	if v := strings.TrimSpace(f.ctxWarn.Text()); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n <= 0 || n >= 1 {
			return fmt.Errorf("%s", i18n.T("ui.settings.err.ratio"))
		}
		p.WarnAt = n
	}
	if v := strings.TrimSpace(f.ctxTarget.Text()); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n <= 0 || n >= 1 {
			return fmt.Errorf("%s", i18n.T("ui.settings.err.ratio"))
		}
		p.TargetRatio = n
	}
	// 压缩提示词：本页是它的真源（空 = 删键回到内置），所以恒写。
	promptFile := strings.TrimSpace(f.compactPrompt.Text())
	p.CompactPromptFile = &promptFile
	return nil
}

// charactersPatch 角色卡投影四开关与世界书激活参数。三个默认开的开关必须在保存时写
// 显式 true/false——删键会读成开，用户关掉之后又被打开。
func (f *settingsForm) charactersPatch(p *SettingsPatch) error {
	p.CharacterSet = true
	p.CharPreferSystemPrompt = f.charPrefer.Value
	p.CharApplyPostHistory = f.charPost.Value
	p.CharInjectConstantBook = f.charConst.Value
	p.CharInjectExamples = f.charExample.Value
	lore := f.loreOn.Value
	p.LoreEnabled = &lore
	// 0 在这两项里表示「按内置缺省」，所以留空（= 0）时不必写键；填了值才写。
	if v := strings.TrimSpace(f.loreScan.Text()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > port.SettingsLoreScanMax {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.err.lore_scan",
				"max", port.SettingsLoreScanMax))
		}
		p.LoreScanDepth = n
	}
	if v := strings.TrimSpace(f.loreBudget.Text()); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n < 0 || n > 1 {
			return fmt.Errorf("%s", i18n.T("ui.settings.err.lore_budget"))
		}
		p.LoreBudgetRatio = n
	}
	return nil
}

// catalogPatch 工具目录的 token 预算与恒列名单。两项都与快照比过才写：目录键在配置里
// 常是「缺失 = 内置缺省」，一次无关的保存不该把它固化成显式值。
func (f *settingsForm) catalogPatch(p *SettingsPatch) error {
	if v := strings.TrimSpace(f.catalogTokens.Text()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > port.SettingsCatalogTokensMax {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.err.catalog_tokens",
				"max", port.SettingsCatalogTokensMax))
		}
		if n != f.snap.CatalogTokens {
			p.CatalogTokens = &n
		}
	}
	pinned := splitDeferNames(f.pinnedTools.Text())
	if !slices.Equal(pinned, f.snap.Pinned) {
		p.Pinned = &pinned
	}
	return nil
}

// inputPatch 运行日志级别与输入栏三键。级别留空 = 保持；三键恒写（空 = 该项用缺省），
// 键值合法性由写回侧用启动期同一个解析器判定。
func (f *settingsForm) inputPatch(p *SettingsPatch) {
	if v := f.logLevel.value(); v != "" && v != logLevelNorm(f.snap.LogLevel) {
		p.LogLevel = v
	}
	p.KeysSet = true
	p.KeySend = strings.TrimSpace(f.keySend.Text())
	p.KeySteer = strings.TrimSpace(f.keySteer.Text())
	p.KeyNewline = strings.TrimSpace(f.keyNewline.Text())
}
