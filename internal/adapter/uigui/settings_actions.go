package uigui

// 本文件只留核心档的保存流（保存 / 提交 / 结果行 / 新快照）与 patch 采集；
// 采集用的判等与换算见 settings_fields.go，配置侧的管理动作见 settings_admin_actions.go。

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tonyjh07/Aquarius/internal/adapter/uigui/platform"
	"github.com/Tonyjh07/Aquarius/internal/common/i18n"
	"github.com/Tonyjh07/Aquarius/internal/port"
)

// saveSettings 保存流（渲染外的可 headless 测段）：采集表单成 patch（采集时校验，非法
// 就地拦下、不触达写回调）→ 提交编排（写回调、命令排队、GUI 侧热生效、反馈文案）。
//
// 两段分开是因为这两段改的东西不同：`patch` 只读表单与快照、不产生副作用，可以单独测；
// 提交那一段才碰通道与原子槽。原先混在一个 271 行的函数里，校验与热生效交替出现，
// 想确认「非法输入到底有没有写入磁盘」得把整段读完。
func (u *UI) saveSettings(f *settingsForm) {
	if f.readOnly || u.opts.ApplySettings == nil {
		f.err = true
		f.status = i18n.T("ui.settings.act.not_wired")
		return
	}
	p, err := f.patch()
	if err != nil {
		f.err = true
		f.status = err.Error()
		return
	}
	u.commitSettings(f, p)
}

// commitSettings 提交已校验的 patch：写回调（装配根持久化文本键并返回内核命令计划）→
// 命令经 inCh 排队（与键入同路径串行执行、回执进转写区；队列 256 深、主循环持续排空，
// 阻塞投递不致死锁）→ 主题/快捷键/缩放/窗口 GUI 侧热生效 → 反馈文案写回表单 → 快照
// 基准跟着走（再存一次不会因为「以为没改」把用户刚填的值丢掉）。
func (u *UI) commitSettings(f *settingsForm, p SettingsPatch) {
	cmds, err := u.opts.ApplySettings(p)
	if err != nil {
		f.err = true
		f.status = i18n.Tf("ui.settings.act.save_failed", "err", err.Error())
		return
	}
	for i := range cmds {
		c := cmds[i]
		u.inCh <- port.UserInput{Command: &c}
	}
	themeChanged := p.Theme != f.snap.Theme
	presetChanged := p.ThemePreset != "" && p.ThemePreset != port.NormalizeThemePreset(f.snap.ThemePreset)
	if themeChanged || presetChanged {
		preset := ""
		if presetChanged {
			preset = p.ThemePreset
		}
		_ = u.post(themeMsg{mode: p.Theme, preset: preset}) // 只换深浅档时沿用当前配色；事件循环串行，§15.4
	}
	if p.Hotkey != f.snap.Hotkey {
		u.setHotkey(p.Hotkey) // 原子槽 + 托盘线程重注册（失败回退 Ctrl+Alt+A，§15.1）
	}
	if p.Scale != f.snap.Scale || p.FontSize != f.snap.FontSize {
		u.SetZoom(p.Scale, p.FontSize) // D90：下帧 Metric 咽喉点生效（原子换存）
	}
	if p.WindowWidth != f.snap.WindowWidth || p.WindowHeight != f.snap.WindowHeight {
		u.SetWindowSize(p.WindowWidth, p.WindowHeight) // D90：窗口线程 SetWindowPos（headless no-op）
	}
	f.err = false
	f.status = savedStatus(p, f.snap, f.snapChain)
	f.snap = nextSnapshot(p, f.snap)
	f.permMax.setValue(f.snap.PermMax) // raw JSON 改上限时，选择器基准与快照同步
	f.snapChain = append([]FallbackLink(nil), p.Fallback...)
}

// savedStatus 保存成功的反馈文案：基础句 + 按「哪些改动要重启才生效」追加后缀。
// 多条都命中时后者覆盖前者——那正是重排后的语义（越靠后越晚生效），用户不必读四句。
func savedStatus(p SettingsPatch, snap SettingsSnapshot, snapChain []FallbackLink) string {
	status := i18n.T("ui.settings.act.saved")
	if p.Model != snap.Model {
		status = i18n.T("ui.settings.act.saved_model")
	}
	if p.ASRProvider != snap.ASRProvider || p.ASRModel != snap.ASRModel ||
		p.ASRBaseURL != snap.ASRBaseURL ||
		p.TTSProvider != snap.TTSProvider || p.TTSModel != snap.TTSModel ||
		p.TTSBaseURL != snap.TTSBaseURL || p.ASRKey != "" || p.TTSKey != "" {
		status = i18n.T("ui.settings.act.saved_audio")
	}
	if p.RawJSON != "" {
		status = i18n.T("ui.settings.act.saved_raw")
	}
	if !promptModulesEqual(snap.PromptModules, p.PromptModules) || !slices.Equal(snap.PromptPersona, p.PromptPersona) ||
		promptModeChanged(p, snap) {
		status = i18n.T("ui.settings.act.saved_prompt")
	}
	if !slices.Equal(p.Fallback, snapChain) {
		status = i18n.T("ui.settings.act.saved_fallback")
	}
	if !webProvidersEqual(p.WebSearchProviders, snap.WebSearchProviders) ||
		!webProvidersEqual(p.WebFetchProviders, snap.WebFetchProviders) {
		status = i18n.T("ui.settings.act.saved_web")
	}
	// 放最后：语言与「装配期才读」的几组（呈现模式 / decide / 上下文管理 / 图错回写 /
	// 工具折叠）都是要重启的；重启句排最晚，同时改了别的也先说这一句，免得用户以为
	// 马上生效。
	if restartNeeded(p, snap) {
		status = i18n.T("ui.settings.act.saved_restart")
	}
	if langOf(p.Lang) != langOf(snap.Lang) {
		status = i18n.T("ui.settings.act.saved_lang")
	}
	return status
}

// restartNeeded 这次保存是否动了「装配期才读」的设置（这些项写盘后要重启才生效）。
func restartNeeded(p SettingsPatch, snap SettingsSnapshot) bool {
	if p.ToolsMode != "" || p.DecideSet {
		return true
	}
	if p.ContextSet && (contextModeNorm(p.ContextMode) != contextModeNorm(snap.ContextMode) ||
		contextStrategyNorm(p.ContextStrategy) != contextStrategyNorm(snap.ContextStrategy) ||
		(p.ContextKeepTurns != nil && *p.ContextKeepTurns != snap.ContextKeepTurns) ||
		p.ContextOffNote != snap.ContextOffNote || p.ContextOffDate != snap.ContextOffDate ||
		p.ContextOffBranch != snap.ContextOffBranch || p.ContextOffUnattended != snap.ContextOffUnattended ||
		p.ContextOffSignals != snap.ContextOffSignals || p.ContextOffPluginPrompt != snap.ContextOffPluginPrompt) {
		return true
	}
	if extrasRestartNeeded(p, snap) {
		return true
	}
	if p.DiagramSet && p.DiagramRepairOff != snap.DiagramRepairOff {
		return true
	}
	if p.DeferSet && (!slices.Equal(p.DeferFold, snap.DeferFold) || !slices.Equal(p.DeferUnfold, snap.DeferUnfold)) {
		return true
	}
	// 最大轮数在装配期交给 Agent（boot 构造时读一次），保存后要重启才换。
	// 原来漏了这一项：改完只说「已保存」，用户以为下一轮就按新值跑。
	if p.MaxTurns != 0 && p.MaxTurns != snap.MaxTurns {
		return true
	}
	// 会话与文档 / 角色 / 工具目录 / 日志级别 / 三键：同样都是装配期读的项。
	if p.TitleEnabled != nil && *p.TitleEnabled != snap.TitleEnabled {
		return true
	}
	if p.ClockMode != "" && clockNorm(p.ClockMode) != clockNorm(snap.ClockMode) {
		return true
	}
	if p.FilesSet && (filesPurposeNorm(p.FilesPurpose) != filesPurposeNorm(snap.FilesPurpose) ||
		(p.FilesTTLHours != nil && *p.FilesTTLHours != snap.FilesTTLHours)) {
		return true
	}
	if (p.WarnAt != 0 && p.WarnAt != snap.WarnAt) || (p.TargetRatio != 0 && p.TargetRatio != snap.TargetRatio) {
		return true
	}
	if p.CompactPromptFile != nil && *p.CompactPromptFile != snap.CompactPromptFile {
		return true
	}
	if p.CharacterSet && (p.CharPreferSystemPrompt != snap.CharPreferSystemPrompt ||
		p.CharApplyPostHistory != snap.CharApplyPostHistory ||
		p.CharInjectConstantBook != snap.CharInjectConstantBook ||
		p.CharInjectExamples != snap.CharInjectExamples ||
		p.LoreScanDepth != snap.LoreScanDepth || p.LoreBudgetRatio != snap.LoreBudgetRatio) {
		return true
	}
	if p.LoreEnabled != nil && *p.LoreEnabled != snap.LoreEnabled {
		return true
	}
	if (p.CatalogTokens != nil && *p.CatalogTokens != snap.CatalogTokens) ||
		(p.Pinned != nil && !slices.Equal(*p.Pinned, snap.Pinned)) {
		return true
	}
	if p.LogLevel != "" && p.LogLevel != logLevelNorm(snap.LogLevel) {
		return true
	}
	if p.KeysSet && (p.KeySend != snap.KeySend || p.KeySteer != snap.KeySteer || p.KeyNewline != snap.KeyNewline) {
		return true
	}
	return false
}

// promptModeChanged 默认档或判据落位是否真变了（空 = 这条写路径不管这两项，不算改动）。
// 「空 = 不管」与写回侧同一条规则——否则窄写回（只交人格的路径）会被误报成改了档位。
// 两侧都先归一再比：快照里键缺失（""）与显式 b / resident 是同一档，不归一的话第一次
// 保存会被当成「改了档位」，白提示一句「只对新会话生效」（与 langOf 同一个坑）。
func promptModeChanged(p SettingsPatch, snap SettingsSnapshot) bool {
	if p.PromptMode != "" && promptModeNorm(p.PromptMode) != promptModeNorm(snap.PromptMode) {
		return true
	}
	return p.PromptModeForm != "" && promptModeFormNorm(p.PromptModeForm) != promptModeFormNorm(snap.PromptModeForm)
}

// langOf 界面语言的归一值：config 键缺失（快照 ""）与显式 auto 是同一档。不归一的话，
// 第一次保存（快照 "" → 表单 auto）会被当成「改了语言」，白提示一句重启。
func langOf(v string) string {
	if v == "" {
		return "auto"
	}
	return v
}

// permMaxOfRaw 从高级页整文件 JSON 取 permissions.max；没有该段 = 不设上限（空串）。
// 解析失败返回 ok=false，调用方保留旧基准，不因坏 JSON 把基准清空。
func permMaxOfRaw(raw string) (string, bool) {
	var probe struct {
		Permissions *struct {
			Max string `json:"max"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		return "", false
	}
	if probe.Permissions == nil {
		return "", true
	}
	return strings.ToLower(strings.TrimSpace(probe.Permissions.Max)), true
}

// themePresetAfterSave 保存后快照里的配色预设：patch 非空按词表归一（表单选项恒合法），
// 空 = 本次未提交该键，沿用旧快照。
func themePresetAfterSave(patch, old string) string {
	if patch == "" {
		return old
	}
	return port.NormalizeThemePreset(patch)
}

// nextSnapshot 保存后的快照基准：文本键直接取 patch，密钥形态按 patch 的新值与旧形态
// 推出（值不回显，界面只记「已存 / 明文 / 引用名」），联网提供商按 kind 对齐地重算。
func nextSnapshot(p SettingsPatch, snap SettingsSnapshot) SettingsSnapshot {
	// 工具页两组（呈现模式 / decide）：patch 带 Set 位才更新快照基准，未改动的保存
	// 保持原值（与 DecideSet 的「不创建段」规则对齐）。
	toolsMode := snap.ToolsMode
	if p.ToolsMode != "" {
		toolsMode = p.ToolsMode
	}
	decMode, decBase, decModel := snap.DecideMode, snap.DecideBaseURL, snap.DecideModel
	decTimeout, decTask := snap.DecideTimeoutMS, snap.DecideTaskChars
	decWarm, decDeny := snap.DecideWarmup, snap.DecideDenyEnabled
	decRisk, decHuman, decDenyAbove := snap.DecideRiskBelow, snap.DecideHumanBelow, snap.DecideHumanAbove
	if p.DecideSet {
		decMode, decBase, decModel = p.DecideMode, p.DecideBaseURL, p.DecideModel
		decTimeout, decTask = p.DecideTimeoutMS, p.DecideTaskChars
		decWarm, decDeny = *p.DecideWarmup, *p.DecideDenyEnabled
		decRisk, decHuman, decDenyAbove = p.DecideRiskBelow, p.DecideHumanBelow, p.DecideHumanAbove
	}
	// MODE-2：空 = 这条路径没管这两项（窄写回），快照基准保持原值。
	promptMode, promptModeForm := snap.PromptMode, snap.PromptModeForm
	if p.PromptMode != "" {
		promptMode = p.PromptMode
	}
	if p.PromptModeForm != "" {
		promptModeForm = p.PromptModeForm
	}
	// 上下文管理 / 图错回写 / 工具折叠：patch 带 Set 位才更新基准（与 DecideSet 同）。
	ctxMode, ctxStrategy, ctxTurns := snap.ContextMode, snap.ContextStrategy, snap.ContextKeepTurns
	ctxOffNote, ctxOffDate := snap.ContextOffNote, snap.ContextOffDate
	ctxOffBranch := snap.ContextOffBranch
	ctxOffUnattended := snap.ContextOffUnattended
	ctxOffSignals := snap.ContextOffSignals
	ctxOffPlugPrompt := snap.ContextOffPluginPrompt
	repairAuto := snap.DiagramRepairOff
	deferFold, deferUnfold := snap.DeferFold, snap.DeferUnfold
	if p.ContextSet {
		ctxMode, ctxStrategy = p.ContextMode, p.ContextStrategy
		ctxTurns = 0
		if p.ContextKeepTurns != nil {
			ctxTurns = *p.ContextKeepTurns
		}
		ctxOffNote, ctxOffDate = p.ContextOffNote, p.ContextOffDate
		ctxOffBranch = p.ContextOffBranch
		ctxOffUnattended = p.ContextOffUnattended
		ctxOffSignals = p.ContextOffSignals
		ctxOffPlugPrompt = p.ContextOffPluginPrompt
	}
	if p.DiagramSet {
		repairAuto = p.DiagramRepairOff
	}
	if p.DeferSet {
		deferFold, deferUnfold = p.DeferFold, p.DeferUnfold
	}
	// 会话与文档 / 角色 / 工具目录 / 级别与三键：patch 带了值才更新基准，否则保持原值
	// （与上面几组同一条规则——窄写回不得把用户选好的东西在快照里抹掉）。
	title := snap.TitleEnabled
	if p.TitleEnabled != nil {
		title = *p.TitleEnabled
	}
	clock := snap.ClockMode
	if p.ClockMode != "" {
		clock = clockNorm(p.ClockMode)
	}
	filesPurpose, filesTTL := snap.FilesPurpose, snap.FilesTTLHours
	if p.FilesSet {
		filesPurpose = p.FilesPurpose
		if p.FilesTTLHours != nil {
			filesTTL = *p.FilesTTLHours
		}
	}
	warnAt, targetRatio := snap.WarnAt, snap.TargetRatio
	if p.WarnAt != 0 {
		warnAt = p.WarnAt
	}
	if p.TargetRatio != 0 {
		targetRatio = p.TargetRatio
	}
	promptFile := snap.CompactPromptFile
	if p.CompactPromptFile != nil {
		promptFile = *p.CompactPromptFile
	}
	charPrefer, charPost := snap.CharPreferSystemPrompt, snap.CharApplyPostHistory
	charConst, charExample := snap.CharInjectConstantBook, snap.CharInjectExamples
	loreOn, loreScan, loreBudget := snap.LoreEnabled, snap.LoreScanDepth, snap.LoreBudgetRatio
	if p.CharacterSet {
		charPrefer, charPost = p.CharPreferSystemPrompt, p.CharApplyPostHistory
		charConst, charExample = p.CharInjectConstantBook, p.CharInjectExamples
		loreScan, loreBudget = p.LoreScanDepth, p.LoreBudgetRatio
	}
	if p.LoreEnabled != nil {
		loreOn = *p.LoreEnabled
	}
	catalog, pinned := snap.CatalogTokens, snap.Pinned
	if p.CatalogTokens != nil {
		catalog = *p.CatalogTokens
	}
	if p.Pinned != nil {
		pinned = append([]string(nil), *p.Pinned...)
	}
	logLevel := snap.LogLevel
	if p.LogLevel != "" {
		logLevel = p.LogLevel
	}
	keySend, keySteer, keyNewline := snap.KeySend, snap.KeySteer, snap.KeyNewline
	if p.KeysSet {
		keySend, keySteer, keyNewline = p.KeySend, p.KeySteer, p.KeyNewline
	}
	// 权限上限（PERM）：上限选择器在本页保存时写回基准；只改高级页 raw JSON 时从新
	// JSON 的 permissions.max 读基准——否则基准停在旧值，之后再改 raw 会把表单旧值
	// 一起发上去，把 raw 里的新上限静默覆盖（或让选择器显示与磁盘不一致）。
	permMax := snap.PermMax
	if p.PermMaxSet {
		permMax = p.PermMax
	} else if p.RawJSON != "" {
		if v, ok := permMaxOfRaw(p.RawJSON); ok {
			permMax = v
		}
	}
	out := SettingsSnapshot{
		Permission: p.Permission, PermMax: permMax, Model: p.Model, Think: p.Think, Effort: p.Effort,
		Hotkey: p.Hotkey, Theme: p.Theme, ThemePreset: themePresetAfterSave(p.ThemePreset, snap.ThemePreset), Lang: p.Lang,
		Scale: p.Scale, FontSize: p.FontSize,
		WindowWidth: p.WindowWidth, WindowHeight: p.WindowHeight,
		Notify: p.Notify, TTS: p.TTS, OutputFile: p.OutputFile,
		MaxTurns: p.MaxTurns, MaxContextTokens: p.MaxContextTokens,
		CompactThreshold: p.CompactThreshold, ToolOutputChars: p.ToolOutputChars,
		ToolTimeoutSec: p.ToolTimeoutSec, SystemPrompt: p.SystemPrompt,
		ContextMode: ctxMode, ContextStrategy: ctxStrategy, ContextKeepTurns: ctxTurns,
		ContextOffNote: ctxOffNote, ContextOffDate: ctxOffDate, ContextOffBranch: ctxOffBranch,
		ContextOffUnattended: ctxOffUnattended,
		ContextOffSignals:    ctxOffSignals, ContextOffPluginPrompt: ctxOffPlugPrompt,
		WarnAt: warnAt, TargetRatio: targetRatio, CompactPromptFile: promptFile,
		TitleEnabled: title, ClockMode: clock,
		FilesPurpose: filesPurpose, FilesTTLHours: filesTTL,
		CharPreferSystemPrompt: charPrefer, CharApplyPostHistory: charPost,
		CharInjectConstantBook: charConst, CharInjectExamples: charExample,
		LoreEnabled: loreOn, LoreScanDepth: loreScan, LoreBudgetRatio: loreBudget,
		CatalogTokens: catalog, Pinned: pinned,
		LogLevel: logLevel,
		KeySend:  keySend, KeySteer: keySteer, KeyNewline: keyNewline,
		DiagramRepairOff: repairAuto,
		DeferFold:        deferFold, DeferUnfold: deferUnfold,
		BackupKeep:    p.BackupKeep,
		PromptModules: p.PromptModules, PromptPersona: p.PromptPersona,
		PromptMode: promptMode, PromptModeForm: promptModeForm,
		Builtins: snap.Builtins, RawJSON: p.RawJSON,
		Fallback: p.Fallback, FallbackNote: snap.FallbackNote,
		ASRProvider: p.ASRProvider, ASRModel: p.ASRModel, ASRLang: p.ASRLang,
		ASRBaseURL:  p.ASRBaseURL,
		ASRKeySaved: keyShapeAfterSave(p.ASRKey, snap.ASRKeySaved),
		ASRKeyPlain: keyShapePlainAfterSave(p.ASRKey, snap.ASRKeyPlain),
		ASRKeyRef:   keyRefAfterSave(p.ASRKey, snap.ASRKeyRef),
		TTSProvider: p.TTSProvider, TTSModel: p.TTSModel,
		TTSBaseURL:  p.TTSBaseURL,
		TTSKeySaved: keyShapeAfterSave(p.TTSKey, snap.TTSKeySaved),
		TTSKeyPlain: keyShapePlainAfterSave(p.TTSKey, snap.TTSKeyPlain),
		TTSKeyRef:   keyRefAfterSave(p.TTSKey, snap.TTSKeyRef),
		TTSVoice:    p.TTSVoice, TTSDesign: p.TTSDesign,
		TTSStyle: p.TTSStyle, TTSTags: p.TTSTags,
		WebSearchProviders: webProviderViews(p.WebSearchProviders, snap.WebSearchProviders),
		WebSearchCount:     p.WebSearchCount,
		WebFetchProviders:  webProviderViews(p.WebFetchProviders, snap.WebFetchProviders),
		WebFetchMaxChars:   p.WebFetchMaxChars,
		WebFetchProxy:      p.WebFetchProxy,
		WebFetchUserAgent:  p.WebFetchUserAgent,
		WebFetchRobots:     p.WebFetchRobots,
		WebFetchPrivate:    p.WebFetchPrivate,
		WebFetchTimeoutSec: p.WebFetchTimeoutSec,
		ToolsMode:          toolsMode,
		DecideMode:         decMode,
		DecideBaseURL:      decBase,
		DecideModel:        decModel,
		DecideKeySaved:     keyShapeAfterSave(p.DecideKey, snap.DecideKeySaved),
		DecideKeyPlain:     keyShapePlainAfterSave(p.DecideKey, snap.DecideKeyPlain),
		DecideKeyRef:       keyRefAfterSave(p.DecideKey, snap.DecideKeyRef),
		DecideTimeoutMS:    decTimeout,
		DecideTaskChars:    decTask,
		DecideWarmup:       decWarm,
		DecideRiskBelow:    decRisk,
		DecideHumanBelow:   decHuman,
		DecideDenyEnabled:  decDeny,
		DecideHumanAbove:   decDenyAbove,
	}
	extrasAfterSave(&out, p, snap)
	return out
}

// setOutputFile 采集回答镜像路径（去空白；控制字符就地拦下）。
func setOutputFile(p *SettingsPatch, raw string) error {
	v, ok := port.CleanOutputFilePath(raw)
	if !ok {
		return errors.New(i18n.T("ui.settings.err.output_file"))
	}
	p.OutputFile = v
	return nil
}

// patch 采集表单成提交 patch（纯读：只碰表单与快照，无副作用，可单独测）。
//
// 校验规则三条：空 = 保持快照原值（数值项）、非法即拒（不写入磁盘、不热更）、布尔恒写。
// 所有取值范围读 port.Settings*——写回侧的权威校验用的是同一张表，见 D230。
//
// 报错时返回零值 patch 而不是「填到一半的那份」：拿着半成品去提交，等于把没校验过的
// 字段按零值写进配置——那比整份不动危险得多。
func (f *settingsForm) patch() (SettingsPatch, error) {
	p := SettingsPatch{
		Permission:  f.perm.value(),
		Unattended:  f.unattend.Value,
		Model:       strings.TrimSpace(f.model.Text()),
		Think:       f.think.Value,
		Effort:      f.effort.value(),
		Hotkey:      strings.TrimSpace(f.hotkey.Text()),
		Theme:       f.theme.value(),
		ThemePreset: port.NormalizeThemePreset(f.themePreset.value()),
		Lang:        f.uiLang.value(),
		// D279：占位文字恒写（"" = 清空自定义、回落内置），单行档已在表单侧限定。
		Placeholder: strings.TrimSpace(f.placeholder.Text()),
	}
	if n := utf8.RuneCountInString(p.Placeholder); n > port.SettingsPlaceholderMax {
		return SettingsPatch{}, fmt.Errorf("%s", i18n.Tf("ui.settings.err.placeholder",
			"max", port.SettingsPlaceholderMax, "n", n))
	}
	if p.Model == "" {
		p.Model = f.snap.Model // 空模型名 = 保持当前
	}
	// D90 三旋钮（写回调前校验，非法不写入磁盘）：缩放 = cycle 档（恒合法）；字号/窗口
	// 尺寸空 = 保持快照原值，数值非法/越界拦截。
	p.Scale = f.snap.Scale
	if v, err := strconv.ParseFloat(f.scale.value(), 64); err == nil {
		p.Scale = v
	}
	if v := strings.TrimSpace(f.fontSize.Text()); v != "" {
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n < port.SettingsFontSizeMin || n > port.SettingsFontSizeMax {
			return SettingsPatch{}, fmt.Errorf("%s", i18n.Tf("ui.settings.err.font_size",
				"min", port.SettingsFontSizeMin, "max", port.SettingsFontSizeMax))
		}
		p.FontSize = n
	}
	if v := strings.TrimSpace(f.winW.Text()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return SettingsPatch{}, errors.New(i18n.T("ui.settings.err.win_width"))
		}
		p.WindowWidth = n
	}
	if v := strings.TrimSpace(f.winH.Text()); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return SettingsPatch{}, errors.New(i18n.T("ui.settings.err.win_height"))
		}
		p.WindowHeight = n
	}
	if p.Hotkey != "" {
		if err := platform.ValidateHotkey(p.Hotkey); err != nil {
			return SettingsPatch{}, fmt.Errorf("%s: %w", i18n.T("ui.settings.err.hotkey"), err)
		}
	}
	// D110③ 全量分组页：输出布尔恒写；限制数值空 = 保持；提示词恒写；
	// raw JSON 改动 = 整文件替换（cmd 侧 JSON 校验，解析失败原文件不动）。
	p.Notify = f.notify.Value
	p.TTS = f.tts.Value
	// 回答镜像文件路径恒写（空 = 关）；控制字符在界面侧先拦一道，写回侧按同一规则再校验。
	if err := setOutputFile(&p, f.outputFile.Text()); err != nil {
		return SettingsPatch{}, err
	}
	if v := strings.TrimSpace(f.maxTurns.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 1 || n > port.SettingsMaxTurnsMax {
			return SettingsPatch{}, fmt.Errorf("%s", i18n.Tf("ui.settings.err.max_turns",
				"max", port.SettingsMaxTurnsMax))
		}
		p.MaxTurns = n
	}
	if v := strings.TrimSpace(f.maxCtx.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 0 {
			return SettingsPatch{}, errors.New(i18n.T("ui.settings.err.max_ctx"))
		}
		p.MaxContextTokens = n
	}
	if v := strings.TrimSpace(f.compact.Text()); v != "" {
		n, perr := strconv.ParseFloat(v, 64)
		if perr != nil || n < port.SettingsCompactMin || n > port.SettingsCompactMax {
			return SettingsPatch{}, fmt.Errorf("%s", i18n.Tf("ui.settings.err.compact",
				"min", port.SettingsCompactMin, "max", port.SettingsCompactMax))
		}
		p.CompactThreshold = n
	}
	if v := strings.TrimSpace(f.toolChars.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 0 {
			return SettingsPatch{}, errors.New(i18n.T("ui.settings.err.tool_chars"))
		}
		p.ToolOutputChars = n
	}
	if v := strings.TrimSpace(f.toolTo.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 0 {
			return SettingsPatch{}, errors.New(i18n.T("ui.settings.err.tool_timeout"))
		}
		p.ToolTimeoutSec = n
	}
	// D254：会话树保留的备份代数。空 = 保持现值；填了必须是表内区间（写回侧按同一组
	// 常量给出提示，界面先拦一道，用户不必等写入磁盘才知道越界）。
	if v := strings.TrimSpace(f.backupKeep.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < port.SettingsBackupKeepMin || n > port.SettingsBackupKeepMax {
			return SettingsPatch{}, fmt.Errorf("%s", i18n.Tf("ui.settings.err.backup_keep",
				"min", port.SettingsBackupKeepMin, "max", port.SettingsBackupKeepMax))
		}
		p.BackupKeep = n
	}
	p.SystemPrompt = f.sysPrompt.Text()
	// D144：人格模块树 + 有序引用（恒全量写；空名行在 views 里跳过、cmd 侧校验模块名）。
	p.PromptModules = f.promptViews()
	p.PromptPersona = f.promptRefList()
	// MODE-2：默认档与判据落位（非空 = 本路径管这两项；表单加载时已归一到生效值）。
	p.PromptMode = f.promptMode
	p.PromptModeForm = f.promptModeForm
	// D176：降级链恒全量写（空 = 清空）；provider 名为空的行为空行被跳过，
	// cmd 侧再校验 provider 名存在于 providers 列表。
	p.Fallback = f.fallbackList()
	// 语音（D179/D222）：恒全量写；provider 空 = 不借任何条目（端点与密钥全靠自己填）。
	p.ASRProvider = f.asrProv.value()
	p.ASRKind = f.asrKind.value()
	p.ASRBaseURL = strings.TrimSpace(f.asrBaseURL.Text())
	p.ASRKey = strings.TrimSpace(f.asrKey.Text())
	p.ASRModel = strings.TrimSpace(f.asrModel.Text())
	p.ASRModelPath = strings.TrimSpace(f.asrPath.Text())
	p.ASRLang = f.asrLang.value()
	p.TTSProvider = f.ttsProv.value()
	p.TTSKind = f.ttsKind.value()
	p.TTSBaseURL = strings.TrimSpace(f.ttsBaseURL.Text())
	p.TTSKey = strings.TrimSpace(f.ttsKey.Text())
	p.TTSModel = strings.TrimSpace(f.ttsModel.Text())
	p.TTSVoice = strings.TrimSpace(f.ttsVoice.Text())
	p.TTSDesign = strings.TrimSpace(f.ttsDesign.Text())
	p.TTSStyle = strings.TrimSpace(f.ttsStyle.Text())
	p.TTSTags = strings.TrimSpace(f.ttsTags.Text())
	p.VADEnabled = f.vadOn.Value // D295：按说话分段（默认开）
	p.VADSet = true              // 表单提交管这一项；窄写回不给这个标志
	if err := f.webPatch(&p); err != nil {
		return SettingsPatch{}, err
	}
	// 采样参数（D204）：空串 = 该项不发送；有值必须是合法数字（0 是有效取值）。
	// SamplingSet = 本次保存整段管采样（窄写回不设这个位，别把用户配好的参数抹平）。
	// 解析与范围走 port.ParseSamplingText——写回侧 formSampling 调的是同一个函数。
	p.SamplingSet = true
	p.SamplingTemperature = strings.TrimSpace(f.samplingTemp.Text())
	p.SamplingTopP = strings.TrimSpace(f.samplingTopP.Text())
	p.SamplingMaxTokens = strings.TrimSpace(f.samplingMax.Text())
	p.SamplingStop = strings.TrimSpace(f.samplingStop.Text())
	if _, err := port.ParseSamplingText(p.SamplingTemperature, p.SamplingTopP,
		p.SamplingMaxTokens, p.SamplingStop); err != nil {
		return SettingsPatch{}, err
	}
	// 上下文管理（「对话」页）：档位与策略按词表由写回侧同表校验；保留轮数空 = 不改
	// （0 是有效值，所以不能用「0 = 不改」的限额规则，得用「空 = 不改」）。
	p.ContextSet = true
	p.ContextMode = f.ctxMode.value()
	p.ContextStrategy = f.ctxStrategy.value()
	if v := strings.TrimSpace(f.ctxTurns.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < 0 || n > port.SettingsKeepTurnsMax {
			return SettingsPatch{}, fmt.Errorf("%s", i18n.Tf("ui.settings.err.keep_turns",
				"max", port.SettingsKeepTurnsMax))
		}
		p.ContextKeepTurns = &n
	}
	p.ContextOffNote = !f.ctxNoteOn.Value
	p.ContextOffDate = !f.ctxDateOn.Value
	p.ContextOffBranch = !f.ctxBranchOn.Value
	p.ContextOffUnattended = !f.ctxUnattendedOn.Value
	p.ContextOffSignals = !f.ctxSignalsOn.Value
	p.ContextOffPluginPrompt = !f.ctxPlugPromptOn.Value
	// 图错回写（「常规」页）：布尔恒写，零值不得把用户关掉的自动回写悄悄打开。
	p.DiagramSet = true
	p.DiagramRepairOff = !f.diagramRepair.Value
	// 工具折叠（「工具与 MCP」页）：名单是本页的真源，其它折叠规则按快照原样保留。
	p.DeferSet = true
	p.DeferFold = f.snap.DeferFold
	p.DeferUnfold = splitDeferNames(f.deferUnfold.Text())
	// 会话 / 文档 / 角色 / 工具目录 / 日志与三键：这几组收在 pagesPatch 里（funcsize
	// 闸门：patch 不得继续长胖），规则与上面的「空 = 保持」一致。
	if err := f.pagesPatch(&p); err != nil {
		return SettingsPatch{}, err
	}
	// 工具呈现模式与 decide（实验性）：采集与校验收在 decidePatch，patch 只接线
	// （funcsize 闸门：patch 不得继续长胖）。
	applyDecide, err := f.decidePatch()
	if err != nil {
		return SettingsPatch{}, err
	}
	applyDecide(&p)
	if err := f.extrasPatch(&p); err != nil {
		return SettingsPatch{}, err
	}
	f.permMaxPatch(&p)
	return p, nil
}

// webPatch 采集联网（D200）两组提供商与抓取参数（数值空 = 保持快照原值）。
func (f *settingsForm) webPatch(p *SettingsPatch) error {
	// 联网（D200）：两组提供商恒全量写（空 = 清空，= 该能力不可用）；数值空 = 保持
	// 快照原值、非法拦截；布尔恒写。密钥框留空 = 不带值（cmd 侧保持原引用）。
	p.WebSearchProviders = f.webProviderPatches(true)
	p.WebFetchProviders = f.webProviderPatches(false)
	p.WebSearchCount = f.snap.WebSearchCount
	if v := strings.TrimSpace(f.webCount.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < port.SettingsSearchCountMin || n > port.SettingsSearchCountMax {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.err.search_count",
				"min", port.SettingsSearchCountMin, "max", port.SettingsSearchCountMax))
		}
		p.WebSearchCount = n
	}
	p.WebFetchMaxChars = f.snap.WebFetchMaxChars
	if v := strings.TrimSpace(f.webMaxChars.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < port.SettingsFetchCharsMin || n > port.SettingsFetchCharsMax {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.err.fetch_chars",
				"min", port.SettingsFetchCharsMin, "max", port.SettingsFetchCharsMax))
		}
		p.WebFetchMaxChars = n
	}
	p.WebFetchTimeoutSec = f.snap.WebFetchTimeoutSec
	if v := strings.TrimSpace(f.webTimeout.Text()); v != "" {
		n, perr := strconv.Atoi(v)
		if perr != nil || n < port.SettingsFetchTimeoutMin || n > port.SettingsFetchTimeoutMax {
			return fmt.Errorf("%s", i18n.Tf("ui.settings.err.fetch_timeout",
				"min", port.SettingsFetchTimeoutMin, "max", port.SettingsFetchTimeoutMax))
		}
		p.WebFetchTimeoutSec = n
	}
	p.WebFetchProxy = strings.TrimSpace(f.webProxy.Text())
	p.WebFetchUserAgent = strings.TrimSpace(f.webUA.Text())
	p.WebFetchRobots = f.webRobots.Value
	p.WebFetchPrivate = f.webPrivate.Value
	return nil
}

// permMaxPatch 采集权限上限与高级页 raw JSON（PERM）：高级页改了 raw JSON 而没动上限
// 选择器时，不拿表单里的旧值覆盖 raw 里的 permissions.max，交给写回侧从新 JSON 读取。
func (f *settingsForm) permMaxPatch(p *SettingsPatch) {
	p.PermMax, p.PermMaxSet = f.permMax.value(), true
	if v := strings.TrimSpace(f.rawCfg.Text()); v != "" && v != strings.TrimSpace(f.snap.RawJSON) {
		p.RawJSON = v
		if p.PermMax == f.snap.PermMax {
			p.PermMax, p.PermMaxSet = "", false
		}
	}
}

// splitDeferNames 折叠例外名单：一行一个工具名（也容忍逗号与空白分隔），去空、去重、
// 保序。工具名里的冒号是名字的一部分（`mcp:<server>:<tool>`），不能按它切。
func splitDeferNames(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case '\n', '\r', ',', '，', ';', '；', '\t', ' ':
			return true
		}
		return false
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, name := range fields {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// decidePatch 采集工具页两组装配期配置（呈现模式 + decide 全键），返回一个把结果
// 写进 patch 的闭包与校验错误。校验规则与写回侧同表（port.SettingsDecide*）：
// 数值空 = 不改；decide 任一字段相对快照有变化才置 DecideSet——没改过的保存不得
// 顺手创建这一段（段缺失 = 实验功能「不存在」的默认形态）。密钥框恒空（只写不回
// 显），非空才算改。装配期读的配置改了只能重启生效（savedStatus 提示）。
func (f *settingsForm) decidePatch() (func(*SettingsPatch), error) {
	noop := func(*SettingsPatch) {}
	var muts []func(*SettingsPatch)
	if m := f.toolsMode.value(); m != toolsModeNorm(f.snap.ToolsMode) {
		mode := m
		muts = append(muts, func(p *SettingsPatch) { p.ToolsMode = mode })
	}
	changed := f.decideMode.value() != decideModeNorm(f.snap.DecideMode) ||
		strings.TrimSpace(f.decideBase.Text()) != f.snap.DecideBaseURL ||
		strings.TrimSpace(f.decideKey.Text()) != "" ||
		strings.TrimSpace(f.decideModel.Text()) != f.snap.DecideModel ||
		f.decideWarmup.Value != f.snap.DecideWarmup ||
		f.decideDeny.Value != f.snap.DecideDenyEnabled
	parseNum := func(v string, min, max int, key string) (int, error) {
		if v == "" {
			return 0, nil
		}
		n, perr := strconv.Atoi(v)
		if perr != nil || n < min || n > max {
			return 0, fmt.Errorf("%s", i18n.Tf(key, "min", min, "max", max))
		}
		return n, nil
	}
	parseFlt := func(v string, max float64, key string) (float64, error) {
		if v == "" {
			return 0, nil
		}
		n, perr := strconv.ParseFloat(v, 64)
		if perr != nil || n <= 0 || n > max {
			return 0, fmt.Errorf("%s", i18n.Tf(key, "max", max))
		}
		return n, nil
	}
	timeout, err := parseNum(strings.TrimSpace(f.decideTimeout.Text()),
		port.SettingsDecideTimeoutMin, port.SettingsDecideTimeoutMax, "ui.settings.err.decide_timeout")
	if err != nil {
		return noop, err
	}
	taskChars, err := parseNum(strings.TrimSpace(f.decideTaskChars.Text()),
		0, port.SettingsDecideTaskCharsMax, "ui.settings.err.decide_taskchars")
	if err != nil {
		return noop, err
	}
	riskBelow, err := parseFlt(strings.TrimSpace(f.decideRisk.Text()),
		port.SettingsDecideRiskBelowMax, "ui.settings.err.decide_risk")
	if err != nil {
		return noop, err
	}
	humanBelow, err := parseFlt(strings.TrimSpace(f.decideHuman.Text()),
		port.SettingsDecideHumanBelowMax, "ui.settings.err.decide_human")
	if err != nil {
		return noop, err
	}
	denyAbove, err := parseFlt(strings.TrimSpace(f.decideDenyAbove.Text()),
		port.SettingsDecideHumanAboveMax, "ui.settings.err.decide_deny_above")
	if err != nil {
		return noop, err
	}
	if changed || timeout != 0 || taskChars != 0 || riskBelow != 0 || humanBelow != 0 || denyAbove != 0 {
		muts = append(muts, func(p *SettingsPatch) {
			p.DecideSet = true
			p.DecideMode = f.decideMode.value()
			p.DecideBaseURL = strings.TrimSpace(f.decideBase.Text())
			p.DecideKey = strings.TrimSpace(f.decideKey.Text())
			p.DecideModel = strings.TrimSpace(f.decideModel.Text())
			p.DecideTimeoutMS = timeout
			p.DecideTaskChars = taskChars
			warmup := f.decideWarmup.Value
			p.DecideWarmup = &warmup
			deny := f.decideDeny.Value
			p.DecideDenyEnabled = &deny
			p.DecideRiskBelow = riskBelow
			p.DecideHumanBelow = humanBelow
			p.DecideHumanAbove = denyAbove
		})
	}
	if len(muts) == 0 {
		return noop, nil
	}
	return func(p *SettingsPatch) {
		for _, m := range muts {
			m(p)
		}
	}, nil
}
